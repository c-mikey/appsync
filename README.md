<div align="center">

# AppSync

**对比两台电脑的软件清单，按需补装本机缺少的软件。**

<p>
  <a href="./README.md"><strong>简体中文</strong></a> ·
  <a href="./README_EN.md">English</a> ·
  <a href="https://github.com/c-mikey/appsync/releases/latest"><strong>下载最新版</strong></a> ·
  <a href="./docs/architecture.md">架构设计</a> ·
  <a href="./DESIGN.md">视觉规范</a> ·
  <a href="./SECURITY.md">安全说明</a>
</p>

<p>
  <a href="https://github.com/c-mikey/appsync/releases/latest"><img src="https://img.shields.io/github/v/release/c-mikey/appsync?style=flat-square&color=0071e3" alt="最新正式版" /></a>
  <img src="https://img.shields.io/badge/Windows-10%20%2F%2011%20x64-0078D6?style=flat-square&logo=windows&logoColor=white" alt="Windows 10/11 x64" />
  <img src="https://img.shields.io/badge/macOS-Apple%20Silicon%20%26%20Intel-111319?style=flat-square&logo=apple&logoColor=white" alt="macOS Apple Silicon & Intel" />
  <img src="https://img.shields.io/badge/License-MIT-248a3d?style=flat-square" alt="MIT License" />
</p>

</div>

<img src="./docs/assets/missing.png" alt="差异清单列出三款便携软件，已勾选 Everything 和 Notepad++" width="100%" />

*两个隔离的 AppSync 实例在同一台 Windows 电脑上通过回环连接配对。B 分享了测试目录里的 5 款便携软件，A 已有其中 2 款，差异清单展示其余 3 款。图中已勾选 2 款，尚未执行安装。*

## 从「差异清单」选装软件

这里只显示对方分享、本机尚未安装的软件。两台电脑的版本有差异时，请在「本机软件」管理更新。身份有冲突的记录会单独提示数量，避免重复安装。

先看本机扫描和对方快照的时间。差异基于已取得的清单，快照不会实时更新。「刷新清单」会向对方请求新清单并重新扫描本机。如果只看到「刷新本机」，请按页面提示重新配对、请对方刷新或同步云仓。

- **可选装**。勾选软件后点击「安装所选」，先核对来源、版本和安装方式。替代版本和预览版需要单独勾选。下载地址、摘要或安装条件有变化时会停止。
- **需手动获取**。打开经核对的网站、项目发布页或 Microsoft Store，按页面提示获取软件。完成后刷新本机列表。
- **暂不可安装**。查看缺少的证据、停服等原因。可以在对方电脑补充来源，再重新获取清单。

## 在「本机软件」管理已安装的应用

清单收录安装版和便携软件。Windows 自带的计算器、照片、时钟等已知系统工具会自动跳过，不参与设备对比。其他 Microsoft Store 应用仍可收录。

点击软件名称，查看原安装渠道、当前版本经 AppSync 核验的安装或更新记录和下载候选。匹配到 GitHub 仓库、WinGet 软件包或产品网站，只能说明有可供核对的下载来源。原安装渠道没有证据时显示「未记录」，不影响差异比对。能否自动更新或卸载取决于可用的更新来源、程序入口和安装记录等条件。

<img src="./docs/assets/local.png" alt="本机软件列表展示 Rufus 和 SumatraPDF 的图标、安装方式、产品网站和版本" width="100%" />

*两张图均由当前前端回放实测结果生成。本机列表展示 A 测试目录里的 Rufus 和 SumatraPDF，图标取自程序文件。差异清单的图标由 B 随清单传来。*

- **更新**支持部分 GitHub 项目、WinGet 软件和已匹配的 Windows 厂商包。自定义版本可以锁定。AppSync 自身的更新在「设置」里检查。
- **卸载**从软件详情进入。Windows 下请先核对版本和安装范围。能直接执行的卸载命令会提前提示，套件组件会说明所属软件。每次确认只对当前这份安装有效。卸载后可逐项核对残留。清理受管便携软件前，请检查目录内容并备份重要数据。

## 快速上手

### 下载发布版

