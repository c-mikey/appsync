package installer

import (
	"context"
	"os"

	"golang.org/x/sys/unix"
)

func prepareInstallDirectory(_ context.Context, staged, _ string) (string, func(), error) {
	return staged, func() {}, nil
}

func statInstallDirectory(path string) (os.FileInfo, error) {
	return os.Lstat(path)
}

func moveFreshInstallDirectory(ctx context.Context, from, to string) error {
	return moveInstallDirectory(ctx, from, to)
}

func moveInstallDirectory(ctx context.Context, from, to string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.RenamexNp(from, to, unix.RENAME_EXCL); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
