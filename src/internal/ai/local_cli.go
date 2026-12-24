package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// LocalCLIProvider 模式 A：后台静默调用用户本机已安装的各类 Agent CLI（复用现有订阅）
type LocalCLIProvider struct {
	kind           ProviderKind
	binCandidates  []string // 支持多个可能的命令名（如 kimi / kimi-cli）
	name           string
	customTemplate string // 仅 custom_cli 使用，如: myagent -p {prompt}
}

func NewCodexCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderCodexCLI,
		binCandidates: []string{"codex"},
		name:          "OpenAI Codex CLI",
	}
}

func NewClaudeCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderClaudeCLI,
		binCandidates: []string{"claude"},
		name:          "Claude Code CLI",
	}
}

func NewKimiCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderKimiCLI,
		binCandidates: []string{"kimi", "kimi-code", "kimi-cli"},
		name:          "Kimi Code / Kimi CLI",
	}
}

func NewQwenCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderQwenCLI,
		binCandidates: []string{"qwen", "qwen-code"},
		name:          "阿里云 Qwen Code CLI",
	}
}

func NewCodeBuddyCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderCodeBuddyCLI,
		binCandidates: []string{"codebuddy", "codebuddy-code"},
		name:          "腾讯云 CodeBuddy CLI",
	}
}

func NewGeminiCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderGeminiCLI,
		binCandidates: []string{"gemini"},
		name:          "Google Gemini CLI",
	}
}

func NewOpenCodeCLIProvider() *LocalCLIProvider {
	return &LocalCLIProvider{
		kind:          ProviderOpenCodeCLI,
		binCandidates: []string{"opencode"},
		name:          "OpenCode CLI",
	}
}

func NewCustomCLIProvider(command, argsTemplate string) *LocalCLIProvider {
	bin := strings.TrimSpace(command)
	cands := []string{}
	if bin != "" {
		cands = append(cands, bin)
	}
	return &LocalCLIProvider{
		kind:           ProviderCustomCLI,
		binCandidates:  cands,
		name:           "自定义本地 Agent CLI",
		customTemplate: strings.TrimSpace(argsTemplate),
	}
}

// AllBuiltinCLIProviders 返回全部内置支持的本地 Agent CLI 引擎列表
func AllBuiltinCLIProviders() []*LocalCLIProvider {
	return []*LocalCLIProvider{
		NewCodexCLIProvider(),
		NewClaudeCLIProvider(),
		NewKimiCLIProvider(),
		NewQwenCLIProvider(),
		NewCodeBuddyCLIProvider(),
		NewGeminiCLIProvider(),
		NewOpenCodeCLIProvider(),
	}
}

func (p *LocalCLIProvider) Name() string       { return p.name }
func (p *LocalCLIProvider) Kind() ProviderKind { return p.kind }

func (p *LocalCLIProvider) resolveBinary() (string, string) {
	return findBinaryWindows(p.binCandidates)
}

func (p *LocalCLIProvider) HealthCheck(ctx context.Context) HealthStatus {
	binName, path := p.resolveBinary()
	if path == "" {
		detail := "尚未填写自定义 CLI 命令"
		if binName != "" {
			detail = fmt.Sprintf("未检测到 %s（可点击一键安装）", binName)
		}
		return HealthStatus{
			Kind:      p.kind,
			Category:  "cli",
			Name:      p.name,
			Available: false,
			Detail:    detail,
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, path, "--version")
	cmd.Env = buildEnhancedEnv(filepath.Dir(path))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.CombinedOutput()
	ver := firstLine(string(out))
	if err != nil && ver == "" {
		ver = "已安装（点击「测试连接」验证登录与额度）"
	}
	return HealthStatus{
		Kind:      p.kind,
		Category:  "cli",
		Name:      p.name,
		Available: true,
		Detail:    ver,
		PathOrURL: path,
	}
}

// TestConnection 真正向本地 Agent CLI 发送极简握手提示词，验证已登录且可正常返回
func (p *LocalCLIProvider) TestConnection(ctx context.Context) ConnectionTestResult {
	start := time.Now()
	now := model.NowRFC3339()

	raw, err := p.runPrompt(ctx, "Reply with exactly one word: OK", 35*time.Second)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return ConnectionTestResult{
			Success:   false,
			Kind:      p.kind,
			Name:      p.name,
			LatencyMs: elapsed,
			Message:   "连接测试失败：" + err.Error(),
			TestedAt:  now,
		}
	}
	reply := strings.TrimSpace(raw)
	if runes := []rune(reply); len(runes) > 80 {
		reply = string(runes[:80]) + "..."
	}
	return ConnectionTestResult{
		Success:   true,
		Kind:      p.kind,
		Name:      p.name,
		LatencyMs: elapsed,
		Reply:     reply,
		Message:   fmt.Sprintf("已真实连通 %s（耗时 %dms），可直接复用本机订阅！", p.name, elapsed),
		TestedAt:  now,
	}
}

