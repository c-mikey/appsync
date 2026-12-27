package installer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsDirectoryMoveRetriesSharingLock(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	if err := os.Mkdir(staged, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(staged, "entry"), []byte("new"))
	from, err := windowsMovePath(staged)
	if err != nil {
		t.Fatal(err)
	}
	to, err := windowsMovePath(dest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(from, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.MoveFileEx(from, to, 0); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		windows.CloseHandle(lock)
		t.Fatalf("fixture did not block a direct move: %v", err)
	}
	released := make(chan error, 1)
	time.AfterFunc(180*time.Millisecond, func() { released <- windows.CloseHandle(lock) })
	_, err = deployInstallDirectory(t.Context(), staged, dest, false)
	if unlockErr := <-released; unlockErr != nil {
		t.Fatal(unlockErr)
	}
	if err != nil {
		t.Fatalf("move did not recover after the temporary sharing lock cleared: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "entry")); err != nil || string(contents) != "new" {
		t.Fatalf("staged contents were not installed: %q (%v)", contents, err)
	}
}

func TestWindowsDirectoryMoveCannotReplaceExistingTarget(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	if err := os.Mkdir(staged, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if err := moveInstallDirectory(t.Context(), staged, dest); err == nil {
		t.Fatal("move replaced a directory at the destination")
	}
	if after, err := os.Stat(dest); err != nil || !os.SameFile(before, after) {
		t.Fatalf("destination directory changed: %v", err)
	}
}

func TestWindowsUpgradeWaitsForStagingWithOriginalAvailable(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	for _, dir := range []string{staged, dest} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("original"))
	writeFixture(t, filepath.Join(staged, "entry"), []byte("new"))
	unlock := lockWindowsStagedDirectory(t, staged)

	result := make(chan error, 1)
	go func() {
		_, err := deployInstallDirectory(t.Context(), staged, dest, true)
		result <- err
	}()
	waitForWindowsReadyStage(t, root)

	deadline := time.Now().Add(5200 * time.Millisecond)
	for time.Now().Before(deadline) {
		if contents, err := os.ReadFile(filepath.Join(dest, "entry")); err != nil || string(contents) != "original" {
			t.Fatalf("the installed entry became unavailable while staging was locked: %q (%v)", contents, err)
		}
		select {
		case err := <-result:
			t.Fatalf("replacement finished before the staging lock was released: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
	unlock()
	if err := <-result; err != nil {
		t.Fatalf("replacement failed after the staging lock was released: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "entry")); err != nil || string(contents) != "new" {
		t.Fatalf("new entry was not installed: %q (%v)", contents, err)
	}
}

func TestWindowsUpgradeRejectsDirectoryChangedDuringStaging(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	for _, dir := range []string{staged, dest} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("original"))
	writeFixture(t, filepath.Join(staged, "entry"), []byte("new"))
	unlock := lockWindowsStagedDirectory(t, staged)

	result := make(chan error, 1)
	go func() {
		_, err := deployInstallDirectory(t.Context(), staged, dest, true)
		result <- err
	}()
	waitForWindowsReadyStage(t, root)

	if err := os.Rename(dest, filepath.Join(root, "previous")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("occupied"))
	unlock()
	if err := <-result; err == nil || !strings.Contains(err.Error(), "原安装目录已变更") {
		t.Fatalf("expected a refusal after the directory changed: %v", err)
	}
	if contents, err := os.ReadFile(filepath.Join(dest, "entry")); err != nil || string(contents) != "occupied" {
		t.Fatalf("the replacement target was changed: %q (%v)", contents, err)
	}
}

func TestWindowsDirectorySwapPreservesRollbackWhenTargetReappears(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	for _, dir := range []string{staged, dest} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("original"))
	old, err := statInstallDirectory(dest)
	if err != nil {
		t.Fatal(err)
	}
	lockWindowsStagedDirectory(t, staged)
	result := make(chan error, 1)
	go func() {
		_, err := replaceInstallDirectory(t.Context(), staged, dest, old)
		result <- err
	}()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Lstat(dest); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the old directory was not moved into rollback storage")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.Mkdir(dest, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("occupied"))
	if err := <-result; err == nil || !strings.Contains(err.Error(), "原版保存在") {
		t.Fatalf("expected a recovery path for the blocked rollback: %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(dest, "entry")); err != nil || string(data) != "occupied" {
		t.Fatalf("another program's target was overwritten: %q (%v)", data, err)
	}
	backups, err := filepath.Glob(filepath.Join(root, ".appsync-stage-backup-*", "dest", "entry"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one preserved rollback directory: %v (%v)", backups, err)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || string(data) != "original" {
		t.Fatalf("old installation was not preserved: %q (%v)", data, err)
	}
}

func lockWindowsStagedDirectory(t *testing.T, staged string) func() {
	t.Helper()
	from, err := windowsMovePath(staged)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(from, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	unlock := func() {
		if lock != windows.InvalidHandle {
			if err := windows.CloseHandle(lock); err != nil {
				t.Error(err)
			}
			lock = windows.InvalidHandle
		}
	}
	t.Cleanup(unlock)
	return unlock
}

func waitForWindowsReadyStage(t *testing.T, root string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		dirs, err := filepath.Glob(filepath.Join(root, ".appsync-stage-ready-*"))
		if err != nil {
			t.Fatal(err)
		}
		if len(dirs) == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the replacement did not start preparing the staged directory")
}
