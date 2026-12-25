package installer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// retainPortableData copies old files missing from the release and keeps
// existing configuration and data on name conflicts.
func retainPortableData(ctx context.Context, oldDir, stagedDir string) error {
	return filepath.WalkDir(oldDir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(oldDir, path)
		if err != nil || relative == "." {
			return err
		}
		mode, err := entry.Info()
		if err != nil {
			return err
		}
		if !mode.IsDir() && !mode.Mode().IsRegular() {
			return fmt.Errorf("旧安装目录存在链接或特殊文件：%s", relative)
		}
		target := filepath.Join(stagedDir, relative)
		info, err := os.Lstat(target)
		switch {
		case err == nil:
			if mode.IsDir() != info.IsDir() {
				return fmt.Errorf("新旧文件类型冲突：%s", relative)
			}
			if mode.IsDir() || !isPortableUserData(relative) {
				return nil
			}
		case !os.IsNotExist(err):
			return err
		}
		if mode.IsDir() {
			return os.Mkdir(target, mode.Mode().Perm()|0o700)
		}
		oldFile, err := os.Open(path)
		if err != nil {
			return err
		}
		defer oldFile.Close()
		newFile, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode.Mode().Perm()|0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(newFile, contextReader{ctx: ctx, reader: oldFile})
		return errors.Join(err, newFile.Close())
	})
}

func isPortableUserData(relative string) bool {
	parts := strings.Split(strings.ToLower(relative), string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		switch part {
		case "data", "userdata", "user-data", "profiles", "settings", "config":
			return true
		}
	}
	name := parts[len(parts)-1]
	switch name {
	case "config.json", "settings.json", "preferences.json", "config.toml", "settings.toml", "config.yaml", "settings.yaml":
		return true
	}
	switch filepath.Ext(name) {
	case ".ini", ".cfg", ".conf", ".sqlite", ".sqlite3", ".db":
		return true
	}
	return false
}
