//go:build darwin

package ai

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// CLIInstallSpec 描述单个内置本地 Agent CLI 的官方安装与登录方式
type CLIInstallSpec struct {
	Kind        ProviderKind `json:"kind"`
	Name        string       `json:"name"`
	NPMPackage  string       `json:"npmPackage"`
	NativeSHURL string       `json:"nativePsUrl,omitempty"`
	LoginArgs   string       `json:"loginArgs,omitempty"`
	DocsURL     string       `json:"docsUrl"`
}

// CLIInstallResult 一键安装 Agent CLI 或 Node.js 运行时的返回结果
type CLIInstallResult struct {
	Success       bool         `json:"success"`
	Kind          ProviderKind `json:"kind"`
	Name          string       `json:"name"`
	Message       string       `json:"message"`
	InstalledPath string       `json:"installedPath,omitempty"`
	Detail        string       `json:"detail,omitempty"`
	NeedsNodeJS   bool         `json:"needsNodeJs,omitempty"`
	UsedMirror    bool         `json:"usedMirror,omitempty"`
	DocsURL       string       `json:"docsUrl,omitempty"`
}

func BuiltinCLIInstallSpecs() []CLIInstallSpec {
	return []CLIInstallSpec{
		{
			Kind:       ProviderCodexCLI,
			Name:       "OpenAI Codex CLI",
			NPMPackage: "@openai/codex",
			LoginArgs:  "login",
			DocsURL:    "https://github.com/openai/codex",
		},
		{
			Kind:        ProviderClaudeCLI,
			Name:        "Claude Code CLI",
			NPMPackage:  "@anthropic-ai/claude-code",
			NativeSHURL: "https://claude.ai/install.sh",
			DocsURL:     "https://code.claude.com/docs",
		},
		{
			Kind:       ProviderKimiCLI,
			Name:       "Kimi Code / Kimi CLI",
			NPMPackage: "@moonshot-ai/kimi-code",
			DocsURL:    "https://www.kimi.com/coding/docs/",
		},
		{
			Kind:       ProviderQwenCLI,
			Name:       "阿里云 Qwen Code CLI",
			NPMPackage: "@qwen-code/qwen-code@latest",
			DocsURL:    "https://github.com/QwenLM/qwen-code",
		},
		{
			Kind:       ProviderCodeBuddyCLI,
			Name:       "腾讯云 CodeBuddy CLI",
			NPMPackage: "@tencent-ai/codebuddy-code",
			DocsURL:    "https://www.codebuddy.ai/",
		},
		{
			Kind:       ProviderGeminiCLI,
			Name:       "Google Gemini CLI",
			NPMPackage: "@google/gemini-cli",
			DocsURL:    "https://github.com/google-gemini/gemini-cli",
		},
		{
			Kind:       ProviderOpenCodeCLI,
			Name:       "OpenCode CLI",
			NPMPackage: "opencode-ai",
			DocsURL:    "https://opencode.ai/",
		},
	}
}

func GetCLIInstallSpec(kind ProviderKind) (CLIInstallSpec, bool) {
	for _, s := range BuiltinCLIInstallSpecs() {
		if s.Kind == kind {
			return s, true
		}
	}
	return CLIInstallSpec{}, false
}

func providerByKind(kind ProviderKind) *LocalCLIProvider {
	for _, p := range AllBuiltinCLIProviders() {
		if p.kind == kind {
			return p
		}
	}
	return nil
}

func commonMacSearchDirs() []string {
	home, _ := os.UserHomeDir()
	dirs := []string{
		"/opt/homebrew/bin",
		"/opt/homebrew/sbin",
		"/usr/local/bin",
		"/usr/bin",
		"/bin",
		"/Applications/Codex.app/Contents/Resources/bin",
	}
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, ".claude", "local"),
			filepath.Join(home, ".opencode", "bin"),
			filepath.Join(home, "Library", "pnpm"),
		)
		if matches, err := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin")); err == nil {
			dirs = append(dirs, matches...)
		}
	}
	// 读取用户登录 zsh 的实时 PATH（macOS Finder 启动的 .app 默认 PATH 极简，不带 homebrew / nvm）
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "/bin/zsh", "-lc", "echo $PATH").Output(); err == nil {
		for _, p := range strings.Split(strings.TrimSpace(string(out)), ":") {
			if strings.TrimSpace(p) != "" {
				dirs = append(dirs, strings.TrimSpace(p))
			}
		}
	}
	return dedupeMacDirs(dirs)
}

