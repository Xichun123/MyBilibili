package app

import (
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/player"
)

const (
	trayPanelWidth     = 336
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

// trayController 管理系统状态栏图标、左键迷你播控浮层与右键快捷菜单。
// 托盘回调、浮层视图与菜单都在主线程运行；panel 另由 mu 保护，供后台协程刷新浮层时读取。
type trayController struct {
	a    *App
	opts TrayOptions
	tray *mygo.Tray
	// persistentMenu 用于 Linux：AppIndicator 只弹菜单、不回调点击，菜单常驻并在顶部提供「打开迷你播控」。
	persistentMenu bool

	mu        sync.Mutex
	panel     *mygo.Window
	destroyed bool

	// 以下仅主线程读写
	appliedTip string
	menuKey    string
}

// AttachTray 创建系统状态栏图标：左键开关迷你播控浮层，右键弹出快捷菜单（Linux 为常驻菜单）。
// 须在主线程、AttachWindow 之后调用。
func (a *App) AttachTray(opts TrayOptions) error {
	if a.isHeadless {
		return nil
	}
	t := &trayController{a: a, opts: opts, persistentMenu: runtime.GOOS == "linux", appliedTip: "MyBilibili"}
	tr, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "mybilibili-tray",
		Icon:           opts.Icon,
		IconIsTemplate: true,
		ToolTip:        t.appliedTip,
	})
	if err != nil {
		return err
	}
	t.tray = tr
	if t.persistentMenu {
		t.refreshMenu(true)
	} else {
		// 不在 TrayOptions 上固定挂菜单，否则会截走左键点击。
		tr.OnClick(t.TogglePanel)
		tr.OnRightClick(t.popUpMenu)
	}
	a.winMu.Lock()
	a.tray = t
	a.winMu.Unlock()
	t.sync()
	return nil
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
// 必须保持 Popover: false：MyGo 的 NSPopover 在锚定托盘图标时会主动调用
// activateIgnoringOtherApps，导致有主窗口的普通桌面应用在点击菜单栏图标时把后台主窗口一并拉到最前。
// 使用非激活面板配合系统毛玻璃材质与连续圆角阴影，既保留毛玻璃质感与点击外部/Esc 收起，又不会唤起主窗口。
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
	p := mygo.NewFlyout(trayFlyoutOptions(t.tray, ui.View(func(c *ui.Context) {
		a.renderTrayPopover(c, t.openFromPanel, t.quitFromPanel)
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
		// 浮层关闭后折叠态归零，下次打开清爽利落；窗口已销毁，不再有任何帧调度。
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
	if t.tray != nil {
		t.tray.Destroy()
	}
}

// invalidatePanel 让已打开的浮层重绘（可在任意协程调用）。
func (t *trayController) invalidatePanel() {
	if t == nil {
		return
	}
	t.mu.Lock()
	p := t.panel
	t.mu.Unlock()
	if p != nil {
		p.Update(func() {})
	}
}

// sync 在主线程按播放状态刷新托盘悬停提示（Linux 同时刷新常驻菜单）。
func (t *trayController) sync() {
	if t == nil || t.tray == nil {
		return
	}
	t.mu.Lock()
	dead := t.destroyed
	t.mu.Unlock()
	if dead {
		return
	}
	if tip := trayToolTip(t.a.trayPlayer.Snapshot()); tip != t.appliedTip {
		t.appliedTip = tip
		t.tray.SetToolTip(tip)
	}
	if t.persistentMenu {
		t.refreshMenu(false)
	}
}

// refreshMenu 在菜单相关状态变化时重建 Linux 常驻菜单。
func (t *trayController) refreshMenu(force bool) {
	key := t.menuStateKey()
	if !force && key == t.menuKey {
		return
	}
	t.menuKey = key
	t.tray.SetMenu(mygo.NewMenu(t.menuItems()))
}

func (t *trayController) menuStateKey() string {
	a := t.a
	a.dataMu.RLock()
	busy := a.webdavBusy
	a.dataMu.RUnlock()
	upd := a.snapshotUpdate()
	updVer := ""
	if upd.info != nil && upd.info.HasUpdate {
		updVer = upd.info.LatestVersion
	}
	return fmt.Sprint(t.mainVisible(), a.deskCfg.Enabled, a.deskCfg.Locked, a.currentWebDAVConfig().Configured(), busy, upd.checking, upd.readyToRestart, updVer)
}

// popUpMenu 右键：先收起浮层，再按当前状态临时挂上菜单弹出，弹完卸下，保证左键仍开关浮层。
func (t *trayController) popUpMenu() {
	t.ClosePanel()
	t.tray.SetMenu(mygo.NewMenu(t.menuItems()))
	defer t.tray.SetMenu(nil)
	t.tray.PopUpMenu()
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
	if t.persistentMenu && t.tray != nil {
		t.refreshMenu(false)
	}
}

// menuItems 按当前状态构建右键快捷菜单（纯构建，不触碰托盘，便于单测）。
func (t *trayController) menuItems() []*mygo.MenuItem {
	a := t.a
	var items []*mygo.MenuItem
	if t.persistentMenu {
		items = append(items,
			&mygo.MenuItem{ID: "tray-open-panel", Label: "打开迷你播控", Click: func(*mygo.MenuItem, *mygo.Window) { t.OpenPanel() }},
			mygo.Separator(),
		)
	}

	mainLabel := "显示主窗口"
	if t.mainVisible() {
		mainLabel = "隐藏主窗口"
	}
	items = append(items,
		&mygo.MenuItem{ID: "tray-main", Label: mainLabel, Click: func(*mygo.MenuItem, *mygo.Window) { t.toggleMain() }},
		mygo.Separator(),
	)

	if deskSupported {
		items = append(items,
			&mygo.MenuItem{
				ID:      "tray-desk",
				Label:   "桌面悬浮歌词",
				Type:    mygo.MenuItemCheckbox,
				Checked: a.deskCfg.Enabled,
				Click:   func(*mygo.MenuItem, *mygo.Window) { a.SetDeskEnabled(!a.deskCfg.Enabled) },
			},
			&mygo.MenuItem{
				ID:       "tray-desk-lock",
				Label:    "锁定桌面歌词",
				Type:     mygo.MenuItemCheckbox,
				Checked:  a.deskCfg.Locked,
				Disabled: !a.deskCfg.Enabled,
				Click:    func(*mygo.MenuItem, *mygo.Window) { a.SetDeskLocked(!a.deskCfg.Locked) },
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
		// 菜单回调本就在主线程，RunWebDAVSync 内部另起协程做网络同步，不会卡住菜单。
		Click: func(*mygo.MenuItem, *mygo.Window) { a.RunWebDAVSync("sync", false) },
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
		mygo.Separator(),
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
// 视图构建期间不直接销毁自身窗口，延后到主线程下一轮再关浮层、唤出主窗口并跳转。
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
		a.nowPlayingOpen = false
		a.page = PageSettings
		st := a.snapshotUpdate()
		if st.info != nil && st.info.HasUpdate {
			a.openUpdateModal()
		} else {
			a.CheckForUpdates(false)
		}
		a.invalidate()
		return
	}
	snap := a.player.Snapshot()
	if snap.Track == nil || target == trayOpenMain {
		return
	}
	a.nowPlayingOpen = true
	if target == trayOpenMV && snap.VideoMode != player.VideoTheater && snap.VideoMode != player.VideoFullScreen {
		a.setVideoModeWithWindow(player.VideoTheater)
	}
	a.invalidate()
}

func (a *App) resetTrayPanelState() {
	a.traySubPanel = traySubNone
	a.trayScrub = scrubState{}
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
	surface  ui.Color // 浮层底色（毛玻璃下为透明）
	section  ui.Color // 分区柔和表面
	chip     ui.Color // 胶囊底色
	chipHot  ui.Color // 胶囊悬停 / 展开
	divider  ui.Color
	hover    ui.Color
	playFill ui.Color
	playInk  ui.Color
}

func trayStyleFor(dark, vibrancy bool) trayStyle {
	pal := paletteFor(dark)
	st := trayStyle{pal: pal, playFill: pal.Text, playInk: pal.Canvas, hover: pal.Hover}
	switch {
	case vibrancy && dark:
		st.section = colorWhite.Alpha(0.075)
		st.chip = colorWhite.Alpha(0.09)
		st.chipHot = colorWhite.Alpha(0.16)
		st.divider = colorWhite.Alpha(0.10)
	case vibrancy:
		st.section = colorWhite.Alpha(0.55)
		st.chip = ui.RGBA(15, 23, 42, 0.06)
		st.chipHot = ui.RGBA(15, 23, 42, 0.11)
		st.divider = ui.RGBA(15, 23, 42, 0.10)
	case dark:
		st.surface = pal.Card
		st.section = colorWhite.Alpha(0.045)
		st.chip = colorWhite.Alpha(0.07)
		st.chipHot = colorWhite.Alpha(0.13)
		st.divider = pal.Border
	default:
		st.surface = ui.Hex("#FFFFFF")
		st.section = pal.Canvas
		st.chip = ui.RGBA(15, 23, 42, 0.08)
		st.chipHot = ui.RGBA(15, 23, 42, 0.13)
		st.divider = pal.Border
	}
	return st
}

// renderTrayPopover 渲染状态栏迷你播控卡片（宽 336，随内容自适应高度）。
// onOpen 唤出主窗口并跳到指定位置，onQuit 退出应用；两者都会关闭浮层。
func (a *App) renderTrayPopover(c *ui.Context, onOpen func(trayOpenTarget), onQuit func()) {
	vib := c.Vibrancy()
	dark := a.darkMode
	// 毛玻璃材质随系统外观着色，文字须跟随系统深浅以保证对比度；跟随系统主题时同理。
	if vib || a.themePref == "system" {
		dark = c.Theme().Dark
	}
	st := trayStyleFor(dark, vib)
	pal := st.pal
	c.SetTheme(buildUITheme(dark))
	c.Root().Background(ui.Transparent)

	snap := a.trayPlayer.Snapshot()
	if (snap.Playing || snap.Loading || snap.Buffering) && !c.WindowHidden() {
		c.After(250 * time.Millisecond)
	}
	if !c.FocusTakesText() && c.Shortcut(0, ui.KeySpace) && snap.Track != nil {
		a.trayPlayer.TogglePlayPause()
	}

	box := ui.Column(c.Key("tray-root")).Width(trayPanelWidth)
	switch {
	case vib: // macOS 系统弹出层自带材质、圆角与阴影
	case runtime.GOOS == "windows": // 系统负责圆角与描边
		box.Background(st.surface)
	default:
		box.Background(st.surface).Radius(12).Border(1, pal.Border)
	}
	box.Padding(14, 14, 10, 14).Gap(12).Children(func() {
		a.trayHeader(c, st, snap, onOpen)
		a.trayTransport(c, st, snap, onOpen)
		a.trayQuickCard(c, st, snap)
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			ui.Box(c).FillWidth().Height(1).Background(st.divider)
			// 文字按钮自带 8px 内边距，左右外扩让图标与上方内容边缘对齐
			ui.Row(c).AlignSelf(ui.Stretch).MarginX(-8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				if trayTextButton(c.Key("tray-open-main"), st, iconMiniWin, "打开主窗口", "打开主窗口").Clicked() {
					onOpen(trayOpenMain)
				}
				if trayTextButton(c.Key("tray-quit"), st, iconTrayPower, "退出", "退出 MyBilibili").Clicked() {
					onQuit()
				}
			})
		})
	})
}

// trayHeader 正在播放头区：封面 + 歌名/UP 主（点击唤出主窗口）+ 红心。
func (a *App) trayHeader(c *ui.Context, st trayStyle, snap player.Snapshot, onOpen func(trayOpenTarget)) {
	pal := st.pal
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		label := "打开 MyBilibili"
		target := trayOpenMain
		if snap.Track != nil {
			label = "打开正在播放"
			target = trayOpenNowPlaying
		}
		head := ui.ButtonBase(c.Key("tray-head")).Grow(1).MinWidth(0).Padding(3).MarginLeft(-3).Radius(12).
			FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
		bg := ui.Color{}
		if head.Pressed() {
			bg = pal.Press
		} else if head.Hovered() {
			bg = st.hover
		}
		head.Background(head.AnimateColor("tray-head-bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
		head.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
				cover := ui.Box(c.Key("tray-cover")).Size(52, 52).Radius(9).Clip().Shrink(0).Background(st.chip)
				if snap.Track != nil {
					bmp, _ := a.getCover(snap.Track.CoverURL)
					cover.Shadow(0, 2, 8, 0, ui.RGBA(0, 0, 0, 0.14))
					cover.Children(func() { renderFadeCover(c, cover, bmp, 20, pal.TextMuted) })
				} else {
					cover.AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Icon(c, iconMusic).Size(22, 22).TextColor(pal.TextMuted)
					})
				}
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					title, sub := "尚未播放", "从主窗口挑一首歌开始听吧"
					if snap.Track != nil {
						title, sub = snap.Track.DisplayTitle(), snap.Track.Subtitle()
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
					ui.Text(c, title).FontSize(14).FontWeight(700).TextColor(titleColor).SingleLine()
					ui.Text(c, sub).FontSize(12).TextColor(pal.TextMuted).SingleLine()
				})
			})
		})
		if head.Clicked() {
			onOpen(target)
		}

		if snap.Track != nil {
			liked := a.store.IsFavorite(snap.Track.Key())
			icon, color, hLabel := iconHeart, pal.TextSecondary, "喜欢"
			if liked {
				icon, color, hLabel = iconHeartFill, pal.Accent, "取消喜欢"
			}
			if iconButton(c.Key("tray-fav"), icon, 17, color, hLabel).Shrink(0).Clicked() {
				if nowLiked, err := a.store.ToggleFavorite(*snap.Track); err == nil {
					if nowLiked {
						a.showToast("已加入我喜欢的音乐")
					} else {
						a.showToast("已取消喜欢")
					}
				}
			}
		}
	})
}

