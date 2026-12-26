package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/syncer"
)

func TestCaptureInventory(t *testing.T) {
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	output := os.Getenv("CAPTURE_ROOT")
	if output == "" {
		t.Fatal("Use npm run docs:render on Windows")
	}
	root := t.TempDir()
	check(os.CopyFS(filepath.Join(root, "pair-b", "data", "portable-apps"), os.DirFS(filepath.Join(output, "portable-apps"))))
	start := func(name, dir string) *AppService {
		store, err := config.NewStore(filepath.Join(root, dir, "data"))
		check(err)
		cfg, err := store.Load()
		check(err)
		cfg.MachineID = dir
		cfg.WatcherPaused = true
		cfg.MachineName = name
		check(store.SaveRaw(cfg))
		s := NewAppService(store)
		peer.RestrictCaptureToLoopback(s.peerMgr)
		scan, err := s.ScanLocalApps()
		check(err)
		// Public scope: only stock Windows packages and the dedicated portable test directory.
		keep := []model.AppEntry{}
		for _, app := range scan.Manifest.Apps {
			m := s.localMeta[app.AppID]
			win := false
			switch strings.ToLower(m.MSIXFamily) {
			case "microsoft.mspaint_8wekyb3d8bbwe", "microsoft.windowscalculator_8wekyb3d8bbwe", "microsoft.windowscamera_8wekyb3d8bbwe", "microsoft.windowsalarms_8wekyb3d8bbwe", "microsoft.windows.photos_8wekyb3d8bbwe", "microsoft.zunemusic_8wekyb3d8bbwe":
				win = true
			}
			if win || strings.HasPrefix(strings.ToLower(m.RawExePath), strings.ToLower(s.defaultPortableRoot()+string(os.PathSeparator))) {
				keep = append(keep, app)
			} else {
				delete(s.localMeta, app.AppID)
			}
		}
		scan.Manifest.Apps = keep
		recomputeSummary(scan)
		if len(keep) == 0 {
			t.Fatal("No applications in the capture scope")
		}
		return s
	}
	a := start("测试机 A", "pair-a")
	b := start("测试机 B", "pair-b")
	_, err := a.StartLANShare()
	check(err)
	defer a.StopLANShare()
	state, err := b.StartLANShare()
	check(err)
	defer b.StopLANShare()
	got, err := a.ConnectByLANPeer([]string{"127.0.0.1"}, state.Port, state.LANPin)
	check(err)
	if got.AppCount != len(b.lastScan.SharedAppIDs) {
		t.Fatal("The sharing preview differs from the received inventory")
	}
	if got.AppCount != got.IconCount {
		t.Fatalf("received %d icons for %d apps", got.IconCount, got.AppCount)
	}
	scan, err := a.GetLastScan()
	check(err)
	diff, err := a.CompareWithMachine(got.MachineID)
	check(err)
	icons := a.GetAppIcons()
	if diff.MissingCount == 0 || diff.MissingCount+len(scan.Manifest.Apps) != got.AppCount {
		t.Fatal("Unexpected scan overlap")
	}
	for _, it := range diff.Items {
		if icons[peerIconKey(got.MachineID, it.AppID)] == "" || it.InstallChannel != "lan_peer" || it.InstallBlockedReason != "" {
			t.Fatal("Missing peer icon or portable transfer unavailable")
		}
	}
	for _, app := range scan.Manifest.Apps {
		if icons[app.AppID] == "" {
			t.Fatal("Missing local icon")
		}
	}
	t.Logf("loopback: received %d apps and %d icons, %d local apps, %d differences", got.AppCount, got.IconCount, len(scan.Manifest.Apps), diff.MissingCount)
	publicScan := model.ScanResult{Manifest: syncer.ShareableManifest(scan.Manifest)}
	publicScan.Summary.ScannedAt = scan.Summary.ScannedAt
	recomputeSummary(&publicScan)
	// Only the headless, read-only replay uses these two confirmation screens.
	// There is no installation or removal method in its API.
	removal, err := a.GetUninstallPlan(scan.Manifest.Apps[0].AppID)
	check(err)
	if removal.RecommendedFlow != "msix_only" {
		t.Fatal("expected packaged app removal review")
	}
	review, err := a.PrepareInstall(got.MachineID, []string{diff.Items[0].AppID}, "")
	check(err)
	if len(review.Items) != 1 || review.Items[0].Reason != "" {
		t.Fatal("missing portable installation review")
	}
	review.ID = ""
	list, err := a.ListSyncedMachines()
	check(err)
	data, err := json.Marshal(map[string]any{"scan": publicScan, "diff": diff, "icons": icons, "list": list, "removal": removal, "review": review})
	check(err)
	check(os.WriteFile(filepath.Join(output, "capture.json"), data, 0600))
}
