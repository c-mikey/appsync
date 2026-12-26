package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const maxPortableReceiptSize = 4 << 20

type portablePackageReceipt struct {
	Repository string
	Version    string
	Files      map[string]string
}

// Keep receipts beside AppSync's download state. The application directory
// is the unit of transfer and vault backup.
func portableReceiptPath(downloadRoot, dest string) string {
	root, err := filepath.EvalSymlinks(downloadRoot)
	if err != nil || !filepath.IsAbs(root) {
		return ""
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return ""
	}
	dest = filepath.Join(parent, filepath.Base(dest))
	dir := filepath.Join(root, ".appsync-stage-records")
	if rel, err := filepath.Rel(dest, dir); err == nil && filepath.IsLocal(rel) {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil && !strings.EqualFold(dir, resolved) ||
		err != nil && !os.IsNotExist(err) {
		return ""
	}
	key := sha256.Sum256([]byte(strings.ToLower(dest)))
	return filepath.Join(dir, hex.EncodeToString(key[:])+".json")
}

func collectPortableReceipt(ctx context.Context, staged, repository, version string) *portablePackageReceipt {
	receipt := &portablePackageReceipt{Repository: repository, Version: version, Files: make(map[string]string)}
	budget := maxPortableReceiptSize / 2
	err := filepath.WalkDir(staged, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return ctx.Err()
		}
		relative, err := filepath.Rel(staged, path)
		if err != nil {
			return err
		}
		budget -= len(relative) + sha256.Size*2 + 10
		if budget < 0 {
			return fs.SkipAll
		}
		digest, err := portableDigest(ctx, path)
		if err != nil {
			return err
		}
		receipt.Files[portableFileKey(relative)] = digest
		return nil
	})
	if err != nil || budget < 0 || len(receipt.Files) == 0 {
		return nil
	}
	return receipt
}

func readPortableReceipt(path, repository, version string) *portablePackageReceipt {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxPortableReceiptSize {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, maxPortableReceiptSize+1))
	if err != nil || len(raw) > maxPortableReceiptSize {
		return nil
	}
	var receipt portablePackageReceipt
	if json.Unmarshal(raw, &receipt) != nil || receipt.Repository != repository || !sameReleaseVersion(receipt.Version, version) {
		return nil
	}
	return &receipt
}

func savePortableReceipt(path string, receipt *portablePackageReceipt) {
	if path == "" || receipt == nil {
		return
	}
	raw, err := json.Marshal(receipt)
	if err != nil || len(raw) > maxPortableReceiptSize {
		return
	}
	dir := filepath.Dir(path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || !strings.EqualFold(dir, resolved) {
		return
	}
	file, err := os.CreateTemp(dir, ".receipt-")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, err = file.Write(raw)
	if errors.Join(err, file.Close()) == nil {
		_ = os.Rename(file.Name(), path)
	}
}

func portableFileKey(path string) string {
	return strings.ToLower(filepath.ToSlash(path))
}

func portableDigest(ctx context.Context, path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, contextReader{ctx: ctx, reader: file}); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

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
	case "bookmarks.json", "config.json", "settings.json", "preferences.json", "config.toml", "settings.toml", "config.yaml", "settings.yaml":
		return true
	}
	switch filepath.Ext(name) {
	case ".ini", ".cfg", ".conf", ".sqlite", ".sqlite3", ".db":
		return true
	}
	return false
}

var (
	streamAPI       = windows.NewLazySystemDLL("kernel32.dll")
	findFirstStream = streamAPI.NewProc("FindFirstStreamW")
	findNextStream  = streamAPI.NewProc("FindNextStreamW")
)

// The data copy and receipts only describe the default stream. Keep the
// original if any file or directory has additional NTFS streams.
func hasNamedStream(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	var data struct {
		size int64
		name [windows.MAX_PATH + 36]uint16
	}
	h, _, firstErr := findFirstStream.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&data)), 0)
	if windows.Handle(h) == windows.InvalidHandle {
		if firstErr == windows.ERROR_HANDLE_EOF {
			return false, nil
		}
		return false, firstErr
	}
	defer windows.FindClose(windows.Handle(h))
	if windows.UTF16ToString(data.name[:]) != "::$DATA" {
		return true, nil
	}
	found, _, nextErr := findNextStream.Call(h, uintptr(unsafe.Pointer(&data)))
	if found != 0 {
		return true, nil
	}
	if nextErr != windows.ERROR_HANDLE_EOF {
		return false, nextErr
	}
	return false, nil
}

// Compare against the actual backup after verification, including files
// changed while the replacement was being prepared.
func portableBackupNeeded(ctx context.Context, backup, installed, entry string, receipt *portablePackageReceipt) (bool, error) {
	var receiptFiles map[string]string
	if receipt != nil {
		entryDigest, err := portableDigest(ctx, filepath.Join(backup, entry))
		if err != nil {
			return false, err
		}
		if entryDigest == receipt.Files[portableFileKey(entry)] {
			receiptFiles = receipt.Files
		}
	}
	keep := false
	err := filepath.WalkDir(backup, func(path string, base fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if base.Type()&os.ModeSymlink != 0 {
			keep = true
			return fs.SkipAll
		}
		if named, err := hasNamedStream(path); err != nil {
			return err
		} else if named {
			keep = true
			return fs.SkipAll
		}
		if base.IsDir() {
			return nil
		}
		relative, err := filepath.Rel(backup, path)
		if err != nil {
			return err
		}
		previous, err := base.Info()
		if err != nil {
			return err
		}
		nextPath := filepath.Join(installed, relative)
		next, err := os.Lstat(nextPath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if !previous.Mode().IsRegular() || next == nil || !next.Mode().IsRegular() {
			keep = true
			return fs.SkipAll
		}
		if strings.EqualFold(relative, entry) {
			return nil
		}
		key := portableFileKey(relative)
		released := receiptFiles[key]
		if isPortableUserData(relative) {
			released = ""
		}
		if previous.Size() == next.Size() || released != "" {
			oldDigest, err := portableDigest(ctx, path)
			if err != nil {
				return err
			}
			if oldDigest == released {
				return nil
			}
			if previous.Size() == next.Size() {
				newDigest, err := portableDigest(ctx, nextPath)
				if err != nil {
					return err
				}
				if oldDigest == newDigest {
					return nil
				}
			}
		}
		keep = true
		return fs.SkipAll
	})
	return keep, err
}

func finishPortableDeployment(ctx context.Context, verified bool, backup *installBackup, installed, entry, receiptPath string, previous, next *portablePackageReceipt) string {
	if !verified {
		if backup != nil {
			return "旧版可在此找回：" + backup.path
		}
		return ""
	}
	savePortableReceipt(receiptPath, next)
	if backup == nil {
		return ""
	}
	keep, err := portableBackupNeeded(ctx, backup.path, installed, entry, previous)
	if err != nil || ctx.Err() != nil {
		return "未能完成旧文件核对，旧版可在此找回：" + backup.path
	}
	if keep {
		return "有文件与旧版不同，原文件可在此找回：" + backup.path
	}
	if err := backup.discard(); err != nil {
		return "旧备份未能完全清理，请检查：" + filepath.Dir(backup.path)
	}
	return ""
}
