package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/appsync-project/appsync/internal/config"
	"github.com/appsync-project/appsync/internal/selfupdate"
	"github.com/appsync-project/appsync/internal/service"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/trayicon.png
var trayIconPNG []byte

func main() {
	selfupdate.CleanupOldBinary()

	dataDir := resolveLocalDataDir()
	store, err := config.NewStore(dataDir)
	if err != nil {
		log.Fatalf("初始化本地配置目录失败: %v", err)
	}
	appSvc := service.NewAppService(store)

	startMinimized := false
	for i := 1; i < len(os.Args); i++ {
		if os.Args[i] == "--minimized" {
			startMinimized = true
		}
		if os.Args[i] == "--enroll" && i+1 < len(os.Args) {
			appSvc.SetPendingEnrollPath(os.Args[i+1])
			startMinimized = false
			i++
		}
	}

	app := application.New(application.Options{
		Name:        "AppSync",
		Description: "AI 引擎驱动的跨设备 Windows 软件清单同步工具",
		Services: []application.Service{
			application.NewService(appSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})

	// 无边框透明合成窗口：在 Windows 10 与 Windows 11 上均可呈现真抗锯齿外框圆角，
	// 并与顶部 Apple Continuity 桥接栏合二为一（支持原生拖拽、双击最大化与八方向缩放）。
	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Title:            "AppSync",
		Width:            1160,
		Height:           780,
		MinWidth:         880,
		MinHeight:        600,
		Hidden:           startMinimized,
		Frameless:        true,
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		Windows: application.WindowsWindow{
			DisableFramelessWindowDecorations: true,
		},
		URL: "/",
	})

	var realQuit atomic.Bool
	service.RegisterQuitHandler(appSvc, func() {
		realQuit.Store(true)
		app.Quit()
	})
	mainWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !realQuit.Load() && appSvc.ShouldMinimizeToTray() {
			mainWindow.Hide()
			e.Cancel()
		}
	})

	// 原生系统托盘（使用定制 AppSync 专属高清图标，适配浅/深色任务栏与悬停提示）
	tray := app.SystemTray.New()
	tray.SetIcon(trayIconPNG)
	tray.SetDarkModeIcon(trayIconPNG)
	tray.SetLabel("AppSync")
	tray.SetTooltip("AppSync · 后台同步运行中（点击打开主界面）")
	showMain := func() {
		mainWindow.Show()
		mainWindow.Focus()
	}
	tray.OnClick(showMain)
	tray.OnDoubleClick(showMain)

	trayMenu := app.NewMenu()
	trayMenu.Add("打开 AppSync 主界面").OnClick(func(ctx *application.Context) {
		mainWindow.Show()
		mainWindow.Focus()
	})
	trayMenu.Add("后台立即扫描本机软件").OnClick(func(ctx *application.Context) {
		go func() {
			_, _ = appSvc.ScanLocalApps()
		}()
	})
	trayMenu.AddSeparator()
	trayMenu.Add("退出 AppSync").OnClick(func(ctx *application.Context) {
		realQuit.Store(true)
		app.Quit()
	})
	tray.SetMenu(trayMenu)

	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

// resolveLocalDataDir 将本地数据保存在项目根目录的 .localdata 下（开发模式）或可执行文件同级 data 目录（发布便携模式），不越界污染系统目录
func resolveLocalDataDir() string {
	if wd, err := os.Getwd(); err == nil {
		if filepath.Base(wd) == "src" {
			return filepath.Join(filepath.Dir(wd), ".localdata")
		}
		if _, err := os.Stat(filepath.Join(wd, "src", "go.mod")); err == nil {
			return filepath.Join(wd, ".localdata")
		}
	}
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), "data")
	}
	return ".localdata"
}
