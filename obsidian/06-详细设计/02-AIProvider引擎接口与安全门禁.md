---
title: AIProvider 引擎接口与安全门禁设计
tags: [design, ai-provider, security, architecture]
created: 2026-12-23
status: active
---

# `AIProvider` 可插拔引擎接口与安全门禁设计

返回总览：[[00-MOC-项目总览]] | 相关决策：[[ADR-002-Agent原生接入方式]]

## 1. 核心职责定位

AI 引擎**只做两件不确定性的事**，且只输出**严格结构的 JSON 建议**：
1. **`IdentifyAppSource`（来源考古）**：输入本地提取到的静态身世线索（名称、PE `ProductName` / `CompanyName`、离线数字签名证书主体、目录结构特征、文件哈希/大小），输出候选官方来源（`wingetId`、`githubRepo`、`homepageUrl`、`downloadPageUrl`、`confidence`、`reason`）。
2. **`ResolveDownloadPlan`（找新版与安装方案）**：输入已识别的软件来源信息，输出最新版本下载直链、校验信息与推荐安装策略（如静默安装参数或绿色解压说明）。

> **红线原则**：AI 引擎**永远没有直接下载或执行 `.exe` 的权限**。所有网络下载、SHA-256 与离线签名核验、弹窗人工确认、安装执行，全部由 Go 主程序掌控。

---

## 2. Go 核心接口抽象（`internal/ai/provider.go`）

```go
type ProviderKind string

const (
    ProviderDisabled     ProviderKind = "disabled"
    ProviderClaudeCLI    ProviderKind = "claude_cli"   // 模式 A1：复用本地 Claude Code 订阅
    ProviderCodexCLI     ProviderKind = "codex_cli"    // 模式 A2：复用本地 Codex CLI 订阅
    ProviderOpenAICompat ProviderKind = "openai_compat"// 模式 B1：OpenAI / DeepSeek / Ollama 等兼容 API
    ProviderAnthropicAPI ProviderKind = "anthropic_api"// 模式 B2：Anthropic 官方 API Key
    ProviderGeminiAPI    ProviderKind = "gemini_api"   // 模式 B3：Gemini API Key
)

type Provider interface {
    Name() string
    Kind() ProviderKind
    HealthCheck(ctx context.Context) HealthStatus
    IdentifyAppSource(ctx context.Context, req IdentifyRequest) (*IdentifyResult, error)
    ResolveDownloadPlan(ctx context.Context, req DownloadPlanRequest) (*DownloadPlanResult, error)
}
```

---

## 3. 两种驱动模式实现策略

### 模式 A：本地 Agent CLI 无头桥接（复用现有订阅，零额外 API 费）
- 启动时自动探测本机可用 CLI（`claude`、`codex`、`gemini` 等）与版本状态。
- 调用方式：通过 `exec.CommandContext` 以非交互/只读沙箱模式执行，禁止其修改本地文件，仅要求输出严格 JSON：
  - **Claude Code**：`claude -p "<prompt>" --output-format json --max-turns 3`（只开放只读/搜索工具，关闭写文件与 shell 执行）
  - **Codex CLI**：`codex exec "<prompt>" --sandbox read-only --output-schema <schema.json>`
- 优势：直接复用用户现有订阅额度，且本地 Agent 自带联网搜索与推理能力。

### 模式 B：直连大模型 API Key（BYOK）
- 用户在软件设置页配置 `BaseURL`、`API Key`、`Model`（兼容 OpenAI / DeepSeek / OpenRouter / Anthropic / Gemini / 本地 Ollama）。
- **API Key 安全存储**：通过 Windows DPAPI（`CryptProtectData`）加密后保存在本地配置目录，**绝不写入 Git 同步仓库**。
- 联网能力：优先利用模型原生 Web Search（或 GitHub REST API `/search/repositories` + `/releases/latest` 免鉴权/GitHub Token 确定性查询），降低幻觉率。

---

## 4. 四层安全门禁（Local Safety Gate）

1. **来源可信度分级**：
   - 绿灯（高可信）：`winget` 官方包、经过核验的 `github.com/<owner>/<repo>/releases`、同私有仓库 `vault-binaries` 兜底包；
   - 黄灯（需确认）：官方域名直链下载（弹窗清晰展示完整域名 + 计划安装方式）；
   - 红灯（强拦截）：IP 直链、未知短链/网盘跳转、与软件签名公司完全不符的第三方下载站。
2. **下载后落盘核验**：计算 SHA-256、离线读取安装包 X.509 数字签名主体并与原软件签名比对。
3. **执行前人工确认弹窗**：非绿灯安装前，必须在桌面界面明确列出「软件名、来源域名、数字签名者、安装命令」，用户点击「确认安装」才放行。
4. **最小权限执行**：扫描、查源、同步全程普通用户权限；仅在安装器本身触发 UAC 时由 Windows 原生弹窗提权。
