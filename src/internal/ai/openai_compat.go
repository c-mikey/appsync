package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/appsync-project/appsync/internal/model"
)

// OpenAICompatConfig 模式 B：直连所有 OpenAI 兼容大模型 API（DeepSeek / Kimi / 阿里百炼 / 腾讯混元 / 智谱 / 豆包 / OpenAI / Gemini / Ollama 等）
type OpenAICompatConfig struct {
	PresetID string
	BaseURL  string
	APIKey   string
	Model    string
}

type OpenAICompatProvider struct {
	cfg    OpenAICompatConfig
	client *http.Client
}

func NewOpenAICompatProvider(cfg OpenAICompatConfig) *OpenAICompatProvider {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if base == "" && strings.TrimSpace(cfg.APIKey) == "" {
		base = "https://api.deepseek.com/v1"
	}
	modelName := strings.TrimSpace(cfg.Model)
	if modelName == "" {
		modelName = "deepseek-chat"
	}
	cfg.BaseURL = base
	cfg.Model = modelName
	return &OpenAICompatProvider{
		cfg: cfg,
		client: &http.Client{Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			// A redirect must not forward credentials or private app metadata.
			return http.ErrUseLastResponse
		}},
	}
}

func (p *OpenAICompatProvider) Name() string {
	for _, pre := range BuiltinAPIPresets() {
		if pre.ID == p.cfg.PresetID && pre.ID != "" {
			return "API Key · " + pre.Name
		}
	}
	return "API Key（OpenAI 兼容接口）"
}

func (p *OpenAICompatProvider) Kind() ProviderKind { return ProviderOpenAICompat }

func localHost(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

// ValidateAPIEndpoint also runs on read so a saved legacy URL never bypasses
// the transport and credential checks applied to new settings.
func ValidateAPIEndpoint(base string) error {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		strings.ContainsAny(base, "?#\\\r\n\t ") || strings.HasSuffix(u.Host, ":") {
		return errors.New("请输入完整的 API 地址，不能包含账号、查询参数或片段")
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return errors.New("API 服务端口无效")
		}
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && localHost(u.Hostname())) {
		return errors.New("远程 API 需要 HTTPS，只有本机服务可以使用 HTTP")
	}
	return nil
}

func (p *OpenAICompatProvider) isLocalEndpoint() bool {
	u, err := url.Parse(p.cfg.BaseURL)
	return err == nil && localHost(u.Hostname())
}

func (p *OpenAICompatProvider) HealthCheck(ctx context.Context) HealthStatus {
	if err := ValidateAPIEndpoint(p.cfg.BaseURL); err != nil {
		return HealthStatus{Kind: ProviderOpenAICompat, Category: "api", Name: p.Name(), Detail: err.Error()}
	}
	if strings.TrimSpace(p.cfg.APIKey) == "" && !p.isLocalEndpoint() {
		return HealthStatus{
			Kind:      ProviderOpenAICompat,
			Category:  "api",
			Name:      p.Name(),
			Available: false,
			Detail:    "尚未填写 API Key（支持 DeepSeek / Kimi / 阿里百炼 / 腾讯混元 / 智谱 / 豆包 / OpenAI / Ollama 等）",
			PathOrURL: p.cfg.BaseURL,
		}
	}
	return HealthStatus{
		Kind:      ProviderOpenAICompat,
		Category:  "api",
		Name:      p.Name(),
		Available: true,
		Detail:    fmt.Sprintf("模型：%s（点「测试连接」验证 Key 与网络）", p.cfg.Model),
		PathOrURL: p.cfg.BaseURL,
	}
}

