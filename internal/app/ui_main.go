package app

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

type shellKind int

const (
	shellDesktopMain shellKind = iota
	shellDesktopNP
	shellMobileMain
	shellMobileNP
)

const (
	mobileExitConfirmToast  = "再按一次返回退出到桌面"
	mobileExitConfirmWindow = 2 * time.Second
)

type playTickState struct {
	tick     int
	interval time.Duration
}

type desktopDeletePlState struct {
	open *ui.Signal[bool]
	id   *ui.Signal[string]
}

// View 构建 MySpotify 风格的 MyGo 1.0 保留式响应式界面。
func (a *App) View() {
	c := ui.Current()
	a.registerUIContext(c)

	// 跟随系统深浅色切换
	if !a.isHeadless {
		offTheme := mygo.Theme.OnUpdated(func() {
			a.postMain(func() {
				if a.themePref.Peek() == "system" {
					a.darkMode.Set(mygo.Theme.IsDark())
				}
			})
		})
		ui.OnCleanup(offTheme)
	}
	ui.Watch(a.themePref.Get, func(pref, _ string) {
		switch pref {
		case "light":
			a.darkMode.Set(false)
		case "dark":
			a.darkMode.Set(true)
		default:
			if !a.isHeadless {
				a.darkMode.Set(mygo.Theme.IsDark())
			}
		}
	})

	// 在主 UI 线程同步原生视频实例与音画时钟：
	// - 纯音频模式下仅随 playerVer 轻量检查，零额外 playTick 订阅开销；
	// - 开启原视频期间同时响应 playTick（100ms 起播对齐 / 250ms 稳态防漂移，兼容桌面与 Android）
	//   及桌面端 ui.VideoPlayer 的 Ready/Buffering/Err 信号，确保首帧到达即刻揭幕。
	videoInst := ui.NewSignal[player.VideoInstance](nil)
	deletePlConfirm := &desktopDeletePlState{
		open: ui.NewSignal(false),
		id:   ui.NewSignal(""),
	}
	type videoSyncKey struct {
		playerVer int
		playTick  int
		ready     bool
		buffering bool
		hasErr    bool
	}
	ui.Watch(func() videoSyncKey {
		pv := a.playerVer.Get()
		snap := a.player.Snapshot()
		vp := videoInst.Get()
		key := videoSyncKey{playerVer: pv}
		if snap.VideoMode != player.VideoOff || vp != nil {
			key.playTick = a.playTick.Get()
		}
		if vp != nil {
			key.ready = vp.Ready()
			key.buffering = vp.Buffering()
			key.hasErr = vp.Err() != nil
		}
		return key
	}, func(_, _ videoSyncKey) {
		vp := a.player.SyncVideoOnMainThread()
		videoInst.Set(vp)
	})

	// 切入剧场/全屏视频模式时自动展开正在播放页
	ui.Watch(func() player.VideoMode {
		a.playerVer.Get()
		return a.player.Snapshot().VideoMode
	}, func(mode, _ player.VideoMode) {
		if mode == player.VideoTheater || mode == player.VideoFullScreen {
			a.nowPlayingOpen.Set(true)
		}
	})

	// 播放/缓冲期间定时推进进度条与歌词高亮；窗口隐藏时自动停止
	ui.Watch(func() playTickState {
		a.playerVer.Get()
		tick := a.playTick.Get()
		if c.WindowHidden().Get() {
			return playTickState{}
		}
		snap := a.player.Snapshot()
		if !snap.Playing && !snap.Loading && !snap.Buffering {
			return playTickState{}
		}
		interval := 250 * time.Millisecond
		if snap.VideoMode != player.VideoOff && (snap.Buffering || !snap.VideoReady || videoInst.Get() == nil) {
			interval = 100 * time.Millisecond
		}
		return playTickState{tick: tick, interval: interval}
	}, func(st, _ playTickState) {
		if st.interval > 0 {
			cancel := c.After(st.interval, func() {
				bumpSig(a.playTick)
			})
			ui.OnCleanup(cancel)
		}
	})

	// Toast 自动消失：短提示 2.8 秒，一起听或较长提示 3.8 秒，便于用户看清内容
	ui.Watch(a.toastSeq.Get, func(seq, _ int) {
		msg := a.toastMsg.Peek()
		if seq > 0 && msg != "" {
			dur := 2800 * time.Millisecond
			if a.toastKind.Peek() == toastKindRoom || utf8.RuneCountInString(msg) > 14 {
				dur = 3800 * time.Millisecond
			}
			cancel := c.After(dur, func() {
				if a.toastSeq.Peek() == seq {
					a.toastMsg.Set("")
				}
			})
			ui.OnCleanup(cancel)
		}
	})

	// 移动端首页二次返回确认窗口：2 秒后自动解除防误触状态
	ui.Watch(a.mobileExitSeq.Get, func(seq, _ int) {
		if seq > 0 && a.mobileExitArmed.Peek() {
			cancel := c.After(mobileExitConfirmWindow, func() {
				if a.mobileExitSeq.Peek() == seq {
					a.mobileExitArmed.Set(false)
				}
			})
			ui.OnCleanup(cancel)
		}
	})

	// 离开移动端首页或打开播放页/抽屉/弹窗时自动解除二次退出确认态
	ui.Watch(func() bool {
		return a.page.Get() == PageDiscover && !a.nowPlayingOpen.Get() && !a.hasMobileSheetOpen() && !a.updateModalOpen.Get()
	}, func(onHome, _ bool) {
		if !onHome && a.mobileExitArmed.Peek() {
			a.mobileExitArmed.Set(false)
		}
	})

	isMobile := func() bool { return isMobileLayout(c) }

	// 响应式根背景色与窗口主题同步
	rootBg := ui.NewMemo(func() style.Color {
		dark := a.darkMode.Get()
		if !isMobile() {
			return paletteFor(dark).Canvas
		}
		if a.hasMobileSheetOpen() {
			// Vaul 抽屉展开时底页微缩显露深黑景深底色，状态栏与底层同步切为纯黑以彻底消除浅色顶栏割裂
			return style.Hex("#050508")
		}
		if a.nowPlayingOpen.Get() {
			a.playerVer.Get()
			a.coverVer.Get()
			snap := a.player.Snapshot()
			if snap.VideoMode == player.VideoFullScreen {
				return style.Hex("#050608")
			}
			return a.mobileNowPlayingTopBg(snap)
		}
		return mobilePaletteFor(dark).Canvas
	})

	ui.Effect(func() {
		dark := a.darkMode.Get()
		mobile := isMobile()
		uiTheme := buildUITheme(dark)
		if mobile {
			a.syncMobileSystemBars()
			uiTheme.Background = rootBg.Get()
		}
		c.SetTheme(uiTheme)
	})

	// 同步评论面板可见性标记（用于决定是否在切歌时自动刷新评论）
	ui.Effect(func() {
		mobile := isMobile()
		visible := (!mobile && a.nowPlayingOpen.Get() && a.nowPlayingTab.Get() == 1) ||
			(mobile && a.commentSheetOpen.Get())
		a.dataMu.Lock()
		a.commentVisible = visible
		a.dataMu.Unlock()
	})

	a.registerShortcuts(c, deletePlConfirm)

	shell := ui.NewMemo(func() shellKind {
		mobile := isMobile()
		np := a.nowPlayingOpen.Get()
		switch {
		case mobile && np:
			return shellMobileNP
		case mobile:
			return shellMobileMain
		case np:
			return shellDesktopNP
		default:
			return shellDesktopMain
		}
	})

	ui.Box().Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.Background(func() style.Color {
			// 移动端已由 uiTheme.Background = rootBg 负责整屏底色填充，
			// 避免额外叠加一层全屏着色器绘制造成移动端 GPU 填充率浪费。
			if isMobile() {
				return style.Transparent
			}
			return rootBg.Get()
		}),
	).Children(func() {
		ui.DynamicOn(shell.Get, func(sk shellKind) {
			switch sk {
			case shellMobileMain:
				a.renderMobileShell()
			case shellMobileNP:
				a.renderMobileNowPlaying(videoInst.Get)
			case shellDesktopNP:
				a.renderNowPlaying(videoInst.Get)
			default:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
					ui.Row().Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
						a.renderSidebar()
						ui.Box().Style(style.Width(1), style.Height(style.Fill), style.NoShrink(true), style.Background(func() style.Color {
							return a.palette().Border
						}))
						ui.Box().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
							a.renderMainContent(deletePlConfirm)
						})
					})
					a.renderPlayerBar()
				})
				a.renderQueueDrawer()
			}
		})

		// 桌面端全部弹窗通过原生 DialogBase Overlay 渲染（自带焦点锁定、Escape 栈、背景点击关闭与 Enter/Exit 退场动效）
		ui.Show(func() bool { return !isMobile() }, func() {
			a.renderLoginModal()
			a.renderLyricSearchModal()
			a.renderAddToPlaylistModal()
			a.renderDesktopDedupModal()
			a.renderRenamePlaylistModal()
			a.renderDesktopDeletePlaylistModal(deletePlConfirm)
			a.renderDesktopEditTrackMetaModal()
			a.renderDesktopImportSwapModal()
			a.renderDesktopRoomModal()
			a.renderDesktopUpdateModal()
		})

		// 移动端保持原生底部手势抽屉体验
		ui.Show(isMobile, func() {
			ui.Show(a.commentSheetOpen, a.renderMobileCommentsSheet)
			ui.Show(a.loginModalOpen, a.renderMobileLoginSheet)
			ui.Show(a.lyricModalOpen, a.renderMobileLyricSearchSheet)
			ui.Show(func() bool {
				return a.addToPlModalOpen.Get() && a.addToPlTrack.Get() != nil
			}, a.renderMobileAddToPlaylistSheet)
			ui.Show(func() bool {
				return a.dedupModalOpen.Get() && a.dedupPending.Get() != nil
			}, a.renderMobileDedupSheet)
			ui.Show(a.mobileLoopSheetOpen, a.renderMobileLoopModeSheet)
			ui.Show(a.mobileNewPlSheetOpen, a.renderMobileNewPlaylistSheet)
			ui.Show(a.renamePlModalOpen, a.renderMobileRenamePlaylistSheet)
			ui.Show(a.editTrackModalOpen, a.renderMobileEditTrackMetaSheet)
			ui.Show(a.importSwapModalOpen, a.renderMobileImportSwapSheet)
			ui.Show(a.roomModalOpen, a.renderMobileRoomSheet)
			// 更新提示与桌面端一致采用原生 DialogBase 居中弹窗，自行管理挂载与退场动效
			a.renderMobileUpdateModal()
		})

		ui.Show(func() bool {
			return a.toastMsg.Get() != ""
		}, a.renderToast)
	})
}

func (a *App) registerShortcuts(c *ui.Context, deletePlConfirm *desktopDeletePlState) {
	// MyGo 全局快捷键内置 leavesToText 自动避让机制：任意 TextInput / TextArea 聚焦时，
	// 字母、数字、空格与标点键（Space / M / L / [ / ]）会自动放行给输入法与文本录入；
	// 回调内再以 c.FocusTakesText() 兜底，确保所有输入框（含直达栏与弹窗表单）均不会被误拦截。
	ui.Shortcut(0, ui.KeySpace, func() {
		if c.FocusTakesText() {
			return
		}
		if a.player.Snapshot().Track != nil {
			a.player.TogglePlayPause()
		}
	})
	ui.Shortcut(0, ui.KeyBracketLeft, func() {
		if c.FocusTakesText() {
			return
		}
		if a.player.Snapshot().Track != nil {
			a.AdjustLyricOffset(-0.5)
		}
	})
	ui.Shortcut(0, ui.KeyBracketRight, func() {
		if c.FocusTakesText() {
			return
		}
		if a.player.Snapshot().Track != nil {
			a.AdjustLyricOffset(0.5)
		}
	})
	ui.Shortcut(0, ui.KeyM, func() {
		if c.FocusTakesText() {
			return
		}
		if a.player.Snapshot().Track != nil {
			a.toggleVideoMode()
		}
	})
	ui.Shortcut(0, ui.KeyL, func() {
		if c.FocusTakesText() {
			return
		}
		snap := a.player.Snapshot()
		if snap.Track != nil && (snap.VideoMode == player.VideoTheater || snap.VideoMode == player.VideoFullScreen) {
			next := !a.mvLyricsVisible.Peek()
			a.SetMVLyricsVisible(next)
			if next {
				a.showToast("已显示 MV 叠加歌词")
			} else {
				a.showToast("已隐藏 MV 叠加歌词")
			}
		}
	})

	handleEscape := func() {
		if c.FocusTakesText() {
			return
		}
		a.handleEscapeOrBack(c, deletePlConfirm)
	}
	// 仅在存在可退出的弹层/播放页/二级页/非首页标签时挂载 Escape/Back 快捷键：
	// 当移动端位于首页（发现）且无任何覆盖层时自动卸载，使 MyGo 通知 Android SetBackAvailable(false)，
	// 让系统返回手势/返回键正常退出到桌面（同时保留后台音频播放与 Android 13+ 预测性返回动画）。
	ui.Show(func() bool {
		return a.canHandleEscapeOrBack(c, deletePlConfirm)
	}, func() {
		ui.Shortcut(0, ui.KeyEscape, handleEscape)
		ui.Shortcut(0, ui.KeyBack, handleEscape)
	})
}