// trayTransport 进度条 + 时间 + 核心播控行。
func (a *App) trayTransport(c *ui.Context, st trayStyle, snap player.Snapshot, onOpen func(trayOpenTarget)) {
	pal := st.pal
	hasTrack := snap.Track != nil
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		scrubber(
			c.Key("tray-scrub"),
			&a.trayScrub,
			snap.Position,
			snap.Duration,
			snap.Speed,
			snap.Playing,
			pal.Text.Alpha(0.14),
			pal.Text.Alpha(0.86),
			14,
			func(target time.Duration) {
				if hasTrack {
					a.trayPlayer.Seek(target)
				}
			},
		).FillWidth().Disabled(!hasTrack)
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, formatDuration(snap.Position)).FontSize(10.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
			ui.Text(c, formatDuration(snap.Duration)).FontSize(10.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
		})
	})

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Gap(12).Children(func() {
		loopIcon, loopColor := iconRepeat, pal.TextSecondary
		switch snap.LoopMode {
		case player.LoopOne:
			loopIcon, loopColor = iconRepeat1, pal.Accent
		case player.LoopShuffle:
			loopIcon, loopColor = iconShuffle, pal.Accent
		}
		if iconButton(c.Key("tray-loop"), loopIcon, 15, loopColor, "播放模式："+snap.LoopMode.Label()).Clicked() {
			a.trayPlayer.CycleLoopMode()
		}
		if iconButton(c.Key("tray-prev"), iconPrev, 18, pal.Text, "上一首").Disabled(!hasTrack).Clicked() {
			a.trayPlayer.Previous()
		}
		if trayPlayButton(c.Key("tray-play"), st, snap.Playing, hasTrack).Disabled(!hasTrack).Clicked() {
			a.trayPlayer.TogglePlayPause()
		}
		if iconButton(c.Key("tray-next"), iconNext, 18, pal.Text, "下一首").Disabled(!hasTrack).Clicked() {
			a.trayPlayer.Next()
		}
		mvColor := pal.TextSecondary
		if snap.VideoMode != player.VideoOff {
			mvColor = pal.Accent
		}
		if iconButton(c.Key("tray-mv"), iconTrayMV, 16, mvColor, "在主窗口看 MV").Disabled(!hasTrack).Clicked() {
			onOpen(trayOpenMV)
		}
	})
}

