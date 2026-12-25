package syncer

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
)

func TestCloudCommitExcludesPairingAndPreviouslyStagedFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	ctx := context.Background()
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	repo := filepath.Join(base, "cloud")
	if output, err := runGit(ctx, base, "init", "--bare", "-b", "main", remote); err != nil {
		t.Fatalf("git init: %v, %s", err, output)
	}
	local := model.MachineManifest{MachineID: "local", Apps: []model.AppEntry{{AppID: "app", DisplayName: "App"}}}
	if status := SyncWithGitHub(ctx, repo, remote, local); !status.Success {
		t.Fatal(status.Message)
	}
	if _, err := SaveLocalManifest(repo, model.MachineManifest{MachineID: "paired"}); err != nil {
		t.Fatal(err)
	}
	if out, err := runGit(ctx, repo, "add", "--", "machines/paired.json"); err != nil {
		t.Fatalf("stage: %v, %s", err, out)
	}
	local.Apps[0].Version = "2"
	if status := SyncWithGitHub(ctx, repo, remote, local); !status.Success {
		t.Fatal(status.Message)
	}
	files, err := runGit(ctx, remote, "ls-tree", "--name-only", "-r", "main")
	if err != nil || files != "machines/local.json\nschema-version.json" {
		t.Fatalf("unexpected cloud tree %q: %v", files, err)
	}
	staged, err := runGit(ctx, repo, "diff", "--cached", "--name-only")
	if err != nil || !strings.Contains(staged, "machines/paired.json") {
		t.Fatalf("unrelated existing stage changed: %q, %v", staged, err)
	}
}

func TestShareableManifestKeepsOnlyPortableSourceMetadata(t *testing.T) {
	m := model.MachineManifest{Apps: []model.AppEntry{
		{AppID: "cloud", InstallPath: `C:\Users\test\App`, LastSeenAt: "secret-time", Usage: model.UsageSignals{UserAssistRuns: 8},
			Source: model.SourceInfo{Kind: "cloud_share", ShareCode: "abcd", DownloadPageURL: "https://pan.baidu.com/s/test"}},
		{AppID: "ai", Source: model.SourceInfo{GitHubRepo: "example/app", ResolvedBy: "ai:codex_cli", HomepageURL: "https://example.org/download?auth=private"}},
		{AppID: "ignored", UserState: model.StateIgnored},
		{AppID: "missing", LocationUnavailable: true},
	}}
	got := ShareableManifest(m)
	if len(got.Apps) != 2 {
		t.Fatalf("unexpected shared app count %d", len(got.Apps))
	}
	cloud := got.Apps[0]
	if cloud.InstallPath != "" || cloud.LastSeenAt != "" || cloud.Usage.UserAssistRuns != 0 || cloud.Source.ShareCode != "" || cloud.Source.DownloadPageURL != "" {
		t.Fatalf("private fields remain: %+v", cloud)
	}
	ai := got.Apps[1]
	if ai.Source.ResolvedBy != "ai_unconfirmed" || ai.Source.GitHubRepo != "example/app" || ai.Source.HomepageURL != "" {
		t.Fatalf("unexpected source state %+v", ai.Source)
	}
	if m.Apps[0].Source.ShareCode != "abcd" {
		t.Fatal("sharing modified the local manifest")
	}
}
