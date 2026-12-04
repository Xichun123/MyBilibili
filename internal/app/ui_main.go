package app

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

// View 构建每一帧的 MySpotify 风格原生界面。
func (a *App) View(c *ui.Context) {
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
	if a.toastMsg != "" && time.Now().After(a.toastUntil) {
		a.toastMsg = ""
	}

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
					ui.Box(c).Grow(1).Basis(0).MinWidth(0).FillHeight().Clip().Children(func() {
						a.renderMainContent(c, pal, snap)
						if a.queueDrawerOpen {
							a.renderQueueDrawer(c, pal, snap)
						}
					})
				})
				a.renderPlayerBar(c, pal, snap)
			})
		} else {
			a.renderNowPlaying(c, pal, snap, vp)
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
		if a.toastMsg != "" {
			a.renderToast(c, pal, a.toastMsg)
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
		if a.lyricModalOpen {
			a.lyricModalOpen = false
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

	ui.Column(c).Width(232).FillHeight().Background(pal.Sidebar).Border(1, pal.Border).Children(func() {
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
					active := a.page == PagePlaylist && a.selectedPlaylist == pl.ID
					bg := ui.Color{}
					fg := pal.TextSecondary
					if active {
						bg = pal.AccentSoft
						fg = pal.Accent
					}
					row := ui.ButtonBase(c.Key("pl-nav-"+pl.ID)).FillWidth().Padding(8, 10).Radius(8).Background(bg).
						FocusRing(false).Label(pl.Name).Cursor(ui.CursorPointer)
					if !active && row.Hovered() {
						row.Background(pal.Hover)
					}
					row.Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Children(func() {
							ui.Icon(c, iconPlaylist).Size(15, 15).TextColor(fg)
							ui.Text(c, pl.Name).FontSize(13).TextColor(fg).SingleLine().Grow(1)
							ui.Text(c, fmt.Sprintf("%d", len(pl.Tracks))).FontSize(11).TextColor(pal.TextMuted)
						})
					})
					if row.Clicked() {
						a.selectedPlaylist = pl.ID
						a.page = PagePlaylist
					}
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
					panelBg := ui.Hex("#26262a")
					panelEdge := ui.RGBA(255, 255, 255, 0.14)
					if !pal.Dark {
						panelBg = ui.Hex("#ffffff")
						panelEdge = ui.RGBA(0, 0, 0, 0.12)
					}
					panel.AttachTo(card, ui.AnchorTop, ui.AnchorBottom).Margin(0, 0, 8, 0).Width(208).Padding(8).
						Radius(12).Background(panelBg).Border(0.5, panelEdge).Shadow(0, 10, 28, -4, ui.RGBA(0, 0, 0, 0.24)).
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
	bg := ui.Color{}
	fg := pal.TextSecondary
	if active {
		bg = pal.AccentSoft
		fg = pal.Accent
	}
	item := ui.ButtonBase(c.Key("nav-"+string(target))).FillWidth().Padding(8, 10).Radius(8).Background(bg).
		FocusRing(false).Label(label).Cursor(ui.CursorPointer)
	if !active && item.Hovered() {
		item.Background(pal.Hover)
	}
	item.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Icon(c, icon).Size(16, 16).TextColor(fg)
			if active {
				ui.Text(c, label).FontSize(13.5).FontWeight(700).TextColor(fg).SingleLine().Grow(1)
			} else {
				ui.Text(c, label).FontSize(13.5).FontWeight(500).TextColor(fg).SingleLine().Grow(1)
			}
			if count > 0 {
				ui.Text(c, fmt.Sprintf("%d", count)).FontSize(11).TextColor(pal.TextMuted)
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
	ui.Column(c).FillWidth().Height(88).Shrink(0).Background(pal.PlayerBar).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(pal.Border)
		ui.Row(c).Grow(1).FillWidth().Padding(4, 20, 6, 20).AlignItems(ui.Center).Gap(16).Children(func() {
			// 左区：封面（点击展开全屏正在播放页）+ 曲目信息 + 红心
			ui.Row(c).Width(252).AlignItems(ui.Center).Gap(12).Children(func() {
				if snap.Track != nil {
					bmp, _ := a.getCover(snap.Track.CoverURL)
					coverBtn := ui.ButtonBase(c.Key("bar-cover")).Size(52, 52).Radius(8).Clip().Background(pal.Card).
						FocusRing(false).Label("展开正在播放").Tooltip("打开全屏播放与歌词").Cursor(ui.CursorPointer)
					coverBtn.Children(func() {
						if bmp != nil {
							ui.Image(c, bmp).Fill().Fit(ui.Cover)
						} else {
							ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, "♪").FontSize(22).TextColor(pal.Accent)
							})
						}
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
		panelBg := ui.Hex("#26262a")
		panelEdge := ui.RGBA(255, 255, 255, 0.14)
		if darkTopDown {
			popPal = paletteFor(true)
		} else if !pal.Dark {
			panelBg = ui.Hex("#ffffff")
			panelEdge = ui.RGBA(0, 0, 0, 0.12)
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
		panelBg := ui.Hex("#2b2b2e")
		panelEdge := ui.RGBA(255, 255, 255, 0.14)
		if !pal.Dark {
			panelBg = ui.Hex("#f6f6f6")
			panelEdge = ui.RGBA(0, 0, 0, 0.12)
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
	topPad := max(float32(18), c.TitleBar().Height)
	ui.Column(c).Absolute().Top(0).Right(0).Bottom(0).Width(340).Background(pal.Sidebar).Border(1, pal.Border).Padding(topPad, 16, 16, 16).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).DragWindow().Children(func() {
			ui.Text(c, fmt.Sprintf("待播队列 (%d)", len(snap.Queue))).FontSize(16).FontWeight(700).TextColor(pal.Text)
			if iconButton(c.Key("queue-close"), iconClose, 15, pal.TextSecondary, "关闭队列").Clicked() {
				a.queueDrawerOpen = false
			}
		})
		if len(snap.Queue) == 0 {
			ui.Text(c, "队列还是空的，点选任意歌曲开始播放").FontSize(13).TextColor(pal.TextMuted)
			return
		}
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Gap(3).Children(func() {
				for i, tr := range snap.Queue {
					active := i == snap.QueueIndex
					bg := ui.Color{}
					titleColor := pal.Text
					if active {
						bg = pal.AccentSoft
						titleColor = pal.Accent
					}
					row := ui.Row(c.Key(fmt.Sprintf("q-item-%d-%s", i, tr.Key()))).FillWidth().Padding(7, 10).Radius(8).Background(bg).AlignItems(ui.Center).Gap(8).Cursor(ui.CursorPointer)
					if !active && row.Hovered() {
						row.Background(pal.Hover)
					}
					row.Children(func() {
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
	modalW := float32(380)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}

	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(pal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).Width(modalW).Padding(20).Radius(16).Background(pal.Card).Border(1, pal.Border).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Text(c, "登录 B 站账号").FontSize(18).FontWeight(700).TextColor(pal.Text)
				ui.Text(c, "登录后同步个人收藏夹、订阅合集、稍后再看与高音质").FontSize(12).TextColor(pal.TextMuted).TextAlign(ui.Center)

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if a.loginTab == 0 {
						if ui.PrimaryButton(c.Key("login-tab-qr"), "扫码登录").Clicked() {
						}
					} else {
						if ui.Button(c.Key("login-tab-qr"), "扫码登录").Clicked() {
							a.loginTab = 0
						}
					}
					if a.loginTab == 1 {
						if ui.PrimaryButton(c.Key("login-tab-cookie"), "粘贴 Cookie").Clicked() {
						}
					} else {
						if ui.Button(c.Key("login-tab-cookie"), "粘贴 Cookie").Clicked() {
							a.loginTab = 1
						}
					}
				})

				if a.loginTab == 0 {
					ui.Box(c).Size(200, 200).Radius(12).Background(colorWhite).Padding(10).Children(func() {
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
					ui.Text(c, "在手机浏览器登录 bilibili.com 后复制 Cookie 或 SESSDATA 粘贴到下方：").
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

	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(modalPal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Themed(c, modalTheme).Radius(14).Clip().Background(ui.Color{}).Children(func() {
				ui.Column(c).Width(modalW).MaxHeight(modalMaxH).Padding(20).Radius(14).Background(modalPal.Card).Border(1, modalPal.Border).Gap(12).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "手动搜索并更换歌词").FontSize(16).FontWeight(700).TextColor(modalPal.Text)
						closeBtn := iconButton(c.Key("lrc-modal-close"), iconClose, 15, modalPal.TextSecondary, "关闭").MarginRight(-6)
						if closeBtn.Clicked() {
							a.lyricModalOpen = false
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
						ui.Text(c, "正在检索网易云音乐与 LRCLIB…").FontSize(13).TextColor(modalPal.TextMuted)
					} else if len(cands) == 0 {
						ui.Text(c, "未找到匹配歌词，试试换个更简短的歌名或歌手名").FontSize(13).TextColor(modalPal.TextMuted)
					} else {
						// 使用显式高度，避免在自适应 MaxHeight 弹窗内 Grow(1).Basis(0) 塌缩为 0px
						listH := min(float32(340), max(float32(180), modalMaxH-150))
						ui.Scroll(c.Key("desk-lrc-cand-scroll")).Height(listH).FillWidth().Children(func() {
							ui.Column(c).FillWidth().Gap(6).Children(func() {
								for i, cand := range cands {
									row := ui.Row(c.Key(fmt.Sprintf("lrc-cand-%d", i))).FillWidth().Padding(10, 12).Radius(8).Background(modalPal.Canvas).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Cursor(ui.CursorPointer)
									if row.Hovered() {
										row.Background(modalPal.Hover)
									}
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
	modalW := float32(380)
	if winW > 0 && winW-28 < modalW {
		modalW = max(float32(280), winW-28)
	}
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(pal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).Width(modalW).Padding(20).Radius(14).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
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
					ui.Scroll(c).FillWidth().MaxHeight(300).Children(func() {
						ui.Column(c).FillWidth().Gap(6).Children(func() {
							for _, pl := range pls {
								btn := ui.Row(c.Key("pick-pl-"+pl.ID)).FillWidth().Padding(10, 12).Radius(8).Background(pal.Canvas).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Cursor(ui.CursorPointer)
								if btn.Hovered() {
									btn.Background(pal.Hover)
								}
								btn.Children(func() {
									ui.Text(c, pl.Name).FontSize(14).TextColor(pal.Text).SingleLine().Grow(1)
									ui.Text(c, fmt.Sprintf("%d 首", len(pl.Tracks))).FontSize(12).TextColor(pal.TextMuted).NoWrap()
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

func (a *App) renderToast(c *ui.Context, pal Palette, msg string) {
	safeTop, _, _, _ := c.SafeArea()
	topPos := max(float32(18), safeTop+10)

	darkStyle := pal.Dark || a.nowPlayingOpen
	bg := ui.Hex("#FFFFFF")
	fg := ui.Hex("#141418")
	borderCol := ui.RGBA(15, 23, 42, 0.08)
	shadowCol := ui.RGBA(15, 23, 42, 0.14)
	badgeBg := pal.Accent.Alpha(0.14)
	if darkStyle {
		bg = ui.Hex("#20202A")
		fg = ui.Hex("#F5F5F8")
		borderCol = ui.RGBA(255, 255, 255, 0.12)
		shadowCol = ui.RGBA(0, 0, 0, 0.42)
		badgeBg = pal.Accent.Alpha(0.22)
	}

	ui.Overlay(c, func() {
		ui.Row(c).Absolute().Top(topPos).Left(16).Right(16).Justify(ui.Center).PassThrough().Children(func() {
			pill := ui.Row(c.Key("app-toast-"+msg)).Padding(8, 14, 8, 10).Radius(999).
				Background(bg).Border(0.5, borderCol).Shadow(0, 8, 24, 0, shadowCol).
				AlignItems(ui.Center).Gap(8)
			if !a.isHeadless {
				entered := ui.Local(pill, "toast-entered", func() bool { return false })
				pose := ui.Pose{}
				if !*entered {
					pose, *entered = ui.Pose{Y: -10, Scale: 0.94, Fade: 1}, true
					c.Invalidate()
				}
				pill.AnimatePose(pose, ui.Snappy)
			}
			pill.Children(func() {
				ui.Box(c).Size(18, 18).Radius(9).Background(badgeBg).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Icon(c, iconCheck).Size(11, 11).TextColor(pal.Accent)
				})
				ui.Text(c, msg).FontSize(12.5).FontWeight(600).TextColor(fg).MaxLines(2)
			})
		})
	})
}
