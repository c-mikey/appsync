# 架构概览

## 以独立桌面软件为主体、AI 为后台引擎的架构

本产品是一个**独立运行的 Windows 桌面应用程序**（GUI 主界面 + 轻量系统托盘）。软件本身掌控完整的状态机与交互体验；AI 能力作为底层可插拔的**智能引擎（AI Provider Layer）**按需驱动不确定环节。

```mermaid
flowchart TB
    subgraph App["我们的桌面软件（Windows 独立客户端：GUI + 系统托盘）"]
        UI["可视化界面\n双机差异对比 / 勾选安装 / 更新提醒 / 右键收录 / 引擎配置"]
        Core["确定性核心引擎\n存量扫描 / 事件监听 / Git 同步 / 安全校验 / 安装执行"]
        Orchestrator["AI 任务调度器（仅处理不确定任务）\n结构化上下文输入 -> 校验 AI 返回结果 -> 人工确认门禁"]
    end

    subgraph AIProvider["可插拔 AI 引擎层（用户自带，零项目方运营成本）"]
        LocalAgent["模式 A：本地 Agent CLI 桥接\n后台静默调用 Claude Code / Codex 等（复用现有订阅）"]
        APIKey["模式 B：直连大模型 API Key\nOpenAI 兼容 / Anthropic / Gemini / 本地 Ollama"]
    end

    subgraph Cloud["用户自己的 GitHub 私有仓库（零服务器云端）"]
        Repo["Git 文本清单\nmachines/*.json + catalog/apps.json"]
        Rel["GitHub Releases Assets\n绿色版/安装包兜底二进制（单文件≤2GB）"]
    end

    UI <--> Core
    Core <--> Orchestrator
    Orchestrator <--> LocalAgent
    Orchestrator <--> APIKey
    Core <--> Repo
    Core <--> Rel
```

## 核心设计原则

1. **软件掌控流程，AI 负责解题**：
   - 确定性事务（扫描注册表/winget/绿色版、提取 PE/Go/Electron 元数据、Git 同步、计算双机差异、执行 winget 安装、展示勾选进度）100% 由软件本地完成，不消耗 AI 额度，稳定且秒级响应。
   - 不确定性事务（识别未知软件真实来源、查找官网/GitHub 最新版下载链接、分析非标准安装器参数、安装失败排错）由软件打包成**结构化任务**发给后台 AI 引擎，拿回结构化结果后，经软件校验再由用户确认执行。
2. **双模式 AI 引擎（BYO AI）**：
   - 用户在软件设置中自由选择：**接入本机已装 Agent CLI**（复用 Claude Code / Codex 订阅）或 **填入自己的 API Key**（直连大模型 + 联网搜索工具），甚至在无 AI 模式下也能用确定性通道（winget + 元数据 + 兜底包）完成基础同步。
3. **数据防冲突**：每台设备只写自己的 `machines/<machine-id>.json`，公共软件词典放 `catalog/apps.json`，彻底规避双机并发改同一文件导致的 Git 冲突。
4. **清单与大文件分离**：Git 仓库仅存轻量 JSON 清单；需要文件兜底的绿色版压缩包或离线安装包上传至同一私有仓库的 **GitHub Releases Assets**（单文件最高 2GB），避开 Git 100MB 限制与 LFS 免费额度瓶颈。
5. **本地安全门禁**：所有 AI 返回的下载链接、安装命令都必须经过软件层的安全校验（域名展示、Authenticode 签名/SHA-256 核验、非官方源人工确认），防范钓鱼下载站与提示词注入攻击。
