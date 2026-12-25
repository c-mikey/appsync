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
	err = commitInstallDirectory(t.Context(), staged, dest, false)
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

func TestWindowsDirectorySwapPreservesRollbackWhenTargetReappears(t *testing.T) {
	root := t.TempDir()
	staged, dest := filepath.Join(root, "staged"), filepath.Join(root, "dest")
	for _, dir := range []string{staged, dest} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(dest, "entry"), []byte("original"))
	from, err := windowsMovePath(staged)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := windows.CreateFile(from, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(lock)
	result := make(chan error, 1)
	go func() { result <- commitInstallDirectory(t.Context(), staged, dest, true) }()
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
	backups, err := filepath.Glob(filepath.Join(root, ".appsync-rollback-*", "dest", "entry"))
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one preserved rollback directory: %v (%v)", backups, err)
	}
	if data, err := os.ReadFile(backups[0]); err != nil || string(data) != "original" {
		t.Fatalf("old installation was not preserved: %q (%v)", data, err)
	}
}
