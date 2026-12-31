package app

import (
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/player"
)

const (
	trayPanelWidth     = 356
	trayPanelMaxHeight = 540
	trayQueueRowH      = 40
	trayQueueVisible   = 4
	trayQueueMax       = 50
)

// 迷你播控浮层内部的手风琴展开区（音质选择与待播队列互斥展开）。
const (
	traySubNone = iota
	traySubQuality
	traySubQueue
)

// trayOpenTarget 表示从迷你播控浮层唤出主窗口时要跳到的位置。
type trayOpenTarget int

const (
	trayOpenMain       trayOpenTarget = iota // 仅打开主窗口
	trayOpenNowPlaying                       // 打开主窗口并进入全屏正在播放页
	trayOpenMV                               // 打开主窗口并切到原视频剧场模式
	trayOpenUpdate                           // 打开主窗口并定位到软件更新/弹出更新详情
)

// trayPlayer 是迷你播控浮层用到的播放器能力；运行时即 *player.Controller，无头测试可注入假实现。
type trayPlayer interface {
	Snapshot() player.Snapshot
	TogglePlayPause()
	Previous()
	Next()
	Seek(time.Duration)
	SetVolume(float64)
	ToggleMute()
	CycleLoopMode()
	SetLoopMode(player.LoopMode)
	PlayAt(int)
	EnsureStreamOptions()
	SelectAudioQuality(int)
}

var (
	iconTrayMV    = strokeIcon(`<rect x="2.5" y="4" width="19" height="13" rx="2.5"/><path d="M10.2 8.1v4.8l4-2.4z"/><path d="M8 20.5h8"/>`)
	iconTrayPower = strokeIcon(`<path d="M12 3v8"/><path d="M6.3 6.6a8 8 0 1 0 11.4 0"/>`)
	iconTrayUp    = strokeIcon(`<path d="m6 15 6-6 6 6"/>`)
)

// TrayOptions 由 main 传入：托盘图标与主窗口、退出等只有入口层才持有的动作。
type TrayOptions struct {
	Icon        []byte
	MainVisible func() bool // 主窗口当前是否显示在屏幕上
	ShowMain    func()      // 显示并聚焦主窗口
	HideMain    func()      // 隐藏主窗口（继续后台播放）
	Quit        func()      // 退出应用
}

// trayHandle 抽象 *mygo.Tray 的菜单与回调能力，便于在不同平台策略单测中无头验证。
type trayHandle interface {
	SetAccessibilityLabel(string)
	SetToolTip(string)
	SetMenu(*mygo.Menu)
	PopUpMenu()
	OnClick(func()) func()
	OnRightClick(func()) func()
	OnMenuWillOpen(func()) func()
	Destroy()
}

// trayController 管理系统状态栏图标、左键迷你播控浮层与右键快捷菜单。
type trayController struct {
	a      *App
	opts   TrayOptions
	tray   *mygo.Tray
	handle trayHandle
	// persistentMenu 用于 Linux：GNOME 等面板单击直接弹菜单，菜单顶部常驻「打开迷你播控」。
	persistentMenu bool

	mu        sync.Mutex
	panel     *mygo.Window
	destroyed bool

	// 以下仅主线程读写
	appliedTip string
}

func trayCreateOptions(icon []byte, tooltip string) mygo.TrayOptions {
	return mygo.TrayOptions{
		ID:             "mybilibili-tray",
		Icon:           icon,
		IconIsTemplate: true,
		ToolTip:        tooltip,
	}
}

// AttachTray 创建系统状态栏图标：左键开关迷你播控浮层，右键弹出快捷菜单（Windows/Linux 按 OnMenuWillOpen 懒刷新）。
// 须在主线程、AttachWindow 之后调用。
func (a *App) AttachTray(opts TrayOptions) error {
	if a.isHeadless {
		return nil
	}
	t := &trayController{a: a, opts: opts, appliedTip: "MyBilibili"}
	tr, err := mygo.NewTray(trayCreateOptions(opts.Icon, t.appliedTip))
	if err != nil {
		return err
	}
	t.tray = tr
	t.bindTray(tr, runtime.GOOS)
	a.winMu.Lock()
	a.tray = t
	a.winMu.Unlock()
	t.sync()
	return nil
}

func (t *trayController) bindTray(h trayHandle, goos string) {
	t.handle = h
	t.persistentMenu = goos == "linux"
	h.SetAccessibilityLabel("MyBilibili")
	if goos != "linux" {
		// Linux 刻意不注册 OnClick（保持 ItemIsMenu=true），避免 GNOME AppIndicator 单击弹菜单时等待双击超时；
		// Linux 菜单顶部已常驻「打开迷你播控」入口。
		h.OnClick(t.TogglePanel)
	}
	if goos == "darwin" {
		// macOS 不能在 NSStatusItem 上常驻挂菜单，否则会截走左键点击导致迷你播控无法打开。
		h.SetMenu(nil)
		h.OnRightClick(t.popUpMenu)
		return
	}
	// Windows & Linux 挂载初始菜单，并在 OnMenuWillOpen 时按需重建；
	// 后台状态变化期间不推送 SetMenu，且所有 MenuItem 均保持稳定 ID 以支持 Linux dbusmenu 原位更新。
	h.SetMenu(mygo.NewMenu(t.menuItems()))
	h.OnMenuWillOpen(func() {
		t.ClosePanel()
		h.SetMenu(mygo.NewMenu(t.menuItems()))
	})
}

// TogglePanel 打开或关闭迷你播控浮层。
func (t *trayController) TogglePanel() {
	t.mu.Lock()
	p := t.panel
	t.mu.Unlock()
	if p != nil {
		p.Close()
		return
	}
	t.OpenPanel()
}

