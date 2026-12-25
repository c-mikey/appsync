//go:build darwin

package uninstaller

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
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
}

type UninstallPlan struct {
	AppID           string            `json:"appId"`
	DisplayName     string            `json:"displayName"`
	InstallKind     model.InstallKind `json:"installKind"`
	HasUninstaller  bool              `json:"hasUninstaller"`
	UninstallCmd    string            `json:"uninstallCmd,omitempty"`
	InstallDir      string            `json:"installDir,omitempty"`
	MSIXFamily      string            `json:"msixFamily,omitempty"`
	RecommendedFlow string            `json:"recommendedFlow"`
}

type StandardUninstallResult struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Skipped  bool   `json:"skipped"`
	ExitCode int    `json:"exitCode"`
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
	Path    string `json:"path"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

type CleanResult struct {
	DeletedCount int               `json:"deletedCount"`
	FailedCount  int               `json:"failedCount"`
	FreedBytes   int64             `json:"freedBytes"`
	RegBackupDir string            `json:"regBackupDir,omitempty"`
	Details      []CleanItemResult `json:"details"`
}

func BuildPlan(meta scanner.LocalAppMeta) UninstallPlan {
	plan := UninstallPlan{
		AppID:           meta.AppID,
		DisplayName:     meta.DisplayName,
		InstallKind:     meta.InstallKind,
		RecommendedFlow: "unavailable",
	}
	if CanScanLeftovers(meta) {
		plan.HasUninstaller = meta.RawInstallDir != ""
		plan.InstallDir, plan.MSIXFamily = meta.RawInstallDir, meta.MSIXFamily
		plan.RecommendedFlow = "standard_then_scan"
	}
	return plan
}

func CanScanLeftovers(meta scanner.LocalAppMeta) bool {
	switch meta.InstallKind {
	case model.InstallKindInstaller, model.InstallKindPortable, model.InstallKindMSIX, model.InstallKindPkgManager:
		return true
	}
	return false
}

// RunStandardUninstall 在 macOS 上将 .app 主程序安全移入废纸篓（随时可从废纸篓放回）
func RunStandardUninstall(ctx context.Context, meta scanner.LocalAppMeta) StandardUninstallResult {
	if !CanScanLeftovers(meta) {
		return StandardUninstallResult{Message: "尚未确认软件的安装方式，无法执行卸载"}
	}
	appPath := strings.TrimSpace(meta.RawInstallDir)
	if appPath == "" {
		return StandardUninstallResult{Success: true, Skipped: true, Message: "未找到主程序路径，已直接进入残留扫描"}
	}
	if !strings.HasSuffix(strings.ToLower(filepath.Clean(appPath)), ".app") {
		return StandardUninstallResult{Message: "未能确认应用程序包路径，操作已停止"}
	}
	if err := moveToMacTrash(ctx, appPath); err != nil {
		return StandardUninstallResult{Success: false, ExitCode: 1, Message: "移入废纸篓失败：" + err.Error()}
	}
	return StandardUninstallResult{
		Success: true,
		Message: fmt.Sprintf("已将「%s」安全移入 macOS 废纸篓，正在扫描 ~/Library 残留...", meta.DisplayName),
	}
}

// ScanLeftovers 深度检索 ~/Library 下的 Application Support、Caches、Preferences、Logs、Containers 等残留
func ScanLeftovers(ctx context.Context, meta scanner.LocalAppMeta, _ []string) LeftoverScanResult {
	if !CanScanLeftovers(meta) {
		return LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, ScannedAt: model.NowRFC3339(), Items: []LeftoverItem{}}
	}
	start := time.Now()
	home, _ := os.UserHomeDir()
	lib := filepath.Join(home, "Library")

	bundleID := strings.ToLower(strings.TrimSpace(meta.MSIXFamily))
	appToken := strings.ToLower(strings.TrimSpace(meta.DisplayName))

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

	var items []LeftoverItem
	var totalBytes int64
	seq := 0

	for _, base := range searchBases {
		entries, err := os.ReadDir(base.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			nameLow := strings.ToLower(e.Name())
			matched := false
			conf := "medium"
			if bundleID != "" && len(bundleID) >= 6 && strings.Contains(nameLow, bundleID) {
				matched = true
				conf = "high"
			} else if len(appToken) >= 4 && (nameLow == appToken || nameLow == appToken+".plist" || strings.HasPrefix(nameLow, appToken+".")) {
				matched = true
				conf = "high"
			}
			if !matched {
				continue
			}
			full := filepath.Join(base.dir, e.Name())
			if !isSafeMacDeleteTarget(full, home) {
				continue
			}
			sz := calcPathSize(full)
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
func CleanLeftovers(ctx context.Context, backupRoot, appName string, items []LeftoverItem, _ []string) CleanResult {
	home, _ := os.UserHomeDir()
	res := CleanResult{}
	for _, it := range items {
		if !isSafeMacDeleteTarget(it.Path, home) {
			res.FailedCount++
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: false,
				Message: "已被安全护栏拦截（系统关键目录不可删除）",
			})
			continue
		}
		if err := moveToMacTrash(ctx, it.Path); err != nil {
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
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "/" || clean == home {
		return false
	}
	for _, forbidden := range []string{"/System", "/usr", "/bin", "/sbin", "/etc", "/var", "/Library/Apple", "/Applications"} {
		if strings.EqualFold(clean, forbidden) {
			return false
		}
	}
	if strings.HasPrefix(clean, "/System/") || strings.HasPrefix(clean, "/usr/") {
		return false
	}
	return strings.HasPrefix(clean, filepath.Join(home, "Library")+string(filepath.Separator)) ||
		(strings.HasPrefix(clean, "/Applications/") && strings.HasSuffix(strings.ToLower(clean), ".app")) ||
		(strings.HasPrefix(clean, filepath.Join(home, "Applications")+"/") && strings.HasSuffix(strings.ToLower(clean), ".app"))
}

func moveToMacTrash(ctx context.Context, targetPath string) error {
	if _, err := os.Stat(targetPath); os.IsNotExist(err) {
		return nil
	}
	// 优先调用 Finder AppleScript 移入废纸篓（支持 Finder 一键「放回原处」）
	escaped := strings.ReplaceAll(targetPath, `"`, `\"`)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "osascript", "-e", fmt.Sprintf(`tell application "Finder" to delete POSIX file "%s"`, escaped))
	if err := cmd.Run(); err == nil {
		return nil
	}
	// 回退直接重命名到 ~/.Trash
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	trashDir := filepath.Join(home, ".Trash")
	_ = os.MkdirAll(trashDir, 0o700)
	dest := filepath.Join(trashDir, fmt.Sprintf("%s-%d", filepath.Base(targetPath), time.Now().Unix()))
	return os.Rename(targetPath, dest)
}

func calcPathSize(p string) int64 {
	var total int64
	_ = filepath.WalkDir(p, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d == nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
