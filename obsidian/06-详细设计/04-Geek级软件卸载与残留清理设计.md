---
title: Geek 级软件卸载与深度残留清理设计
tags: [design, uninstaller, cleanup, safety, windows]
created: 2026-12-23
status: active
---

# Geek 级软件卸载与深度残留清理设计

返回总览：[[00-MOC-项目总览]]

## 1. 为什么做这个功能？
软件清单同步工具天然掌握了本机所有安装版、MSIX 与绿色免安装软件的精准路径与注册表位置。在清单界面直接集成 **Geek Uninstaller 风格的“两步式深度卸载清理”**，既大幅提升单机实用性，又能做到“卸载即从清单移除、多机保持干净”。

## 2. 两步式核心流程（对标 Geek Uninstaller）

### 第一步：标准卸载（按软件形态分流）
1. **标准安装版（Registry）**：调用注册表中的 `UninstallString`（通过 Windows Shell 启动并等待退出，自动兼容需要 UAC 管理员提权的卸载程序，如 Inno Setup / NSIS / MSI `MsiExec`）。
2. **MSIX / Store 应用**：调用 `Remove-AppxPackage` 卸载对应包。
3. **绿色免安装版（Portable）**：无官方卸载器，直接跳过第一步进入残留清单，将绿色软件本体目录 + 关联快捷方式一并列给用户勾选清理。
4. **强制清理模式（Force Removal）**：若原软件卸载器损坏或丢失，允许用户点击「跳过标准卸载，直接扫描残留」强力清理。

### 第二步：深度残留扫描（Geek 的核心灵魂）
标准卸载完成后，自动扫描四类高频残留并计算精确大小：
1. **原安装目录残留**（若卸载后仍残留文件夹，且不是公共根目录）；
2. **用户数据与配置残留**：`%APPDATA%`、`%LOCALAPPDATA%`、`%ProgramData%` 下精准匹配软件名或 `<发布者>\<软件名>` 的目录；
3. **孤立快捷方式**：桌面、开始菜单、任务栏固定栏中指向原安装目录的 `.lnk` 文件；
4. **注册表残留**：
   - 未自动删干净的卸载注册表子项；
   - `HKCU\Software\<软件名>` / `<发布者>\<软件名>` 与 `HKLM\Software\...`；
   - `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` 中指向已删目录的开机自启项。

## 3. 五重安全防误删护栏（核心底线）

1. **受保护路径硬编码黑名单**：绝对禁止扫描或删除系统盘根目录、`C:\Windows`、`C:\Program Files`、`C:\Program Files (x86)`、`%USERPROFILE%`、`%APPDATA%`、`%LOCALAPPDATA%`、`%ProgramData%`，以及用户配置的绿色软件根目录本身（例如禁止删除 `E:\Software` 整体，只允许删其中的单个软件子目录 `E:\Software\某软件`）。
2. **防宽泛词误伤规则**：屏蔽过短（< 3 字符）或通用大厂/系统词（如 `Microsoft`、`Windows`、`Adobe`、`Google`、`App`、`Tools`、`Software`、`Common` 等），避免误扫同厂商其他软件目录。
3. **文件一律移入「Windows 回收站」而非永久粉碎**：通过 Windows Shell `SendToRecycleBin` 删除残留文件/目录，万一误删可 1 秒从回收站恢复！
4. **注册表删除前自动 `.reg` 备份**：删除任何注册表残留前，先用 `reg export` 自动备份到 `.localdata/uninstall-backups/<时间>_<软件名>.reg`，双击即可还原。
5. **清晰勾选与置信度分层**：高置信残留（如原安装目录、卸载项、指向原目录的快捷方式）默认勾选；中等置信度目录（如 AppData 下按名称匹配的目录）显式标出路径和体积供用户复核。

## 4. 隐私隔离原则
`UninstallString`、完整本地路径、原始注册表键路径**只保存在本机内存元数据中**，绝不写入同步到 GitHub 的 `machines/<machineId>.json` 清单文件。