// trayQuickCard 音量条 + 快捷胶囊 + 行内展开区（音质 / 接下来播放）。
func (a *App) trayQuickCard(c *ui.Context, st trayStyle, snap player.Snapshot) {
	pal := st.pal
	hasQuality := snap.Track != nil && snap.AudioQuality != ""
	if a.traySubPanel == traySubQuality && !hasQuality {
		a.traySubPanel = traySubNone
	}
	ui.Column(c).FillWidth().Radius(12).Background(st.section).Padding(6, 10, 10, 10).Gap(8).Children(func() {
		// 音量
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
			muteLabel := "静音"
			if snap.Muted {
				muteLabel = "取消静音"
			}
			if iconButton(c.Key("tray-mute"), volumeIcon(snap.Volume, snap.Muted), 15, pal.TextSecondary, muteLabel).MarginLeft(-6).Clicked() {
				a.trayPlayer.ToggleMute()
			}
			a.trayVolumeSlider(c, st, snap)
			vol := snap.Volume
			if snap.Muted {
				vol = 0
			}
			ui.Textf(c, "%d%%", int(vol*100+0.5)).FontSize(11).FontWeight(600).FontFeatures("tnum").
				TextColor(pal.TextMuted).Width(34).TextAlign(ui.End).NoWrap()
		})

		// 快捷胶囊
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if deskSupported {
				if trayChip(c.Key("tray-desk"), st, iconDesk, "桌面歌词", "桌面歌词", a.deskCfg.Enabled, false, nil).Clicked() {
					a.SetDeskEnabled(!a.deskCfg.Enabled)
				}
				lockIcon, lockLabel := iconUnlock, "锁定桌面歌词"
				if a.deskCfg.Locked {
					lockIcon, lockLabel = iconLock, "解锁桌面歌词"
				}
				lock := trayChip(c.Key("tray-desk-lock"), st, lockIcon, "", lockLabel, a.deskCfg.Locked, false, nil)
				if !a.deskCfg.Enabled {
					// 禁用时保留一圈发丝轮廓，避免在浅色卡片上与底色糊成一片
					lock.Border(1, pal.Text.Alpha(0.12))
				}
				if lock.Disabled(!a.deskCfg.Enabled).Clicked() {
					a.SetDeskLocked(!a.deskCfg.Locked)
				}
			}
			ui.Spacer(c)
			if hasQuality {
				open := a.traySubPanel == traySubQuality
				if trayChip(c.Key("tray-quality"), st, nil, snap.AudioQuality, "切换音质", false, open, &open).Clicked() {
					a.toggleTraySubPanel(traySubQuality)
					if a.traySubPanel == traySubQuality && len(snap.AvailableQualities) == 0 {
						a.trayPlayer.EnsureStreamOptions()
					}
				}
			}
			open := a.traySubPanel == traySubQueue
			if trayChip(c.Key("tray-queue"), st, iconQueue, fmt.Sprintf("%d", len(snap.Queue)), "待播队列", false, open, &open).Clicked() {
				a.toggleTraySubPanel(traySubQueue)
			}
		})

		switch a.traySubPanel {
		case traySubQuality:
			ui.Box(c).FillWidth().Height(1).Background(st.divider)
			a.trayQualityList(c, st, snap)
		case traySubQueue:
			ui.Box(c).FillWidth().Height(1).Background(st.divider)
			a.trayQueueList(c, st, snap)
		}
	})
}

