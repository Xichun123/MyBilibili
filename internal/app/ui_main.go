package app

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

// View 构建每一帧的 MySpotify 风格原生界面。
func (a *App) View(c *ui.Context) {
	a.drainPendingUIActions()
	if a.themePref == "system" && !a.isHeadless {
		a.darkMode = mygo.Theme.IsDark()
	}
	pal := paletteFor(a.darkMode)
	uiTheme := buildUITheme(a.darkMode)
	mobile := a.isMobileLayout(c)

	vp := a.player.SyncVideoOnMainThread()
	snap := a.player.Snapshot()

	if snap.VideoMode == player.VideoTheater || snap.VideoMode == player.VideoFullScreen {
		a.nowPlayingOpen = true
	}

	if mobile {
		a.syncMobileSystemBars()
		if a.hasMobileSheetOpen() {
			// Vaul 抽屉展开时底页微缩显露深黑景深底色，状态栏与底层同步切为纯黑以彻底消除浅色顶栏割裂
			uiTheme.Background = ui.Hex("#050508")
		} else if a.nowPlayingOpen {
			if snap.VideoMode == player.VideoFullScreen {
				uiTheme.Background = ui.Hex("#050608")
			} else {
				uiTheme.Background = a.mobileNowPlayingTopBg(snap)
			}
		} else {
			uiTheme.Background = mobilePaletteFor(a.darkMode).Canvas
		}
	}
	c.SetTheme(uiTheme)

	if snap.Playing || snap.Loading || snap.Buffering {
		interval := 250 * time.Millisecond
		if snap.VideoMode != player.VideoOff && (snap.Buffering || vp == nil) {
			interval = 100 * time.Millisecond
		}
		c.After(interval)
	}
	a.dataMu.Lock()
	if a.toastMsg != "" && time.Now().After(a.toastUntil) {
		a.toastMsg = ""
	}
	toastMsg := a.toastMsg
	a.commentVisible = (!mobile && a.nowPlayingOpen && a.nowPlayingTab == 1) || (mobile && a.commentSheetOpen)
	a.dataMu.Unlock()

	a.handleShortcuts(c, snap)

	rootBg := pal.Canvas
	if mobile {
		rootBg = uiTheme.Background
	}

	ui.Box(c).Fill().Background(rootBg).Children(func() {
		if mobile {
			if !a.nowPlayingOpen {
				a.renderMobileShell(c, pal, snap)
			} else {
				a.renderMobileNowPlaying(c, pal, snap, vp)
			}
		} else if !a.nowPlayingOpen {
			ui.Column(c).Fill().Children(func() {
				ui.Row(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Clip().Children(func() {
					a.renderSidebar(c, pal)
					ui.Box(c).Width(1).FillHeight().Shrink(0).Background(pal.Border)
					ui.Box(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Clip().Children(func() {
						a.renderMainContent(c, pal, snap)
					})
				})
				a.renderPlayerBar(c, pal, snap)
			})
			if a.queueDrawerOpen {
				a.renderQueueDrawer(c, pal, snap)
			}
		} else {
			a.renderNowPlaying(c, pal, snap, vp)
		}

		if mobile && a.commentSheetOpen {
			a.renderMobileCommentsSheet(c, snap)
		}
		if a.loginModalOpen {
			if mobile {
				a.renderMobileLoginSheet(c)
			} else {
				a.renderLoginModal(c, pal)
			}
		}
		if a.lyricModalOpen {
			if mobile {
				a.renderMobileLyricSearchSheet(c)
			} else {
				a.renderLyricSearchModal(c, pal)
			}
		}
		if a.addToPlModalOpen && a.addToPlTrack != nil {
			if mobile {
				a.renderMobileAddToPlaylistSheet(c, *a.addToPlTrack)
			} else {
				a.renderAddToPlaylistModal(c, pal, *a.addToPlTrack)
			}
		}
		if mobile && a.mobileNewPlSheetOpen {
			a.renderMobileNewPlaylistSheet(c)
		}
		if a.renamePlModalOpen {
			if pl, ok := a.renamePlaylistTarget(); !ok {
				a.closeRenamePlaylist()
			} else if mobile {
				a.renderMobileRenamePlaylistSheet(c, pl)
			} else {
				a.renderRenamePlaylistModal(c, pal, pl)
			}
		}
		if !mobile && a.isUpdateModalOpen() {
			a.renderDesktopUpdateModal(c, pal)
		}
		if toastMsg != "" {
			a.renderToast(c, pal, toastMsg)
		}
	})
}

func (a *App) handleShortcuts(c *ui.Context, snap player.Snapshot) {
	if c.FocusTakesText() {
		return
	}
	if c.Shortcut(0, ui.KeySpace) && snap.Track != nil {
		a.player.TogglePlayPause()
	}
	if c.Shortcut(0, ui.KeyBracketLeft) && snap.Track != nil {
		a.AdjustLyricOffset(-0.5)
	}
	if c.Shortcut(0, ui.KeyBracketRight) && snap.Track != nil {
		a.AdjustLyricOffset(0.5)
	}
	if c.Shortcut(0, ui.KeyM) && snap.Track != nil {
		a.toggleVideoMode()
	}
	if c.Shortcut(0, ui.KeyL) && snap.Track != nil && (snap.VideoMode == player.VideoTheater || snap.VideoMode == player.VideoFullScreen) {
		next := !a.mvLyricsVisible
		a.SetMVLyricsVisible(next)
		if next {
			a.showToast("已显示 MV 叠加歌词")
		} else {
			a.showToast("已隐藏 MV 叠加歌词")
		}
	}
	if c.Shortcut(0, ui.KeyEscape) || c.Shortcut(0, ui.KeyBack) {
		if a.loginModalOpen {
			a.CloseLoginModal()
			return
		}
		if a.mobileNewPlSheetOpen {
			a.mobileNewPlSheetOpen = false
			return
		}
		if a.renamePlModalOpen {
			a.closeRenamePlaylist()
			return
		}
		if a.isUpdateModalOpen() {
			a.closeUpdateModal()
			return
		}
		if a.lyricModalOpen {
			a.lyricModalOpen = false
			a.lyricModalNetEaseOnly = false
			return
		}
		if a.commentSheetOpen {
			if a.commentMobileFloorID != "" {
				a.commentMobileFloorID = ""
			} else {
				a.commentSheetOpen = false
			}
			return
		}
		if a.addToPlModalOpen {
			a.addToPlModalOpen = false
			return
		}
		if a.audioQualityOpen || a.npQualityOpen {
			a.audioQualityOpen = false
			a.npQualityOpen = false
			return
		}
		if a.queueDrawerOpen {
			a.queueDrawerOpen = false
			return
		}
		if snap.VideoMode == player.VideoFullScreen {
			if a.isMobileLayout(c) {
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
		if a.nowPlayingOpen {
			if snap.VideoMode != player.VideoOff {
				a.setVideoModeWithWindow(player.VideoOff)
				return
			}
			if a.isMobileLayout(c) && a.mobileNPLyrics {
				a.mobileNPLyrics = false
				return
			}
			a.nowPlayingOpen = false
			return
		}
		if a.page == PageVideoDetail {
			if a.prevPage != "" && a.prevPage != PageVideoDetail {
				a.page = a.prevPage
			} else {
				a.page = PageDiscover
			}
			return
		}
		if a.isMobileLayout(c) && a.page == PageSettings && a.mobileSettingsSub != "" {
			a.mobileSettingsSub = ""
			return
		}
		if a.isMobileLayout(c) && a.page != PageDiscover {
			a.page = PageDiscover
			return
		}
	}
}

func (a *App) toggleVideoMode() {
	snap := a.player.Snapshot()
	if snap.VideoMode == player.VideoOff {
		a.nowPlayingOpen = true
		a.mvLastPointerMove = time.Now()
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
			mygo.SetOrientations(mygo.OrientationAny)
		}
	} else if w != nil {
		if mode == player.VideoFullScreen {
			w.SetFullScreen(true)
		} else if w.IsFullScreen() {
			w.SetFullScreen(false)
		}
	}
	if mode != player.VideoOff {
		a.nowPlayingOpen = true
		a.mvLastPointerMove = time.Now()
	}
	a.player.SetVideoMode(mode)
}

func (a *App) renderSidebar(c *ui.Context, pal Palette) {
	tb := c.TitleBar()
	topInset := tb.Height
	if topInset < 42 {
		topInset = 42
	}

	pinnedCount := 0
	if a.cacheMgr != nil {
		pinnedCount = len(a.cacheMgr.ListPinned())
	}

	ui.Column(c).Width(232).FillHeight().Background(pal.Sidebar).Children(func() {
		// 顶部标题栏拖拽区（适配 macOS 红黄绿交通灯）
		ui.Row(c).FillWidth().Height(topInset).Shrink(0).Padding(0, 16, 4, 16).AlignItems(ui.End).DragWindow().Children(func() {
			ui.Text(c, "MyBilibili").FontSize(16).FontWeight(800).LetterSpacing(-0.2).TextColor(pal.Text)
		})

		ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Padding(10, 10, 10, 10).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
				a.navItem(c, pal, PageDiscover, iconHome, "发现音乐", 0)
				a.navItem(c, pal, PageSearch, iconSearch, "搜索", 0)

				ui.Text(c, "音乐库").FontSize(11).FontWeight(700).TextColor(pal.TextMuted).Padding(14, 10, 4, 10)
				a.navItem(c, pal, PageFavorites, iconHeart, "我喜欢的音乐", len(a.store.Favorites()))
				a.navItem(c, pal, PageBiliFolders, iconFolder, "B 站收藏与合集", 0)
				a.navItem(c, pal, PageDownloads, iconDownload, "离线下载", pinnedCount)
				a.navItem(c, pal, PageHistory, iconHistory, "最近播放", 0)
				a.navItem(c, pal, PageSettings, iconSettings, "外观与设置", 0)

				ui.Box(c).FillWidth().Height(1).Background(pal.Border).Margin(10, 8, 8, 8)

				// 我的歌单
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(2, 10, 6, 10).Children(func() {
					ui.Text(c, "我的歌单").FontSize(11).FontWeight(700).TextColor(pal.TextMuted)
				})

				ui.Row(c).FillWidth().Gap(6).Padding(0, 4, 6, 4).AlignItems(ui.Center).Children(func() {
					inp := ui.TextInput(c.Key("new-pl-input"), &a.newPlaylistName).Placeholder("新建歌单…").Grow(1)
					if inp.Submitted() {
						a.createPlaylistFromInput()
					}
					if iconButton(c.Key("new-pl-btn"), iconPlus, 14, pal.TextSecondary, "创建歌单").Clicked() {
						a.createPlaylistFromInput()
					}
				})

				for _, pl := range a.store.Playlists() {
					a.renderSidebarPlaylistItem(c, pal, pl)
				}
			})
		})

		// 底部贴边账号栏（顶部分隔线 + 真实圆形头像 + 单行昵称 + 右侧上下箭头，点击展开账号菜单或登录弹窗）
		a.dataMu.RLock()
		user := a.user
		a.dataMu.RUnlock()

		ui.Column(c).FillWidth().Shrink(0).Children(func() {
			ui.Box(c).FillWidth().Height(1).Background(pal.Border)
			card := ui.ButtonBase(c.Key("sidebar-account")).FillWidth().Padding(11, 14).Background(ui.Color{}).
				FocusRing(false).Label("B 站账号").Cursor(ui.CursorPointer)
			if card.Hovered() || a.accountMenuOpen {
				card.Background(pal.Hover)
			}
			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					var avatarBmp *ui.Bitmap
					if user != nil && user.Avatar != "" {
						avatarBmp, _ = a.getCover(user.Avatar)
					}
					ui.Box(c).Size(28, 28).Radius(14).Clip().Background(pal.Hover).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						if avatarBmp != nil {
							ui.Image(c, avatarBmp).Fill().Fit(ui.Cover)
						} else {
							ui.Icon(c, iconUser).Size(14, 14).TextColor(pal.TextSecondary)
						}
					})
					if user != nil {
						ui.Text(c, user.Name).FontSize(13.5).FontWeight(600).TextColor(pal.Text).SingleLine().Grow(1)
					} else {
						ui.Text(c, "登录 B 站").FontSize(13.5).FontWeight(500).TextColor(pal.TextSecondary).SingleLine().Grow(1)
					}
					ui.Icon(c, iconChevronsUpDown).Size(14, 14).TextColor(pal.TextMuted)
				})
			})
			if card.Clicked() {
				if user != nil {
					a.accountMenuOpen = !a.accountMenuOpen
				} else {
					a.accountMenuOpen = false
					a.OpenLoginModal()
				}
			}

			if user != nil {
				ui.PopoverBase(c.Key("sidebar-account-pop"), card, &a.accountMenuOpen, func(panel ui.Element) {
					panelBg := ui.Hex("#1F212B")
					panelEdge := ui.RGBA(255, 255, 255, 0.12)
					if !pal.Dark {
						panelBg = ui.Hex("#FFFFFF")
						panelEdge = ui.RGBA(15, 23, 42, 0.08)
					}
					panel.AttachTo(card, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 8, 0).Width(212).Padding(8).
						Radius(14).Background(panelBg).Border(0.5, panelEdge).Shadow(0, 12, 32, -4, ui.RGBA(0, 0, 0, 0.24)).
						Gap(4).Label("账号操作菜单")

					status := "已登录 B 站"
					if user.VIPLabel != "" {
						status = user.VIPLabel
					}
					ui.Column(c).FillWidth().Padding(4, 8, 6, 8).Gap(2).Children(func() {
						ui.Text(c, user.Name).FontSize(13).FontWeight(700).TextColor(pal.Text).SingleLine()
						ui.Text(c, status).FontSize(11).TextColor(pal.TextMuted).SingleLine()
					})
					ui.Box(c).FillWidth().Height(1).Background(pal.Border)

					menuBtn := func(key, title string, danger bool) bool {
						fg := pal.Text
						if danger {
							fg = pal.Accent
						}
						b := ui.ButtonBase(c.Key(key)).FillWidth().Padding(7, 8).Radius(7).FocusRing(false).Label(title).Cursor(ui.CursorPointer)
						if b.Hovered() {
							b.Background(pal.Hover)
						}
						b.Children(func() {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
								ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(fg).SingleLine()
							})
						})
						return b.Clicked()
					}

					if menuBtn("acc-folders", "我的 B 站收藏与合集", false) {
						a.accountMenuOpen = false
						a.page = PageBiliFolders
					}
					if menuBtn("acc-refresh", "刷新账号与收藏", false) {
						a.accountMenuOpen = false
						go a.RefreshAccount()
						a.showToast("正在刷新 B 站账号与收藏夹…")
					}
					if menuBtn("acc-logout", "退出登录", true) {
						a.accountMenuOpen = false
						a.Logout()
					}
				})
			}
		})
	})
}

