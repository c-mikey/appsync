package service

import (
	"os"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/installer"
	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/syncer"
)

func TestStoreComparisonReviewAndRescan(t *testing.T) {
	a := model.AppEntry{AppID: "msix.example.editor_abcdefgh12345", DisplayName: "Editor", ActuallyUsed: true,
		InstallKind: model.InstallKindMSIX, Source: model.SourceInfo{Kind: "msix", MSIXFamily: "Example.Editor_abcdefgh12345", ResolvedBy: "msix"},
		ExactSignals: []string{"package_signature:store"}}
	s := testService(t)
	remote := model.MachineManifest{MachineID: "remote", OS: "windows", Apps: []model.AppEntry{a}}
	snapshot := syncer.ShareableManifest(syncer.ShareableManifest(remote))
	if len(snapshot.Apps) != 1 || len(snapshot.Apps[0].ExactSignals) != 0 || scanner.StoreListingURI(snapshot.Apps[0]) == "" {
		t.Fatal("Store evidence lost while redacting")
	}
	diff := s.planComparisonLocked(snapshot)
	if len(diff.Items) != 1 || !eligibleItem(diff.Items[0]) || diff.Items[0].InstallChannel != "microsoft_store" {
		t.Fatalf("Store route unavailable: %+v", diff.Items)
	}
	s.confirmedDiffs = map[string]model.DiffResult{"remote": diff}
	if _, err := s.PrepareInstall(t.Context(), "remote", []string{a.AppID, a.AppID}, ""); err == nil {
		t.Fatal("opened external pages in a batch")
	}
	review, err := s.PrepareInstall(t.Context(), "remote", []string{a.AppID}, "")
	if err != nil || len(review.Items) != 1 || review.Items[0].Reason != "" || review.Items[0].Kind != "microsoft_store" || !strings.Contains(review.Items[0].Source, a.Source.MSIXFamily) {
		t.Fatalf("invalid review: %+v %v", review, err)
	}
	remote.OS = "darwin"
	if row := s.planComparisonLocked(remote); len(row.Items) != 1 || row.Items[0].InstallChannel != "" {
		t.Fatalf("wrong platform: %+v", row.Items)
	}
	s.lastScan.Summary.StoreScanError = "not available"
	if row := s.planComparisonLocked(snapshot); len(row.Items) != 0 || row.AmbiguousCount != 1 {
		t.Fatal("partial inventory allowed duplicate installation")
	}
	s.lastScan.Summary.StoreScanError = ""
	a.Version = "1.2"
	s.lastScan.Manifest.Apps = []model.AppEntry{a}
	if row := s.planComparisonLocked(snapshot); len(row.Items) != 0 {
		t.Fatal("Store app still missing after installation")
	}
}

func TestRetiredWindowsProductsExplainWhyTheyCannotBeInstalled(t *testing.T) {
	for family, replacement := range map[string]string{
		"Microsoft.SkypeApp_kzf8qxf38zg5c":       "Microsoft Teams",
		"Microsoft.Office.OneNote_8wekyb3d8bbwe": "新版 OneNote",
	} {
		s := testService(t)
		a := model.AppEntry{AppID: "msix." + strings.ToLower(family), InstallKind: model.InstallKindMSIX,
			DisplayName: "Old app", ActuallyUsed: true, DiscoverySource: "msix",
			Source: model.SourceInfo{Kind: "msix", ResolvedBy: "msix_store", MSIXFamily: family}}
		plan := s.planComparisonLocked(model.MachineManifest{MachineID: "remote", OS: "windows", Apps: []model.AppEntry{a}})
		if len(plan.Items) != 1 || eligibleItem(plan.Items[0]) || !strings.Contains(plan.Items[0].InstallBlockedReason, replacement) {
			t.Fatalf("retired product: %+v", plan.Items)
		}
		a.AppID = "msix.unknown"
		if scanner.RetiredStoreReason(a) != "" {
			t.Fatal("conflicting identities should not inherit a retirement notice")
		}
	}
}

