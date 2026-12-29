package service

import (
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/syncer"
)

func legacyFeishuSnapshot() model.MachineManifest {
	const publisher = "Beijing Feishu Technology Co., Ltd."
	const signer = "Feishu Ltd."
	return model.MachineManifest{MachineID: "legacy-peer", OS: "windows", Arch: "amd64", Apps: []model.AppEntry{
		{AppID: "beijingfeishutec.飞书", DisplayName: "飞书", PEProductName: "Feishu Launcher", Version: "8.11.11",
			ExeName: "Feishu.exe", InstallKind: model.InstallKindInstaller, Publisher: publisher, SignerSubject: signer, ActuallyUsed: true},
		{AppID: "beijingfeishutec.feishu", DisplayName: "Feishu", PEProductName: "Feishu", Version: "8.11.0.42",
			ExeName: "feishu.exe", InstallKind: model.InstallKindUnknown, Publisher: publisher, SignerSubject: signer, ActuallyUsed: true},
	}}
}

func TestComparisonRecommendsOnlyInstallerFromLegacyFeishuSnapshot(t *testing.T) {
	remote := legacyFeishuSnapshot()
	launcher, payload := remote.Apps[0], remote.Apps[1]
	remote.Apps[0], remote.Apps[1] = payload, launcher
	s := testService(t)
	if _, err := syncer.SaveLocalManifest(s.peerCacheDir(), remote); err != nil {
		t.Fatal(err)
	}
	diff, err := s.CompareWithMachine(remote.MachineID)
	if err != nil || diff.MissingCount != 1 || diff.AmbiguousCount != 0 || len(diff.Items) != 1 {
		t.Fatalf("legacy snapshot did not produce a single recommendation: %+v / %v", diff, err)
	}
	got := diff.Items[0]
	if got.AppID != launcher.AppID || got.RemoteVersion != launcher.Version || !eligibleItem(got) ||
		got.InstallChannel != "winget_manifest" || got.RemoteApp.Source.WingetID != "ByteDance.Feishu" {
		t.Fatalf("legacy snapshot picked the wrong installation record: %+v", got)
	}
	if _, err := s.PrepareInstall(t.Context(), remote.MachineID, []string{launcher.AppID, payload.AppID}, ""); err == nil {
		t.Fatal("an old selection could still submit the launcher and payload together")
	}

	launcher.InstallPath, launcher.DiscoverySource = `D:\Feishu`, "registry"
	payload.InstallPath, payload.DiscoverySource = `D:\Feishu\app`, "muicache"
	fresh := remote
	fresh.Apps = []model.AppEntry{launcher, payload}
	freshDiff := s.planComparisonLocked(syncer.ShareableManifest(fresh))
	if len(freshDiff.Items) != 1 || !samePlan(got, freshDiff.Items[0]) {
		t.Fatalf("fresh and legacy snapshots offered different installs: %+v", freshDiff)
	}
	for _, installed := range fresh.Apps {
		s.lastScan.Manifest.Apps = []model.AppEntry{installed}
		if diff := s.planComparisonLocked(remote); diff.MissingCount != 0 || len(diff.Items) != 0 {
			t.Fatalf("already installed Feishu was offered when only %s was detected: %+v", installed.PEProductName, diff)
		}
	}
}

func TestComparisonBlocksUnresolvedMatchesToTheSameWinGetPackage(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(apps []model.AppEntry)
	}{
		{"different release series", func(apps []model.AppEntry) { apps[1].Version = "8.10.0.42" }},
		{"different installation paths", func(apps []model.AppEntry) {
			apps[0].InstallPath, apps[1].InstallPath = `D:\Feishu`, `E:\Feishu\app`
		}},
		{"separately installed payload", func(apps []model.AppEntry) { apps[1].InstallKind = model.InstallKindInstaller }},
		{"different signer", func(apps []model.AppEntry) { apps[1].SignerSubject = "Different Company Ltd." }},
		{"different catalog channels", func(apps []model.AppEntry) {
			apps[0].Source = model.SourceInfo{Kind: "winget", WingetID: "bytedance.feishu", ResolvedBy: "winget_registration"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := testService(t)
			remote := legacyFeishuSnapshot()
			tc.edit(remote.Apps)
			if _, err := syncer.SaveLocalManifest(s.peerCacheDir(), remote); err != nil {
				t.Fatal(err)
			}
			diff, err := s.CompareWithMachine(remote.MachineID)
			if err != nil || diff.MissingCount != 2 || len(diff.Items) != 2 {
				t.Fatalf("unresolved records should stay visible: %+v / %v", diff, err)
			}
			for _, item := range diff.Items {
				if eligibleItem(item) || !strings.Contains(item.InstallBlockedReason, "同一个 WinGet 安装包") {
					t.Fatalf("conflicting selection was not disabled with a reason: %+v", item)
				}
				if _, err := s.PrepareInstall(t.Context(), remote.MachineID, []string{item.AppID}, ""); err == nil {
					t.Fatalf("install review accepted the blocked entry %s", item.AppID)
				}
			}
		})
	}
}

func TestComparisonKeepsDifferentProductsAndParallelReleases(t *testing.T) {
	remote := legacyFeishuSnapshot()
	figma := model.AppEntry{AppID: "figma", DisplayName: "Figma", PEProductName: "Figma", ExeName: "Figma.exe",
		Version: "126.9.10", Publisher: "Figma, Inc.", InstallKind: model.InstallKindInstaller}
	cad := model.AppEntry{AppID: "autocad-2024", DisplayName: "Autodesk AutoCAD 2024", PEProductName: "AutoCAD", ExeName: "acad.exe",
		Version: "24.3.171.0", Publisher: "Autodesk", InstallKind: model.InstallKindInstaller,
		Source: model.SourceInfo{Kind: "official_web", HomepageURL: "https://www.autodesk.com/products/autocad/overview"}}
	newCAD := cad
	newCAD.AppID, newCAD.DisplayName, newCAD.Version = "autocad-2025", "Autodesk AutoCAD 2025", "25.0.58.0"
	remote.Apps = append(remote.Apps, figma, cad, newCAD)
	diff := testService(t).planComparisonLocked(remote)
	if diff.MissingCount != 4 || len(diff.Items) != 4 {
		t.Fatalf("independent products or versions were lost: %+v", diff)
	}
	for _, item := range diff.Items {
		if !eligibleItem(item) {
			t.Fatalf("a separate product or a parallel release was unavailable: %+v", item)
		}
	}
}
