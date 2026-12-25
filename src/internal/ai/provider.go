package ai

import (
	"context"

	"github.com/appsync-project/appsync/internal/model"
)

// ProviderKind 支持的后台 AI 引擎类型（覆盖国内外主流 Agent CLI 与 API Key）
type ProviderKind string

const (
	ProviderDisabled     ProviderKind = "disabled"
	ProviderCodexCLI     ProviderKind = "codex_cli"     // OpenAI Codex CLI
	ProviderClaudeCLI    ProviderKind = "claude_cli"    // Anthropic Claude Code CLI
	ProviderKimiCLI      ProviderKind = "kimi_cli"      // 月之暗面 Kimi Code / Kimi CLI
	ProviderQwenCLI      ProviderKind = "qwen_cli"      // 阿里云通义千问 Qwen Code CLI
	ProviderCodeBuddyCLI ProviderKind = "codebuddy_cli" // 腾讯云 CodeBuddy CLI
	ProviderGeminiCLI    ProviderKind = "gemini_cli"    // Google Gemini CLI
	ProviderOpenCodeCLI  ProviderKind = "opencode_cli"  // 开源 OpenCode CLI
	ProviderCustomCLI    ProviderKind = "custom_cli"    // 用户自定义本地 Agent CLI
	ProviderOpenAICompat ProviderKind = "openai_compat" // 通用 OpenAI 兼容 API（DeepSeek/Kimi/阿里百炼/腾讯混元/智谱/豆包/OpenAI/Ollama 等）
)

// APIPreset 国内外主流大模型 API 一键预设
type APIPreset struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Region       string `json:"region"` // cn | global | local
	BaseURL      string `json:"baseUrl"`
	DefaultModel string `json:"defaultModel"`
	Hint         string `json:"hint"`
	NeedsKey     bool   `json:"needsKey"`
}

// BuiltinAPIPresets 返回国内外主流大模型一键预设列表
func BuiltinAPIPresets() []APIPreset {
	return []APIPreset{
		{
			ID:           "deepseek",
			Name:         "DeepSeek（深度求索）",
			Region:       "cn",
			BaseURL:      "https://api.deepseek.com/v1",
			DefaultModel: "deepseek-chat",
			Hint:         "性价比极高，国内直连稳定",
			NeedsKey:     true,
		},
		{
			ID:           "kimi",
			Name:         "Kimi / Moonshot（月之暗面）",
			Region:       "cn",
			BaseURL:      "https://api.moonshot.cn/v1",
			DefaultModel: "moonshot-v1-auto",
			Hint:         "Kimi 开放平台 API Key（也可填 kimi-k2 系列模型）",
			NeedsKey:     true,
		},
		{
			ID:           "aliyun_dashscope",
			Name:         "阿里云百炼（通义千问 Qwen）",
			Region:       "cn",
			BaseURL:      "https://dashscope.aliyuncs.com/compatible-mode/v1",
			DefaultModel: "qwen-plus",
			Hint:         "阿里云百炼 OpenAI 兼容接口（qwen-plus / qwen-turbo / qwen-max）",
			NeedsKey:     true,
		},
		{
			ID:           "tencent_hunyuan",
			Name:         "腾讯云混元（Hunyuan）",
			Region:       "cn",
			BaseURL:      "https://api.hunyuan.cloud.tencent.com/v1",
			DefaultModel: "hunyuan-turbos-latest",
			Hint:         "腾讯云混元 OpenAI 兼容 API Key",
			NeedsKey:     true,
		},
		{
			ID:           "zhipu_glm",
			Name:         "智谱清言（GLM BigModel）",
			Region:       "cn",
			BaseURL:      "https://open.bigmodel.cn/api/paas/v4",
			DefaultModel: "glm-4-flash",
			Hint:         "智谱开放平台（glm-4-flash 免费/低价）",
			NeedsKey:     true,
		},
		{
			ID:           "volcengine_doubao",
			Name:         "火山引擎豆包（方舟 Ark）",
			Region:       "cn",
			BaseURL:      "https://ark.cn-beijing.volces.com/api/v3",
			DefaultModel: "doubao-1-5-pro-32k-250115",
			Hint:         "模型处可填模型名或你的推理接入点 Endpoint ID（ep-...）",
			NeedsKey:     true,
		},
		{
			ID:           "minimax",
			Name:         "MiniMax（稀宇科技）",
			Region:       "cn",
			BaseURL:      "https://api.minimax.chat/v1",
			DefaultModel: "MiniMax-Text-01",
			Hint:         "MiniMax 开放平台 API Key",
			NeedsKey:     true,
		},
		{
			ID:           "openai",
			Name:         "OpenAI",
			Region:       "global",
			BaseURL:      "https://api.openai.com/v1",
			DefaultModel: "gpt-4o-mini",
			Hint:         "OpenAI 官方 API Key",
			NeedsKey:     true,
		},
		{
			ID:           "gemini",
			Name:         "Google Gemini（OpenAI 兼容）",
			Region:       "global",
			BaseURL:      "https://generativelanguage.googleapis.com/v1beta/openai",
			DefaultModel: "gemini-2.5-flash",
			Hint:         "Google AI Studio API Key",
			NeedsKey:     true,
		},
		{
			ID:           "openrouter",
			Name:         "OpenRouter（多模型聚合）",
			Region:       "global",
			BaseURL:      "https://openrouter.ai/api/v1",
			DefaultModel: "openai/gpt-4o-mini",
			Hint:         "一个 Key 调用 Claude / GPT / Gemini / DeepSeek",
			NeedsKey:     true,
		},
		{
			ID:           "ollama",
			Name:         "Ollama 本地大模型（免费离线）",
			Region:       "local",
			BaseURL:      "http://127.0.0.1:11434/v1",
			DefaultModel: "qwen2.5:7b",
			Hint:         "无需 API Key，调用本机运行的 Ollama 模型",
			NeedsKey:     false,
		},
		{
			ID:           "custom",
			Name:         "自定义 OpenAI 兼容接口",
			Region:       "custom",
			BaseURL:      "",
			DefaultModel: "",
			Hint:         "支持任意第三方中转站或企业内部兼容端点",
			NeedsKey:     true,
		},
	}
}

