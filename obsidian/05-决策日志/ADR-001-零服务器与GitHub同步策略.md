---
title: ADR-001 零服务器与 GitHub 同步策略
tags: [adr, architecture, storage, github]
created: 2026-12-23
status: proposed
---

# ADR-001：零服务器架构与 GitHub 私有仓库同步策略

返回总览：[[00-MOC-项目总览]]

## 背景
软件清单需要在用户的多台 Windows 电脑之间持续双向同步，同时要支持对来源不明的绿色版/安装包进行文件兜底。项目定位为开源、零运营成本，不自建后端服务器和账号体系。

## 决策
1. **认证与云端**：直接使用用户自己的 GitHub 私有仓库作为同步后端。
2. **清单存储结构（防冲突）**：
   - 采用按设备分文件存储（`machines/<machine-id>.json`）+ 公共软件词典（`catalog/apps.json`），避免双机修改同一文件造成 Git Merge Conflict。
   - 同步前自动对本地用户路径进行环境变量脱敏（如 `%USERPROFILE%`）。
3. **文件兜底方案（避开 Git 体积限制）**：
   - 严禁将绿色版压缩包或安装包直接 commit 进 Git 分支或依赖 Git LFS 免费额度。
   - 统一上传至同一私有仓库的 **GitHub Releases Assets**（单文件上限 2GB，按需下载，不污染 Git 历史）。

## 影响与权衡
- **优点**：完全免费、隐私完全归用户自己掌控、自带版本历史、无大文件拖慢 `git pull`。
- **缺点**：强依赖用户拥有 GitHub 账号与稳定网络访问；私有仓库的 Releases API 下载需要携带用户的 GitHub Token（通过本地凭据管理器获取）。
