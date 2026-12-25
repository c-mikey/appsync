//go:build windows

package uninstaller

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"

	"github.com/appsync-project/appsync/internal/model"
	"github.com/appsync-project/appsync/internal/scanner"
	"golang.org/x/sys/windows/registry"
)

// LeftoverKind 残留项类型
type LeftoverKind string

const (
	LeftoverDir      LeftoverKind = "directory"
	LeftoverFile     LeftoverKind = "file"
	LeftoverShortcut LeftoverKind = "shortcut"
	LeftoverRegKey   LeftoverKind = "reg_key"
	LeftoverRegValue LeftoverKind = "reg_value"
)

// LeftoverItem 单条深度扫描发现的残留项
type LeftoverItem struct {
	ID          string       `json:"id"`
	Kind        LeftoverKind `json:"kind"`
	Path        string       `json:"path"`        // 文件/目录路径，或注册表键路径
	ValueName   string       `json:"valueName"`   // 仅 reg_value 类型有值（如 Run 自启项）
	SizeBytes   int64        `json:"sizeBytes"`   // 文件/目录占用字节数
	Confidence  string       `json:"confidence"`  // high | medium
	Reason      string       `json:"reason"`      // 命中说明，方便用户复核
	PreSelected bool         `json:"preSelected"` // 高置信默认勾选，中置信需用户手动确认
}

// UninstallPlan 前端打开卸载弹窗时展示的概要信息
type UninstallPlan struct {
	AppID           string            `json:"appId"`
	DisplayName     string            `json:"displayName"`
	InstallKind     model.InstallKind `json:"installKind"`
	HasUninstaller  bool              `json:"hasUninstaller"`
	UninstallCmd    string            `json:"uninstallCmd,omitempty"`
	InstallDir      string            `json:"installDir,omitempty"`
	MSIXFamily      string            `json:"msixFamily,omitempty"`
	RecommendedFlow string            `json:"recommendedFlow"` // standard_then_scan | msix_then_scan | portable_direct_scan
}

// StandardUninstallResult 第一步标准卸载执行结果
type StandardUninstallResult struct {
	Success  bool   `json:"success"`
	Message  string `json:"message"`
	Skipped  bool   `json:"skipped"`
	ExitCode int    `json:"exitCode"`
}

// LeftoverScanResult 第二步深度残留扫描结果
type LeftoverScanResult struct {
	AppID          string         `json:"appId"`
	DisplayName    string         `json:"displayName"`
	ScannedAt      string         `json:"scannedAt"`
	DurationMs     int64          `json:"durationMs"`
	TotalItems     int            `json:"totalItems"`
	TotalSizeBytes int64          `json:"totalSizeBytes"`
	Items          []LeftoverItem `json:"items"`
}

// CleanItemResult 单条清理结果
type CleanItemResult struct {
	Path    string `json:"path"`
	Success bool   `json:"success"`
	Message string `json:"message"`
}

// CleanResult 第三步安全清理结果（回收站 + .reg 自动备份）
type CleanResult struct {
	DeletedCount int               `json:"deletedCount"`
	FailedCount  int               `json:"failedCount"`
	FreedBytes   int64             `json:"freedBytes"`
	RegBackupDir string            `json:"regBackupDir,omitempty"`
	Details      []CleanItemResult `json:"details"`
}

// 绝对禁止当作宽泛匹配词的大厂名/系统词，防止误伤同厂商其他软件
var forbiddenGenericTokens = map[string]bool{
	"microsoft": true, "windows": true, "system": true, "common": true,
	"program": true, "programs": true, "software": true, "tools": true,
	"tool": true, "app": true, "apps": true, "data": true, "local": true,
	"roaming": true, "temp": true, "cache": true, "bin": true, "lib": true,
	"google": true, "adobe": true, "nvidia": true, "intel": true, "amd": true,
	"tencent": true, "bytedance": true, "alibaba": true, "baidu": true,
	"apple": true, "oracle": true, "jetbrains": true, "mozilla": true,
	"python": true, "node": true, "nodejs": true, "java": true,
	"users": true, "public": true, "default": true, "desktop": true,
	"documents": true, "downloads": true, "packages": true, "runtime": true,
	"launcher": true, "client": true, "server": true, "service": true, "helper": true,
}