func (a *App) toggleTraySubPanel(which int) {
	if a.traySubPanel == which {
		a.traySubPanel = traySubNone
	} else {
		a.traySubPanel = which
	}
}

// trayVolumeSlider 横向自绘音量条：拖拽/点击调节 0..1，滚轮微调，平滑同步主播放器。
func (a *App) trayVolumeSlider(c *ui.Context, st trayStyle, snap player.Snapshot) {
	pal := st.pal
	vol := snap.Volume
	if snap.Muted {
		vol = 0
	}
	const knobPad float32 = 7
	s := ui.SliderBase(c.Key("tray-vol"), &vol, 0, 1).Grow(1).Height(22).Padding(0, knobPad).
		FocusRing(false).Label("音量").Cursor(ui.CursorPointer)
	s.HandleInput(func(ev ui.InputEvent) bool {
		return handleVolumeScroll(ev, vol, func(nv float64) {
			a.trayPlayer.SetVolume(nv)
			_ = a.store.SetVolume(nv)
		})
	})
	hotTarget := float32(0)
	if s.Hovered() || s.Pressed() {
		hotTarget = 1
	}
	hot := s.AnimateTo("tray-vol-hot", hotTarget, ui.Snappy)
	s.Draw(func(p *ui.Painter, r ui.Rect) {
		thick := 4 + 1.5*hot
		x0, x1 := r.X+knobPad, r.X+r.W-knobPad
		span := max(float32(1), x1-x0)
		frac := float32(min(1, max(0, vol)))
		head := x0 + span*frac
		y := r.Y + (r.H-thick)/2
		p.Fill(ui.Rect{X: x0, Y: y, W: span, H: thick}, pal.Text.Alpha(0.14), thick/2)
		if head > x0 {
			p.Fill(ui.Rect{X: x0, Y: y, W: max(thick, head-x0), H: thick}, pal.Text.Alpha(0.82), thick/2)
		}
		k := 10 + 2*hot
		knob := ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}
		p.Shadow(knob, k/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.28))
		p.Fill(knob, colorWhite, k/2)
	})
	if s.Changed() {
		a.trayPlayer.SetVolume(vol)
		_ = a.store.SetVolume(vol)
	}
}

