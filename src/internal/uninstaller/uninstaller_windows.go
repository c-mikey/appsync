//go:build windows

package uninstaller

import (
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
	"golang.org/x/sys/windows"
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
	PreSelected bool         `json:"preSelected"` // Windows 清理项目由用户勾选
}

// UninstallPlan 前端打开卸载弹窗时展示的概要信息
type UninstallPlan struct {
	AppID            string            `json:"appId"`
	DisplayName      string            `json:"displayName"`
	InstallKind      model.InstallKind `json:"installKind"`
	HasUninstaller   bool              `json:"hasUninstaller"`
	UninstallCmd     string            `json:"uninstallCmd,omitempty"`
	QuietUninstaller bool              `json:"quietUninstaller,omitempty"`
	InstallDir       string            `json:"installDir,omitempty"`
	MSIXFamily       string            `json:"msixFamily,omitempty"`
	RecommendedFlow  string            `json:"recommendedFlow"`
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
	"main": true, "run": true, "start": true, "launch": true, "application": true,
	"appdata": true, "programdata": true, "preferences": true, "config": true,
}

// BuildPlan 生成卸载弹窗初始方案
func BuildPlan(meta scanner.LocalAppMeta) UninstallPlan {
	plan := UninstallPlan{
		AppID:           meta.AppID,
		DisplayName:     meta.DisplayName,
		InstallKind:     meta.InstallKind,
		RecommendedFlow: "unavailable",
	}
	switch {
	case meta.InstallKind == model.InstallKindMSIX:
		if isRemovableMSIXFamily(meta.MSIXFamily) {
			plan.MSIXFamily = meta.MSIXFamily
			plan.HasUninstaller = true
			plan.RecommendedFlow = "msix_only"
		}
	case CanScanLeftovers(meta):
		plan.UninstallCmd, plan.QuietUninstaller = preferredUninstallCommand(meta)
		plan.HasUninstaller = plan.UninstallCmd != ""
		plan.InstallDir = meta.RawInstallDir
		plan.RecommendedFlow = "standard_then_scan"
		if !plan.HasUninstaller && meta.InstallKind == model.InstallKindPortable {
			plan.RecommendedFlow = "portable_direct_scan"
		}
	}
	return plan
}

func CanScanLeftovers(meta scanner.LocalAppMeta) bool {
	switch meta.InstallKind {
	case model.InstallKindInstaller, model.InstallKindPortable:
		if key, err := openUninstallRegistration(meta.RegKeyPath); err == nil {
			defer key.Close()
			return !protectedUninstallRegistration(key)
		}
		return true
	}
	return false
}

