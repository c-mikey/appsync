//go:build windows || darwin

package service

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/vault"
)

func TestInstallAddsOnlyChosenDirectoryAndKeepsDefault(t *testing.T) {
	s := testService(t)
	cfg, err := s.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.PortableDirs = nil
	cfg.MachineName = "Already updated"
	cfg.EncryptedGitHubToken = "unchanged"
	cfg.EnableCloudLinkClip = true
	if err := s.store.SaveRaw(cfg); err != nil {
		t.Fatal(err)
	}
	// macOS exposes its temporary directory through /var -> /private/var.
	// The selected directory must be a real path, with no linked ancestors.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(dir, "data", "portable-apps")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "relative", filepath.Join(dir, "missing"), file} {
		if _, err := s.AddPortableDirectory(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	for range 2 {
		pub, err := s.AddPortableDirectory(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(pub.PortableDirs, []string{s.defaultPortableRoot(), dir}) {
			t.Fatal(pub.PortableDirs)
		}
	}
	got, err := s.store.Load()
	if err != nil || got.EncryptedGitHubToken != cfg.EncryptedGitHubToken || got.MachineName != cfg.MachineName || !got.EnableCloudLinkClip {
		t.Fatal("folder write overwrote other settings", err)
	}
}

func TestInstallReviewMarksEveryCollidingPortableTarget(t *testing.T) {
	rows := []InstallReviewItem{{ChooseRoot: true, Target: "folder/Red_Tool"}, {ChooseRoot: true, Target: "folder/red_tool"}, {ChooseRoot: true, Target: "folder/Red_Tool"}, {ChooseRoot: true, Target: "folder/other"}, {Target: "folder/other"}}
	markConflictingPortableTargets(rows)
	for i, r := range rows {
		if (i < 3) != (r.Reason != "") {
			t.Fatal(rows)
		}
	}
}

func TestPrivateRestoreBoundToConfiguredRepository(t *testing.T) {
	a := model.AppEntry{InstallKind: model.InstallKindPortable, Version: "1.0", BackupAsset: &model.BackupAsset{AssetName: "tool.zip", AssetID: 123, ReleaseTag: vault.DefaultVaultTag, SHA256: strings.Repeat("a", 64), SizeBytes: 42, Version: "1.0", APIURL: "https://api.github.com/repos/my/backup/releases/assets/123"}}
	for _, tc := range []struct {
		repo, token string
		valid       bool
	}{
		{"https://github.com/my/backup.git", "local", true},
		{"git@github.com:MY/BACKUP.git", "local", true},
		{"https://github.com/my/backup.git", "", false},
		{"https://github.com/their/backup.git", "local", false},
	} {
		row := InstallReviewItem{}
		preparePrivateVault(&row, a, tc.repo, tc.token)
		if tc.valid != (row.Reason == "") || tc.valid && row.Digest != a.BackupAsset.SHA256 {
			t.Fatal(tc.repo, row)
		}
	}
	a.BackupAsset.AssetID++
	row := InstallReviewItem{}
	preparePrivateVault(&row, a, "https://github.com/my/backup.git", "local")
	if row.Reason == "" {
		t.Fatal("accepted a different asset ID")
	}
}
