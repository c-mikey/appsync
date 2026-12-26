//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type installBackup struct {
	path     string
	original os.FileInfo
}

func (b *installBackup) discard() error {
	if b == nil {
		return nil
	}
	current, err := statInstallDirectory(b.path)
	if err != nil {
		return err
	}
	if !os.SameFile(b.original, current) {
		return errors.New("旧版备份目录已变更")
	}
	if err := os.RemoveAll(b.path); err != nil {
		return err
	}
	return os.Remove(filepath.Dir(b.path))
}

type installRecoveryError struct {
	path string
	err  error
}

func (e *installRecoveryError) Error() string {
	return fmt.Sprintf("替换失败，原版保存在 %s：%v", e.path, e.err)
}

func (e *installRecoveryError) Unwrap() error { return e.err }

func commitInstallDirectory(ctx context.Context, staged, dest string, allowReplace bool) error {
	backup, err := deployInstallDirectory(ctx, staged, dest, allowReplace)
	if err == nil {
		_ = backup.discard()
	}
	return err
}

// deployInstallDirectory completes the swap or restores the previous directory.
// After a successful swap the caller owns the previous installation.
func deployInstallDirectory(ctx context.Context, staged, dest string, allowReplace bool) (*installBackup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	old, err := statInstallDirectory(dest)
	if os.IsNotExist(err) {
		if allowReplace {
			return nil, fmt.Errorf("原安装目录已移除，请重新扫描后确认：%s", dest)
		}
		return nil, moveFreshInstallDirectory(ctx, staged, dest)
	}
	if err != nil {
		return nil, err
	}
	if !allowReplace || !old.IsDir() || old.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("目标目录已存在，无法确认可安全覆盖：%s", dest)
	}

	ready, cleanup, err := prepareInstallDirectory(ctx, staged, dest)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	return replaceInstallDirectory(ctx, ready, dest, old)
}

func replaceInstallDirectory(ctx context.Context, ready, dest string, old os.FileInfo) (*installBackup, error) {
	// The scanner excludes staging directories from the application inventory.
	backup, err := os.MkdirTemp(filepath.Dir(dest), ".appsync-stage-backup-"+safeFileName(filepath.Base(dest))+"-")
	if err != nil {
		return nil, err
	}
	preserve := false
	defer func() {
		if !preserve {
			_ = os.Remove(backup)
		}
	}()
	previous := filepath.Join(backup, filepath.Base(dest))
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	current, err := statInstallDirectory(dest)
	if err != nil || !os.SameFile(old, current) {
		return nil, fmt.Errorf("原安装目录已变更，请重新扫描后确认：%s", dest)
	}
	if err := moveInstallDirectory(ctx, dest, previous); err != nil {
		return nil, fmt.Errorf("无法暂存旧版，应用可能正在使用：%w", err)
	}
	swapCtx := context.WithoutCancel(ctx)
	if err := moveInstallDirectory(swapCtx, ready, dest); err != nil {
		if restoreErr := moveInstallDirectory(swapCtx, previous, dest); restoreErr != nil {
			preserve = true
			return nil, &installRecoveryError{path: previous, err: errors.Join(err, restoreErr)}
		}
		return nil, fmt.Errorf("替换失败，已恢复旧版：%w", err)
	}
	preserve = true
	return &installBackup{path: previous, original: old}, nil
}
