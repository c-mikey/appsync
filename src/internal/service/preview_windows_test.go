package service

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"github.com/appsync-project/appsync/internal/watcher"
)

func TestManualPreviewRejectsSameNameSameSizeReplacement(t *testing.T) {
	s := testService(t)
	fn, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(fn)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "ExampleApplication.exe")
	if err := os.WriteFile(p, data, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	insp, err := s.InspectExePath(t.Context(), p)
	if err != nil || insp.ConfirmationID == "" {
		t.Fatal(err)
	}
	if _, err := s.ConfirmManualEnroll(t.Context(), "not-the-review", "Tool"); err == nil {
		t.Fatal("accepted stale preview")
	}
	data[len(data)-1] ^= 1
	if err := os.WriteFile(p, data, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ConfirmManualEnroll(t.Context(), insp.ConfirmationID, "Tool"); err == nil || !strings.Contains(err.Error(), "预览") {
		t.Fatal("file changed after preview", err)
	}
	if _, err := s.ConfirmManualEnroll(t.Context(), insp.ConfirmationID, "Tool"); err == nil {
		t.Fatal("consumed preview accepted twice")
	}
	if records, err := watcher.ReadManualRecords(s.store.DataDir()); err != nil || len(records) > 0 {
		t.Fatal("changed file saved", err)
	}
}

func TestBackupReviewPinsFileSetAndDoesNotContactNetwork(t *testing.T) {
	a := model.AppEntry{AppID: "Portable.Tool", DisplayName: "Tool", Version: "1.0", ExeName: "Tool.exe", InstallKind: model.InstallKindPortable}
	s := testService(t, a)
	cfg, err := s.store.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.SyncRepoURL = "https://github.com/example/private.git"
	cfg.EncryptedGitHubToken = "never-used"
	cfg.PortableDirs = nil
	if err := s.store.SaveRaw(cfg); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.defaultPortableRoot(), "Tool")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "Tool.exe")
	if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "private.json"), []byte("secret"), 0600); err != nil {
		t.Fatal(err)
	}
	s.localMeta[a.AppID] = scanner.LocalAppMeta{AppID: a.AppID, RawExePath: path, RawInstallDir: dir, InstallKind: a.InstallKind}
	scope, err := s.GetBackupScope(t.Context(), a.AppID)
	if err != nil || scope.ConfirmationID == "" || scope.Files != 1 || scope.Bytes != 7 {
		t.Fatal(scope, err)
	}
	if _, err := s.takeBackupReview("other", scope.ConfirmationID); err == nil {
		t.Fatal("review consumed for unrelated application")
	}
	plan, err := s.takeBackupReview(a.AppID, scope.ConfirmationID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.takeBackupReview(a.AppID, scope.ConfirmationID); err == nil {
		t.Fatal("accepted twice")
	}
	if err := os.WriteFile(path, []byte("different version"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := plan.archive.SaveZIP(filepath.Join(t.TempDir(), "app.zip")); err == nil {
		t.Fatal("modified entry became eligible for upload")
	}
}
