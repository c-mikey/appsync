//go:build windows || darwin

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
)

func TestReviewBindsSingleUseSelectionToOriginalSnapshot(t *testing.T) {
	s := testService(t)
	app := model.AppEntry{AppID: "some.app", DisplayName: "Test", Version: "1.0", Source: model.SourceInfo{
		DownloadPageURL: "https://example.org/update/latest.yml", HomepageURL: "https://example.org/",
	}}
	apiOnly := model.AppEntry{Source: model.SourceInfo{DownloadPageURL: app.Source.DownloadPageURL}}
	if installChannel(apiOnly, true) != "" {
		t.Fatal("an update feed is not an installation page")
	}
	diff := s.planComparisonLocked(model.MachineManifest{MachineID: "other", Apps: []model.AppEntry{app}})
	if len(diff.Items) != 1 || diff.Items[0].InstallChannel != "website" ||
		diff.Items[0].RemoteApp.Source.DownloadPageURL != "" || diff.Items[0].RemoteApp.Source.HomepageURL != app.Source.HomepageURL {
		t.Fatal("the list must show the same page as the review", diff.Items)
	}
	item := diff.Items[0]
	s.confirmedDiffs = map[string]model.DiffResult{"other": {Items: []model.DiffItem{item}}}
	ids := []string{app.AppID}
	if _, err := s.PrepareInstall(t.Context(), "other", ids, t.TempDir()); err == nil {
		t.Fatal("unconfigured directory accepted")
	}
	review, err := s.PrepareInstall(t.Context(), "other", ids, "")
	if err != nil || len(review.Items) != 1 || review.Items[0].Source != app.Source.HomepageURL {
		t.Fatalf("unexpected review %+v %v", review, err)
	}
	if _, err := s.takeInstallPlan(review.ID, []string{"changed"}); err == nil {
		t.Fatal("selection injection")
	}
	newApp := app
	newApp.Version = "2.0"
	updated := item
	updated.RemoteApp = &newApp
	updated.RemoteVersion = newApp.Version
	s.confirmedDiffs["other"] = model.DiffResult{Items: []model.DiffItem{updated}}
	p, err := s.takeInstallPlan(review.ID, ids)
	if err != nil || samePlan(p.items[app.AppID], updated) {
		t.Fatal("confirmation silently changed versions")
	}
	if _, err := s.takeInstallPlan(review.ID, ids); err == nil {
		t.Fatal("replayed confirmation")
	}
	r2, err := s.PrepareInstall(t.Context(), "other", ids, "")
	if err != nil {
		t.Fatal(err)
	}
	s.pendingInstall.expires = time.Now().Add(-time.Minute)
	if _, err := s.takeInstallPlan(r2.ID, ids); err == nil {
		t.Fatal("expired confirmation")
	}
}

func TestCancelledReviewCannotReplaceACurrentConfirmation(t *testing.T) {
	s := testService(t)
	old := &installPlan{id: "current"}
	s.pendingInstall = old
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := s.PrepareInstall(ctx, "pc", []string{"app"}, ""); !errors.Is(err, context.Canceled) || s.pendingInstall != old {
		t.Fatal("closing a cancelled request disturbed the current plan", err)
	}
}

func TestLegacyInstallerSourcesRequireMatchingPublisherAndExecutable(t *testing.T) {
	for _, tc := range []struct{ name, publisher, product, repo string }{{"Capwise", "capwise", "Cap", "joeseesun/capwise"}, {"SubCast", "qiaomu", "SubCast", "joeseesun/subcast"}} {
		a := model.AppEntry{DisplayName: tc.name, Publisher: tc.publisher, PEProductName: tc.product, ExeName: tc.name + ".exe"}
		for _, key := range []string{"publisher", "exe", "manual", "locked"} {
			other := a
			switch key {
			case "publisher":
				other.Publisher = "Different"
			case "exe":
				other.ExeName = "helper.exe"
			case "manual":
				other.Source.ResolvedBy = "manual_user"
			case "locked":
				other.CustomLocked = true
			}
			applyVerifiedSource(&other)
			if other.Source.GitHubRepo != "" {
				t.Errorf("%s: %s", tc.name, key)
			}
		}
		applyVerifiedSource(&a)
		if a.Source.GitHubRepo != tc.repo {
			t.Fatal(a)
		}
	}
}

func TestLegacySnapshotFiltersOnlyConfirmedAliases(t *testing.T) {
	a := model.AppEntry{AppID: "a", DisplayName: "Figma", Version: "126.9.10", InstallPath: "C:/Apps/Figma", ExeName: "Figma.exe", InstallKind: model.InstallKindPortable}
	b := a
	b.AppID = "b"
	b.InstallKind = model.InstallKindInstaller
	c := a
	c.AppID = "c"
	c.InstallPath = "D:/Apps/Figma"
	m := compactSnapshot(model.MachineManifest{Apps: []model.AppEntry{a, b, c, {DisplayName: "A安装包", ExeName: "v2aky_windows_4.1.8.exe"}}})
	if len(m.Apps) != 2 || m.Apps[0].AppID != "b" || m.Apps[1].AppID != "c" {
		t.Fatal(m.Apps)
	}
}

func TestUncertainInstallationHasNoCleanupAuthority(t *testing.T) {
	s := testService(t)
	s.localMeta["uncertain"] = scanner.LocalAppMeta{InstallKind: model.InstallKindUnknown}
	if _, err := s.GetUninstallPlan("uncertain"); err == nil {
		t.Fatal("unknown app cannot authorize cleanup")
	}
	scan := model.ScanResult{Summary: model.ScanSummary{StoreScanError: "offline"}}
	recomputeSummary(&scan)
	if scan.Summary.StoreScanError != "offline" {
		t.Fatal("store scan failure was hidden")
	}
}
