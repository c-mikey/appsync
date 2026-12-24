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