// BuildPlan 生成卸载弹窗初始方案
func BuildPlan(meta scanner.LocalAppMeta) UninstallPlan {
	plan := UninstallPlan{
		AppID:          meta.AppID,
		DisplayName:    meta.DisplayName,
		InstallKind:    meta.InstallKind,
		HasUninstaller: strings.TrimSpace(meta.UninstallString) != "",
		UninstallCmd:   meta.UninstallString,
		InstallDir:     meta.RawInstallDir,
		MSIXFamily:     meta.MSIXFamily,
	}
	switch {
	case meta.InstallKind == model.InstallKindMSIX && meta.MSIXFamily != "":
		plan.RecommendedFlow = "msix_then_scan"
		plan.HasUninstaller = true
	case plan.HasUninstaller:
		plan.RecommendedFlow = "standard_then_scan"
	default:
		plan.RecommendedFlow = "portable_direct_scan"
	}
	return plan
}

// RunStandardUninstall 第一步：调用官方卸载程序或 Remove-AppxPackage（等待用户完成标准卸载）
func RunStandardUninstall(ctx context.Context, meta scanner.LocalAppMeta) StandardUninstallResult {
	if meta.InstallKind == model.InstallKindMSIX && meta.MSIXFamily != "" {
		return runMSIXUninstall(ctx, meta.MSIXFamily)
	}
	cmdStr := strings.TrimSpace(meta.UninstallString)
	if cmdStr == "" {
		return StandardUninstallResult{
			Success: true,
			Skipped: true,
			Message: "该软件为绿色免安装版或无标准卸载器，已直接进入残留/目录扫描阶段。",
		}
	}

	exe, args := splitWindowsCommand(cmdStr)
	if exe == "" {
		return StandardUninstallResult{
			Success: false,
			Message: "无法解析卸载命令，可使用「强制扫描残留」进行清理。",
		}
	}

	// 使用 Start-Process -Wait 调用 Windows Shell，天然支持需要 UAC 提权的官方卸载器
	ps := `
$exe = $env:APPSYNC_UNINST_EXE
$arg = $env:APPSYNC_UNINST_ARGS
if ([string]::IsNullOrWhiteSpace($arg)) {
  $p = Start-Process -FilePath $exe -Wait -PassThru
} else {
  $p = Start-Process -FilePath $exe -ArgumentList $arg -Wait -PassThru
}
exit $p.ExitCode
`
	cctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(),
		"APPSYNC_UNINST_EXE="+exe,
		"APPSYNC_UNINST_ARGS="+args,
	)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return StandardUninstallResult{
				Success:  false,
				ExitCode: exitErr.ExitCode(),
				Message:  fmt.Sprintf("卸载程序已退出（退出码 %d），你仍可继续扫描并清理残留。", exitErr.ExitCode()),
			}
		}
		return StandardUninstallResult{
			Success: false,
			Message: fmt.Sprintf("启动卸载程序失败（可能取消了 UAC 授权）：%s", strings.TrimSpace(stderr.String())),
		}
	}
	return StandardUninstallResult{
		Success: true,
		Message: "标准卸载程序已完成，正在扫描深度残留...",
	}
}

func runMSIXUninstall(ctx context.Context, family string) StandardUninstallResult {
	// 从 claude_pzs8sxrjxfjjc 提取前缀用于安全匹配
	prefix := family
	if idx := strings.LastIndex(family, "_"); idx > 0 {
		prefix = family[:idx]
	}
	ps := `
$fam = $env:APPSYNC_MSIX_FAM
$pkg = Get-AppxPackage | Where-Object { $_.PackageFamilyName -ieq $fam -or $_.Name -ieq $env:APPSYNC_MSIX_PREFIX } | Select-Object -First 1
if (-not $pkg) {
  Write-Output "NOT_FOUND"
  exit 0
}
Remove-AppxPackage -Package $pkg.PackageFullName -ErrorAction Stop
Write-Output "REMOVED:$($pkg.PackageFullName)"
`
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(),
		"APPSYNC_MSIX_FAM="+family,
		"APPSYNC_MSIX_PREFIX="+prefix,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return StandardUninstallResult{
			Success: false,
			Message: "MSIX 卸载失败：" + strings.TrimSpace(string(out)),
		}
	}
	return StandardUninstallResult{
		Success: true,
		Message: "MSIX 应用卸载完成：" + strings.TrimSpace(string(out)),
	}
}

