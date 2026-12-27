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
	return findBinaryPlatform(p.binCandidates)
}

func (p *LocalCLIProvider) HealthCheck(ctx context.Context) HealthStatus {
	binName, path := p.resolveBinary()
	if path == "" {
		detail := "尚未填写自定义 CLI 命令"
		if binName != "" {
			detail = fmt.Sprintf("未检测到 %s", binName)
		}
		return HealthStatus{
			Kind:      p.kind,
			Category:  "cli",
			Name:      p.name,
			Available: false,
			Detail:    detail,
		}
	}
	// Detection is read-only. Only an explicit test or lookup may execute the tool.
	return HealthStatus{
		Kind:      p.kind,
		Category:  "cli",
		Name:      p.name,
		Available: true,
		Detail:    "已找到命令，尚未测试登录状态",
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
		Message:   fmt.Sprintf("%s 已响应，用时 %d ms", p.name, elapsed),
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

	program, prefix, err := launchPath(p.kind, path)
	if err != nil {
		return "", err
	}
	tmpDir, err := os.MkdirTemp("", "appsync-lookup-*")
	if err != nil {
		return "", fmt.Errorf("无法创建查源临时目录: %w", err)
	}
	defer os.RemoveAll(tmpDir)
	var cmd *exec.Cmd
	var outFile string
	command := func(args ...string) *exec.Cmd {
		return exec.CommandContext(cctx, program, append(prefix, args...)...)
	}

	switch p.kind {
	case ProviderCodexCLI:
		outFile = filepath.Join(tmpDir, "last_message.txt")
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
		cmd = command(args...)

	case ProviderClaudeCLI:
		cmd = command("-p", prompt, "--output-format", "text")

	case ProviderKimiCLI:
		// Kimi CLI 支持 --print / -c 非交互输出模式
		cmd = command("--print", "-c", prompt)

	case ProviderQwenCLI:
		// Qwen Code CLI（基于 Gemini CLI 生态，支持 -p 非交互单轮）
		cmd = command("-p", prompt)

	case ProviderCodeBuddyCLI:
		// 腾讯云 CodeBuddy CLI 支持 -p 非交互单轮
		cmd = command("-p", prompt)

	case ProviderGeminiCLI:
		cmd = command("-p", prompt)

	case ProviderOpenCodeCLI:
		cmd = command("run", prompt)

	case ProviderCustomCLI:
		args := buildCustomArgs(p.customTemplate, prompt)
		cmd = command(args...)

	default:
		return "", errors.New("不支持的本地 Agent CLI 类型")
	}

	cmd.Dir = tmpDir
	cmd.Env = buildEnhancedEnv(filepath.Dir(program), filepath.Dir(path))
	hideWindow(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if cctx.Err() != nil {
			return "", cctx.Err()
		}
		return "", fmt.Errorf("%s 未完成请求，请检查是否已登录、命令参数和服务额度 (%v)", binName, err)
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

func firstLine(s string) string {
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		l := strings.TrimSpace(line)
		if l != "" {
			return l
		}
	}
	return ""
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
