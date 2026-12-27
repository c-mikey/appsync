//go:build darwin

package uninstaller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/unix"
)

type LeftoverKind string

const (
	LeftoverDir      LeftoverKind = "directory"
	LeftoverFile     LeftoverKind = "file"
	LeftoverShortcut LeftoverKind = "shortcut"
	LeftoverRegKey   LeftoverKind = "reg_key"
	LeftoverRegValue LeftoverKind = "reg_value"
)

type LeftoverItem struct {
	ID          string       `json:"id"`
	Kind        LeftoverKind `json:"kind"`
	Path        string       `json:"path"`
	ValueName   string       `json:"valueName"`
	SizeBytes   int64        `json:"sizeBytes"`
	Confidence  string       `json:"confidence"`
	Reason      string       `json:"reason"`
	PreSelected bool         `json:"preSelected"`
	snapshot    targetSnapshot
}

type StandardUninstallResult struct {
	Success       bool   `json:"success"`
	Message       string `json:"message"`
	Skipped       bool   `json:"skipped"`
	ExitCode      int    `json:"exitCode"`
	ReviewPending bool   `json:"reviewPending,omitempty"`
}

type LeftoverScanResult struct {
	AppID          string         `json:"appId"`
	DisplayName    string         `json:"displayName"`
	ScannedAt      string         `json:"scannedAt"`
	DurationMs     int64          `json:"durationMs"`
	TotalItems     int            `json:"totalItems"`
	TotalSizeBytes int64          `json:"totalSizeBytes"`
	Items          []LeftoverItem `json:"items"`
}

type CleanItemResult struct {
	Path      string `json:"path"`
	ValueName string `json:"valueName,omitempty"`
	Success   bool   `json:"success"`
	Message   string `json:"message"`
}

type CleanResult struct {
	DeletedCount int               `json:"deletedCount"`
	FailedCount  int               `json:"failedCount"`
	FreedBytes   int64             `json:"freedBytes"`
	RegBackupDir string            `json:"regBackupDir,omitempty"`
	Details      []CleanItemResult `json:"details"`
}

func BuildPlan(meta scanner.LocalAppMeta, roots ...string) UninstallPlan {
	plan := UninstallPlan{
		AppID:           meta.AppID,
		DisplayName:     meta.DisplayName,
		InstallKind:     meta.InstallKind,
		RecommendedFlow: "unavailable",
	}
	if validMacBundle(meta, roots) {
		plan.HasUninstaller = true
		plan.InstallDir, plan.MSIXFamily = meta.RawInstallDir, meta.MSIXFamily
		plan.RecommendedFlow = "standard_then_scan"
	}
	return plan
}

func CanScanLeftovers(meta scanner.LocalAppMeta) bool {
	if meta.Manual {
		return false
	}
	switch meta.InstallKind {
	case model.InstallKindInstaller, model.InstallKindPortable, model.InstallKindMSIX:
		return true
	}
	return false
}

type UninstallTarget struct {
	bundle, entry os.FileInfo
}

func SameUninstallMetadata(a, b scanner.LocalAppMeta) bool { return a.ExeVersion == b.ExeVersion }

func CaptureUninstallTarget(_ context.Context, meta scanner.LocalAppMeta, plan *UninstallPlan, roots ...string) (UninstallTarget, error) {
	if !validMacBundle(meta, roots) {
		return UninstallTarget{}, errChangedInstallation
	}
	bundle, bundleErr := plainMacItem(meta.RawInstallDir)
	entry, entryErr := plainMacItem(meta.RawExePath)
	if bundleErr != nil || entryErr != nil {
		return UninstallTarget{}, errChangedInstallation
	}
	plan.Version = meta.ExeVersion
	return UninstallTarget{bundle: bundle, entry: entry}, nil
}

func (UninstallTarget) MatchesPortable(scanner.LocalAppMeta, string, []string) bool { return false }

