<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**跨设备软件清单同步与管理工具（Windows & macOS）— 零服务器、不收账号密码、内置在线自更新**

<p>
  <a href="./README.md"><strong>简体中文</strong></a> ·
  <a href="./README_EN.md">English</a> ·
  <a href="https://github.com/chengmignqi6-dot/appsync/releases/latest"><strong>下载最新版 (v0.2.2)</strong></a> ·
  <a href="./docs/architecture.md">架构设计</a> ·
  <a href="./DESIGN.md">视觉规范</a> ·
  <a href="./SECURITY.md">安全承诺</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-24292f?style=flat-square" alt="Wails v3 Go React 19" />
  <img src="https://img.shields.io/badge/Server-Zero%20Server%20%2F%20E2EE-0a84ff?style=flat-square" alt="Zero Server" />
  <img src="https://img.shields.io/badge/License-MIT-248a3d?style=flat-square" alt="MIT License" />
</p>

</div>

---

## 为什么做 AppSync？

如果你同时在**家里电脑**、**公司电脑**（甚至 **Windows + Mac 双机混用**）办公，或者每次换新电脑 / 重装系统都要花一整天回忆：
- *“我上一台电脑到底装了哪些真正在用的软件？”*
- *“那个顺手的绿色免安装工具当时从哪下载的？网盘提取码是多少？”*
- *“哪些软件有官方新版本了？哪些是我自己保留的自定义版本，不能被官版误覆盖？”*
- *“装完不想要的软件，怎么彻底卸载还不怕删错系统文件？”*

**AppSync** 就是为解决这件事而生的跨平台桌面工具：它**不做中心服务器、不做软件商店、不收集任何 API Key**，像「隔空投送 + 软件随行清单」一样，帮你把多台 Windows / macOS 电脑上的常用软件轻松对齐。

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync 六大核心能力" width="100%" />
</div>

---

## 与常见方案有什么区别？

| 维度 | 传统软件管家 | Winget / Homebrew 命令行 | 手动记笔记 / 重装 | **AppSync** |
|---|:---:|:---:|:---:|:---:|
| **无捆绑、无广告、零中心服务器** | ❌ 常见弹窗与捆绑 | ✅ | ✅ | **✅ 100% 开源零服务器** |
| **自动过滤运行库，只看真正在用的软件** | ❌ 全量堆砌 | ❌ 仅列包名 | 手动整理 | **✅ 离线 < 2s 智能收敛 + 真实图标** |
| **绿色免安装软件 + 局域网直接传给新电脑** | ❌ 不支持 | ❌ 仅限收录源 | U 盘手拷 | **✅ 支持目录扫描 & 局域网 ZIP 直传** |
| **双机 30 秒双向配对，互看对方真实图标** | 需登录厂商云账号 | 手动导 JSON | ❌ | **✅ 双向加密配对码 / 局域网 / 私有 Git** |
| **非官版/自定义版防覆盖 + 记住网盘提取码** | ❌ 容易强行覆盖 | ❌ | 手动记备忘 | **✅ 一键锁定自定义 + 白名单来源记忆** |
| **可随时停止升级 + Geek 级深度残留卸载** | 卸载常留残渣 | 无残留清理 | 需另装工具 | **✅ 内置实时中断 + 回收站/废纸篓安全清理** |

---

## 30 秒快速上手（Windows & macOS）

### 方式一：直接下载发布版（推荐）

