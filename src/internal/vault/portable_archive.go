package vault

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

type PortableArchive struct {
	dir   string
	files []string
}

// PlanPortableArchive selects program files. Portable programs may store user data alongside them.
func PlanPortableArchive(dir string) (*PortableArchive, error) {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return nil, errors.New("软件目录不可用")
	}
	plan := &PortableArchive{dir: dir}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == dir {
			return nil
		}
		name := strings.ToLower(entry.Name())
		if entry.IsDir() {
			if privateAppDir(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if portableProgramFile(filepath.ToSlash(rel), name) {
			plan.files = append(plan.files, rel)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(plan.files) == 0 {
		return nil, errors.New("没有符合分享范围的软件程序文件")
	}
	return plan, nil
}

func privateAppDir(name string) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	switch name {
	case "appdata", "user data", "userdata", "user_data", "profile", "profiles", "data", "settings", "config", "configs", "cache", "logs", "documents", "downloads", "backups", "sessions", "plugins":
		return true
	}
	return false
}

func portableProgramFile(path, name string) bool {
	if strings.HasPrefix(name, ".") {
		return false
	}
	path = strings.ToLower(path)
	if strings.HasPrefix(path, "contents/macos/") && filepath.Ext(name) == "" || path == "contents/info.plist" || name == "icudtl.dat" {
		return true
	}
	switch filepath.Ext(name) {
	case ".exe", ".dll", ".dylib", ".so", ".pak", ".asar", ".node", ".wasm", ".rcc", ".qm", ".mui":
		return true
	}
	switch name {
	case "snapshot_blob.bin", "v8_context_snapshot.bin", "vk_swiftshader_icd.json":
		return true
	}
	return false
}

func (p *PortableArchive) WriteZIP(w io.Writer) error {
	root, err := os.OpenRoot(p.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	archive := zip.NewWriter(w)
	for _, rel := range p.files {
		if err := writePortableFile(archive, root, rel); err != nil {
			_ = archive.Close()
			return err
		}
	}
	return archive.Close()
}

func writePortableFile(archive *zip.Writer, root *os.Root, rel string) error {
	info, err := root.Lstat(rel)
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("打包期间程序文件已改变: %s", rel)
	}
	file, err := root.Open(rel)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return fmt.Errorf("打包期间程序文件已改变: %s", rel)
	}
	entry, err := zip.FileInfoHeader(info)
	if err != nil {
		return err
	}
	entry.Name = filepath.ToSlash(rel)
	entry.Method = zip.Deflate
	w, err := archive.CreateHeader(entry)
	if err != nil {
		return err
	}
	_, err = io.Copy(w, file)
	return err
}
