//go:build windows

package uninstaller

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// VerifyRemoved checks the original program path and uninstall registration again.
func VerifyRemoved(meta scanner.LocalAppMeta) error {
	if !CanScanLeftovers(meta) {
		return errors.New("此软件当前不支持残留清理")
	}
	if evidence := win32RemovalEvidence(meta); evidence != "" {
		return errors.New(evidence)
	}
	return nil
}

// ManagedPortableDir accepts only independent portable folders found directly
// inside an AppSync root, with a current entry declaration for custom roots.
func ManagedPortableDir(meta scanner.LocalAppMeta, managedRoot string, roots []string) string {
	if meta.InstallKind != model.InstallKindPortable || meta.Manual || meta.RegKeyPath != "" ||
		meta.UninstallString != "" || meta.QuietUninstallString != "" || !strings.EqualFold(filepath.Ext(meta.RawExePath), ".exe") {
		return ""
	}
	dir := filepath.Clean(meta.RawInstallDir)
	if !pathUnderWindowsDir(meta.RawExePath, dir) || scanner.LooksLikeInstalledApp(meta.RawExePath) {
		return ""
	}
	protected := buildProtectedRoots(roots)
	if _, ok := safeExistingItem(dir, LeftoverDir, protected); !ok {
		return ""
	}
	if _, ok := safeExistingItem(meta.RawExePath, LeftoverFile, protected); !ok {
		return ""
	}
	parent := filepath.Dir(dir)
	if sameWindowsPath(parent, managedRoot) {
		return dir
	}
	for _, root := range roots {
		if !sameWindowsPath(parent, root) {
			continue
		}
		marker := filepath.Join(dir, ".appsync-portable.json")
		info, ok := safeExistingItem(marker, LeftoverFile, protected)
		if !ok || info.Size() > 4096 {
			return ""
		}
		data, err := os.ReadFile(marker)
		var record struct {
			Entry string `json:"entry"`
		}
		if err == nil && json.Unmarshal(data, &record) == nil && filepath.IsLocal(record.Entry) &&
			filepath.Base(record.Entry) == record.Entry && sameWindowsPath(filepath.Join(dir, record.Entry), meta.RawExePath) {
			return dir
		}
	}
	return ""
}

func ScanManagedPortable(meta scanner.LocalAppMeta, managedRoot string, roots []string) LeftoverScanResult {
	res := LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, ScannedAt: model.NowRFC3339(), Items: []LeftoverItem{}}
	dir := ManagedPortableDir(meta, managedRoot, roots)
	if dir == "" {
		return res
	}
	item := LeftoverItem{Kind: LeftoverDir, Path: dir, Confidence: "high", Reason: "受管便携软件目录，可能包含程序设置与个人文件"}
	snapshot, ok := captureCleanupTarget(item, buildProtectedRoots(roots))
	if !ok {
		return res
	}
	item.snapshot = snapshot
	item.SizeBytes = calcDirSizeSafe(dir, 2500)
	res.Items = append(res.Items, item)
	res.TotalItems, res.TotalSizeBytes = 1, item.SizeBytes
	return res
}

func VerifyPortableReady(meta scanner.LocalAppMeta, managedRoot string, roots []string) error {
	dir := ManagedPortableDir(meta, managedRoot, roots)
	if dir == "" {
		return errors.New("无法确认便携软件仍在原受管目录中")
	}
	executables := make(map[string]bool)
	err := filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".exe") {
			executables[strings.ToLower(entry.Name())] = true
		}
		return err
	})
	if err != nil {
		return errors.New("无法复核便携软件目录中的程序")
	}
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return errors.New("无法复核正在运行的程序")
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		if !executables[strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))] {
			continue
		}
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, entry.ProcessID)
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			continue // The process left after the snapshot.
		}
		if err != nil {
			return errors.New("无法复核同名程序是否已退出")
		}
		image := make([]uint16, 32768)
		size := uint32(len(image))
		err = windows.QueryFullProcessImageName(process, 0, &image[0], &size)
		windows.CloseHandle(process)
		if err != nil || pathUnderWindowsDir(windows.UTF16ToString(image[:size]), dir) {
			return errors.New("请退出便携软件及其辅助程序后重试")
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return errors.New("无法复核正在运行的程序")
	}
	return nil
}

func hasWindowsExecutable(path string) bool {
	found := false
	err := filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() && strings.EqualFold(filepath.Ext(entry.Name()), ".exe") {
			found = true
			return fs.SkipAll
		}
		return err
	})
	return found || err != nil
}

func captureCleanupTarget(item LeftoverItem, protected []string) (targetSnapshot, bool) {
	if item.Kind != LeftoverRegKey && item.Kind != LeftoverRegValue {
		if _, ok := safeExistingItem(item.Path, item.Kind, protected); !ok {
			return targetSnapshot{}, false
		}
		// File.Stat on a handle captures the identity now. A path-based
		// Lstat may defer resolving the Windows file ID until SameFile.
		file, err := os.Open(item.Path)
		if err != nil {
			return targetSnapshot{}, false
		}
		info, err := file.Stat()
		file.Close()
		if err != nil || !hasPlainExistingPath(item.Path) {
			return targetSnapshot{}, false
		}
		return fileTargetSnapshot(item.Path, info)
	}
	if !isSafeRegistryItem(item) {
		return targetSnapshot{}, false
	}
	if _, _, uninstallKey := uninstallRegistrationParts(item.Path); uninstallKey {
		return targetSnapshot{}, false
	}
	hive, subkey, _ := strings.Cut(item.Path, `\`)
	root := registry.CURRENT_USER
	if strings.EqualFold(hive, "HKLM") {
		root = registry.LOCAL_MACHINE
	}
	key, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return targetSnapshot{}, false
	}
	defer key.Close()
	if item.Kind == LeftoverRegValue {
		value, typ, err := key.GetStringValue(item.ValueName)
		return targetSnapshot{metadata: fmt.Sprintf("%d:%s", typ, value)}, err == nil
	}
	var snapshot strings.Builder
	if err := registryTargetSnapshot(key, &snapshot, 0); err != nil {
		return targetSnapshot{}, false
	}
	return targetSnapshot{metadata: snapshot.String()}, true
}

func registryTargetSnapshot(key registry.Key, snapshot *strings.Builder, depth int) error {
	if depth > 32 {
		return errChangedTarget
	}
	info, err := key.Stat()
	if err != nil {
		return err
	}
	names, err := key.ReadSubKeyNames(-1)
	if err != nil {
		return err
	}
	fmt.Fprintf(snapshot, "%d %d %d\n", info.ModTime().UnixNano(), info.ValueCount, len(names))
	for _, name := range names {
		subkey, err := registry.OpenKey(key, name, registry.QUERY_VALUE|registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			return err
		}
		fmt.Fprintf(snapshot, "%q\n", name)
		err = registryTargetSnapshot(subkey, snapshot, depth+1)
		subkey.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func verifyCleanupTarget(item LeftoverItem, protected []string, verify func(LeftoverItem) error) error {
	if err := verify(item); err != nil {
		return err
	}
	if snapshot, ok := captureCleanupTarget(item, protected); !ok || !item.snapshot.matches(snapshot) {
		return errChangedTarget
	}
	return nil
}