// ScanLeftovers 第二步：Geek Uninstaller 风格深度残留扫描（文件目录 + AppData + 快捷方式 + 注册表）
func ScanLeftovers(ctx context.Context, meta scanner.LocalAppMeta, userPortableRoots []string) LeftoverScanResult {
	start := time.Now()
	protected := buildProtectedRoots(userPortableRoots)
	items := make([]LeftoverItem, 0, 16)
	seenPath := make(map[string]bool)

	addItem := func(it LeftoverItem) {
		k := strings.ToLower(string(it.Kind) + "|" + it.Path + "|" + it.ValueName)
		if seenPath[k] {
			return
		}
		seenPath[k] = true
		it.ID = fmt.Sprintf("lo_%d", len(items)+1)
		it.PreSelected = false // 清理是用户逐项选择的独立操作
		items = append(items, it)
	}

	// 1. 原安装目录（或绿色版软件本体目录）
	if meta.Manual && meta.RawExePath != "" && IsSafeDeletablePath(meta.RawExePath, protected) {
		if st, err := os.Lstat(meta.RawExePath); err == nil && st.Mode().IsRegular() {
			addItem(LeftoverItem{Kind: LeftoverFile, Path: meta.RawExePath, SizeBytes: st.Size(), Confidence: "medium", Reason: "手动收录的主程序，仅清理此文件"})
		}
	} else if !meta.Manual && meta.RawInstallDir != "" && IsSafeDeletablePath(meta.RawInstallDir, protected) {
		if st, err := os.Stat(meta.RawInstallDir); err == nil && st.IsDir() {
			reason := "卸载后仍残留的原安装目录"
			if meta.InstallKind == model.InstallKindPortable {
				reason = "绿色免安装软件本体目录"
			}
			addItem(LeftoverItem{
				Kind:        LeftoverDir,
				Path:        filepath.Clean(meta.RawInstallDir),
				SizeBytes:   calcDirSizeSafe(meta.RawInstallDir, 2500),
				Confidence:  "high",
				Reason:      reason,
				PreSelected: true,
			})
		}
	}

	// 2. AppData / LocalAppData / ProgramData 中的精准同名或 <Publisher>\<AppName> 残留目录
	appTokens := extractSafeMatchNames(meta.DisplayName, meta.RawExePath)
	pubTokens := extractSafePublisherNames(meta.Publisher)

	dataRoots := []struct {
		dir   string
		label string
	}{
		{os.Getenv("APPDATA"), "AppData\\Roaming 配置与缓存"},
		{os.Getenv("LOCALAPPDATA"), "AppData\\Local 数据与缓存"},
		{os.Getenv("ProgramData"), "ProgramData 公共数据"},
	}

	for _, dr := range dataRoots {
		if dr.dir == "" {
			continue
		}
		entries, err := os.ReadDir(dr.dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				continue
			}
			full := filepath.Join(dr.dir, e.Name())
			if !IsSafeDeletablePath(full, protected) {
				continue
			}
			entryNorm := normalizeToken(e.Name())
			if entryNorm == "" {
				continue
			}

			// 2a. 直接命中软件名目录（如 %APPDATA%\Snipaste）
			if appTokens[entryNorm] {
				addItem(LeftoverItem{
					Kind:        LeftoverDir,
					Path:        full,
					SizeBytes:   calcDirSizeSafe(full, 2000),
					Confidence:  "medium",
					Reason:      dr.label + "（同名目录，请确认是否保留个人配置）",
					PreSelected: false,
				})
				continue
			}

			// 2b. 命中 <Publisher>\<AppName> 二级目录（绝不删厂商总目录，只扫二级软件子目录）
			if pubTokens[entryNorm] {
				if subEntries, err := os.ReadDir(full); err == nil {
					for _, se := range subEntries {
						if !se.IsDir() {
							continue
						}
						if appTokens[normalizeToken(se.Name())] {
							subFull := filepath.Join(full, se.Name())
							if IsSafeDeletablePath(subFull, protected) {
								addItem(LeftoverItem{
									Kind:        LeftoverDir,
									Path:        subFull,
									SizeBytes:   calcDirSizeSafe(subFull, 2000),
									Confidence:  "medium",
									Reason:      dr.label + "（厂商子目录）",
									PreSelected: false,
								})
							}
						}
					}
				}
			}
		}
	}

	// 3. 关联的桌面 / 开始菜单 / 任务栏 .lnk 快捷方式
	shortcutDir := meta.RawInstallDir
	if meta.Manual {
		shortcutDir = ""
	}
	for _, lnk := range findMatchingShortcuts(ctx, shortcutDir, meta.RawExePath, appTokens) {
		var sz int64
		if st, err := os.Stat(lnk); err == nil {
			sz = st.Size()
		}
		addItem(LeftoverItem{
			Kind:        LeftoverShortcut,
			Path:        lnk,
			SizeBytes:   sz,
			Confidence:  "high",
			Reason:      "指向该软件的桌面/开始菜单/任务栏快捷方式",
			PreSelected: true,
		})
	}

	// 4. 注册表残留（卸载项 + HKCU/HKLM Software 同名项 + Run 开机自启项）
	if meta.RegKeyPath != "" && registryKeyExists(meta.RegKeyPath) {
		addItem(LeftoverItem{
			Kind:        LeftoverRegKey,
			Path:        meta.RegKeyPath,
			Confidence:  "high",
			Reason:      "残留的 Windows 卸载注册表登记项",
			PreSelected: true,
		})
	}

	for _, hive := range []struct {
		key    registry.Key
		prefix string
	}{
		{registry.CURRENT_USER, "HKCU"},
		{registry.LOCAL_MACHINE, "HKLM"},
	} {
		// 扫描 Software\<AppName> 与 Software\<Publisher>\<AppName>
		if swKey, err := registry.OpenKey(hive.key, `Software`, registry.ENUMERATE_SUB_KEYS); err == nil {
			names, _ := swKey.ReadSubKeyNames(-1)
			swKey.Close()
			for _, n := range names {
				norm := normalizeToken(n)
				if appTokens[norm] {
					addItem(LeftoverItem{
						Kind:        LeftoverRegKey,
						Path:        hive.prefix + `\Software\` + n,
						Confidence:  "medium",
						Reason:      "注册表软件配置项（清理前会自动导出 .reg 备份）",
						PreSelected: hive.prefix == "HKCU",
					})
				} else if pubTokens[norm] {
					if pk, err := registry.OpenKey(hive.key, `Software\`+n, registry.ENUMERATE_SUB_KEYS); err == nil {
						subs, _ := pk.ReadSubKeyNames(-1)
						pk.Close()
						for _, sn := range subs {
							if appTokens[normalizeToken(sn)] {
								addItem(LeftoverItem{
									Kind:        LeftoverRegKey,
									Path:        hive.prefix + `\Software\` + n + `\` + sn,
									Confidence:  "medium",
									Reason:      "注册表厂商子配置项（清理前会自动导出 .reg 备份）",
									PreSelected: hive.prefix == "HKCU",
								})
							}
						}
					}
				}
			}
		}
	}

	// 检查 HKCU Run 开机自启残留
	if meta.RawInstallDir != "" {
		runPath := `Software\Microsoft\Windows\CurrentVersion\Run`
		if rk, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.QUERY_VALUE); err == nil {
			valNames, _ := rk.ReadValueNames(-1)
			installLow := strings.ToLower(filepath.Clean(meta.RawInstallDir))
			for _, vn := range valNames {
				if val, _, err := rk.GetStringValue(vn); err == nil {
					if strings.Contains(strings.ToLower(val), installLow) {
						addItem(LeftoverItem{
							Kind:        LeftoverRegValue,
							Path:        `HKCU\` + runPath,
							ValueName:   vn,
							Confidence:  "high",
							Reason:      "指向原安装目录的开机自启注册表值",
							PreSelected: true,
						})
					}
				}
			}
			rk.Close()
		}
	}

	// 排序：高置信度优先 -> 文件/目录按体积降序 -> 注册表
	sort.Slice(items, func(i, j int) bool {
		if items[i].PreSelected != items[j].PreSelected {
			return items[i].PreSelected
		}
		if items[i].SizeBytes != items[j].SizeBytes {
			return items[i].SizeBytes > items[j].SizeBytes
		}
		return items[i].Path < items[j].Path
	})

	var totalBytes int64
	for _, it := range items {
		totalBytes += it.SizeBytes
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

// CleanLeftovers 第三步：安全可回滚清理（文件移入 Windows 回收站，注册表先导出 .reg 备份再删）
func CleanLeftovers(ctx context.Context, backupRootDir, appName string, items []LeftoverItem, userPortableRoots []string) CleanResult {
	protected := buildProtectedRoots(userPortableRoots)
	res := CleanResult{Details: make([]CleanItemResult, 0, len(items))}

	var regItems []LeftoverItem
	var fileItems []LeftoverItem
	for _, it := range items {
		if it.Kind == LeftoverRegKey || it.Kind == LeftoverRegValue {
			regItems = append(regItems, it)
		} else {
			fileItems = append(fileItems, it)
		}
	}

	// 1. 清理文件/目录/快捷方式（全部移入 Windows 回收站，绝不永久粉碎）
	for _, it := range fileItems {
		if !IsSafeDeletablePath(it.Path, protected) {
			res.FailedCount++
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: false,
				Message: "被安全护栏拦截：受保护的系统或根目录路径",
			})
			continue
		}
		if err := moveToRecycleBin(ctx, it.Path, it.Kind == LeftoverDir); err != nil {
			res.FailedCount++
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: false,
				Message: "移入回收站失败（可能文件正被占用或需管理员权限）：" + err.Error(),
			})
		} else {
			res.DeletedCount++
			res.FreedBytes += it.SizeBytes
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: true,
				Message: "已移入 Windows 回收站（可随时还原）",
			})
		}
	}

	// 2. 清理注册表前，统一先导出 .reg 备份至 .localdata/uninstall-backups/
	if len(regItems) > 0 {
		ts := time.Now().Format("20060102_150405")
		safeApp := regexp.MustCompile(`[^a-zA-Z0-9\p{Han}_-]+`).ReplaceAllString(appName, "_")
		if safeApp == "" {
			safeApp = "app"
		}
		dirErr := os.MkdirAll(backupRootDir, 0700)
		var backupDir string
		if dirErr == nil {
			backupDir, dirErr = os.MkdirTemp(backupRootDir, ts+"_"+safeApp+"-*")
		}

		for idx, it := range regItems {
			// 自动导出备份
			regFile := filepath.Join(backupDir, fmt.Sprintf("backup_%02d.reg", idx+1))
			backupErr := dirErr
			if backupErr == nil {
				if !IsSafeDeletableRegKey(it.Path) || (it.Kind == LeftoverRegValue && it.ValueName == "") {
					backupErr = errors.New("不允许清理该注册表项")
				} else {
					backupErr = runHidden(ctx, "reg", "export", it.Path, regFile, "/y")
					if backupErr == nil {
						backupErr = verifyRegExport(regFile, it.Path)
					}
				}
			}
			if backupErr != nil {
				res.FailedCount++
				res.Details = append(res.Details, CleanItemResult{Path: it.Path, Message: "未能验证备份，保留原注册表项：" + backupErr.Error()})
				continue
			}
			res.RegBackupDir = backupDir

			var err error
			if it.Kind == LeftoverRegValue && it.ValueName != "" {
				err = runHidden(ctx, "reg", "delete", it.Path, "/v", it.ValueName, "/f")
			} else {
				err = runHidden(ctx, "reg", "delete", it.Path, "/f")
			}

			if err != nil {
				res.FailedCount++
				res.Details = append(res.Details, CleanItemResult{
					Path:    it.Path,
					Success: false,
					Message: "删除注册表失败（HKLM 项可能需要管理员权限）：" + err.Error(),
				})
			} else {
				res.DeletedCount++
				res.Details = append(res.Details, CleanItemResult{
					Path:    it.Path,
					Success: true,
					Message: "已备份 .reg 并清理",
				})
			}
		}
	}

	return res
}

// --- 五重安全护栏核心校验函数 ---

func verifyRegExport(path, key string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data := make([]byte, 8192)
	n, err := f.Read(data)
	if err != nil {
		return err
	}
	if n < 4 || data[0] != 0xff || data[1] != 0xfe {
		return errors.New("注册表导出文件无效")
	}
	units := make([]uint16, 0, n/2)
	for i := 2; i+1 < n; i += 2 {
		units = append(units, binary.LittleEndian.Uint16(data[i:i+2]))
	}
	text := strings.ToLower(string(utf16.Decode(units)))
	key = strings.ToLower(key)
	key = strings.Replace(key, "hkcu\\", "hkey_current_user\\", 1)
	key = strings.Replace(key, "hklm\\", "hkey_local_machine\\", 1)
	if !strings.HasPrefix(text, "windows registry editor version 5.00") || !strings.Contains(text, "\n["+key+"]") {
		return errors.New("备份中缺少目标注册表项")
	}
	return nil
}

func buildProtectedRoots(userPortableRoots []string) []string {
	raw := []string{
		`C:\`, `D:\`, `E:\`, `F:\`,
		`C:\Windows`, `C:\Users`,
		os.Getenv("SystemRoot"),
		os.Getenv("ProgramFiles"),
		os.Getenv("ProgramFiles(x86)"),
		os.Getenv("ProgramData"),
		os.Getenv("USERPROFILE"),
		os.Getenv("APPDATA"),
		os.Getenv("LOCALAPPDATA"),
		filepath.Join(os.Getenv("USERPROFILE"), "Desktop"),
		filepath.Join(os.Getenv("USERPROFILE"), "Documents"),
		filepath.Join(os.Getenv("USERPROFILE"), "Downloads"),
		filepath.Join(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`),
		filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`),
	}
	raw = append(raw, userPortableRoots...)

	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		out = append(out, strings.ToLower(strings.TrimRight(filepath.Clean(r), `\/`)))
	}
	return out
}

// IsSafeDeletablePath 硬性路径安全校验（防御任何误删系统目录或根目录的可能）
func IsSafeDeletablePath(target string, protectedRoots []string) bool {
	if strings.TrimSpace(target) == "" || !filepath.IsAbs(target) {
		return false
	}
	cleaned := filepath.Clean(target)
	low := strings.ToLower(strings.TrimRight(cleaned, `\/`))
	// 禁止盘符根（如 c: 或 d:）
	if len(low) <= 3 {
		return false
	}
	// 禁止 C:\Windows 内部任何路径
	if strings.HasPrefix(low, `c:\windows`) {
		return false
	}
	// 禁止恰好等于任何受保护根目录（如 C:\Program Files、E:\Software、%APPDATA%）
	for _, pr := range protectedRoots {
		if pr != "" && low == pr {
			return false
		}
	}
	return true
}

// IsSafeDeletableRegKey 禁止删除根键或顶层 Software / Uninstall 分支本身
func IsSafeDeletableRegKey(regPath string) bool {
	p := strings.ToLower(strings.TrimRight(strings.TrimSpace(regPath), `\`))
	parts := strings.Split(p, `\`)
	if len(parts) < 3 {
		return false
	}
	if parts[0] != "hkcu" && parts[0] != "hklm" {
		return false
	}
	// HKCU\Software\Microsoft 绝不允许整体删
	if len(parts) == 3 && parts[1] == "software" && forbiddenGenericTokens[parts[2]] {
		return false
	}
	if strings.HasSuffix(p, `\uninstall`) || strings.HasSuffix(p, `\software`) {
		return false
	}
	return true
}

func normalizeToken(s string) string {
	// 去掉版本号后缀（如 "App 2.4.0" -> "app"）
	cleaned := regexp.MustCompile(`(?i)\b(v?\d+(\.\d+)+|x64|x86|64-bit|32-bit|portable|setup|installer)\b`).ReplaceAllString(s, "")
	var b strings.Builder
	for _, r := range strings.ToLower(cleaned) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || (r >= 0x4e00 && r <= 0x9fff) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func extractSafeMatchNames(displayName, rawExePath string) map[string]bool {
	out := make(map[string]bool)
	tryAdd := func(s string) {
		t := normalizeToken(s)
		if len([]rune(t)) < 3 || forbiddenGenericTokens[t] {
			return
		}
		out[t] = true
	}
	tryAdd(displayName)
	if rawExePath != "" {
		stem := strings.TrimSuffix(filepath.Base(rawExePath), filepath.Ext(rawExePath))
		tryAdd(stem)
	}
	return out
}

func extractSafePublisherNames(publisher string) map[string]bool {
	out := make(map[string]bool)
	t := normalizeToken(publisher)
	if len([]rune(t)) >= 3 && !forbiddenGenericTokens[t] {
		out[t] = true
	}
	return out
}

func calcDirSizeSafe(dir string, maxFiles int) int64 {
	var total int64
	count := 0
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() {
			count++
			if count > maxFiles {
				return fs.SkipAll
			}
			if info, err := d.Info(); err == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}

func moveToRecycleBin(ctx context.Context, path string, isDir bool) error {
	ps := `
Add-Type -AssemblyName Microsoft.VisualBasic
$p = $env:APPSYNC_DEL_PATH
if ($env:APPSYNC_DEL_ISDIR -eq "1") {
  [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteDirectory($p, 'OnlyErrorDialogs', 'SendToRecycleBin')
} else {
  [Microsoft.VisualBasic.FileIO.FileSystem]::DeleteFile($p, 'OnlyErrorDialogs', 'SendToRecycleBin')
}
`
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	isDirVal := "0"
	if isDir {
		isDirVal = "1"
	}
	cmd.Env = append(os.Environ(), "APPSYNC_DEL_PATH="+path, "APPSYNC_DEL_ISDIR="+isDirVal)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

func runHidden(ctx context.Context, bin string, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return nil
}

func registryKeyExists(fullPath string) bool {
	parts := strings.SplitN(fullPath, `\`, 2)
	if len(parts) != 2 {
		return false
	}
	var hive registry.Key
	switch strings.ToUpper(parts[0]) {
	case "HKCU":
		hive = registry.CURRENT_USER
	case "HKLM":
		hive = registry.LOCAL_MACHINE
	default:
		return false
	}
	k, err := registry.OpenKey(hive, parts[1], registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

func findMatchingShortcuts(ctx context.Context, rawInstallDir, rawExePath string, appTokens map[string]bool) []string {
	const ps = `
[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$dirs = @(
  "$env:APPDATA\Microsoft\Windows\Start Menu\Programs",
  "$env:ProgramData\Microsoft\Windows\Start Menu\Programs",
  "$env:USERPROFILE\Desktop",
  "$env:PUBLIC\Desktop",
  "$env:APPDATA\Microsoft\Internet Explorer\Quick Launch\User Pinned\TaskBar"
)
$ws = New-Object -ComObject WScript.Shell
$out = @()
foreach ($d in $dirs) {
  if (Test-Path $d) {
    Get-ChildItem -Path $d -Filter *.lnk -Recurse -ErrorAction SilentlyContinue | ForEach-Object {
      try {
        $sc = $ws.CreateShortcut($_.FullName)
        $out += [PSCustomObject]@{ Lnk = $_.FullName; Base = $_.BaseName; Target = [string]$sc.TargetPath }
      } catch {}
    }
  }
}
$out | ConvertTo-Json -Compress
`
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", ps)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil
	}
	type scRec struct {
		Lnk    string `json:"Lnk"`
		Base   string `json:"Base"`
		Target string `json:"Target"`
	}
	var list []scRec
	if strings.HasPrefix(raw, "{") {
		var single scRec
		if json.Unmarshal([]byte(raw), &single) == nil {
			list = []scRec{single}
		}
	} else {
		_ = json.Unmarshal([]byte(raw), &list)
	}

	dirLow := strings.ToLower(strings.TrimRight(filepath.Clean(rawInstallDir), `\/`))
	exeLow := strings.ToLower(filepath.Clean(rawExePath))
	var matched []string
	for _, item := range list {
		tLow := strings.ToLower(filepath.Clean(item.Target))
		hit := false
		if rawExePath != "" && tLow == exeLow {
			hit = true
		} else if rawInstallDir != "" && len(dirLow) > 3 && strings.HasPrefix(tLow, dirLow+`\`) {
			hit = true
		} else if appTokens[normalizeToken(item.Base)] && item.Target != "" {
			// 目标已不存在的孤立同名快捷方式
			if _, err := os.Stat(item.Target); os.IsNotExist(err) {
				hit = true
			}
		}
		if hit {
			matched = append(matched, item.Lnk)
		}
	}
	return matched
}

func splitWindowsCommand(cmdLine string) (string, string) {
	s := strings.TrimSpace(cmdLine)
	if s == "" {
		return "", ""
	}
	if strings.HasPrefix(s, `"`) {
		end := strings.Index(s[1:], `"`)
		if end >= 0 {
			return s[1 : end+1], strings.TrimSpace(s[end+2:])
		}
	}
	// 处理 MsiExec.exe /X{GUID} 等无引号带参命令
	if m := regexp.MustCompile(`(?i)^(.+?\.exe)\s*(.*)$`).FindStringSubmatch(s); len(m) >= 3 {
		return strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
	}
	parts := strings.SplitN(s, " ", 2)
	if len(parts) == 2 {
		return parts[0], strings.TrimSpace(parts[1])
	}
	return s, ""
}
