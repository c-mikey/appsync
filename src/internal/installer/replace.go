//go:build windows || darwin

package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// commitInstallDirectory moves a fully staged installation into place.
// Once the first rename starts, it completes the swap or restores the
// previous directory even if cancellation arrives during the swap.
func commitInstallDirectory(ctx context.Context, staged, dest string, allowReplace bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	old, err := os.Lstat(dest)
	if os.IsNotExist(err) {
		if allowReplace {
			return fmt.Errorf("原安装目录已移除，请重新扫描后确认：%s", dest)
		}
		return moveInstallDirectory(ctx, staged, dest)
	}
	if err != nil {
		return err
	}
	if !allowReplace || !old.IsDir() || old.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("目标目录已存在，无法确认可安全覆盖：%s", dest)
	}
	backup, err := os.MkdirTemp(filepath.Dir(dest), ".appsync-rollback-"+safeFileName(filepath.Base(dest))+"-")
	if err != nil {
		return err
	}
	preserve := false
	defer func() {
		if !preserve {
			_ = os.RemoveAll(backup)
		}
	}()
	previous := filepath.Join(backup, filepath.Base(dest))
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := moveInstallDirectory(ctx, dest, previous); err != nil {
		return fmt.Errorf("无法暂存旧版，应用可能正在使用：%w", err)
	}
	swapCtx := context.WithoutCancel(ctx)
	if err := moveInstallDirectory(swapCtx, staged, dest); err != nil {
		if restoreErr := moveInstallDirectory(swapCtx, previous, dest); restoreErr != nil {
			preserve = true
			return fmt.Errorf("替换失败，原版保存在 %s：%w", previous, errors.Join(err, restoreErr))
		}
		return fmt.Errorf("替换失败，已恢复旧版：%w", err)
	}
	return nil
}
