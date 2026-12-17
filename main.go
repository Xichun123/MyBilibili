package main

import (
	_ "embed"
	"encoding/json"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/app"
	"mybilibili/internal/diag"
)

//go:embed resources/tray_icon.png
var trayIcon []byte

//go:embed mygo.json
var mygoManifest []byte

func embeddedAppVersion() string {
	var cfg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(mygoManifest, &cfg); err == nil {
		return cfg.Version
	}
	return ""
}

func main() {
	isMobile := runtime.GOOS == "android" || runtime.GOOS == "ios"
	smokeExit := os.Getenv("MYBILI_SMOKE_EXIT") == "1"
	if !smokeExit {
		_ = diag.InitFile(diag.DefaultLogPath(), 0)
		defer func() { _ = diag.Close() }()
	}
	dlog := diag.Logger("main")
	dlog.Info("app_starting", "os", runtime.GOOS, "arch", runtime.GOARCH, "mobile", isMobile)

	if !isMobile && !smokeExit {
		if !mygo.App.RequestSingleInstanceLock() {
			dlog.Info("single_instance_exit")
			return
		}
	}

	application, err := app.New(app.Options{AppVersion: embeddedAppVersion()})
	if err != nil {
		dlog.Error("app_init_failed", "err", err)
		log.Fatalf("init MyBilibili: %v", err)
	}
	defer application.Close()

	var (
		mainWin      *mygo.Window
		quitting     bool
		deepLinkMu   sync.Mutex
		windowReady  bool
		pendingLinks []string
	)

	showMainWindow := func() {
		if mainWin == nil {
			return
		}
		if mainWin.IsMinimized() {
			mainWin.Restore()
		}
		mainWin.Show()
		mainWin.Focus()
	}

	dispatchDeepLink := func(rawURL string) {
		rawURL = strings.TrimSpace(rawURL)
		if rawURL == "" {
			return
		}
		deepLinkMu.Lock()
		ready := windowReady
		if !ready {
			pendingLinks = append(pendingLinks, rawURL)
			deepLinkMu.Unlock()
			return
		}
		deepLinkMu.Unlock()
		if !isMobile {
			showMainWindow()
		}
		application.HandleDeepLink(rawURL)
	}

	flushPendingLinks := func() {
		deepLinkMu.Lock()
		windowReady = true
		queued := pendingLinks
		pendingLinks = nil
		deepLinkMu.Unlock()
		for _, u := range queued {
			application.HandleDeepLink(u)
		}
	}

	mygo.App.OnOpenURL(func(rawURL string) {
		dispatchDeepLink(rawURL)
	})
	if !isMobile && !smokeExit {
		if err := mygo.App.RegisterURLScheme("mybilibili"); err != nil {
			dlog.Warn("register_url_scheme_failed", "err", err)
			log.Printf("register url scheme: %v", err)
		}
	}

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting = true
		application.SetQuitting(true)
	})
	mygo.App.OnQuitCanceled(func() {
		quitting = false
		application.SetQuitting(false)
	})
	mygo.App.OnQuit(func() {
		application.Close()
	})
	if !isMobile {
		mygo.App.OnSecondInstance(func(args []string, _ string) {
			showMainWindow()
			for _, arg := range args {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(arg)), "mybilibili://") {
					dispatchDeepLink(arg)
				}
			}
		})
		mygo.App.OnWindowAllClosed(func() {
			if quitting {
				mygo.App.Quit()
			}
		})
	}

	mygo.App.WhenReady(func() {
		if isMobile {
			mainWin = mygo.NewWindow(mygo.WindowOptions{
				Title:   "MyBilibili",
				Content: ui.View(application.View),
			})
			application.AttachWindow(mainWin)
			flushPendingLinks()
			mygo.Power.OnSuspend(func() {
				application.HandleSuspend()
			})
			mygo.Power.OnResume(func() {
				application.HandleResume()
			})
			return
		}

		titleBar := mygo.TitleBarDefault
		if runtime.GOOS == "darwin" {
			titleBar = mygo.TitleBarHiddenInset
		}

		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:         "MyBilibili",
			Width:         1220,
			Height:        780,
			MinWidth:      960,
			MinHeight:     640,
			StateKey:      "main",
			TitleBarStyle: titleBar,
			Content:       ui.View(application.View),
		})
		application.AttachWindow(mainWin)
		flushPendingLinks()

		// 关闭窗口时隐藏到系统托盘继续听歌，仅在用户主动退出应用时结束进程。
		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if quitting {
				return
			}
			e.PreventDefault()
			mainWin.Hide()
		})

		mygo.App.OnActivate(func(_ bool) {
			showMainWindow()
		})

		// 系统状态栏（macOS 菜单栏 / Windows 托盘 / Linux 通知区）：左键迷你播控浮层，右键快捷菜单。
		if err := application.AttachTray(app.TrayOptions{
			Icon: trayIcon,
			MainVisible: func() bool {
				return mainWin != nil && mainWin.IsVisible() && !mainWin.IsMinimized()
			},
			ShowMain: showMainWindow,
			HideMain: func() {
				if mainWin != nil {
					mainWin.Hide()
				}
			},
			Quit: func() {
				quitting = true
				mygo.App.Quit()
			},
		}); err != nil {
			dlog.Warn("create_tray_failed", "err", err)
			log.Printf("create tray: %v", err)
		}

		// 方便自动化实机冒烟验证：设置 MYBILI_SMOKE_EXIT=1 时渲染首帧后干净退出。
		if smokeExit {
			quitting = true
			mygo.App.Quit()
		}
	})

	if err := mygo.App.Run(); err != nil {
		dlog.Error("app_run_failed", "err", err)
		log.Fatal(err)
	}
	dlog.Info("app_exited")
}