func (a *App) navItem(c *ui.Context, pal Palette, target PageID, icon *ui.SVG, label string, count int) {
	active := a.page == target
	targetBg := ui.Color{}
	fg := pal.TextSecondary
	if active {
		targetBg = pal.AccentSoft
		fg = pal.Accent
	}
	item := ui.ButtonBase(c.Key("nav-"+string(target))).FillWidth().Padding(8, 10).Radius(9).
		FocusRing(false).Label(label).Cursor(ui.CursorPointer)
	if !active && item.Hovered() {
		targetBg = pal.Hover
		fg = pal.Text
	}
	item.Background(item.AnimateColor("nav-bg", targetBg, ui.Animation{Duration: 130 * time.Millisecond}))
	item.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Icon(c, icon).Size(16, 16).TextColor(fg)
			if active {
				ui.Text(c, label).FontSize(13.5).FontWeight(700).TextColor(fg).SingleLine().Grow(1)
			} else {
				ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(fg).SingleLine().Grow(1)
			}
			if count > 0 {
				ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11).FontFeatures("tnum").TextColor(pal.TextMuted)
			} else if target == PageSettings && a.hasVisibleUpdateBadge() {
				ui.Box(c).Size(7, 7).Radius(3.5).Background(pal.Accent)
			}
		})
	})
	if item.Clicked() {
		a.page = target
		if target == PageBiliFolders && a.bili.Session().LoggedIn() {
			a.dataMu.RLock()
			needLoad := a.user == nil
			a.dataMu.RUnlock()
			if needLoad {
				go a.RefreshAccount()
			}
		}
	}
}

