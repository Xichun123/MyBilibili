package app

import (
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

func (a *App) renderNowPlaying(getVideo func() player.VideoInstance) {
	isStage := ui.NewMemo(func() bool {
		a.playerVer.Get()
		m := a.player.Snapshot().VideoMode
		return m == player.VideoTheater || m == player.VideoFullScreen
	})

	ui.DynamicOn(isStage.Get, func(stage bool) {
		if stage {
			a.renderVideoStage(getVideo)
		} else {
			a.renderNowPlayingCard(getVideo)
		}
	})
}

func (a *App) renderNowPlayingCard(getVideo func() player.VideoInstance) {
	c := ui.Current()
	// 正在播放页恒为深色沉浸画布，统一使用深色高对比度强调色与浅色滚动条，避免浅色主题下高亮偏暗或出现黑色滚动条
	npPal := paletteFor(true)
	npTheme := npDarkTheme()
	textMain := colorWhite
	textSub := s.RGBA(235, 238, 245, 0.78)
	textMuted := s.RGBA(220, 226, 238, 0.52)

	lyricToolsOpen := ui.NewSignal(false)
	ui.Watch(a.nowPlayingTab.Get, func(tab, _ int) {
		if tab != 0 && lyricToolsOpen.Peek() {
			lyricToolsOpen.Set(false)
		}
	})

	type npBackdrop struct {
		blurBmp *ui.Bitmap
		topBg   s.Color
		baseBg  s.Color
	}
	backdrop := ui.NewMemo(func() npBackdrop {
		a.playerVer.Get()
		a.coverVer.Get()
		snap := a.player.Snapshot()
		var blurBmp *ui.Bitmap
		coverAccent := s.Hex("#282136")
		if snap.Track != nil {
			_, blurBmp, coverAccent = a.getCoverFull(snap.Track.CoverURL)
		}
		topBg, baseBg := backdropGradientColors(coverAccent)
		return npBackdrop{blurBmp: blurBmp, topBg: topBg, baseBg: baseBg}
	})

	ui.Box().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Overflow(s.Clip),
		s.Dynamic(func() s.Attr {
			bd := backdrop.Get()
			return ui.GradientFill(ui.LinearGradient{
				From:  bd.topBg,
				To:    bd.baseBg,
				Angle: 180,
				Oklab: true,
			})
		}),
	).Children(func() {
		// 背景柔焦光晕与暗角统一放在独立的底层 Absolute 容器中，确保绝不遮挡前景控件
		ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).PassThrough(true).Children(func() {
			ui.Show(func() bool { return backdrop.Get().blurBmp != nil }, func() {
				ui.Image(func() ui.ImageSource { return backdrop.Get().blurBmp }).Fit(ui.Cover).
					Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Opacity(0.22)).PassThrough(true)
			})
			ui.Box().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Left(0),
				s.Right(0),
				s.Bottom(0),
				s.Dynamic(func() s.Attr {
					baseBg := backdrop.Get().baseBg
					return ui.GradientFill(ui.LinearGradient{
						From:  baseBg.Alpha(0.08),
						To:    baseBg.Alpha(0.74),
						Angle: 180,
					})
				}),
			).PassThrough(true)
		})

		fgAttrs := []s.Attr{
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.Background(s.Transparent),
		}
		if !a.isHeadless {
			fgAttrs = append(fgAttrs, s.Enter(s.Y(20), s.Scale(0.985), s.Opacity(0.6)), ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}}))
		}
		ui.Themed(npTheme).Key("desk-np-fg").Style(fgAttrs...).Children(func() {
			// 顶栏（兼做窗口拖拽区，自动避让 macOS 红黄绿交通灯与 Windows/Linux 窗口按钮）
			ui.Row().Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					tb := c.TitleBar().Get()
					return s.Of(
						s.Height(max(float32(46), tb.Height)),
						s.Padding(0, max(float32(28), tb.Right+12), 0, max(float32(28), tb.Left+12)),
					)
				}),
				s.Justify(s.SpaceBetween),
				s.Align(s.Center),
			).DragWindow().Children(func() {
				ui.Row().Style(s.Gap(10), s.Align(s.Center)).Children(func() {
					iconButton(iconDown, 18, textMain, "收起播放页").Key("np-close").OnClick(func() {
						if a.player.Snapshot().VideoMode != player.VideoOff {
							a.setVideoModeWithWindow(player.VideoOff)
						}
						a.nowPlayingOpen.Set(false)
					})
					ui.Show(func() bool {
						a.playerVer.Get()
						snap := a.player.Snapshot()
						return snap.Track != nil && snap.AudioQuality != ""
					}, func() {
						a.renderAudioQualityButton(true)
					})
				})

				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					a.renderDesktopRoomButton(true)
					type npTopTrackState struct {
						key        string
						bvid       string
						totalPages int
						dlPct      int
						dlBusy     bool
						pinned     bool
					}
					topTrackState := ui.NewMemo(func() npTopTrackState {
						a.playerVer.Get()
						a.cacheVer.Get()
						snap := a.player.Snapshot()
						if snap.Track == nil {
							return npTopTrackState{}
						}
						tr := *snap.Track
						pct, busy := a.downloadPct(tr.Key())
						pinned := a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key())
						return npTopTrackState{
							key:        tr.Key(),
							bvid:       tr.BVID,
							totalPages: tr.TotalPages,
							dlPct:      pct,
							dlBusy:     busy,
							pinned:     pinned,
						}
					})
					ui.DynamicOn(topTrackState.Get, func(st npTopTrackState) {
						if st.key == "" {
							return
						}
						if st.dlBusy {
							ui.Box().Style(s.Padding(3, 8), s.Radius(6), s.Background(colorWhite.Alpha(0.16))).Children(func() {
								ui.Textf("下载 %d%%", st.dlPct).Style(s.FontSize(11), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(textMain), s.NoWrap(true))
							})
						} else if st.pinned {
							iconButton(iconCheck, 16, npPal.Accent, "已离线下载").Key("np-dl-done").OnClick(func() {
								a.showToast("已离线下载，无网也可播放")
							})
						} else {
							iconButton(iconDownload, 16, textSub, "离线下载当前曲目").Key("np-dl-btn").OnClick(func() {
								if cur := a.player.Snapshot().Track; cur != nil {
									a.DownloadTrack(*cur)
								}
							})
						}
						if st.totalPages > 1 {
							bvid := st.bvid
							glassPill(fmt.Sprintf("%dP 分集", st.totalPages), "查看全部视频分 P", false, func() {
								a.nowPlayingOpen.Set(false)
								a.OpenVideoDetail(bvid)
							}).Key("np-pages")
						}
					})

					if deskSupported {
						iconButtonDyn(
							func() *ui.SVG { return iconDesk },
							16,
							func() s.Color {
								if a.deskCfg.Get().Enabled {
									return npPal.Accent
								}
								return textSub
							},
							func() string { return "桌面悬浮歌词" },
						).Key("np-desk").OnClick(func() {
							a.SetDeskEnabled(!a.deskCfg.Peek().Enabled)
						})
					}

					isCoverVidMemo := ui.NewMemo(func() bool {
						a.playerVer.Get()
						return a.player.Snapshot().VideoMode == player.VideoCover
					})
					ui.DynamicOn(isCoverVidMemo.Get, func(isCoverVid bool) {
						glassPill("封面小窗", "在封面位置播放原视频", isCoverVid, func() {
							if a.player.Snapshot().Track == nil {
								return
							}
							if a.player.Snapshot().VideoMode == player.VideoCover {
								a.setVideoModeWithWindow(player.VideoOff)
							} else {
								a.setVideoModeWithWindow(player.VideoCover)
							}
						}).Key("np-cover-mv")
					})

					glassPill("原视频 MV", "剧场模式看原视频 (M)", false, func() {
						if a.player.Snapshot().Track == nil {
							return
						}
						a.setVideoModeWithWindow(player.VideoTheater)
					}).Key("np-theater-mv")
				})
			})

			// 主体双栏：左封面（或封面位小窗视频）+ 播控，右自动居中滚动歌词 / 评论 / 待播队列
			leftColW := ui.NewMemo(func() float32 {
				w := c.Size().Get().Width
				if w <= 0 {
					return 410
				}
				return min(float32(410), max(float32(310), w*0.35))
			})
			coverW := ui.NewMemo(func() float32 {
				return min(float32(360), max(float32(280), leftColW.Get()-36))
			})
			coverH := ui.NewMemo(func() float32 {
				return coverW.Get() * 248 / 360
			})
			compactNP := ui.NewMemo(func() bool {
				w := c.Size().Get().Width
				return w > 0 && w < 1100
			})

			ui.Row().Style(
				s.Grow(1),
				s.Width(s.Fill),
				s.Padding(func() s.Edges {
					if compactNP.Get() {
						return s.Edges{Top: 12, Right: 26, Bottom: 22, Left: 26}
					}
					return s.Edges{Top: 14, Right: 34, Bottom: 24, Left: 34}
				}),
				s.Gap(func() float32 {
					if compactNP.Get() {
						return 24
					}
					return 40
				}),
				s.Align(s.Stretch),
			).Children(func() {
				// 左栏
				ui.Column().Style(s.Width(leftColW.Get), s.NoShrink(true), s.Height(s.Fill), s.Justify(s.Center), s.Align(s.Center), s.Gap(18)).Children(func() {
					// 封面位 / 内嵌小窗视频槽位：常规音频态保留外框并借助 ContentTransition 丝滑淡入切歌封面，仅在封面小窗视频开关时切换分支
					coverVideoOn := ui.NewMemo(func() bool {
						a.playerVer.Get()
						snap := a.player.Snapshot()
						return snap.VideoMode == player.VideoCover && getVideo() != nil
					})
					curCoverBmp := ui.NewMemo(func() *ui.Bitmap {
						a.playerVer.Get()
						a.coverVer.Get()
						if tr := a.player.Snapshot().Track; tr != nil {
							return a.coverBitmap(tr.CoverURL)
						}
						return nil
					})
					ui.Box().Key("desk-np-cover").Style(
						s.Width(coverW.Get),
						s.Height(coverH.Get),
						s.Radius(18),
						s.Overflow(s.Clip),
						s.Background(s.Hex("#14151a")),
						s.Shadow(s.BoxShadow{X: 0, Y: 18, Blur: 44, Spread: 0, Color: s.RGBA(0, 0, 0, 0.50)}),
					).Children(func() {
						ui.DynamicOn(coverVideoOn.Get, func(vidOn bool) {
							if vidOn {
								ui.DynamicOn(getVideo, func(vp player.VideoInstance) {
									if vp != nil {
										vp.Render().Key("cover-video")
									}
								})
								ui.Show(func() bool {
									a.playerVer.Get()
									return !a.player.Snapshot().VideoReady
								}, func() {
									// 首帧尚未对齐当前音频进度前，保持专辑封面覆盖，避免闪现第 0 秒第一帧。
									ui.Show(func() bool { return curCoverBmp.Get() != nil }, func() {
										ui.Image(func() ui.ImageSource { return curCoverBmp.Get() }).Fit(ui.Cover).
											Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
									})
									ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(s.RGBA(0, 0, 0, 0.45)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										loadingNotice("正在同步原视频画面…", textMain, npPal.Accent)
									})
								})
								ui.Show(func() bool {
									a.playerVer.Get()
									sn := a.player.Snapshot()
									return sn.VideoReady && (sn.Loading || sn.Buffering)
								}, func() {
									ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Background(s.RGBA(0, 0, 0, 0.45)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
										loadingNotice("正在缓冲原视频…", textMain, npPal.Accent)
									})
								})
								ui.Row().Style(s.Position(s.Absolute), s.Right(10), s.Bottom(10), s.Gap(4)).Children(func() {
									iconButton(iconFullScreen, 15, textMain, "全屏看原视频").Key("cov-vid-full").OnClick(func() {
										a.setVideoModeWithWindow(player.VideoFullScreen)
									})
									iconButton(iconClose, 15, textMain, "切回纯音频").Key("cov-vid-close").OnClick(func() {
										a.setVideoModeWithWindow(player.VideoOff)
									})
								})
							} else {
								ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
									ui.Column().Style(
										s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0),
										s.Align(s.Center), s.Justify(s.Center),
									).Children(func() {
										ui.Icon(iconMusic).Style(s.Width(56), s.Height(56), s.TextColor(npPal.Accent))
									})
									ui.Show(func() bool { return curCoverBmp.Get() != nil }, func() {
										img := ui.Image(func() ui.ImageSource { return curCoverBmp.Get() }).Fit(ui.Cover).
											Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0))
										if !a.isHeadless {
											img.ContentTransition(ui.ContentTransition{})
										}
									})
								})
							}
						})
					})

					// 曲目标题 + 喜欢按钮（保留式结构 + ContentTransition，暂停/音量变化零重建）
					hasTrack := ui.NewMemo(func() bool {
						a.playerVer.Get()
						return a.player.Snapshot().Track != nil
					})
					curTitle := ui.NewMemo(func() string {
						a.playerVer.Get()
						a.titleMetaVer.Get()
						if tr := a.player.Snapshot().Track; tr != nil {
							return a.resolveTrackDisplayRaw(*tr).Title
						}
						return ""
					})
					curSubtitle := ui.NewMemo(func() string {
						a.playerVer.Get()
						a.titleMetaVer.Get()
						if tr := a.player.Snapshot().Track; tr != nil {
							return a.resolveTrackDisplayRaw(*tr).Subtitle
						}
						return ""
					})
					curTooltip := ui.NewMemo(func() string {
						a.playerVer.Get()
						a.titleMetaVer.Get()
						if tr := a.player.Snapshot().Track; tr != nil {
							return a.trackTooltip(*tr)
						}
						return ""
					})
					curStatus := ui.NewMemo(func() string {
						a.playerVer.Get()
						return a.player.Snapshot().StatusText
					})
					curFav := ui.NewMemo(func() bool {
						a.playerVer.Get()
						a.libraryVer.Get()
						if tr := a.player.Snapshot().Track; tr != nil {
							return a.store.IsFavoriteTrack(*tr)
						}
						return false
					})

					ui.Show(hasTrack.Get, func() {
						ui.Column().Style(s.Width(s.Fill), s.MaxWidth(coverW.Get), s.Gap(5)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
								ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Tooltip(curTooltip.Get).Children(func() {
									titleEl := ui.Text(curTitle.Get).Style(s.FontSize(20), s.FontWeight(800), s.TextColor(textMain), s.MaxLines(2)).Selectable()
									subEl := ui.Text(curSubtitle.Get).Style(s.FontSize(13), s.TextColor(textSub), s.SingleLine(true)).Selectable()
									if !a.isHeadless {
										titleEl.ContentTransition(ui.ContentTransition{})
										subEl.ContentTransition(ui.ContentTransition{})
									}
									ui.Show(func() bool { return curStatus.Get() != "" }, func() {
										ui.Text(curStatus.Get).Style(s.FontSize(12), s.TextColor(npPal.Accent), s.SingleLine(true))
									})
								})
								ui.Row().Style(s.Align(s.Center), s.Gap(2), s.NoShrink(true)).Children(func() {
									iconButton(iconEdit, 16, textSub, "编辑歌名与歌手").Key("np-edit-meta").OnClick(func() {
										if tr := a.player.Snapshot().Track; tr != nil {
											a.OpenEditTrackMeta(*tr)
										}
									})
									iconButtonDyn(
										func() *ui.SVG {
											if curFav.Get() {
												return iconHeartFill
											}
											return iconHeart
										},
										18,
										func() s.Color {
											if curFav.Get() {
												return npPal.Accent
											}
											return textSub
										},
										func() string {
											if curFav.Get() {
												return "取消喜欢"
											}
											return "喜欢"
										},
									).Key("np-like").OnClick(func() {
										if tr := a.player.Snapshot().Track; tr != nil {
											a.RequestToggleFavorite(*tr)
										}
									})
								})
							})
						})
					})

					// 自绘进度条
					ui.Column().Style(s.Width(s.Fill), s.MaxWidth(coverW.Get), s.Gap(6)).Children(func() {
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
							func() s.Color { return colorWhite.Alpha(0.18) },
							func() s.Color { return colorWhite.Alpha(0.92) },
							16,
							func(target time.Duration) {
								if a.player.Snapshot().Track != nil {
									a.player.Seek(target)
								}
							},
						).Key("np-scrub").Style(s.Width(s.Fill))
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Text(func() string {
								a.playerVer.Get()
								a.playTick.Get()
								return formatDuration(a.player.Snapshot().Position)
							}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(textMuted), s.NoWrap(true))
							ui.Text(func() string {
								a.playerVer.Get()
								return formatDuration(a.player.Snapshot().Duration)
							}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(textMuted), s.NoWrap(true))
						})
					})

					// 矢量播控按钮排（单按钮下拉三态播放模式 + 上一首/播放/下一首）
					ui.Row().Style(s.Align(s.Center), s.Gap(14)).Children(func() {
						a.renderLoopModeButton(true)
						iconButton(iconPrev, 22, textMain, "上一首").Key("np-prev").OnClick(func() {
							a.player.Previous()
						})
						deskHeroPlayButton(func() bool {
							a.playerVer.Get()
							return a.player.Snapshot().Playing
						}).Key("np-play").OnClick(func() {
							a.player.TogglePlayPause()
						})
						iconButton(iconNext, 22, textMain, "下一首").Key("np-next").OnClick(func() {
							a.player.Next()
						})
						// 对称隐形占位，保证主播放按钮严格水平居中
						ui.Box().Style(s.Width(42), s.Height(30))
					})
				})

				// 右栏：自动居中滚动歌词 / 双源评论 / 待播队列
				ui.Column().Style(s.Grow(1), s.Basis(0), s.MinWidth(0), s.Height(s.Fill), s.Gap(12)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
						queueCount := ui.NewMemo(func() int {
							a.playerVer.Get()
							return len(a.player.Snapshot().Queue)
						})
						ui.DynamicOn(queueCount.Get, func(cnt int) {
							deskSpringSegmented(
								"np-right-tab",
								[]string{"歌词", "评论", fmt.Sprintf("队列 (%d)", cnt)},
								a.nowPlayingTab.Get,
								func() Palette { return npPal },
								true,
								func(idx int) { a.nowPlayingTab.Set(idx) },
								"显示滚动歌词",
								"显示网易云热评与 B 站评论",
								"显示待播队列",
							).Style(s.Width(264))
						})

						ui.Show(func() bool {
							a.playerVer.Get()
							return a.nowPlayingTab.Get() == 0 && a.player.Snapshot().Track != nil
						}, func() {
							toolsBtn := ui.ButtonBase().Key("np-lrc-tools").FocusRing(false).
								Label("歌词调整").
								Tooltip("歌词时间轴偏移、B 站字幕与手动搜索歌词").
								Style(
									s.Padding(5, 11),
									s.Radius(999),
									s.HitSlop(4),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										if lyricToolsOpen.Get() {
											return s.Of(s.Background(colorWhite.Alpha(0.94)), s.TextColor(colorInk))
										}
										return s.Of(
											s.Background(colorWhite.Alpha(0.11)),
											s.TextColor(colorWhite.Alpha(0.86)),
											s.Hover(s.Background(colorWhite.Alpha(0.20)), s.TextColor(colorWhite)),
										)
									}),
									ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true}),
								)
							toolsBtn.Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
									ui.Text(func() string {
										a.lyricsVer.Get()
										a.dataMu.RLock()
										off := a.lyricOffset
										a.dataMu.RUnlock()
										if off != 0 {
											return fmt.Sprintf("歌词调整 (%+.1fs)", off)
										}
										return "歌词调整"
									}).Style(s.FontSize(11.5), s.FontWeight(600), s.FontFeatures("tnum"), s.NoWrap(true))
									ui.Icon(iconDown).Style(s.Width(11), s.Height(11))
								})
							})
							toolsBtn.OnClick(func() {
								lyricToolsOpen.Set(!lyricToolsOpen.Peek())
							})

							ui.PopoverBase(toolsBtn, lyricToolsOpen, func(panel ui.Element) {
								panel.Key("np-lrc-tools-pop").Label("歌词调整面板").Style(
									s.Width(244),
									s.Padding(12),
									s.Radius(12),
									s.Gap(10),
									s.Background(s.Hex("#1F212B")),
									s.BorderWidth(0.5),
									s.BorderColor(s.RGBA(255, 255, 255, 0.12)),
									s.Shadow(s.BoxShadow{X: 0, Y: 12, Blur: 32, Spread: -4, Color: s.RGBA(0, 0, 0, 0.42)}),
								)

								ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
									ui.Text("时间轴偏移").Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(textMuted))
									ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(6)).Children(func() {
										glassPill("-0.5s", "歌词提前 0.5 秒 ([)", false, func() {
											a.AdjustLyricOffset(-0.5)
										}).Key("np-lrc-minus")
										ui.Text(func() string {
											a.lyricsVer.Get()
											a.dataMu.RLock()
											off := a.lyricOffset
											a.dataMu.RUnlock()
											return fmt.Sprintf("%+.1fs", off)
										}).Style(s.FontSize(12.5), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(textMain), s.NoWrap(true))
										glassPill("+0.5s", "歌词延后 0.5 秒 (])", false, func() {
											a.AdjustLyricOffset(0.5)
										}).Key("np-lrc-plus")
									})
								})

								ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(s.RGBA(255, 255, 255, 0.08)))

								popAction := func(key, title, desc string, onClick func()) {
									btn := ui.ButtonBase().Key(key).FocusRing(false).Label(title).Tooltip(desc).Style(
										s.Width(s.Fill),
										s.Padding(8, 10),
										s.Radius(8),
										s.Cursor(s.CursorPointer),
										s.Background(s.Transparent),
										s.Hover(s.Background(colorWhite.Alpha(0.10))),
									)
									btn.Children(func() {
										ui.Column().Style(s.Width(s.Fill), s.Gap(1)).Children(func() {
											ui.Text(title).Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(textMain), s.SingleLine(true))
											ui.Text(desc).Style(s.FontSize(11), s.TextColor(textMuted), s.SingleLine(true))
										})
									})
									btn.OnClick(onClick)
								}
								ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
									popAction("np-lrc-bili", "B站字幕", "切换为 B 站原视频自带字幕", func() {
										lyricToolsOpen.Set(false)
										a.SwitchToBilibiliSubtitle()
									})
									popAction("np-lrc-search", "手搜歌词", "手动搜索并更换歌词", func() {
										lyricToolsOpen.Set(false)
										if tr := a.player.Snapshot().Track; tr != nil {
											a.OpenLyricSearchModal(*tr)
										}
									})
								})
							}, ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: 8, SwallowOutside: true})
						})
					})

					ui.DynamicOn(a.nowPlayingTab.Get, func(tab int) {
						switch tab {
						case 0:
							a.renderLyricsPanel(textMain, textSub, textMuted)
						case 1:
							a.renderDesktopCommentsPanel(npPal, textMain, textSub, textMuted)
						default:
							a.renderNowPlayingQueue(npPal, textMain, textMuted)
						}
					})
				})
			})
		})
	})
}