func (a *App) canHandleEscapeOrBack(c *ui.Context, deletePlConfirm *desktopDeletePlState) bool {
	if (deletePlConfirm != nil && deletePlConfirm.open.Get()) ||
		a.loginModalOpen.Get() ||
		a.roomModalOpen.Get() ||
		a.dedupModalOpen.Get() ||
		a.mobileLoopSheetOpen.Get() ||
		a.barLoopMenuOpen.Get() ||
		a.npLoopMenuOpen.Get() ||
		a.mobileNewPlSheetOpen.Get() ||
		a.renamePlModalOpen.Get() ||
		a.editTrackModalOpen.Get() ||
		a.importSwapModalOpen.Get() ||
		a.updateModalOpen.Get() ||
		a.lyricModalOpen.Get() ||
		a.commentSheetOpen.Get() ||
		a.addToPlModalOpen.Get() ||
		a.audioQualityOpen.Get() ||
		a.npQualityOpen.Get() ||
		a.queueDrawerOpen.Get() ||
		a.nowPlayingOpen.Get() {
		return true
	}
	a.playerVer.Get()
	snap := a.player.Snapshot()
	if snap.VideoMode == player.VideoFullScreen || snap.VideoMode == player.VideoTheater {
		return true
	}
	page := a.page.Get()
	if page == PageVideoDetail || page == PageImport {
		return true
	}
	if isMobileLayout(c) {
		if page == PageSettings && a.mobileSettingsSub.Get() != "" {
			return true
		}
		if page != PageDiscover {
			return true
		}
		// 移动端首页首次返回先拦截并提示“再按一次返回退出到桌面”；
		// 进入 2 秒确认窗口后卸载快捷键，使 MyGo 通知系统 SetBackAvailable(false)，第二次返回直接退出到桌面。
		return !a.mobileExitArmed.Get()
	}
	return false
}

func (a *App) handleEscapeOrBack(c *ui.Context, deletePlConfirm *desktopDeletePlState) {
	if deletePlConfirm != nil && deletePlConfirm.open.Peek() {
		deletePlConfirm.open.Set(false)
		deletePlConfirm.id.Set("")
		return
	}
	if a.loginModalOpen.Peek() {
		a.CloseLoginModal()
		return
	}
	if a.roomModalOpen.Peek() {
		a.CloseRoomModal()
		return
	}
	if a.dedupModalOpen.Peek() {
		a.CancelDedupCollect()
		return
	}
	if a.mobileLoopSheetOpen.Peek() {
		a.mobileLoopSheetOpen.Set(false)
		return
	}
	if a.barLoopMenuOpen.Peek() {
		a.barLoopMenuOpen.Set(false)
		return
	}
	if a.npLoopMenuOpen.Peek() {
		a.npLoopMenuOpen.Set(false)
		return
	}
	if a.mobileNewPlSheetOpen.Peek() {
		a.mobileNewPlSheetOpen.Set(false)
		return
	}
	if a.renamePlModalOpen.Peek() {
		a.closeRenamePlaylist()
		return
	}
	if a.editTrackModalOpen.Peek() {
		a.CloseEditTrackMeta()
		return
	}
	if a.importSwapModalOpen.Peek() {
		a.CloseImportSwapModal()
		return
	}
	if a.updateModalOpen.Peek() {
		a.closeUpdateModal()
		return
	}
	if a.lyricModalOpen.Peek() {
		a.lyricModalOpen.Set(false)
		a.lyricModalNetEaseOnly.Set(false)
		return
	}
	if a.commentSheetOpen.Peek() {
		if a.commentMobileFloorID.Peek() != "" {
			a.commentMobileFloorID.Set("")
		} else {
			a.commentSheetOpen.Set(false)
		}
		return
	}
	if a.addToPlModalOpen.Peek() {
		a.addToPlModalOpen.Set(false)
		return
	}
	if a.audioQualityOpen.Peek() || a.npQualityOpen.Peek() {
		a.audioQualityOpen.Set(false)
		a.npQualityOpen.Set(false)
		return
	}
	if a.queueDrawerOpen.Peek() {
		a.queueDrawerOpen.Set(false)
		return
	}
	snap := a.player.Snapshot()
	if snap.VideoMode == player.VideoFullScreen {
		if peekMobileLayout(c) {
			a.setVideoModeWithWindow(player.VideoCover)
		} else {
			a.setVideoModeWithWindow(player.VideoTheater)
		}
		return
	}
	if snap.VideoMode == player.VideoTheater {
		a.setVideoModeWithWindow(player.VideoCover)
		return
	}
	if a.nowPlayingOpen.Peek() {
		if snap.VideoMode != player.VideoOff {
			a.setVideoModeWithWindow(player.VideoOff)
			return
		}
		if peekMobileLayout(c) && a.mobileNPLyrics.Peek() {
			a.mobileNPLyrics.Set(false)
			return
		}
		a.nowPlayingOpen.Set(false)
		return
	}
	if a.page.Peek() == PageVideoDetail {
		if a.prevPage != "" && a.prevPage != PageVideoDetail {
			a.page.Set(a.prevPage)
		} else {
			a.page.Set(PageDiscover)
		}
		return
	}
	if a.page.Peek() == PageImport {
		a.CloseImportPage()
		return
	}
	if peekMobileLayout(c) && a.page.Peek() == PageSettings && a.mobileSettingsSub.Peek() != "" {
		a.mobileSettingsSub.Set("")
		return
	}
	if peekMobileLayout(c) && a.page.Peek() != PageDiscover {
		a.page.Set(PageDiscover)
		return
	}
	if peekMobileLayout(c) && a.page.Peek() == PageDiscover {
		a.mobileExitArmed.Set(true)
		bumpSig(a.mobileExitSeq)
		a.showToast(mobileExitConfirmToast)
		return
	}
}

func (a *App) toggleVideoMode() {
	snap := a.player.Snapshot()
	if snap.VideoMode == player.VideoOff {
		a.nowPlayingOpen.Set(true)
		a.mvControlsVisible.Set(true)
		a.setVideoModeWithWindow(player.VideoTheater)
	} else {
		a.setVideoModeWithWindow(player.VideoOff)
	}
}

func (a *App) setVideoModeWithWindow(mode player.VideoMode) {
	a.winMu.RLock()
	w := a.win
	a.winMu.RUnlock()
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		if mode == player.VideoFullScreen {
			mygo.SystemBars.SetHidden(true)
			mygo.SetOrientations(mygo.OrientationLandscape)
		} else {
			mygo.SystemBars.SetHidden(false)
			mygo.SetOrientations(mygo.OrientationPortrait)
		}
	} else if w != nil {
		if mode == player.VideoFullScreen {
			w.SetFullScreen(true)
		} else if w.IsFullScreen() {
			w.SetFullScreen(false)
		}
	}
	if mode != player.VideoOff {
		a.nowPlayingOpen.Set(true)
		a.mvControlsVisible.Set(true)
	}
	a.player.SetVideoMode(mode)
}