func (p *LocalCLIProvider) IdentifyAppSource(ctx context.Context, req IdentifyRequest) (*IdentifyResult, error) {
	raw, err := p.runPrompt(ctx, BuildIdentifyPrompt(req), 60*time.Second)
	if err != nil {
		return nil, err
	}
	parsed, err := extractIdentifyJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("解析 %s 返回 JSON 失败: %w", p.name, err)
	}
	parsed.ProviderUsed = string(p.kind)
	parsed.SafetyLevel = EvaluateSafety(parsed)
	return parsed, nil
}

func (p *LocalCLIProvider) runPrompt(ctx context.Context, prompt string, timeout time.Duration) (string, error) {
	binName, path := p.resolveBinary()
	if path == "" {
		return "", fmt.Errorf("未在系统中找到 %s 命令，请确认已安装或改用 API Key", binName)
	}

	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	var outFile string

	switch p.kind {
	case ProviderCodexCLI:
		tmpDir, err := os.MkdirTemp("", "appsync-codex-*")
		if err == nil {
			defer os.RemoveAll(tmpDir)
			outFile = filepath.Join(tmpDir, "last_message.txt")
		}
		args := []string{
			"exec",
			"--sandbox", "read-only",
			"--skip-git-repo-check",
			"--ephemeral",
			"--color", "never",
		}
		if outFile != "" {
			args = append(args, "-o", outFile)
		}
		args = append(args, prompt)
		cmd = exec.CommandContext(cctx, path, args...)

	case ProviderClaudeCLI:
		cmd = exec.CommandContext(cctx, path, "-p", prompt, "--output-format", "text")

	case ProviderKimiCLI:
		// Kimi CLI 支持 --print / -c 非交互输出模式
		cmd = exec.CommandContext(cctx, path, "--print", "-c", prompt)

	case ProviderQwenCLI:
		// Qwen Code CLI（基于 Gemini CLI 生态，支持 -p 非交互单轮）
		cmd = exec.CommandContext(cctx, path, "-p", prompt)

	case ProviderCodeBuddyCLI:
		// 腾讯云 CodeBuddy CLI 支持 -p 非交互单轮
		cmd = exec.CommandContext(cctx, path, "-p", prompt)

	case ProviderGeminiCLI:
		cmd = exec.CommandContext(cctx, path, "-p", prompt)

	case ProviderOpenCodeCLI:
		cmd = exec.CommandContext(cctx, path, "run", prompt)

	case ProviderCustomCLI:
		args := buildCustomArgs(p.customTemplate, prompt)
		cmd = exec.CommandContext(cctx, path, args...)

	default:
		return "", errors.New("不支持的本地 Agent CLI 类型")
	}

	cmd.Env = buildEnhancedEnv(filepath.Dir(path))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		errText := firstNonEmptyLine(stderr.String(), stdout.String())
		return "", fmt.Errorf("调用 %s 返回错误: %v（%s）", binName, err, errText)
	}

	rawOutput := stdout.String()
	if outFile != "" {
		if b, err := os.ReadFile(outFile); err == nil && len(bytes.TrimSpace(b)) > 0 {
			rawOutput = string(b)
		}
	}
	if strings.TrimSpace(rawOutput) == "" {
		return "", fmt.Errorf("%s 返回了空内容，请检查是否已完成登录鉴权", binName)
	}
	return rawOutput, nil
}

func buildCustomArgs(tmpl, prompt string) []string {
	if tmpl == "" {
		return []string{"-p", prompt}
	}
	parts := strings.Fields(tmpl)
	replaced := false
	for i, part := range parts {
		if strings.Contains(part, "{prompt}") {
			parts[i] = strings.ReplaceAll(part, "{prompt}", prompt)
			replaced = true
		}
	}
	if !replaced {
		parts = append(parts, prompt)
	}
	return parts
}

// DetectBestLocalProvider 自动探测并优先选中本机已安装可用的本地 Agent CLI
func DetectBestLocalProvider() ProviderKind {
	for _, p := range AllBuiltinCLIProviders() {
		if _, path := p.resolveBinary(); path != "" {
			return p.kind
		}
	}
	return ProviderOpenAICompat
}

func firstLine(s string) string {
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		l := strings.TrimSpace(line)
		if l != "" {
			return l
		}
	}
	return ""
}

func firstNonEmptyLine(a, b string) string {
	if l := firstLine(a); l != "" {
		return l
	}
	return firstLine(b)
}

var jsonBlockRe = regexp.MustCompile(`(?s)\{.*\}`)

func extractIdentifyJSON(raw string) (*IdentifyResult, error) {
	trimmed := strings.TrimSpace(raw)
	var res IdentifyResult
	if err := json.Unmarshal([]byte(trimmed), &res); err == nil {
		return &res, nil
	}
	match := jsonBlockRe.FindString(trimmed)
	if match == "" {
		return nil, errors.New("输出中未找到有效 JSON 对象")
	}
	if err := json.Unmarshal([]byte(match), &res); err != nil {
		return nil, err
	}
	return &res, nil
}
