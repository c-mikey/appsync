# 开发前验证脚本目录（Spikes / PoC）

本目录用于存放**开发前的只读验证脚本**，不修改系统配置、不写入注册表、不上传任何数据。

计划中的两个核心验证：
1. `01-zone-identifier-probe`：检测下载目录与常见软件目录中 `Zone.Identifier` ADS 的真实留存率与 `ReferrerUrl`/`HostUrl` 有效率。
2. `02-installed-apps-archaeology`：扫描当前电脑已装软件与绿色软件，统计按「真正用过」过滤后的清单数量，以及通过 PE/Go/Electron/.NET/Winget 元数据自动识别来源的覆盖率。

> 注意：验证脚本产出的本地报告统一输出到 `spikes/output/`（已被 `.gitignore` 忽略），避免误提交个人电脑的真实软件清单。