func (a *App) renderSidebar() {
	c := ui.Current()

	ui.Column().Style(
		style.Width(232),
		style.Height(style.Fill),
		style.Background(func() style.Color { return a.palette().Sidebar }),
	).Children(func() {
		// 顶部标题栏拖拽区（避让 macOS hidden-inset 红黄绿交通灯）
		ui.Row().Style(
			style.Width(style.Fill),
			style.Dynamic(func() style.Attr {
				tb := c.TitleBar().Get()
				leftPad := max(float32(16), tb.Left+10)
				h := max(float32(42), max(tb.Height, tb.Bottom))
				return style.Of(
					style.Height(h),
					style.Padding(0, 16, 0, leftPad),
				)
			}),
			style.NoShrink(true),
			style.Align(style.Center),
		).DragWindow().Children(func() {
			ui.Text("MyBilibili").Style(
				style.FontSize(16),
				style.FontWeight(800),
				style.LetterSpacing(-0.2),
				style.TextColor(func() style.Color { return a.palette().Text }),
			)
		})

		ui.ScrollView().Style(
			style.Grow(1),
			style.Basis(0),
			style.MinHeight(0),
			style.Width(style.Fill),
			style.Padding(10, 10, 10, 10),
		).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				a.navItem(PageDiscover, iconHome, "发现音乐", nil)
				a.navItem(PageSearch, iconSearch, "搜索", nil)

				ui.Text("音乐库").Style(
					style.FontSize(11),
					style.FontWeight(700),
					style.TextColor(func() style.Color { return a.palette().TextMuted }),
					style.Padding(14, 10, 4, 10),
				)
				a.navItem(PageFavorites, iconHeart, "我喜欢的音乐", func() int {
					a.libraryVer.Get()
					return len(a.store.Favorites())
				})
				a.navItem(PageBiliFolders, iconFolder, "B 站收藏与合集", nil)
				a.navItem(PageDownloads, iconDownload, "离线下载", func() int {
					a.cacheVer.Get()
					if a.cacheMgr == nil {
						return 0
					}
					return len(a.cacheMgr.ListPinned())
				})
				a.navItem(PageHistory, iconHistory, "最近播放", nil)
				a.navItem(PageSettings, iconSettings, "外观与设置", nil)

				// 我的歌单
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(16, 6, 6, 10)).Children(func() {
					ui.Text("我的歌单").Style(
						style.FontSize(11),
						style.FontWeight(700),
						style.TextColor(func() style.Color { return a.palette().TextMuted }),
					)
					impBtn := ui.ButtonBase().Key("sidebar-import-pl").FocusRing(false).Label("导入歌单").Tooltip("导入其他平台歌单").Style(
						style.Padding(3, 8),
						style.Radius(999),
						style.HitSlop(4),
						style.Cursor(style.CursorPointer),
						style.Dynamic(func() style.Attr {
							pal := a.palette()
							active := a.page.Get() == PageImport || a.importProgressBadgeText() != ""
							if active {
								return style.Of(
									style.Background(pal.AccentSoft),
									style.TextColor(pal.Accent),
								)
							}
							return style.Of(
								style.Background(style.Transparent),
								style.TextColor(pal.TextSecondary),
								style.Hover(style.Background(pal.Hover), style.TextColor(pal.Text)),
							)
						}),
					)
					impBtn.Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
							ui.Icon(iconImport).Style(style.Width(12), style.Height(12))
							ui.Text(func() string {
								if prog := a.importProgressBadgeText(); prog != "" {
									return "导入 " + prog
								}
								return "导入"
							}).Style(style.FontSize(11), style.FontWeight(600), style.FontFeatures("tnum"), style.NoWrap(true))
						})
					})
					impBtn.OnClick(func() {
						a.OpenImportPage()
					})
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Padding(0, 4, 6, 4), style.Align(style.Center)).Children(func() {
					inp := ui.TextInput(a.newPlaylistName).Placeholder("新建歌单…").OnSubmit(func() {
						a.createPlaylistFromInput()
					})
					inp.Key("new-pl-input").Style(style.Grow(1))
					iconButtonDyn(
						func() *ui.SVG { return iconPlus },
						14,
						func() style.Color { return a.palette().TextSecondary },
						func() string { return "创建歌单" },
					).Key("new-pl-btn").OnClick(func() {
						a.createPlaylistFromInput()
					})
				})

				type sidebarPlSummary struct {
					id    string
					name  string
					count int
				}
				ui.DynamicOnFunc(func() []sidebarPlSummary {
					a.libraryVer.Get()
					pls := a.store.Playlists()
					if len(pls) == 0 {
						return nil
					}
					out := make([]sidebarPlSummary, len(pls))
					for i, pl := range pls {
						out[i] = sidebarPlSummary{id: pl.ID, name: pl.Name, count: len(pl.Tracks)}
					}
					return out
				}, func(_ []sidebarPlSummary) {
					for _, pl := range a.store.Playlists() {
						a.renderSidebarPlaylistItem(pl)
					}
				}, slices.Equal)
			})
		})

		// 底部贴边账号栏（顶部分隔线 + 真实圆形头像 + 单行昵称 + 右侧上下箭头，点击展开账号菜单或登录弹窗）
		ui.Column().Style(style.Width(style.Fill), style.NoShrink(true)).Children(func() {
			ui.Box().Style(
				style.Width(style.Fill),
				style.Height(1),
				style.Background(func() style.Color { return a.palette().Border }),
			)
			card := ui.ButtonBase().Key("sidebar-account").FocusRing(false).Label("B 站账号").Style(
				style.Width(style.Fill),
				style.Padding(11, 14),
				style.Cursor(style.CursorPointer),
				style.Dynamic(func() style.Attr {
					pal := a.palette()
					bg := style.Transparent
					if a.accountMenuOpen.Get() {
						bg = pal.Hover
					}
					return style.Of(
						style.Background(bg),
						style.Hover(style.Background(pal.Hover)),
					)
				}),
			)
			card.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Width(28), style.Height(28),
						style.Radius(14),
						style.Overflow(style.Clip),
						style.Background(func() style.Color { return a.palette().Hover }),
						style.Align(style.Center),
						style.Justify(style.Center),
					).Children(func() {
						ui.Dynamic(func() {
							a.accountVer.Get()
							a.coverVer.Get()
							a.dataMu.RLock()
							user := a.user
							a.dataMu.RUnlock()
							var avatarBmp *ui.Bitmap
							if user != nil && user.Avatar != "" {
								avatarBmp, _ = a.getCover(user.Avatar)
							}
							if avatarBmp != nil {
								ui.Image(avatarBmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
							} else {
								ui.Icon(iconUser).Style(style.Width(14), style.Height(14), style.TextColor(func() style.Color { return a.palette().TextSecondary }))
							}
						})
					})
					ui.Text(func() string {
						a.accountVer.Get()
						a.dataMu.RLock()
						user := a.user
						a.dataMu.RUnlock()
						if user != nil {
							return user.Name
						}
						return "登录 B 站"
					}).Style(
						style.FontSize(13.5),
						style.SingleLine(true),
						style.Grow(1),
						style.Dynamic(func() style.Attr {
							a.accountVer.Get()
							pal := a.palette()
							a.dataMu.RLock()
							loggedIn := a.user != nil
							a.dataMu.RUnlock()
							if loggedIn {
								return style.Of(style.FontWeight(600), style.TextColor(pal.Text))
							}
							return style.Of(style.FontWeight(500), style.TextColor(pal.TextSecondary))
						}),
					)
					ui.Icon(iconChevronsUpDown).Style(style.Width(14), style.Height(14), style.TextColor(func() style.Color { return a.palette().TextMuted }))
				})
			})
			card.OnClick(func() {
				a.dataMu.RLock()
				loggedIn := a.user != nil
				a.dataMu.RUnlock()
				if loggedIn {
					a.accountMenuOpen.Set(!a.accountMenuOpen.Peek())
				} else {
					a.accountMenuOpen.Set(false)
					a.OpenLoginModal()
				}
			})

			ui.PopoverBase(card, a.accountMenuOpen, func(panel ui.Element) {
				panel.Key("sidebar-account-pop").Label("账号操作菜单").Style(
					style.Width(212),
					style.Padding(8),
					style.Radius(14),
					style.Gap(4),
					style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: -4, Color: style.RGBA(0, 0, 0, 0.24)}),
					style.Dynamic(func() style.Attr {
						pal := a.palette()
						panelBg := style.Hex("#1F212B")
						panelEdge := style.RGBA(255, 255, 255, 0.12)
						if !pal.Dark {
							panelBg = style.Hex("#FFFFFF")
							panelEdge = style.RGBA(15, 23, 42, 0.08)
						}
						return style.Of(
							style.Background(panelBg),
							style.BorderWidth(0.5),
							style.BorderColor(panelEdge),
						)
					}),
				)

				ui.Column().Style(style.Width(style.Fill), style.Padding(4, 8, 6, 8), style.Gap(2)).Children(func() {
					ui.Text(func() string {
						a.accountVer.Get()
						a.dataMu.RLock()
						defer a.dataMu.RUnlock()
						if a.user != nil {
							return a.user.Name
						}
						return ""
					}).Style(
						style.FontSize(13),
						style.FontWeight(700),
						style.TextColor(func() style.Color { return a.palette().Text }),
						style.SingleLine(true),
					)
					ui.Text(func() string {
						a.accountVer.Get()
						a.dataMu.RLock()
						defer a.dataMu.RUnlock()
						if a.user != nil && a.user.VIPLabel != "" {
							return a.user.VIPLabel
						}
						return "已登录 B 站"
					}).Style(
						style.FontSize(11),
						style.TextColor(func() style.Color { return a.palette().TextMuted }),
						style.SingleLine(true),
					)
				})
				ui.Box().Style(
					style.Width(style.Fill),
					style.Height(1),
					style.Background(func() style.Color { return a.palette().Border }),
				)

				menuBtn := func(key, title string, danger bool, onClick func()) {
					b := ui.ButtonBase().Key(key).FocusRing(false).Label(title).Style(
						style.Width(style.Fill),
						style.Padding(7, 8),
						style.Radius(7),
						style.Cursor(style.CursorPointer),
						style.Dynamic(func() style.Attr {
							pal := a.palette()
							return style.Of(
								style.Background(style.Transparent),
								style.Hover(style.Background(pal.Hover)),
							)
						}),
					)
					b.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
							ui.Text(title).Style(
								style.FontSize(12.5),
								style.FontWeight(500),
								style.TextColor(func() style.Color {
									pal := a.palette()
									if danger {
										return pal.Accent
									}
									return pal.Text
								}),
								style.SingleLine(true),
							)
						})
					})
					b.OnClick(onClick)
				}

				menuBtn("acc-folders", "我的 B 站收藏与合集", false, func() {
					a.accountMenuOpen.Set(false)
					a.page.Set(PageBiliFolders)
				})
				menuBtn("acc-refresh", "刷新账号与收藏", false, func() {
					a.accountMenuOpen.Set(false)
					go a.RefreshAccount()
					a.showToast("正在刷新 B 站账号与收藏夹…")
				})
				menuBtn("acc-logout", "退出登录", true, func() {
					a.accountMenuOpen.Set(false)
					a.Logout()
				})
			}, ui.Placement{Side: ui.SideTop, Align: style.Start, Offset: 8, SwallowOutside: true})
		})
	})
}

func (a *App) navItem(target PageID, icon *ui.SVG, label string, getCount func() int) {
	isActive := func() bool { return a.page.Get() == target }
	item := ui.ButtonBase().Key("nav-"+string(target)).FocusRing(false).Label(label).Style(
		style.Width(style.Fill),
		style.Padding(8, 10),
		style.Radius(9),
		style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			pal := a.palette()
			if isActive() {
				return style.Of(
					style.Background(pal.AccentSoft),
					style.TextColor(pal.Accent),
				)
			}
			return style.Of(
				style.Background(style.Transparent),
				style.TextColor(pal.TextSecondary),
				style.Hover(style.Background(pal.Hover), style.TextColor(pal.Text)),
			)
		}),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 130 * time.Millisecond}}),
	)
	item.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Icon(icon).Style(style.Width(16), style.Height(16))
			ui.Text(label).Style(
				style.FontSize(13.5),
				style.FontWeight(func() style.Weight {
					if isActive() {
						return 700
					}
					return 500
				}),
				style.SingleLine(true),
				style.Grow(1),
			)
			if getCount != nil {
				ui.Show(func() bool { return getCount() > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("%d", getCount())
					}).Style(
						style.FontSize(11),
						style.FontFeatures("tnum"),
						style.TextColor(func() style.Color { return a.palette().TextMuted }),
					)
				})
			} else if target == PageSettings {
				ui.Show(func() bool {
					a.updateVer.Get()
					return a.hasVisibleUpdateBadge()
				}, func() {
					ui.Box().Style(style.Width(7), style.Height(7),
						style.Radius(3.5),
						style.Background(func() style.Color { return a.palette().Accent }),
					)
				})
			}
		})
	})
	item.OnClick(func() {
		a.page.Set(target)
		if target == PageBiliFolders && a.bili.Session().LoggedIn() {
			a.dataMu.RLock()
			needLoad := a.user == nil
			a.dataMu.RUnlock()
			if needLoad {
				go a.RefreshAccount()
			}
		}
	})
}

// renderSidebarPlaylistItem 渲染左侧栏单个歌单行：整行点击进入歌单页，右侧预留固定槽位放置重命名按钮。
// 重命名按钮与整行按钮同为外层 Group 容器的子节点（Absolute 兄弟层且排在其后），点击命中只落在重命名按钮上，
// 不会冒泡触发整行跳转；平时完全透明，悬停该行、键盘聚焦或当前选中时才柔和显现。
func (a *App) renderSidebarPlaylistItem(pl library.Playlist) {
	const editSlot = float32(24)
	isActive := func() bool {
		return a.page.Get() == PagePlaylist && a.selectedPlaylist.Get() == pl.ID
	}

	ui.Box().Key("pl-item-" + pl.ID).Group().Style(style.Width(style.Fill)).Children(func() {
		row := ui.ButtonBase().Key("pl-nav-"+pl.ID).FocusRing(false).Label(pl.Name).Style(
			style.Width(style.Fill),
			style.Padding(8, 10+editSlot+2, 8, 10),
			style.Radius(8),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				pal := a.palette()
				if isActive() {
					return style.Of(
						style.Background(pal.AccentSoft),
						style.TextColor(pal.Accent),
					)
				}
				return style.Of(
					style.Background(style.Transparent),
					style.TextColor(pal.TextSecondary),
					style.GroupHover(style.Background(pal.Hover)),
				)
			}),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
		)
		row.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(9)).Children(func() {
				ui.Icon(iconPlaylist).Style(style.Width(15), style.Height(15))
				ui.Text(pl.Name).Style(style.FontSize(13), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Textf("%d", len(pl.Tracks)).Style(
					style.FontSize(11),
					style.FontFeatures("tnum"),
					style.TextColor(func() style.Color { return a.palette().TextMuted }),
					style.NoWrap(true),
				)
			})
		})
		row.OnClick(func() {
			a.selectedPlaylist.Set(pl.ID)
			a.page.Set(PagePlaylist)
		})
		row.ContextMenu(func(m *ui.Menu) {
			a.buildSidebarPlaylistContextMenu(m, pl)
		})

		ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Right(5), style.Justify(style.Center)).PassThrough(true).Children(func() {
			edit := ui.ButtonBase().Key("pl-rename-"+pl.ID).Style(style.Width(editSlot), style.Height(editSlot)).
				FocusRing(false).Label("重命名歌单："+pl.Name).Tooltip("重命名").
				Style(
					style.Radius(6),
					style.HitSlop(4),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Dynamic(func() style.Attr {
						pal := a.palette()
						act := isActive()
						baseOp := float32(0)
						hoverFg := pal.Text
						hoverBg := pal.Hover
						if act {
							baseOp = 1
							hoverFg = pal.Accent
							hoverBg = pal.Accent.Alpha(0.12)
						}
						return style.Of(
							style.Opacity(baseOp),
							style.Background(style.Transparent),
							style.TextColor(pal.TextMuted),
							style.GroupHover(style.Opacity(1)),
							style.FocusWithin(style.Opacity(1)),
							style.Hover(style.Opacity(1), style.TextColor(hoverFg), style.Background(hoverBg)),
						)
					}),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
				)
			edit.Children(func() {
				ui.Icon(iconEdit).Style(style.Width(13), style.Height(13))
			})
			edit.OnClick(func() {
				a.openRenamePlaylist(pl)
			})
		})
	})
}

