//go:build windows

package ai

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/windows/registry"
)

var winEnvVarRe = regexp.MustCompile(`%([A-Za-z0-9_]+)%`)

// expandWindowsEnvVars 展开 Windows 风格的 %VAR% 环境变量（如 %USERPROFILE%、%APPDATA%）
func expandWindowsEnvVars(s string) string {
	return winEnvVarRe.ReplaceAllStringFunc(s, func(match string) string {
		name := match[1 : len(match)-1]
		if val := os.Getenv(name); val != "" {
			return val
		}
		return match
	})
}

// readRegistryPathDirs 实时读取 Windows 注册表中的用户与系统 PATH（不重启应用也能立即感知新装 CLI / Node.js）
func readRegistryPathDirs() []string {
	var dirs []string
	readOne := func(root registry.Key, subkey string) {
		k, err := registry.OpenKey(root, subkey, registry.QUERY_VALUE)
		if err != nil {
			return
		}
		defer k.Close()
		val, _, err := k.GetStringValue("Path")
		if err != nil || strings.TrimSpace(val) == "" {
			return
		}
		for _, part := range strings.Split(val, ";") {
			p := strings.TrimSpace(strings.Trim(part, `"`))
			if p == "" {
				continue
			}
			p = expandWindowsEnvVars(p)
			if p != "" {
				dirs = append(dirs, p)
			}
		}
	}
	readOne(registry.CURRENT_USER, `Environment`)
	readOne(registry.LOCAL_MACHINE, `SYSTEM\CurrentControlSet\Control\Session Manager\Environment`)
	return dirs
}

// readNpmrcPrefix 读取用户 ~/.npmrc 中自定义的全局 prefix（部分用户会改到 D:\npm-global 等目录）
func readNpmrcPrefix() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(home, ".npmrc"))
	if err != nil {
		return ""
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if idx := strings.IndexByte(line, '='); idx > 0 {
			key := strings.TrimSpace(strings.ToLower(line[:idx]))
			if key == "prefix" {
				val := strings.TrimSpace(strings.Trim(line[idx+1:], `"'`))
				return expandWindowsEnvVars(val)
			}
		}
	}
	return ""
}

// commonCLISearchDirs 返回 Windows 上常见 Agent CLI / 包管理器 / 运行时的默认安装目录
func commonCLISearchDirs() []string {
	home, _ := os.UserHomeDir()
	appData := os.Getenv("APPDATA")
	localAppData := os.Getenv("LOCALAPPDATA")
	programFiles := os.Getenv("ProgramFiles")
	if programFiles == "" {
		programFiles = `C:\Program Files`
	}

	var dirs []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p != "" {
			dirs = append(dirs, p)
		}
	}

	// 1. 实时注册表 PATH（优先级最高，覆盖自定义盘符安装如 E:\Software\NodeJS）
	dirs = append(dirs, readRegistryPathDirs()...)

	// 2. npm / pnpm / bun / volta / nvm / scoop / winget 等主流安装目录
	if prefix := readNpmrcPrefix(); prefix != "" {
		add(prefix)
		add(filepath.Join(prefix, "bin"))
	}
	if appData != "" {
		add(filepath.Join(appData, "npm"))
	}
	if localAppData != "" {
		// OpenAI Codex 官方桌面版/原生安装路径
		add(filepath.Join(localAppData, "Programs", "OpenAI", "Codex", "bin"))
		add(filepath.Join(localAppData, "Programs", "OpenAI", "Codex"))
		add(filepath.Join(localAppData, "Programs", "codex", "bin"))
		add(filepath.Join(localAppData, "Programs", "Claude", "bin"))
		add(filepath.Join(localAppData, "Programs", "nodejs"))
		add(filepath.Join(localAppData, "pnpm"))
		add(filepath.Join(localAppData, "Microsoft", "WinGet", "Links"))
		add(filepath.Join(localAppData, "Microsoft", "WindowsApps"))
		if matches, err := filepath.Glob(filepath.Join(localAppData, "Programs", "Python", "Python*", "Scripts")); err == nil {
			dirs = append(dirs, matches...)
		}
	}
	if appData != "" {
		if matches, err := filepath.Glob(filepath.Join(appData, "Python", "Python*", "Scripts")); err == nil {
			dirs = append(dirs, matches...)
		}
	}
	if home != "" {
		add(filepath.Join(home, ".local", "bin"))
		add(filepath.Join(home, ".codex", "bin"))
		add(filepath.Join(home, ".claude", "local"))
		add(filepath.Join(home, ".claude", "bin"))
		add(filepath.Join(home, ".opencode", "bin"))
		add(filepath.Join(home, ".kimi", "bin"))
		add(filepath.Join(home, ".bun", "bin"))
		add(filepath.Join(home, ".cargo", "bin"))
		add(filepath.Join(home, ".volta", "bin"))
		add(filepath.Join(home, "scoop", "shims"))
		add(filepath.Join(home, ".nvm", "current"))
		if matches, err := filepath.Glob(filepath.Join(home, ".local", "share", "uv", "tools", "*", "Scripts")); err == nil {
			dirs = append(dirs, matches...)
		}
	}
	add(filepath.Join(programFiles, "nodejs"))

	return dedupeDirs(dirs)
}