func TestManualStoreObservationIsLocalAndNotAReceipt(t *testing.T) {
	a := model.AppEntry{AppID: "msix.example.editor_abcdefgh12345", DisplayName: "Editor", Version: "1.2.3",
		InstallKind: model.InstallKindMSIX, Source: model.SourceInfo{Kind: "msix", MSIXFamily: "Example.Editor_abcdefgh12345"},
		ExactSignals: []string{"package_signature:store"}}
	expected := a
	expected.Version = "1.2.1"
	for _, tc := range []struct {
		name   string
		modify func(*model.ScanResult, *scanner.LocalAppMeta)
		want   bool
	}{
		{"different installed version", nil, true},
		{"not installed", func(scan *model.ScanResult, _ *scanner.LocalAppMeta) { scan.Manifest.Apps = nil }, false},
		{"store unreadable", func(scan *model.ScanResult, _ *scanner.LocalAppMeta) { scan.Summary.StoreScanError = "partial" }, false},
		{"sideloaded", func(scan *model.ScanResult, _ *scanner.LocalAppMeta) { scan.Manifest.Apps[0].ExactSignals = nil }, false},
		{"inconsistent package", func(_ *model.ScanResult, m *scanner.LocalAppMeta) { m.MSIXFamily = "Other.Package_abcdefgh12345" }, false},
		{"ambiguous", func(scan *model.ScanResult, _ *scanner.LocalAppMeta) {
			scan.Manifest.Apps = append(scan.Manifest.Apps, a)
		}, false},
		{"manual registration", func(_ *model.ScanResult, m *scanner.LocalAppMeta) { m.Manual = true }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scan := &model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{a}}}
			m := scanner.LocalAppMeta{MSIXFamily: a.Source.MSIXFamily}
			if tc.modify != nil {
				tc.modify(scan, &m)
			}
			task := installer.InstallTask{AppID: expected.AppID, Status: installer.StatusOpenedStore, ExpectedVersion: expected.Version}
			observeInstallResult(&task, expected, scan, map[string]scanner.LocalAppMeta{a.AppID: m})
			if (task.DetectedAppID != "") != tc.want || (task.DetectedVersion == a.Version) != tc.want ||
				task.VerifiedAppID != "" || task.Status != installer.StatusOpenedStore || task.Progress != 0 {
				t.Fatal(task)
			}
		})
	}
}

func TestWebsiteAndUnverifiedObservationsRequireLocalEntry(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	a := model.AppEntry{AppID: "vendor.editor", DisplayName: "Editor", Publisher: "Vendor", ExeName: "editor.exe", PEProductName: "Editor", Version: "3.0", InstallKind: model.InstallKindInstaller}
	scan := &model.ScanResult{Manifest: model.MachineManifest{Apps: []model.AppEntry{a}}}
	for _, tc := range []struct {
		status                installer.TaskStatus
		file, target, version string
		want                  bool
	}{
		{installer.StatusOpenedBrowser, exe, "", "2.0", true},
		{installer.StatusOpenedBrowser, "", "", "2.0", false},
		{installer.StatusUnverified, exe, exe, "3.0", true},
		{installer.StatusUnverified, exe, exe, "2.0", false},
		{installer.StatusUnverified, exe, "other", "3.0", false},
		{installer.StatusFailed, exe, exe, "3.0", false},
		{installer.StatusCancelled, exe, exe, "3.0", false},
	} {
		task := installer.InstallTask{AppID: a.AppID, Status: tc.status, ExpectedVersion: tc.version, TargetPath: tc.target}
		observeInstallResult(&task, a, scan, map[string]scanner.LocalAppMeta{a.AppID: {RawExePath: tc.file}})
		if (task.DetectedAppID != "") != tc.want || task.Status != tc.status || task.VerifiedAppID != "" {
			t.Error(task)
		}
	}
}