func dedupeMacDirs(in []string) []string {
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, d := range in {
		clean := filepath.Clean(strings.TrimSpace(d))
		if clean == "" || clean == "." {
			continue
		}
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func findBinaryPlatform(candidates []string) (string, string) {
	for _, b := range candidates {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		if path, err := exec.LookPath(b); err == nil {
			return b, path
		}
	}
	dirs := commonMacSearchDirs()
	for _, b := range candidates {
		b = strings.TrimSpace(b)
		if b == "" {
			continue
		}
		if strings.Contains(b, "/") {
			if st, err := os.Stat(b); err == nil && !st.IsDir() {
				return b, b
			}
			continue
		}
		for _, d := range dirs {
			full := filepath.Join(d, b)
			if st, err := os.Stat(full); err == nil && !st.IsDir() {
				return b, full
			}
		}
	}
	if len(candidates) > 0 {
		return candidates[0], ""
	}
	return "", ""
}

func buildEnhancedEnv(extraDirs ...string) []string {
	env := os.Environ()
	pathDirs := append([]string{}, extraDirs...)
	pathDirs = append(pathDirs, commonMacSearchDirs()...)

	pathIdx := -1
	for i, kv := range env {
		if strings.HasPrefix(kv, "PATH=") {
			pathIdx = i
			pathDirs = append(pathDirs, strings.Split(strings.TrimPrefix(kv, "PATH="), ":")...)
			break
		}
	}
	merged := strings.Join(dedupeMacDirs(pathDirs), ":")
	if pathIdx >= 0 {
		env[pathIdx] = "PATH=" + merged
	} else {
		env = append(env, "PATH="+merged)
	}
	return env
}

// InstallCLI 在 macOS 后台一键安装官方 Agent CLI（自动复用 npm/国内镜像或官方 Shell 脚本）
func InstallCLI(ctx context.Context, kind ProviderKind) CLIInstallResult {
	spec, ok := GetCLIInstallSpec(kind)
	provider := providerByKind(kind)
	if !ok || provider == nil {
		return CLIInstallResult{Success: false, Kind: kind, Message: "该引擎不支持自动安装"}
	}
	if _, existing := provider.resolveBinary(); existing != "" {
		st := provider.HealthCheck(ctx)
		return CLIInstallResult{
			Success:       true,
			Kind:          kind,
			Name:          spec.Name,
			InstalledPath: existing,
			Detail:        st.Detail,
			Message:       fmt.Sprintf("已自动检测到本机已安装 %s，无需重复安装", spec.Name),
			DocsURL:       spec.DocsURL,
		}
	}

	_, npmPath := findBinaryPlatform([]string{"npm"})
	if npmPath != "" && spec.NPMPackage != "" {
		out, err := runMacCmd(ctx, 4*time.Minute, []string{filepath.Dir(npmPath)}, npmPath,
			"install", "-g", spec.NPMPackage, "--no-audit", "--no-fund")
		usedMirror := false
		if err != nil {
			usedMirror = true
			out, err = runMacCmd(ctx, 4*time.Minute, []string{filepath.Dir(npmPath)}, npmPath,
				"install", "-g", spec.NPMPackage, "--no-audit", "--no-fund", "--registry=https://registry.npmmirror.com")
		}
		if err == nil {
			st := provider.HealthCheck(ctx)
			if st.Available {
				return CLIInstallResult{
					Success:       true,
					Kind:          kind,
					Name:          spec.Name,
					InstalledPath: st.PathOrURL,
					Detail:        st.Detail,
					UsedMirror:    usedMirror,
					Message:       fmt.Sprintf("已成功安装 %s！点击「终端登录」完成授权即可使用。", spec.Name),
					DocsURL:       spec.DocsURL,
				}
			}
		}
		return CLIInstallResult{
			Success: false,
			Kind:    kind,
			Name:    spec.Name,
			Message: fmt.Sprintf("安装 %s 失败：%s", spec.Name, firstLine(out)),
			DocsURL: spec.DocsURL,
		}
	}

	if spec.NativeSHURL != "" {
		script := fmt.Sprintf("curl -fsSL '%s' | bash", spec.NativeSHURL)
		out, err := runMacCmd(ctx, 4*time.Minute, nil, "/bin/bash", "-lc", script)
		if err == nil {
			st := provider.HealthCheck(ctx)
			if st.Available {
				return CLIInstallResult{
					Success:       true,
					Kind:          kind,
					Name:          spec.Name,
					InstalledPath: st.PathOrURL,
					Detail:        st.Detail,
					Message:       fmt.Sprintf("已通过官方安装脚本装好 %s！点击「终端登录」完成授权即可使用。", spec.Name),
					DocsURL:       spec.DocsURL,
				}
			}
		}
		return CLIInstallResult{
			Success:     false,
			Kind:        kind,
			Name:        spec.Name,
			NeedsNodeJS: true,
			Message:     fmt.Sprintf("官方脚本安装失败：%s", firstLine(out)),
			DocsURL:     spec.DocsURL,
		}
	}

	return CLIInstallResult{
		Success:     false,
		Kind:        kind,
		Name:        spec.Name,
		NeedsNodeJS: true,
		Message:     fmt.Sprintf("安装 %s 需要 Node.js 运行环境，点击下方「一键安装 Node.js」或通过 Homebrew 安装即可。", spec.Name),
		DocsURL:     spec.DocsURL,
	}
}

// InstallNodeJSLTS 在 macOS 上优先通过 Homebrew 一键安装 Node.js
func InstallNodeJSLTS(ctx context.Context) CLIInstallResult {
	if _, npmPath := findBinaryPlatform([]string{"npm"}); npmPath != "" {
		return CLIInstallResult{
			Success:       true,
			Name:          "Node.js",
			InstalledPath: npmPath,
			Message:       "本机已安装 Node.js（npm 已就绪），可直接一键安装任意 Agent CLI！",
		}
	}
	_, brewPath := findBinaryPlatform([]string{"brew"})
	if brewPath == "" {
		return CLIInstallResult{
			Success: false,
			Name:    "Node.js",
			Message: "未检测到 Homebrew，请访问 nodejs.org 下载 macOS 安装包后重试",
			DocsURL: "https://nodejs.org/",
		}
	}
	out, err := runMacCmd(ctx, 5*time.Minute, []string{filepath.Dir(brewPath)}, brewPath, "install", "node")
	if err != nil {
		return CLIInstallResult{
			Success: false,
			Name:    "Node.js",
			Message: "Homebrew 安装 Node.js 失败：" + firstLine(out),
			DocsURL: "https://nodejs.org/",
		}
	}
	_, npmPath := findBinaryPlatform([]string{"npm"})
	return CLIInstallResult{
		Success:       npmPath != "",
		Name:          "Node.js",
		InstalledPath: npmPath,
		Message:       "Node.js 已通过 Homebrew 安装完成！现在可以点击上方任意 CLI 的「一键安装」了。",
		DocsURL:       "https://nodejs.org/",
	}
}

// LaunchCLILogin 在 macOS 上唤起原生「终端 (Terminal.app)」并自动执行对应 CLI 登录命令
func LaunchCLILogin(kind ProviderKind) error {
	spec, ok := GetCLIInstallSpec(kind)
	provider := providerByKind(kind)
	if !ok || provider == nil {
		return fmt.Errorf("暂不支持该引擎的一键终端登录")
	}
	_, binPath := provider.resolveBinary()
	if binPath == "" {
		return fmt.Errorf("未检测到 %s，请先点击「一键安装」", spec.Name)
	}
	invoke := fmt.Sprintf(`"%s"`, binPath)
	if strings.TrimSpace(spec.LoginArgs) != "" {
		invoke += " " + strings.TrimSpace(spec.LoginArgs)
	}
	shellLine := fmt.Sprintf(`clear; echo 'AppSync 正在启动 %s 登录向导，完成后关闭终端即可'; echo ''; %s`, spec.Name, invoke)
	escaped := strings.ReplaceAll(shellLine, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	appleScript := fmt.Sprintf(`tell application "Terminal"
activate
do script "%s"
end tell`, escaped)
	return exec.Command("osascript", "-e", appleScript).Start()
}

func runMacCmd(ctx context.Context, timeout time.Duration, extraDirs []string, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	cmd.Env = buildEnhancedEnv(extraDirs...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	return buf.String(), err
}