// trayFlyoutOptions 构造状态栏迷你播控浮层的窗口配置。
// 必须保持 Popover: false：避免 macOS 点击菜单栏图标时激活应用并将后台主窗口一并拉到最前。
func trayFlyoutOptions(tray *mygo.Tray, content mygo.Content) mygo.FlyoutOptions {
	return mygo.FlyoutOptions{
		Tray:         tray,
		Placement:    mygo.PlacementBottom,
		Gap:          6,
		Width:        trayPanelWidth,
		Height:       300,
		FitContent:   true,
		MinWidth:     trayPanelWidth,
		MaxWidth:     trayPanelWidth,
		MaxHeight:    trayPanelMaxHeight,
		Focusable:    true,
		Shadow:       true,
		Popover:      false,
		Vibrancy:     mygo.VibrancyPopover,
		CornerRadius: 12,
		Content:      content,
	}
}

// OpenPanel 在状态栏图标旁打开迷你播控浮层；已打开时不重复创建。
func (t *trayController) OpenPanel() {
	t.mu.Lock()
	if t.destroyed || t.panel != nil || t.tray == nil {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()

	a := t.a
	a.resetTrayPanelState()
	p := mygo.NewFlyout(trayFlyoutOptions(t.tray, ui.View(func() {
		a.renderTrayPopover(t.openFromPanel, t.quitFromPanel)
	})))
	t.mu.Lock()
	t.panel = p
	t.mu.Unlock()
	p.OnClosed(func() {
		t.mu.Lock()
		if t.panel == p {
			t.panel = nil
		}
		t.mu.Unlock()
		a.resetTrayPanelState()
	})
}

// ClosePanel 关闭已打开的迷你播控浮层。
func (t *trayController) ClosePanel() {
	if t == nil {
		return
	}
	t.mu.Lock()
	p := t.panel
	t.mu.Unlock()
	if p != nil {
		p.Close()
	}
}

// Destroy 在应用退出时销毁浮层与托盘图标；可重复调用。
func (t *trayController) Destroy() {
	if t == nil {
		return
	}
	t.mu.Lock()
	if t.destroyed {
		t.mu.Unlock()
		return
	}
	t.destroyed = true
	p := t.panel
	t.panel = nil
	t.mu.Unlock()
	if p != nil {
		p.Destroy()
	}
	if t.handle != nil {
		t.handle.Destroy()
	}
}

// sync 在主线程按播放状态刷新托盘悬停提示（Windows/Linux 菜单已由 OnMenuWillOpen 懒刷新，此处不重复推送 SetMenu）。
func (t *trayController) sync() {
	if t == nil || t.handle == nil {
		return
	}
	t.mu.Lock()
	dead := t.destroyed
	t.mu.Unlock()
	if dead {
		return
	}
	if tip := t.a.trayToolTipFor(t.a.trayPlayer.Snapshot()); tip != t.appliedTip {
		t.appliedTip = tip
		t.handle.SetToolTip(tip)
	}
}

// popUpMenu macOS 右键：先收起浮层，再按当前状态临时挂上菜单弹出，弹完卸下，保证左键仍开关浮层。
func (t *trayController) popUpMenu() {
	if t.handle == nil {
		return
	}
	t.ClosePanel()
	t.handle.SetMenu(mygo.NewMenu(t.menuItems()))
	defer t.handle.SetMenu(nil)
	t.handle.PopUpMenu()
}

func (t *trayController) mainVisible() bool {
	return t.opts.MainVisible != nil && t.opts.MainVisible()
}

func (t *trayController) toggleMain() {
	if t.mainVisible() {
		if t.opts.HideMain != nil {
			t.opts.HideMain()
		}
	} else if t.opts.ShowMain != nil {
		t.opts.ShowMain()
	}
}

// menuItems 按当前状态构建右键快捷菜单（纯构建，不触碰托盘，便于单测）；
// 所有条目（含分隔线）均带有稳定 ID，便于 Linux dbusmenu 在 OnMenuWillOpen 期间原位更新。
func (t *trayController) menuItems() []*mygo.MenuItem {
	a := t.a
	var items []*mygo.MenuItem
	if t.persistentMenu {
		items = append(items,
			&mygo.MenuItem{ID: "tray-open-panel", Label: "打开迷你播控", Click: func(*mygo.MenuItem, *mygo.Window) { t.OpenPanel() }},
			&mygo.MenuItem{ID: "tray-sep-panel", Type: mygo.MenuItemSeparator},
		)
	}

	mainLabel := "显示主窗口"
	if t.mainVisible() {
		mainLabel = "隐藏主窗口"
	}
	items = append(items,
		&mygo.MenuItem{ID: "tray-main", Label: mainLabel, Click: func(*mygo.MenuItem, *mygo.Window) { t.toggleMain() }},
		&mygo.MenuItem{ID: "tray-sep-main", Type: mygo.MenuItemSeparator},
	)

	if deskSupported {
		cfg := a.deskCfg.Peek()
		items = append(items,
			&mygo.MenuItem{
				ID:      "tray-desk",
				Label:   "桌面悬浮歌词",
				Type:    mygo.MenuItemCheckbox,
				Checked: cfg.Enabled,
				Click:   func(*mygo.MenuItem, *mygo.Window) { a.SetDeskEnabled(!a.deskCfg.Peek().Enabled) },
			},
			&mygo.MenuItem{
				ID:       "tray-desk-lock",
				Label:    "锁定桌面歌词",
				Type:     mygo.MenuItemCheckbox,
				Checked:  cfg.Locked,
				Disabled: !cfg.Enabled,
				Click:    func(*mygo.MenuItem, *mygo.Window) { a.SetDeskLocked(!a.deskCfg.Peek().Locked) },
			},
		)
	}

	a.dataMu.RLock()
	busy := a.webdavBusy
	a.dataMu.RUnlock()
	configured := a.currentWebDAVConfig().Configured()
	syncItem := &mygo.MenuItem{
		ID:       "tray-sync",
		Label:    "立即同步曲库",
		Disabled: !configured || busy,
		Click:    func(*mygo.MenuItem, *mygo.Window) { a.RunWebDAVSync("sync", false) },
	}
	switch {
	case !configured:
		syncItem.Subtitle = "需先在设置中配置 WebDAV"
	case busy:
		syncItem.Label = "正在同步曲库…"
	}
	upd := a.snapshotUpdate()
	updItem := &mygo.MenuItem{
		ID:       "tray-update",
		Label:    "检查更新",
		Disabled: upd.checking,
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if upd.readyToRestart {
				a.RestartToApplyUpdate()
				return
			}
			t.openFromPanel(trayOpenUpdate)
		},
	}
	switch {
	case upd.readyToRestart:
		updItem.Label = "重启以完成更新"
	case upd.checking:
		updItem.Label = "正在检查更新…"
	case upd.info != nil && upd.info.HasUpdate:
		updItem.Label = "发现新版本 " + upd.info.LatestVersion
	}

	items = append(items,
		syncItem,
		updItem,
		&mygo.MenuItem{ID: "tray-sep-quit", Type: mygo.MenuItemSeparator},
		&mygo.MenuItem{ID: "tray-quit", Label: "退出 MyBilibili", Click: func(*mygo.MenuItem, *mygo.Window) {
			t.ClosePanel()
			if t.opts.Quit != nil {
				t.opts.Quit()
			}
		}},
	)
	return items
}