// ScanLeftovers 第二步：Geek Uninstaller 风格深度残留扫描（文件目录 + AppData + 快捷方式 + 注册表）
func ScanLeftovers(ctx context.Context, meta scanner.LocalAppMeta, userPortableRoots []string) LeftoverScanResult {
	if !CanScanLeftovers(meta) {
		return LeftoverScanResult{AppID: meta.AppID, DisplayName: meta.DisplayName, ScannedAt: model.NowRFC3339(), Items: []LeftoverItem{}}
	}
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

	ownedDir := leftoverInstallDir(meta, protected)
	if ownedDir != "" {
		reason := "与软件名称匹配的安装目录，请核对目录中的内容"
		if meta.InstallKind == model.InstallKindPortable {
			reason = "便携软件目录，请核对目录中的内容"
		}
		addItem(LeftoverItem{Kind: LeftoverDir, Path: ownedDir, SizeBytes: calcDirSizeSafe(ownedDir, 2500), Confidence: "high", Reason: reason})
	} else if strings.EqualFold(filepath.Ext(meta.RawExePath), ".exe") {
		if st, ok := safeExistingItem(meta.RawExePath, LeftoverFile, protected); ok {
			addItem(LeftoverItem{Kind: LeftoverFile, Path: filepath.Clean(meta.RawExePath), SizeBytes: st.Size(), Confidence: "high", Reason: "检测到的主程序文件"})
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
			if _, ok := safeExistingItem(full, LeftoverDir, protected); !ok {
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
							if _, ok := safeExistingItem(subFull, LeftoverDir, protected); ok {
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
	for _, lnk := range findMatchingShortcuts(ctx, ownedDir, meta.RawExePath) {
		st, ok := safeExistingItem(lnk, LeftoverShortcut, protected)
		if !ok {
			continue
		}
		addItem(LeftoverItem{
			Kind:        LeftoverShortcut,
			Path:        lnk,
			SizeBytes:   st.Size(),
			Confidence:  "high",
			Reason:      "指向该软件的桌面/开始菜单/任务栏快捷方式",
			PreSelected: true,
		})
	}

	// 4. 注册表残留（卸载项 + HKCU/HKLM Software 同名项 + Run 开机自启项）
	if key, err := openUninstallRegistration(meta.RegKeyPath); err == nil {
		key.Close()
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
	if ownedDir != "" || meta.RawExePath != "" {
		runPath := `Software\Microsoft\Windows\CurrentVersion\Run`
		if rk, err := registry.OpenKey(registry.CURRENT_USER, runPath, registry.QUERY_VALUE); err == nil {
			valNames, _ := rk.ReadValueNames(-1)
			for _, vn := range valNames {
				if val, _, err := rk.GetStringValue(vn); err == nil {
					if vn != "" && startupMatchesApp(val, ownedDir, meta.RawExePath) {
						addItem(LeftoverItem{
							Kind:        LeftoverRegValue,
							Path:        `HKCU\` + runPath,
							ValueName:   vn,
							Confidence:  "high",
							Reason:      "指向此软件的开机自启注册表值",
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
		if items[i].Confidence != items[j].Confidence {
			return items[i].Confidence == "high"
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

func leftoverInstallDir(meta scanner.LocalAppMeta, protected []string) string {
	dir := meta.RawInstallDir
	if meta.Manual {
		return ""
	}
	if _, ok := safeExistingItem(dir, LeftoverDir, protected); !ok {
		return ""
	}
	if meta.RawExePath != "" && !pathUnderWindowsDir(meta.RawExePath, dir) {
		return ""
	}
	if meta.InstallKind == model.InstallKindPortable && meta.RawExePath != "" {
		return filepath.Clean(dir)
	}
	names := extractSafeMatchNames(meta.DisplayName, "")
	if names[normalizeToken(filepath.Base(dir))] {
		return filepath.Clean(dir)
	}
	return ""
}

func startupMatchesApp(command, dir, exe string) bool {
	expanded, err := registry.ExpandString(command)
	if err != nil {
		return false
	}
	target, _ := splitWindowsCommand(expanded)
	return localWindowsPath(target) && (sameWindowsPath(target, exe) || pathUnderWindowsDir(target, dir))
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
		if _, ok := safeExistingItem(it.Path, it.Kind, protected); !ok {
			res.FailedCount++
			res.Details = append(res.Details, CleanItemResult{
				Path:    it.Path,
				Success: false,
				Message: "目标已变化、位于受保护位置或经过链接，请重新核对",
			})
			continue
		}
		if err := moveToRecycleBin(ctx, it.Path); err != nil {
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
				if !isSafeRegistryItem(it) {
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
		os.Getenv("ProgramW6432"),
		os.Getenv("ProgramData"),
		os.Getenv("USERPROFILE"),
		os.Getenv("PUBLIC"),
		os.Getenv("APPDATA"),
		os.Getenv("LOCALAPPDATA"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Desktop"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Documents"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Downloads"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Pictures"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Videos"),
		windowsSubdir(os.Getenv("USERPROFILE"), "Music"),
		windowsSubdir(os.Getenv("PUBLIC"), "Desktop"),
		windowsSubdir(os.Getenv("APPDATA"), `Microsoft\Windows\Start Menu\Programs`),
		windowsSubdir(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`),
	}
	raw = append(raw, userPortableRoots...)

	out := make([]string, 0, len(raw))
	for _, r := range raw {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		out = append(out, filepath.Clean(r))
	}
	return out
}

// IsSafeDeletableRegKey 禁止删除根键或顶层 Software / Uninstall 分支本身
func IsSafeDeletableRegKey(regPath string) bool {
	_, _, validUninstall := uninstallRegistrationParts(regPath)
	if validUninstall {
		return true
	}
	parts := strings.Split(strings.ToLower(regPath), `\`)
	if len(parts) < 3 || len(parts) > 4 || parts[1] != "software" || (parts[0] != "hkcu" && parts[0] != "hklm") {
		return false
	}
	for _, name := range parts[2:] {
		if name == "" || forbiddenGenericTokens[normalizeToken(name)] || name == "uninstall" || name == "wow6432node" || name == "classes" {
			return false
		}
	}
	return true
}

func isSafeRegistryItem(item LeftoverItem) bool {
	if item.Kind == LeftoverRegValue {
		return item.ValueName != "" && strings.EqualFold(item.Path, `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`)
	}
	return item.Kind == LeftoverRegKey && IsSafeDeletableRegKey(item.Path)
}

var appMatchNoise = regexp.MustCompile(`(?i)\b(v?\d+(\.\d+)+|x64|x86|64-bit|32-bit|portable|setup|installer)\b`)

func normalizeToken(s string) string {
	cleaned := appMatchNoise.ReplaceAllString(s, "")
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

func runHidden(ctx context.Context, bin string, args ...string) error {
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(cctx, filepath.Join(systemDir, bin+".exe"), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	if err != nil {
		if message := strings.TrimSpace(string(out)); message != "" {
			return errors.New(message)
		}
		return err
	}
	return nil
}

func systemPowerShell(ctx context.Context, script string) (*exec.Cmd, error) {
	systemDir, err := windows.GetSystemDirectory()
	if err != nil {
		return nil, err
	}
	powershell := filepath.Join(systemDir, "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.CommandContext(ctx, powershell, "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd, nil
}

func findMatchingShortcuts(ctx context.Context, rawInstallDir, rawExePath string) []string {
	if rawInstallDir == "" && rawExePath == "" {
		return nil
	}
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
  if (Test-Path -LiteralPath $d) {
    Get-ChildItem -LiteralPath $d -Filter *.lnk -Recurse -ErrorAction SilentlyContinue | ForEach-Object {
      try {
        $sc = $ws.CreateShortcut($_.FullName)
        $out += [PSCustomObject]@{ Lnk = $_.FullName; Target = [string]$sc.TargetPath }
      } catch {}
    }
  }
}
$out | ConvertTo-Json -Compress
`
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd, err := systemPowerShell(cctx, ps)
	if err != nil {
		return nil
	}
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

	var matched []string
	for _, item := range list {
		if localWindowsPath(item.Target) && (sameWindowsPath(item.Target, rawExePath) || pathUnderWindowsDir(item.Target, rawInstallDir)) {
			matched = append(matched, item.Lnk)
		}
	}
	return matched
}