// TestConnection 发送一条极省 Token 的真实对话请求，确认 Key、模型名、余额与网络全部可用
func (p *OpenAICompatProvider) TestConnection(ctx context.Context) ConnectionTestResult {
	start := time.Now()
	now := model.NowRFC3339()

	if strings.TrimSpace(p.cfg.APIKey) == "" && !p.isLocalEndpoint() {
		return ConnectionTestResult{
			Success:   false,
			Kind:      ProviderOpenAICompat,
			Name:      p.Name(),
			LatencyMs: 0,
			Message:   "请先填写 API Key 再测试连接（若是本机 Ollama 请切换到 Ollama 预设）",
			TestedAt:  now,
		}
	}

	reply, err := p.chatOnce(ctx, "Reply briefly.", "Reply with exactly one word: OK", 16)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return ConnectionTestResult{
			Success:   false,
			Kind:      ProviderOpenAICompat,
			Name:      p.Name(),
			LatencyMs: elapsed,
			Message:   err.Error(),
			TestedAt:  now,
		}
	}
	reply = strings.TrimSpace(reply)
	if runes := []rune(reply); len(runes) > 60 {
		reply = string(runes[:60]) + "..."
	}
	return ConnectionTestResult{
		Success:   true,
		Kind:      ProviderOpenAICompat,
		Name:      p.Name(),
		LatencyMs: elapsed,
		Reply:     reply,
		Message:   fmt.Sprintf("API 已连通！模型 %s 响应正常（耗时 %dms）", p.cfg.Model, elapsed),
		TestedAt:  now,
	}
}

type chatCompletionReq struct {
	Model       string        `json:"model"`
	Temperature float64       `json:"temperature"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
	Messages    []chatMessage `json:"messages"`
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatCompletionResp struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (p *OpenAICompatProvider) IdentifyAppSource(ctx context.Context, req IdentifyRequest) (*IdentifyResult, error) {
	if strings.TrimSpace(p.cfg.APIKey) == "" && !p.isLocalEndpoint() {
		return nil, errors.New("尚未配置 API Key")
	}
	content, err := p.chatOnce(
		ctx,
		"You return strict JSON only without markdown fences.",
		BuildIdentifyPrompt(req),
		512,
	)
	if err != nil {
		return nil, err
	}
	res, err := extractIdentifyJSON(content)
	if err != nil {
		return nil, err
	}
	res.ProviderUsed = fmt.Sprintf("api:%s", p.cfg.Model)
	res.SafetyLevel = EvaluateSafety(res)
	return res, nil
}

func (p *OpenAICompatProvider) chatOnce(ctx context.Context, sysPrompt, userPrompt string, maxTokens int) (string, error) {
	if err := ValidateAPIEndpoint(p.cfg.BaseURL); err != nil {
		return "", err
	}
	payload := chatCompletionReq{
		Model:       p.cfg.Model,
		Temperature: 0.1,
		MaxTokens:   maxTokens,
		Messages: []chatMessage{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: userPrompt},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	endpoint := p.cfg.BaseURL + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if p.cfg.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+p.cfg.APIKey)
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("无法连接到 AI 服务，请检查网络、服务地址和证书")
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		return "", errors.New("服务要求跳转，已停止请求。请填写最终的 API 地址")
	}
	if resp.StatusCode >= 400 {
		return "", errors.New(friendlyHTTPError(resp.StatusCode))
	}
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var parsedResp chatCompletionResp
	if err := json.Unmarshal(respBytes, &parsedResp); err != nil {
		return "", fmt.Errorf("接口返回格式无法解析（请确认 Base URL 是否为 OpenAI 兼容地址）：%v", err)
	}
	if parsedResp.Error != nil && parsedResp.Error.Message != "" {
		return "", errors.New("AI 服务拒绝了请求，请核对模型名称、密钥和额度")
	}
	if len(parsedResp.Choices) == 0 || strings.TrimSpace(parsedResp.Choices[0].Message.Content) == "" {
		return "", errors.New("模型未返回内容")
	}
	content := parsedResp.Choices[0].Message.Content
	if p.cfg.APIKey != "" && strings.Contains(content, p.cfg.APIKey) {
		return "", errors.New("服务返回了敏感内容，已隐藏")
	}
	return content, nil
}

func friendlyHTTPError(code int) string {
	switch code {
	case 401:
		return "认证失败（401）：API Key 无效或已过期，请核对后重试。"
	case 402:
		return "余额不足（402）：当前 API 账号额度已用尽，请充值或切换其他模型。"
	case 403:
		return "无访问权限（403）：该 Key 无权访问当前模型或地域受限。"
	case 404:
		return "接口或模型不存在（404），请检查服务地址与模型名"
	case 429:
		return "触发限流（429）：请求过于频繁或套餐额度受限，请稍后再试。"
	default:
		return fmt.Sprintf("AI 服务返回 HTTP %d，请检查服务状态", code)
	}
}