// renderSidebarPlaylistItem 渲染左侧栏单个歌单行：整行点击进入歌单页，右侧预留固定槽位放置重命名按钮。
// 重命名按钮与整行按钮同为外层容器的子节点（Absolute 兄弟层且排在其后），点击命中只落在重命名按钮上，
// 不会冒泡触发整行跳转；平时完全透明，悬停该行、键盘聚焦或当前选中时才柔和显现。
func (a *App) renderSidebarPlaylistItem(c *ui.Context, pal Palette, pl library.Playlist) {
	const editSlot = float32(24)
	active := a.page == PagePlaylist && a.selectedPlaylist == pl.ID
	item := ui.Box(c.Key("pl-item-"+pl.ID)).FillWidth()
	itemHovered := item.Hovered()
	item.Children(func() {
		targetBg := ui.Color{}
		fg := pal.TextSecondary
		if active {
			targetBg = pal.AccentSoft
			fg = pal.Accent
		} else if itemHovered {
			targetBg = pal.Hover
		}
		row := ui.ButtonBase(c.Key("pl-nav-"+pl.ID)).FillWidth().Padding(8, 10+editSlot+2, 8, 10).Radius(8).
			FocusRing(false).Label(pl.Name).Cursor(ui.CursorPointer)
		row.Background(row.AnimateColor("pl-bg", targetBg, ui.Animation{Duration: 120 * time.Millisecond}))
		row.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Children(func() {
				ui.Icon(c, iconPlaylist).Size(15, 15).TextColor(fg)
				ui.Text(c, pl.Name).FontSize(13).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, fmt.Sprintf("%d", len(pl.Tracks))).FontSize(11).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
			})
		})
		if row.Clicked() {
			a.selectedPlaylist = pl.ID
			a.page = PagePlaylist
		}

		ui.Column(c).Absolute().Top(0).Bottom(0).Right(5).Justify(ui.Center).PassThrough().Children(func() {
			edit := ui.ButtonBase(c.Key("pl-rename-"+pl.ID)).Size(editSlot, editSlot).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Cursor(ui.CursorPointer).
				Label("重命名歌单：" + pl.Name).Tooltip("重命名")
			editFg := pal.TextMuted
			editBg := ui.Color{}
			if edit.Hovered() {
				editFg = pal.Text
				editBg = pal.Hover
				if active {
					editFg = pal.Accent
					editBg = pal.Accent.Alpha(0.12)
				}
			}
			shown := float32(0)
			if itemHovered || active || edit.FocusWithin() {
				shown = 1
			}
			edit.Opacity(edit.AnimateTo("pl-rename-fade", shown, ui.Animation{Duration: 120 * time.Millisecond}))
			edit.Background(edit.AnimateColor("pl-rename-bg", editBg, ui.Animation{Duration: 110 * time.Millisecond})).TextColor(editFg)
			edit.Children(func() {
				ui.Icon(c, iconEdit).Size(13, 13)
			})
			if edit.Clicked() {
				a.openRenamePlaylist(pl)
			}
		})
	})
}

func (a *App) createPlaylistFromInput() {
	name := strings.TrimSpace(a.newPlaylistName)
	if name == "" {
		return
	}
	pl, err := a.store.CreatePlaylist(name, nil)
	if err != nil {
		a.showToast(err.Error())
		return
	}
	a.newPlaylistName = ""
	a.selectedPlaylist = pl.ID
	a.page = PagePlaylist
	a.showToast("已创建歌单：" + pl.Name)
}

