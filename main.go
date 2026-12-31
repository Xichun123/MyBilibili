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

func handleMainWindowClose(e *mygo.CloseEvent, hide func()) {
	if e == nil || e.Quitting {
		return
	}
	e.PreventDefault()
	if hide != nil {
		hide()
	}
}

type incomingDispatcher struct {
	mu            sync.Mutex
	ready         bool
	pendingLinks  []string
	pendingShares []mygo.IncomingShare
	onShowMain    func()
	onDeepLink    func(string) bool
	onShare       func(mygo.IncomingShare) bool
}

func (d *incomingDispatcher) dispatchURL(rawURL string) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return
	}
	d.mu.Lock()
	if !d.ready {
		d.pendingLinks = append(d.pendingLinks, rawURL)
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	if d.onShowMain != nil {
		d.onShowMain()
	}
	if d.onDeepLink != nil {
		d.onDeepLink(rawURL)
	}
}

func (d *incomingDispatcher) dispatchShare(s mygo.IncomingShare) {
	if strings.TrimSpace(s.URL) == "" && strings.TrimSpace(s.Text) == "" {
		return
	}
	d.mu.Lock()
	if !d.ready {
		d.pendingShares = append(d.pendingShares, s)
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()
	if d.onShowMain != nil {
		d.onShowMain()
	}
	if d.onShare != nil {
		d.onShare(s)
	}
}

func (d *incomingDispatcher) markReadyAndFlush() {
	d.mu.Lock()
	d.ready = true
	links := d.pendingLinks
	d.pendingLinks = nil
	shares := d.pendingShares
	d.pendingShares = nil
	d.mu.Unlock()
	for _, u := range links {
		if d.onDeepLink != nil {
			d.onDeepLink(u)
		}
	}
	for _, s := range shares {
		if d.onShare != nil {
			d.onShare(s)
		}
	}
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
		mygo.Updater.JudgeStart()
	}

	application, err := app.New(app.Options{AppVersion: embeddedAppVersion()})
	if err != nil {
		dlog.Error("app_init_failed", "err", err)
		log.Fatalf("init MyBilibili: %v", err)
	}
	defer application.Close()

	var mainWin *mygo.Window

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

	incoming := &incomingDispatcher{
		onDeepLink: application.HandleDeepLink,
		onShare:    application.HandleIncomingShare,
	}
	if !isMobile {
		incoming.onShowMain = showMainWindow
	}

	mygo.App.OnOpenURL(func(rawURL string) {
		incoming.dispatchURL(rawURL)
	})
	mygo.App.OnOpenShare(func(share mygo.IncomingShare) {
		incoming.dispatchShare(share)
	})
	if !isMobile && !smokeExit {
		if err := mygo.App.RegisterURLScheme("mybilibili"); err != nil {
			dlog.Warn("register_url_scheme_failed", "err", err)
			log.Printf("register url scheme: %v", err)
		}
	}

	mygo.App.OnQuit(func() {
		application.Close()
	})
	if !isMobile {
		mygo.App.OnSecondInstance(func(args []string, _ string) {
			showMainWindow()
			for _, arg := range args {
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(arg)), "mybilibili://") {
					incoming.dispatchURL(arg)
				}
			}
		})
		mygo.App.OnWindowAllClosed(func() {})
	}

	mygo.App.WhenReady(func() {
		if isMobile {
			mainWin = mygo.NewWindow(mygo.WindowOptions{
				Title:   "MyBilibili",
				Content: ui.View(application.View),
			})
			application.AttachWindow(mainWin)
			incoming.markReadyAndFlush()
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
		incoming.markReadyAndFlush()
		if !smokeExit {
			if rolledBack := mygo.Updater.RolledBack(); rolledBack != "" {
				dlog.Warn("update_rolled_back", "version", rolledBack)
				log.Printf("update rolled back from version %s after failed startup", rolledBack)
				application.NotifyUpdateRolledBack(rolledBack)
			}
		}

		// 关闭窗口时隐藏到系统托盘继续听歌，仅在应用退出或系统注销时放行销毁。
		mainWin.OnClose(func(e *mygo.CloseEvent) {
			handleMainWindowClose(e, mainWin.Hide)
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
				mygo.App.Quit()
			},
		}); err != nil {
			dlog.Warn("create_tray_failed", "err", err)
			log.Printf("create tray: %v", err)
		}

		// 方便自动化实机冒烟验证：设置 MYBILI_SMOKE_EXIT=1 时渲染首帧后干净退出。
		if smokeExit {
			mygo.App.Quit()
		}
	})

	if err := mygo.App.Run(); err != nil {
		dlog.Error("app_run_failed", "err", err)
		log.Fatal(err)
	}
	dlog.Info("app_exited")
}
