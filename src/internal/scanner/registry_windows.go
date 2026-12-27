//go:build windows

package scanner

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

type rawRegApp struct {
	DisplayIcon          string
	Name                 string
	Version              string
	Publisher            string
	URLInfo              string
	InstallLocation      string
	ExePath              string
	UninstallString      string
	QuietUninstallString string
	RegKeyPath           string
	BundleUpgradeCode    string
	WinGetPackageID      string
	WinGetSourceID       string
	InferredEntry        bool
}

var noiseNameRe = regexp.MustCompile(`(?i)` + strings.Join([]string{
	`^microsoft visual c\+\+`,
	`^microsoft \.net`,
	`^windows sdk`,
	`^windows software development kit`,
	`^microsoft update health tools`,
	`^microsoft edge webview2`,
	`^update for `,
	`^security update for `,
	`^kb\d+`,
	`^intel\(r\)`,
	`^realtek`,
	`^nvidia (graphics|physx|hd audio|usbc|frameview|nview)`,
	`^amd (chipset|software|gpio|psp|smbus)`,
	`^vulkan run time`,
	`^directx`,
	`^driver package installer`,
	`^windows driver package`,
	`^python \d+\.\d+.*(core interpreter|standard library|development libraries|executables|pip bootstrap|tcl/tk|test suite|documentation|utility scripts|launcher)`,
}, "|"))

var helperExeNames = map[string]bool{
	"unins000.exe":          true,
	"unins001.exe":          true,
	"uninstall.exe":         true,
	"uninst.exe":            true,
	"update.exe":            true,
	"updater.exe":           true,
	"crashpad_handler.exe":  true,
	"squirrel.exe":          true,
	"elevate.exe":           true,
	"createdump.exe":        true,
	"vc_redist.x64.exe":     true,
	"vc_redist.x86.exe":     true,
	"setup.exe":             true,
	"dpinst.exe":            true,
	"dpinst32.exe":          true,
	"dpinst64.exe":          true,
	"appsync.exe":           true,
	"doubaoimesettings.exe": true,
	"doubaoimeassist.exe":   true,
	"doubaolinkrouter.exe":  true,
}

var (
	// 匹配软件自带的卸载程序、更新守护进程、崩溃上报器与内置 Web 容器辅助进程（如 TIMUninst.exe、WeChatUpdate.exe、WeChatAppEx.exe）
	helperExePatternRe = regexp.MustCompile(`(?i)(^unins\d*\.exe$|^uninst.*\.exe$|^uninstall.*\.exe$|uninst\.exe$|uninstall\.exe$|update\.exe$|updater\.exe$|autoupdate.*\.exe$|appex\.exe$|crashreport.*\.exe$|bugreport.*\.exe$|crashpad.*\.exe$|setup\.exe$|helper\.exe$|^dpinst.*\.exe$|^appsync.*\.exe$)`)
	// 匹配开始菜单中软件自带的“卸载XXX / 修复XXX / Uninstall XXX”快捷方式名及系统驱动安装器
	helperNamePatternRe = regexp.MustCompile(`(?i)^(卸载|移除|删除|修复|uninstall\s+|remove\s+|repair\s+|modify\s+)|(卸载程序|安装程序|自动更新|升级程序|仅用做移除|仅用于移除|crash\s*reporter|update\s*service|driver\s*package\s*installer|\bdpinst\b)`)
	setupNamePatternRe  = regexp.MustCompile(`(?i)(^|[._\s-])(setup|installer|install)([._\s-]|$)|installshield.*launcher|nsis.*installer|inno setup`)
)

// isUninstallerOrHelper 判断是否为软件自带的卸载器、自动更新器或内部辅助进程（绝不误杀 Geek Uninstaller 等正规卸载工具）
func isUninstallerOrHelper(exePath, nameHint string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(exePath)))
	name := strings.TrimSpace(nameHint)
	nameLow := strings.ToLower(name)

	// 白名单保护常见独立工具软件（防止名称含 Uninstaller 的正规软件被误伤）
	if strings.Contains(nameLow, "geek uninstaller") ||
		strings.Contains(nameLow, "revo uninstaller") ||
		strings.Contains(nameLow, "hibit uninstaller") ||
		strings.Contains(nameLow, "bcuninstaller") ||
		strings.Contains(nameLow, "bulk crap uninstaller") {
		return false
	}

	if base != "" {
		if helperExeNames[base] || helperExePatternRe.MatchString(base) {
			return true
		}
		// 排除带“卸载”字样的中文可执行文件
		if strings.Contains(base, "卸载") {
			return true
		}
	}
	return helperNamePatternRe.MatchString(name) || printingDriverRE.MatchString(name) || isDoubaoComponent(CanonicalAppKey(name))
}

