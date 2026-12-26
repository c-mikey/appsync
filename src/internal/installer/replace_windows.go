package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func prepareInstallDirectory(ctx context.Context, staged, dest string) (string, func(), error) {
	readyRoot, err := os.MkdirTemp(filepath.Dir(dest), ".appsync-stage-ready-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(readyRoot) }
	ready := filepath.Join(readyRoot, "payload")
	// Newly extracted files may still be temporarily locked. Wait while
	// the existing installation remains available at its original path.
	if err := moveFreshInstallDirectory(ctx, staged, ready); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("暂存新版失败，尚未开始替换原安装目录：%w", err)
	}
	return ready, cleanup, nil
}

func moveFreshInstallDirectory(ctx context.Context, from, to string) error {
	return moveWindowsInstallDirectory(ctx, from, to, 30*time.Second)
}

func moveInstallDirectory(ctx context.Context, from, to string) error {
	return moveWindowsInstallDirectory(ctx, from, to, 5*time.Second)
}

func moveWindowsInstallDirectory(ctx context.Context, from, to string, wait time.Duration) error {
	fromPath, err := windowsMovePath(from)
	if err != nil {
		return err
	}
	toPath, err := windowsMovePath(to)
	if err != nil {
		return err
	}
	original, err := statInstallDirectory(from)
	if err != nil {
		return err
	}
	if !original.IsDir() || original.Mode()&os.ModeSymlink != 0 {
		return &os.PathError{Op: "move directory", Path: from, Err: os.ErrInvalid}
	}

	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	delay := 50 * time.Millisecond
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// With no replacement flag, the move fails if any target exists,
		// including one created concurrently after the destination check.
		err := windows.MoveFileEx(fromPath, toPath, 0)
		if err == nil {
			return nil
		}
		moveErr := &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
		if !errors.Is(err, windows.ERROR_ACCESS_DENIED) && !errors.Is(err, windows.ERROR_SHARING_VIOLATION) && !errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return moveErr
		}
		if _, err := os.Lstat(to); err == nil {
			return &os.PathError{Op: "move directory", Path: to, Err: os.ErrExist}
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(moveErr, ctx.Err())
		case <-timer.C:
		}
		current, err := statInstallDirectory(from)
		if err != nil || !os.SameFile(original, current) {
			return moveErr
		}
		delay = min(delay*2, 500*time.Millisecond)
	}
}

func statInstallDirectory(path string) (os.FileInfo, error) {
	name, err := windowsMovePath(path)
	if err != nil {
		return nil, err
	}
	// Opening only for metadata preserves sharing and captures the directory
	// ID now. A path-only stat on Windows can resolve the ID later.
	handle, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "stat", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	defer file.Close()
	return file.Stat()
}

func windowsMovePath(path string) (*uint16, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(absolute, `\\?\`) && !strings.HasPrefix(absolute, `\\.\`) {
		if unc, ok := strings.CutPrefix(absolute, `\\`); ok {
			absolute = `\\?\UNC\` + unc
		} else {
			absolute = `\\?\` + absolute
		}
	}
	return windows.UTF16PtrFromString(absolute)
}
