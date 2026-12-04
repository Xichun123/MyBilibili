package app

import (
	"fmt"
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
	c.SetTheme(buildUITheme(a.darkMode))

	vp := a.player.SyncVideoOnMainThread()
	snap := a.player.Snapshot()

	if snap.VideoMode == player.VideoTheater || snap.VideoMode == player.VideoFullScreen {
		a.nowPlayingOpen = true
	}

	if snap.Playing || snap.Loading || snap.Buffering {
		c.After(250 * time.Millisecond)
	}
	if a.toastMsg != "" && time.Now().After(a.toastUntil) {
		a.toastMsg = ""
	}

	a.handleShortcuts(c, snap)

	ui.Box(c).Fill().Background(pal.Canvas).Children(func() {
		if !a.nowPlayingOpen {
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
			a.renderLoginModal(c, pal)
		}
		if a.lyricModalOpen {
			a.renderLyricSearchModal(c, pal)
		}
		if a.addToPlModalOpen && a.addToPlTrack != nil {
			a.renderAddToPlaylistModal(c, pal, *a.addToPlTrack)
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
	if c.Shortcut(0, ui.KeyEscape) {
		if a.loginModalOpen {
			a.CloseLoginModal()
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
		if snap.VideoMode == player.VideoFullScreen {
			a.setVideoModeWithWindow(player.VideoTheater)
			return
		}
		if snap.VideoMode == player.VideoTheater {
			a.setVideoModeWithWindow(player.VideoCover)
			return
		}
		if a.nowPlayingOpen {
			if snap.VideoMode != player.VideoOff {
				a.setVideoModeWithWindow(player.VideoOff)
			}
			a.nowPlayingOpen = false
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
	if w != nil {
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

		// 底部账号卡片
		a.dataMu.RLock()
		user := a.user
		a.dataMu.RUnlock()

		ui.Box(c).FillWidth().Shrink(0).Padding(6, 10, 12, 10).Children(func() {
			card := ui.ButtonBase(c.Key("sidebar-account")).FillWidth().Padding(9, 11).Radius(10).Background(pal.Card).
				Border(1, pal.Border).FocusRing(false).Label("B 站账号").Cursor(ui.CursorPointer)
			if card.Hovered() {
				card.Background(pal.CardHover)
			}
			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Box(c).Size(30, 30).Radius(15).Background(pal.AccentSoft).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Icon(c, iconUser).Size(15, 15).TextColor(pal.Accent)
					})
					if user != nil {
						ui.Column(c).Grow(1).Gap(1).Children(func() {
							ui.Text(c, user.Name).FontSize(13).Bold().TextColor(pal.Text).SingleLine()
							sub := "已登录 B 站"
							if user.VIPLabel != "" {
								sub = user.VIPLabel
							}
							ui.Text(c, sub).FontSize(11).TextColor(pal.Accent).SingleLine()
						})
					} else {
						ui.Column(c).Grow(1).Gap(1).Children(func() {
							ui.Text(c, "登录 B 站账号").FontSize(13).Bold().TextColor(pal.Text).SingleLine()
							ui.Text(c, "同步收藏夹与高音质").FontSize(11).TextColor(pal.TextMuted).SingleLine()
						})
					}
				})
			})
			if card.Clicked() {
				if user != nil {
					a.page = PageBiliFolders
				} else {
					a.OpenLoginModal()
				}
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
					ui.Box(c).Padding(2, 6).Radius(5).Background(pal.BadgeBg).Children(func() {
						ui.Text(c, snap.AudioQuality).FontSize(10).FontWeight(600).TextColor(pal.TextSecondary).NoWrap()
					})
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
	status := a.loginStatus
	a.dataMu.RUnlock()

	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(pal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).Width(360).Padding(24).Radius(16).Background(pal.Card).Border(1, pal.Border).AlignItems(ui.Center).Gap(14).Children(func() {
				ui.Text(c, "扫码登录 B 站").FontSize(18).FontWeight(700).TextColor(pal.Text)
				ui.Text(c, "登录后同步个人收藏夹、订阅合集、稍后再看与大会员高音质").FontSize(12).TextColor(pal.TextMuted).TextAlign(ui.Center)

				ui.Box(c).Size(220, 220).Radius(12).Background(colorWhite).Padding(10).Children(func() {
					if qr != nil {
						ui.Image(c, qr).Fill().Fit(ui.Contain)
					} else {
						ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							ui.Text(c, "正在加载二维码…").FontSize(13).TextColor(ui.Hex("#333333"))
						})
					}
				})

				ui.Text(c, status).FontSize(13).TextColor(pal.Accent).TextAlign(ui.Center)

				ui.Row(c).Gap(10).Children(func() {
					if ui.Button(c.Key("qr-refresh"), "刷新二维码").Clicked() {
						a.OpenLoginModal()
					}
					if ui.PrimaryButton(c.Key("qr-close"), "关闭").Clicked() {
						a.CloseLoginModal()
					}
				})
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

	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(modalPal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Themed(c, modalTheme).Radius(14).Clip().Background(ui.Color{}).Children(func() {
				ui.Column(c).Width(520).MaxHeight(520).Padding(20).Radius(14).Background(modalPal.Card).Border(1, modalPal.Border).Gap(12).Children(func() {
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
						ui.Text(c, "输入更准确的歌名搜索候选歌词，点击即可立即替换").FontSize(13).TextColor(modalPal.TextMuted)
					} else {
						ui.Scroll(c).Grow(1).Basis(0).MinHeight(0).FillWidth().MaxHeight(340).Children(func() {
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
	ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(pal.Overlay).Children(func() {
		ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).Width(380).Padding(20).Radius(14).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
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
	ui.Row(c).Absolute().Top(18).Left(0).Right(0).Justify(ui.Center).PassThrough().Children(func() {
		ui.Box(c).Padding(8, 16).Radius(20).Background(pal.Accent).Shadow(0, 6, 18, 0, ui.RGBA(0, 0, 0, 0.28)).Children(func() {
			ui.Text(c, msg).FontSize(12.5).FontWeight(600).TextColor(colorWhite)
		})
	})
}
