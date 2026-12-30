package appfile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/mod/semver"
	"golang.org/x/sys/windows"
)

// WithExecutable keeps a settings write from registering the old path during migration.
func WithExecutable(write func(string) error) error {
	programMu.RLock()
	defer programMu.RUnlock()
	path, err := executable()
	if err != nil {
		return err
	}
	return write(path)
}

// NormalizeAfterUpdate is run by the incoming version, including on upgrades
// from releases whose restart helper always launches the old filename.
func NormalizeAfterUpdate(path, version string) error {
	match := releaseName.FindStringSubmatch(filepath.Base(path))
	if match == nil || !semver.IsValid(version) {
		return nil
	}
	prior := "v" + match[1]
	if !semver.IsValid(prior) || semver.Compare(prior, version) >= 0 {
		return nil
	}
	programMu.Lock()
	defer programMu.Unlock()
	if renamed != "" {
		return nil
	}
	next, err := migrate(path, moveReferences)
	if next != path {
		renamed = next
	}
	return err
}

func migrate(path string, updateRefs func(string, string) error) (active string, err error) {
	dir := filepath.Dir(path)
	next := filepath.Join(dir, "AppSync.exe")
	for _, suffix := range []string{"", ".old", ".update-pending"} {
		if _, err := os.Lstat(next + suffix); !os.IsNotExist(err) {
			if err == nil {
				err = os.ErrExist
			}
			return path, fmt.Errorf("保留同目录已有的 %s: %w", filepath.Base(next+suffix), err)
		}
	}
	data := filepath.Join(dir, "data")
	if _, err := os.Lstat(filepath.Join(data, "webview")); os.IsNotExist(err) && profileFor(filepath.Base(path)) != "" && LegacyProfile(data) == "" {
		origin := filepath.Join(data, "webview-origin.txt")
		f, err := os.OpenFile(origin, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return path, err
		}
		defer func() {
			if active == path {
				_ = os.Remove(origin)
			}
		}()
		_, err = f.WriteString(filepath.Base(path))
		if err = errors.Join(err, f.Close()); err != nil {
			return path, err
		}
	}
	if err := MoveFile(path, next); err != nil {
		return path, err
	}
	if err := updateRefs(path, next); err != nil {
		if restore := MoveFile(next, path); restore != nil {
			return next, errors.Join(err, restore)
		}
		return path, err
	}
	return next, nil
}

// MoveFile never replaces a destination, including a file created after preflight.
func MoveFile(source, target string) error {
	from, err := windows.UTF16PtrFromString(`\\?\` + source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(`\\?\` + target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_WRITE_THROUGH)
}