func (a *App) renderLyricsPanel(textMain, textSub, textMuted s.Color) {
	// 切歌时复位滚动条
	ui.Watch(func() string {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.Key()
		}
		return ""
	}, func(tk, _ string) {
		if tk != "" && tk != a.lastScrolledKey {
			a.lastScrolledKey = tk
			a.lastScrolledLine = -2
			a.lyricScroll.ScrollTo(0, 0)
		}
	})

	// 实时高亮行（仅随进度与歌词偏移变化，并通过 Selector 仅唤醒旧行与新行）
	activeLine := ui.NewMemo(func() int {
		a.playerVer.Get()
		a.playTick.Get()
		a.lyricsVer.Get()
		a.dataMu.RLock()
		doc := a.lyricDoc
		offset := a.lyricOffset
		a.dataMu.RUnlock()
		if doc == nil || len(doc.Lines) == 0 {
			return -1
		}
		return lyrics.ActiveIndex(doc.Lines, a.player.Snapshot().Position, offset)
	})
	activeSel := ui.NewSelector(activeLine)

	// 保存当前歌词文档每一行的元素句柄，供 ScrollIntoView 按真实排版高度精确居中
	var rowEls map[int]ui.Element
	scrollActiveLine := func(active int) {
		if active < 0 || rowEls == nil {
			return
		}
		el, ok := rowEls[active]
		if !ok {
			return
		}
		a.lastScrolledLine = active
		var anim *ui.Animation
		if !a.isHeadless {
			anim = &ui.Smooth
		}
		el.ScrollIntoView(ui.ScrollIntoViewOptions{
			Align:     s.Center,
			Animation: anim,
		})
	}

	// 高亮行切换时按真实布局居中滚入视野
	ui.Watch(activeLine.Get, func(active, _ int) {
		if active < 0 || active == a.lastScrolledLine {
			return
		}
		scrollActiveLine(active)
	})

	ui.Dynamic(func() {
		a.lyricsVer.Get()
		a.dataMu.RLock()
		loading := a.lyricLoading
		doc := a.lyricDoc
		a.dataMu.RUnlock()

		rowEls = nil
		if loading {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center)).Children(func() {
				loadingNotice("正在从网易云音乐、LRCLIB 与 B 站字幕匹配同步歌词…", textSub, darkPal.Accent)
			})
			return
		}
		if doc == nil || len(doc.Lines) == 0 {
			ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Justify(s.Center), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text("暂未自动匹配到滚动歌词").Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(textMain))
				ui.Text("可手动搜索匹配歌词，或直接切看原视频画面").Style(s.FontSize(13), s.TextColor(textMuted))
				ui.Show(func() bool {
					a.playerVer.Get()
					return a.player.Snapshot().Track != nil
				}, func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
						glassPill("手搜歌词", "手动搜索并更换歌词", false, func() {
							if tr := a.player.Snapshot().Track; tr != nil {
								a.OpenLyricSearchModal(*tr)
							}
						}).Key("lrc-empty-search")
						ui.PrimaryButton("切看原视频画面").Key("lrc-empty-mv").OnClick(func() {
							a.setVideoModeWithWindow(player.VideoTheater)
						})
					})
				})
			})
			return
		}

		rowEls = make(map[int]ui.Element, len(doc.Lines))
		ui.Textf("来源：%s", doc.Source).Style(s.FontSize(11.5), s.TextColor(textMuted), s.Padding(0, 0, 4, 14))

		ui.Themed(npDarkTheme()).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill), s.Margin(4, 0, 6, 0), s.Background(s.Transparent)).Children(func() {
			ui.ScrollView().Key("np-lyrics-scroll").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).TrackScroll(a.lyricScroll).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(16, 12, 16, 0), s.Gap(8)).Children(func() {
					// 顶部留白，使开头几句也能自然居中
					ui.Box().Style(s.Height(110))

					for i, ln := range doc.Lines {
						i, ln := i, ln
						isAct := func() bool { return activeSel.Is(i) }
						lineBox := ui.Column().Key(fmt.Sprintf("lrc-ln-%d", i)).Style(
							s.Width(s.Fill),
							s.Padding(10, 14),
							s.Radius(12),
							s.Gap(4),
							s.Cursor(s.CursorPointer),
							s.Dynamic(func() s.Attr {
								if isAct() {
									return s.Of(
										s.Background(colorWhite.Alpha(0.09)),
										s.TextColor(textMain),
									)
								}
								return s.Of(
									s.Background(s.Transparent),
									s.TextColor(textSub.Alpha(0.45)),
									s.Hover(s.Background(colorWhite.Alpha(0.05)), s.TextColor(textSub.Alpha(0.85))),
								)
							}),
							ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 150 * time.Millisecond}}),
						)
						rowEls[i] = lineBox
						lineBox.Children(func() {
							ui.Text(ln.Text).Style(
								s.FontSize(func() float32 {
									if isAct() {
										return 24
									}
									return 18
								}),
								s.LineHeight(1.45),
								s.FontWeight(func() s.Weight {
									if isAct() {
										return 800
									}
									return 600
								}),
							)
							if ln.Trans != "" {
								ui.Text(ln.Trans).Style(
									s.FontSize(14),
									s.TextColor(func() s.Color {
										if isAct() {
											return textSub
										}
										return textMuted
									}),
								)
							}
						})
						lineBox.OnClick(func() {
							a.dataMu.RLock()
							offset := a.lyricOffset
							a.dataMu.RUnlock()
							target := ln.Time - time.Duration(offset*float64(time.Second))
							if target < 0 {
								target = 0
							}
							a.player.Seek(target)
						})
					}

					// 底部留白，使结尾几句也能居中显示
					ui.Box().Style(s.Height(220))
				})
			})
		})

		if cur := activeLine.Peek(); cur >= 0 {
			scrollActiveLine(cur)
		}
	})
}