func (a *App) createPlaylistFromInput() {
	name := strings.TrimSpace(a.newPlaylistName.Peek())
	if name == "" {
		return
	}
	pl, err := a.store.CreatePlaylist(name, nil)
	if err != nil {
		a.showToast(err.Error())
		return
	}
	a.newPlaylistName.Set("")
	a.selectedPlaylist.Set(pl.ID)
	a.page.Set(PagePlaylist)
	bumpSig(a.libraryVer)
	a.showToast("已创建歌单：" + pl.Name)
}

// renderPlayerBar 悬浮底部播放条：
// 左侧封面+歌名+红心，中间矢量图标播控+丝滑自绘进度条，右侧 MV/桌面歌词/歌词页/音质/竖直音量弹窗/队列。
func (a *App) renderPlayerBar() {
	ui.Column().Style(
		style.Width(style.Fill),
		style.Height(88),
		style.NoShrink(true),
		style.Dynamic(func() style.Attr {
			pal := a.palette()
			if !pal.Dark {
				return style.Of(
					style.Background(pal.PlayerBar),
					style.Shadow(style.BoxShadow{X: 0, Y: -2, Blur: 14, Spread: 0, Color: style.RGBA(15, 23, 42, 0.045)}),
				)
			}
			return style.Background(pal.PlayerBar)
		}),
	).Children(func() {
		c := ui.Current()
		narrowBar := ui.NewMemo(func() bool {
			w := c.Size().Get().Width
			return w > 0 && w < 1020
		})
		ui.Box().Style(
			style.Width(style.Fill),
			style.Height(1),
			style.Background(func() style.Color { return a.palette().Border }),
		)
		ui.Row().Style(
			style.Grow(1),
			style.Width(style.Fill),
			style.Padding(func() style.Edges {
				if narrowBar.Get() {
					return style.Edges{Top: 4, Right: 12, Bottom: 6, Left: 12}
				}
				return style.Edges{Top: 4, Right: 20, Bottom: 6, Left: 20}
			}),
			style.Align(style.Center),
			style.Gap(func() float32 {
				if narrowBar.Get() {
					return 10
				}
				return 16
			}),
		).Children(func() {
			// 左区：封面（点击展开全屏正在播放页）+ 曲目信息 + 红心
			ui.Row().Style(
				style.Width(func() float32 {
					if narrowBar.Get() {
						return 184
					}
					return 252
				}),
				style.Align(style.Center),
				style.Gap(func() float32 {
					if narrowBar.Get() {
						return 8
					}
					return 12
				}),
			).Children(func() {
				trackKey := ui.NewMemo(func() string {
					a.playerVer.Get()
					if tr := a.player.Snapshot().Track; tr != nil {
						return tr.Key()
					}
					return ""
				})
				ui.DynamicOn(trackKey.Get, func(string) {
					snap := a.player.Snapshot()
					if snap.Track == nil {
						ui.Box().Style(style.Width(52), style.Height(52),
							style.Radius(8),
							style.Background(func() style.Color { return a.palette().Card }),
							style.Align(style.Center),
							style.Justify(style.Center),
						).Children(func() {
							ui.Text("♪").Style(style.FontSize(20), style.TextColor(func() style.Color { return a.palette().TextMuted }))
						})
						ui.Column().Style(style.Grow(1), style.Gap(2)).Children(func() {
							ui.Text("尚未播放").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(func() style.Color { return a.palette().TextSecondary }))
							ui.Text("从发现或搜索点歌开始").Style(style.FontSize(11.5), style.TextColor(func() style.Color { return a.palette().TextMuted }))
						})
						return
					}

					tr := *snap.Track
					coverBtn := ui.ButtonBase().Key("bar-cover-"+tr.Key()).Style(style.Width(52), style.Height(52)).
						FocusRing(false).Label("展开正在播放").Tooltip("打开全屏播放与歌词").
						Style(
							style.Radius(9),
							style.Overflow(style.Clip),
							style.Background(func() style.Color { return a.palette().SurfaceRaised }),
							style.Shadow(style.BoxShadow{X: 0, Y: 3, Blur: 10, Spread: 0, Color: style.RGBA(0, 0, 0, 0.16)}),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Scale(1.04)),
							style.Pressed(style.Scale(0.94)),
							ui.Animate(&ui.Transition{Animation: ui.Snappy}),
						)
					coverBtn.Children(func() {
						renderFadeCover(
							func() *ui.Bitmap { return a.coverBitmap(tr.CoverURL) },
							20,
							func() style.Color { return a.palette().Accent },
						)
					})
					coverBtn.OnClick(func() {
						a.nowPlayingOpen.Set(true)
					})

					info := ui.ButtonBase().Key("bar-info").Style(style.Grow(1), style.MinWidth(0), style.Cursor(style.CursorPointer)).FocusRing(false).
						Label(func() string { return a.trackTitle(tr) }).
						Tooltip(func() string { return a.trackTooltip(tr) })
					info.Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
							ui.Text(func() string { return a.trackTitle(tr) }).Style(
								style.FontSize(13.5),
								style.FontWeight(700),
								style.TextColor(func() style.Color { return a.palette().Text }),
								style.SingleLine(true),
							)
							ui.Text(func() string {
								a.playerVer.Get()
								if st := a.player.Snapshot().StatusText; st != "" {
									return st
								}
								return a.trackSubtitle(tr)
							}).Style(
								style.FontSize(11.5),
								style.TextColor(func() style.Color { return a.palette().TextMuted }),
								style.SingleLine(true),
							)
						})
					})
					info.OnClick(func() {
						a.nowPlayingOpen.Set(true)
					})

					iconButtonDyn(
						func() *ui.SVG {
							a.libraryVer.Get()
							if a.store.IsFavoriteTrack(tr) {
								return iconHeartFill
							}
							return iconHeart
						},
						16,
						func() style.Color {
							a.libraryVer.Get()
							pal := a.palette()
							if a.store.IsFavoriteTrack(tr) {
								return pal.Accent
							}
							return pal.TextMuted
						},
						func() string {
							a.libraryVer.Get()
							if a.store.IsFavoriteTrack(tr) {
								return "取消喜欢"
							}
							return "喜欢"
						},
					).Key("bar-like").OnClick(func() {
						a.RequestToggleFavorite(tr)
					})
				})
			})

			// 中区：居中矢量播控（单按钮下拉三态播放模式 + 上一首/播放/下一首）+ 自绘丝滑进度条
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
				ui.Row().Style(
					style.Align(style.Center),
					style.Gap(func() float32 {
						if narrowBar.Get() {
							return 6
						}
						return 10
					}),
				).Children(func() {
					a.renderLoopModeButton(false)
					iconButtonDyn(
						func() *ui.SVG { return iconPrev },
						18,
						func() style.Color { return a.palette().Text },
						func() string { return "上一首" },
					).Key("bar-prev").OnClick(func() {
						a.player.Previous()
					})
					playButton(
						func() bool {
							a.playerVer.Get()
							return a.player.Snapshot().Playing
						},
						22,
						func() style.Color { return a.palette().Text },
					).Key("bar-play").OnClick(func() {
						a.player.TogglePlayPause()
					})
					iconButtonDyn(
						func() *ui.SVG { return iconNext },
						18,
						func() style.Color { return a.palette().Text },
						func() string { return "下一首" },
					).Key("bar-next").OnClick(func() {
						a.player.Next()
					})
					// 对称隐形占位（宽窗时保证主播放按钮相对进度条严格居中，窄窗时让出水平空间防右侧按钮裁切）
					ui.Show(func() bool { return !narrowBar.Get() }, func() {
						ui.Box().Style(style.Width(42), style.Height(30))
					})
				})

				ui.Row().Style(
					style.Width(style.Fill),
					style.MaxWidth(540),
					style.Align(style.Center),
					style.Gap(func() float32 {
						if narrowBar.Get() {
							return 6
						}
						return 10
					}),
				).Children(func() {
					ui.Text(func() string {
						a.playerVer.Get()
						a.playTick.Get()
						return formatDuration(a.player.Snapshot().Position)
					}).Style(
						style.FontSize(11),
						style.FontFeatures("tnum"),
						style.TextColor(func() style.Color { return a.palette().TextMuted }),
						style.Width(func() float32 {
							if narrowBar.Get() {
								return 40
							}
							return 56
						}),
						style.NoWrap(true),
						style.TextAlign(style.End),
					)
					scrubber(
						func() time.Duration {
							a.playerVer.Get()
							a.playTick.Get()
							return a.player.Snapshot().Position
						},
						func() time.Duration {
							a.playerVer.Get()
							return a.player.Snapshot().Duration
						},
						func() float64 {
							a.playerVer.Get()
							return a.player.Snapshot().Speed
						},
						func() bool {
							a.playerVer.Get()
							return a.player.Snapshot().Playing
						},
						func() style.Color { return a.palette().Text.Alpha(0.14) },
						func() style.Color { return a.palette().Text.Alpha(0.88) },
						14,
						func(target time.Duration) {
							if a.player.Snapshot().Track != nil {
								a.player.Seek(target)
							}
						},
					).Key("bar-scrub").Style(style.Grow(1), style.MinWidth(48))
					ui.Text(func() string {
						a.playerVer.Get()
						return formatDuration(a.player.Snapshot().Duration)
					}).Style(
						style.FontSize(11),
						style.FontFeatures("tnum"),
						style.TextColor(func() style.Color { return a.palette().TextMuted }),
						style.Width(func() float32 {
							if narrowBar.Get() {
								return 40
							}
							return 56
						}),
						style.NoWrap(true),
					)
				})
			})

			// 右区：MV 开关、桌面歌词开关、音质标、倍速、竖直音量弹窗、一起听、待播队列
			ui.Row().Style(
				style.MinWidth(func() float32 {
					if narrowBar.Get() {
						return 0
					}
					return 252
				}),
				style.NoShrink(true),
				style.Align(style.Center),
				style.Justify(style.End),
				style.Gap(func() float32 {
					if narrowBar.Get() {
						return 4
					}
					return 6
				}),
			).Children(func() {
				ui.Show(func() bool {
					a.playerVer.Get()
					return a.player.Snapshot().Track != nil
				}, func() {
					mvOn := ui.NewMemo(func() bool {
						a.playerVer.Get()
						return a.player.Snapshot().VideoMode != player.VideoOff
					})
					ui.DynamicOn(mvOn.Get, func(on bool) {
						pillBadge("MV", "切换原视频 / MV (M)", on, tokText, tokCanvas, func() {
							a.toggleVideoMode()
						}).Key("bar-mv")
					})
				})

				if deskSupported {
					iconButtonDyn(
						func() *ui.SVG { return iconDesk },
						16,
						func() style.Color {
							pal := a.palette()
							if a.deskCfg.Get().Enabled {
								return pal.Accent
							}
							return pal.TextMuted
						},
						func() string { return "桌面悬浮歌词" },
					).Key("bar-desk").OnClick(func() {
						a.SetDeskEnabled(!a.deskCfg.Peek().Enabled)
					})
				}

				ui.Show(func() bool {
					a.playerVer.Get()
					return a.player.Snapshot().AudioQuality != ""
				}, func() {
					a.renderAudioQualityButton(false)
				})

				// 倍速胶囊
				playSpeed := ui.NewMemo(func() float64 {
					a.playerVer.Get()
					return a.player.Snapshot().Speed
				})
				ui.DynamicOn(playSpeed.Get, func(sp float64) {
					speedLbl := fmt.Sprintf("%.2gx", sp)
					pillBadge(speedLbl, "切换播放倍速", sp != 1.0, tokTextSecondary, tokCanvas, func() {
						speeds := []float64{0.75, 1.0, 1.25, 1.5, 2.0}
						cur := a.player.Snapshot().Speed
						next := 1.0
						for i, cand := range speeds {
							if cur < cand-0.01 {
								next = cand
								break
							}
							if i == len(speeds)-1 {
								next = speeds[0]
							}
						}
						a.player.SetSpeed(next)
					}).Key("bar-speed")
				})

				// 音量图标按钮 + 竖直弹出滑块（支持滚轮直接调节）
				a.renderVolumePopover()

				// 一起听房间入口
				a.renderDesktopRoomButton(false)

				iconButtonDyn(
					func() *ui.SVG { return iconQueue },
					16,
					func() style.Color {
						pal := a.palette()
						if a.queueDrawerOpen.Get() {
							return pal.Accent
						}
						return pal.TextSecondary
					},
					func() string { return "待播队列" },
				).Key("bar-queue").OnClick(func() {
					a.queueDrawerOpen.Set(!a.queueDrawerOpen.Peek())
				})
			})
		})
	})
}

