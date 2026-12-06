package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

func (a *App) renderNowPlaying(c *ui.Context, pal Palette, snap player.Snapshot, vp player.VideoInstance) {
	if snap.VideoMode == player.VideoTheater || snap.VideoMode == player.VideoFullScreen {
		a.renderVideoStage(c, pal, snap, vp)
		return
	}

	var (
		coverBmp    *ui.Bitmap
		blurBmp     *ui.Bitmap
		coverAccent = ui.Hex("#282136")
	)
	if snap.Track != nil {
		coverBmp, blurBmp, coverAccent = a.getCoverFull(snap.Track.CoverURL)
	}
	// 正在播放页恒为深色沉浸画布，统一使用深色高对比度强调色，避免浅色主题下高亮偏暗
	npPal := paletteFor(true)
	topBg, baseBg := backdropGradientColors(coverAccent)
	textMain := colorWhite
	textSub := ui.RGBA(235, 238, 245, 0.78)
	textMuted := ui.RGBA(220, 226, 238, 0.52)

	tb := c.TitleBar()
	topBarH := max(float32(46), tb.Height)
	topLeft := max(float32(28), tb.Left+12)
	topRight := max(float32(28), tb.Right+12)

	ui.Box(c).Fill().Clip().LinearGradient(ui.LinearGradient{
		From:  topBg,
		To:    baseBg,
		Angle: 180,
		Oklab: true,
	}).Children(func() {
		// 背景柔焦光晕与暗角统一放在独立的底层 Absolute 容器中，确保绝不遮挡前景控件
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Children(func() {
			if blurBmp != nil {
				ui.Image(c, blurBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Opacity(0.22).PassThrough()
			}
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().LinearGradient(ui.LinearGradient{
				From:  baseBg.Alpha(0.08),
				To:    baseBg.Alpha(0.74),
				Angle: 180,
			})
		})
		fgCol := ui.Column(c.Key("desk-np-fg")).Absolute().Top(0).Left(0).Right(0).Bottom(0)
		if !a.isHeadless {
			entered := ui.Local(fgCol, "np-enter", func() bool { return false })
			pose := ui.Pose{}
			if !*entered {
				pose, *entered = ui.Pose{Y: 20, Scale: 0.985, Fade: 0.4}, true
				c.Invalidate()
			}
			fgCol.AnimatePose(pose, ui.Animation{Spring: vaulSheetSpring})
		}
		fgCol.Children(func() {
			// 顶栏（兼做窗口拖拽区，自动避让 macOS 红黄绿交通灯与 Windows/Linux 窗口按钮）
			ui.Row(c).FillWidth().Height(topBarH).Padding(0, topRight, 0, topLeft).Justify(ui.SpaceBetween).AlignItems(ui.Center).DragWindow().Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					if iconButton(c.Key("np-back"), iconDown, 18, textMain, "收起播放页").Clicked() {
						if snap.VideoMode != player.VideoOff {
							a.setVideoModeWithWindow(player.VideoOff)
						}
						a.nowPlayingOpen = false
					}
					if snap.Track != nil && snap.AudioQuality != "" {
						a.renderAudioQualityButton(c, npPal, snap, true)
					}
				})

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if snap.Track != nil {
						if pct, busy := a.downloadPct(snap.Track.Key()); busy {
							ui.Box(c).Padding(3, 8).Radius(6).Background(colorWhite.Alpha(0.16)).Children(func() {
								ui.Text(c, fmt.Sprintf("下载 %d%%", pct)).FontSize(11).FontWeight(600).FontFeatures("tnum").TextColor(textMain).NoWrap()
							})
						} else if a.cacheMgr != nil && a.cacheMgr.IsPinned(snap.Track.Key()) {
							if iconButton(c.Key("np-dl-ok"), iconCheck, 16, npPal.Accent, "已离线下载").Clicked() {
								a.showToast("已离线下载，无网也可播放")
							}
						} else {
							if iconButton(c.Key("np-dl"), iconDownload, 16, textSub, "离线下载当前曲目").Clicked() {
								a.DownloadTrack(*snap.Track)
							}
						}

						if deskSupported {
							dkColor := textSub
							if a.deskCfg.Enabled {
								dkColor = npPal.Accent
							}
							if iconButton(c.Key("np-desk"), iconDesk, 16, dkColor, "桌面悬浮歌词").Clicked() {
								a.SetDeskEnabled(!a.deskCfg.Enabled)
							}
						}

						if snap.Track.TotalPages > 1 {
							if glassPill(c.Key("np-detail"), fmt.Sprintf("%dP 分集", snap.Track.TotalPages), "查看全部视频分 P", false) {
								a.nowPlayingOpen = false
								a.OpenVideoDetail(snap.Track.BVID)
							}
						}

						if glassPill(c.Key("np-mv-cover"), "封面小窗", "在封面位置播放原视频", snap.VideoMode == player.VideoCover) {
							if snap.VideoMode == player.VideoCover {
								a.setVideoModeWithWindow(player.VideoOff)
							} else {
								a.setVideoModeWithWindow(player.VideoCover)
							}
						}
						if glassPill(c.Key("np-mv-open"), "原视频 MV", "剧场模式看原视频 (M)", false) {
							a.setVideoModeWithWindow(player.VideoTheater)
						}
					}
				})
			})

			// 主体双栏：左封面（或封面位小窗视频）+ 播控，右自动居中滚动歌词 / 待播队列
			ui.Row(c).Grow(1).FillWidth().Padding(14, 34, 24, 34).Gap(40).AlignItems(ui.Stretch).Children(func() {
				// 左栏
				ui.Column(c).Width(410).FillHeight().Justify(ui.Center).AlignItems(ui.Center).Gap(18).Children(func() {
					// 封面位 / 内嵌小窗视频槽位
					covKey := "desk-np-cover-empty"
					if snap.Track != nil {
						covKey = "desk-np-cover-" + snap.Track.Key()
					}
					coverBox := ui.Box(c.Key(covKey)).Width(360).Height(248).Radius(18).Clip().Background(ui.Hex("#14151a")).
						Shadow(0, 18, 44, 0, ui.RGBA(0, 0, 0, 0.50))
					coverBox.Children(func() {
						if snap.VideoMode == player.VideoCover && vp != nil {
							vp.Render(c.Key("cover-video"))
							if !snap.VideoReady {
								// 首帧尚未对齐当前音频进度前，保持专辑封面覆盖，避免闪现第 0 秒第一帧。
								if coverBmp != nil {
									ui.Image(c, coverBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
								}
								ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45)).
									AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									ui.Text(c, "正在同步原视频画面…").FontSize(13).TextColor(textMain)
								})
							} else if snap.Loading || snap.Buffering {
								ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45)).
									AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									ui.Text(c, "正在缓冲原视频…").FontSize(13).TextColor(textMain)
								})
							}
							ui.Row(c).Absolute().Right(10).Bottom(10).Gap(4).Children(func() {
								if iconButton(c.Key("cov-mv-full"), iconFullScreen, 15, textMain, "全屏看原视频").Clicked() {
									a.setVideoModeWithWindow(player.VideoFullScreen)
								}
								if iconButton(c.Key("cov-mv-close"), iconClose, 15, textMain, "切回纯音频").Clicked() {
									a.setVideoModeWithWindow(player.VideoOff)
								}
							})
						} else {
							renderFadeCover(c, coverBox, coverBmp, 56, npPal.Accent)
						}
					})

					if snap.Track != nil {
						ui.Row(c).FillWidth().MaxWidth(360).AlignItems(ui.Center).Gap(10).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
								ui.Text(c, snap.Track.DisplayTitle()).FontSize(20).FontWeight(800).TextColor(textMain).MaxLines(2)
								ui.Text(c, snap.Track.Subtitle()).FontSize(13).TextColor(textSub).SingleLine()
								if snap.StatusText != "" {
									ui.Text(c, snap.StatusText).FontSize(12).TextColor(npPal.Accent).SingleLine()
								}
							})
							liked := a.store.IsFavorite(snap.Track.Key())
							hIcon := iconHeart
							hColor := textSub
							hLabel := "喜欢"
							if liked {
								hIcon = iconHeartFill
								hColor = npPal.Accent
								hLabel = "取消喜欢"
							}
							if iconButton(c.Key("np-fav"), hIcon, 18, hColor, hLabel).Clicked() {
								_, _ = a.store.ToggleFavorite(*snap.Track)
							}
						})
					}

					// MySpotify 风格自绘进度条
					ui.Column(c).FillWidth().MaxWidth(360).Gap(6).Children(func() {
						scrubber(
							c.Key("np-scrub"),
							&a.npScrub,
							snap.Position,
							snap.Duration,
							snap.Speed,
							snap.Playing,
							colorWhite.Alpha(0.18),
							colorWhite.Alpha(0.92),
							16,
							func(target time.Duration) {
								if snap.Track != nil {
									a.player.Seek(target)
								}
							},
						).FillWidth()
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).Children(func() {
							ui.Text(c, formatDuration(snap.Position)).FontSize(11).FontFeatures("tnum").TextColor(textMuted).NoWrap()
							ui.Text(c, formatDuration(snap.Duration)).FontSize(11).FontFeatures("tnum").TextColor(textMuted).NoWrap()
						})
					})

					// MySpotify 风格矢量播控按钮排
					ui.Row(c).AlignItems(ui.Center).Gap(14).Children(func() {
						shColor := textMuted
						if snap.LoopMode == player.LoopShuffle {
							shColor = pal.Accent
						}
						if iconButton(c.Key("np-shuffle"), iconShuffle, 17, shColor, "切换播放模式").Clicked() {
							a.player.CycleLoopMode()
						}
						if iconButton(c.Key("np-prev"), iconPrev, 22, textMain, "上一首").Clicked() {
							a.player.Previous()
						}
						if deskHeroPlayButton(c.Key("np-play"), snap.Playing).Clicked() {
							a.player.TogglePlayPause()
						}
						if iconButton(c.Key("np-next"), iconNext, 22, textMain, "下一首").Clicked() {
							a.player.Next()
						}
						repIcon := iconRepeat
						repColor := textMuted
						if snap.LoopMode == player.LoopOne {
							repIcon = iconRepeat1
							repColor = pal.Accent
						} else if snap.LoopMode == player.LoopList {
							repColor = textSub
						}
						if iconButton(c.Key("np-repeat"), repIcon, 17, repColor, snap.LoopMode.Label()).Clicked() {
							a.player.CycleLoopMode()
						}
					})
				})

				// 右栏：自动居中滚动歌词 / 双源评论 / 待播队列
				ui.Column(c).Grow(1).FillHeight().Gap(12).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
						deskSpringSegmented(
							c,
							"np-right-tab",
							[]string{"歌词", "评论", fmt.Sprintf("队列 (%d)", len(snap.Queue))},
							a.nowPlayingTab,
							npPal,
							true,
							func(idx int) { a.nowPlayingTab = idx },
							"显示滚动歌词",
							"显示网易云热评与 B 站评论",
							"显示待播队列",
						).Width(264)

						if a.nowPlayingTab == 0 && snap.Track != nil {
							a.dataMu.RLock()
							off := a.lyricOffset
							a.dataMu.RUnlock()
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								if glassPill(c.Key("lrc-minus"), "-0.5s", "歌词提前 0.5 秒 ([)", false) {
									a.AdjustLyricOffset(-0.5)
								}
								ui.Text(c, fmt.Sprintf("%+.1fs", off)).FontSize(11).FontFeatures("tnum").TextColor(textMuted).NoWrap()
								if glassPill(c.Key("lrc-plus"), "+0.5s", "歌词延后 0.5 秒 (])", false) {
									a.AdjustLyricOffset(0.5)
								}
								if glassPill(c.Key("lrc-bili-sub"), "B站字幕", "切换为 B 站原视频自带字幕", false) {
									a.SwitchToBilibiliSubtitle()
								}
								if glassPill(c.Key("lrc-manual"), "手搜歌词", "手动搜索并更换歌词", false) {
									a.OpenLyricSearchModal(*snap.Track)
								}
							})
						}
					})

					switch a.nowPlayingTab {
					case 0:
						a.renderLyricsPanel(c, npPal, snap, textMain, textSub, textMuted)
					case 1:
						a.renderDesktopCommentsPanel(c, npPal, snap, textMain, textSub, textMuted)
					default:
						a.renderNowPlayingQueue(c, npPal, snap, textMain, textMuted)
					}
				})
			})
		})
	})
}