// renderPlayerBar 完全复刻 MySpotify 的悬浮底部播放条：
// 左侧封面+歌名+红心，中间矢量图标播控+丝滑自绘进度条，右侧 MV/桌面歌词/歌词页/音质/竖直音量弹窗/队列。
func (a *App) renderPlayerBar(c *ui.Context, pal Palette, snap player.Snapshot) {
	bar := ui.Column(c).FillWidth().Height(88).Shrink(0).Background(pal.PlayerBar)
	if !pal.Dark {
		bar.Shadow(0, -2, 14, 0, ui.RGBA(15, 23, 42, 0.045))
	}
	bar.Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(pal.Border)
		ui.Row(c).Grow(1).FillWidth().Padding(4, 20, 6, 20).AlignItems(ui.Center).Gap(16).Children(func() {
			// 左区：封面（点击展开全屏正在播放页）+ 曲目信息 + 红心
			ui.Row(c).Width(252).AlignItems(ui.Center).Gap(12).Children(func() {
				if snap.Track != nil {
					bmp, _ := a.getCover(snap.Track.CoverURL)
					coverBtn := ui.ButtonBase(c.Key("bar-cover-"+snap.Track.Key())).Size(52, 52).Radius(9).Clip().Background(pal.SurfaceRaised).
						Shadow(0, 3, 10, 0, ui.RGBA(0, 0, 0, 0.16)).
						FocusRing(false).Label("展开正在播放").Tooltip("打开全屏播放与歌词").Cursor(ui.CursorPointer)
					cScale := float32(1)
					if coverBtn.Pressed() {
						cScale = 0.94
					} else if coverBtn.Hovered() {
						cScale = 1.04
					}
					cs := coverBtn.AnimateTo("bar-cov-scale", cScale, ui.Snappy)
					coverBtn.Scale(cs, cs)
					coverBtn.Children(func() {
						renderFadeCover(c, coverBtn, bmp, 20, pal.Accent)
					})
					if coverBtn.Clicked() {
						a.nowPlayingOpen = true
					}

					info := ui.ButtonBase(c.Key("bar-info")).Grow(1).MinWidth(0).FocusRing(false).Label(snap.Track.DisplayTitle()).Cursor(ui.CursorPointer)
					info.Children(func() {
						ui.Column(c).FillWidth().Gap(2).Children(func() {
							ui.Text(c, snap.Track.DisplayTitle()).FontSize(13.5).FontWeight(700).TextColor(pal.Text).SingleLine()
							sub := snap.Track.Subtitle()
							if snap.StatusText != "" {
								sub = snap.StatusText
							}
							ui.Text(c, sub).FontSize(11.5).TextColor(pal.TextMuted).SingleLine()
						})
					})
					if info.Clicked() {
						a.nowPlayingOpen = true
					}

					liked := a.store.IsFavorite(snap.Track.Key())
					hIcon := iconHeart
					hColor := pal.TextMuted
					hLabel := "喜欢"
					if liked {
						hIcon = iconHeartFill
						hColor = pal.Accent
						hLabel = "取消喜欢"
					}
					if iconButton(c.Key("bar-fav"), hIcon, 16, hColor, hLabel).Clicked() {
						nowLiked, _ := a.store.ToggleFavorite(*snap.Track)
						if nowLiked {
							a.showToast("已加入我喜欢的音乐")
						} else {
							a.showToast("已取消喜欢")
						}
					}
				} else {
					ui.Box(c).Size(52, 52).Radius(8).Background(pal.Card).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Text(c, "♪").FontSize(20).TextColor(pal.TextMuted)
					})
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Text(c, "尚未播放").FontSize(13).FontWeight(600).TextColor(pal.TextSecondary)
						ui.Text(c, "从发现或搜索点歌开始").FontSize(11.5).TextColor(pal.TextMuted)
					})
				}
			})

			// 中区：MySpotify 风格居中矢量播控 + 自绘丝滑进度条
			ui.Column(c).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					shuffleColor := pal.TextMuted
					if snap.LoopMode == player.LoopShuffle {
						shuffleColor = pal.Accent
					}
					if iconButton(c.Key("bar-shuffle"), iconShuffle, 15, shuffleColor, "切换播放模式").Clicked() {
						a.player.CycleLoopMode()
					}
					if iconButton(c.Key("bar-prev"), iconPrev, 18, pal.Text, "上一首").Clicked() {
						a.player.Previous()
					}
					if playButton(c.Key("bar-play"), snap.Playing, 22, pal.Text).Clicked() {
						a.player.TogglePlayPause()
					}
					if iconButton(c.Key("bar-next"), iconNext, 18, pal.Text, "下一首").Clicked() {
						a.player.Next()
					}
					repIcon := iconRepeat
					repColor := pal.TextMuted
					if snap.LoopMode == player.LoopOne {
						repIcon = iconRepeat1
						repColor = pal.Accent
					} else if snap.LoopMode == player.LoopList {
						repColor = pal.TextSecondary
					}
					if iconButton(c.Key("bar-repeat"), repIcon, 15, repColor, snap.LoopMode.Label()).Clicked() {
						a.player.CycleLoopMode()
					}
				})

				ui.Row(c).FillWidth().MaxWidth(540).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, formatDuration(snap.Position)).FontSize(11).FontFeatures("tnum").TextColor(pal.TextMuted).Width(56).NoWrap().TextAlign(ui.End)
					scrubber(
						c.Key("bar-scrub"),
						&a.barScrub,
						snap.Position,
						snap.Duration,
						snap.Speed,
						snap.Playing,
						pal.Text.Alpha(0.14),
						pal.Text.Alpha(0.88),
						14,
						func(target time.Duration) {
							if snap.Track != nil {
								a.player.Seek(target)
							}
						},
					).Grow(1)
					ui.Text(c, formatDuration(snap.Duration)).FontSize(11).FontFeatures("tnum").TextColor(pal.TextMuted).Width(56).NoWrap()
				})
			})

			// 右区：MV 开关、桌面歌词开关、全屏歌词、音质标、倍速、AppKit 竖直音量弹窗、待播队列
			ui.Row(c).MinWidth(252).AlignItems(ui.Center).Justify(ui.End).Gap(6).Children(func() {
				if snap.Track != nil {
					mvOn := snap.VideoMode != player.VideoOff
					if pillBadge(c.Key("bar-mv"), "MV", "切换原视频 / MV (M)", mvOn, pal.Text, pal.Canvas) {
						a.toggleVideoMode()
					}
				}

				if deskSupported {
					dkColor := pal.TextMuted
					if a.deskCfg.Enabled {
						dkColor = pal.Accent
					}
					if iconButton(c.Key("bar-desk"), iconDesk, 16, dkColor, "桌面悬浮歌词").Clicked() {
						a.SetDeskEnabled(!a.deskCfg.Enabled)
					}
				}

				if snap.Track != nil {
					if iconButton(c.Key("bar-lyrics"), iconLyrics, 16, pal.TextSecondary, "全屏播放与歌词").Clicked() {
						a.nowPlayingOpen = true
						a.nowPlayingTab = 0
					}
				}

				if snap.AudioQuality != "" {
					a.renderAudioQualityButton(c, pal, snap, false)
				}

				// 倍速胶囊
				speedLbl := fmt.Sprintf("%.2gx", snap.Speed)
				if pillBadge(c.Key("bar-speed"), speedLbl, "切换播放倍速", snap.Speed != 1.0, pal.TextSecondary, pal.Canvas) {
					speeds := []float64{0.75, 1.0, 1.25, 1.5, 2.0}
					next := 1.0
					for i, sp := range speeds {
						if snap.Speed < sp-0.01 {
							next = sp
							break
						}
						if i == len(speeds)-1 {
							next = speeds[0]
						}
					}
					a.player.SetSpeed(next)
				}

				// 音量图标按钮 + AppKit 风格竖直弹出滑块（支持滚轮直接调节）
				a.renderVolumePopover(c, pal, snap)

				qColor := pal.TextSecondary
				if a.queueDrawerOpen {
					qColor = pal.Accent
				}
				if iconButton(c.Key("bar-queue"), iconQueue, 16, qColor, "待播队列").Clicked() {
					a.queueDrawerOpen = !a.queueDrawerOpen
				}
			})
		})
	})
}