func scanUninstallRegistry() []rawRegApp {
	roots := []struct {
		key  registry.Key
		path string
	}{
		{registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall`},
		{registry.CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall`},
	}

	var apps []rawRegApp
	for _, rt := range roots {
		k, err := registry.OpenKey(rt.key, rt.path, registry.ENUMERATE_SUB_KEYS)
		if err != nil {
			continue
		}
		subkeys, err := k.ReadSubKeyNames(-1)
		k.Close()
		if err != nil {
			continue
		}
		sort.Strings(subkeys)
		for _, sub := range subkeys {
			sk, err := registry.OpenKey(rt.key, rt.path+`\`+sub, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			displayName := strings.TrimSpace(readRegStr(sk, "DisplayName"))
			if displayName == "" {
				sk.Close()
				continue
			}
			if sysComp, _, err := sk.GetIntegerValue("SystemComponent"); err == nil && sysComp == 1 {
				sk.Close()
				continue
			}
			if readRegStr(sk, "ParentKeyName") != "" {
				sk.Close()
				continue
			}
			relType := readRegStr(sk, "ReleaseType")
			if relType == "Update" || relType == "Security Update" || relType == "Hotfix" {
				sk.Close()
				continue
			}
			if noiseNameRe.MatchString(displayName) {
				sk.Close()
				continue
			}

			installLoc := expandWindowsEnv(strings.Trim(strings.TrimSpace(readRegStr(sk, "InstallLocation")), `"`))
			if !isScopedInstallDir(installLoc) {
				installLoc = ""
			}
			displayIcon := strings.TrimSpace(readRegStr(sk, "DisplayIcon"))
			urlInfo := readRegStr(sk, "URLInfoAbout")
			publisher := strings.TrimSpace(readRegStr(sk, "Publisher"))
			version := strings.TrimSpace(readRegStr(sk, "DisplayVersion"))
			uninstStr := strings.TrimSpace(readRegStr(sk, "UninstallString"))
			quietUninst := strings.TrimSpace(readRegStr(sk, "QuietUninstallString"))
			wingetPackageID := readRegStr(sk, "WinGetPackageIdentifier")
			wingetSourceID := readRegStr(sk, "WinGetSourceIdentifier")
			var upgradeCode string
			if codes, _, err := sk.GetStringsValue("BundleUpgradeCode"); err == nil && len(codes) == 1 {
				upgradeCode = strings.ToUpper(strings.TrimSpace(codes[0]))
			}
			sk.Close()

			regHivePrefix := "HKLM"
			if rt.key == registry.CURRENT_USER {
				regHivePrefix = "HKCU"
			}
			fullRegKey := regHivePrefix + `\` + rt.path + `\` + sub

			exePath := cleanExeFromIconOrCmd(displayIcon)
			if !isAppExecutablePath(exePath) || (installLoc != "" && !pathInside(exePath, installLoc)) {
				exePath = ""
			}
			inferredEntry := false
			if exePath == "" && installLoc != "" {
				var exact bool
				exePath, exact = searchAppExeInDir(installLoc, displayName)
				inferredEntry = exePath != "" && !exact
			}
			if exePath == "" && normalizeKey(publisher) == "pythonsoftwarefoundation" {
				if pythonExe, productVersion := registeredPythonEntry(rt.key, rt.path, displayName); pythonExe != "" {
					exePath, installLoc, version = pythonExe, filepath.Dir(pythonExe), productVersion
				}
			}
			if exePath == "" && CanonicalAppKey(displayName) == "tailscale" && normalizeKey(publisher) == "tailscaleinc" {
				if serviceEntry := registeredTailscaleEntry(); serviceEntry != "" {
					exePath, installLoc, inferredEntry = serviceEntry, filepath.Dir(serviceEntry), true
				}
			}
			if exePath == "" && CanonicalAppKey(displayName) == "onedrive" && normalizeKey(publisher) == "microsoftcorporation" {
				if client := registeredOneDriveEntry(uninstStr, version); client != "" {
					exePath, installLoc, inferredEntry = client, filepath.Dir(client), true
				}
			}

			apps = append(apps, rawRegApp{
				DisplayIcon:          displayIcon,
				Name:                 displayName,
				Version:              version,
				Publisher:            publisher,
				URLInfo:              strings.TrimSpace(urlInfo),
				InstallLocation:      installLoc,
				ExePath:              exePath,
				UninstallString:      uninstStr,
				QuietUninstallString: quietUninst,
				RegKeyPath:           fullRegKey,
				BundleUpgradeCode:    upgradeCode,
				WinGetPackageID:      wingetPackageID,
				WinGetSourceID:       wingetSourceID,
				InferredEntry:        inferredEntry,
			})
		}
	}
	return apps
}

var pythonDisplayVersion = regexp.MustCompile(`(?i)^python (\d+\.\d+)\.(\d+(?:[a-z]+\d+)?) \((32|64)-bit\)$`)
var oneDriveUninstallSwitch = regexp.MustCompile(`(?i)\s/uninstall(?:\s|$)`)

func registeredOneDriveEntry(uninstallCommand, version string) string {
	if !oneDriveUninstallSwitch.MatchString(uninstallCommand) || !numericVersion.MatchString(version) {
		return ""
	}
	setup := cleanExeFromIconOrCmd(uninstallCommand)
	versionDir := filepath.Dir(setup)
	if !strings.EqualFold(filepath.Base(setup), "OneDriveSetup.exe") ||
		!sameIdentityValue(comparableVersion(filepath.Base(versionDir)), comparableVersion(version)) {
		return ""
	}
	dir := filepath.Dir(versionDir)
	if !isScopedInstallDir(dir) || CanonicalAppKey(filepath.Base(dir)) != "onedrive" {
		return ""
	}
	entry := filepath.Join(dir, "OneDrive.exe")
	if info, err := os.Stat(entry); err == nil && info.Mode().IsRegular() {
		return entry
	}
	return ""
}

func registeredTailscaleEntry() string {
	key, err := registry.OpenKey(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Services\Tailscale`, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	daemon := cleanExeFromIconOrCmd(readRegStr(key, "ImagePath"))
	key.Close()
	dir := filepath.Dir(daemon)
	if !strings.EqualFold(filepath.Base(daemon), "tailscaled.exe") || !isScopedInstallDir(dir) {
		return ""
	}
	gui := filepath.Join(dir, "tailscale-ipn.exe")
	if info, err := os.Stat(gui); err == nil && info.Mode().IsRegular() {
		return gui
	}
	return ""
}

// Python.org installers publish the interpreter independently of the bundle's
// uninstall record via the PEP 514 registration.
func registeredPythonEntry(hive registry.Key, uninstallPath, displayName string) (string, string) {
	match := pythonDisplayVersion.FindStringSubmatch(displayName)
	if match == nil {
		return "", ""
	}
	root := `SOFTWARE\Python\PythonCore\`
	if strings.Contains(uninstallPath, `\WOW6432Node\`) {
		root = `SOFTWARE\WOW6432Node\Python\PythonCore\`
	}
	tag, err := registry.OpenKey(hive, root+match[1], registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	productVersion, architecture := readRegStr(tag, "Version"), readRegStr(tag, "SysArchitecture")
	tag.Close()
	if !strings.EqualFold(match[1]+"."+match[2], productVersion) || !strings.EqualFold(match[3]+"bit", architecture) {
		return "", ""
	}
	key, err := registry.OpenKey(hive, root+match[1]+`\InstallPath`, registry.QUERY_VALUE)
	if err != nil {
		return "", ""
	}
	dir, exe := expandWindowsEnv(readRegStr(key, "")), cleanExeFromIconOrCmd(readRegStr(key, "ExecutablePath"))
	key.Close()
	if !isScopedInstallDir(dir) || !pathInside(exe, dir) || !strings.EqualFold(filepath.Base(exe), "python.exe") || !isAppExecutablePath(exe) {
		return "", ""
	}
	return exe, productVersion
}

func scanUserAssistAndMuiCache() (map[string]int, map[string]bool) {
	runs := make(map[string]int)
	uaBase := `Software\Microsoft\Windows\CurrentVersion\Explorer\UserAssist`
	if root, err := registry.OpenKey(registry.CURRENT_USER, uaBase, registry.ENUMERATE_SUB_KEYS); err == nil {
		guids, _ := root.ReadSubKeyNames(-1)
		root.Close()
		for _, g := range guids {
			ck, err := registry.OpenKey(registry.CURRENT_USER, uaBase+`\`+g+`\Count`, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			vals, _ := ck.ReadValueNames(-1)
			for _, vn := range vals {
				decoded := rot13(vn)
				low := strings.ToLower(decoded)
				if family, _ := parseMSIXAppID(low); !strings.HasSuffix(low, ".exe") && family == "" {
					continue
				}
				if filepath.IsAbs(decoded) {
					low = windowsPathKey(decoded)
				}
				cnt := 1
				if buf, _, err := ck.GetBinaryValue(vn); err == nil && len(buf) >= 8 {
					c := int(binary.LittleEndian.Uint32(buf[4:8]))
					if c > cnt {
						cnt = c
					}
				}
				if cnt > runs[low] {
					runs[low] = cnt
				}
			}
			ck.Close()
		}
	}

	mui := make(map[string]bool)
	muiPath := `Software\Classes\Local Settings\Software\Microsoft\Windows\Shell\MuiCache`
	if mk, err := registry.OpenKey(registry.CURRENT_USER, muiPath, registry.QUERY_VALUE); err == nil {
		vals, _ := mk.ReadValueNames(-1)
		mk.Close()
		exeRe := regexp.MustCompile(`(?i)^(.+?\.exe)(?:\.(?:FriendlyAppName|ApplicationCompany))?$`)
		for _, vn := range vals {
			m := exeRe.FindStringSubmatch(vn)
			if len(m) >= 2 {
				p := m[1]
				if _, err := os.Stat(p); err == nil {
					mui[windowsPathKey(p)] = true
				}
			}
		}
	}

	return runs, mui
}

func readRegStr(k registry.Key, name string) string {
	v, _, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	return v
}

var exeInCmdRe = regexp.MustCompile(`(?i)(.+?\.exe)\b`)

func cleanExeFromIconOrCmd(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		parts := strings.Split(s, `"`)
		if len(parts) >= 2 {
			s = parts[1]
		}
	} else {
		if idx := strings.Index(s, ","); idx > 0 {
			s = s[:idx]
		}
		if m := exeInCmdRe.FindStringSubmatch(s); len(m) >= 2 {
			s = m[1]
		}
	}
	s = expandWindowsEnv(strings.TrimSpace(s))
	if strings.EqualFold(filepath.Ext(s), ".exe") {
		if st, err := os.Stat(s); err == nil && !st.IsDir() {
			return s
		}
	}
	return ""
}

func expandWindowsEnv(s string) string {
	re := regexp.MustCompile(`%([^%]+)%`)
	return re.ReplaceAllStringFunc(s, func(m string) string {
		key := m[1 : len(m)-1]
		if v := os.Getenv(key); v != "" {
			return v
		}
		return m
	})
}

func findMainExeInDir(dir, hint string) string {
	exe, _ := searchAppExeInDir(dir, hint)
	return exe
}

func findRegisteredExeInDir(dir, hint string) string {
	if exe, exact := searchAppExeInDir(dir, hint); exact {
		return exe
	}
	return ""
}

func searchAppExeInDir(dir, hint string) (exe string, exact bool) {
	if !filepath.IsAbs(dir) || isNonAppDirectory(dir) {
		return "", false
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	var exes []string
	collect := func(base string, list []os.DirEntry) {
		for _, e := range list {
			path := filepath.Join(base, e.Name())
			if e.Type().IsRegular() && isAppExecutablePath(path) {
				exes = append(exes, path)
			}
		}
	}
	collect(dir, entries)
	hintKey := CanonicalAppKey(hint)
	for _, ex := range exes {
		if hintKey != "" && CanonicalAppKey(executableStem(ex)) == hintKey {
			return ex, true
		}
	}
	rootExes := len(exes)
	for _, e := range entries {
		if !e.IsDir() || !isApplicationBin(e.Name()) {
			continue
		}
		sub := filepath.Join(dir, e.Name())
		if items, err := os.ReadDir(sub); err == nil {
			collect(sub, items)
		}
	}
	for _, ex := range exes[rootExes:] {
		if hintKey != "" && CanonicalAppKey(executableStem(ex)) == hintKey {
			return ex, true
		}
	}
	if rootExes == 1 || len(exes) == 1 {
		return exes[0], false
	}
	return "", false
}

func rot13(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'm', r >= 'A' && r <= 'M':
			return r + 13
		case r >= 'n' && r <= 'z', r >= 'N' && r <= 'Z':
			return r - 13
		default:
			return r
		}
	}, s)
}
