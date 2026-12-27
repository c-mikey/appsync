package service

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/peer"
	"github.com/appsync-project/appsync/internal/scanner"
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
	sandboxPath := func(path string) string {
		rel, err := filepath.Rel(root, path)
		check(err)
		if !filepath.IsLocal(rel) {
			t.Fatal("review references a path outside the capture sandbox")
		}
		return rel
	}
	fixtures := os.DirFS(filepath.Join(output, "portable-apps"))
	start := func(name, dir string, packages []string) *AppService {
		store, err := config.NewStore(filepath.Join(root, dir, "data"))
		check(err)
		check(store.SaveRaw(&config.AppConfig{MachineID: dir, MachineName: name, WatcherPaused: true}))
		s := NewAppService(store)
		peer.RestrictCaptureToLoopback(s.peerMgr)
		s.peerMgr.SetFreshManifestProvider(func() (model.MachineManifest, map[string]scanner.LocalAppMeta, error) {
			return model.MachineManifest{}, nil, errors.New("refresh is disabled during capture")
		})
		expected := make(map[string]bool, len(packages))
		for _, pkg := range packages {
			files, err := fs.Sub(fixtures, pkg)
			check(err)
			check(os.CopyFS(filepath.Join(s.defaultPortableRoot(), pkg), files))
			expected[pkg] = true
		}
		// The first screen and the pairing UI can request the same inventory.
		// Check the real service before limiting public output to the fixtures.
		var scans [3]*model.ScanResult
		var errs [3]error
		var wg sync.WaitGroup
		for i := range scans {
			wg.Go(func() { scans[i], errs[i] = s.GetLastScan() })
		}
		wg.Wait()
		scan := scans[0]
		for i := range scans {
			check(errs[i])
			if scan != scans[i] {
				t.Fatal("concurrent requests did not share the initial scan")
			}
		}
		apps := make([]model.AppEntry, 0, len(packages))
		meta := make(map[string]scanner.LocalAppMeta, len(packages))
		for _, app := range scan.Manifest.Apps {
			if scanner.IsWindowsInboxApp(app) {
				t.Fatal("Windows system tool leaked into the local inventory")
			}
			m := s.localMeta[app.AppID]
			folder, err := filepath.Rel(s.defaultPortableRoot(), filepath.Dir(m.RawExePath))
			if err != nil || !expected[folder] || app.InstallKind != model.InstallKindPortable || app.DiscoverySource != "portable_dir" {
				continue
			}
			apps = append(apps, app)
			meta[app.AppID] = m
			delete(expected, folder)
		}
		scan.Manifest.Apps = apps
		s.localMeta = meta
		recomputeSummary(scan)
		if len(expected) != 0 {
			t.Fatalf("expected %d managed portable fixtures, scanned %d", len(packages), len(apps))
		}
		return s
	}
	a := start("测试机 A", "pair-a", []string{"Rufus", "SumatraPDF"})
	b := start("测试机 B", "pair-b", []string{"Everything", "Notepad++", "Rufus", "SumatraPDF", "TCPView"})
	_, err := a.StartLANShare()
	check(err)
	defer a.StopLANShare()
	state, err := b.StartLANShare()
	check(err)
	defer b.StopLANShare()
	got, err := a.ConnectByLANPeer([]string{"127.0.0.1"}, state.Port, state.LANPin)
	check(err)
	if got.AppCount != 5 || got.AppCount != len(b.lastScan.SharedAppIDs) {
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
	if len(icons) != got.IconCount+len(scan.Manifest.Apps) {
		t.Fatal("replay icon set differs from the two fixture inventories")
	}
	if diff.MissingCount != 3 || len(diff.Items) != diff.MissingCount || diff.MissingCount+len(scan.Manifest.Apps) != got.AppCount {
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
	if removal.RecommendedFlow != "portable_direct_scan" || removal.ConfirmationID == "" {
		t.Fatal("expected managed portable removal review")
	}
	review, err := a.PrepareInstall(t.Context(), got.MachineID, []string{diff.Items[0].AppID}, "")
	check(err)
	if len(review.Items) != 1 || review.Items[0].Reason != "" || review.Items[0].Kind != "portable" || !review.Items[0].ChooseRoot {
		t.Fatal("missing portable installation review")
	}
	// Keep the real sandbox-relative paths and omit confirmation IDs in the replay.
	removal.InstallDir = sandboxPath(removal.InstallDir)
	removal.ConfirmationID = ""
	review.Root = sandboxPath(review.Root)
	for i := range review.Roots {
		review.Roots[i] = sandboxPath(review.Roots[i])
	}
	review.Items[0].Target = sandboxPath(review.Items[0].Target)
	review.ID = ""
	list, err := a.ListSyncedMachines()
	check(err)
	data, err := json.Marshal(map[string]any{"scan": publicScan, "diff": diff, "icons": icons, "list": list, "removal": removal, "review": review})
	check(err)
	check(os.WriteFile(filepath.Join(output, "capture.json"), data, 0600))
}
