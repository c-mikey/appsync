//go:build windows

package uninstaller

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type UninstallTarget struct {
	registration uninstallRegistration
	exe, args    string
	program      os.FileInfo
	entry        os.FileInfo
	dir          os.FileInfo
	msix         msixRemovalTarget
}

type uninstallRegistration struct {
	version, command, quietCommand string
	modified                       time.Time
}

func SameUninstallMetadata(a, b scanner.LocalAppMeta) bool {
	return a.PackageVersion == b.PackageVersion && a.StartID == b.StartID && a.RegisteredLauncher == b.RegisteredLauncher && a.SuiteName == b.SuiteName
}

func CaptureUninstallTarget(ctx context.Context, meta scanner.LocalAppMeta, plan *UninstallPlan, roots ...string) (UninstallTarget, error) {
	plan.Version = meta.PackageVersion
	if plan.Version == "" {
		plan.Version = meta.ExeVersion
	}
	if plan.RecommendedFlow == "msix_only" {
		packages, err := captureMSIXTarget(ctx, meta.MSIXFamily, meta.PackageVersion)
		return UninstallTarget{msix: packages}, err
	}
	if plan.RecommendedFlow == "portable_direct_scan" {
		if len(roots) == 0 || ManagedPortableDir(meta, roots[0], roots) == "" {
			return UninstallTarget{}, errChangedInstallation
		}
		dir, dirErr := os.Lstat(meta.RawInstallDir)
		entry, entryErr := os.Stat(meta.RawExePath)
		if dirErr != nil || entryErr != nil || !os.SameFile(dir, dir) || !os.SameFile(entry, entry) {
			return UninstallTarget{}, errChangedInstallation
		}
		return UninstallTarget{dir: dir, entry: entry}, nil
	}
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return UninstallTarget{}, err
	}
	target, err := captureWin32Target(meta, systemDir)
	if err != nil {
		return UninstallTarget{}, err
	}
	root, _, _ := uninstallRegistrationParts(meta.RegKeyPath)
	if root == registry.CURRENT_USER {
		plan.InstallScope = "user"
	} else {
		plan.InstallScope = "machine"
	}
	if target.registration.version != "" {
		plan.Version = target.registration.version
	}
	plan.UninstallCmd = `"` + target.exe + `"`
	plan.QuietUninstaller = plan.QuietUninstaller || quietUninstallArguments(target.args)
	if target.args != "" {
		plan.UninstallCmd += " " + target.args
	}
	return target, nil
}

func captureWin32Target(meta scanner.LocalAppMeta, systemDir string) (UninstallTarget, error) {
	registration, ok := readUninstallRegistration(meta.RegKeyPath)
	if !ok || registration.command != strings.TrimSpace(meta.UninstallString) ||
		registration.quietCommand != strings.TrimSpace(meta.QuietUninstallString) {
		return UninstallTarget{}, errChangedInstallation
	}
	raw, _ := preferredUninstallCommand(meta)
	exe, args, err := resolveUninstallCommand(raw, meta.RawInstallDir, systemDir)
	if err != nil {
		return UninstallTarget{}, err
	}
	if err := verifyMSIRegistrationTarget(meta.RegKeyPath, exe, args); err != nil {
		return UninstallTarget{}, err
	}
	program, err := os.Stat(exe)
	// On Windows Stat can defer loading the file ID until the first comparison.
	if err != nil || !os.SameFile(program, program) {
		return UninstallTarget{}, errChangedInstallation
	}
	target := UninstallTarget{registration: registration, exe: exe, args: args, program: program}
	if meta.RawExePath != "" {
		target.entry, err = os.Stat(meta.RawExePath)
		if err != nil || !target.entry.Mode().IsRegular() || !os.SameFile(target.entry, target.entry) {
			return UninstallTarget{}, errChangedInstallation
		}
	}
	return target, nil
}

func readUninstallRegistration(path string) (uninstallRegistration, bool) {
	key, err := openUninstallRegistration(path)
	if err != nil {
		return uninstallRegistration{}, false
	}
	defer key.Close()
	info, err := key.Stat()
	if err != nil || protectedUninstallRegistration(key) {
		return uninstallRegistration{}, false
	}
	var registration uninstallRegistration
	for name, value := range map[string]*string{
		"DisplayVersion": &registration.version, "UninstallString": &registration.command, "QuietUninstallString": &registration.quietCommand,
	} {
		current, _, err := key.GetStringValue(name)
		if err != nil && !errors.Is(err, registry.ErrNotExist) {
			return uninstallRegistration{}, false
		}
		*value = strings.TrimSpace(current)
	}
	current, err := key.Stat()
	if err != nil || !info.ModTime().Equal(current.ModTime()) {
		return uninstallRegistration{}, false
	}
	registration.modified = current.ModTime()
	return registration, true
}

func (target UninstallTarget) sameWin32(current UninstallTarget) bool {
	return target.registration == current.registration && target.exe == current.exe && target.args == current.args &&
		sameExecutable(target.program, current.program) &&
		((target.entry == nil && current.entry == nil) || sameExecutable(target.entry, current.entry))
}

func (target UninstallTarget) MatchesPortable(meta scanner.LocalAppMeta, root string, dirs []string) bool {
	if target.dir == nil || ManagedPortableDir(meta, root, dirs) == "" {
		return false
	}
	dir, dirErr := os.Lstat(meta.RawInstallDir)
	entry, entryErr := os.Stat(meta.RawExePath)
	return dirErr == nil && entryErr == nil && os.SameFile(target.dir, dir) && sameExecutable(target.entry, entry)
}
