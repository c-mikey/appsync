package vault

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	root  fs.FileInfo
	files []portableArchiveFile
}

type portableArchiveFile struct {
	path string
	info fs.FileInfo
}

// PlanPortableArchive selects program files. Portable programs may store user data alongside them.
func PlanPortableArchive(dir string) (*PortableArchive, error) {
	return planPortableArchive(dir, "")
}

// PortableArchiveEntryAllowed checks the same path rules as archive planning
// without walking the application folder or hashing a file.
func PortableArchiveEntryAllowed(dir, entry string) bool {
	_, ok := portableArchiveEntry(dir, entry)
	return ok
}

// PlanPortableAppArchive requires the exact primary executable in the archive.
func PlanPortableAppArchive(dir, entry string) (*PortableArchive, error) {
	relative, ok := portableArchiveEntry(dir, entry)
	if !ok {
		return nil, errors.New("主程序不在可分享的程序文件范围内")
	}
	return planPortableArchive(dir, relative)
}

func portableArchiveEntry(dir, entry string) (string, bool) {
	rel, err := filepath.Rel(dir, entry)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", false
	}
	name := strings.ToLower(filepath.Base(rel))
	if !portableProgramFile(filepath.ToSlash(rel), name) {
		return "", false
	}
	for parent := filepath.Dir(rel); parent != "."; parent = filepath.Dir(parent) {
		if privateAppDir(strings.ToLower(filepath.Base(parent))) {
			return "", false
		}
	}
	return rel, true
}

func openArchiveRoot(dir string) (*os.Root, fs.FileInfo, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, nil, errors.New("软件目录不可用")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	opened, err := root.Stat(".")
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		root.Close()
		return nil, nil, errors.New("软件目录在读取期间已改变")
	}
	return root, opened, nil
}

func planPortableArchive(dir, required string) (*PortableArchive, error) {
	root, dirInfo, err := openArchiveRoot(dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	plan := &PortableArchive{dir: dir, root: dirInfo}
	hasRequired := required == ""
	err = fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if rel == "." {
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
		if portableProgramFile(rel, name) {
			local := filepath.FromSlash(rel)
			info, err := root.Lstat(local)
			if err != nil || !info.Mode().IsRegular() {
				return fmt.Errorf("规划打包时程序文件已改变: %s", rel)
			}
			plan.files = append(plan.files, portableArchiveFile{path: local, info: info})
			hasRequired = hasRequired || local == required || (os.PathSeparator == '\\' && strings.EqualFold(local, required))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if !hasRequired {
		return nil, errors.New("目录中没有清单指定的主程序")
	}
	if len(plan.files) == 0 {
		return nil, errors.New("没有符合分享范围的软件程序文件")
	}
	return plan, nil
}

func privateAppDir(name string) bool {
	name = strings.TrimSpace(name)
	if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "profile ") {
		return true
	}
	switch name {
	case "appdata", "user data", "userdata", "user_data", "user-data", "profile", "profiles", "guest profile", "system profile", "data", "settings",
		"config", "configs", "cache", "logs", "documents", "downloads", "backups", "sessions", "plugins", "extensions", "local storage", "session storage",
		"crashpad", "crashreports", "crashdumps", "workspace", "workspaces":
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
	root, info, err := openArchiveRoot(p.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if !os.SameFile(info, p.root) {
		return errors.New("软件目录在打包前已改变")
	}
	archive := zip.NewWriter(w)
	for _, planned := range p.files {
		if err := writePortableFile(archive, root, planned); err != nil {
			_ = archive.Close()
			return err
		}
	}
	return archive.Close()
}

func sameArchiveFile(expected, current fs.FileInfo) bool {
	return current != nil && current.Mode().IsRegular() && os.SameFile(expected, current) &&
		expected.Size() == current.Size() && expected.ModTime().Equal(current.ModTime())
}

func writePortableFile(archive *zip.Writer, root *os.Root, planned portableArchiveFile) error {
	file, err := openPlannedPortableFile(root, planned)
	if err != nil {
		return err
	}
	defer file.Close()
	entry, err := zip.FileInfoHeader(planned.info)
	if err != nil {
		return err
	}
	entry.Name = filepath.ToSlash(planned.path)
	entry.Method = zip.Deflate
	w, err := archive.CreateHeader(entry)
	if err != nil {
		return err
	}
	if _, err = io.CopyN(w, file, planned.info.Size()); err != nil {
		return err
	}
	return verifyPlannedPortableFile(root, file, planned)
}

func openPlannedPortableFile(root *os.Root, planned portableArchiveFile) (*os.File, error) {
	info, err := root.Lstat(planned.path)
	if err != nil || !sameArchiveFile(planned.info, info) {
		return nil, fmt.Errorf("程序文件已改变: %s", planned.path)
	}
	file, err := root.Open(planned.path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !sameArchiveFile(planned.info, opened) {
		file.Close()
		return nil, fmt.Errorf("程序文件已改变: %s", planned.path)
	}
	return file, nil
}

func verifyPlannedPortableFile(root *os.Root, file *os.File, planned portableArchiveFile) error {
	opened, openedErr := file.Stat()
	current, currentErr := root.Lstat(planned.path)
	if openedErr != nil || currentErr != nil || !sameArchiveFile(planned.info, opened) || !sameArchiveFile(planned.info, current) {
		return fmt.Errorf("程序文件在读取期间已改变: %s", planned.path)
	}
	return nil
}

// PortableArchiveEntrySHA256 hashes only the approved primary file in place.
func PortableArchiveEntrySHA256(ctx context.Context, dir, entry string) (string, error) {
	path, ok := portableArchiveEntry(dir, entry)
	if !ok {
		return "", errors.New("主程序不在可分享的程序文件范围内")
	}
	root, _, err := openArchiveRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	info, err := root.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
		return "", errors.New("主程序不可读取")
	}
	planned := portableArchiveFile{path: path, info: info}
	file, err := openPlannedPortableFile(root, planned)
	if err != nil {
		return "", err
	}
	defer file.Close()
	digest := sha256.New()
	if _, err := io.CopyN(digest, portableContextReader{ctx, file}, info.Size()); err != nil {
		return "", err
	}
	if err := verifyPlannedPortableFile(root, file, planned); err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

type portableContextReader struct {
	ctx context.Context
	io.Reader
}

func (r portableContextReader) Read(buf []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buf)
}