// trayQualityList 行内展开的音质档位列表。
func (a *App) trayQualityList(c *ui.Context, st trayStyle, snap player.Snapshot) {
	pal := st.pal
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 8, 2, 8).Children(func() {
			ui.Text(c, "选择音质").FontSize(12).FontWeight(700).TextColor(pal.Text).NoWrap()
			ui.Text(c, "默认："+audioPrefLabel(snap.PreferredAudioID)).FontSize(10.5).TextColor(pal.TextMuted).NoWrap()
		})
		if snap.OfflinePlaying {
			ui.Box(c).FillWidth().Padding(4, 8).Radius(6).Background(pal.AccentSoft).Children(func() {
				ui.Text(c, "当前正播本地离线文件").FontSize(11).TextColor(pal.Accent).NoWrap()
			})
		}
		if len(snap.AvailableQualities) == 0 {
			msg := "暂无可切换的其他音质"
			if snap.OfflinePlaying {
				msg = "正在获取在线可选音质…"
			}
			ui.Text(c, msg).FontSize(12).TextColor(pal.TextMuted).Padding(6, 8)
			return
		}
		for _, opt := range snap.AvailableQualities {
			active := !snap.OfflinePlaying && snap.AudioQualityID == opt.ID
			row := ui.ButtonBase(c.Key(fmt.Sprintf("tray-q-%d", opt.ID))).FillWidth().Padding(6, 8).Radius(8).
				FocusRing(false).Label(opt.Label).Checked(active).Cursor(ui.CursorPointer)
			bg, fg := ui.Color{}, pal.Text
			switch {
			case active:
				bg, fg = pal.AccentSoft, pal.Accent
			case row.Hovered():
				bg = st.hover
			}
			row.Background(row.AnimateColor("tray-q-bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
			row.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, opt.Label).FontSize(12.5).FontWeight(600).TextColor(fg).NoWrap().Grow(1)
					hint := ""
					if opt.IsFLAC {
						hint = "FLAC"
					} else if opt.Bandwidth > 0 {
						hint = fmt.Sprintf("%d kbps", opt.Bandwidth/1000)
					}
					if hint != "" {
						ui.Text(c, hint).FontSize(10.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
					}
					ui.Box(c).Size(14, 14).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						if active {
							ui.Icon(c, iconCheck).Size(13, 13).TextColor(pal.Accent)
						}
					})
				})
			})
			if row.Clicked() {
				if !active {
					a.trayPlayer.SelectAudioQuality(opt.ID)
				}
				a.traySubPanel = traySubNone
			}
		}
	})
}

