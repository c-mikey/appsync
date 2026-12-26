package syncer

import (
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestTruncatedLegacyCompanyRequiresOtherIdentityEvidence(t *testing.T) {
	app := model.AppEntry{AppID: "vendor.editor", DisplayName: "Editor", PEProductName: "Editor", ExeName: "Editor.exe", Publisher: "Maker", SignerSubject: "Maker Co."}
	full := app
	full.SignerSubject = "Maker Co., Ltd."
	if !SameStrongIdentity(app, full) || !SameStrongIdentity(full, app) {
		t.Fatal("legacy signer split one product")
	}
	for _, edit := range []func(*model.AppEntry){
		func(a *model.AppEntry) { a.Publisher = "Different" },
		func(a *model.AppEntry) { a.PEProductName = "Different" },
		func(a *model.AppEntry) { a.ExeName = "other.exe" },
		func(a *model.AppEntry) { a.SignerSubject = "Maker Co., Partner Ltd." },
	} {
		other := full
		edit(&other)
		if SameStrongIdentity(app, other) {
			t.Fatal("partial signer overrode contradictory identity")
		}
	}
}

func TestCompareManifests(t *testing.T) {
	local := model.MachineManifest{
		MachineID:   "pc-a",
		MachineName: "家里电脑",
		Apps: []model.AppEntry{
			{AppID: "tailscale.tailscale", DisplayName: "Tailscale", Version: "1.80.0", UserState: model.StateTracked},
			{AppID: "git.git", DisplayName: "Git", Version: "2.56.1", UserState: model.StateTracked},
			{AppID: "local.only", DisplayName: "LocalTool", Version: "1.0.0", UserState: model.StateTracked},
		},
	}
	remote := model.MachineManifest{
		MachineID:   "pc-b",
		MachineName: "公司电脑",
		Apps: []model.AppEntry{
			{AppID: "tailscale.tailscale", DisplayName: "Tailscale", Version: "1.82.0", UserState: model.StateTracked},
			{AppID: "git.git", DisplayName: "Git", Version: "2.56.1", UserState: model.StateTracked},
			{AppID: "obsidian.obsidian", DisplayName: "Obsidian", Version: "1.8.4", UserState: model.StateTracked},
		},
	}

	diff := CompareManifests(local, remote)
	if diff.MissingCount != 1 {
		t.Fatalf("expected 1 missing app, got %d", diff.MissingCount)
	}
	if diff.OutdatedCount != 1 {
		t.Fatalf("expected 1 outdated app, got %d", diff.OutdatedCount)
	}
	if diff.SyncedCount != 1 {
		t.Fatalf("expected 1 synced app, got %d", diff.SyncedCount)
	}
	if diff.LocalOnlyCount != 1 {
		t.Fatalf("expected 1 local-only app, got %d", diff.LocalOnlyCount)
	}
}

func TestCompareManifestsMatchesBackgroundInstalledApp(t *testing.T) {
	local := model.MachineManifest{
		MachineID:   "cmq",
		MachineName: "CMQ",
		Apps: []model.AppEntry{
			// 模拟 Tailscale 作为后台托盘服务安装，ActuallyUsed=false 但确实已装在本机
			{AppID: "tailscaleinc.tailscale", DisplayName: "Tailscale", Version: "1.104.7", ActuallyUsed: false, UserState: model.StateTracked},
			{AppID: "git.git", DisplayName: "Git", Version: "2.56.1", ActuallyUsed: true, UserState: model.StateTracked},
		},
	}
	remote := model.MachineManifest{
		MachineID:   "desktop",
		MachineName: "DESKTOP",
		Apps: []model.AppEntry{
			{AppID: "tailscale.tailscale", DisplayName: "Tailscale", Version: "1.104.7", ActuallyUsed: true, UserState: model.StateTracked},
			{AppID: "noise.uninst", DisplayName: "青岛银行网银证书更新控件 (仅用做移除)", ExeName: "uninst.exe", ActuallyUsed: true, UserState: model.StateTracked},
		},
	}

	diff := CompareManifests(local, remote)
	if diff.MissingCount != 0 {
		t.Fatalf("expected 0 missing (Tailscale is installed and noise filtered), got %d: %+v", diff.MissingCount, diff.Items)
	}
	if diff.SyncedCount != 1 {
		t.Fatalf("expected Tailscale to be synced, got synced=%d", diff.SyncedCount)
	}
}

func TestCompareManifestsLeavesRepeatedExecutableAmbiguous(t *testing.T) {
	local := model.MachineManifest{Apps: []model.AppEntry{{AppID: "local.product", DisplayName: "One Product", ExeName: "product.exe", Version: "2.2"}}}
	remote := model.MachineManifest{Apps: []model.AppEntry{
		{AppID: "remote.first", DisplayName: "Different Name", ExeName: "product.exe", Version: "2.2"},
		{AppID: "remote.second", DisplayName: "Another Name", ExeName: "product.exe", Version: "2.2"},
	}}
	diff := CompareManifests(local, remote)
	if diff.AmbiguousCount != 2 || diff.SyncedCount != 0 || diff.MissingCount != 0 {
		t.Fatalf("expected both weak matches to need confirmation: %+v", diff)
	}
	remote.Apps[0].AppID = local.Apps[0].AppID
	diff = CompareManifests(local, remote)
	if diff.AmbiguousCount != 1 || diff.SyncedCount != 1 {
		t.Fatalf("the unique stronger ID should out-rank the executable match: %+v", diff)
	}
}

func TestCompareManifestsChecksPublisherBeforeTreatingAnAppAsInstalled(t *testing.T) {
	remoteApp := model.AppEntry{AppID: "remote.utility", DisplayName: "Utility", ExeName: "Utility.exe", Publisher: "Example Tools, Inc.", Version: "2.0"}
	unrelated := remoteApp
	unrelated.AppID, unrelated.Publisher = "unrelated.utility", "Different Publisher"
	local := model.MachineManifest{Apps: []model.AppEntry{unrelated}}
	remote := model.MachineManifest{Apps: []model.AppEntry{remoteApp}}
	diff := CompareManifests(local, remote)
	if diff.AmbiguousCount != 1 || diff.SyncedCount != 0 {
		t.Fatalf("same product and executable names overrode a publisher conflict: %+v", diff)
	}
	installed := remoteApp
	installed.AppID, installed.Publisher, installed.Version = "local.utility", "Example Tools Inc", "1.1"
	for _, apps := range [][]model.AppEntry{{unrelated, installed}, {installed, unrelated}} {
		local.Apps = apps
		diff = CompareManifests(local, remote)
		if diff.OutdatedCount != 1 || diff.AmbiguousCount != 0 || diff.MissingCount != 0 {
			t.Fatalf("unrelated publisher obscured the corroborated installed product: %+v", diff)
		}
	}
}

func TestCompareManifestsRegistrationOnlyDoesNotProvePresence(t *testing.T) {
	residue := model.AppEntry{
		AppID: "example.product", DisplayName: "Product", Publisher: "Example",
		InstallKind: model.InstallKindInstaller, DiscoverySource: "registry", Version: "1.0",
		ActuallyUsed: true, Source: model.SourceInfo{WingetID: "Example.Product"},
	}
	remoteApp := residue
	remoteApp.ExeName = "product.exe"
	local := model.MachineManifest{Apps: []model.AppEntry{residue}}
	remote := model.MachineManifest{Apps: []model.AppEntry{remoteApp}}
	diff := CompareManifests(local, remote)
	if diff.MissingCount != 1 || diff.SyncedCount != 0 || SameStrongIdentity(residue, remoteApp) {
		t.Fatalf("a leftover uninstall record masked a missing application: %+v", diff)
	}
	local.Apps[0].DiscoverySource = ""
	if diff := CompareManifests(local, remote); diff.MissingCount != 1 {
		t.Fatalf("an older record without an entry point masked a missing application: %+v", diff)
	}
	local.Apps[0].DiscoverySource = "registry"
	remote.Apps[0].ExeName = ""
	if diff := CompareManifests(local, remote); len(diff.Items) != 0 {
		t.Fatalf("a leftover remote record is an installation candidate: %+v", diff)
	}
	local.Apps[0].ExeName = "product.exe"
	local.Apps[0].ActuallyUsed = false
	remote.Apps = []model.AppEntry{remoteApp}
	if diff := CompareManifests(local, remote); diff.SyncedCount != 1 {
		t.Fatalf("a background application with a valid entry did not match: %+v", diff)
	}
}

func TestCompareManifestsVersionAndSourceStates(t *testing.T) {
	local := model.MachineManifest{Apps: []model.AppEntry{
		{AppID: "unknown", DisplayName: "Unknown", Version: "unavailable"},
		{AppID: "newer", DisplayName: "Newer", Version: "v2.0.0"},
		{AppID: "locked", DisplayName: "Locked", Version: "1.0", CustomLocked: true},
		{AppID: "source", DisplayName: "Same Name", Version: "1.0", Source: model.SourceInfo{GitHubRepo: "one/product"}},
	}}
	remote := model.MachineManifest{UpdatedAt: "2026-12-25T11:00:00+08:00", Apps: []model.AppEntry{
		{AppID: "unknown", DisplayName: "Unknown", Version: "2.0"},
		{AppID: "newer", DisplayName: "Newer", Version: "1.9"},
		{AppID: "locked", DisplayName: "Locked", Version: "2.0"},
		{AppID: "source", DisplayName: "Same Name", Version: "1.0", Source: model.SourceInfo{GitHubRepo: "two/product"}},
	}}
	diff := CompareManifests(local, remote)
	if diff.VersionUnknownCount != 1 || diff.LocalNewerCount != 1 || diff.AmbiguousCount != 1 || diff.SyncedCount != 0 || diff.RemoteUpdatedAt != remote.UpdatedAt {
		t.Fatalf("incorrect comparison states: %+v", diff)
	}
	for _, item := range diff.Items {
		if item.AppID == "locked" && item.InstallBlockedReason == "" {
			t.Fatal("local lock must block migration")
		}
	}
}

func TestCompareAppVersions(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		want  int
		known bool
	}{
		{"v1.2", "1, 2, 0, 0", 0, true},
		{"2.1.0-rc.9", "2.1.0-rc.10", -1, true},
		{"2.1.0-rc.10", "2.1.0", -1, true},
		{"2.1.0+abc", "2.1.0", 0, true},
		{"", "2.1", 0, false},
		{"latest", "latest", 0, false},
	} {
		if got, known := CompareAppVersions(tc.a, tc.b); got != tc.want || known != tc.known {
			t.Errorf("CompareAppVersions(%q, %q) = %d, %t", tc.a, tc.b, got, known)
		}
	}
}
