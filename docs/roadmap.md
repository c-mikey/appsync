# 项目路线图（Roadmap）

## Phase 0：开发前只读验证（已完成）
- [x] 实验 A：验证真实 Windows 环境下 `Zone.Identifier` ADS 及浏览器下载历史记录来源的覆盖率。
- [x] 实验 B：验证存量已安装软件（注册表 + Winget + 绿色版 + 运行痕迹过滤）经内嵌元数据 + AI 引擎辅助识别后的真实覆盖率。
- [x] 根据实验数据与 2026 AI 编程时代调研，正式敲定桌面应用技术栈为 **Wails v3（Go + React/TS）**。

## Phase 1：MVP 桌面软件核心闭环（骨架与核心链路已完成）
- [x] 桌面客户端基础框架（Wails v3.1 主窗口 + 原生系统托盘 + 本地 `.localdata` 隔离）。
- [x] 本地离线扫描引擎（卸载注册表 + 绿色软件 + Go/Electron/MSIX 身世 + 离线签名，< 2 秒）。
- [x] 标准化 Manifest Schema（按设备分文件，防 Git 冲突，路径自动脱敏）。
- [x] **可插拔 AI 引擎层（AI Provider Layer）**：
  - 支持模式 A：后台调用本地 Agent CLI（Claude Code / Codex 无头模式）；
  - 支持模式 B：直连用户配置的 API Key（OpenAI 兼容，经 Windows DPAPI 加密存储）。
- [x] 可视化双机差异对比列表 + 勾选预览 + 安装前安全门禁弹窗。
- [x] **Geek 级两步式深度卸载与残留清理**：标准卸载（安装版/MSIX/绿色版/强制扫描）+ 深度残留扫描（安装目录/AppData/快捷方式/注册表）+ 可回滚清理（Windows 回收站 + `.reg` 自动备份 + 五重防误删护栏）。
- [x] **AI 引擎全生态扩列与真实握手反馈**：7 家国内外 Agent CLI（Codex / Claude / Kimi / 阿里 Qwen / 腾讯 CodeBuddy / Gemini / OpenCode）+ 自定义 CLI + 12 家国内外 API Key 一键预设 + 真实「保存并测试连接」耗时/报错反馈。
- [x] **无服务器配对码多机互联**：局域网 UDP 自动发现 + 6 位 PIN 码直连 + 绿色版软件局域网/Tailscale 极速直传 + 公网 AES-256-GCM 端到端加密配对码中继。
- [x] **Phase 1.5 一键下载校验安装执行器 + 批量 AI 查源**：支持一键批量查源进度条，以及四通道安全安装执行器（局域网绿色直传 / Winget 官方 / GitHub Releases 自动挑 Win64 包 + SHA-256 与离线签名核验 + Zip-Slip 防护解压 / 官网兜底）。

## Phase 2：事件驱动记账、新版检测与兜底备份（已全部完成）
- [x] **Phase 2A（已完成）**：低功耗后台三合一监听（下载目录 `Zone.Identifier` + 绿色解压时间窗口关联 + 卸载注册表新增）+ 手动选择 `.exe` 收录 + 免管理员权限的 Windows 资源管理器右键菜单「收录到 AppSync 软件清单」。
- [x] **Phase 2B（已完成）**：多下载目录监听 + Edge/Chrome 下载历史 `tab_url` 补救 + 白名单网盘链接/提取码定向记忆；软件新版本更新检测提醒 + 「锁定自定义来源」防官版误覆盖；GitHub Releases Assets 私有兜底包上传与 SHA-256 核验还原。

## Phase 3：开源发布收尾（v1.0.0 · 已完成）
- [x] GitHub Actions CI/CD 自动测试与打 Tag 自动编译发布 Windows `.exe` + `SHA256SUMS.txt`（`.github/workflows/ci.yml` & `release.yml`）。
- [x] 开机静默托盘自启（免管理员权限 `HKCU\...\Run`）与关闭主窗口最小化到托盘选项。
- [x] 完善开源 README 使用指南、CHANGELOG（v1.0.0）与安全策略文档。

## Phase 4：Apple × Impeccable 视觉与 UX 精雕（已完成）
- [x] 按 `pbakaus/impeccable` 反 AI 模板化原则与 Apple HIG 沉淀完整视觉规范文档 [`DESIGN.md`](../DESIGN.md)。
- [x] Go 后端新增真实 `.exe` 软件图标提取与本地 PNG 缓存引擎（`internal/scanner/icons_windows.go` + `GetAppIcons()`），告别通用图标与 Emoji。
- [x] 融合三套苹果视觉方案：极简顶部双机连续性桥接顶栏（零侧边栏）+ 分段舞台切换（双机差异 / 全部软件 / 动态监控）+ 列表/画廊视图切换 + App Store 风格内联圆形进度环 + macOS Quick Look 毛玻璃浮层详情卡 + VisionOS 底部悬浮智能玻璃胶囊（`Ctrl+K` 搜索 / 粘贴配对码直连 / `.exe` 收录）+ Apple Light 浅色默认与 Carbon Dark 深色一键切换。
