<div align="center">

<img src="./docs/assets/hero-banner.png" alt="AppSync Hero Banner" width="100%" />

<br />
<br />

# AppSync

**Windows 与 macOS 跨设备软件清单对比、补装与管理工具**

<p>
  <a href="./README.md"><strong>简体中文</strong></a> ·
  <a href="./README_EN.md">English</a> ·
  <a href="https://github.com/c-mikey/appsync/releases/latest"><strong>下载最新版</strong></a> ·
  <a href="./docs/architecture.md">架构设计</a> ·
  <a href="./DESIGN.md">视觉规范</a> ·
  <a href="./SECURITY.md">安全承诺</a>
</p>

<p>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/Stack-Wails%20v3%20%C2%B7%20Go%20%C2%B7%20React%2019-24292f?style=flat-square" alt="Wails v3 Go React 19" />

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

**AppSync** 在本机扫描软件，支持将常用软件清单与另一台电脑对比。可以核对来源、逐项补装、锁定自定义版本。它不负责复制软件账号、授权和工作数据。

<br />

<div align="center">
  <img src="./docs/assets/feature-bento.png" alt="AppSync 六大核心能力" width="100%" />
</div>

---

## 快速上手

### 方式一 · 下载发布版

打开 [GitHub Releases](https://github.com/c-mikey/appsync/releases/latest)，按实际发布的附件选择平台。可对照同一版本的 `SHA256SUMS.txt` 检查文件。

| 平台 | 文件名结尾 | 使用方法 |
| --- | --- | --- |
| Windows 10 / 11 x64 | `windows-amd64.exe` | 放进独立目录运行。手动升级先从托盘退出，保留同目录的 data 文件夹。 |
| macOS Apple Silicon | `darwin-arm64.dmg` | 将 AppSync 拖到应用程序文件夹。 |
| macOS Intel | `darwin-amd64.dmg` | 同上。两种架构的 ZIP 用于应用内升级。 |

macOS 版本使用临时签名，未经 Apple 公证。请核对下载来源与摘要，再决定是否运行。

1. 在两台电脑上使用同一版本。打开「本机软件」，刷新列表并核对软件来源。已安装软件的更新与卸载也在这里操作。
2. 可信局域网内，两端开启共享后再配对，可双向刷新。重启需重新开启共享，地址或端口改变时可能需要重新配对。公网配对码通过 ntfy.sh 交换加密快照，生成端等待回传 20 分钟。
3. 打开「差异清单」，查看对方已分享、本机还没有的软件。单独点击「安装」或勾选多款，再核对来源、版本和安装方式。两台电脑都有的软件即使版本不同也不会列入。
4. 查看结果。仅复扫核实入口与版本的任务计为已验证。网页、向导或待复核项目需要手工处理。手动安装后请刷新软件列表。
5. 在设置中检查 AppSync 客户端更新。当前平台缺包或缺少有效摘要时，不提供自动替换。

### 方式二：从源码自行构建

前置依赖：Node.js 22.6+、Wails v3 CLI、Go 1.26+（与 [src/go.mod](./src/go.mod) 一致）。

```powershell
# Windows: 构建前端并编译单文件程序至 bin\appsync.exe
.\scripts\build.ps1

# 运行全部 Go 自动化测试
cd src
go test -v ./...
```

```bash
# macOS (Apple Silicon / Intel): 构建前端并编译原生二进制
cd src/frontend && npm ci && npm run build
cd .. && CGO_ENABLED=1 go build -ldflags "-s -w" -o ../bin/appsync .
```

---

## 使用范围与隐私

- 离线扫描可能存在漏项。身份冲突或版本未知时需人工核对。静默第三方升级检测目前主要覆盖 GitHub Releases。
- 识别出来源不代表发布者已获认证。GitHub 自动安装依赖匹配的发布附件和摘要。WinGet 需要包管理器可用且能获取指定版本。跨系统可安装范围取决于目标平台。
- AI 查源是可选功能。服务会接收软件识别信息，未获独立印证的建议需人工核对。剪贴板网盘记忆在新配置中默认关闭，升级会保留原设置。
- 配对交换设备名、常用软件、版本、可分享的来源和图标。公网快照的缓存期由中继服务决定。局域网使用 HTTP，请只在可信网络中开启。已授权设备可在共享期间重新请求清单和符合条件的便携程序包。
- 云仓同步需确认目标仓库，只提交本机清单。请使用自己的私有仓库。便携备份会检查 GitHub 仓库可见性，仅打包独立目录内符合规则的程序文件，无法保证所有程序都能独立恢复。
- 卸载后清理需逐项选择。注册表备份失败会跳过相应删除。系统卸载与用户主动删除可能无法恢复，请提前备份。

详见 [安全说明](./SECURITY.md)。

---

## 路线图与参与贡献

- 项目演进路线图：[docs/roadmap.md](./docs/roadmap.md)
- 视觉与交互设计规范：[DESIGN.md](./DESIGN.md)
- 欢迎提 Issue、PR 或分享你的使用体验：[CONTRIBUTING.md](./CONTRIBUTING.md)

如果 **AppSync** 帮你省下了换电脑、重装系统或来回找软件的几个小时，欢迎点一颗 **Star ⭐** 支持开源！

## License

[MIT License](./LICENSE)
