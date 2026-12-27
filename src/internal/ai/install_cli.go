//go:build windows

package ai

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// CLIInstallSpec 描述单个内置本地 Agent CLI 的官方安装与登录方式
type CLIInstallSpec struct {
	Kind       ProviderKind `json:"kind"`
	Name       string       `json:"name"`
	NPMPackage string       `json:"npmPackage"`
	LoginArgs  string       `json:"loginArgs,omitempty"` // 打开终端登录时附带的参数（如 codex login）
	DocsURL    string       `json:"docsUrl"`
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

// BuiltinCLIInstallSpecs 返回全部 7 款内置 Agent CLI 的官方安装配置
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
			Kind:       ProviderClaudeCLI,
			Name:       "Claude Code CLI",
			NPMPackage: "@anthropic-ai/claude-code",
			LoginArgs:  "",
			DocsURL:    "https://code.claude.com/docs",
		},
		{
			Kind:       ProviderKimiCLI,
			Name:       "Kimi Code / Kimi CLI",
			NPMPackage: "@moonshot-ai/kimi-code",
			LoginArgs:  "",
			DocsURL:    "https://www.kimi.com/coding/docs/",
		},
		{
			Kind:       ProviderQwenCLI,
			Name:       "阿里云 Qwen Code CLI",
			NPMPackage: "@qwen-code/qwen-code@latest",
			LoginArgs:  "",
			DocsURL:    "https://github.com/QwenLM/qwen-code",
		},
		{
			Kind:       ProviderCodeBuddyCLI,
			Name:       "腾讯云 CodeBuddy CLI",
			NPMPackage: "@tencent-ai/codebuddy-code",
			LoginArgs:  "",
			DocsURL:    "https://www.codebuddy.ai/",
		},
		{
			Kind:       ProviderGeminiCLI,
			Name:       "Google Gemini CLI",
			NPMPackage: "@google/gemini-cli",
			LoginArgs:  "",
			DocsURL:    "https://github.com/google-gemini/gemini-cli",
		},
		{
			Kind:       ProviderOpenCodeCLI,
			Name:       "OpenCode CLI",
			NPMPackage: "opencode-ai",
			LoginArgs:  "",
			DocsURL:    "https://opencode.ai/",
		},
	}
}

// GetCLIInstallSpec 根据 ProviderKind 获取对应的官方安装规格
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

// InstallCLI uses npm only. A failed install never changes the registry or runs a downloaded script.
func InstallCLI(ctx context.Context, kind ProviderKind) CLIInstallResult {
	spec, ok := GetCLIInstallSpec(kind)
	provider := providerByKind(kind)
	if !ok || provider == nil {
		return CLIInstallResult{
			Success: false,
			Kind:    kind,
			Message: "该引擎不支持自动安装，请使用内置的 7 款官方 CLI 或直接填写 API Key",
		}
	}

	// 1. 安装前先用增强探测器再查一遍：如果本机其实已装（如在注册表 PATH 或 Codex 默认目录），立即识别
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

	// 2. 检测本机 npm.cmd（覆盖注册表实时 PATH 与常见 Node.js 目录）
	_, npmPath := findBinaryWindows([]string{"npm"})
	if npmPath != "" && spec.NPMPackage != "" {
		out, err := runHiddenCmd(ctx, 4*time.Minute, []string{filepath.Dir(npmPath)}, npmPath,
			installNPMArgs(spec.NPMPackage)...)
		if err == nil {
			st := provider.HealthCheck(ctx)
			if st.Available {
				msg := fmt.Sprintf("已成功安装 %s！如尚未登录账号，点击「终端登录」完成授权即可使用。", spec.Name)
				return CLIInstallResult{
					Success:       true,
					Kind:          kind,
					Name:          spec.Name,
					InstalledPath: st.PathOrURL,
					Detail:        st.Detail,
					Message:       msg,
					DocsURL:       spec.DocsURL,
				}
			}
			// npm 退出 0 但路径不在常见列表里，尝试再查一次 npm prefix -g
			if prefixOut, pErr := runHiddenCmd(ctx, 10*time.Second, []string{filepath.Dir(npmPath)}, npmPath, "prefix", "-g"); pErr == nil {
				prefix := strings.TrimSpace(firstLine(prefixOut))
				if prefix != "" {
					if _, found := findBinaryInDirs(provider.binCandidates, []string{prefix, filepath.Join(prefix, "bin")}); found != "" {
						return CLIInstallResult{
							Success:       true,
							Kind:          kind,
							Name:          spec.Name,
							InstalledPath: found,
							Message:       fmt.Sprintf("已成功安装 %s（位于 %s），请将目录加入 PATH 或重启后生效", spec.Name, prefix),
							DocsURL:       spec.DocsURL,
						}
					}
				}
			}
			return CLIInstallResult{
				Success: false,
				Kind:    kind,
				Name:    spec.Name,
				Message: fmt.Sprintf("npm 安装命令已完成，但未检测到 %s 可执行文件，请检查 npm 全局目录权限", spec.Name),
				Detail:  tailLines(out, 4),
				DocsURL: spec.DocsURL,
			}
		}

		return CLIInstallResult{
			Success: false,
			Kind:    kind,
			Name:    spec.Name,
			Message: fmt.Sprintf("安装 %s 失败：%s", spec.Name, summarizeInstallError(out, err)),
			Detail:  tailLines(out, 5),
			DocsURL: spec.DocsURL,
		}
	}

	return CLIInstallResult{
		Success:     false,
		Kind:        kind,
		Name:        spec.Name,
		NeedsNodeJS: true,
		Message:     fmt.Sprintf("安装 %s 需要 npm。请安装 Node.js 后重试。", spec.Name),
		DocsURL:     spec.DocsURL,
	}
}