// RunStandardUninstall moves the confirmed bundle to the macOS Trash.
func (target UninstallTarget) RunStandardUninstall(ctx context.Context, meta scanner.LocalAppMeta, roots ...string) StandardUninstallResult {
	if !validMacBundle(meta, roots) {
		return StandardUninstallResult{Message: "未能确认应用程序包路径，操作已停止"}
	}
	if err := checkMacBundleStopped(ctx, meta); err != nil {
		return StandardUninstallResult{ExitCode: 1, Message: err.Error()}
	}
	if err := moveToMacTrash(ctx, meta.RawInstallDir, func() error {
		current, err := CaptureUninstallTarget(ctx, meta, &UninstallPlan{}, roots...)
		if err != nil || target.bundle == nil || !os.SameFile(target.bundle, current.bundle) || !sameExecutable(target.entry, current.entry) {
			return errChangedInstallation
		}
		return nil
	}); err != nil {
		return StandardUninstallResult{Success: false, ExitCode: 1, Message: "移入废纸篓失败：" + err.Error()}
	}
	if err := VerifyRemoved(meta); err != nil {
		return StandardUninstallResult{ExitCode: 1, Message: err.Error()}
	}
	return StandardUninstallResult{
		Success: true,
		Message: fmt.Sprintf("已将「%s」安全移入 macOS 废纸篓，正在扫描 ~/Library 残留...", meta.DisplayName),
	}
}

func checkMacBundleStopped(ctx context.Context, meta scanner.LocalAppMeta) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/bin/ps", "-axww", "-o", "comm=").Output()
	if err != nil {
		return errors.New("无法复核应用是否已经退出")
	}
	bundlePrefix := strings.ToLower(meta.RawInstallDir) + "/"
	for _, line := range strings.Split(string(output), "\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), bundlePrefix) {
			return errors.New("请退出应用及其辅助程序后重试")
		}
	}
	return nil
}

func macBundlePath(meta scanner.LocalAppMeta) bool {
	return CanScanLeftovers(meta) && filepath.IsAbs(meta.RawInstallDir) && filepath.Clean(meta.RawInstallDir) == meta.RawInstallDir &&
		strings.EqualFold(filepath.Ext(meta.RawInstallDir), ".app") &&
		filepath.Base(meta.RawExePath) != "." && filepath.Dir(meta.RawExePath) == filepath.Join(meta.RawInstallDir, "Contents", "MacOS")
}

func validMacBundle(meta scanner.LocalAppMeta, roots []string) bool {
	if !macBundlePath(meta) || strings.EqualFold(filepath.Base(meta.RawInstallDir), "AppSync.app") {
		return false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	parent := filepath.Dir(meta.RawInstallDir)
	for _, systemDir := range []string{"/System", "/Library", "/usr", "/bin", "/sbin", "/etc", "/var", "/dev", "/private/etc"} {
		if strings.EqualFold(parent, systemDir) || strings.HasPrefix(strings.ToLower(parent), strings.ToLower(systemDir)+"/") {
			return false
		}
	}
	managed := filepath.Join(home, "Library", "Application Support", "AppSync", "portable-apps")
	if parent == "/" || strings.EqualFold(parent, home) ||
		(isMacPersonalPath(parent, home) && !(len(roots) > 0 && parent == managed && filepath.Clean(roots[0]) == managed)) {
		return false
	}
	app, appErr := plainMacItem(meta.RawInstallDir)
	exe, exeErr := plainMacItem(meta.RawExePath)
	plist, plistErr := plainMacItem(filepath.Join(meta.RawInstallDir, "Contents", "Info.plist"))
	if appErr != nil || !app.IsDir() || exeErr != nil || !exe.Mode().IsRegular() ||
		plistErr != nil || !plist.Mode().IsRegular() || !scanner.MatchesMacBundle(meta) {
		return false
	}
	if running, err := os.Executable(); err == nil && strings.HasPrefix(strings.ToLower(running), strings.ToLower(meta.RawInstallDir)+"/") {
		return false
	}
	for _, root := range append([]string{"/Applications", filepath.Join(home, "Applications")}, roots...) {
		if filepath.IsAbs(root) && parent == filepath.Clean(root) {
			return true
		}
	}
	return false
}

func isMacPersonalPath(path, home string) bool {
	path = strings.ToLower(path)
	for _, dir := range []string{"Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures", "Public", ".Trash"} {
		root := strings.ToLower(filepath.Join(home, dir))
		if path == root || strings.HasPrefix(path, root+"/") {
			return true
		}
	}
	return false
}

func VerifyRemoved(meta scanner.LocalAppMeta) error {
	if !macBundlePath(meta) {
		return errors.New("无法确认原应用程序包路径")
	}
	if _, err := os.Lstat(meta.RawInstallDir); !os.IsNotExist(err) {
		return errors.New("应用程序包仍存在或无法复核，请检查后重试")
	}
	return nil
}

// macOS portable applications use the standard bundle removal flow.
func ManagedPortableDir(scanner.LocalAppMeta, string, []string) string { return "" }

func ScanManagedPortable(meta scanner.LocalAppMeta, _ string, _ []string) LeftoverScanResult {
	return LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, Items: []LeftoverItem{}}
}