// trayQueueList 行内展开的「接下来播放」列表：可见 4 行、超出滚动，点击直接切歌。
func (a *App) trayQueueList(c *ui.Context, st trayStyle, snap player.Snapshot) {
	pal := st.pal
	start := snap.QueueIndex + 1
	if start < 0 {
		start = 0
	}
	upcoming := max(0, len(snap.Queue)-start)
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 8, 2, 8).Children(func() {
			ui.Text(c, "接下来播放").FontSize(12).FontWeight(700).TextColor(pal.Text).NoWrap()
			ui.Textf(c, "共 %d 首", upcoming).FontSize(10.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
		})
		if upcoming == 0 {
			msg := "已经是最后一首了"
			if len(snap.Queue) == 0 {
				msg = "队列还是空的"
			}
			ui.Text(c, msg).FontSize(12).TextColor(pal.TextMuted).Padding(6, 8)
			return
		}
		end := min(len(snap.Queue), start+trayQueueMax)
		list := ui.Scroll(c.Key("tray-queue-scroll")).FillWidth()
		if end-start > trayQueueVisible {
			list.Height(float32(trayQueueVisible * trayQueueRowH)) // 严格整数行，视口底边不出现半截行
		}
		list.Children(func() {
			ui.Column(c).FillWidth().Children(func() {
				for i := start; i < end; i++ {
					tr := snap.Queue[i]
					idx := i
					row := ui.ButtonBase(c.Key(fmt.Sprintf("tray-qi-%d-%s", idx, tr.Key()))).FillWidth().Height(trayQueueRowH).
						Padding(0, 8).Radius(8).AlignItems(ui.Center).
						FocusRing(false).Label(tr.DisplayTitle()).Cursor(ui.CursorPointer)
					bg := ui.Color{}
					if row.Hovered() {
						bg = st.hover
					}
					row.Background(row.AnimateColor("tray-qi-bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
					row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
							bmp, _ := a.getCover(tr.CoverURL)
							thumb := ui.Box(c.Key(fmt.Sprintf("tray-qc-%d", idx))).Size(32, 32).Radius(6).Clip().Shrink(0).Background(st.chip)
							thumb.Children(func() { renderFadeCover(c, thumb, bmp, 12, pal.TextMuted) })
							ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
								ui.Text(c, tr.DisplayTitle()).FontSize(12.5).FontWeight(600).TextColor(pal.Text).SingleLine()
								ui.Text(c, tr.Subtitle()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
							})
							ui.Text(c, formatSeconds(tr.Duration)).FontSize(10.5).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap().Shrink(0)
						})
					})
					if row.Clicked() {
						a.trayPlayer.PlayAt(idx)
					}
				}
			})
		})
	})
}