func (a *App) renderAudioQualityButton(c *ui.Context, pal Palette, snap player.Snapshot, darkTopDown bool) {
	openPtr := &a.audioQualityOpen
	btnKey := "bar-qual-btn"
	popKey := "bar-qual-pop"
	bg := pal.BadgeBg
	hoverBg := pal.Hover
	fg := pal.TextSecondary
	fontSize := float32(10.5)
	padV, padH := float32(3), float32(7)
	radius := float32(6)
	if darkTopDown {
		openPtr = &a.npQualityOpen
		btnKey = "np-qual-btn"
		popKey = "np-qual-pop"
		bg = colorWhite.Alpha(0.12)
		hoverBg = colorWhite.Alpha(0.20)
		fg = colorWhite
		fontSize = 11
		padV, padH = 4, 10
		radius = 12
	}

	b := ui.ButtonBase(c.Key(btnKey)).Padding(padV, padH).Radius(radius).Background(bg).
		FocusRing(false).Label("切换音质").Tooltip("点击切换当前曲目音质").Cursor(ui.CursorPointer)
	if b.Hovered() || *openPtr {
		b.Background(hoverBg)
	}
	b.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, snap.AudioQuality).FontSize(fontSize).FontWeight(600).TextColor(fg).NoWrap()
			ui.Icon(c, iconDown).Size(11, 11).TextColor(fg.Alpha(0.75))
		})
	})
	if b.Clicked() {
		*openPtr = !*openPtr
		if *openPtr && snap.OfflinePlaying && len(snap.AvailableQualities) == 0 {
			a.player.EnsureStreamOptions()
		}
	}

	ui.PopoverBase(c.Key(popKey), b, openPtr, func(panel ui.Element) {
		popPal := pal
		panelBg := ui.Hex("#1F212B")
		panelEdge := ui.RGBA(255, 255, 255, 0.12)
		if darkTopDown {
			popPal = paletteFor(true)
		} else if !pal.Dark {
			panelBg = ui.Hex("#FFFFFF")
			panelEdge = ui.RGBA(15, 23, 42, 0.08)
		}

		anchorSelf, anchorRef := ui.AnchorTop, ui.AnchorBottom
		marginTop, marginBot := float32(0), float32(10)
		if darkTopDown {
			anchorSelf, anchorRef = ui.AnchorBottom, ui.AnchorTop
			marginTop, marginBot = 8, 0
		}

		panel.AttachTo(b, anchorSelf, anchorRef).Margin(marginTop, 0, marginBot, 0).Width(216).Padding(10).
			Radius(12).Background(panelBg).Border(0.5, panelEdge).Shadow(0, 10, 28, -4, ui.RGBA(0, 0, 0, 0.30)).
			Gap(6).Label("切换音质面板")

		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(2, 6, 4, 6).Children(func() {
			ui.Text(c, "切换音质").FontSize(12).FontWeight(700).TextColor(popPal.Text).NoWrap()
			ui.Text(c, "默认："+audioPrefLabel(snap.PreferredAudioID)).FontSize(10.5).TextColor(popPal.TextMuted).NoWrap()
		})

		if snap.OfflinePlaying {
			ui.Box(c).FillWidth().Padding(4, 8).Radius(6).Background(popPal.AccentSoft).Children(func() {
				ui.Text(c, "当前正播本地离线文件").FontSize(11).TextColor(popPal.Accent).NoWrap()
			})
		}

		if len(snap.AvailableQualities) == 0 {
			msg := "暂无可切换的其他音质"
			if snap.OfflinePlaying {
				msg = "正在获取在线可选音质…"
			}
			ui.Text(c, msg).FontSize(12).TextColor(popPal.TextMuted).Padding(6, 6)
			return
		}

		ui.Column(c).FillWidth().Gap(3).Children(func() {
			for _, opt := range snap.AvailableQualities {
				active := !snap.OfflinePlaying && snap.AudioQualityID == opt.ID
				rowBg := ui.Color{}
				lblColor := popPal.Text
				if active {
					rowBg = popPal.AccentSoft
					lblColor = popPal.Accent
				}
				row := ui.ButtonBase(c.Key(fmt.Sprintf("%s-opt-%d", popKey, opt.ID))).FillWidth().Padding(7, 8).Radius(8).
					Background(rowBg).FocusRing(false).Label(opt.Label).Cursor(ui.CursorPointer)
				if !active && row.Hovered() {
					row.Background(popPal.Hover)
				}
				row.Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Text(c, opt.Label).FontSize(12.5).FontWeight(600).TextColor(lblColor).NoWrap()
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							hint := ""
							if opt.IsFLAC {
								hint = "FLAC"
							} else if opt.Bandwidth > 0 {
								hint = fmt.Sprintf("%dk", opt.Bandwidth/1000)
							}
							if hint != "" {
								ui.Text(c, hint).FontSize(10.5).FontFeatures("tnum").TextColor(popPal.TextMuted).NoWrap()
							}
							ui.Box(c).Size(14, 14).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								if active {
									ui.Icon(c, iconCheck).Size(13, 13).TextColor(popPal.Accent)
								}
							})
						})
					})
				})
				if row.Clicked() {
					a.SelectTrackAudioQuality(opt)
				}
			}
		})
	})
}

func (a *App) renderVolumePopover(c *ui.Context, pal Palette, snap player.Snapshot) {
	vol := snap.Volume
	if snap.Muted {
		vol = 0
	}
	b := iconButton(c.Key("bar-vol-btn"), volumeIcon(snap.Volume, snap.Muted), 16, pal.TextSecondary, "音量")
	if b.Clicked() {
		a.volumeOpen = !a.volumeOpen
	}
	b.HandleInput(func(ev ui.InputEvent) bool {
		return handleVolumeScroll(ev, vol, func(nv float64) {
			a.player.SetVolume(nv)
			_ = a.store.SetVolume(nv)
		})
	})

	ui.PopoverBase(c.Key("bar-vol-pop"), b, &a.volumeOpen, func(panel ui.Element) {
		panelBg := ui.Hex("#1F212B")
		panelEdge := ui.RGBA(255, 255, 255, 0.12)
		if !pal.Dark {
			panelBg = ui.Hex("#FFFFFF")
			panelEdge = ui.RGBA(15, 23, 42, 0.08)
		}
		panel.AttachTo(b, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 10, 0).Width(50).Padding(12, 0, 12, 0).
			Radius(12).Background(panelBg).Border(0.5, panelEdge).Shadow(0, 8, 24, -4, ui.RGBA(0, 0, 0, 0.28)).
			AlignItems(ui.Center).Gap(8).Label("音量调节")

		ui.Textf(c, "%d%%", int(vol*100+0.5)).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
		// MyGo 内置 ui.Slider 仅支持横向绘制，竖直滑块必须使用 ui.SliderBase().Vertical() 并自绘轨道与圆点
		s := ui.SliderBase(c.Key("bar-vol-slider"), &vol, 0, 1).Vertical().Size(28, 112).Padding(7, 0).FocusRing(false).Label("音量").Cursor(ui.CursorPointer)
		s.Draw(func(p *ui.Painter, r ui.Rect) {
			const (
				trackW float32 = 4
				knobD  float32 = 14
			)
			cx := r.X + r.W/2
			top := r.Y + knobD/2
			bot := r.Y + r.H - knobD/2
			span := max(float32(1), bot-top)
			frac := float32(min(1, max(0, vol)))
			yKnob := bot - frac*span
			p.Fill(ui.Rect{X: cx - trackW/2, Y: top, W: trackW, H: span}, pal.Text.Alpha(0.16), trackW/2)
			if bot-yKnob > 0.5 {
				p.Fill(ui.Rect{X: cx - trackW/2, Y: yKnob, W: trackW, H: bot - yKnob}, pal.Accent, trackW/2)
			}
			knob := ui.Rect{X: cx - knobD/2, Y: yKnob - knobD/2, W: knobD, H: knobD}
			p.Shadow(knob, knobD/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.28))
			p.Fill(knob, colorWhite, knobD/2)
		})
		if s.Changed() {
			a.player.SetVolume(vol)
			_ = a.store.SetVolume(vol)
		}
		if iconButton(c.Key("bar-vol-mute"), volumeIcon(snap.Volume, snap.Muted), 14, pal.TextSecondary, "静音").Clicked() {
			a.player.ToggleMute()
		}
	})
}