打开 [GitHub Releases](https://github.com/c-mikey/appsync/releases/latest)，按实际发布的附件选择平台。可对照同一版本的 `SHA256SUMS.txt` 检查文件。

| 平台 | 文件名结尾 | 使用方法 |
| --- | --- | --- |
| Windows 10 / 11 x64 | `windows-amd64.exe` | 放进独立目录运行。手动升级先从托盘退出，保留同目录的 data 文件夹。 |
| macOS Apple Silicon | `darwin-arm64.dmg` | 将 AppSync 拖到应用程序文件夹。 |
| macOS Intel | `darwin-amd64.dmg` | 同上。两种架构的 ZIP 用于应用内升级。 |

macOS 版本使用临时签名，未经 Apple 公证。请核对下载来源与摘要，再决定是否运行。

### 连接两台电脑

建议两端使用同一版本。在「本机软件」点击「刷新列表」，用「仅看共享清单」检查分享范围，再到「差异清单」打开「配对与共享」。

- **可信局域网**。两端开启共享再配对。「刷新清单」会同时检查本机和对方。需要双向直传时，两端都要保持共享开启。只收到单向清单时，请对方开启共享并发起一次刷新。客户端重启后需重新开启共享。
- **跨网络**。通过 ntfy.sh 交换加密快照，生成端等待回传 20 分钟。「刷新本机」只重新扫描本机。需要对方的新清单时请重新交换公网配对码。此模式无法直传程序文件。

通过厂商网站、公开软件目录或 GitHub 补装时，接收端自行获取安装文件。局域网直传仅适用于符合规则的独立便携目录。普通安装版需要安装程序，无法直接搬运已安装的文件夹。

下载后，AppSync 会再次检查本机是否已装好或更新。安装结束后，只有复扫确认程序入口和版本的任务才标为已验证。若打开了网页或安装向导，请按提示完成安装。Windows 要求重启时，后续任务暂停执行。重启后刷新「本机软件」，再选择尚未安装的项目。

### 从源码构建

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
cd ..
tag=$(git describe --tags --abbrev=0 --match 'v[0-9]*') &&
  CGO_ENABLED=1 go build -ldflags "-s -w -X github.com/appsync-project/appsync/internal/selfupdate.CurrentVersion=$tag" -o ../bin/appsync .
```

---

## 使用范围与隐私

- 离线扫描可能存在漏项。身份冲突或版本未知时需人工核对。AppSync 不会迁移软件账号、授权或工作数据。
- GitHub 补装会核对产品对应的仓库、发布附件和摘要。只在对方手动填写、接收端无法核实的仓库会显示发布页。
- Windows 上，部分软件可以通过微软维护的 WinGet 公开目录获取厂商安装包。TIM 补装使用已核验的腾讯官网安装包。AppSync 会核对下载地址、SHA-256、Windows 签名及签名主体。使用 WinGet 命令行的项目仍需本机包管理器可用。
- Windows 便携软件升级会先暂存新版。无法确认同名旧文件能安全替换，或新版未通过复扫时，任务结果会提示旧目录位置。请在更新前退出软件并备份资料。
- AI 查源是可选功能。服务会接收软件识别信息，未获独立印证的建议需人工核对。新配置默认暂停自动记录，剪贴板网盘记忆也默认关闭。升级会保留原设置。
- 在「本机软件」勾选「仅看共享清单」，可以预览本次扫描中会分享哪些软件。此筛选不改变共享范围。配对会交换设备名、软件名、版本、可分享的来源和图标。公网快照的缓存期由中继服务决定。局域网使用 HTTP，请只在可信网络中开启。已授权设备可在共享期间重新请求清单和符合条件的便携程序包。
- 云仓同步需确认目标仓库，只提交本机清单。请使用自己的私有仓库。便携备份会检查 GitHub 仓库可见性，仅打包独立目录内符合规则的程序文件，无法保证所有程序都能独立恢复。
- 卸载后清理需逐项选择。注册表备份失败会跳过相应删除。系统卸载与用户主动删除可能无法恢复，请提前备份。

详见 [安全说明](./SECURITY.md)。

---

## 路线图与参与贡献

- [版本记录](./CHANGELOG.md) · [路线图](./docs/roadmap.md)
- [视觉与交互设计规范](./DESIGN.md)
- [贡献指南](./CONTRIBUTING.md)

## License

[MIT License](./LICENSE)