func VerifyPortableReady(scanner.LocalAppMeta, string, []string) error {
	return errors.New("请先将应用程序包移入废纸篓")
}

var macBundleIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)+$`)

// ScanLeftovers 深度检索 ~/Library 下的 Application Support、Caches、Preferences、Logs、Containers 等残留
func ScanLeftovers(ctx context.Context, meta scanner.LocalAppMeta, _ []string) LeftoverScanResult {
	if VerifyRemoved(meta) != nil {
		return LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, ScannedAt: model.NowRFC3339(), Items: []LeftoverItem{}}
	}
	start := time.Now()
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, ScannedAt: model.NowRFC3339(), Items: []LeftoverItem{}}
	}
	lib := filepath.Join(home, "Library")

	bundleID := strings.ToLower(strings.TrimSpace(meta.MSIXFamily))
	appToken := strings.ToLower(strings.TrimSpace(meta.DisplayName))
	hasBundleID := macBundleIDPattern.MatchString(bundleID)
	allowNameMatch := len([]rune(appToken)) >= 4 && !forbiddenGenericTokens[strings.ReplaceAll(appToken, " ", "")]

	searchBases := []struct {
		dir    string
		reason string
	}{
		{filepath.Join(lib, "Application Support"), "应用支持数据目录"},
		{filepath.Join(lib, "Caches"), "应用缓存目录"},
		{filepath.Join(lib, "Preferences"), "偏好设置 .plist"},
		{filepath.Join(lib, "Logs"), "应用日志目录"},
		{filepath.Join(lib, "Saved Application State"), "窗口状态缓存"},
		{filepath.Join(lib, "Containers"), "沙盒容器目录"},
		{filepath.Join(lib, "LaunchAgents"), "开机自启配置"},
	}

	items := make([]LeftoverItem, 0)
	var totalBytes int64
	seq := 0

	for _, base := range searchBases {
		entries, err := os.ReadDir(base.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				break
			}
			nameLow := strings.ToLower(e.Name())
			matched := false
			conf := "medium"
			category := filepath.Base(base.dir)
			if hasBundleID && (nameLow == bundleID || nameLow == bundleID+".plist" || nameLow == bundleID+".savedstate") {
				matched = true
				conf = "high"
			} else if category != "Containers" && category != "LaunchAgents" && allowNameMatch && (nameLow == appToken || nameLow == appToken+".plist") {
				matched = true
			}
			if !matched {
				continue
			}
			full := filepath.Join(base.dir, e.Name())
			info, err := plainMacItem(full)
			if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) || !isSafeMacDeleteTarget(full, home) {
				continue
			}
			if category == "LaunchAgents" && !macLaunchAgentMatches(ctx, full, meta.RawInstallDir) {
				continue
			}
			snapshot, ok := fileTargetSnapshot(full, info)
			if !ok {
				continue
			}
			sz := snapshot.size
			kind := LeftoverFile
			if e.IsDir() {
				kind = LeftoverDir
			}
			seq++
			items = append(items, LeftoverItem{
				ID:          fmt.Sprintf("mac-lo-%d", seq),
				Kind:        kind,
				Path:        full,
				SizeBytes:   sz,
				Confidence:  conf,
				Reason:      base.reason,
				PreSelected: false,
				snapshot:    snapshot,
			})
			totalBytes += sz
		}
	}

	return LeftoverScanResult{
		AppID:          meta.AppID,
		DisplayName:    meta.DisplayName,
		ScannedAt:      model.NowRFC3339(),
		DurationMs:     time.Since(start).Milliseconds(),
		TotalItems:     len(items),
		TotalSizeBytes: totalBytes,
		Items:          items,
	}
}

// CleanLeftovers 将选中的 macOS 残留项安全移入 ~/.Trash（绝不执行不可逆 rm -rf）
func CleanLeftovers(ctx context.Context, backupRoot, appName string, items []LeftoverItem, _ []string, verify func(LeftoverItem) error) CleanResult {
	home, _ := os.UserHomeDir()
	res := CleanResult{}
	for _, it := range items {
		err := moveToMacTrash(ctx, it.Path, func() error {
			if err := verify(it); err != nil {
				return err
			}
			info, infoErr := plainMacItem(it.Path)
			if infoErr != nil || !isSafeMacDeleteTarget(it.Path, home) {
				return errChangedTarget
			}
			if snapshot, ok := fileTargetSnapshot(it.Path, info); !ok || !it.snapshot.matches(snapshot) {
				return errChangedTarget
			}
			return nil
		})
		if err != nil {
			res.FailedCount++
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: false,
				Message: err.Error(),
			})
			continue
		}
		res.DeletedCount++
		res.FreedBytes += it.SizeBytes
		res.Details = append(res.Details, CleanItemResult{
			Path:    it.Path,
			Success: true,
			Message: "已安全移入废纸篓",
		})
	}
	return res
}

func isSafeMacDeleteTarget(p, home string) bool {
	if home == "" || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return false
	}
	for _, subdir := range []string{"Application Support", "Caches", "Preferences", "Logs", "Saved Application State", "Containers", "LaunchAgents"} {
		if filepath.Dir(p) == filepath.Join(home, "Library", subdir) {
			return true
		}
	}
	return false
}

func plainMacItem(path string) (os.FileInfo, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errChangedTarget
	}
	if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != path {
		return nil, errChangedTarget
	}
	info, err := os.Lstat(path)
	if err != nil || (!info.IsDir() && !info.Mode().IsRegular()) {
		return nil, errChangedTarget
	}
	return info, nil
}

func moveToMacTrash(ctx context.Context, targetPath string, confirm func() error) error {
	before, err := plainMacItem(targetPath)
	if err != nil {
		return err
	}
	const script = `on run argv
  set targetPath to item 1 of argv
  tell application "Finder" to delete (POSIX file targetPath as alias)
end run`
	// 优先调用 Finder AppleScript 移入废纸篓（支持 Finder 一键「放回原处」）
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "/usr/bin/osascript", "-e", script, targetPath)
	if err := confirm(); err != nil {
		return err
	}
	if err := cmd.Run(); err == nil {
		if _, err := os.Lstat(targetPath); os.IsNotExist(err) {
			return nil
		}
		return errors.New("无法确认原位置的文件已移除")
	}
	if err := cctx.Err(); err != nil {
		return err
	}
	current, err := plainMacItem(targetPath)
	if err != nil || !os.SameFile(before, current) {
		return errChangedTarget
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	trashDir := filepath.Join(home, ".Trash")
	if err := os.Mkdir(trashDir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	if trash, err := plainMacItem(trashDir); err != nil || !trash.IsDir() {
		return errors.New("无法确认废纸篓路径")
	}
	dest := filepath.Join(trashDir, fmt.Sprintf("%s-%d", filepath.Base(targetPath), time.Now().UnixNano()))
	if err := confirm(); err != nil {
		return err
	}
	if err := cctx.Err(); err != nil {
		return err
	}
	return unix.RenamexNp(targetPath, dest, unix.RENAME_EXCL)
}