func (a *App) renderQueueDrawer(c *ui.Context, pal Palette, snap player.Snapshot) {
	const topPad float32 = 22
	const drawerW float32 = 360

	// Vaul 风格全窗遮罩 + 右侧滑入抽屉：覆盖整窗消除侧边栏断层，顶部对齐窗口主标题区
	ui.Box(c.Key("desk-queue-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-queue-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			FocusRing(false).Label("关闭队列遮罩")
		scrimAlpha := float32(0.22)
		if pal.Dark {
			scrimAlpha = 0.44
		}
		if !a.isHeadless {
			entered := ui.Local(scrim, "q-scrim-in", func() bool { return false })
			if !*entered {
				*entered = true
				scrim.Jump("q-scrim-op", 0)
				c.Invalidate()
			}
			op := scrim.AnimateTo("q-scrim-op", 1, ui.Animation{Spring: vaulSheetSpring})
			scrim.Background(ui.RGBA(0, 0, 0, scrimAlpha*op))
		} else {
			scrim.Background(ui.RGBA(0, 0, 0, scrimAlpha))
		}
		if scrim.Clicked() {
			a.queueDrawerOpen = false
		}

		panel := ui.Column(c.Key("desk-queue-panel")).Absolute().Top(0).Right(0).Bottom(0).Width(drawerW).
			Background(pal.Card).Border(0.5, pal.Border).
			Shadow(-10, 0, 36, 0, ui.RGBA(0, 0, 0, 0.24)).
			Padding(topPad, 16, 16, 16).Gap(12)
		panel.Clicked() // 拦截抽屉内空白点击，防止透传触发遮罩关闭
		if !a.isHeadless {
			entered := ui.Local(panel, "q-panel-in", func() bool { return false })
			pose := ui.Pose{}
			if !*entered {
				pose, *entered = ui.Pose{X: drawerW, Fade: 0.2}, true
				c.Invalidate()
			}
			panel.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
		}

		panel.Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).DragWindow().Children(func() {
				ui.Text(c, fmt.Sprintf("待播队列 (%d)", len(snap.Queue))).FontSize(16).FontWeight(700).TextColor(pal.Text)
				if iconButton(c.Key("queue-close"), iconClose, 15, pal.TextSecondary, "关闭队列").Clicked() {
					a.queueDrawerOpen = false
				}
			})
			if len(snap.Queue) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, iconQueue).Size(28, 28).TextColor(pal.TextMuted)
					ui.Text(c, "队列还是空的，点选任意歌曲开始播放").FontSize(13).TextColor(pal.TextMuted)
				})
				return
			}
			ui.Scroll(c.Key("desk-queue-scroll")).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(3).Children(func() {
					for i, tr := range snap.Queue {
						active := i == snap.QueueIndex
						targetBg := ui.Color{}
						titleColor := pal.Text
						if active {
							targetBg = pal.AccentSoft
							titleColor = pal.Accent
						}
						bmp, _ := a.getCover(tr.CoverURL)
						row := ui.Row(c.Key(fmt.Sprintf("q-item-%d-%s", i, tr.Key()))).FillWidth().Padding(7, 8).Radius(9).AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer)
						if !active && row.Hovered() {
							targetBg = pal.Hover
						}
						row.Background(row.AnimateColor("q-row-bg", targetBg, ui.Animation{Duration: 120 * time.Millisecond}))
						row.Children(func() {
							thumb := ui.Box(c.Key(fmt.Sprintf("q-cov-%d-%s", i, tr.Key()))).Size(36, 36).Radius(7).Clip().Shrink(0).Background(pal.SurfaceRaised)
							thumb.Children(func() {
								renderFadeCover(c, thumb, bmp, 13, pal.TextMuted)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, tr.DisplayTitle()).FontSize(13).FontWeight(600).TextColor(titleColor).SingleLine()
								ui.Text(c, tr.Subtitle()).FontSize(11).TextColor(pal.TextMuted).SingleLine()
							})
							if iconButton(c.Key(fmt.Sprintf("q-rm-%d", i)), iconClose, 13, pal.TextMuted, "移除").Clicked() {
								a.player.RemoveFromQueue(i)
							}
						})
						if row.Clicked() {
							a.player.PlayAt(i)
						}
					}
				})
			})
		})
	})
}

func (a *App) renderLoginModal(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	qr := a.loginQRBmp
	qrURL := a.loginQRURL
	status := a.loginStatus
	cookieStatus := a.cookieStatus
	cookieBusy := a.cookieBusy
	a.dataMu.RUnlock()

	winW, _ := c.Size()
	modalW := float32(396)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}

	ui.Box(c.Key("desk-login-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-login-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(pal.Overlay).FocusRing(false).Label("关闭登录遮罩")
		if scrim.Clicked() {
			a.CloseLoginModal()
		}
		// 居中容器与遮罩同为 Absolute 兄弟节点，确保弹窗严格绘制并命中在半透明遮罩之上
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			card := ui.Column(c.Key("desk-login-card")).Width(modalW).Padding(22).AlignItems(ui.Center).Gap(14)
			deskCardStyle(card, pal, 18)
			card.Shadow(0, 20, 56, -8, ui.RGBA(0, 0, 0, 0.36))
			card.Clicked() // 拦截弹窗内空白点击，避免误触背板关闭
			if !a.isHeadless {
				entered := ui.Local(card, "modal-in", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: 14, Scale: 0.96, Fade: 0.55}, true
					c.Invalidate()
				}
				card.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
			}
			card.Children(func() {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Text(c, "登录 B 站账号").FontSize(18).FontWeight(800).TextColor(pal.Text)
					ui.Text(c, "登录后同步个人收藏夹、订阅合集、稍后再看与高音质").FontSize(12).TextColor(pal.TextMuted).TextAlign(ui.Center)
				})

				deskSpringSegmented(c, "desk-login-tab", []string{"扫码登录", "粘贴 Cookie"}, a.loginTab, pal, false, func(idx int) {
					a.loginTab = idx
				}).FillWidth()

				if a.loginTab == 0 {
					ui.Box(c).Size(200, 200).Radius(14).Background(colorWhite).Padding(10).
						Shadow(0, 4, 16, 0, ui.RGBA(0, 0, 0, 0.08)).Children(func() {
						if qr != nil {
							ui.Image(c, qr).Fill().Fit(ui.Contain)
						} else {
							ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, "正在加载二维码…").FontSize(13).TextColor(ui.Hex("#333333"))
							})
						}
					})

					ui.Text(c, status).FontSize(12.5).TextColor(pal.Accent).TextAlign(ui.Center)

					ui.Row(c).Gap(8).Wrap().Justify(ui.Center).Children(func() {
						if qrURL != "" && !a.isHeadless {
							if ui.Button(c.Key("qr-copy"), "复制扫码链接").Clicked() {
								mygo.Clipboard.WriteText(qrURL)
								a.showToast("已复制登录链接，可发给另一台设备打开")
							}
						}
						if ui.Button(c.Key("qr-refresh"), "刷新二维码").Clicked() {
							a.OpenLoginModal()
						}
						if ui.PrimaryButton(c.Key("qr-close"), "关闭").Clicked() {
							a.CloseLoginModal()
						}
					})
				} else {
					ui.Text(c, "在浏览器登录 bilibili.com 后复制 Cookie 或 SESSDATA 粘贴到下方：").
						FontSize(12).TextColor(pal.TextSecondary).TextAlign(ui.Center)
					inp := ui.TextInput(c.Key("cookie-input"), &a.cookieInput).
						Placeholder("SESSDATA=...; bili_jct=...; DedeUserID=...").FillWidth()
					if inp.Submitted() && !cookieBusy {
						a.LoginWithCookie(a.cookieInput)
					}
					if cookieStatus != "" {
						ui.Text(c, cookieStatus).FontSize(12.5).TextColor(pal.Accent).TextAlign(ui.Center)
					}
					ui.Row(c).Gap(8).Children(func() {
						lbl := "验证并登录"
						if cookieBusy {
							lbl = "校验中…"
						}
						if ui.PrimaryButton(c.Key("cookie-submit"), lbl).Disabled(cookieBusy).Clicked() {
							a.LoginWithCookie(a.cookieInput)
						}
						if ui.Button(c.Key("cookie-close"), "关闭").Clicked() {
							a.CloseLoginModal()
						}
					})
				}
			})
		})
	})
}

