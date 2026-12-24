<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**跨设备 Windows 软件清单同步与管理工具 — 零服务器、不收账号密码、单文件 ~14MB**

<p>
  <a href="./README.md"><strong>简体中文</strong></a> ·
  <a href="./README_EN.md">English</a> ·
  <a href="./docs/architecture.md">架构设计</a> ·
  <a href="./DESIGN.md">视觉规范</a> ·
  <a href="./SECURITY.md">安全承诺</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Platform-Windows%2010%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-111319?style=flat-square" alt="Wails v3 Go React 19" />
  <img src="https://img.shields.io/badge/Binary-~14.5%20MB%20Portable-248a3d?style=flat-square" alt="Single Portable Binary" />
  <img src="https://img.shields.io/badge/Server-Zero%20Server%20%2F%20E2EE-0a84ff?style=flat-square" alt="Zero Server" />
  <img src="https://img.shields.io/badge/License-MIT-black?style=flat-square" alt="MIT License" />
</p>

</div>

---

## 为什么做 AppSync？

如果你同时在**家里电脑**和**公司电脑**办公，或者每次换新电脑 / 重装 Windows 都要花一整天回忆：
- *“我上一台电脑到底装了哪些真正在用的软件？”*
- *“那个顺手的绿色免安装工具当时从哪下载的？网盘提取码是多少？”*
- *“哪些软件有官方新版本了？哪些是我自己保留的自定义版本，不能被官版误覆盖？”*
- *“装完不想要的软件，怎么彻底卸载还不怕删错系统文件？”*

**AppSync** 就是为解决这件事而生的桌面软件：它**不做中心服务器、不做软件商店、不收集任何 API Key**，像「隔空投送 + 软件随行清单」一样，帮你把多台 Windows 电脑上的常用软件轻松对齐。

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync 六大核心能力" width="100%" />
</div>

---

## 与常见方案有什么区别？

| 维度 | 传统软件管家 | Winget / Scoop 命令行 | 手动记笔记 / 重装 | **AppSync** |
|---|:---:|:---:|:---:|:---:|
| **无捆绑、无广告、零中心服务器** | ❌ 常见弹窗与捆绑 | ✅ | ✅ | **✅ 100% 开源零服务器** |
| **自动过滤运行库，只看真正在用的软件** | ❌ 全量堆砌 | ❌ 仅列包名 | 手动整理 | **✅ 离线 < 2s 智能收敛** |
| **绿色免安装软件 + 局域网直接传给新电脑** | ❌ 不支持 | ❌ 仅限收录源 | U 盘手拷 | **✅ 支持目录扫描 & 局域网 ZIP 直传** |
| **跨电脑 30 秒配对，对比「缺啥补啥」** | 需登录厂商云账号 | 手动导 JSON | ❌ | **✅ 6 位加密配对码 / 局域网 / 私有 Git** |
| **非官版/自定义版防覆盖 + 记住网盘提取码** | ❌ 容易强行覆盖 | ❌ | 手动记备忘 | **✅ 一键锁定自定义 + 白名单来源记忆** |
| **可随时停止升级 + Geek 级深度残留卸载** | 卸载常留残渣 | 无残留清理 | 需另装工具 | **✅ 内置实时进度中断 + 回收站/.reg 备份** |

---

## 工作原理：零服务器与「控制反转」安全模型

<div align="center">
  <img src="./docs/assets/architecture-flow.png" alt="AppSync 零服务器与控制反转安全架构" width="100%" />
</div>

- **不配 AI、不建仓库也能直接用**：局域网直连、公网端到端加密配对码（`AES-256-GCM`）、新版检测、实时升级（可随时停止）和 Geek 级深度卸载全部开箱即用。
- **AI 仅作后台只读助手（BYO AI）**：当你希望帮冷门或绿色软件自动查清官网/开源仓库时，可复用你本机已有的 **7 家 Agent CLI 订阅**（Codex / Claude Code / Kimi / 阿里云 Qwen / 腾讯云 CodeBuddy / Gemini / OpenCode）或配置 **12 家国内外大模型 API Key / 本地 Ollama**。**AI 没有任何下载、安装或命令行执行权限**，所有动作均受本机主程序确定性安全门禁管控。

---

## 30 秒快速上手（Windows 10 / 11 x64）

