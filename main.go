package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/app"
)

//go:embed resources/tray_icon.png
var trayIcon []byte

func main() {
	application, err := app.New(app.Options{})
	if err != nil {
		log.Fatalf("init MyBilibili: %v", err)
	}
	defer application.Close()

	var (
		mainWin  *mygo.Window
		quitting bool
	)

	mygo.App.OnBeforeQuit(func(_ *mygo.QuitEvent) {
		quitting = true
		application.Close()
	})

	mygo.App.WhenReady(func() {
		isMobile := runtime.GOOS == "android" || runtime.GOOS == "ios"
		if isMobile {
			mainWin = mygo.NewWindow(mygo.WindowOptions{
				Title:   "MyBilibili",
				Content: ui.View(application.View),
			})
			application.AttachWindow(mainWin)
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

		// 关闭窗口时隐藏到系统托盘继续听歌，仅在用户主动退出应用时结束进程。
		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if quitting {
				return
			}
			e.PreventDefault()
			mainWin.Hide()
		})

		mygo.App.OnActivate(func(_ bool) {
			if mainWin != nil {
				mainWin.Show()
				mainWin.Focus()
			}
		})

		// 注册系统托盘菜单（macOS 菜单栏 / Windows 托盘 / Linux 通知区）
		trayMenu := mygo.NewMenu([]*mygo.MenuItem{
			{
				Label: "显示 MyBilibili",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					if mainWin != nil {
						mainWin.Show()
						mainWin.Focus()
					}
				},
			},
			mygo.Separator(),
			{
				Label: "退出 MyBilibili",
				Click: func(_ *mygo.MenuItem, _ *mygo.Window) {
					quitting = true
					mygo.App.Quit()
				},
			},
		})
		_, _ = mygo.NewTray(mygo.TrayOptions{
			ID:             "mybilibili-tray",
			Icon:           trayIcon,
			IconIsTemplate: true,
			ToolTip:        "MyBilibili",
			Menu:           trayMenu,
		})

		// 方便自动化实机冒烟验证：设置 MYBILI_SMOKE_EXIT=1 时渲染首帧后干净退出。
		if os.Getenv("MYBILI_SMOKE_EXIT") == "1" {
			quitting = true
			mygo.App.Quit()
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