func (a *App) renderLyricSearchModal(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	searching := a.lyricSearching
	cands := append([]lyrics.Candidate(nil), a.lyricCandidates...)
	a.dataMu.RUnlock()

	modalPal := pal
	modalTheme := buildUITheme(pal.Dark)
	if a.nowPlayingOpen {
		modalPal = paletteFor(true)
		modalTheme = buildUITheme(true)
	}

	winW, winH := c.Size()
	modalW := float32(520)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}
	modalMaxH := float32(520)
	if winH > 0 && winH-80 < modalMaxH {
		modalMaxH = max(float32(300), winH-80)
	}

	ui.Box(c.Key("desk-lrc-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-lrc-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(modalPal.Overlay).FocusRing(false).Label("关闭搜词遮罩")
		if scrim.Clicked() {
			a.lyricModalOpen = false
		}
		// 居中容器与遮罩同为 Absolute 兄弟节点，确保弹窗严格绘制并命中在半透明遮罩之上
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			themed := ui.Themed(c.Key("desk-lrc-card"), modalTheme).Radius(16).Clip().Background(ui.Color{}).
				Shadow(0, 20, 56, -8, ui.RGBA(0, 0, 0, 0.38))
			if !a.isHeadless {
				entered := ui.Local(themed, "modal-in", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: 14, Scale: 0.96, Fade: 0.55}, true
					c.Invalidate()
				}
				themed.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
			}
			themed.Children(func() {
				card := ui.Column(c).Width(modalW).MaxHeight(modalMaxH).Padding(20).Gap(12)
				deskCardStyle(card, modalPal, 16)
				card.Clicked() // 拦截弹窗内空白点击，避免误触背板关闭
				card.Children(func() {
					modalTitle := "手动搜索并更换歌词"
					if a.lyricModalNetEaseOnly {
						modalTitle = "搜索并绑定网易云歌曲"
					}
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, modalTitle).FontSize(16).FontWeight(700).TextColor(modalPal.Text)
						closeBtn := iconButton(c.Key("lrc-modal-close"), iconClose, 15, modalPal.TextSecondary, "关闭").MarginRight(-6)
						if closeBtn.Clicked() {
							a.lyricModalOpen = false
							a.lyricModalNetEaseOnly = false
						}
					})
					ui.Row(c).FillWidth().Gap(8).Children(func() {
						inp := ui.TextInput(c.Key("lrc-search-input"), &a.lyricSearchInput).Placeholder("输入歌名或歌手名…").Grow(1)
						if inp.Submitted() {
							a.SearchLyricCandidates(a.lyricSearchInput)
						}
						if ui.PrimaryButton(c.Key("lrc-search-go"), "搜索").Clicked() {
							a.SearchLyricCandidates(a.lyricSearchInput)
						}
					})
					if searching {
						searchMsg := "正在检索网易云音乐与 LRCLIB…"
						if a.lyricModalNetEaseOnly {
							searchMsg = "正在检索网易云音乐歌曲…"
						}
						ui.Text(c, searchMsg).FontSize(13).TextColor(modalPal.TextMuted)
					} else if len(cands) == 0 {
						emptyMsg := "未找到匹配歌词，试试换个更简短的歌名或歌手名"
						if a.lyricModalNetEaseOnly {
							emptyMsg = "未找到匹配歌曲，试试换个更简短的歌名或歌手名"
						}
						ui.Text(c, emptyMsg).FontSize(13).TextColor(modalPal.TextMuted)
					} else {
						// 使用显式高度，避免在自适应 MaxHeight 弹窗内 Grow(1).Basis(0) 塌缩为 0px
						listH := min(float32(340), max(float32(180), modalMaxH-150))
						ui.Scroll(c.Key("desk-lrc-cand-scroll")).Height(listH).FillWidth().Children(func() {
							ui.Column(c).FillWidth().Gap(6).Children(func() {
								for i, cand := range cands {
									row := ui.Row(c.Key(fmt.Sprintf("lrc-cand-%d", i))).FillWidth().Padding(10, 12).Radius(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Cursor(ui.CursorPointer)
									bg := modalPal.Canvas
									if row.Hovered() {
										bg = modalPal.SurfaceRaised
									}
									row.Background(row.AnimateColor("lrc-row-bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
									row.Children(func() {
										ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
											ui.Text(c, cand.Title).FontSize(14).Bold().TextColor(modalPal.Text).SingleLine()
											ui.Text(c, fmt.Sprintf("%s · %s", cand.Artist, cand.Source)).FontSize(12).TextColor(modalPal.TextMuted).SingleLine()
										})
										ui.Text(c, formatSeconds(cand.Duration)).FontSize(12).FontFeatures("tnum").TextColor(modalPal.TextMuted).NoWrap()
									})
									if row.Clicked() {
										a.ApplyLyricCandidate(cand)
									}
								}
							})
						})
					}
				})
			})
		})
	})
}