func (a *App) renderNowPlayingQueue(pal Palette, textMain, textMuted s.Color) {
	queueItems := ui.NewMemoFunc(func() []queueRowItem {
		a.playerVer.Get()
		a.roomVer.Get()
		return a.buildQueueRowItems()
	}, slices.Equal)
	queueIdx := ui.NewMemo(func() int {
		a.playerVer.Get()
		return a.player.Snapshot().QueueIndex
	})
	queueSel := ui.NewSelector(queueIdx)

	qList := ui.List(queueItems.Get, func(it queueRowItem) string {
		return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
	}, func(it queueRowItem, _ ui.ListRow) {
		isAct := func() bool { return queueSel.Is(it.Index) }
		tr := it.Track
		row := ui.Row().Key(fmt.Sprintf("np-q-%d-%s", it.Index, tr.Key())).Style(
			s.Width(s.Fill),
			s.Height(56),
			s.Padding(10, 12),
			s.Radius(8),
			s.Justify(s.SpaceBetween),
			s.Align(s.Center),
			s.Gap(12),
			s.Cursor(s.CursorPointer),
			s.Dynamic(func() s.Attr {
				if isAct() {
					return s.Background(pal.Accent.Alpha(0.20))
				}
				return s.Of(s.Background(colorWhite.Alpha(0.04)), s.Hover(s.Background(colorWhite.Alpha(0.08))))
			}),
		)
		row.Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Tooltip(func() string { return a.trackTooltip(tr) }).Children(func() {
				ui.Text(func() string { return a.trackTitle(tr) }).Style(
					s.FontSize(14),
					s.FontWeight(600),
					s.TextColor(func() s.Color {
						if isAct() {
							return pal.AccentHover
						}
						return textMain
					}),
					s.SingleLine(true),
				)
				ui.Text(func() string { return roomQueueSubtitle(a.trackSubtitle(tr), it.AddedBy) }).Style(s.FontSize(12), s.TextColor(textMuted), s.SingleLine(true))
			})
			ui.Text(formatSeconds(tr.Duration)).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(textMuted), s.NoWrap(true))
		})
		row.OnClick(func() {
			a.player.PlayAt(it.Index)
		})
	}).RowHeight(60)
	qList.Key("np-queue-list").Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill))
}