func (a *App) renderAudioQualityButton(darkTopDown bool) {
	openSig := a.audioQualityOpen
	btnKey := "bar-qual-btn"
	popKey := "bar-qual-pop"
	fontSize := float32(10.5)
	padV, padH := float32(3), float32(7)
	radius := float32(6)
	place := ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: 10, SwallowOutside: true}
	if darkTopDown {
		openSig = a.npQualityOpen
		btnKey = "np-qual-btn"
		popKey = "np-qual-pop"
		fontSize = 11
		padV, padH = 0, 9
		radius = 12
		place = ui.Placement{Side: ui.SideBottom, Align: style.Start, Offset: 8, SwallowOutside: true}
	}

	getBtnColors := func() (bg, hoverBg, fg style.Color) {
		if darkTopDown {
			return colorWhite.Alpha(0.12), colorWhite.Alpha(0.20), colorWhite
		}
		pal := a.palette()
		return pal.BadgeBg, pal.Hover, pal.TextSecondary
	}

	btnAttrs := []style.Attr{
		style.Padding(padV, padH),
		style.Radius(radius),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.NoShrink(true),
		style.Cursor(style.CursorPointer),
		style.Dynamic(func() style.Attr {
			bg, hoverBg, _ := getBtnColors()
			curBg := bg
			if openSig.Get() {
				curBg = hoverBg
			}
			return style.Of(
				style.Background(curBg),
				style.Hover(style.Background(hoverBg)),
			)
		}),
	}
	if darkTopDown {
		btnAttrs = append(btnAttrs, style.Height(24))
	}
	b := ui.ButtonBase().Key(btnKey).FocusRing(false).Label("切换音质").Tooltip("点击切换当前曲目音质").Style(btnAttrs...)
	b.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
			ui.Text(func() string {
				a.playerVer.Get()
				return a.player.Snapshot().AudioQuality
			}).Style(
				style.FontSize(fontSize),
				style.FontWeight(600),
				style.TextColor(func() style.Color { _, _, fg := getBtnColors(); return fg }),
				style.NoWrap(true),
			)
			ui.Icon(iconDown).Style(style.Width(11), style.Height(11),
				style.TextColor(func() style.Color { _, _, fg := getBtnColors(); return fg.Alpha(0.75) }),
			)
		})
	})
	b.OnClick(func() {
		next := !openSig.Peek()
		openSig.Set(next)
		if next {
			snap := a.player.Snapshot()
			if snap.OfflinePlaying && len(snap.AvailableQualities) == 0 {
				a.player.EnsureStreamOptions()
			}
		}
	})

	ui.PopoverBase(b, openSig, func(panel ui.Element) {
		getPopPal := func() Palette {
			if darkTopDown {
				return paletteFor(true)
			}
			return a.palette()
		}

		panel.Key(popKey).Label("切换音质面板").Style(
			style.Width(216),
			style.Padding(10),
			style.Radius(12),
			style.Gap(6),
			style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -4, Color: style.RGBA(0, 0, 0, 0.30)}),
			style.Dynamic(func() style.Attr {
				popPal := getPopPal()
				panelBg := style.Hex("#1F212B")
				panelEdge := style.RGBA(255, 255, 255, 0.12)
				if !darkTopDown && !popPal.Dark {
					panelBg = style.Hex("#FFFFFF")
					panelEdge = style.RGBA(15, 23, 42, 0.08)
				}
				return style.Of(
					style.Background(panelBg),
					style.BorderWidth(0.5),
					style.BorderColor(panelEdge),
				)
			}),
		)

		ui.Dynamic(func() {
			a.playerVer.Get()
			popPal := getPopPal()
			snap := a.player.Snapshot()

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(2, 6, 4, 6)).Children(func() {
				ui.Text("切换音质").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(popPal.Text), style.NoWrap(true))
				ui.Text("默认："+audioPrefLabel(snap.PreferredAudioID)).Style(style.FontSize(10.5), style.TextColor(popPal.TextMuted), style.NoWrap(true))
			})

			if snap.OfflinePlaying {
				ui.Box().Style(style.Width(style.Fill), style.Padding(4, 8), style.Radius(6), style.Background(popPal.AccentSoft)).Children(func() {
					ui.Text("当前正播本地离线文件").Style(style.FontSize(11), style.TextColor(popPal.Accent), style.NoWrap(true))
				})
			}

			if len(snap.AvailableQualities) == 0 {
				msg := "暂无可切换的其他音质"
				if snap.OfflinePlaying {
					msg = "正在获取在线可选音质…"
				}
				ui.Text(msg).Style(style.FontSize(12), style.TextColor(popPal.TextMuted), style.Padding(6, 6))
				return
			}

			ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
				for _, opt := range snap.AvailableQualities {
					opt := opt
					active := !snap.OfflinePlaying && snap.AudioQualityID == opt.ID
					rowBg := style.Transparent
					lblColor := popPal.Text
					if active {
						rowBg = popPal.AccentSoft
						lblColor = popPal.Accent
					}
					row := ui.ButtonBase().Key(fmt.Sprintf("%s-opt-%d", popKey, opt.ID)).FocusRing(false).Label(opt.Label).Style(
						style.Width(style.Fill),
						style.Padding(7, 8),
						style.Radius(8),
						style.Background(rowBg),
						style.Cursor(style.CursorPointer),
						func() style.Attr {
							if active {
								return style.Of()
							}
							return style.Hover(style.Background(popPal.Hover))
						}(),
					)
					row.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
							ui.Text(opt.Label).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(lblColor), style.NoWrap(true))
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								hint := ""
								if opt.IsFLAC {
									hint = "FLAC"
								} else if opt.Bandwidth > 0 {
									hint = fmt.Sprintf("%dk", opt.Bandwidth/1000)
								}
								if hint != "" {
									ui.Text(hint).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(popPal.TextMuted), style.NoWrap(true))
								}
								ui.Box().Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									if active {
										ui.Icon(iconCheck).Style(style.Width(13), style.Height(13), style.TextColor(popPal.Accent))
									}
								})
							})
						})
					})
					row.OnClick(func() {
						a.SelectTrackAudioQuality(opt)
					})
				}
			})
		})
	}, place)
}

// loopModeOption 描述可选播放模式及其图标与说明（桌面端下拉面板与移动端抽屉共用）。
type loopModeOption struct {
	mode player.LoopMode
	icon *ui.SVG
	name string
	desc string
}

var allLoopModeOptions = []loopModeOption{
	{mode: player.LoopList, icon: iconRepeat, name: "列表循环", desc: "按顺序循环播放队列"},
	{mode: player.LoopOne, icon: iconRepeat1, name: "单曲循环", desc: "重复播放当前曲目"},
	{mode: player.LoopShuffle, icon: iconShuffle, name: "随机播放", desc: "随机打乱顺序播放"},
}

func loopModeIcon(mode player.LoopMode) *ui.SVG {
	switch mode {
	case player.LoopOne:
		return iconRepeat1
	case player.LoopShuffle:
		return iconShuffle
	default:
		return iconRepeat
	}
}

// renderLoopModeButton 渲染单按钮三态播放模式控件，点击展开下拉面板直接选择目标模式。
func (a *App) renderLoopModeButton(darkOverlay bool) {
	openSig := a.barLoopMenuOpen
	btnKey := "bar-loop"
	popKey := "bar-loop-pop"
	iconSz := float32(15)
	if darkOverlay {
		openSig = a.npLoopMenuOpen
		btnKey = "np-loop"
		popKey = "np-loop-pop"
		iconSz = 17
	}

	getColors := func() (fg, hoverBg style.Color) {
		a.playerVer.Get()
		mode := a.player.Snapshot().LoopMode
		if darkOverlay {
			npPal := paletteFor(true)
			if mode != player.LoopList || openSig.Get() {
				return npPal.Accent, colorWhite.Alpha(0.14)
			}
			return colorWhite.Alpha(0.76), colorWhite.Alpha(0.12)
		}
		pal := a.palette()
		if mode != player.LoopList || openSig.Get() {
			return pal.Accent, pal.Hover
		}
		return pal.TextSecondary, pal.Hover
	}

	btn := ui.ButtonBase().Key(btnKey).FocusRing(false).
		Label(func() string {
			a.playerVer.Get()
			return "播放模式：" + a.player.Snapshot().LoopMode.Label()
		}).
		Tooltip(func() string {
			a.playerVer.Get()
			return "播放模式：" + a.player.Snapshot().LoopMode.Label() + "（点击选择）"
		}).
		Style(
			style.Width(42),
			style.Height(30),
			style.Radius(8),
			style.HitSlop(4),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				_, hBg := getColors()
				bg := style.Transparent
				if openSig.Get() {
					bg = hBg
				}
				return style.Of(
					style.Background(bg),
					style.Hover(style.Background(hBg)),
				)
			}),
		)
	btn.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(3)).Children(func() {
			ui.Icon(func() *ui.SVG {
				a.playerVer.Get()
				return loopModeIcon(a.player.Snapshot().LoopMode)
			}).Style(
				style.Width(iconSz),
				style.Height(iconSz),
				style.TextColor(func() style.Color { fg, _ := getColors(); return fg }),
			)
			ui.Icon(iconDown).Style(
				style.Width(10),
				style.Height(10),
				style.TextColor(func() style.Color { fg, _ := getColors(); return fg.Alpha(0.72) }),
			)
		})
	})
	btn.OnClick(func() {
		openSig.Set(!openSig.Peek())
	})

	ui.PopoverBase(btn, openSig, func(panel ui.Element) {
		getPopPal := func() Palette {
			if darkOverlay {
				return paletteFor(true)
			}
			return a.palette()
		}

		panel.Key(popKey).Label("选择播放模式").Style(
			style.Width(216),
			style.Padding(10),
			style.Radius(12),
			style.Gap(6),
			style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: -4, Color: style.RGBA(0, 0, 0, 0.30)}),
			style.Dynamic(func() style.Attr {
				popPal := getPopPal()
				panelBg := style.Hex("#1F212B")
				panelEdge := style.RGBA(255, 255, 255, 0.12)
				if !darkOverlay && !popPal.Dark {
					panelBg = style.Hex("#FFFFFF")
					panelEdge = style.RGBA(15, 23, 42, 0.08)
				}
				return style.Of(
					style.Background(panelBg),
					style.BorderWidth(0.5),
					style.BorderColor(panelEdge),
				)
			}),
		)

		type loopPopState struct {
			mode player.LoopMode
			dark bool
		}
		loopState := ui.NewMemo(func() loopPopState {
			a.playerVer.Get()
			return loopPopState{
				mode: a.player.Snapshot().LoopMode,
				dark: getPopPal().Dark,
			}
		})
		ui.DynamicOn(loopState.Get, func(ls loopPopState) {
			popPal := paletteFor(ls.dark)
			curMode := ls.mode

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(2, 6, 4, 6)).Children(func() {
				ui.Text("播放模式").Style(style.FontSize(12), style.FontWeight(700), style.TextColor(popPal.Text), style.NoWrap(true))
				ui.Text(curMode.Label()).Style(style.FontSize(10.5), style.TextColor(popPal.TextMuted), style.NoWrap(true))
			})

			ui.Column().Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
				for _, item := range allLoopModeOptions {
					opt := item
					active := curMode == opt.mode
					rowBg := style.Transparent
					fg := popPal.Text
					subFg := popPal.TextMuted
					if active {
						rowBg = popPal.AccentSoft
						fg = popPal.Accent
					}
					row := ui.ButtonBase().Key(fmt.Sprintf("%s-opt-%d", popKey, int(opt.mode))).FocusRing(false).Label(opt.name).Style(
						style.Width(style.Fill),
						style.Padding(7, 8),
						style.Radius(8),
						style.Background(rowBg),
						style.Cursor(style.CursorPointer),
						func() style.Attr {
							if active {
								return style.Of()
							}
							return style.Hover(style.Background(popPal.Hover))
						}(),
					)
					row.Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
							ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
								ui.Icon(opt.icon).Style(style.Width(15), style.Height(15), style.TextColor(fg), style.NoShrink(true))
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
									ui.Text(opt.name).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true))
									ui.Text(opt.desc).Style(style.FontSize(10.5), style.TextColor(subFg), style.SingleLine(true))
								})
							})
							ui.Box().Style(style.Width(14), style.Height(14), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
								if active {
									ui.Icon(iconCheck).Style(style.Width(13), style.Height(13), style.TextColor(popPal.Accent))
								}
							})
						})
					})
					row.OnClick(func() {
						a.SetLoopMode(opt.mode)
					})
				}
			})
		})
	}, ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: 10, SwallowOutside: true})
}