// openFromPanel 处理浮层里的「打开主窗口 / 正在播放 / 看 MV」：
// 延后到主线程下一轮再关浮层、唤出主窗口并跳转。
func (t *trayController) openFromPanel(target trayOpenTarget) {
	go mygo.RunOnMain(func() {
		t.ClosePanel()
		if t.opts.ShowMain != nil {
			t.opts.ShowMain()
		}
		t.a.applyTrayOpenTarget(target)
	})
}

func (t *trayController) quitFromPanel() {
	go mygo.RunOnMain(func() {
		t.ClosePanel()
		if t.opts.Quit != nil {
			t.opts.Quit()
		}
	})
}

// applyTrayOpenTarget 让主窗口跳到浮层指定的位置（主线程）。
func (a *App) applyTrayOpenTarget(target trayOpenTarget) {
	if target == trayOpenUpdate {
		a.nowPlayingOpen.Set(false)
		a.page.Set(PageSettings)
		st := a.snapshotUpdate()
		if st.info != nil && st.info.HasUpdate {
			a.openUpdateModal()
		} else {
			a.CheckForUpdates(false)
		}
		return
	}
	snap := a.player.Snapshot()
	if snap.Track == nil || target == trayOpenMain {
		return
	}
	a.nowPlayingOpen.Set(true)
	if target == trayOpenMV && snap.VideoMode != player.VideoTheater && snap.VideoMode != player.VideoFullScreen {
		a.setVideoModeWithWindow(player.VideoTheater)
	}
}

func (a *App) resetTrayPanelState() {
	a.traySubPanel.Set(traySubNone)
}

func (a *App) trayToolTipFor(snap player.Snapshot) string {
	if snap.Track == nil {
		return "MyBilibili"
	}
	meta := a.resolveTrackDisplayRaw(*snap.Track)
	tip := "MyBilibili — " + meta.Title
	if meta.Artist != "" {
		tip += " · " + meta.Artist
	}
	if !snap.Playing && !snap.Loading && !snap.Buffering {
		tip += "（已暂停）"
	}
	return tip
}

// trayToolTip 返回托盘图标悬停提示：有曲目时显示歌名与 UP 主，空闲时只显示应用名。
func trayToolTip(snap player.Snapshot) string {
	if snap.Track == nil {
		return "MyBilibili"
	}
	tip := "MyBilibili — " + snap.Track.DisplayTitle()
	if snap.Track.Artist != "" {
		tip += " · " + snap.Track.Artist
	}
	if !snap.Playing && !snap.Loading && !snap.Buffering {
		tip += "（已暂停）"
	}
	return tip
}

// trayStyle 是浮层在系统毛玻璃材质或自绘表面上的配色。
type trayStyle struct {
	pal      Palette
	surface  style.Color // 浮层底色（毛玻璃下为透明）
	section  style.Color // 分区柔和表面
	chip     style.Color // 胶囊底色
	chipHot  style.Color // 胶囊悬停 / 展开
	divider  style.Color
	hover    style.Color
	playFill style.Color
	playInk  style.Color
}

func trayStyleFor(dark, vibrancy bool) trayStyle {
	pal := paletteFor(dark)
	st := trayStyle{pal: pal, surface: style.Transparent, playFill: pal.Text, playInk: pal.Canvas, hover: pal.Hover}
	switch {
	case vibrancy && dark:
		st.section = colorWhite.Alpha(0.075)
		st.chip = colorWhite.Alpha(0.09)
		st.chipHot = colorWhite.Alpha(0.16)
		st.divider = colorWhite.Alpha(0.10)
	case vibrancy:
		st.section = colorWhite.Alpha(0.55)
		st.chip = style.RGBA(15, 23, 42, 0.06)
		st.chipHot = style.RGBA(15, 23, 42, 0.11)
		st.divider = style.RGBA(15, 23, 42, 0.10)
	case dark:
		st.surface = pal.Card
		st.section = colorWhite.Alpha(0.045)
		st.chip = colorWhite.Alpha(0.07)
		st.chipHot = colorWhite.Alpha(0.13)
		st.divider = pal.Border
	default:
		st.surface = style.Hex("#FFFFFF")
		st.section = pal.Canvas
		st.chip = style.RGBA(15, 23, 42, 0.08)
		st.chipHot = style.RGBA(15, 23, 42, 0.13)
		st.divider = pal.Border
	}
	return st
}