// HealthStatus 引擎本地探测状态（是否安装/已配置）
type HealthStatus struct {
	Kind      ProviderKind `json:"kind"`
	Name      string       `json:"name"`
	Category  string       `json:"category"` // cli | api
	Available bool         `json:"available"`
	Detail    string       `json:"detail"`
	PathOrURL string       `json:"pathOrUrl,omitempty"`
}

// ConnectionTestResult 真实发送握手请求后的连通性测试结果（给用户明确反馈）
type ConnectionTestResult struct {
	Success   bool         `json:"success"`
	Kind      ProviderKind `json:"kind"`
	Name      string       `json:"name"`
	LatencyMs int64        `json:"latencyMs"`
	Reply     string       `json:"reply,omitempty"`
	Message   string       `json:"message"`
	TestedAt  string       `json:"testedAt"`
}

// IdentifyRequest 交给 AI 引擎进行“来源考古”的结构化输入（已脱敏）
type IdentifyRequest struct {
	DisplayName   string   `json:"displayName"`
	ExeName       string   `json:"exeName,omitempty"`
	Publisher     string   `json:"publisher,omitempty"`
	PEProductName string   `json:"peProductName,omitempty"`
	SignerSubject string   `json:"signerSubject,omitempty"`
	Version       string   `json:"version,omitempty"`
	InstallKind   string   `json:"installKind"`
	ExistingClues []string `json:"existingClues,omitempty"`
}

// SafetyLevel 本地安全门禁分级（AI 只有建议权，主程序判定安全等级）
type SafetyLevel string

const (
	SafetyGreen  SafetyLevel = "green"  // 官方 Winget / GitHub Releases
	SafetyYellow SafetyLevel = "yellow" // 官网直链，需人工确认
	SafetyRed    SafetyLevel = "red"    // 低可信或未知来源，拦截/提示使用兜底包
)

// IdentifyResult AI 引擎返回的结构化来源建议
type IdentifyResult struct {
	Adopted         bool        `json:"adopted"`
	WingetID        string      `json:"wingetId,omitempty"`
	GitHubRepo      string      `json:"githubRepo,omitempty"`
	HomepageURL     string      `json:"homepageUrl,omitempty"`
	DownloadPageURL string      `json:"downloadPageUrl,omitempty"`
	Confidence      float64     `json:"confidence"`
	SafetyLevel     SafetyLevel `json:"safetyLevel"`
	Reason          string      `json:"reason"`
	ProviderUsed    string      `json:"providerUsed"`
}

// Provider 可插拔 AI 引擎统一抽象接口
// 严格约束：AI 仅返回结构化 JSON 建议，不拥有直接下载或执行安装包的权限。
type Provider interface {
	Name() string
	Kind() ProviderKind
	HealthCheck(ctx context.Context) HealthStatus
	TestConnection(ctx context.Context) ConnectionTestResult
	IdentifyAppSource(ctx context.Context, req IdentifyRequest) (*IdentifyResult, error)
}

// BuildIdentifyPrompt 构造防注入、强制输出严格 JSON 的提示词
func BuildIdentifyPrompt(req IdentifyRequest) string {
	return "You are a Windows software source identification engine. " +
		"Given the sanitized local executable metadata below, identify the official software distribution source. " +
		"Do NOT invent URLs. If uncertain, set confidence <= 0.4 and leave unknown fields empty.\n" +
		"Return ONLY a single valid JSON object with exact keys: " +
		`{"wingetId":"","githubRepo":"","homepageUrl":"","downloadPageUrl":"","confidence":0.0,"reason":""}` + "\n\n" +
		"Metadata:\n" +
		"- DisplayName: " + req.DisplayName + "\n" +
		"- ExeName: " + req.ExeName + "\n" +
		"- Publisher: " + req.Publisher + "\n" +
		"- PEProductName: " + req.PEProductName + "\n" +
		"- SignerSubject: " + req.SignerSubject + "\n" +
		"- Version: " + req.Version + "\n" +
		"- InstallKind: " + req.InstallKind + "\n"
}

// EvaluateSafety 由主程序独立判定 AI 返回来源的安全门禁等级
func EvaluateSafety(res *IdentifyResult) SafetyLevel {
	if res == nil {
		return SafetyRed
	}
	if res.Confidence < 0.5 {
		return SafetyRed
	}
	if res.WingetID != "" || res.GitHubRepo != "" || res.HomepageURL != "" || res.DownloadPageURL != "" {
		return SafetyYellow
	}
	return SafetyRed
}

// ToIdentifyRequest 从标准化 AppEntry 构造脱敏请求
func ToIdentifyRequest(app model.AppEntry) IdentifyRequest {
	return IdentifyRequest{
		DisplayName:   app.DisplayName,
		ExeName:       app.ExeName,
		Publisher:     app.Publisher,
		PEProductName: app.PEProductName,
		SignerSubject: app.SignerSubject,
		Version:       app.Version,
		InstallKind:   string(app.InstallKind),
		ExistingClues: append([]string{}, app.ClueSignals...),
	}
}