func (a *App) renderVolumePopover() {
	effectiveVol := func() float64 {
		snap := a.player.Snapshot()
		if snap.Muted {
			return 0
		}
		return snap.Volume
	}

	b := iconButtonDyn(
		func() *ui.SVG {
			a.playerVer.Get()
			snap := a.player.Snapshot()
			return volumeIcon(snap.Volume, snap.Muted)
		},
		16,
		func() style.Color { return a.palette().TextSecondary },
		func() string { return "音量" },
	).Key("bar-vol-btn")
	b.OnClick(func() {
		a.volumeOpen.Set(!a.volumeOpen.Peek())
	})
	b.OnScroll(func(ev ui.ScrollEvent) bool {
		return handleVolumeScroll(ev, effectiveVol(), func(nv float64) {
			a.player.SetVolume(nv)
			_ = a.store.SetVolume(nv)
		})
	})

	ui.PopoverBase(b, a.volumeOpen, func(panel ui.Element) {
		volSig := ui.NewSignal(effectiveVol())
		ui.Watch(func() float64 {
			a.playerVer.Get()
			return effectiveVol()
		}, func(v, _ float64) {
			volSig.Set(v)
		})

		panel.Key("bar-vol-pop").Label("音量调节").Style(
			style.Width(50),
			style.Padding(12, 0, 12, 0),
			style.Radius(12),
			style.Align(style.Center),
			style.Gap(8),
			style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: -4, Color: style.RGBA(0, 0, 0, 0.28)}),
			style.Dynamic(func() style.Attr {
				pal := a.palette()
				panelBg := style.Hex("#1F212B")
				panelEdge := style.RGBA(255, 255, 255, 0.12)
				if !pal.Dark {
					panelBg = style.Hex("#FFFFFF")
					panelEdge = style.RGBA(15, 23, 42, 0.08)
				}
				return style.Of(
					style.Background(panelBg),
					style.BorderWidth(0.5),
					style.BorderColor(panelEdge),
				)
			}),
		)

		ui.Text(func() string {
			return fmt.Sprintf("%d%%", int(volSig.Get()*100+0.5))
		}).Style(
			style.FontSize(11),
			style.FontWeight(600),
			style.FontFeatures("tnum"),
			style.TextColor(func() style.Color { return a.palette().TextMuted }),
			style.NoWrap(true),
		)

		// 竖直滑块使用 ui.SliderBase + Orientation: ui.Vertical 自绘轨道与圆点
		sl := ui.SliderBase(volSig, 0, 1, ui.SliderOptions{Orientation: ui.Vertical}).
			Key("bar-vol-slider").Style(style.Width(28), style.Height(112)).FocusRing(false).Label("音量").
			Style(style.Padding(7, 0), style.Cursor(style.CursorPointer))
		sl.Draw(func(p *ui.Painter, r ui.Rect) {
			const (
				trackW float32 = 4
				knobD  float32 = 14
			)
			pal := a.peekPalette()
			cx := r.X + r.W/2
			top := r.Y + knobD/2
			bot := r.Y + r.H - knobD/2
			span := max(float32(1), bot-top)
			frac := float32(min(1, max(0, volSig.Peek())))
			yKnob := bot - frac*span
			p.Fill(ui.Rect{X: cx - trackW/2, Y: top, W: trackW, H: span}, pal.Text.Alpha(0.16), trackW/2)
			if bot-yKnob > 0.5 {
				p.Fill(ui.Rect{X: cx - trackW/2, Y: yKnob, W: trackW, H: bot - yKnob}, pal.Accent, trackW/2)
			}
			knob := ui.Rect{X: cx - knobD/2, Y: yKnob - knobD/2, W: knobD, H: knobD}
			p.Shadow(knob, knobD/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.28))
			p.Fill(knob, colorWhite, knobD/2)
		})
		ui.Effect(func() {
			volSig.Get()
			a.darkMode.Get()
			sl.Repaint()
		})
		sl.OnChange(func() {
			v := volSig.Peek()
			a.player.SetVolume(v)
			_ = a.store.SetVolume(v)
		})

		iconButtonDyn(
			func() *ui.SVG {
				a.playerVer.Get()
				snap := a.player.Snapshot()
				return volumeIcon(snap.Volume, snap.Muted)
			},
			14,
			func() style.Color { return a.palette().TextSecondary },
			func() string { return "静音" },
		).Key("bar-vol-mute").OnClick(func() {
			a.player.ToggleMute()
		})
	}, ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: 10, SwallowOutside: true})
}

func (a *App) renderQueueDrawer() {
	const topPad float32 = 22
	const drawerW float32 = 360

	// 原生 DialogBase 右侧滑入抽屉：自动随面板淡入/淡出遮罩、拦截 Escape 与背板点击、支持 Enter/Exit 弹簧动效
	ui.DialogBase(a.queueDrawerOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Direction(style.Horizontal),
			style.Justify(style.End),
			style.Align(style.Stretch),
			style.Background(tokDrawerScrim),
		)

		panelAttrs := []style.Attr{
			style.Width(drawerW),
			style.Height(style.Fill),
			style.Background(tokCard),
			style.BorderWidth(0.5),
			style.BorderColor(tokBorder),
			style.Shadow(style.BoxShadow{X: -10, Y: 0, Blur: 36, Spread: 0, Color: style.RGBA(0, 0, 0, 0.24)}),
			style.Padding(topPad, 16, 16, 16),
			style.Gap(12),
		}
		if !a.isHeadless {
			panelAttrs = append(panelAttrs,
				style.Enter(style.X(drawerW), style.Opacity(0.8)),
				style.Exit(style.X(drawerW), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-queue-panel").Style(panelAttrs...)

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).DragWindow().Children(func() {
			ui.Text(func() string {
				a.playerVer.Get()
				a.roomVer.Get()
				cnt := len(a.player.Snapshot().Queue)
				if a.room != nil && a.room.Snapshot().Active() {
					return fmt.Sprintf("共享队列 (%d)", cnt)
				}
				return fmt.Sprintf("待播队列 (%d)", cnt)
			}).Style(
				style.FontSize(16),
				style.FontWeight(700),
				style.TextColor(tokText),
			)
			iconButtonSecondary(iconClose, 15, "关闭队列").Key("desk-queue-close").OnClick(func() {
				a.queueDrawerOpen.Set(false)
			})
		})

		queueItems := ui.NewMemoFunc(func() []queueRowItem {
			a.playerVer.Get()
			a.roomVer.Get()
			return a.buildQueueRowItems()
		}, slices.Equal)
		hasQueue := ui.NewMemo(func() bool {
			return len(queueItems.Get()) > 0
		})
		queueIdx := ui.NewMemo(func() int {
			a.playerVer.Get()
			return a.player.Snapshot().QueueIndex
		})
		queueSel := ui.NewSelector(queueIdx)

		ui.Show(func() bool { return !hasQueue.Get() }, func() {
			ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
				ui.Icon(iconQueue).Style(style.Width(28), style.Height(28), style.TextColor(tokTextMuted))
				ui.Text("队列还是空的，点选任意歌曲开始播放").Style(style.FontSize(13), style.TextColor(tokTextMuted))
			})
		})
		ui.Show(hasQueue.Get, func() {
			qList := ui.List(queueItems.Get, func(it queueRowItem) string {
				return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
			}, func(it queueRowItem, _ ui.ListRow) {
				isAct := func() bool { return queueSel.Is(it.Index) }
				tr := it.Track
				row := ui.Row().Key(fmt.Sprintf("q-item-%d-%s", it.Index, tr.Key())).Style(
					queueRowBaseStyle,
					style.Dynamic(func() style.Attr {
						if isAct() {
							return trackRowActiveStyle
						}
						return trackRowIdleStyle
					}),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}}),
				)
				row.Children(func() {
					ui.Box().Key(fmt.Sprintf("q-cov-%d-%s", it.Index, tr.Key())).Style(queueCoverBoxStyle).Children(func() {
						renderFadeCover(
							func() *ui.Bitmap { return a.coverBitmap(tr.CoverURL) },
							13,
							func() style.Color { return tokTextMuted },
						)
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Tooltip(func() string { return a.trackTooltip(tr) }).Children(func() {
						ui.Text(func() string { return a.trackTitle(tr) }).Style(
							style.FontSize(13),
							style.FontWeight(600),
							style.TextColor(func() style.Color {
								if isAct() {
									return tokAccent
								}
								return tokText
							}),
							style.SingleLine(true),
						)
						ui.Text(func() string { return roomQueueSubtitle(a.trackSubtitle(tr), it.AddedBy) }).Style(
							style.FontSize(11),
							style.TextColor(tokTextMuted),
							style.SingleLine(true),
						)
					})
					iconButtonMuted(iconClose, 13, "移除").Key(fmt.Sprintf("q-rm-%d", it.Index)).OnClick(func() {
						a.player.RemoveFromQueue(it.Index)
					})
				})
				row.OnClick(func() {
					a.player.PlayAt(it.Index)
				})
				row.ContextMenu(func(m *ui.Menu) {
					a.buildTrackContextMenu(m, tr, trackMenuOptions{
						onPlay: func() {
							a.player.PlayAt(it.Index)
						},
						queueIndex: it.Index,
					})
				})
			}).RowHeight(54)
			qList.Key("desk-queue-scroll").Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill))
		})
	})
}