func dedupeDirs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, d := range in {
		clean := filepath.Clean(strings.TrimSpace(d))
		if clean == "" || clean == "." {
			continue
		}
		key := strings.ToLower(clean)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, clean)
	}
	return out
}

// findBinaryInDirs 在指定目录列表中按优先级查找可执行文件（支持 .exe / .cmd / .bat / .com）
func findBinaryInDirs(candidates []string, dirs []string) (string, string) {
	exts := []string{".exe", ".cmd", ".bat", ".com", ""}
	for _, cand := range candidates {
		cand = strings.TrimSpace(cand)
		if cand == "" {
			continue
		}
		// 如果本身已经是绝对或带目录路径
		if strings.ContainsAny(cand, `/\`) {
			if st, err := os.Stat(cand); err == nil && !st.IsDir() {
				return cand, cand
			}
			continue
		}
		hasExt := filepath.Ext(cand) != ""
		for _, dir := range dirs {
			if hasExt {
				full := filepath.Join(dir, cand)
				if st, err := os.Stat(full); err == nil && !st.IsDir() {
					return cand, full
				}
				continue
			}
			for _, ext := range exts {
				full := filepath.Join(dir, cand+ext)
				if st, err := os.Stat(full); err == nil && !st.IsDir() {
					return cand, full
				}
			}
		}
	}
	return "", ""
}

// findBinaryWindows 智能探测本机 CLI 可执行文件：先 LookPath，再查注册表实时 PATH 与常见安装目录
func findBinaryWindows(candidates []string) (string, string) {
	for _, b := range candidates {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		if path, err := exec.LookPath(b); err == nil {
			return b, path
		}
	}
	if bin, full := findBinaryInDirs(candidates, commonCLISearchDirs()); full != "" {
		return bin, full
	}
	if len(candidates) > 0 {
		return candidates[0], ""
	}
	return "", ""
}

// buildEnhancedEnv 构造包含实时注册表 PATH 与常用 CLI/Node 目录的环境变量切片，确保新装的 .cmd shim 能找到 node.exe
func buildEnhancedEnv(extraDirs ...string) []string {
	env := os.Environ()
	var pathDirs []string
	for _, d := range extraDirs {
		if strings.TrimSpace(d) != "" {
			pathDirs = append(pathDirs, d)
		}
	}
	pathDirs = append(pathDirs, commonCLISearchDirs()...)

	pathIdx := -1
	pathKey := "PATH"
	for i, kv := range env {
		if eq := strings.IndexByte(kv, '='); eq > 0 {
			k := kv[:eq]
			if strings.EqualFold(k, "PATH") {
				pathIdx = i
				pathKey = k
				for _, p := range strings.Split(kv[eq+1:], ";") {
					if strings.TrimSpace(p) != "" {
						pathDirs = append(pathDirs, p)
					}
				}
				break
			}
		}
	}
	merged := strings.Join(dedupeDirs(pathDirs), ";")
	if pathIdx >= 0 {
		env[pathIdx] = pathKey + "=" + merged
	} else {
		env = append(env, "PATH="+merged)
	}
	return env
}