// trayPlayButton 浮层居中 38×38 圆形主播放/暂停按钮，带按压回弹与图标弹簧形变。
// 空闲（无曲目）时改为柔和的弱化圆钮，避免比两侧禁用的上下首更抢眼。
func trayPlayButton(c *ui.Context, st trayStyle, playing, enabled bool) ui.Element {
	label := "播放"
	if playing {
		label = "暂停"
	}
	fill, ink := st.playFill, st.playInk
	if !enabled {
		fill, ink = st.chipHot, st.pal.TextSecondary
	}
	const box, iconSize float32 = 38, 16
	b := ui.ButtonBase(c).Size(box, box).Radius(box / 2).Background(fill).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	scale := float32(1)
	if b.Pressed() {
		scale = 0.91
	} else if b.Hovered() {
		scale = 1.05
	}
	ps := b.AnimateTo("tray-play-press", scale, ui.Snappy)
	b.Scale(ps, ps)
	to := float32(0)
	if playing {
		to = 1
	}
	v := b.AnimateTo("tray-play-morph", to, ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.25}})
	b.Children(func() {
		ui.Box(c).Size(iconSize, iconSize).Children(func() {
			for _, it := range []struct {
				svg   *ui.SVG
				shown float32
			}{{iconPlay, 1 - v}, {iconPause, v}} {
				if it.shown <= 0.01 {
					continue
				}
				sc := 0.45 + 0.55*it.shown
				ui.Icon(c, it.svg).Absolute().Top(0).Left(0).Size(iconSize, iconSize).TextColor(ink).Scale(sc, sc).Opacity(min(it.shown, 1))
			}
		})
	})
	return b
}