func (a *App) renderLoginModal() {
	c := ui.Current()

	ui.DialogBase(a.loginModalOpen, func(backdrop, panel ui.Element) {
		ui.OnCleanup(a.cancelLoginPolling)

		backdrop.Style(style.Background(tokOverlay))

		cardAttrs := []style.Attr{
			style.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-28 < 404 {
					return max(float32(280), winW-28)
				}
				return 404
			}),
			style.Padding(24),
			style.Gap(14),
			deskCard16,
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.36)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-login-card").Style(cardAttrs...)

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Start), style.Gap(8)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
				ui.Text("登录 B 站账号").Style(style.FontSize(17), style.FontWeight(800), style.TextColor(func() style.Color { return a.palette().Text }))
				ui.Text("同步个人收藏夹、订阅合集、稍后再看与高音质").Style(style.FontSize(12), style.TextColor(func() style.Color { return a.palette().TextMuted }))
			})
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() style.Color { return a.palette().TextSecondary },
				func() string { return "关闭登录弹窗" },
			).Key("login-modal-close").Tooltip("关闭").Style(style.Margin(-2, -6, 0, 0)).OnClick(func() {
				a.CloseLoginModal()
			})
		})

		deskSpringSegmented(
			"desk-login-tab",
			[]string{"扫码登录", "粘贴 Cookie"},
			a.loginTab.Get,
			a.palette,
			false,
			func(idx int) { a.loginTab.Set(idx) },
		).Style(style.Width(style.Fill))

		ui.DynamicOn(a.loginTab.Get, func(tab int) {
			if tab == 0 {
				ui.Dynamic(func() {
					a.accountVer.Get()
					pal := a.palette()
					a.dataMu.RLock()
					qr := a.loginQRBmp
					qrURL := a.loginQRURL
					status := a.loginStatus
					a.dataMu.RUnlock()

					ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
						ui.Box().Style(style.Width(200), style.Height(200), style.Radius(14), style.Background(colorWhite), style.Padding(10), style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 16, Spread: 0, Color: style.RGBA(0, 0, 0, 0.08)})).Children(func() {
							if qr != nil {
								ui.Image(qr).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
							} else {
								ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									loadingNotice("正在加载二维码…", style.Hex("#333333"), lightPal.Accent)
								})
							}
						})

						ui.Text(status).Style(style.FontSize(12.5), style.TextColor(pal.Accent), style.TextAlign(style.Center))
					})

					ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Wrap(true), style.Justify(style.End)).Children(func() {
						if qrURL != "" && !a.isHeadless {
							ui.Button("复制扫码链接").Key("qr-copy").OnClick(func() {
								mygo.Clipboard.WriteText(qrURL)
								a.showToast("已复制登录链接，可发给另一台设备打开")
							})
						}
						ui.Button("刷新二维码").Key("qr-refresh").OnClick(func() {
							a.OpenLoginModal()
						})
						ui.Button("关闭").Key("qr-close").OnClick(func() {
							a.CloseLoginModal()
						})
					})
				})
			} else {
				ui.Text("在浏览器登录 bilibili.com 后，复制 Cookie 或 SESSDATA 粘贴到下方：").Style(
					style.FontSize(12.5),
					style.LineHeight(1.6),
					style.TextColor(func() style.Color { return a.palette().TextSecondary }),
				)
				inp := ui.TextInput(a.cookieInput).
					Placeholder("SESSDATA=...; bili_jct=...; DedeUserID=...").
					OnSubmit(func() {
						a.dataMu.RLock()
						busy := a.cookieBusy
						a.dataMu.RUnlock()
						if !busy {
							a.LoginWithCookie(a.cookieInput.Peek())
						}
					})
				inp.Key("cookie-input").Style(style.Width(style.Fill))

				ui.Dynamic(func() {
					a.accountVer.Get()
					pal := a.palette()
					a.dataMu.RLock()
					cookieStatus := a.cookieStatus
					cookieBusy := a.cookieBusy
					a.dataMu.RUnlock()

					if cookieStatus != "" {
						ui.Text(cookieStatus).Style(style.FontSize(12.5), style.TextColor(pal.Accent))
					}
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
						ui.Button("关闭").Key("cookie-close").OnClick(func() {
							a.CloseLoginModal()
						})
						lbl := "验证并登录"
						if cookieBusy {
							lbl = "校验中…"
						}
						ui.PrimaryButton(lbl).Key("cookie-submit").Disabled(cookieBusy).OnClick(func() {
							a.LoginWithCookie(a.cookieInput.Peek())
						})
					})
				})
			}
		})
	})
}

func (a *App) renderLyricSearchModal() {
	c := ui.Current()
	getModalDark := func() bool {
		return a.darkMode.Get() || a.nowPlayingOpen.Get()
	}
	getModalPal := func() Palette {
		return paletteFor(getModalDark())
	}

	ui.DialogBase(a.lyricModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(func() style.Color { return getModalPal().Overlay }))

		panelAttrs := []style.Attr{
			style.Radius(16),
			style.Overflow(style.Clip),
			style.Background(style.Transparent),
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.38)}),
		}
		if !a.isHeadless {
			panelAttrs = append(panelAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-lrc-panel").Style(panelAttrs...)

		ui.Themed(func() *ui.Theme { return buildUITheme(getModalDark()) }).Key("desk-lrc-card").Children(func() {
			card := ui.Column().Style(
				style.Width(func() float32 {
					winW := c.Size().Get().Width
					if winW > 0 && winW-28 < 520 {
						return max(float32(280), winW-28)
					}
					return 520
				}),
				style.MaxHeight(func() float32 {
					winH := c.Size().Get().Height
					if winH > 0 && winH-80 < 520 {
						return max(float32(300), winH-80)
					}
					return 520
				}),
				style.Padding(20),
				style.Gap(12),
				style.Dynamic(func() style.Attr {
					if a.nowPlayingOpen.Get() {
						return deskCard16Dark
					}
					return deskCard16
				}),
			)
			card.Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
					ui.Text(func() string {
						if a.lyricModalNetEaseOnly.Get() {
							return "搜索并绑定网易云歌曲"
						}
						return "手动搜索并更换歌词"
					}).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(func() style.Color { return getModalPal().Text }))
					iconButtonDyn(
						func() *ui.SVG { return iconClose },
						15,
						func() style.Color { return getModalPal().TextSecondary },
						func() string { return "关闭" },
					).Key("lrc-modal-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
						a.lyricModalOpen.Set(false)
						a.lyricModalNetEaseOnly.Set(false)
					})
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					inp := ui.TextInput(a.lyricSearchInput).Placeholder("输入歌名或歌手名…").OnSubmit(func() {
						a.SearchLyricCandidates(a.lyricSearchInput.Peek())
					})
					inp.Key("lrc-search-input").Style(style.Grow(1))
					ui.PrimaryButton("搜索").Key("lrc-search-go").OnClick(func() {
						a.SearchLyricCandidates(a.lyricSearchInput.Peek())
					})
				})

				ui.Dynamic(func() {
					a.lyricsVer.Get()
					netEaseOnly := a.lyricModalNetEaseOnly.Get()
					modalPal := getModalPal()
					a.dataMu.RLock()
					searching := a.lyricSearching
					cands := append([]lyrics.Candidate(nil), a.lyricCandidates...)
					a.dataMu.RUnlock()

					if searching {
						searchMsg := "正在检索网易云音乐与 LRCLIB…"
						if netEaseOnly {
							searchMsg = "正在检索网易云音乐歌曲…"
						}
						loadingNotice(searchMsg, modalPal.TextMuted, modalPal.Accent)
						return
					}
					if len(cands) == 0 {
						emptyMsg := "未找到匹配歌词，试试换个更简短的歌名或歌手名"
						if netEaseOnly {
							emptyMsg = "未找到匹配歌曲，试试换个更简短的歌名或歌手名"
						}
						ui.Text(emptyMsg).Style(style.FontSize(13), style.TextColor(modalPal.TextMuted))
						return
					}

					// 使用显式高度，避免在自适应 MaxHeight 弹窗内 Grow(1).Basis(0) 塌缩为 0px
					ui.ScrollView().Key("desk-lrc-cand-scroll").Style(
						style.Height(func() float32 {
							winH := c.Size().Get().Height
							modalMaxH := float32(520)
							if winH > 0 && winH-80 < modalMaxH {
								modalMaxH = max(float32(300), winH-80)
							}
							return min(float32(340), max(float32(180), modalMaxH-150))
						}),
						style.Width(style.Fill),
					).Children(func() {
						ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
							for i, cand := range cands {
								i, cand := i, cand
								row := ui.Row().Key(fmt.Sprintf("lrc-cand-%d", i)).Style(
									style.Width(style.Fill),
									style.Padding(10, 12),
									style.Radius(10),
									style.Align(style.Center),
									style.Justify(style.SpaceBetween),
									style.Gap(10),
									style.Cursor(style.CursorPointer),
									style.Background(modalPal.Canvas),
									style.Hover(style.Background(modalPal.SurfaceRaised)),
									ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}}),
								)
								row.Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text(cand.Title).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(modalPal.Text), style.SingleLine(true))
										ui.Textf("%s · %s", cand.Artist, cand.Source).Style(style.FontSize(12), style.TextColor(modalPal.TextMuted), style.SingleLine(true))
									})
									ui.Text(formatSeconds(cand.Duration)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(modalPal.TextMuted), style.NoWrap(true))
								})
								row.OnClick(func() {
									a.ApplyLyricCandidate(cand)
								})
							}
						})
					})
				})
			})
		})
	})
}

func (a *App) renderAddToPlaylistModal() {
	c := ui.Current()

	ui.DialogBase(a.addToPlModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(tokOverlay))

		cardAttrs := []style.Attr{
			style.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-28 < 388 {
					return max(float32(280), winW-28)
				}
				return 388
			}),
			style.Padding(20),
			style.Gap(12),
			deskCard16,
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-addpl-card").Style(cardAttrs...)

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
			ui.Text("添加到歌单").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(func() style.Color { return a.palette().Text }))
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() style.Color { return a.palette().TextSecondary },
				func() string { return "关闭" },
			).Key("desk-addpl-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
				a.addToPlModalOpen.Set(false)
			})
		})
		ui.Text(func() string {
			if tr := a.addToPlTrack.Get(); tr != nil {
				return a.trackTitle(*tr)
			}
			return ""
		}).Style(
			style.FontSize(13),
			style.TextColor(func() style.Color { return a.palette().TextSecondary }),
			style.SingleLine(true),
		)

		ui.Dynamic(func() {
			a.libraryVer.Get()
			pal := a.palette()
			pls := a.store.Playlists()
			trPtr := a.addToPlTrack.Get()
			if trPtr == nil {
				return
			}
			track := *trPtr

			if len(pls) == 0 {
				ui.Text("还没有自建歌单，请先在左侧栏输入名称新建一个歌单。").Style(style.FontSize(13), style.TextColor(pal.TextMuted))
				return
			}
			listH := min(float32(300), float32(len(pls)*48))
			dedupOn := a.favoriteDedup.Get()
			noise := a.store.CustomNoiseWords()
			ui.ScrollView().Key("desk-addpl-scroll").Style(style.Width(style.Fill), style.Height(listH)).Children(func() {
				ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
					for _, pl := range pls {
						pl := pl
						dup := library.FindDuplicateInTracks(track, pl.Tracks, noise, dedupOn)
						btn := ui.Row().Key("pick-pl-"+pl.ID).Style(
							style.Width(style.Fill),
							style.Padding(10, 12),
							style.Radius(10),
							style.Align(style.Center),
							style.Justify(style.SpaceBetween),
							style.Gap(10),
							style.Cursor(style.CursorPointer),
							style.Background(pal.Canvas),
							style.Hover(style.Background(pal.SurfaceRaised)),
							ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}}),
						)
						btn.Children(func() {
							ui.Text(pl.Name).Style(style.FontSize(14), style.FontWeight(500), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1))
							ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
								if dup.Kind == library.DuplicateSameVideo {
									ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(pal.SurfaceRaised)).Children(func() {
										ui.Text("已在歌单").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.TextMuted), style.NoWrap(true))
									})
								} else if dup.Kind == library.DuplicateSameSong {
									ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(pal.AccentSoft)).Children(func() {
										ui.Text("已有同名").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Accent), style.NoWrap(true))
									})
								}
								ui.Textf("%d 首", len(pl.Tracks)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.NoWrap(true))
							})
						})
						btn.OnClick(func() {
							a.RequestAddTrackToPlaylist(pl.ID, pl.Name, track)
						})
					}
				})
			})
		})
	})
}