// renderVideoStage 沉浸视频剧场 / 全屏模式：
// 原生 GPU 硬解铺底 + 鼠标静置 3 秒自动淡出上下播控栏并隐藏指针 + 底部居中同步歌词。
func (a *App) renderVideoStage(getVideo func() player.VideoInstance) {
	c := ui.Current()
	textMain := colorWhite
	textSub := s.RGBA(235, 238, 245, 0.78)

	const idleTimeout = 3 * time.Second
	moveSeq := ui.NewSignal(0)
	idleHidden := ui.NewSignal(false)

	type idleWatchKey struct {
		seq   int
		canGo bool
	}
	ui.Watch(func() idleWatchKey {
		a.playerVer.Get()
		snap := a.player.Snapshot()
		return idleWatchKey{
			seq:   moveSeq.Get(),
			canGo: snap.Playing && !snap.Loading && !snap.Buffering,
		}
	}, func(k, _ idleWatchKey) {
		idleHidden.Set(false)
		if k.canGo {
			cancel := c.After(idleTimeout, func() {
				idleHidden.Set(true)
			})
			ui.OnCleanup(cancel)
		}
	})

	controlsVisible := ui.NewMemo(func() bool {
		a.playerVer.Get()
		snap := a.player.Snapshot()
		if !snap.Playing || snap.Loading || snap.Buffering {
			return true
		}
		return !idleHidden.Get()
	})

	ctrlAlpha := ui.AnimateTo(func() float32 {
		if controlsVisible.Get() {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 220 * time.Millisecond})

	lyricBottom := ui.AnimateTo(func() float32 {
		if controlsVisible.Get() {
			return 104
		}
		return 34
	}, ui.Smooth)

	curtainAlpha := ui.AnimateTo(func() float32 {
		a.playerVer.Get()
		if getVideo() == nil || !a.player.Snapshot().VideoReady {
			return 1
		}
		return 0
	}, ui.Animation{Duration: 160 * time.Millisecond})

	stage := ui.Themed(npDarkTheme()).Key("mv-stage").Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Background(s.Hex("#050608")),
		s.Cursor(func() s.CursorShape {
			if !controlsVisible.Get() {
				return s.CursorNone
			}
			return s.CursorDefault
		}),
	)
	stage.OnPointerMove(func(float32, float32) {
		bumpSig(moveSeq)
	})
	stage.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress {
			bumpSig(moveSeq)
		}
	})

	stage.Children(func() {
		// 底层：原生 GPU 硬件解码视频（按实例引用切换，支持同模式切歌无缝替换）
		ui.DynamicOn(getVideo, func(vp player.VideoInstance) {
			if vp == nil {
				return
			}
			vid := vp.Render().Key("stage-video")
			vid.OnPointer(func(ev ui.PointerEvent) {
				if ev.Kind == ui.PointerPress && ev.Clicks == 2 {
					if a.player.Snapshot().VideoMode == player.VideoFullScreen {
						a.setVideoModeWithWindow(player.VideoTheater)
					} else {
						a.setVideoModeWithWindow(player.VideoFullScreen)
					}
				}
			})
		})

		// 首帧定位遮罩：视频尚未真正定位到当前音频进度前保持不透明暗幕，彻底消除“先闪第一帧再快进跳转”
		ui.Show(func() bool { return curtainAlpha.Get() > 0.01 }, func() {
			ui.Column().Style(
				s.Position(s.Absolute),
				s.Top(0),
				s.Left(0),
				s.Right(0),
				s.Bottom(0),
				s.Background(s.Hex("#050608")),
				ui.LiveOpacity(curtainAlpha),
				s.Align(s.Center),
				s.Justify(s.Center),
			).PassThrough(true).Children(func() {
				ui.Box().Style(s.Padding(10, 18), s.Radius(12), s.Background(s.RGBA(255, 255, 255, 0.08))).Children(func() {
					ui.Text(func() string {
						a.playerVer.Get()
						if msg := a.player.Snapshot().StatusText; msg != "" {
							return msg
						}
						return "正在加载原视频画面…"
					}).Style(s.FontSize(14), s.TextColor(textMain))
				})
			})
		})

		ui.Show(func() bool {
			a.playerVer.Get()
			snap := a.player.Snapshot()
			return curtainAlpha.Get() <= 0.01 && (snap.Loading || snap.Buffering)
		}, func() {
			ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).Children(func() {
				ui.Box().Style(s.Padding(10, 18), s.Radius(12), s.Background(s.RGBA(0, 0, 0, 0.65))).Children(func() {
					ui.Text("正在缓冲原视频…").Style(s.FontSize(14), s.TextColor(textMain))
				})
			})
		})

		// 顶部半透明渐变栏：返回、歌名、模式切换、歌词偏移（静置 3 秒淡出，避让 macOS 红黄绿交通灯）
		topBar := ui.Row().Style(
			s.Position(s.Absolute),
			s.Top(0),
			s.Left(0),
			s.Right(0),
			s.Dynamic(func() s.Attr {
				tb := c.TitleBar().Get()
				return s.Of(
					s.Height(max(float32(62), tb.Height+18)),
					s.Padding(10, max(float32(24), tb.Right+12), 10, max(float32(24), tb.Left+12)),
				)
			}),
			s.Justify(s.SpaceBetween),
			s.Align(s.Center),
			s.Gap(12),
			ui.GradientFill(ui.LinearGradient{
				From:  s.RGBA(0, 0, 0, 0.78),
				To:    s.RGBA(0, 0, 0, 0),
				Angle: 180,
			}),
			ui.LiveOpacity(ctrlAlpha),
		).PassThrough(func() bool { return !controlsVisible.Get() }).DragWindow()

		topBar.Children(func() {
			ui.Row().Style(s.Gap(12), s.Align(s.Center), s.Grow(1), s.MinWidth(0)).Children(func() {
				iconButton(iconDown, 18, textMain, "收起播放页").Key("mv-close").OnClick(func() {
					a.setVideoModeWithWindow(player.VideoOff)
					a.nowPlayingOpen.Set(false)
				})
				ui.Dynamic(func() {
					a.playerVer.Get()
					a.titleMetaVer.Get()
					snap := a.player.Snapshot()
					if snap.Track == nil {
						return
					}
					meta := a.resolveTrackDisplayRaw(*snap.Track)
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text(meta.Title).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(textMain), s.SingleLine(true))
						sub := meta.Subtitle
						if snap.VideoQuality != "" {
							sub = fmt.Sprintf("%s · %s", sub, snap.VideoQuality)
						}
						ui.Text(sub).Style(s.FontSize(11.5), s.TextColor(textSub), s.SingleLine(true))
					})
				})
			})

			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Show(a.mvLyricsVisible, func() {
					iconButton(iconBack, 15, textSub, "歌词提前 0.5 秒").Key("mv-lrc-minus").OnClick(func() {
						a.AdjustLyricOffset(-0.5)
					})
					iconButton(iconForward, 15, textSub, "歌词延后 0.5 秒").Key("mv-lrc-plus").OnClick(func() {
						a.AdjustLyricOffset(0.5)
					})
				})
				ui.DynamicOn(a.mvLyricsVisible.Get, func(on bool) {
					pillBadge("歌词", "显示 / 隐藏 MV 叠加歌词 (L)", on, textMain, colorInk, func() {
						a.SetMVLyricsVisible(!a.mvLyricsVisible.Peek())
					}).Key("mv-lrc-toggle")
				})
				iconButton(iconMiniWin, 16, textMain, "封面小窗模式").Key("mv-mini").OnClick(func() {
					a.setVideoModeWithWindow(player.VideoCover)
				})
				iconButtonDyn(
					func() *ui.SVG {
						a.playerVer.Get()
						if a.player.Snapshot().VideoMode == player.VideoFullScreen {
							return iconExitFull
						}
						return iconFullScreen
					},
					16,
					func() s.Color { return textMain },
					func() string {
						a.playerVer.Get()
						if a.player.Snapshot().VideoMode == player.VideoFullScreen {
							return "退出全屏"
						}
						return "沉浸全屏"
					},
				).Key("mv-full-toggle").OnClick(func() {
					if a.player.Snapshot().VideoMode == player.VideoFullScreen {
						a.setVideoModeWithWindow(player.VideoTheater)
					} else {
						a.setVideoModeWithWindow(player.VideoFullScreen)
					}
				})
				pillBadge("纯音频", "切回纯音频 (M)", false, textMain, colorInk, func() {
					a.setVideoModeWithWindow(player.VideoOff)
				}).Key("mv-audio-only")
			})
		})

		// 视频下方居中叠加当前正在唱的同步歌词（默认关闭，需要时点击右上角「歌词」或按 L 键开启）
		ui.Show(a.mvLyricsVisible, func() {
			type mvLyricLine struct {
				text  string
				trans string
			}
			curLine := ui.NewMemo(func() mvLyricLine {
				a.playerVer.Get()
				a.playTick.Get()
				a.lyricsVer.Get()
				a.dataMu.RLock()
				doc := a.lyricDoc
				offset := a.lyricOffset
				a.dataMu.RUnlock()
				if doc == nil || len(doc.Lines) == 0 {
					return mvLyricLine{}
				}
				idx := lyrics.ActiveIndex(doc.Lines, a.player.Snapshot().Position, offset)
				if idx < 0 {
					return mvLyricLine{}
				}
				return mvLyricLine{text: doc.Lines[idx].Text, trans: doc.Lines[idx].Trans}
			})

			ui.Show(func() bool { return curLine.Get().text != "" }, func() {
				ui.Column().Style(
					s.Position(s.Absolute),
					s.Left(48),
					s.Right(48),
					s.Bottom(func() float32 { return lyricBottom.Get() }),
					s.Align(s.Center),
				).PassThrough(true).Children(func() {
					ui.Column().Style(s.Padding(8, 18), s.Radius(12), s.Background(s.RGBA(0, 0, 0, 0.58)), s.Align(s.Center), s.Gap(3)).Children(func() {
						ui.Text(func() string { return curLine.Get().text }).Style(s.FontSize(18), s.FontWeight(700), s.TextColor(textMain), s.TextAlign(s.Center))
						ui.Show(func() bool { return curLine.Get().trans != "" }, func() {
							ui.Text(func() string { return curLine.Get().trans }).Style(s.FontSize(13), s.TextColor(textSub), s.TextAlign(s.Center))
						})
					})
				})
			})
		})

		// 底部半透明渐变播控条（静置 3 秒淡出）
		botBar := ui.Column().Style(
			s.Position(s.Absolute),
			s.Left(0),
			s.Right(0),
			s.Bottom(0),
			s.Padding(16, 28, 18, 28),
			s.Gap(8),
			ui.GradientFill(ui.LinearGradient{
				From:  s.RGBA(0, 0, 0, 0),
				To:    s.RGBA(0, 0, 0, 0.84),
				Angle: 180,
			}),
			ui.LiveOpacity(ctrlAlpha),
		).PassThrough(func() bool { return !controlsVisible.Get() })

		botBar.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
				ui.Text(func() string {
					a.playerVer.Get()
					a.playTick.Get()
					return formatDuration(a.player.Snapshot().Position)
				}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(textSub), s.Width(58), s.NoWrap(true), s.TextAlign(s.End))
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
					func() s.Color { return colorWhite.Alpha(0.24) },
					func() s.Color { return colorWhite.Alpha(0.95) },
					16,
					func(target time.Duration) {
						if a.player.Snapshot().Track != nil {
							a.player.Seek(target)
						}
					},
				).Key("mv-scrub").Style(s.Grow(1))
				ui.Text(func() string {
					a.playerVer.Get()
					return formatDuration(a.player.Snapshot().Duration)
				}).Style(s.FontSize(11), s.FontFeatures("tnum"), s.TextColor(textSub), s.Width(58), s.NoWrap(true))
			})

			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					iconButton(iconPrev, 18, textMain, "上一首").Key("mv-prev").OnClick(func() {
						a.player.Previous()
					})
					playButton(
						func() bool {
							a.playerVer.Get()
							return a.player.Snapshot().Playing
						},
						22,
						func() s.Color { return textMain },
					).Key("mv-play").OnClick(func() {
						a.player.TogglePlayPause()
					})
					iconButton(iconNext, 18, textMain, "下一首").Key("mv-next").OnClick(func() {
						a.player.Next()
					})
				})

				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					effectiveVol := func() float64 {
						snap := a.player.Snapshot()
						if snap.Muted {
							return 0
						}
						return snap.Volume
					}
					volSig := ui.NewSignal(effectiveVol())
					ui.Watch(func() float64 {
						a.playerVer.Get()
						return effectiveVol()
					}, func(v, _ float64) {
						volSig.Set(v)
					})

					iconButtonDyn(
						func() *ui.SVG {
							a.playerVer.Get()
							snap := a.player.Snapshot()
							return volumeIcon(snap.Volume, snap.Muted)
						},
						16,
						func() s.Color { return textMain },
						func() string { return "静音" },
					).Key("mv-mute").OnClick(func() {
						a.player.ToggleMute()
					})

					ui.Slider(volSig, 0, 1).Key("vid-vol").Label("音量").Style(s.Width(104)).OnChange(func() {
						v := volSig.Peek()
						a.player.SetVolume(v)
						_ = a.store.SetVolume(v)
					})
				})
			})
		})
	})
}