// renderTrayPopover 渲染状态栏迷你播控卡片（宽 356，随内容自适应高度）。
// onOpen 唤出主窗口并跳到指定位置，onQuit 退出应用；两者都会关闭浮层。
func (a *App) renderTrayPopover(onOpen func(trayOpenTarget), onQuit func()) {
	c := ui.Current()
	a.registerUIContext(c)
	c.Root().Style(style.Background(style.Transparent))

	tick := ui.NewSignal(0)
	var cancelTick func()
	stopTick := func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	ui.OnCleanup(stopTick)
	var scheduleTick func()
	scheduleTick = func() {
		stopTick()
		cancelTick = c.After(250*time.Millisecond, func() {
			cancelTick = nil
			s := a.trayPlayer.Snapshot()
			if !(s.Playing || s.Loading || s.Buffering) || c.WindowHidden().Peek() {
				return
			}
			bumpSig(tick)
			scheduleTick()
		})
	}
	ui.Watch(func() bool {
		_ = a.playerVer.Get()
		if c.WindowHidden().Get() {
			return false
		}
		s := a.trayPlayer.Snapshot()
		return s.Playing || s.Loading || s.Buffering
	}, func(active, _ bool) {
		if active {
			scheduleTick()
		} else {
			stopTick()
		}
	})

	lightTheme := buildUITheme(false)
	darkTheme := buildUITheme(true)

	getStyle := func() (trayStyle, bool) {
		vib := c.Vibrancy().Get()
		var dark bool
		if vib || a.themePref.Get() == "system" {
			dark = c.Theme().Dark
		} else {
			dark = a.darkMode.Get()
		}
		return trayStyleFor(dark, vib), vib
	}

	ui.Effect(func() {
		if c.Vibrancy().Get() || a.themePref.Get() == "system" {
			// 跟随系统外观，避免读取 c.Theme() 后再调用 c.SetTheme() 造成响应式自激循环。
			c.SetThemes(lightTheme, darkTheme)
			return
		}
		if a.darkMode.Get() {
			c.SetTheme(darkTheme)
		} else {
			c.SetTheme(lightTheme)
		}
	})

	ui.Shortcut(0, ui.KeySpace, func() {
		if !c.FocusTakesText() && a.trayPlayer.Snapshot().Track != nil {
			a.trayPlayer.TogglePlayPause()
		}
	})

	box := ui.Column().Key("tray-root").Style(
		style.Width(trayPanelWidth),
		style.Padding(14, 14, 10, 14),
		style.Gap(12),
		style.Dynamic(func() style.Attr {
			st, vib := getStyle()
			switch {
			case vib:
				return style.Of()
			case runtime.GOOS == "windows":
				return style.Background(st.surface)
			default:
				return style.Of(
					style.Background(st.surface),
					style.Radius(12),
					style.BorderWidth(1),
					style.BorderColor(st.pal.Border),
				)
			}
		}),
	)

	box.Children(func() {
		a.trayHeader(getStyle, onOpen)
		a.trayTransport(getStyle, tick, onOpen)
		a.trayQuickCard(getStyle)
		ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			ui.Box().Style(
				style.Width(style.Fill),
				style.Height(1),
				style.Background(func() style.Color { st, _ := getStyle(); return st.divider }),
			)
			ui.Row().Style(style.AlignSelf(style.Stretch), style.Margin(0, -8, 0, -8), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
				trayTextButton(getStyle, iconMiniWin, "打开主窗口", "打开主窗口").Key("tray-open").OnClick(func() {
					onOpen(trayOpenMain)
				})
				trayTextButton(getStyle, iconTrayPower, "退出", "退出 MyBilibili").Key("tray-quit").OnClick(func() {
					onQuit()
				})
			})
		})
	})
}