// renderDesktopDedupModal 桌面端跨 BV 号同名收藏防重确认弹窗。
func (a *App) renderDesktopDedupModal() {
	c := ui.Current()

	ui.DialogBase(a.dedupModalOpen, func(backdrop, panel ui.Element) {
		backdropAttrs := []style.Attr{
			style.Background(tokOverlay),
		}
		if !a.isHeadless {
			backdropAttrs = append(backdropAttrs,
				style.Enter(style.Opacity(0)),
				style.Exit(style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Opacity: true}),
			)
		}
		backdrop.Key("dedup-scrim").Style(backdropAttrs...)

		panelAttrs := []style.Attr{
			style.Width(func() style.Length {
				winW := c.Size().Get().Width
				modalW := float32(436)
				if winW > 0 && winW-32 < modalW {
					modalW = max(float32(280), winW-32)
				}
				return style.Px(modalW)
			}),
			style.Padding(22, 24),
			style.Gap(14),
			deskCard16,
			style.BorderWidth(0.5),
			style.BorderColor(func() style.Color {
				if a.darkMode.Get() {
					return style.RGBA(255, 255, 255, 0.12)
				}
				return style.RGBA(15, 23, 42, 0.08)
			}),
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 52, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			panelAttrs = append(panelAttrs,
				style.Enter(style.Y(10), style.Scale(0.96), style.Opacity(0.5)),
				style.Exit(style.Y(8), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("dedup-modal").Label("检测到同名收藏").Style(panelAttrs...)

		ui.Dynamic(func() {
			p := a.dedupPending.Get()
			if p == nil {
				return
			}
			pal := a.palette()
			destName := "「我喜欢的音乐」"
			if p.PlaylistName != "" {
				destName = "歌单「" + p.PlaylistName + "」"
			}

			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Width(34), style.Height(34), style.Radius(10), style.Background(pal.AccentSoft), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						ui.Icon(iconShieldCheck).Style(style.Width(18), style.Height(18), style.TextColor(pal.Accent))
					})
					ui.Text("检测到同名收藏").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(pal.Text))
				})
				iconButton(iconClose, 16, pal.TextMuted, "关闭").Key("dedup-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
					a.CancelDedupCollect()
				})
			})

			ui.Text(destName+"中已有不同视频源的同名歌曲，是否仍要收藏？").Style(
				style.FontSize(13),
				style.LineHeight(1.65),
				style.TextColor(pal.TextSecondary),
			)

			renderTrackBox := func(tag string, tr bilibili.Track, highlight bool) {
				tagBg := pal.SurfaceRaised
				tagFg := pal.TextMuted
				if highlight {
					tagBg = pal.AccentSoft
					tagFg = pal.Accent
				}
				meta := tr.Subtitle()
				if tr.Duration > 0 {
					if meta != "" {
						meta += " · "
					}
					meta += formatSeconds(tr.Duration)
				}
				if tr.BVID != "" {
					if meta != "" {
						meta += " · "
					}
					meta += tr.BVID
				}
				ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(10), style.Background(pal.Canvas), style.Gap(4)).Children(func() {
					ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Box().Style(style.Padding(1.5, 6), style.Radius(5), style.Background(tagBg)).Children(func() {
							ui.Text(tag).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(tagFg), style.NoWrap(true))
						})
						ui.Text(tr.DisplayTitle()).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(pal.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					})
					if meta != "" {
						ui.Text(meta).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(pal.TextMuted), style.SingleLine(true))
					}
				})
			}

			ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
				renderTrackBox("已有收藏", p.Existing, true)
				renderTrackBox("本次收藏", p.Target, false)
			})

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Padding(2, 0, 0, 0)).Children(func() {
				ui.Button("取消").Key("dedup-cancel").OnClick(func() {
					a.CancelDedupCollect()
				})
				ui.PrimaryButton("仍然收藏").Key("dedup-confirm").OnClick(func() {
					a.ConfirmDedupCollect()
				})
			})
		})
	})
}

// renderRenamePlaylistModal 桌面端歌单重命名居中弹窗：基于原生 DialogBase Overlay，自带焦点捕获与 Escape 关闭。
func (a *App) renderRenamePlaylistModal() {
	c := ui.Current()

	ui.DialogBase(a.renamePlModalOpen, func(backdrop, panel ui.Element) {
		// 若目标歌单已被其他设备同步删除，则自动关闭弹窗
		ui.Watch(func() bool {
			a.libraryVer.Get()
			a.renamePlID.Get()
			_, ok := a.renamePlaylistTarget()
			return ok
		}, func(ok, _ bool) {
			if !ok {
				a.closeRenamePlaylist()
			}
		})

		backdrop.Style(style.Background(tokOverlay))

		cardAttrs := []style.Attr{
			style.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-28 < 380 {
					return max(float32(280), winW-28)
				}
				return 380
			}),
			style.Padding(20),
			style.Gap(14),
			deskCard16,
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-renamepl-card").Style(cardAttrs...)

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
			ui.Text("重命名歌单").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(func() style.Color { return a.palette().Text }))
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() style.Color { return a.palette().TextSecondary },
				func() string { return "关闭" },
			).Key("renamepl-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
				a.closeRenamePlaylist()
			})
		})

		ui.Text(func() string {
			a.libraryVer.Get()
			a.renamePlID.Get()
			if pl, ok := a.renamePlaylistTarget(); ok {
				return fmt.Sprintf("当前名称：%s · 共 %d 首", pl.Name, len(pl.Tracks))
			}
			return ""
		}).Style(
			style.FontSize(12.5),
			style.TextColor(func() style.Color { return a.palette().TextMuted }),
			style.SingleLine(true),
		)

		inp := ui.TextInput(a.renamePlInput).Placeholder("输入新的歌单名称…").OnSubmit(func() {
			a.submitRenamePlaylist()
		})
		inp.Key("renamepl-input").Label("新的歌单名称").AutoFocus().Style(style.Width(style.Fill))
		inp.SetTextSelection(0, math.MaxInt)
		a.renamePlInputEl = inp
		ui.OnCleanup(func() {
			if a.renamePlInputEl == inp {
				a.renamePlInputEl = nil
			}
		})

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8)).Children(func() {
			ui.Button("取消").Key("renamepl-cancel").OnClick(func() {
				a.closeRenamePlaylist()
			})
			ui.PrimaryButton("保存").Key("renamepl-save").OnClick(func() {
				a.submitRenamePlaylist()
			})
		})
	})
}

// renderDesktopDeletePlaylistModal 桌面端删除本地歌单二次确认弹窗（防误点永久删库）。
func (a *App) renderDesktopDeletePlaylistModal(st *desktopDeletePlState) {
	if st == nil {
		return
	}
	c := ui.Current()
	closeModal := func() {
		st.open.Set(false)
		st.id.Set("")
	}

	ui.DialogBase(st.open, func(backdrop, panel ui.Element) {
		ui.Watch(func() bool {
			a.libraryVer.Get()
			id := st.id.Get()
			if id == "" {
				return false
			}
			_, ok := a.playlistByID(id)
			return ok
		}, func(ok, _ bool) {
			if !ok {
				closeModal()
			}
		})

		backdrop.Style(style.Background(tokOverlay))

		cardAttrs := []style.Attr{
			style.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-32 < 400 {
					return max(float32(280), winW-32)
				}
				return 400
			}),
			style.Padding(24),
			style.Gap(14),
			deskCard16,
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-delpl-card").Label("删除歌单确认").Style(cardAttrs...)

		ui.Dynamic(func() {
			a.libraryVer.Get()
			id := st.id.Get()
			pl, ok := a.playlistByID(id)
			if !ok {
				return
			}
			pal := a.palette()

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Box().Style(style.Width(34), style.Height(34), style.Radius(10), style.Background(pal.Danger.Alpha(0.14)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
						ui.Icon(iconTrash).Style(style.Width(17), style.Height(17), style.TextColor(pal.Danger))
					})
					ui.Text("删除歌单").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(pal.Text))
				})
				iconButtonDyn(
					func() *ui.SVG { return iconClose },
					15,
					func() style.Color { return a.palette().TextSecondary },
					func() string { return "关闭" },
				).Key("delpl-close").Style(style.Margin(0, -6, 0, 0)).OnClick(closeModal)
			})

			ui.Text(fmt.Sprintf("确定永久删除歌单「%s」（共 %d 首）吗？此操作无法撤销。", pl.Name, len(pl.Tracks))).Style(
				style.FontSize(13),
				style.LineHeight(1.65),
				style.TextColor(pal.TextSecondary),
			)

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(8), style.Padding(2, 0, 0, 0)).Children(func() {
				ui.Button("取消").Key("delpl-cancel").OnClick(closeModal)
				confirmBtn := ui.ButtonBase().Key("delpl-confirm").Role(ui.RoleButton).Label("确认删除").Style(
					style.Height(32),
					style.Padding(0, 14),
					style.Radius(9),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Background(pal.Danger),
					style.Hover(style.Background(pal.Danger.Alpha(0.88))),
					style.Pressed(style.Scale(0.97)),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
				).FocusRing(false)
				confirmBtn.Children(func() {
					ui.Text("确认删除").Style(style.FontSize(13), style.FontWeight(600), style.TextColor(colorWhite), style.NoWrap(true))
				})
				confirmBtn.OnClick(func() {
					_ = a.store.DeletePlaylist(id)
					closeModal()
					bumpSig(a.libraryVer)
					a.page.Set(PageDiscover)
					a.showToast("已删除歌单")
				})
			})
		})
	})
}

func (a *App) renderToast() {
	c := ui.Current()

	// 移动端沿顶部安全区下浮入；桌面端采用 Sonner 经典底部居中浮出（播放条上方或全屏播放页底部），彻底避开页面标题与切换器。
	// 采用与页面反色的高对比浮层 + 实心主题色图标圆章，避免深色模式下融入顶部深色栏导致用户难以察觉。
	ui.Overlay(func() {
		ui.DynamicOn(a.toastSeq.Get, func(int) {
			msg := a.toastMsg.Peek()
			if msg == "" {
				return
			}
			kind := a.toastKind.Peek()
			isErr := kind == toastKindError ||
				strings.Contains(msg, "失败") || strings.Contains(msg, "错误") ||
				strings.Contains(msg, "无效") || strings.Contains(msg, "无法") ||
				strings.Contains(msg, "不能为空") || strings.Contains(msg, "未找到")

			badgeIcon := iconCheck
			if isErr {
				badgeIcon = iconClose
			} else if kind == toastKindRoom {
				badgeIcon = iconListenTogether
			}

			ui.Row().Style(
				style.Position(style.Absolute),
				style.Left(16),
				style.Right(16),
				style.Justify(style.Center),
				style.Dynamic(func() style.Attr {
					if isMobileLayout(c) {
						safeTop := c.SafeArea().Get().Top
						if a.nowPlayingOpen.Get() {
							return style.Top(safeTop + 82)
						}
						return style.Top(max(float32(72), safeTop+68))
					}
					if a.nowPlayingOpen.Get() {
						return style.Bottom(24)
					}
					return style.Bottom(102)
				}),
			).PassThrough(true).Children(func() {
				enterY := float32(12)
				if peekMobileLayout(c) {
					enterY = -12
				}
				pillAttrs := []style.Attr{
					style.MaxWidth(style.Fill),
					style.Padding(10, 16, 10, 12),
					style.Radius(20),
					style.BorderWidth(1),
					style.Align(style.Center),
					style.Gap(10),
					style.Dynamic(func() style.Attr {
						pal := a.palette()
						darkStyle := a.darkMode.Get() || a.nowPlayingOpen.Get()
						if darkStyle {
							border := style.RGBA(255, 255, 255, 0.92)
							if isErr {
								border = pal.Danger.Alpha(0.40)
							} else if kind == toastKindRoom {
								border = pal.Accent.Alpha(0.32)
							}
							return style.Of(
								style.Background(style.Hex("#F7F8FC")),
								style.BorderColor(border),
								style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: style.RGBA(0, 0, 0, 0.48)}),
							)
						}
						border := style.RGBA(255, 255, 255, 0.10)
						if isErr {
							border = pal.Danger.Alpha(0.45)
						} else if kind == toastKindRoom {
							border = pal.Accent.Alpha(0.38)
						}
						return style.Of(
							style.Background(style.Hex("#1A1C24")),
							style.BorderColor(border),
							style.Shadow(style.BoxShadow{X: 0, Y: 10, Blur: 28, Spread: 0, Color: style.RGBA(15, 23, 42, 0.28)}),
						)
					}),
				}
				if !a.isHeadless {
					pillAttrs = append(pillAttrs, style.Enter(style.Y(enterY), style.Scale(0.94), style.Opacity(0)), ui.Animate(&ui.Transition{Animation: ui.Snappy}))
				}
				ui.Row().Key("app-toast-" + msg).Style(pillAttrs...).Children(func() {
					ui.Box().Style(
						style.Width(22),
						style.Height(22),
						style.Radius(11),
						style.NoShrink(true),
						style.Background(func() style.Color {
							pal := a.palette()
							if isErr {
								return pal.Danger
							}
							return pal.Accent
						}),
						style.Align(style.Center),
						style.Justify(style.Center),
					).Children(func() {
						ui.Icon(badgeIcon).Style(style.Width(12), style.Height(12), style.TextColor(colorWhite))
					})
					ui.Text(msg).Style(
						style.FontSize(13.5),
						style.FontWeight(600),
						style.Shrink(1),
						style.MinWidth(0),
						style.TextColor(func() style.Color {
							if a.darkMode.Get() || a.nowPlayingOpen.Get() {
								return style.Hex("#14161D")
							}
							return style.Hex("#F7F8FC")
						}),
						style.MaxLines(2),
					)
				})
			})
		})
	})
}

func (a *App) openAddToPlaylistModal(tr bilibili.Track) {
	cp := tr
	a.addToPlTrack.Set(&cp)
	a.addToPlModalOpen.Set(true)
}