// trayChip 紧凑胶囊开关：可带图标、文字与展开箭头；on 为开启高亮，expanded 非空时显示展开箭头。
func trayChip(c *ui.Context, st trayStyle, icon *ui.SVG, text, label string, on, open bool, expanded *bool) ui.Element {
	pal := st.pal
	b := ui.ButtonBase(c).Height(28).Radius(14).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
		FocusRing(false).Label(label).Tooltip(label).Checked(on || open).Cursor(ui.CursorPointer)
	if text == "" {
		b.Width(28)
	} else {
		b.Padding(0, 10)
	}
	bg, fg := st.chip, pal.TextSecondary
	switch {
	case on:
		bg, fg = pal.AccentSoft, pal.Accent
		if b.Hovered() {
			bg = pal.Accent.Alpha(0.22)
		}
	case open:
		bg, fg = st.chipHot, pal.Text
	case b.Hovered():
		bg, fg = st.chipHot, pal.Text
	}
	scale := float32(1)
	if b.Pressed() {
		scale = 0.95
	}
	s := b.AnimateTo("tray-chip-press", scale, ui.Snappy)
	b.Background(b.AnimateColor("tray-chip-bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).Scale(s, s)
	b.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(14, 14).TextColor(fg)
			}
			if text != "" {
				ui.Text(c, text).FontSize(11.5).FontWeight(600).FontFeatures("tnum").TextColor(fg).NoWrap()
			}
			if expanded != nil {
				chev := iconDown
				if *expanded {
					chev = iconTrayUp
				}
				ui.Icon(c, chev).Size(11, 11).TextColor(fg.Alpha(0.75))
			}
		})
	})
	return b
}

// trayTextButton 底栏轻量文字按钮（图标 + 文字，悬停浮现柔和底色）。
func trayTextButton(c *ui.Context, st trayStyle, icon *ui.SVG, text, label string) ui.Element {
	pal := st.pal
	b := ui.ButtonBase(c).Height(28).Padding(0, 8).Radius(8).AlignItems(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	bg, fg := ui.Color{}, pal.TextSecondary
	if b.Pressed() {
		bg, fg = pal.Press, pal.Text
	} else if b.Hovered() {
		bg, fg = st.hover, pal.Text
	}
	b.Background(b.AnimateColor("tray-tb-bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	b.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Icon(c, icon).Size(14, 14).TextColor(fg)
			ui.Text(c, text).FontSize(12).FontWeight(500).TextColor(fg).NoWrap()
		})
	})
	return b
}