// InstallNodeJSLTS 通过 Windows 内置 winget 一键静默安装 Node.js LTS 运行环境
func InstallNodeJSLTS(ctx context.Context) CLIInstallResult {
	if _, npmPath := findBinaryWindows([]string{"npm"}); npmPath != "" {
		return CLIInstallResult{
			Success:       true,
			Name:          "Node.js LTS",
			InstalledPath: npmPath,
			Message:       "已检测到 npm，可以继续安装工具。",
		}
	}
	_, wingetPath := findBinaryWindows([]string{"winget"})
	if wingetPath == "" {
		return CLIInstallResult{
			Success: false,
			Name:    "Node.js LTS",
			Message: "当前系统未找到 winget，请访问 nodejs.org 下载安装 LTS 版本后重试",
			DocsURL: "https://nodejs.org/",
		}
	}
	out, err := runHiddenCmd(ctx, 5*time.Minute, nil, wingetPath,
		"install", "-e", "--id", "OpenJS.NodeJS.LTS", "--source", "winget",
		"--accept-package-agreements", "--accept-source-agreements", "--silent")
	if err != nil {
		// winget 在部分已装但未加 PATH 的情况下会返回特定退出码，仍先复查一次
		if _, npmPath := findBinaryWindows([]string{"npm"}); npmPath != "" {
			return CLIInstallResult{
				Success:       true,
				Name:          "Node.js LTS",
				InstalledPath: npmPath,
				Message:       "已检测到 npm，可以继续安装工具。",
			}
		}
		return CLIInstallResult{
			Success: false,
			Name:    "Node.js LTS",
			Message: fmt.Sprintf("自动安装 Node.js 失败：%s", summarizeInstallError(out, err)),
			Detail:  tailLines(out, 5),
			DocsURL: "https://nodejs.org/",
		}
	}
	_, npmPath := findBinaryWindows([]string{"npm"})
	return nodeResult("Node.js LTS", npmPath)
}

// LaunchCLILogin 弹出一个干净的 PowerShell 终端并自动执行对应 CLI 登录命令，让小白用户无需记命令
func LaunchCLILogin(kind ProviderKind) error {
	spec, ok := GetCLIInstallSpec(kind)
	provider := providerByKind(kind)
	if !ok || provider == nil {
		return fmt.Errorf("暂不支持该引擎的一键终端登录")
	}
	_, binPath := provider.resolveBinary()
	if binPath == "" {
		return fmt.Errorf("未检测到 %s，请先安装该工具", spec.Name)
	}

	safePath := strings.ReplaceAll(binPath, "'", "''")
	safeName := strings.ReplaceAll(spec.Name, "'", "''")
	invoke := fmt.Sprintf("& '%s'", safePath)
	if strings.TrimSpace(spec.LoginArgs) != "" {
		invoke += " " + strings.TrimSpace(spec.LoginArgs)
	}

	psScript := fmt.Sprintf(
		"$Host.UI.RawUI.WindowTitle = 'AppSync - %s 登录'; "+
			"Write-Host '================================================' -ForegroundColor Cyan; "+
			"Write-Host '  AppSync 正在启动 %s 登录向导' -ForegroundColor Green; "+
			"Write-Host '  请在下方或浏览器中完成登录，完成后关闭此窗口即可。' -ForegroundColor Yellow; "+
			"Write-Host '================================================' -ForegroundColor Cyan; "+
			"Write-Host ''; %s",
		safeName, safeName, invoke,
	)

	cmd := exec.Command("powershell.exe", "-NoProfile", "-NoExit", "-Command", psScript)
	cmd.Env = buildEnhancedEnv(filepath.Dir(binPath))
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000010} // CREATE_NEW_CONSOLE
	return cmd.Start()
}

func runHiddenCmd(ctx context.Context, timeout time.Duration, extraDirs []string, name string, args ...string) (string, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	path, prefix, err := launchPath("", name)
	if err != nil {
		return "", err
	}
	cmd := exec.CommandContext(cctx, path, append(prefix, args...)...)
	cmd.Env = buildEnhancedEnv(extraDirs...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err = cmd.Run()
	return buf.String(), err
}

func summarizeInstallError(output string, err error) string {
	lines := strings.Split(strings.TrimSpace(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		low := strings.ToLower(l)
		if strings.Contains(low, "err") || strings.Contains(low, "error") || strings.Contains(low, "denied") || strings.Contains(low, "failed") {
			if runes := []rune(l); len(runes) > 120 {
				return string(runes[:120]) + "..."
			}
			return l
		}
	}
	if err != nil {
		return err.Error()
	}
	return "未知安装错误"
}

func tailLines(s string, max int) string {
	raw := strings.Split(strings.TrimSpace(s), "\n")
	var clean []string
	for _, l := range raw {
		l = strings.TrimSpace(l)
		if l != "" {
			clean = append(clean, l)
		}
	}
	if len(clean) > max {
		clean = clean[len(clean)-max:]
	}
	return strings.Join(clean, "\n")
}
