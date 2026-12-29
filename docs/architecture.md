# 架构概览

AppSync 仅支持 Windows 10 / 11 x64。Wails 连接 [React 界面](../src/frontend/src/App.tsx)与 [Go 服务](../src/internal/service)。扫描、对比和安装流程可在未配置 AI 的情况下使用。

```mermaid
flowchart LR
    scan["本机扫描"] --> local["本机软件"]
    local --> diff{"核对软件身份"}
    peer["另一台电脑分享的清单"] --> diff
    diff -->|确认本机缺少| missing["差异清单"]
    missing --> review["选择软件并核对安装方式"]
    review -->|支持安装| install["执行安装"]
    review -->|仅有下载页| manual["用户手动安装"]
    install --> scan
    manual -->|手动刷新| scan
    local --> manage["核对来源、更新或卸载"]
```

## 清单与软件身份

- [扫描器](../src/internal/scanner)收集本机登记、程序入口与可用的来源证据。[收录](../src/internal/watcher)和手工修正可补充信息。下载地址和原安装渠道使用不同字段。可选的 [AI 查源](../src/internal/ai)提供候选来源。
- [设备配对](../src/internal/peer)交换可分享的常用软件清单。可信局域网内可在共享期间刷新。公网配对码经 ntfy.sh 交换加密快照，更新快照需重新交换。
- [清单对比](../src/internal/syncer)结合软件标识、仓库、包标识和名称等信息核对身份。双方都有的软件不进入差异清单。身份有歧义时暂缓列入，界面提示核对。
- 可选的 Git 同步按设备保存 `machines/<machine-id>.json`。请使用自己的私有仓库。[便携备份](../src/internal/vault)单独检查仓库可见性，按规则选择文件并上传发布附件。

## 安装、更新与卸载

- [安装服务](../src/internal/service/install_review.go)按来源和目标平台准备确认信息。[安装执行器](../src/internal/installer)处理可用渠道。打开网页或启动向导后仍可能需要用户操作。复扫核实入口和版本后才能确认安装成功。
- [本机回执](../src/internal/service/deployment.go)区分安装和更新，记录实际渠道及可取得的仓库名、包 ID 和下载摘要。复扫会按入口路径、应用标识、版本和文件内容核对，文件被替换后不再展示原记录。回执不参与来源授权或设备间共享。
- [软件更新](../src/internal/updater)检查有依据的 GitHub 来源和 Windows WinGet 来源，尊重自定义锁定。[客户端更新](../src/internal/selfupdate)单独核对 AppSync 正式版、平台附件和摘要。
- [卸载服务](../src/internal/uninstaller)按平台和安装类型提供操作。Windows 清理时保护共享目录，注册表项需先备份。恢复能力有限，操作前请阅读[安全说明](../SECURITY.md)。