// trayHeader 正在播放头区：封面 + 歌名/UP 主（点击唤出主窗口）+ 红心。
func (a *App) trayHeader(getStyle func() (trayStyle, bool), onOpen func(trayOpenTarget)) {
	ui.Dynamic(func() {
		_ = a.playerVer.Get()
		_ = a.libraryVer.Get()
		st, _ := getStyle()
		pal := st.pal
		snap := a.trayPlayer.Snapshot()

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			label := "打开 MyBilibili"
			target := trayOpenMain
			if snap.Track != nil {
				label = "打开正在播放"
				target = trayOpenNowPlaying
			}
			head := ui.ButtonBase().Key("tray-head").Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Padding(3),
				style.Margin(0, 0, 0, -3),
				style.Radius(12),
				style.Cursor(style.CursorPointer),
				style.Background(style.Transparent),
				style.Hover(style.Background(st.hover)),
				style.Pressed(style.Background(pal.Press)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
			).FocusRing(false).Label(label).Tooltip(label)
			head.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
					cover := ui.Box().Key("tray-cover").Style(style.Width(52), style.Height(52), 
						style.Radius(9),
						style.Overflow(style.Clip),
						style.NoShrink(true),
						style.Background(st.chip),
					)
					if snap.Track != nil {
						covURL := snap.Track.CoverURL
						cover.Style(style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Color: style.RGBA(0, 0, 0, 0.14)}))
						cover.Children(func() {
							renderFadeCover(func() *ui.Bitmap { return a.coverBitmap(covURL) }, 20, func() style.Color { return pal.TextMuted })
						})
					} else {
						cover.Style(style.Align(style.Center), style.Justify(style.Center)).Children(func() {
							ui.Icon(iconMusic).Style(style.Width(22), style.Height(22), style.TextColor(pal.TextMuted))
						})
					}
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						title, sub := "尚未播放", "从主窗口挑一首歌开始听吧"
						if snap.Track != nil {
							meta := a.trackDisplay(*snap.Track)
							title, sub = meta.Title, meta.Subtitle
							if snap.StatusText != "" {
								sub = snap.StatusText
							} else if sub == "" {
								sub = "哔哩哔哩"
							}
						}
						titleColor := pal.Text
						if snap.Track == nil {
							titleColor = pal.TextSecondary
						}
						ui.Text(title).Style(style.FontSize(14), style.FontWeight(700), style.TextColor(titleColor), style.SingleLine(true))
						ui.Text(sub).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.SingleLine(true))
					})
				})
			})
			head.OnClick(func() {
				onOpen(target)
			})

			if snap.Track != nil {
				tr := *snap.Track
				liked := a.store.IsFavoriteTrack(tr)
				icon, color, hLabel := iconHeart, pal.TextSecondary, "喜欢"
				if liked {
					icon, color, hLabel = iconHeartFill, pal.Accent, "取消喜欢"
				}
				iconButton(icon, 17, color, hLabel).Key("tray-like").Style(style.NoShrink(true)).OnClick(func() {
					a.RequestToggleFavorite(tr)
				})
			}
		})
	})
}

// trayTransport 进度条 + 时间 + 核心播控行。
func (a *App) trayTransport(getStyle func() (trayStyle, bool), tick *ui.Signal[int], onOpen func(trayOpenTarget)) {
	hasTrack := func() bool {
		_ = a.playerVer.Get()
		return a.trayPlayer.Snapshot().Track != nil
	}

	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		scrubber(
			func() time.Duration { _ = a.playerVer.Get(); _ = tick.Get(); return a.trayPlayer.Snapshot().Position },
			func() time.Duration { _ = a.playerVer.Get(); return a.trayPlayer.Snapshot().Duration },
			func() float64 { _ = a.playerVer.Get(); return a.trayPlayer.Snapshot().Speed },
			func() bool { _ = a.playerVer.Get(); return a.trayPlayer.Snapshot().Playing },
			func() style.Color { st, _ := getStyle(); return st.pal.Text.Alpha(0.14) },
			func() style.Color { st, _ := getStyle(); return st.pal.Text.Alpha(0.86) },
			14,
			func(target time.Duration) {
				if a.trayPlayer.Snapshot().Track != nil {
					a.trayPlayer.Seek(target)
				}
			},
		).Key("tray-scrub").Style(style.Width(style.Fill)).Disabled(func() bool { return !hasTrack() })

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Text(func() string {
				_ = a.playerVer.Get()
				_ = tick.Get()
				return formatDuration(a.trayPlayer.Snapshot().Position)
			}).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(func() style.Color { st, _ := getStyle(); return st.pal.TextMuted }), style.NoWrap(true))
			ui.Text(func() string {
				_ = a.playerVer.Get()
				return formatDuration(a.trayPlayer.Snapshot().Duration)
			}).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(func() style.Color { st, _ := getStyle(); return st.pal.TextMuted }), style.NoWrap(true))
		})
	})

	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
		iconButtonDyn(
			func() *ui.SVG {
				_ = a.playerVer.Get()
				switch a.trayPlayer.Snapshot().LoopMode {
				case player.LoopOne:
					return iconRepeat1
				case player.LoopShuffle:
					return iconShuffle
				default:
					return iconRepeat
				}
			},
			15,
			func() style.Color {
				_ = a.playerVer.Get()
				st, _ := getStyle()
				if a.trayPlayer.Snapshot().LoopMode != player.LoopList {
					return st.pal.Accent
				}
				return st.pal.TextSecondary
			},
			func() string {
				_ = a.playerVer.Get()
				return "播放模式：" + a.trayPlayer.Snapshot().LoopMode.Label()
			},
		).Key("tray-loop").OnClick(func() {
			a.trayPlayer.CycleLoopMode()
			_ = a.store.SetLoopMode(int(a.trayPlayer.Snapshot().LoopMode))
		})

		iconButtonDyn(
			func() *ui.SVG { return iconPrev },
			18,
			func() style.Color { st, _ := getStyle(); return st.pal.Text },
			func() string { return "上一首" },
		).Key("tray-prev").Disabled(func() bool { return !hasTrack() }).OnClick(func() {
			a.trayPlayer.Previous()
		})

		trayPlayButton(
			getStyle,
			func() bool { _ = a.playerVer.Get(); return a.trayPlayer.Snapshot().Playing },
			hasTrack,
		).Key("tray-play").Disabled(func() bool { return !hasTrack() }).OnClick(func() {
			a.trayPlayer.TogglePlayPause()
		})

		iconButtonDyn(
			func() *ui.SVG { return iconNext },
			18,
			func() style.Color { st, _ := getStyle(); return st.pal.Text },
			func() string { return "下一首" },
		).Key("tray-next").Disabled(func() bool { return !hasTrack() }).OnClick(func() {
			a.trayPlayer.Next()
		})

		iconButtonDyn(
			func() *ui.SVG { return iconTrayMV },
			16,
			func() style.Color {
				_ = a.playerVer.Get()
				st, _ := getStyle()
				if a.trayPlayer.Snapshot().VideoMode != player.VideoOff {
					return st.pal.Accent
				}
				return st.pal.TextSecondary
			},
			func() string { return "在主窗口看 MV" },
		).Key("tray-mv").Disabled(func() bool { return !hasTrack() }).OnClick(func() {
			onOpen(trayOpenMV)
		})
	})
}

