package syncer

import (
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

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