### 方式一：直接下载单文件运行（推荐）
1. 前往本仓库 **Releases** 页面下载最新的单文件 `AppSync-v1.0.0-windows-amd64.exe`（约 14.5 MB，无需安装）。
2. 将它放进一个单独文件夹（例如 `D:\AppSync\AppSync.exe`）双击启动——软件会自动在同级创建 `data/` 目录，**不向系统盘乱写垃圾**。
3. **两台电脑同步**：
   - 在 A 电脑点底部 **「配对码」** 生成配对码（同 Wi-Fi 自动局域网发现，跨网使用加密配对码）；
   - 在 B 电脑把配对码粘贴进底部搜索栏按回车，即可立刻看到两台电脑的软件差异，勾选后一键安全安装。
4. 点击窗口右上角关闭按钮默认**最小化到系统托盘后台运行**，右键托盘图标可随时退出；首次打开提供简洁欢迎指引，随时可点右上角 `?` 重温。

### 方式二：从源码自行构建

前置依赖：Windows 10/11 x64、Node.js 20+、Go 1.24+（或直接使用项目内置的便携构建脚本）。

```powershell
# 1. 构建前端并编译单文件 Windows 程序至 bin\appsync.exe
.\scripts\build.ps1

# 2. 运行全部 Go 自动化测试（8 个核心模块测试包）
cd src
go test -v ./...
```

---

## 核心功能一览

- **极速离线扫描与真实图标提取**：< 2 秒扫描卸载注册表、绿色便携目录与 MSIX；静态提取 Go `debug/buildinfo`、Electron `app-update.yml` / `package.json` 与离线 X.509 签名；通过 Win32 `PrivateExtractIconsW` 提取 128px 真实 `.exe` 图标并做自动裁边满幅归一化。
- **Apple HIG 极简双主题界面**：无边框 16px 真抗锯齿圆角窗口（Windows 10 / 11 通用），零左侧栏噪音，支持 Apple Light 浅色默认与 Carbon Dark 深色一键切换、列表 / 卡片画廊双视图、macOS Quick Look 毛玻璃详情卡与底部悬浮智能胶囊（`Ctrl+K` 搜索 / 粘贴配对码直连）。
- **四通道安全安装执行器（可随时停止）**：按优先级执行「私有云兜底包 → 局域网绿色直传 → Winget 官方 → GitHub Releases Win64 智能选包」，下载后执行 SHA-256 与离线签名核验、防 Zip-Slip 安全解压；实时弹窗与行内进度环双展示，支持一键停止中断并清理半成品临时文件。
- **动态记账、新版提醒与私有兜底包**：低功耗后台监听多下载目录 `Zone.Identifier` 与 Edge/Chrome 下载历史 `tab_url` 反查，支持白名单网盘链接/提取码记忆与免提权右键菜单「收录到 AppSync」；一键检测 GitHub 官方新版，支持锁定自定义版本，也支持将绿色软件打包上传至自己私有 GitHub 仓库的 Releases Assets（≤ 2GB，不污染 Git 历史）。
- **Geek 级两步式深度卸载清理**：标准卸载（安装版 / MSIX / 绿色版 / 强制扫描）→ 深度残留扫描（安装目录 / AppData / 快捷方式 / 注册表）→ **文件全部移入 Windows 回收站、注册表先导出 `.reg` 备份再删除**，并内置五重防误删系统目录护栏。

---

## 安全与隐私承诺

- **本地路径自动脱敏**：清单同步前自动剥离个人用户名（替换为 `%USERPROFILE%`、`%LOCALAPPDATA%` 等占位符）。
- **零遥测、零中心服务器**：API Key 与 GitHub Token 仅通过 Windows **DPAPI** 加密留存本机，绝不写入同步仓库。
- **AI 仅给建议，无执行权**：详见 [SECURITY.md](./SECURITY.md)。

---

## 路线图与参与贡献

- 项目演进路线图：[docs/roadmap.md](./docs/roadmap.md)
- 视觉与交互设计规范：[DESIGN.md](./DESIGN.md)
- 欢迎提 Issue、PR 或分享你的使用体验：[CONTRIBUTING.md](./CONTRIBUTING.md)

如果 **AppSync** 帮你省下了换电脑、重装系统或来回找软件的几个小时，欢迎点一颗 **Star ⭐** 支持开源！

## License

[MIT License](./LICENSE)