// trayQuickCard 音量条 + 快捷胶囊 + 行内展开区（音质 / 接下来播放）。
func (a *App) trayQuickCard(getStyle func() (trayStyle, bool)) {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Radius(12),
		style.Background(func() style.Color { st, _ := getStyle(); return st.section }),
		style.Padding(6, 10, 10, 10),
		style.Gap(8),
	).Children(func() {
		// 音量行
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(4)).Children(func() {
			iconButtonDyn(
				func() *ui.SVG {
					_ = a.playerVer.Get()
					snap := a.trayPlayer.Snapshot()
					return volumeIcon(snap.Volume, snap.Muted)
				},
				15,
				func() style.Color { st, _ := getStyle(); return st.pal.TextSecondary },
				func() string {
					_ = a.playerVer.Get()
					if a.trayPlayer.Snapshot().Muted {
						return "取消静音"
					}
					return "静音"
				},
			).Key("tray-mute").Style(style.Margin(0, 0, 0, -6)).OnClick(func() {
				a.trayPlayer.ToggleMute()
			})
			a.trayVolumeSlider(getStyle)
			ui.Text(func() string {
				_ = a.playerVer.Get()
				snap := a.trayPlayer.Snapshot()
				vol := snap.Volume
				if snap.Muted {
					vol = 0
				}
				return fmt.Sprintf("%d%%", int(vol*100+0.5))
			}).Style(
				style.FontSize(11),
				style.FontWeight(600),
				style.FontFeatures("tnum"),
				style.TextColor(func() style.Color { st, _ := getStyle(); return st.pal.TextMuted }),
				style.Width(34),
				style.TextAlign(style.End),
				style.NoWrap(true),
			)
		})

		// 快捷胶囊 + 行内展开区
		ui.Dynamic(func() {
			_ = a.playerVer.Get()
			cfg := a.deskCfg.Get()
			subPanel := a.traySubPanel.Get()
			st, _ := getStyle()
			pal := st.pal
			snap := a.trayPlayer.Snapshot()
			hasQuality := snap.Track != nil && snap.AudioQuality != ""
			if subPanel == traySubQuality && !hasQuality {
				subPanel = traySubNone
			}

			rowJustify := style.SpaceBetween
			if !deskSupported {
				rowJustify = style.End
			}
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(rowJustify), style.Gap(6)).Children(func() {
				if deskSupported {
					ui.Row().Style(style.Align(style.Center), style.Gap(5), style.NoShrink(true)).Children(func() {
						trayChip(st, iconDesk, "桌面歌词", "桌面歌词", cfg.Enabled, false, nil, false).Key("tray-desk").OnClick(func() {
							a.SetDeskEnabled(!a.deskCfg.Peek().Enabled)
						})
						lockIcon, lockLabel := iconUnlock, "锁定桌面歌词"
						if cfg.Locked {
							lockIcon, lockLabel = iconLock, "解锁桌面歌词"
						}
						lock := trayChip(st, lockIcon, "", lockLabel, cfg.Locked, false, nil, false).Key("tray-desk-lock")
						if !cfg.Enabled {
							lock.Style(style.BorderWidth(1), style.BorderColor(pal.Text.Alpha(0.12)))
						}
						lock.Disabled(!cfg.Enabled).OnClick(func() {
							a.SetDeskLocked(!a.deskCfg.Peek().Locked)
						})
					})
				}
				ui.Row().Style(style.Align(style.Center), style.Gap(5), style.MinWidth(0)).Children(func() {
					if hasQuality {
						open := subPanel == traySubQuality
						trayChip(st, nil, snap.AudioQuality, "切换音质", false, open, &open, true).Key("tray-quality").Tooltip("切换音质：" + snap.AudioQuality).OnClick(func() {
							a.toggleTraySubPanel(traySubQuality)
							if a.traySubPanel.Peek() == traySubQuality && len(a.trayPlayer.Snapshot().AvailableQualities) == 0 {
								a.trayPlayer.EnsureStreamOptions()
							}
						})
					}
					open := subPanel == traySubQueue
					trayChip(st, iconQueue, fmt.Sprintf("%d", len(snap.Queue)), "待播队列", false, open, &open, false).Key("tray-queue").OnClick(func() {
						a.toggleTraySubPanel(traySubQueue)
					})
				})
			})

			switch subPanel {
			case traySubQuality:
				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(st.divider))
				a.trayQualityList(st, snap)
			case traySubQueue:
				ui.Box().Style(style.Width(style.Fill), style.Height(1), style.Background(st.divider))
				a.trayQueueList(st, snap)
			}
		})
	})
}

func (a *App) toggleTraySubPanel(which int) {
	if a.traySubPanel.Peek() == which {
		a.traySubPanel.Set(traySubNone)
	} else {
		a.traySubPanel.Set(which)
	}
}