func (a *App) renderAddToPlaylistModal(c *ui.Context, pal Palette, track bilibili.Track) {
	pls := a.store.Playlists()
	winW, _ := c.Size()
	modalW := float32(388)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}
	ui.Box(c.Key("desk-addpl-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-addpl-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(pal.Overlay).FocusRing(false).Label("关闭歌单遮罩")
		if scrim.Clicked() {
			a.addToPlModalOpen = false
		}
		// 居中容器与遮罩同为 Absolute 兄弟节点，确保弹窗严格绘制并命中在半透明遮罩之上
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			card := ui.Column(c.Key("desk-addpl-card")).Width(modalW).Padding(20).Gap(12)
			deskCardStyle(card, pal, 16)
			card.Shadow(0, 20, 56, -8, ui.RGBA(0, 0, 0, 0.34))
			card.Clicked() // 拦截弹窗内空白点击，避免误触背板关闭
			if !a.isHeadless {
				entered := ui.Local(card, "modal-in", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: 14, Scale: 0.96, Fade: 0.55}, true
					c.Invalidate()
				}
				card.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "添加到歌单").FontSize(16).FontWeight(700).TextColor(pal.Text)
					if iconButton(c.Key("addpl-close"), iconClose, 15, pal.TextSecondary, "关闭").Clicked() {
						a.addToPlModalOpen = false
					}
				})
				ui.Text(c, track.DisplayTitle()).FontSize(13).TextColor(pal.TextSecondary).SingleLine()
				if len(pls) == 0 {
					ui.Text(c, "还没有自建歌单，请先在左侧栏输入名称新建一个歌单。").FontSize(13).TextColor(pal.TextMuted)
				} else {
					listH := min(float32(300), float32(len(pls)*48))
					ui.Scroll(c.Key("desk-addpl-scroll")).FillWidth().Height(listH).Children(func() {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							for _, pl := range pls {
								btn := ui.Row(c.Key("pick-pl-"+pl.ID)).FillWidth().Padding(10, 12).Radius(10).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Cursor(ui.CursorPointer)
								bg := pal.Canvas
								if btn.Hovered() {
									bg = pal.SurfaceRaised
								}
								btn.Background(btn.AnimateColor("pick-pl-bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
								btn.Children(func() {
									ui.Text(c, pl.Name).FontSize(14).FontWeight(500).TextColor(pal.Text).SingleLine().Grow(1)
									ui.Text(c, fmt.Sprintf("%d 首", len(pl.Tracks))).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).NoWrap()
								})
								if btn.Clicked() {
									_ = a.store.AddTrackToPlaylist(pl.ID, track)
									a.addToPlModalOpen = false
									a.showToast("已添加到歌单：" + pl.Name)
								}
							}
						})
					})
				}
			})
		})
	})
}

// renderRenamePlaylistModal 桌面端歌单重命名居中弹窗：与「添加到歌单」弹窗同一卡片样式与层级结构。
func (a *App) renderRenamePlaylistModal(c *ui.Context, pal Palette, pl library.Playlist) {
	winW, _ := c.Size()
	modalW := float32(380)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}
	ui.Box(c.Key("desk-renamepl-layer")).Absolute().Top(0).Left(0).Right(0).Bottom(0).Children(func() {
		scrim := ui.ButtonBase(c.Key("desk-renamepl-scrim")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			Background(pal.Overlay).FocusRing(false).Label("关闭重命名遮罩")
		if scrim.Clicked() {
			a.closeRenamePlaylist()
		}
		// 居中容器与遮罩同为 Absolute 兄弟节点，确保弹窗严格绘制并命中在半透明遮罩之上
		ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
			card := ui.Column(c.Key("desk-renamepl-card")).Width(modalW).Padding(20).Gap(14)
			deskCardStyle(card, pal, 16)
			card.Shadow(0, 20, 56, -8, ui.RGBA(0, 0, 0, 0.34))
			card.Clicked() // 拦截弹窗内空白点击，避免误触背板关闭
			// 输入框聚焦时窗口级快捷键会让位给文本输入，这里在卡片上单独接住 Esc 关闭
			if card.Shortcut(0, ui.KeyEscape) {
				a.closeRenamePlaylist()
			}
			if !a.isHeadless {
				entered := ui.Local(card, "modal-in", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: 14, Scale: 0.96, Fade: 0.55}, true
					c.Invalidate()
				}
				card.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
			}
			card.Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "重命名歌单").FontSize(16).FontWeight(700).TextColor(pal.Text)
					if iconButton(c.Key("renamepl-close"), iconClose, 15, pal.TextSecondary, "关闭").MarginRight(-6).Clicked() {
						a.closeRenamePlaylist()
					}
				})
				ui.Text(c, fmt.Sprintf("当前名称：%s · 共 %d 首", pl.Name, len(pl.Tracks))).FontSize(12.5).TextColor(pal.TextMuted).SingleLine()
				inp := ui.TextInput(c.Key("renamepl-input"), &a.renamePlInput).Placeholder("输入新的歌单名称…").
					Label("新的歌单名称").FillWidth().Bind(&a.renamePlFocus)
				if a.renamePlFocusPending {
					a.renamePlFocusPending = false
					a.renamePlFocus.SelectAll(c)
				}
				if inp.Submitted() {
					a.submitRenamePlaylist()
				}
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					if ui.Button(c.Key("renamepl-cancel"), "取消").Clicked() {
						a.closeRenamePlaylist()
					}
					if ui.PrimaryButton(c.Key("renamepl-save"), "保存").Clicked() {
						a.submitRenamePlaylist()
					}
				})
			})
		})
	})
}

func (a *App) renderToast(c *ui.Context, pal Palette, msg string) {
	mobile := a.isMobileLayout(c)
	safeTop, _, _, _ := c.SafeArea()
	topPos := max(float32(18), safeTop+10)

	isErr := strings.Contains(msg, "失败") || strings.Contains(msg, "错误") ||
		strings.Contains(msg, "无效") || strings.Contains(msg, "无法") ||
		strings.Contains(msg, "不能为空") || strings.Contains(msg, "未找到")

	tint := pal.Accent
	badgeIcon := iconCheck
	if isErr {
		tint = pal.Danger
		badgeIcon = iconClose
	}

	darkStyle := pal.Dark || a.nowPlayingOpen
	bg := ui.Hex("#FFFFFF")
	fg := ui.Hex("#141418")
	borderCol := ui.RGBA(15, 23, 42, 0.08)
	shadowCol := ui.RGBA(15, 23, 42, 0.14)
	badgeBg := tint.Alpha(0.14)
	if darkStyle {
		bg = ui.Hex("#1F212B")
		fg = ui.Hex("#F5F5F8")
		borderCol = ui.RGBA(255, 255, 255, 0.12)
		shadowCol = ui.RGBA(0, 0, 0, 0.42)
		badgeBg = tint.Alpha(0.22)
	}

	// 移动端沿顶部安全区下浮入；桌面端采用 Sonner 经典底部居中浮出（播放条上方或全屏播放页底部），彻底避开页面标题与切换器
	ui.Overlay(c, func() {
		holder := ui.Row(c).Absolute().Left(16).Right(16).Justify(ui.Center).PassThrough()
		enterY := float32(-10)
		if mobile {
			holder.Top(topPos)
		} else {
			enterY = 12
			if a.nowPlayingOpen {
				holder.Bottom(24)
			} else {
				holder.Bottom(102)
			}
		}
		holder.Children(func() {
			pill := ui.Row(c.Key("app-toast-"+msg)).Padding(8, 14, 8, 10).Radius(999).
				Background(bg).Border(0.5, borderCol).Shadow(0, 8, 24, 0, shadowCol).
				AlignItems(ui.Center).Gap(8)
			if !a.isHeadless {
				entered := ui.Local(pill, "toast-entered", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: enterY, Scale: 0.94, Fade: 1}, true
					c.Invalidate()
				}
				pill.AnimatePose(pose, ui.Snappy)
			}
			pill.Children(func() {
				ui.Box(c).Size(18, 18).Radius(9).Background(badgeBg).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Icon(c, badgeIcon).Size(11, 11).TextColor(tint)
				})
				ui.Text(c, msg).FontSize(12.5).FontWeight(600).TextColor(fg).MaxLines(2)
			})
		})
	})
}