func (a *App) renderLyricsPanel(c *ui.Context, pal Palette, snap player.Snapshot, textMain, textSub, textMuted ui.Color) {
	a.dataMu.RLock()
	loading := a.lyricLoading
	doc := a.lyricDoc
	offset := a.lyricOffset
	a.dataMu.RUnlock()

	if snap.Track != nil && snap.Track.Key() != a.lastScrolledKey {
		a.lastScrolledKey = snap.Track.Key()
		a.lastScrolledLine = -2
		a.lyricScroll = ui.ScrollState{}
	}

	if loading {
		ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "正在从网易云音乐、LRCLIB 与 B 站字幕匹配同步歌词…").FontSize(14).TextColor(textSub)
		})
		return
	}
	if doc == nil || len(doc.Lines) == 0 {
		ui.Column(c).Grow(1).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Text(c, "暂未自动匹配到滚动歌词").FontSize(17).Bold().TextColor(textMain)
			ui.Text(c, "可以点击右上角「手搜歌词」精确匹配，或直接切看原视频画面里的内嵌歌词").FontSize(13).TextColor(textMuted)
			if snap.Track != nil {
				if ui.PrimaryButton(c.Key("lrc-empty-mv"), "切看原视频画面").Clicked() {
					a.setVideoModeWithWindow(player.VideoTheater)
				}
			}
		})
		return
	}

	active := lyrics.ActiveIndex(doc.Lines, snap.Position, offset)
	if active >= 0 && active != a.lastScrolledLine {
		a.lastScrolledLine = active
		// 估算高亮行在滚动容器中的位置，平滑居中滚入视野
		y := float32(120)
		for i := 0; i < active && i < len(doc.Lines); i++ {
			if doc.Lines[i].Trans != "" {
				y += 74
			} else {
				y += 52
			}
		}
		targetY := y - 180
		if targetY < 0 {
			targetY = 0
		}
		a.lyricScroll.ScrollTo(0, targetY, ui.Smooth)
	}

	ui.Text(c, fmt.Sprintf("歌词来源：%s · 点击任意一句可跳转进度", doc.Source)).FontSize(11).TextColor(textMuted)

	ui.Scroll(c.Key("np-lyrics-scroll")).Grow(1).FillWidth().TrackScroll(&a.lyricScroll).Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			// 顶部留白，使开头几句也能自然居中
			ui.Box(c).Height(110)

			for i, ln := range doc.Lines {
				isAct := i == active
				rowBg := ui.Color{}
				fg := textSub.Alpha(0.45)
				size := float32(18)
				if isAct {
					rowBg = colorWhite.Alpha(0.09)
					fg = textMain
					size = 24
				}
				lineBox := ui.Column(c.Key(fmt.Sprintf("lrc-ln-%d", i))).FillWidth().Padding(10, 14).Radius(12).
					Background(rowBg).Gap(4).Cursor(ui.CursorPointer)
				if !isAct && lineBox.Hovered() {
					lineBox.Background(colorWhite.Alpha(0.05))
					fg = textSub.Alpha(0.85)
				}
				lineBox.Children(func() {
					if isAct {
						ui.Text(c, ln.Text).FontSize(size).FontWeight(800).TextColor(fg)
					} else {
						ui.Text(c, ln.Text).FontSize(size).FontWeight(600).TextColor(fg)
					}
					if ln.Trans != "" {
						transColor := textMuted
						if isAct {
							transColor = textSub
						}
						ui.Text(c, ln.Trans).FontSize(14).TextColor(transColor)
					}
				})
				if lineBox.Clicked() {
					target := ln.Time - time.Duration(offset*float64(time.Second))
					if target < 0 {
						target = 0
					}
					a.player.Seek(target)
				}
			}

			// 底部留白，使结尾几句也能居中显示
			ui.Box(c).Height(220)
		})
	})
}

