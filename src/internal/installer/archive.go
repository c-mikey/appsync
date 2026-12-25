//go:build windows || darwin

package installer

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func validateArchive(ctx context.Context, files []*zip.File, allowLinks bool) error {
	const maxUnpacked = 12 << 30
	var size uint64
	seen := make(map[string]bool, len(files))
	links := make(map[string]bool)
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := strings.TrimSuffix(file.Name, "/")
		if !safeArchiveName(name) {
			return fmt.Errorf("压缩包包含无法安全使用的路径 %q", file.Name)
		}
		key := strings.ToLower(name)
		if seen[key] {
			return fmt.Errorf("压缩包包含重复路径 %q", file.Name)
		}
		seen[key] = true
		mode := file.Mode()
		switch {
		case mode.IsDir(), mode.IsRegular():
		case allowLinks && mode&fs.ModeSymlink != 0:
			links[key] = true
			reader, err := file.Open()
			if err != nil {
				return err
			}
			target, err := io.ReadAll(io.LimitReader(reader, 4097))
			reader.Close()
			relative := string(target)
			if err != nil || len(target) > 4096 || relative == "" || path.IsAbs(relative) ||
				strings.ContainsAny(relative, "\\:\x00") || !filepath.IsLocal(filepath.FromSlash(path.Join(path.Dir(name), relative))) {
				return fmt.Errorf("压缩包包含无效的链接 %q", file.Name)
			}
		default:
			return fmt.Errorf("压缩包包含不支持的文件类型 %q", file.Name)
		}
		if file.UncompressedSize64 > maxUnpacked-size {
			return errors.New("压缩包解压体积超过限制")
		}
		size += file.UncompressedSize64
	}
	if len(links) > 0 {
		for name := range seen {
			for ancestor := path.Dir(name); ancestor != "."; ancestor = path.Dir(ancestor) {
				if links[ancestor] {
					return fmt.Errorf("压缩包中的文件位于链接下 %q", name)
				}
			}
		}
	}
	return nil
}

func safeArchiveName(name string) bool {
	if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "\\:\x00") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if strings.TrimRight(part, " .") != part {
			return false
		}
	}
	return true
}

func unpackArchive(ctx context.Context, archive, dest string) error {
	reader, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	if err := validateArchive(ctx, reader.File, false); err != nil {
		return err
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, file := range reader.File {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := filepath.FromSlash(strings.TrimSuffix(file.Name, "/"))
		if file.Mode().IsDir() {
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		src, err := file.Open()
		if err != nil {
			return err
		}
		dst, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, file.Mode().Perm()|0o600)
		if err != nil {
			src.Close()
			return err
		}
		_, copyErr := io.Copy(dst, contextReader{ctx: ctx, reader: src})
		src.Close()
		if err := errors.Join(copyErr, dst.Close()); err != nil {
			return err
		}
	}
	return nil
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}