前往 **[GitHub Releases 最新版本页](https://github.com/chengmignqi6-dot/appsync/releases/latest)** 按你的电脑平台下载对应文件（每版均附带 CI 自动生成的 `SHA256SUMS.txt`）：

| 平台 / 架构 | 安装包 | 体积 | 使用方式 |
|---|---|---|---|
| **Windows 10 / 11 (x64)** | `AppSync-v*-windows-amd64.exe` | ~14 MB | 放入独立文件夹（如 `D:\AppSync\`）直接双击运行，数据存于同级 `data/` |
| **macOS Apple Silicon (M1 / M2 / M3 / M4)** | `AppSync-v*-darwin-arm64.dmg` | ~5.5 MB | 双击打开并把 `AppSync.app` 拖入「应用程序」，数据存于 `~/Library/Application Support/AppSync` |
| **macOS Intel (x64)** | `AppSync-v*-darwin-amd64.dmg` | ~6.1 MB | 同上（另有 `.zip` 供内置在线自动更新使用） |

> [!WARNING]
> **macOS 用户必读（关于未做 Apple 付费公证）**：
> 本项目为个人免费开源软件，目前 macOS 安装包仅采用本地 Ad-hoc 签名，**尚未购买每年 $99 的 Apple Developer 付费公证（Notarization）证书**。
> 首次打开时，macOS Gatekeeper 会弹窗提示 **“无法打开 AppSync，因为 Apple 无法检查其是否包含恶意软件 / 无法验证开发者”**——这是未公证开源软件的正常系统提示，请按以下任一方法放行即可（仅首次需要）：
> - **方法 A（系统设置点一下）**：点击提示框的「完成」→ 打开 **「系统设置 → 隐私与安全性」** → 拉到底部找到 AppSync 提示并点击 **「仍要打开」**。
> - **方法 B（终端一行命令）**：打开「终端」执行：
>   ```bash
>   xattr -cr /Applications/AppSync.app
>   ```

#### 开始使用
1. **双机双向配对**：在电脑 A 点底部 **「配对码」** 生成公网加密配对码（或开启局域网共享），在电脑 B 粘贴配对码回车连接——**双方会在 2 秒内自动双向显示已连接**，并同步展示对方全部软件的真实 Logo 图标（支持 Windows ↔ Windows、Mac ↔ Mac、Windows ↔ Mac 互通）。
2. **后台托盘 & 客户端自更新**：
   - 点击窗口关闭按钮默认隐藏至系统托盘 / 菜单栏静默运行（右键托盘可随时退出）。
   - 启动时自动静默检查 **AppSync 客户端新版本**（或随时在「偏好设置」左下角点 **「检查客户端更新」**），内置免 Token 零限流通道与系统代理感知，校验 SHA-256 后一键原地替换并自动重启。

### 方式二：从源码自行构建

前置依赖：Node.js 22+、Go 1.26+（与 [src/go.mod](./src/go.mod) 一致）。

```powershell
# Windows: 构建前端并编译单文件程序至 bin\appsync.exe
.\scripts\build.ps1

# 运行全部 Go 自动化测试（10 个核心模块测试包）
cd src
go test -v ./...
```

```bash
# macOS (Apple Silicon / Intel): 构建前端并编译原生二进制
cd src/frontend && npm ci && npm run build
cd .. && CGO_ENABLED=1 go build -ldflags "-s -w" -o ../bin/appsync .
```

---

## 工作原理：零服务器与「控制反转」安全模型

<div align="center">
  <img src="./docs/assets/architecture-flow.png" alt="AppSync 零服务器与控制反转安全架构" width="100%" />
</div>

- **不配 AI、不建仓库也能直接用**：局域网直连、公网端到端加密双向配对码（`AES-256-GCM`）、第三方软件新版检测、实时升级（可随时停止）、客户端自更新与深度卸载全部开箱即用。
- **AI 仅作后台只读助手（BYO AI）**：当你希望帮冷门或绿色软件自动查清官网/开源仓库时，可复用本机已有的 **7 家本地 Agent CLI 订阅**（Codex / Claude Code / Kimi / 阿里云 Qwen / 腾讯云 CodeBuddy / Gemini / OpenCode——偏好设置里支持**一键安装 CLI、自动切换国内镜像与一键终端登录**）或配置 **12 家国内外大模型 API Key / 本地 Ollama**。**AI 没有任何下载、安装或命令行执行权限**，所有动作均受本机主程序确定性安全门禁管控。

---

## 核心功能一览

- **双平台极速离线扫描与真实图标同步**：
  - **Windows**：< 2 秒扫描卸载注册表、绿色便携目录与 MSIX，自动过滤卸载程序与运行库噪音；静态提取 Go `buildinfo`、Electron `app-update.yml` 与 X.509 签名；Win32 `PrivateExtractIconsW` 提取 128px 图标并自动裁边满幅归一化。
  - **macOS**：扫描 `/Applications`、`~/Applications`、Mac App Store（`_MASReceipt`）与 Homebrew Cask；解析 `Info.plist`、Sparkle `SUFeedURL` 与 `kMDItemWhereFroms` 下载源；通过系统 `sips` 提取 `.icns` 高清图标。
  - **双机图标随清单加密同步**：配对时将真实图标压缩为 48px PNG 随清单端到端加密传输并本地持久化，对方电脑上的每一款软件都直接呈现真实 Logo。
- **Apple HIG 极简双主题界面**：Windows 10/11 原生无边框 16px 真抗锯齿圆角窗口、macOS 原生内嵌交通灯与毛玻璃底板；顶部导航与分类筛选栏冻结吸顶，支持 Apple Light / Carbon Dark 一键切换、列表/画廊双视图与 `Ctrl+K` 智能悬浮胶囊。
- **四通道安全安装与可随时停止的升级**：按优先级执行「私有云兜底包 → 局域网点对点直传 → Winget / Homebrew Cask → GitHub Releases（按 Win64 / macOS arm64 / amd64 智能选包）」，全程 SHA-256 校验与防 Zip-Slip 解压，支持实时进度环、后台隐藏与一键中止。
- **动态记账、锁定自定义版与客户端在线自更新**：后台监听下载目录来源与白名单网盘提取码；非官方/自定义版可一键锁定防覆盖；内置客户端自更新支持免 Token 零限流检测、自动适配 Windows/macOS 系统代理、SHA-256 校验与原子重启升级。
- **Geek 级两步式深度卸载清理**：Windows 上文件全部进回收站、注册表自动导出 `.reg` 备份；macOS 上 `.app` 与 `~/Library` 残留全部通过 Finder 安全移入废纸篓，内置系统关键目录防误删护栏。

---

## 安全与隐私承诺

- **本地路径自动脱敏**：清单同步前自动剥离个人用户名（Windows 替换为 `%USERPROFILE%` / `%LOCALAPPDATA%`，macOS 替换为 `$HOME`）。
- **零遥测、零中心服务器**：API Key 与 GitHub Token 在 Windows 上经 **DPAPI** 加密、在 macOS 上经基于硬件 `IOPlatformUUID` 的 **AES-256-GCM** 加密留存本机，绝不写入同步仓库。
- **AI 仅给建议，无执行权**：详见 [SECURITY.md](./SECURITY.md)。

---

## 路线图与参与贡献

- 项目演进路线图：[docs/roadmap.md](./docs/roadmap.md)
- 视觉与交互设计规范：[DESIGN.md](./DESIGN.md)
- 欢迎提 Issue、PR 或分享你的使用体验：[CONTRIBUTING.md](./CONTRIBUTING.md)

如果 **AppSync** 帮你省下了换电脑、重装系统或来回找软件的几个小时，欢迎点一颗 **Star ⭐** 支持开源！

## License

[MIT License](./LICENSE)
