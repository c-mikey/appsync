package main

import (
	"embed"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/appsync-project/appsync/internal/appfile"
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

func runApp() {
	dataDir := resolveLocalDataDir()
	enroll := enrollmentRequest(os.Args)
	releaseLock, ok := acquireSingleInstance(dataDir)
	if !ok {
		if enroll != "" {
			if err := forwardEnrollment(dataDir, enroll); err != nil {
				log.Printf("转交收录失败: %v", err)
			}
		}
		return
	}
	defer releaseLock()
	var windowsOptions application.WindowsOptions
	if runtime.GOOS == "windows" {
		if exe, err := os.Executable(); err == nil {
			windowsOptions.WebviewUserDataPath = updateWebviewPath(exe, dataDir, selfupdate.CurrentVersion)
		}
	}

	store, err := config.NewStore(dataDir)
	if err != nil {
		log.Fatalf("初始化本地配置目录失败: %v", err)
	}
	appSvc := service.NewAppService(store)
	go service.PrepareInitialInventory(appSvc)

	startMinimized := false
	for i := 1; i < len(os.Args); i++ {
		if os.Args[i] == "--minimized" {
			startMinimized = true
		}
	}
	if enroll != "" {
		appSvc.SetPendingEnrollPath(enroll)
		startMinimized = false
	}
	if runtime.GOOS == "windows" {
		go func() {
			ticker := time.NewTicker(1200 * time.Millisecond)
			defer ticker.Stop()
			for range ticker.C {
				if p := takeEnrollment(dataDir); p != "" {
					appSvc.SetPendingEnrollPath(p)
				}
			}
		}()
	}
	app := application.New(application.Options{
		Name:        "AppSync",
		Windows:     windowsOptions,
		Description: "跨设备软件清单管理工具",
		Services: []application.Service{
			application.NewService(appSvc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
	})

	// 跨平台原生无边框透明窗口配置：
	// - Windows：无边框 DirectComposition 透明合成真圆角 + 自定义右上角窗口控制；
	// - macOS：原生隐藏标题栏内嵌交通灯（HiddenInset）+ 系统毛玻璃底板。
	winOpts := application.WebviewWindowOptions{
		Title:            "AppSync",
		Width:            1160,
		Height:           780,
		MinWidth:         880,
		MinHeight:        600,
		Hidden:           startMinimized,
		Frameless:        runtime.GOOS == "windows",
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		Windows: application.WindowsWindow{
			DisableFramelessWindowDecorations: true,
		},
		Mac: application.MacWindow{
			TitleBar:                application.MacTitleBarHiddenInsetUnified,
			Backdrop:                application.MacBackdropTranslucent,
			InvisibleTitleBarHeight: 54,
		},
		URL: "/",
	}
	mainWindow := app.Window.NewWithOptions(winOpts)
	// WebView initialization alone does not prove that the React application
	// mounted. Either signal may arrive first, including a hidden tray launch.
	markRuntime, markUI := startupSignals(func() {
		selfupdate.MarkRestartReady()
		selfupdate.CleanupOldBinary()
	})
	mainWindow.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) { markRuntime() })
	service.RegisterWindowReadyHandler(appSvc, markUI)

	var realQuit atomic.Bool
	// 原生系统托盘（使用定制 AppSync 专属高清图标，适配浅/深色任务栏与悬停提示）
	tray := app.SystemTray.New()
	tray.SetIcon(trayIconPNG)
	tray.SetDarkModeIcon(trayIconPNG)
	tray.SetLabel("AppSync")
	tray.SetTooltip("AppSync · 点击打开主界面")

	service.RegisterQuitHandler(appSvc, func() {
		realQuit.Store(true)
		if runtime.GOOS == "windows" {
			// Use the same orderly teardown as tray exit. The updater already
			// provides a timeout if the native event loop stops responding.
			app.Quit()
			return
		}
		mainWindow.Hide()
		tray.Destroy()
		go func() {
			mainWindow.Close()
			app.Quit()
		}()
		// 无论 WebView2/Wails 事件循环是否阻塞，350ms 后强制结束旧进程，彻底杜绝旧窗口僵死不关
		time.Sleep(350 * time.Millisecond)
		os.Exit(0)
	})
	mainWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !realQuit.Load() && appSvc.ShouldMinimizeToTray() {
			mainWindow.Hide()
			e.Cancel()
		}
	})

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
	trayMenu.Add("刷新本机软件列表").OnClick(func(ctx *application.Context) {
		// Route through the same in-flight scan and reconciliation as the list
		// button, including while the window is hidden in the tray.
		app.Event.Emit("appsync:refresh-inventory")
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

func startupSignals(ready func()) (func(), func()) {
	var runtimeReady, mounted atomic.Bool
	once := sync.OnceFunc(ready)
	return func() {
			runtimeReady.Store(true)
			if mounted.Load() {
				once()
			}
		},
		func() {
			mounted.Store(true)
			if runtimeReady.Load() {
				once()
			}
		}
}

// Legacy launches may still have an outgoing process owning the WebView2
// profile. A validated update handoff waits for it and deliberately keeps
// the previous binary until the new user interface is ready.
func updateWebviewPath(exe, dataDir, version string) string {
	if _, err := os.Lstat(exe + ".old"); !os.IsNotExist(err) && !selfupdate.IsRestartLaunch() {
		return filepath.Join(dataDir, "update-webview", version)
	}
	// New portable installs keep WebView2 state beside the config. Existing
	// users retain their original theme, guide and selected device after an
	// in-place update. Wails ignores WEBVIEW2_USER_DATA_FOLDER on Windows.
	local := filepath.Join(dataDir, "webview")
	if _, err := os.Lstat(local); os.IsNotExist(err) {
		if profile := appfile.LegacyProfile(dataDir); profile != "" {
			return profile
		}
		if roaming := os.Getenv("APPDATA"); filepath.IsAbs(roaming) {
			legacy := filepath.Join(roaming, filepath.Base(exe), "EBWebView")
			if info, err := os.Stat(legacy); err == nil && info.IsDir() {
				return ""
			}
		}
	}
	return local
}

// resolveLocalDataDir 开发模式保存在项目根目录 .localdata；
// Windows 发布便携模式保存在 appsync.exe 同级 data 目录；
// macOS .app 打包模式保存在标准 ~/Library/Application Support/AppSync（避免 .app 只读权限问题）。
func resolveLocalDataDir() string {
	// Packaged builds receive a v-prefixed version from the release scripts.
	// A shortcut's working directory must never switch their device identity.
	if !strings.HasPrefix(selfupdate.CurrentVersion, "v") {
		if wd, err := os.Getwd(); err == nil {
			if filepath.Base(wd) == "src" {
				wd = filepath.Dir(wd)
			}
			if _, err := os.Stat(filepath.Join(wd, "src", "go.mod")); err == nil {
				return filepath.Join(wd, ".localdata")
			}
		}
	}
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "Library", "Application Support", "AppSync")
		}
	}
	if exe, err := os.Executable(); err == nil {
		if !strings.Contains(exe, ".app/Contents/MacOS") {
			return filepath.Join(filepath.Dir(exe), "data")
		}
	}
	return ".localdata"
}
