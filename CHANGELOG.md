# Changelog

本项目变更记录遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 风格。

## [1.0.0] - 2026-12-23

### Added
- **Wails v3 独立桌面客户端**：Go 后端 + React 19 / Tailwind v4 前端 + 原生系统托盘、开机静默托盘自启、关闭最小化到托盘。
- **离线极速扫描与身世考古**：卸载注册表清洗、绿色免安装发现、MSIX 识别、Go `debug/buildinfo` / Electron / PE / 离线 X.509 签名提取、路径 `%USERPROFILE%` 自动脱敏。
- **全生态可插拔 AI 引擎（BYO AI）**：支持 7 家主流本地 Agent CLI（Codex / Claude Code / Kimi / 阿里云 Qwen / 腾讯云 CodeBuddy / Gemini / OpenCode）+ 自定义 CLI + 12 家国内外大模型 API Key 一键预设 + 真实「保存并测试连接」反馈 + 一键批量 AI 查源。
- **无服务器多机互联**：公网 AES-256-GCM 端到端加密配对码、局域网/Tailscale UDP 自动发现 + 6 位 PIN 直连（含绿色版 ZIP 点对点直传）、GitHub/Gitee 分设备清单异步同步。
- **四通道安全安装与更新管理**：支持私有兜底包还原 / 局域网直传 / Winget / GitHub Releases（SHA-256 & 离线签名核验 + 防 Zip-Slip 解压）、一键新版检测与原地升级、自定义来源防覆盖锁定、GitHub Releases Assets 私有兜底包上传。
- **动态记账与手动收录**：多下载目录监控（`Zone.Identifier` + Edge/Chrome 下载历史反查 + 白名单网盘分享链接与提取码记忆 + 解压关联）、手动选择 `.exe` 收录、免管理员权限资源管理器右键菜单。
- **Geek 风格两步式深度卸载清理**：标准卸载 + 深度残留扫描 + 回收站可还原删除 + 注册表 `.reg` 自动备份 + 五重防误删护栏。
- **开源工程化**：GitHub Actions CI/CD 自动测试与 Windows Release 自动打包流水线（含 `SHA256SUMS.txt`）、完整安全策略与 Obsidian ADR 知识库。
