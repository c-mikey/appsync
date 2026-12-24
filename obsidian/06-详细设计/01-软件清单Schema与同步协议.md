---
title: 软件清单 Schema 与 GitHub 同步协议
tags: [design, schema, sync, github]
created: 2026-12-23
status: active
---

# 软件清单 Schema 与 GitHub 同步协议（v1）

返回总览：[[00-MOC-项目总览]] | 相关决策：[[ADR-001-零服务器与GitHub同步策略]]

## 1. 私有同步仓库目录结构

```text
<user-private-sync-repo>/
├── schema-version.json          # 协议版本号（用于未来平滑升级）
├── catalog/
│   └── apps.json                # 公共软件百科：规范ID -> 官方来源、GitHub仓库、Winget ID、签名特征
└── machines/
    ├── home-pc-a1b2.json        # 仅家里电脑写入（避免双机合并冲突）
    └── work-pc-c3d4.json        # 仅公司电脑写入
```

> 大文件（绿色版压缩包 / 离线安装包）**绝不提交到 Git 分支**，统一上传至同一私有仓库的专用 GitHub Release（tag: `vault-binaries`）作为 Assets。

---

## 2. 单机清单结构（`machines/<machine-id>.json`）

```json
{
  "schemaVersion": "1.0",
  "machineId": "home-pc-a1b2",
  "machineName": "家里台式机",
  "os": "windows",
  "arch": "amd64",
  "updatedAt": "2026-12-23T12:00:00+08:00",
  "apps": [
    {
      "appId": "tailscale.tailscale",
      "displayName": "Tailscale",
      "version": "1.82.0",
      "installKind": "installer",
      "discoverySource": "registry",
      "actuallyUsed": true,
      "installPath": "%PROGRAMFILES%\\Tailscale",
      "exeName": "tailscale-ipn.exe",
      "pedigreeTier": "tier1_exact",
      "sourceStatus": "identified",
      "source": {
        "kind": "github_release",
        "wingetId": "Tailscale.Tailscale",
        "githubRepo": "tailscale/tailscale",
        "homepageUrl": "https://tailscale.com",
        "downloadPageUrl": "https://pkgs.tailscale.com/stable/",
        "confidence": 0.99,
        "resolvedBy": "go_buildinfo"
      },
      "backupAsset": null,
      "userState": "tracked",
      "lastSeenAt": "2026-12-23T12:00:00+08:00"
    }
  ]
}
```

### 关键字段约定
- **`appId`（跨机去重主键）**：
  - 优先采用确定性标准 ID：Winget ID（小写）> GitHub `owner/repo` > MSIX Family Name > 规范化 `(publisher_slug.product_slug)`。
- **`installKind`**：`installer`（注册表登记）| `portable`（绿色免安装）| `msix`（Store/MSIX）| `pkg_manager`（Winget/Scoop/Cargo 等）。
- **`pedigreeTier`**：
  - `tier1_exact`：本地离线扫描已拿到精确来源（Winget / GitHub / Electron / Go / MSIX / 官网 URL / 下载历史）
  - `tier2_clues`：有强线索（离线签名主体 + PE ProductName/CompanyName），待后台 AI 引擎补齐精确源
  - `tier3_unknown`：线索极弱，待 AI 考古或直接采用 Releases 兜底包
- **`userState`**：
  - `tracked`（正常同步）| `ignored`（用户明确不想同步的系统/临时软件）| `pinned`（置顶重要软件）
- **隐私脱敏强制规则**：写入前自动把 `C:\Users\<用户名>` 替换为 `%USERPROFILE%`，绝不保存配置文件、Token 或个人业务数据。

---

## 3. 差异对比算法（本地确定性完成，零 AI 消耗）

对比「源机器 `sourceMachine`」与「本机 `localMachine`」：
1. **待安装（Missing on Local）**：在源机器中 `userState != ignored`，且本机无对应 `appId`（同时用规范化名称 + 签名做二次防重匹配）。
2. **可更新（Outdated on Local）**：两机都有，且源机器或官方最新版本号高于本机（语义化版本比较）。
3. **本机独有（Local Only）**：本机有而源机器无，供反向同步。
4. **已同步一致（Synced）**：两机版本一致。