func (a *App) renderNowPlayingQueue(c *ui.Context, pal Palette, snap player.Snapshot, textMain, textMuted ui.Color) {
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			for i, tr := range snap.Queue {
				active := i == snap.QueueIndex
				bg := colorWhite.Alpha(0.04)
				fg := textMain
				if active {
					bg = pal.Accent.Alpha(0.20)
					fg = pal.AccentHover
				}
				row := ui.Row(c.Key(fmt.Sprintf("np-q-%d-%s", i, tr.Key()))).FillWidth().Padding(10, 12).Radius(8).
					Background(bg).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
				if !active && row.Hovered() {
					row.Background(colorWhite.Alpha(0.08))
				}
				row.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, tr.DisplayTitle()).FontSize(14).FontWeight(600).TextColor(fg).SingleLine()
						ui.Text(c, tr.Subtitle()).FontSize(12).TextColor(textMuted).SingleLine()
					})
					ui.Text(c, formatSeconds(tr.Duration)).FontSize(12).FontFeatures("tnum").TextColor(textMuted).NoWrap()
				})
				if row.Clicked() {
					a.player.PlayAt(i)
				}
			}
		})
	})
}

// renderVideoStage 复刻 MySpotify 的沉浸视频剧场 / 全屏模式：
// 原生 GPU 硬解铺底 + 鼠标静置 3 秒自动淡出上下播控栏并隐藏指针 + 底部居中同步歌词。
func (a *App) renderVideoStage(c *ui.Context, pal Palette, snap player.Snapshot, vp player.VideoInstance) {
	textMain := colorWhite
	textSub := ui.RGBA(235, 238, 245, 0.78)

	const idleTimeout = 3 * time.Second
	elapsed := time.Since(a.mvLastPointerMove)
	controlsVisible := !snap.Playing || snap.Loading || snap.Buffering || a.npScrub.active || elapsed < idleTimeout
	if controlsVisible && snap.Playing && !snap.Loading && !snap.Buffering && !a.npScrub.active {
		rem := idleTimeout - elapsed
		if rem < 50*time.Millisecond {
			rem = 50 * time.Millisecond
		}
		c.After(rem + 30*time.Millisecond)
	}

	stage := ui.Box(c.Key("mv-stage")).Fill().Background(ui.Hex("#050608"))
	if !controlsVisible {
		stage.Cursor(ui.CursorNone)
	}
	stage.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerMove || ev.Kind == ui.InputPointerDown {
			a.mvLastPointerMove = time.Now()
		}
		return false
	})

	targetAlpha := float32(0)
	if controlsVisible {
		targetAlpha = 1
	}
	ctrlAlpha := stage.AnimateTo("mv-ctrl-alpha", targetAlpha, ui.Animation{Duration: 220 * time.Millisecond})

	lyricBottomTarget := float32(34)
	if controlsVisible {
		lyricBottomTarget = 104
	}
	lyricBottom := stage.AnimateTo("mv-lrc-bottom", lyricBottomTarget, ui.Smooth)

	stage.Children(func() {
		// 底层：原生 GPU 硬件解码视频
		if vp != nil {
			vid := vp.Render(c.Key("stage-video"))
			if vid.DoubleClicked() {
				if snap.VideoMode == player.VideoFullScreen {
					a.setVideoModeWithWindow(player.VideoTheater)
				} else {
					a.setVideoModeWithWindow(player.VideoFullScreen)
				}
			}
		}

		// 首帧定位遮罩：视频尚未真正定位到当前音频进度前保持不透明暗幕，彻底消除“先闪第一帧再快进跳转”
		curtainTarget := float32(0)
		if vp == nil || !snap.VideoReady {
			curtainTarget = 1
		}
		curtainAlpha := stage.AnimateTo("mv-curtain-alpha", curtainTarget, ui.Animation{Duration: 160 * time.Millisecond})
		if curtainAlpha > 0.01 {
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.Hex("#050608")).Opacity(curtainAlpha).
				AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
				msg := "正在加载原视频画面…"
				if snap.StatusText != "" {
					msg = snap.StatusText
				}
				ui.Box(c).Padding(10, 18).Radius(12).Background(ui.RGBA(255, 255, 255, 0.08)).Children(func() {
					ui.Text(c, msg).FontSize(14).TextColor(textMain)
				})
			})
		} else if snap.Loading || snap.Buffering {
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
				ui.Box(c).Padding(10, 18).Radius(12).Background(ui.RGBA(0, 0, 0, 0.65)).Children(func() {
					ui.Text(c, "正在缓冲原视频…").FontSize(14).TextColor(textMain)
				})
			})
		}

		// 顶部半透明渐变栏：返回、歌名、模式切换、歌词偏移（静置 3 秒淡出，避让 macOS 红黄绿交通灯）
		tb := c.TitleBar()
		topBarH := max(float32(62), tb.Height+18)
		topLeft := max(float32(24), tb.Left+12)
		topRight := max(float32(24), tb.Right+12)
		topBar := ui.Row(c).Absolute().Top(0).Left(0).Right(0).Height(topBarH).Padding(10, topRight, 10, topLeft).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).LinearGradient(ui.LinearGradient{
			From:  ui.RGBA(0, 0, 0, 0.78),
			To:    ui.RGBA(0, 0, 0, 0),
			Angle: 180,
		}).Opacity(ctrlAlpha).DragWindow()
		if !controlsVisible {
			topBar.PassThrough()
		}
		topBar.Children(func() {
			ui.Row(c).Gap(12).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				if iconButton(c.Key("vid-back"), iconDown, 18, textMain, "收起播放页").Clicked() {
					a.setVideoModeWithWindow(player.VideoOff)
					a.nowPlayingOpen = false
				}
				if snap.Track != nil {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, snap.Track.DisplayTitle()).FontSize(15).FontWeight(700).TextColor(textMain).SingleLine()
						sub := snap.Track.Subtitle()
						if snap.VideoQuality != "" {
							sub = fmt.Sprintf("%s · %s", sub, snap.VideoQuality)
						}
						ui.Text(c, sub).FontSize(11.5).TextColor(textSub).SingleLine()
					})
				}
			})

			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if a.mvLyricsVisible {
					if iconButton(c.Key("vid-lrc-m"), iconBack, 15, textSub, "歌词提前 0.5 秒").Clicked() {
						a.AdjustLyricOffset(-0.5)
					}
					if iconButton(c.Key("vid-lrc-p"), iconForward, 15, textSub, "歌词延后 0.5 秒").Clicked() {
						a.AdjustLyricOffset(0.5)
					}
				}
				if pillBadge(c.Key("vid-lrc-toggle"), "歌词", "显示 / 隐藏 MV 叠加歌词 (L)", a.mvLyricsVisible, textMain, colorInk) {
					a.SetMVLyricsVisible(!a.mvLyricsVisible)
				}
				if iconButton(c.Key("vid-to-cover"), iconMiniWin, 16, textMain, "封面小窗模式").Clicked() {
					a.setVideoModeWithWindow(player.VideoCover)
				}
				if snap.VideoMode == player.VideoFullScreen {
					if iconButton(c.Key("vid-unfull"), iconExitFull, 16, textMain, "退出全屏").Clicked() {
						a.setVideoModeWithWindow(player.VideoTheater)
					}
				} else {
					if iconButton(c.Key("vid-full"), iconFullScreen, 16, textMain, "沉浸全屏").Clicked() {
						a.setVideoModeWithWindow(player.VideoFullScreen)
					}
				}
				if pillBadge(c.Key("vid-to-audio"), "纯音频", "切回纯音频 (M)", false, textMain, colorInk) {
					a.setVideoModeWithWindow(player.VideoOff)
				}
			})
		})

		// 视频下方居中叠加当前正在唱的同步歌词（默认关闭，需要时点击右上角「歌词」或按 L 键开启）
		if a.mvLyricsVisible {
			a.dataMu.RLock()
			doc := a.lyricDoc
			offset := a.lyricOffset
			a.dataMu.RUnlock()
			if doc != nil && len(doc.Lines) > 0 {
				if idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset); idx >= 0 {
					ln := doc.Lines[idx]
					ui.Column(c).Absolute().Left(48).Right(48).Bottom(lyricBottom).AlignItems(ui.Center).PassThrough().Children(func() {
						ui.Column(c).Padding(8, 18).Radius(12).Background(ui.RGBA(0, 0, 0, 0.58)).AlignItems(ui.Center).Gap(3).Children(func() {
							ui.Text(c, ln.Text).FontSize(18).FontWeight(700).TextColor(textMain).TextAlign(ui.Center)
							if ln.Trans != "" {
								ui.Text(c, ln.Trans).FontSize(13).TextColor(textSub).TextAlign(ui.Center)
							}
						})
					})
				}
			}
		}

		// 底部半透明渐变播控条（静置 3 秒淡出）
		botBar := ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).Padding(16, 28, 18, 28).Gap(8).LinearGradient(ui.LinearGradient{
			From:  ui.RGBA(0, 0, 0, 0),
			To:    ui.RGBA(0, 0, 0, 0.84),
			Angle: 180,
		}).Opacity(ctrlAlpha)
		if !controlsVisible {
			botBar.PassThrough()
		}
		botBar.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
				ui.Text(c, formatDuration(snap.Position)).FontSize(11).FontFeatures("tnum").TextColor(textSub).Width(58).NoWrap().TextAlign(ui.End)
				scrubber(
					c.Key("vid-scrub"),
					&a.npScrub,
					snap.Position,
					snap.Duration,
					snap.Speed,
					snap.Playing,
					colorWhite.Alpha(0.24),
					colorWhite.Alpha(0.95),
					16,
					func(target time.Duration) {
						if snap.Track != nil {
							a.player.Seek(target)
						}
					},
				).Grow(1)
				ui.Text(c, formatDuration(snap.Duration)).FontSize(11).FontFeatures("tnum").TextColor(textSub).Width(58).NoWrap()
			})

			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if iconButton(c.Key("vid-prev"), iconPrev, 18, textMain, "上一首").Clicked() {
						a.player.Previous()
					}
					if playButton(c.Key("vid-play"), snap.Playing, 22, textMain).Clicked() {
						a.player.TogglePlayPause()
					}
					if iconButton(c.Key("vid-next"), iconNext, 18, textMain, "下一首").Clicked() {
						a.player.Next()
					}
				})

				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					vol := snap.Volume
					if snap.Muted {
						vol = 0
					}
					if iconButton(c.Key("vid-mute"), volumeIcon(snap.Volume, snap.Muted), 16, textMain, "静音").Clicked() {
						a.player.ToggleMute()
					}
					if ui.Slider(c.Key("vid-vol"), &vol, 0, 1).Width(104).Label("音量").Changed() {
						a.player.SetVolume(vol)
						_ = a.store.SetVolume(vol)
					}
				})
			})
		})
	})
}