// trayVolumeSlider 横向自绘音量条：拖拽/点击调节 0..1，滚轮微调，平滑同步主播放器。
func (a *App) trayVolumeSlider(getStyle func() (trayStyle, bool)) {
	const knobPad float32 = 7
	volSig := ui.NewSignal(0.6)
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)

	hot := ui.AnimateTo(func() float32 {
		if hovered.Get() || pressed.Get() {
			return 1
		}
		return 0
	}, ui.Snappy)

	ui.Watch(func() float64 {
		_ = a.playerVer.Get()
		snap := a.trayPlayer.Snapshot()
		if snap.Muted {
			return 0
		}
		return snap.Volume
	}, func(v, _ float64) {
		volSig.Set(v)
	})

	sl := ui.SliderBase(volSig, 0.0, 1.0).Key("tray-vol").Style(
		style.Grow(1),
		style.Height(22),
		style.Padding(0, knobPad),
		style.Cursor(style.CursorPointer),
	).FocusRing(false).Label("音量")

	sl.OnHover(func(in bool) { hovered.Set(in) })
	sl.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed.Set(true)
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
	})
	sl.OnScroll(func(ev ui.ScrollEvent) bool {
		return handleVolumeScroll(ev, volSig.Peek(), func(nv float64) {
			a.trayPlayer.SetVolume(nv)
			_ = a.store.SetVolume(nv)
		})
	})
	sl.OnChange(func() {
		v := volSig.Peek()
		a.trayPlayer.SetVolume(v)
		_ = a.store.SetVolume(v)
	})

	var curText style.Color
	ui.Effect(func() {
		_ = volSig.Get()
		_ = hot.Get()
		st, _ := getStyle()
		curText = st.pal.Text
		sl.Repaint()
	})

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		h := hot.Peek()
		thick := 4 + 1.5*h
		x0, x1 := r.X+knobPad, r.X+r.W-knobPad
		span := max(float32(1), x1-x0)
		frac := float32(min(1, max(0, volSig.Peek())))
		head := x0 + span*frac
		y := r.Y + (r.H-thick)/2
		p.Fill(ui.Rect{X: x0, Y: y, W: span, H: thick}, curText.Alpha(0.14), thick/2)
		if head > x0 {
			p.Fill(ui.Rect{X: x0, Y: y, W: max(thick, head-x0), H: thick}, curText.Alpha(0.82), thick/2)
		}
		k := 10 + 2*h
		knob := ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}
		p.Shadow(knob, k/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.28))
		p.Fill(knob, colorWhite, k/2)
	})
}

// trayQualityList 行内展开的音质档位列表。
func (a *App) trayQualityList(st trayStyle, snap player.Snapshot) {
	pal := st.pal
	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Padding(0, 8, 2, 8)).Children(func() {
			ui.Text("选择音质").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Text), style.NoWrap(true))
			ui.Text("默认："+audioPrefLabel(snap.PreferredAudioID)).Style(style.FontSize(10.5), style.TextColor(pal.TextMuted), style.NoWrap(true))
		})
		if snap.OfflinePlaying {
			ui.Box().Style(style.Width(style.Fill), style.Padding(4, 8), style.Radius(6), style.Background(pal.AccentSoft)).Children(func() {
				ui.Text("当前正播本地离线文件").Style(style.FontSize(11), style.TextColor(pal.Accent), style.NoWrap(true))
			})
		}
		if len(snap.AvailableQualities) == 0 {
			msg := "暂无可切换的其他音质"
			if snap.OfflinePlaying {
				msg = "正在获取在线可选音质…"
			}
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.Padding(6, 8))
			return
		}
		for _, opt := range snap.AvailableQualities {
			o := opt
			active := !snap.OfflinePlaying && snap.AudioQualityID == o.ID
			bg, fg := style.Transparent, pal.Text
			if active {
				bg, fg = pal.AccentSoft, pal.Accent
			}
			row := ui.ButtonBase().Key(fmt.Sprintf("tray-q-%d", o.ID)).Style(
				style.Width(style.Fill),
				style.Padding(6, 8),
				style.Radius(8),
				style.Cursor(style.CursorPointer),
				style.Background(bg),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
			).FocusRing(false).Label(o.Label).Checked(active)
			if !active {
				row.Style(style.Hover(style.Background(st.hover)))
			}
			row.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text(o.Label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true), style.Grow(1))
					hint := ""
					if o.IsFLAC {
						hint = "FLAC"
					} else if o.Bandwidth > 0 {
						hint = fmt.Sprintf("%d kbps", o.Bandwidth/1000)
					}
					if hint != "" {
						ui.Text(hint).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true))
					}
					ui.Box().Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						if active {
							ui.Icon(iconCheck).Style(style.Width(13), style.Height(13), style.TextColor(pal.Accent))
						}
					})
				})
			})
			row.OnClick(func() {
				if !active {
					a.trayPlayer.SelectAudioQuality(o.ID)
				}
				a.traySubPanel.Set(traySubNone)
			})
		}
	})
}

