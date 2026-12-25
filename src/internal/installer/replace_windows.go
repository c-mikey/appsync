package installer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

func moveInstallDirectory(ctx context.Context, from, to string) error {
	fromPath, err := windowsMovePath(from)
	if err != nil {
		return err
	}
	toPath, err := windowsMovePath(to)
	if err != nil {
		return err
	}
	original, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !original.IsDir() || original.Mode()&os.ModeSymlink != 0 {
		return &os.PathError{Op: "move directory", Path: from, Err: os.ErrInvalid}
	}

	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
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
		current, err := os.Lstat(from)
		if err != nil || !os.SameFile(original, current) {
			return moveErr
		}
		delay = min(delay*2, 500*time.Millisecond)
	}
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
