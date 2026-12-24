---
title: Wails v3 开发规范参考（AI 避坑锚点）
tags: [wails3, go, reference, frontend]
created: 2026-12-23
status: active
---

# Wails v3 开发规范参考（防止混用 v2 语法）

返回总览：[[00-MOC-项目总览]] | 相关决策：[[ADR-003-桌面端技术栈调研与选型]]

## 核心 API 速查（Wails v3.0 Stable）

- **包路径**：`github.com/wailsapp/wails/v3/pkg/application`（不是 `v2/pkg/runtime`！）
- **创建应用**：
  ```go
  app := application.New(application.Options{
      Name:        "AppSync",
      Description: "AI 驱动的跨设备 Windows 软件清单同步工具",
      Services: []application.Service{
          application.NewService(scannerSvc),
          application.NewService(aiSvc),
          application.NewService(syncSvc),
      },
      Assets: application.AssetOptions{
          Handler: application.AssetFileServerFS(assets),
      },
  })
  ```
- **创建主窗口**：`app.Window.NewWithOptions(application.WebviewWindowOptions{ ... })`
- **系统托盘（原生内置）**：
  ```go
  systray := app.SystemTray.New()
  systray.SetIcon(trayIcon)
  systray.SetLabel("AppSync")
  menu := app.NewMenu()
  menu.Add("打开主界面").OnClick(func(ctx *application.Context) { ... })
  menu.Add("立即扫描").OnClick(func(ctx *application.Context) { ... })
  menu.AddSeparator()
  menu.Add("退出").OnClick(func(ctx *application.Context) { app.Quit() })
  systray.SetMenu(menu)
  ```
- **生成 TypeScript 绑定**：`wails3 generate bindings`
- **前端开发**：React + TypeScript + Vite + Tailwind CSS，通过自动生成的绑定直接 `await ScanLocalApps()`。

## 便携工具链约定（保持在项目根目录内）

- 本项目内置可选便携工具链目录：`E:\Ai\软件同步\.toolchain/`（已 `.gitignore` 忽略）：
  - `GOROOT`: `E:\Ai\软件同步\.toolchain\go`
  - `GOPATH`: `E:\Ai\软件同步\.toolchain\gopath`
  - `GOCACHE`: `E:\Ai\软件同步\.toolchain\gocache`
- 激活脚本：`scripts/dev-env.ps1`（不污染系统全局目录，若开发者本机已装全局 Go 也可直接使用）。