// trayQueueList 行内展开的「接下来播放」列表：可见 4 行、超出滚动，点击直接切歌。
func (a *App) trayQueueList(st trayStyle, snap player.Snapshot) {
	pal := st.pal
	start := snap.QueueIndex + 1
	if start < 0 {
		start = 0
	}
	upcoming := max(0, len(snap.Queue)-start)
	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Padding(0, 8, 2, 8)).Children(func() {
			ui.Text("接下来播放").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(pal.Text), style.NoWrap(true))
			ui.Textf("共 %d 首", upcoming).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true))
		})
		if upcoming == 0 {
			msg := "已经是最后一首了"
			if len(snap.Queue) == 0 {
				msg = "队列还是空的"
			}
			ui.Text(msg).Style(style.FontSize(12), style.TextColor(pal.TextMuted), style.Padding(6, 8))
			return
		}
		end := min(len(snap.Queue), start+trayQueueMax)
		list := ui.ScrollView().Key("tray-queue-scroll").Style(style.Width(style.Fill))
		if end-start > trayQueueVisible {
			list.Style(style.Height(float32(trayQueueVisible * trayQueueRowH)))
		}
		list.Children(func() {
			ui.Column().Style(style.Width(style.Fill)).Children(func() {
				for i := start; i < end; i++ {
					tr := snap.Queue[i]
					idx := i
					covURL := tr.CoverURL
					row := ui.ButtonBase().Key(fmt.Sprintf("tray-qi-%d-%s", idx, tr.Key())).Style(
						style.Width(style.Fill),
						style.Height(trayQueueRowH),
						style.Padding(0, 8),
						style.Radius(8),
						style.Align(style.Center),
						style.Cursor(style.CursorPointer),
						style.Background(style.Transparent),
						style.Hover(style.Background(st.hover)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
					).FocusRing(false).Label(func() string { return a.trackTitle(tr) })
					row.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
							ui.Box().Key(fmt.Sprintf("tray-qc-%d", idx)).Style(style.Width(32), style.Height(32), 
								style.Radius(6),
								style.Overflow(style.Clip),
								style.NoShrink(true),
								style.Background(st.chip),
							).Children(func() {
								renderFadeCover(func() *ui.Bitmap { return a.coverBitmap(covURL) }, 12, func() style.Color { return pal.TextMuted })
							})
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
								ui.Text(func() string { return a.trackTitle(tr) }).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true))
								ui.Text(func() string { return a.trackSubtitle(tr) }).Style(style.FontSize(11), style.TextColor(pal.TextMuted), style.SingleLine(true))
							})
							ui.Text(formatSeconds(tr.Duration)).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true), style.NoShrink(true))
						})
					})
					row.OnClick(func() {
						a.trayPlayer.PlayAt(idx)
					})
				}
			})
		})
	})
}

// trayPlayButton 浮层居中 38×38 圆形主播放/暂停按钮，带按压回弹与图标弹簧形变。
func trayPlayButton(getStyle func() (trayStyle, bool), playing, enabled func() bool) ui.Element {
	label := func() string {
		if playing() {
			return "暂停"
		}
		return "播放"
	}
	const box, iconSize float32 = 38, 16
	b := ui.ButtonBase().Style(style.Width(box), style.Height(box), 
		style.Radius(box/2),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			st, _ := getStyle()
			if !enabled() {
				return st.chipHot
			}
			return st.playFill
		}),
		style.Hover(style.Scale(1.05)),
		style.Pressed(style.Scale(0.91)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Icon(func() *ui.SVG {
			if playing() {
				return iconPause
			}
			return iconPlay
		}).ContentTransition(ui.ContentTransition{}).Style(style.Width(iconSize), style.Height(iconSize), 
			style.TextColor(func() style.Color {
				st, _ := getStyle()
				if !enabled() {
					return st.pal.TextSecondary
				}
				return st.playInk
			}),
		)
	})
	return b
}

// trayChip 紧凑胶囊开关：可带图标、文字与展开箭头；on 为开启高亮，expanded 非空时显示展开箭头。
// shrinkable 为 true 时允许在超长文案下优先收缩省略自身文字，避免把右侧控件挤出卡片。
func trayChip(st trayStyle, icon *ui.SVG, text, label string, on, open bool, expanded *bool, shrinkable bool) ui.Element {
	pal := st.pal
	b := ui.ButtonBase().Style(
		style.Height(28),
		style.Radius(14),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.95)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label).Checked(on || open)
	if shrinkable {
		b.Style(style.MinWidth(0), style.Overflow(style.Clip))
	} else {
		b.Style(style.NoShrink(true))
	}
	if text == "" {
		b.Style(style.Width(28))
	} else {
		b.Style(style.Padding(0, 8))
	}
	switch {
	case on:
		b.Style(
			style.Background(pal.AccentSoft),
			style.TextColor(pal.Accent),
			style.Hover(style.Background(pal.Accent.Alpha(0.22))),
		)
	case open:
		b.Style(style.Background(st.chipHot), style.TextColor(pal.Text))
	default:
		b.Style(
			style.Background(st.chip),
			style.TextColor(pal.TextSecondary),
			style.Hover(style.Background(st.chipHot), style.TextColor(pal.Text)),
		)
	}
	b.Children(func() {
		row := ui.Row().Style(style.Align(style.Center), style.Gap(4))
		if shrinkable {
			row.Style(style.MinWidth(0), style.MaxWidth(style.Fill))
		}
		row.Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(style.Width(14), style.Height(14), style.NoShrink(true))
			}
			if text != "" {
				t := ui.Text(text).Style(style.FontSize(11.5), style.FontWeight(600), style.FontFeatures("tnum"))
				if shrinkable {
					t.Style(style.SingleLine(true), style.MinWidth(0))
				} else {
					t.Style(style.NoWrap(true))
				}
			}
			if expanded != nil {
				chev := iconDown
				if *expanded {
					chev = iconTrayUp
				}
				ui.Icon(chev).Style(style.Width(11), style.Height(11), style.Opacity(0.75), style.NoShrink(true))
			}
		})
	})
	return b
}

// trayTextButton 底栏轻量文字按钮（图标 + 文字，悬停浮现柔和底色）。
func trayTextButton(getStyle func() (trayStyle, bool), icon *ui.SVG, text, label string) ui.Element {
	b := ui.ButtonBase().Style(
		style.Height(28),
		style.Padding(0, 8),
		style.Radius(8),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(style.Transparent),
		style.Dynamic(func() style.Attr {
			st, _ := getStyle()
			return style.Of(
				style.TextColor(st.pal.TextSecondary),
				style.Hover(style.Background(st.hover), style.TextColor(st.pal.Text)),
				style.Pressed(style.Background(st.pal.Press), style.TextColor(st.pal.Text)),
			)
		}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Icon(icon).Style(style.Width(14), style.Height(14))
			ui.Text(text).Style(style.FontSize(12), style.FontWeight(500), style.NoWrap(true))
		})
	})
	return b
}
