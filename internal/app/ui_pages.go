package app

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/player"
)

func (a *App) renderMainContent(deletePlConfirm *desktopDeletePlState) {
	c := ui.Current()

	scrollKey := ui.NewMemo(func() string {
		pg := a.page.Get()
		key := "main-scroll-" + string(pg)
		switch pg {
		case PagePlaylist:
			key += "-" + a.selectedPlaylist.Get()
		case PageVideoDetail:
			a.detailVer.Get()
			a.dataMu.RLock()
			if a.detail != nil {
				key += "-" + a.detail.BVID
			}
			a.dataMu.RUnlock()
		case PageBiliFolders:
			a.accountVer.Get()
			a.dataMu.RLock()
			key += fmt.Sprintf("-%d-%d", a.biliFolderTab, a.activeFolderID)
			a.dataMu.RUnlock()
		}
		return key
	})

	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// 顶部全宽窗口拖拽区，支持双击缩放窗口
		ui.Box().Style(
			s.Width(s.Fill),
			s.Height(func() float32 {
				dragH := c.TitleBar().Get().Bottom
				if dragH < 30 {
					dragH = 30
				}
				if dragH > 38 {
					dragH = 38
				}
				return dragH
			}),
			s.NoShrink(true),
			s.Background(tokCanvas),
		).DragWindow()

		ui.DynamicOn(scrollKey.Get, func(sk string) {
			pg := a.page.Peek()
			ui.ScrollView().Key(sk).TrackScroll(a.scrollStateFor(sk)).Style(s.Grow(1), s.Basis(0), s.MinHeight(0), s.Width(s.Fill)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Padding(6, 28, 36, 28), s.Gap(20)).Children(func() {
					switch pg {
					case PageDiscover:
						a.renderDiscoverPage()
					case PageSearch:
						a.renderSearchPage()
					case PageFavorites:
						a.renderTrackCollectionPage(
							func() string { return "我喜欢的音乐" },
							func() string {
								a.libraryVer.Get()
								return fmt.Sprintf("共 %d 首", len(a.store.Favorites()))
							},
							func() []bilibili.Track {
								a.libraryVer.Get()
								return a.store.Favorites()
							},
							"",
							nil,
						)
					case PageBiliFolders:
						a.renderBiliFoldersPage()
					case PageDownloads:
						a.renderDownloadsPage()
					case PagePlaylist:
						a.renderLocalPlaylistPage(deletePlConfirm)
					case PageImport:
						a.renderImportPage()
					case PageHistory:
						a.renderTrackCollectionPage(
							func() string { return "最近播放" },
							func() string {
								a.libraryVer.Get()
								return fmt.Sprintf("共 %d 首", len(a.store.History()))
							},
							func() []bilibili.Track {
								a.libraryVer.Get()
								return a.store.History()
							},
							"",
							nil,
						)
					case PageVideoDetail:
						a.renderVideoDetailPage()
					case PageSettings:
						a.renderSettingsPage()
					}
				})
			})
		})
	})
}

func (a *App) renderDiscoverPage() {
	c := ui.Current()

	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text("发现音乐").Style(pageHeadingStyle)
			ui.Text(func() string {
				a.discoverVer.Get()
				a.playlistCat.Get()
				tab := a.discoverTab.Get()
				return a.discoverSubtitle(tab, a.discoverSnapshot(tab))
			}).Style(pageSubheadingStyle, s.SingleLine(true))
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(func() bool {
				a.discoverVer.Get()
				tab := a.discoverTab.Get()
				if tab == DiscoverTabPlaylists {
					return false
				}
				return len(a.discoverSnapshot(tab).tracks) > 0
			}, func() {
				ui.PrimaryButton("播放全部").Key("disc-play-all").OnClick(func() {
					tracks := a.discoverSnapshot(a.discoverTab.Peek()).tracks
					if len(tracks) > 0 {
						a.player.PlayQueue(tracks, 0)
					}
				})
			})
			iconButtonSecondary(iconRefresh, 16, "换一批 / 刷新").Key("disc-refresh").OnClick(func() {
				go a.RefreshDiscover()
			})
		})
	})

	// 直达栏：清爽单层输入栏，支持粘贴 B 站视频链接/BV 号展开多 P 或直接搜歌
	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		inp := ui.SearchField(a.directLinkInput).
			Placeholder("粘贴 B 站视频链接 / BV 号（自动展开多 P），或直接输入歌名搜索…").
			OnSubmit(func() {
				q := a.directLinkInput.Peek()
				a.directLinkInput.Set("")
				a.RunSearch(q)
			})
		inp.Key("direct-bv").Style(s.Grow(1))
		ui.Button("直达 / 搜索").Key("direct-bv-go").OnClick(func() {
			q := a.directLinkInput.Peek()
			a.directLinkInput.Set("")
			a.RunSearch(q)
		})
	})

	// 发现分类分段切换（猜你喜欢 / 热歌榜 / 新歌速递 / 歌单 / 音乐区）
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12)).Children(func() {
		deskSpringSegmented("disc-tab", discoverTabLabels, func() int {
			return int(a.discoverTab.Get())
		}, a.palette, false, func(idx int) {
			a.SelectDiscoverTab(DiscoverTab(idx))
		})
		ui.Text(func() string {
			a.discoverVer.Get()
			tab := a.discoverTab.Get()
			if tab == DiscoverTabPlaylists {
				pst := a.playlistSnapshot(a.playlistCat.Get())
				if pst.loading && len(pst.items) > 0 {
					return "正在换一批…"
				}
				if len(pst.items) > 0 {
					return fmt.Sprintf("共 %d 张歌单", len(pst.items))
				}
				return ""
			}
			st := a.discoverSnapshot(tab)
			if st.loading && len(st.tracks) > 0 {
				return "正在换一批…"
			}
			if len(st.tracks) > 0 {
				return fmt.Sprintf("共 %d 首", len(st.tracks))
			}
			return ""
		}).Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(tokTextMuted), s.NoWrap(true))
	})

	// 「歌单」板块专属风格/场景分类胶囊
	ui.Show(func() bool {
		return a.discoverTab.Get() == DiscoverTabPlaylists
	}, func() {
		cats := bilibili.PlaylistCategories()
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(8)).Children(func() {
			for _, cat := range cats {
				cMeta := cat
				isActive := func() bool { return a.playlistCat.Get() == cMeta.ID }
				btn := ui.ButtonBase().Key("disc-pl-cat-"+string(cMeta.ID)).FocusRing(false).Style(
					s.Padding(5, 13),
					s.Radius(999),
					s.Cursor(s.CursorPointer),
					s.Dynamic(func() s.Attr {
						if isActive() {
							return s.Of(
								s.Background(tokAccent),
								s.TextColor(colorWhite),
							)
						}
						return s.Of(
							s.Background(tokSurfaceRaised),
							s.TextColor(tokTextSecondary),
							s.Hover(s.Background(tokHover)),
						)
					}),
				).OnClick(func() {
					a.SelectPlaylistCategory(cMeta.ID)
				})
				btn.Children(func() {
					ui.Text(cMeta.Label).Style(
						s.FontSize(12.5),
						s.Dynamic(func() s.Attr {
							if isActive() {
								return s.FontWeight(s.Semibold)
							}
							return s.FontWeight(s.Medium)
						}),
						s.NoWrap(true),
					)
				})
			}
		})
	})

	cols := ui.NewMemo(func() int {
		w := c.Size().Get().Width
		switch {
		case w > 0 && w < 1050:
			return 3
		case w >= 1480:
			return 5
		default:
			return 4
		}
	})

	ts := a.newTrackSelector()
	discoverItems := ui.NewMemoFunc(func() []indexedTrack {
		a.discoverVer.Get()
		tab := a.discoverTab.Get()
		if tab == DiscoverTabPlaylists {
			return nil
		}
		st := a.discoverSnapshot(tab)
		return indexTrackSlice(st.tracks)
	}, slices.Equal)
	playlistItems := ui.NewMemoFunc(func() []bilibili.PlaylistItem {
		a.discoverVer.Get()
		if a.discoverTab.Get() != DiscoverTabPlaylists {
			return nil
		}
		return a.playlistSnapshot(a.playlistCat.Get()).items
	}, slices.Equal)
	discoverState := ui.NewMemo(func() string {
		a.discoverVer.Get()
		tab := a.discoverTab.Get()
		if tab == DiscoverTabPlaylists {
			pst := a.playlistSnapshot(a.playlistCat.Get())
			if len(pst.items) == 0 && pst.loading {
				return "loading_playlists"
			}
			if len(pst.items) == 0 && pst.err != "" {
				return "err:" + pst.err
			}
			if len(pst.items) == 0 && pst.loaded {
				return "empty_playlists"
			}
			return "ready_playlists"
		}
		st := a.discoverSnapshot(tab)
		if len(st.tracks) == 0 && st.loading {
			return "loading"
		}
		if len(st.tracks) == 0 && st.emptyNoSeeds {
			return "no_seeds"
		}
		if len(st.tracks) == 0 && st.err != "" {
			return "err:" + st.err
		}
		return "ready"
	})

	ui.DynamicOn(discoverState.Get, func(st string) {
		if st == "loading" {
			loadingNotice("正在为你挑选音乐…", tokTextMuted, tokAccent)
			return
		}
		if st == "loading_playlists" {
			loadingNotice("正在为你筛选高口碑多 P 歌单…", tokTextMuted, tokAccent)
			return
		}
		if st == "empty_playlists" {
			ui.Column().Style(s.Width(s.Fill), s.Padding(44, 24), s.Align(s.Center), s.Gap(12), deskCard16).Children(func() {
				ui.Icon(iconPlaylist).Style(s.Width(32), s.Height(32), s.TextColor(tokTextMuted))
				ui.Text("这一批暂未筛到合适的多 P 歌单").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText))
				ui.Text("试试刷新换一批，或切换到其他风格分类看看").Style(s.FontSize(13), s.TextColor(tokTextMuted))
				ui.PrimaryButton("换一批试试").Key("disc-pl-empty-refresh").OnClick(func() {
					go a.RefreshDiscover()
				})
			})
			return
		}
		if st == "no_seeds" {
			ui.Column().Style(s.Width(s.Fill), s.Padding(44, 24), s.Align(s.Center), s.Gap(12), deskCard16).Children(func() {
				ui.Icon(iconMusic).Style(s.Width(32), s.Height(32), s.TextColor(tokTextMuted))
				ui.Text("还没有足够的听歌记录").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText))
				ui.Text("多收藏或听几首歌，这里就会按你的口味自动推荐相似曲风").Style(s.FontSize(13), s.TextColor(tokTextMuted))
				ui.PrimaryButton("先去逛热歌榜").Key("disc-goto-hot").OnClick(func() {
					a.SelectDiscoverTab(DiscoverTabHot)
				})
			})
			return
		}
		if len(st) > 4 && st[:4] == "err:" {
			ui.Column().Style(s.Width(s.Fill), s.Padding(24), s.Gap(10), s.Align(s.Start)).Children(func() {
				ui.Text(st[4:]).Style(s.FontSize(14), s.TextColor(tokDanger))
				ui.PrimaryButton("重新加载").Key("disc-retry").OnClick(func() {
					go a.RefreshDiscover()
				})
			})
			return
		}

		if st == "ready_playlists" {
			ui.Box().Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					return s.Columns(s.Repeat(cols.Get(), s.Fr(1)))
				}),
				s.Gap(16),
			).Children(func() {
				ui.For(playlistItems.Get, func(it bilibili.PlaylistItem) string {
					return it.BVID
				}, func(it bilibili.PlaylistItem) {
					a.renderPlaylistCard(it)
				})
			})
			return
		}

		// MySpotify 风格的自适应等宽卡片网格，左右边缘与搜索栏齐平
		ui.Box().Style(
			s.Width(s.Fill),
			s.Dynamic(func() s.Attr {
				return s.Columns(s.Repeat(cols.Get(), s.Fr(1)))
			}),
			s.Gap(16),
		).Children(func() {
			ui.For(discoverItems.Get, func(it indexedTrack) string {
				return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
			}, func(it indexedTrack) {
				a.renderTrackCard(it.Track, func() []bilibili.Track {
					return extractTracks(discoverItems.Peek())
				}, it.Index, ts)
			})
		})
	})
}

func (a *App) renderPlaylistCard(item bilibili.PlaylistItem) {
	cardAttrs := []s.Attr{
		s.Width(s.Fill),
		s.MinWidth(0),
		s.Padding(10),
		s.Gap(8),
		s.Cursor(s.CursorPointer),
		deskCard14,
		trackCardIdleBorderStyle,
	}
	if !a.isHeadless {
		cardAttrs = append(cardAttrs, s.Pressed(s.Scale(0.98)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 130 * time.Millisecond}}))
	}

	card := ui.Column().Key("plcard-" + item.BVID).Group().Style(cardAttrs...)
	card.Children(func() {
		ui.Box().Key("plcard-cov-"+item.BVID).Style(
			s.Width(s.Fill),
			s.Height(124),
			s.Radius(10),
			s.Overflow(s.Clip),
			s.Background(tokSurfaceRaised),
		).Children(func() {
			a.renderFixedCover(
				item.CoverURL,
				26,
				func() s.Color { return tokTextMuted },
				nil,
			)
			// 左上角轻盈收藏热度角标（仅收藏数达到 100 以上展示）
			if item.Favorites >= 100 {
				if favText := formatCompactCount(item.Favorites); favText != "" {
					ui.Box().Style(
						s.Position(s.Absolute),
						s.Left(6),
						s.Top(6),
						s.Padding(2, 6),
						s.Radius(5),
						s.Background(s.Hex("#000000").Alpha(0.62)),
					).PassThrough(true).Children(func() {
						ui.Text(favText+"收藏").Style(s.FontSize(10), s.FontFeatures("tnum"), s.TextColor(colorWhite), s.NoWrap(true))
					})
				}
			}
			// 右下角醒目多 P 歌单徽标（与单曲时长角标明显区分）
			ui.Row().Style(
				s.Position(s.Absolute),
				s.Right(6),
				s.Bottom(6),
				s.Padding(2.5, 7),
				s.Radius(6),
				s.Background(tokAccent),
				s.Align(s.Center),
				s.Gap(3),
			).PassThrough(true).Children(func() {
				ui.Icon(iconPlaylist).Style(s.Width(10), s.Height(10), s.TextColor(colorWhite))
				ui.Textf("%dP", item.PageCount).Style(
					s.FontSize(10.5),
					s.FontWeight(700),
					s.FontFeatures("tnum"),
					s.TextColor(colorWhite),
					s.NoWrap(true),
					s.TextBoxTrim(s.TrimBoth),
					s.TextBoxEdge(s.EdgeCap, s.EdgeAlphabetic),
				)
			})
		})

		ui.Text(item.Title).Style(
			s.FontSize(13),
			s.FontWeight(600),
			s.TextColor(tokText),
			s.MaxLines(2),
			s.Height(36),
		)

		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(item.Artist).Style(
				s.FontSize(11.5),
				s.TextColor(tokTextMuted),
				s.SingleLine(true),
				s.Grow(1),
			)
			playBtn := ui.ButtonBase().Key("plcard-play-"+item.BVID).Style(
				trackMultiPStyle,
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
			).FocusRing(false).Label("连播整张歌单").Tooltip("直接展开全部分 P 并开始连播")
			playBtn.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
					ui.Icon(iconPlay).Style(s.Width(9), s.Height(9))
					ui.Text("连播").Style(s.FontSize(11), s.FontWeight(700), s.NoWrap(true))
				})
			})
			playBtn.OnClick(func() {
				a.PlayMultiPPlaylist(item)
			})
		})
	})
	card.OnClick(func() {
		a.OpenVideoDetail(item.BVID)
	})
	card.ContextMenu(func(m *ui.Menu) {
		a.buildPlaylistCardContextMenu(m, item)
	})
}

// isCurrentTrack 判断列表条目是否对应当前正在播放的曲目。
// 搜索结果、B 站收藏夹与合集接口不返回 CID（条目 CID == 0），播放器开播后会解析出真实 CID，
// 因此当条目尚未携带 CID 时按 BVID 匹配；双方都有 CID 时严格按 (BVID, CID) 匹配避免多 P 误高亮。
func isCurrentTrack(current *bilibili.Track, item bilibili.Track) bool {
	if current == nil || current.BVID == "" || item.BVID == "" || current.BVID != item.BVID {
		return false
	}
	if current.CID > 0 && item.CID > 0 {
		return current.CID == item.CID
	}
	if item.CID <= 0 {
		return true
	}
	return item.Page <= 1
}

// renderTrackIndexCell 渲染桌面端曲目列表左侧序号列：当前曲目以强调色声波图标替代序号，一目了然。
func (a *App) renderTrackIndexCell(idx int, isCurrent, isPlaying func() bool) {
	ui.Show(isCurrent, func() {
		ui.Row().Style(s.Width(32), s.Align(s.Center), s.Justify(s.End)).Label(func() string {
			if isPlaying() {
				return "正在播放"
			}
			return "当前已暂停"
		}).Children(func() {
			ui.Icon(iconEqualizer).Style(s.Width(14), s.Height(14), s.TextColor(func() s.Color {
				if isPlaying() {
					return tokAccent
				}
				return tokAccentDim
			}))
		})
	})
	ui.Show(func() bool { return !isCurrent() }, func() {
		ui.Textf("%d", idx+1).Style(
			s.FontSize(12),
			s.FontFeatures("tnum"),
			s.TextColor(tokTextMuted),
			s.Width(32),
			s.NoWrap(true),
			s.TextAlign(s.End),
		)
	})
}

func (a *App) renderTrackCard(tr bilibili.Track, getList func() []bilibili.Track, idx int, ts *trackPlaybackSelector) {
	isCurrent := func() bool { return ts.isCurrent(tr) }
	isPlaying := func() bool { return ts.isPlaying(tr) }

	cardAttrs := []s.Attr{
		s.Width(s.Fill),
		s.MinWidth(0),
		s.Padding(10),
		s.Gap(8),
		s.Cursor(s.CursorPointer),
		deskCard14,
		s.Dynamic(func() s.Attr {
			if isCurrent() {
				return trackCardActiveBorderStyle
			}
			return trackCardIdleBorderStyle
		}),
	}
	if !a.isHeadless {
		cardAttrs = append(cardAttrs, s.Pressed(s.Scale(0.98)), ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 130 * time.Millisecond}}))
	}

	card := ui.Column().Key(fmt.Sprintf("card-%d-%s", idx, tr.Key())).Group().Style(cardAttrs...)
	card.Children(func() {
		ui.Box().Key(fmt.Sprintf("card-cov-%d-%s", idx, tr.Key())).Style(
			s.Width(s.Fill),
			s.Height(124),
			s.Radius(10),
			s.Overflow(s.Clip),
			s.Background(tokSurfaceRaised),
		).Children(func() {
			a.renderFixedCover(
				tr.CoverURL,
				26,
				func() s.Color { return tokTextMuted },
				nil,
			)
			// 右下角纯时长角标（无时长字段的新歌条目自动隐藏，避免展示 00:00）
			if tr.Duration > 0 {
				ui.Box().Style(
					s.Position(s.Absolute),
					s.Right(6),
					s.Bottom(6),
					s.Padding(2, 6),
					s.Radius(5),
					s.Background(s.Hex("#000000").Alpha(0.70)),
				).PassThrough(true).Children(func() {
					ui.Text(formatSeconds(tr.Duration)).Style(
						s.FontSize(10),
						s.FontFeatures("tnum"),
						s.TextColor(colorWhite),
						s.NoWrap(true),
						s.TextBoxTrim(s.TrimBoth),
						s.TextBoxEdge(s.EdgeCap, s.EdgeAlphabetic),
					)
				})
			}
			// 悬停或正在播放时浮现轻盈圆角播放指示钮
			ui.Box().Style(s.Width(32), s.Height(32),
				s.Position(s.Absolute),
				s.Left(8),
				s.Bottom(8),
				s.Radius(16),
				s.Background(tokAccent),
				s.Shadow(s.BoxShadow{X: 0, Y: 4, Blur: 12, Spread: 0, Color: s.RGBA(0, 0, 0, 0.34)}),
				s.Align(s.Center),
				s.Justify(s.Center),
				s.Dynamic(func() s.Attr {
					if isCurrent() {
						return s.Of(s.Opacity(1), s.Scale(1))
					}
					return s.Of(
						s.Opacity(0),
						s.Scale(0.82),
						s.GroupHover(s.Opacity(1), s.Scale(1)),
					)
				}),
				ui.Animate(&ui.Transition{Animation: ui.Snappy}),
			).PassThrough(true).Children(func() {
				ui.Icon(func() *ui.SVG {
					if isPlaying() {
						return iconPause
					}
					return iconPlay
				}).Style(s.Width(14), s.Height(14), s.TextColor(colorWhite))
			})
		})

		ui.Text(func() string { return a.trackTitle(tr) }).Tooltip(func() string { return a.trackTooltip(tr) }).Style(
			s.FontSize(13),
			s.FontWeight(600),
			s.TextColor(func() s.Color {
				if isCurrent() {
					return tokAccent
				}
				return tokText
			}),
			s.MaxLines(2),
			s.Height(36),
		)
		// 统一底栏高度，保证含多 P 徽标与普通单曲卡片高度完全齐平
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(6)).Children(func() {
			ui.Text(func() string { return a.trackArtist(tr) }).Style(
				s.FontSize(11.5),
				s.TextColor(tokTextMuted),
				s.SingleLine(true),
				s.Grow(1),
			)
			if tr.TotalPages > 1 {
				b := ui.ButtonBase().Key(fmt.Sprintf("card-p-%d-%s", idx, tr.Key())).Style(
					trackMultiPStyle,
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
				).FocusRing(false).Label("查看全部视频分 P").Tooltip("查看全部视频分 P")
				b.Children(func() {
					ui.Textf("%dP", tr.TotalPages).Style(
						s.FontSize(11),
						s.FontWeight(700),
						s.LetterSpacing(0.3),
						s.NoWrap(true),
						s.TextBoxTrim(s.TrimBoth),
						s.TextBoxEdge(s.EdgeCap, s.EdgeAlphabetic),
					)
				})
				b.OnClick(func() {
					a.OpenVideoDetail(tr.BVID)
				})
			}
		})
	})
	card.OnClick(func() {
		list := getList()
		if idx < len(list) {
			a.player.PlayQueue(list, idx)
		}
	})
	card.ContextMenu(func(m *ui.Menu) {
		a.buildTrackContextMenu(m, tr, trackMenuOptions{
			onPlay: func() {
				list := getList()
				if idx < len(list) {
					a.player.PlayQueue(list, idx)
				}
			},
			queueIndex: -1,
		})
	})
}

func (a *App) renderSearchPage() {
	c := ui.Current()
	ui.Text("搜索").Style(pageHeadingStyle)

	ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
		sf := ui.SearchField(a.searchInput).
			Placeholder("搜歌名、歌手、歌单、现场 Live，或粘贴 BV 号…").
			OnSubmit(func() {
				a.RunSearch(a.searchInput.Peek())
			})
		sf.Key("main-search").Style(s.Grow(1))
		ui.PrimaryButton("搜索").Key("main-search-go").OnClick(func() {
			a.RunSearch(a.searchInput.Peek())
		})
	})

	// 单曲 / 歌单检索维度切换栏 + 结果概览
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
		deskSpringSegmented("search-mode", searchModeLabels, func() int {
			return int(a.searchMode.Get())
		}, a.palette, false, func(idx int) {
			a.SelectSearchMode(SearchMode(idx))
		}).Style(s.Width(176))

		ui.Text(func() string {
			a.searchVer.Get()
			mode := a.searchMode.Get()
			a.dataMu.RLock()
			defer a.dataMu.RUnlock()
			if mode == SearchModePlaylists {
				if a.searchPlaylistLoading {
					return "正在筛选 B 站真实多 P 歌单…"
				}
				if a.searchPlaylistLoaded && len(a.searchPlaylists) > 0 {
					return fmt.Sprintf("找到 %d 个多 P 歌单 · 点卡片看全部曲目或直接连播", len(a.searchPlaylists))
				}
				return "仅筛选 B 站真实多 P 歌单（≥ 3P）"
			}
			if !a.searchLoading && len(a.searchResults) > 0 {
				return fmt.Sprintf("共 %d 条结果", len(a.searchResults))
			}
			return ""
		}).Style(s.FontSize(12), s.TextColor(tokTextMuted), s.SingleLine(true))
	})

	// 本地最近搜索历史（仅在搜索历史列表或深浅色变化时重建，避免收藏/播放历史写入误触发重绘）
	type searchHistKey struct {
		items []string
		dark  bool
	}
	ui.DynamicOnFunc(func() searchHistKey {
		a.libraryVer.Get()
		return searchHistKey{
			items: a.store.SearchHistory(),
			dark:  a.darkMode.Get(),
		}
	}, func(hk searchHistKey) {
		if len(hk.items) == 0 {
			return
		}
		pal := paletteFor(hk.dark)
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
				ui.Text("最近搜索").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.TextMuted))
				clr := ui.ButtonBase().Key("desk-shist-clear").FocusRing(false).Label("清空搜索历史").Style(
					s.Height(24),
					s.Padding(0, 8),
					s.Radius(6),
					s.HitSlop(4),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.Hover(s.Background(pal.Hover)),
				)
				clr.Children(func() {
					ui.Text("清空").Style(s.FontSize(12), s.TextColor(pal.TextMuted), s.NoWrap(true))
				})
				clr.OnClick(func() {
					_ = a.store.ClearSearchHistory()
					bumpSig(a.libraryVer)
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
				for i, kw := range hk.items {
					i, kw := i, kw
					deskChip(kw, false, pal).Key(fmt.Sprintf("shist-%d", i)).OnClick(func() {
						a.RunSearch(kw)
					})
				}
			})
		})
	}, func(x, y searchHistKey) bool {
		return x.dark == y.dark && slices.Equal(x.items, y.items)
	})

	cols := ui.NewMemo(func() int {
		w := c.Size().Get().Width
		switch {
		case w > 0 && w < 1050:
			return 3
		case w >= 1480:
			return 5
		default:
			return 4
		}
	})

	searchPlaylistItems := ui.NewMemoFunc(func() []bilibili.PlaylistItem {
		a.searchVer.Get()
		if a.searchMode.Get() != SearchModePlaylists {
			return nil
		}
		a.dataMu.RLock()
		res := append([]bilibili.PlaylistItem(nil), a.searchPlaylists...)
		a.dataMu.RUnlock()
		return res
	}, slices.Equal)

	searchStatus := ui.NewMemo(func() string {
		a.searchVer.Get()
		mode := a.searchMode.Get()
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		if mode == SearchModePlaylists {
			if a.searchPlaylistLoading {
				return "loading_playlists"
			}
			if a.searchPlaylistErr != "" {
				return "err_playlists:" + a.searchPlaylistErr
			}
			if a.searchPlaylistLoaded && len(a.searchPlaylists) == 0 {
				return "empty_playlists_searched:" + a.searchPlaylistQuery
			}
			if len(a.searchPlaylists) == 0 {
				return "empty_playlists"
			}
			return "ready_playlists"
		}
		if a.searchLoading {
			return "loading"
		}
		if a.searchErr != "" {
			return "err:" + a.searchErr
		}
		if a.searchTracksLoaded && len(a.searchResults) == 0 {
			return "empty_searched:" + a.searchTracksQuery
		}
		if len(a.searchResults) == 0 {
			return "empty"
		}
		return "ready"
	})

	ui.DynamicOn(searchStatus.Get, func(st string) {
		switch {
		case st == "loading":
			loadingNotice("正在搜索 B 站曲库…", tokTextMuted, tokAccent)
		case st == "loading_playlists":
			loadingNotice("正在筛选 B 站多 P 歌单…", tokTextMuted, tokAccent)
		case strings.HasPrefix(st, "err_playlists:"):
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0), s.Gap(10), s.Align(s.Start)).Children(func() {
				ui.Text(strings.TrimPrefix(st, "err_playlists:")).Style(s.FontSize(14), s.TextColor(tokDanger))
				ui.PrimaryButton("重新搜索").Key("search-pl-retry").OnClick(func() {
					a.RunSearch(a.searchInput.Peek())
				})
			})
		case strings.HasPrefix(st, "err:"):
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0), s.Gap(10), s.Align(s.Start)).Children(func() {
				ui.Text(strings.TrimPrefix(st, "err:")).Style(s.FontSize(14), s.TextColor(tokDanger))
				ui.Button("重新搜索").Key("search-tr-retry").OnClick(func() {
					a.RunSearch(a.searchInput.Peek())
				})
			})
		case st == "empty_playlists":
			ui.Text("输入歌手、曲风或场景，单独筛选 B 站多 P 歌单（如“王力宏”“粤语”“学习”）").Style(s.FontSize(14), s.TextColor(tokTextMuted))
		case strings.HasPrefix(st, "empty_playlists_searched:"):
			kw := strings.TrimPrefix(st, "empty_playlists_searched:")
			ui.Column().Style(s.Width(s.Fill), s.Padding(44, 24), s.Align(s.Center), s.Gap(12), deskCard16).Children(func() {
				ui.Icon(iconPlaylist).Style(s.Width(32), s.Height(32), s.TextColor(tokTextMuted))
				ui.Textf("未找到与「%s」相关的多 P 歌单", kw).Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText))
				ui.Text("试试更简短的歌手名或风格词，或切到「单曲」查看全部视频").Style(s.FontSize(13), s.TextColor(tokTextMuted))
				ui.PrimaryButton("切到单曲搜索").Key("search-pl-goto-tracks").OnClick(func() {
					a.SelectSearchMode(SearchModeTracks)
				})
			})
		case st == "ready_playlists":
			ui.Box().Style(
				s.Width(s.Fill),
				s.Dynamic(func() s.Attr {
					return s.Columns(s.Repeat(cols.Get(), s.Fr(1)))
				}),
				s.Gap(16),
			).Children(func() {
				ui.For(searchPlaylistItems.Get, func(it bilibili.PlaylistItem) string {
					return it.BVID
				}, func(it bilibili.PlaylistItem) {
					a.renderPlaylistCard(it)
				})
			})
			ui.Dynamic(func() {
				a.searchVer.Get()
				a.dataMu.RLock()
				hasMore := a.searchPlaylistHasMore
				loadingMore := a.searchPlaylistLoadingMore
				page := a.searchPlaylistPage
				a.dataMu.RUnlock()
				if hasMore {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(10, 0, 4, 0)).Children(func() {
						lbl := "加载更多歌单"
						if loadingMore {
							lbl = "正在筛选更多歌单…"
						}
						btn := ui.Button(lbl).Key("search-pl-more").OnClick(func() {
							a.LoadMoreSearch()
						})
						if loadingMore {
							btn.Disabled(true)
						}
					})
				} else if page > 1 {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(10, 0, 4, 0)).Children(func() {
						ui.Text("已加载全部相关歌单").Style(s.FontSize(12), s.TextColor(tokTextMuted))
					})
				}
			})
		case strings.HasPrefix(st, "empty_searched:"):
			kw := strings.TrimPrefix(st, "empty_searched:")
			ui.Textf("未找到与「%s」相关的视频，换个关键词试试", kw).Style(s.FontSize(14), s.TextColor(tokTextMuted))
		case st == "empty":
			ui.Text("输入歌名、歌手或 B 站视频链接开始搜索").Style(s.FontSize(14), s.TextColor(tokTextMuted))
		default:
			a.renderTrackList(indexedTracksMemo(func() []bilibili.Track {
				a.searchVer.Get()
				a.dataMu.RLock()
				res := append([]bilibili.Track(nil), a.searchResults...)
				a.dataMu.RUnlock()
				return res
			}), "")
			ui.Dynamic(func() {
				a.searchVer.Get()
				a.dataMu.RLock()
				hasMore := a.searchHasMore
				loadingMore := a.searchLoadingMore
				page := a.searchPage
				a.dataMu.RUnlock()
				if hasMore {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(10, 0, 4, 0)).Children(func() {
						lbl := "加载更多"
						if loadingMore {
							lbl = "正在加载…"
						}
						btn := ui.Button(lbl).Key("search-tr-more").OnClick(func() {
							a.LoadMoreSearch()
						})
						if loadingMore {
							btn.Disabled(true)
						}
					})
				} else if page > 1 {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(10, 0, 4, 0)).Children(func() {
						ui.Text("已显示全部结果").Style(s.FontSize(12), s.TextColor(tokTextMuted))
					})
				}
			})
		}
	})
}

func (a *App) renderDownloadsPage() {
	type pinnedRow struct {
		Index   int
		Track   bilibili.Track
		Quality string
		Size    int64
	}
	pinnedItems := ui.NewMemoFunc(func() []pinnedRow {
		a.cacheVer.Get()
		if a.cacheMgr == nil {
			return nil
		}
		raw := a.cacheMgr.ListPinned()
		out := make([]pinnedRow, len(raw))
		for i, it := range raw {
			out[i] = pinnedRow{
				Index:   i,
				Track:   it.Track,
				Quality: it.QualityLabel,
				Size:    it.SizeBytes,
			}
		}
		return out
	}, slices.Equal)
	hasItems := ui.NewMemo(func() bool { return len(pinnedItems.Get()) > 0 })
	ts := a.newTrackSelector()

	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text("离线下载").Style(pageHeadingStyle)
			ui.Text(func() string {
				items := pinnedItems.Get()
				var totalBytes int64
				for _, it := range items {
					totalBytes += it.Size
				}
				return fmt.Sprintf("共 %d 首 · 占用 %s · 永久保留不被自动清理", len(items), formatBytes(totalBytes))
			}).Style(pageSubheadingStyle)
		})
		ui.Show(hasItems.Get, func() {
			ui.PrimaryButton("播放全部").Key("dl-play-all").OnClick(func() {
				items := pinnedItems.Peek()
				tracks := make([]bilibili.Track, len(items))
				for i, it := range items {
					tracks[i] = it.Track
				}
				if len(tracks) > 0 {
					a.player.PlayQueue(tracks, 0)
				}
			})
		})
	})

	ui.Show(func() bool { return !hasItems.Get() }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(36), s.Align(s.Center), s.Gap(10), deskCard16).Children(func() {
			ui.Icon(iconDownload).Style(s.Width(32), s.Height(32), s.TextColor(tokTextMuted))
			ui.Text("还没有离线下载的歌曲").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText))
			ui.Text("在任意歌曲列表或全屏播放页点击下载图标，即可把完整音频保存到本地随时离线播放").Style(s.FontSize(13), s.TextColor(tokTextMuted))
		})
	})

	ui.Show(hasItems.Get, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
			ui.For(pinnedItems.Get, func(it pinnedRow) string {
				return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
			}, func(it pinnedRow) {
				i := it.Index
				tr := it.Track
				isCurrent := func() bool { return ts.isCurrent(tr) }
				isPlaying := func() bool { return ts.isPlaying(tr) }

				row := ui.Row().Key(fmt.Sprintf("dl-%d-%s", i, tr.Key())).Style(
					trackRowBaseStyle,
					s.Dynamic(func() s.Attr {
						if isCurrent() {
							return trackRowActiveStyle
						}
						return trackRowIdleStyle
					}),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}}),
				)
				row.Children(func() {
					a.renderTrackIndexCell(i, isCurrent, isPlaying)

					ui.Box().Key(fmt.Sprintf("dl-cov-%d-%s", i, tr.Key())).Style(trackCoverBoxStyle).Children(func() {
						a.renderFixedCover(
							tr.CoverURL,
							13,
							func() s.Color { return tokTextMuted },
							nil,
						)
					})

					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Tooltip(func() string { return a.trackTooltip(tr) }).Children(func() {
						ui.Text(func() string { return a.trackTitle(tr) }).Style(
							s.FontSize(13.5),
							s.FontWeight(600),
							s.TextColor(func() s.Color {
								if isCurrent() {
									return tokAccent
								}
								return tokText
							}),
							s.SingleLine(true),
						)
						ui.Text(func() string { return a.trackSubtitle(tr) }).Style(trackSubStyle)
					})

					if it.Quality != "" {
						ui.Box().Style(s.Padding(2, 7), s.Radius(5), s.Background(tokBadgeBg)).Children(func() {
							ui.Text(it.Quality).Style(s.FontSize(10.5), s.FontWeight(600), s.TextColor(tokTextSecondary), s.NoWrap(true))
						})
					}
					ui.Text(formatBytes(it.Size)).Style(s.FontSize(11.5), s.FontFeatures("tnum"), s.TextColor(tokTextMuted), s.Width(68), s.NoWrap(true), s.TextAlign(s.End))
					ui.Text(formatSeconds(tr.Duration)).Style(trackDurStyle)

					iconButtonMuted(iconNextAdd, 14, "下一首播放").Key(fmt.Sprintf("dl-next-%d", i)).OnClick(func() {
						a.player.EnqueueNext(tr)
						a.showToast("已加入下一首播放")
					})
					iconButtonMuted(iconPlus, 14, "添加到歌单").Key(fmt.Sprintf("dl-add-%d", i)).OnClick(func() {
						a.openAddToPlaylistModal(tr)
					})
					iconButtonMuted(iconTrash, 14, "删除离线文件").Key(fmt.Sprintf("dl-del-%d", i)).OnClick(func() {
						if a.cacheMgr != nil {
							_ = a.cacheMgr.DeletePinned(tr.Key())
						}
						bumpSig(a.cacheVer)
						a.showToast("已删除离线文件")
					})
				})
				row.OnClick(func() {
					items := pinnedItems.Peek()
					tracks := make([]bilibili.Track, len(items))
					for idx, item := range items {
						tracks[idx] = item.Track
					}
					if i < len(tracks) {
						a.player.PlayQueue(tracks, i)
					}
				})
				row.ContextMenu(func(m *ui.Menu) {
					a.buildTrackContextMenu(m, tr, trackMenuOptions{
						onPlay: func() {
							items := pinnedItems.Peek()
							tracks := make([]bilibili.Track, len(items))
							for idx, item := range items {
								tracks[idx] = item.Track
							}
							if i < len(tracks) {
								a.player.PlayQueue(tracks, i)
							}
						},
						queueIndex:  -1,
						inDownloads: true,
					})
				})
			})
		})
	})
}

func (a *App) renderTrackCollectionPage(getTitle, getSubtitle func() string, getTracks func() []bilibili.Track, playlistID string, deletePlConfirm *desktopDeletePlState) {
	items := indexedTracksMemo(getTracks)
	hasTracks := ui.NewMemo(func() bool { return len(items.Get()) > 0 })

	ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
			ui.Text(getTitle).Style(pageHeadingStyle)
			ui.Text(getSubtitle).Style(pageSubheadingStyle)
		})
		ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Show(hasTracks.Get, func() {
				ui.PrimaryButton("播放全部").Key("col-play-all-" + playlistID).OnClick(func() {
					tracks := extractTracks(items.Peek())
					if len(tracks) > 0 {
						a.player.PlayQueue(tracks, 0)
					}
				})
			})
			if playlistID != "" {
				ui.Button("").Key("rename-pl-" + playlistID).Label("重命名").Children(func() {
					ui.Icon(iconEdit).Style(s.Width(14), s.Height(14))
					ui.Text("重命名").Style(s.SingleLine(true))
				}).OnClick(func() {
					if pl, ok := a.playlistByID(playlistID); ok {
						a.openRenamePlaylist(pl)
					}
				})
				delBtn := ui.ButtonBase().Key("del-pl-" + playlistID).Role(ui.RoleButton).Label("删除歌单").FocusRing(false).Style(
					s.Height(32),
					s.Padding(0, 12),
					s.Radius(9),
					s.Margin(0, 0, 0, 6),
					s.Align(s.Center),
					s.Justify(s.Center),
					s.Cursor(s.CursorPointer),
					s.Background(s.Transparent),
					s.BorderWidth(1),
					s.BorderColor(tokBorder),
					s.TextColor(tokDanger),
					s.Hover(s.Background(tokHover), s.BorderColor(tokDanger)),
				)
				delBtn.Children(func() {
					ui.Text("删除歌单").Style(s.FontSize(13), s.FontWeight(500), s.NoWrap(true))
				})
				delBtn.OnClick(func() {
					if deletePlConfirm != nil {
						deletePlConfirm.id.Set(playlistID)
						deletePlConfirm.open.Set(true)
						return
					}
					_ = a.store.DeletePlaylist(playlistID)
					bumpSig(a.libraryVer)
					a.page.Set(PageDiscover)
					a.showToast("已删除歌单")
				})
			}
		})
	})

	ui.Show(func() bool { return !hasTracks.Get() }, func() {
		ui.Text("列表里还没有歌曲").Style(s.FontSize(14), s.TextColor(func() s.Color { return a.palette().TextMuted }))
	})
	ui.Show(hasTracks.Get, func() {
		a.renderTrackList(items, playlistID)
	})
}

func (a *App) renderLocalPlaylistPage(deletePlConfirm *desktopDeletePlState) {
	selID := a.selectedPlaylist.Peek()
	exists := ui.NewMemo(func() bool {
		a.libraryVer.Get()
		id := a.selectedPlaylist.Get()
		_, ok := a.playlistByID(id)
		return ok
	})
	ui.Show(func() bool { return !exists.Get() }, func() {
		ui.Text("歌单不存在或已被删除").Style(s.FontSize(14), s.TextColor(func() s.Color { return a.palette().TextMuted }))
	})
	ui.Show(exists.Get, func() {
		a.renderTrackCollectionPage(
			func() string {
				a.libraryVer.Get()
				if pl, ok := a.playlistByID(a.selectedPlaylist.Get()); ok {
					return pl.Name
				}
				return ""
			},
			func() string {
				a.libraryVer.Get()
				if pl, ok := a.playlistByID(a.selectedPlaylist.Get()); ok {
					return fmt.Sprintf("本地自建歌单 · 共 %d 首", len(pl.Tracks))
				}
				return ""
			},
			func() []bilibili.Track {
				a.libraryVer.Get()
				if pl, ok := a.playlistByID(a.selectedPlaylist.Get()); ok {
					return pl.Tracks
				}
				return nil
			},
			selID,
			deletePlConfirm,
		)
	})
}

func (a *App) renderBiliFoldersPage() {
	ui.Dynamic(func() {
		a.accountVer.Get()
		pal := a.palette()
		a.dataMu.RLock()
		user := a.user
		folders := append([]bilibili.Folder(nil), a.biliFolders...)
		collected := append([]bilibili.Folder(nil), a.biliCollected...)
		tab := a.biliFolderTab
		activeID := a.activeFolderID
		activeName := a.activeFolderName
		activeList := append([]bilibili.Track(nil), a.activeFolderList...)
		activeMore := a.activeFolderMore
		activeLoad := a.activeFolderLoad
		toView := append([]bilibili.Track(nil), a.toViewTracks...)
		a.dataMu.RUnlock()

		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
			ui.Text("B 站收藏与合集").Style(s.FontSize(26), s.FontWeight(800), s.LetterSpacing(-0.3), s.TextColor(pal.Text))
			if user != nil {
				iconButton(iconRefresh, 16, pal.TextSecondary, "刷新账号内容").Key("bf-refresh").OnClick(func() {
					go a.RefreshAccount()
				})
			}
		})

		if user == nil {
			ui.Column().Style(s.Width(s.Fill), s.Padding(32), s.Align(s.Center), s.Gap(12), deskCard16).Children(func() {
				ui.Text("尚未登录 B 站账号").Style(s.FontSize(18), s.FontWeight(s.Bold), s.TextColor(pal.Text))
				ui.Text("扫码登录后即可同步你的个人收藏夹、订阅合集和稍后再看，并解锁大会员高音质").Style(s.FontSize(13), s.TextColor(pal.TextMuted))
				ui.PrimaryButton("扫码登录").Key("bili-page-login").OnClick(func() {
					a.OpenLoginModal()
				})
			})
			return
		}

		tabs := []string{
			fmt.Sprintf("我的收藏夹 (%d)", len(folders)),
			fmt.Sprintf("订阅与合集 (%d)", len(collected)),
			fmt.Sprintf("稍后再看 (%d)", len(toView)),
		}
		deskSpringSegmented("bf-tab", tabs, func() int {
			a.accountVer.Get()
			a.dataMu.RLock()
			t := a.biliFolderTab
			a.dataMu.RUnlock()
			return t
		}, a.palette, false, func(target int) {
			a.dataMu.Lock()
			a.biliFolderTab = target
			a.dataMu.Unlock()
			bumpSig(a.accountVer)
			if target == 0 || target == 1 {
				cand := folders
				if target == 1 {
					cand = collected
				}
				found := false
				for _, f := range cand {
					if f.ID == activeID {
						found = true
						break
					}
				}
				if !found && len(cand) > 0 {
					a.LoadBiliFolder(cand[0].ID, cand[0].Title, cand[0].IsSeason, true)
				}
			}
		}).Style(s.Width(s.Fill), s.MaxWidth(440))

		if tab == 2 {
			toViewSub := fmt.Sprintf("共 %d 条视频", len(toView))
			a.renderTrackCollectionPage(
				func() string { return "稍后再看" },
				func() string { return toViewSub },
				func() []bilibili.Track { return toView },
				"",
				nil,
			)
			return
		}

		listFolders := folders
		if tab == 1 {
			listFolders = collected
		}

		// 收藏夹/合集轻盈圆角胶囊栏
		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(8)).Children(func() {
			for _, f := range listFolders {
				f := f
				lbl := fmt.Sprintf("%s (%d)", f.Title, f.MediaCount)
				deskChip(lbl, f.ID == activeID, pal).Key(fmt.Sprintf("bf-fld-%d", f.ID)).OnClick(func() {
					a.LoadBiliFolder(f.ID, f.Title, f.IsSeason, true)
				})
			}
		})

		if activeName != "" {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
				ui.Textf("%s（已加载 %d 首）", activeName, len(activeList)).Style(s.FontSize(17), s.FontWeight(s.Bold), s.TextColor(pal.Text), s.SingleLine(true), s.Grow(1))
				ui.Row().Style(s.Gap(8)).Children(func() {
					if len(activeList) > 0 {
						ui.PrimaryButton("播放全部").Key("fld-play-all").OnClick(func() {
							a.player.PlayQueue(activeList, 0)
						})
						ui.Button("导入为本地歌单").Key("fld-import").OnClick(func() {
							pl, err := a.store.CreatePlaylist(activeName, activeList)
							if err == nil {
								bumpSig(a.libraryVer)
								a.showToast(fmt.Sprintf("已导入为本地歌单：%s（%d 首）", pl.Name, len(pl.Tracks)))
							}
						})
					}
				})
			})
		}

		if activeLoad && len(activeList) == 0 {
			loadingNotice("正在加载曲目列表…", tokTextMuted, tokAccent)
			return
		}
		a.renderTrackList(indexedTracksMemo(func() []bilibili.Track { return activeList }), "")

		if activeMore {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8, 0, 0, 0)).Children(func() {
				lbl := "加载下一页"
				if activeLoad {
					lbl = "正在加载…"
				}
				ui.Button(lbl).Key("fld-more").OnClick(func() {
					a.LoadBiliFolder(activeID, activeName, false, false)
				})
			})
		}
	})
}

func (a *App) renderVideoDetailPage() {
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Button("← 返回").Key("det-back").OnClick(func() {
			if a.prevPage != "" && a.prevPage != PageVideoDetail {
				a.page.Set(a.prevPage)
			} else {
				a.page.Set(PageDiscover)
			}
		})
	})

	ui.Dynamic(func() {
		a.detailVer.Get()
		pal := a.palette()
		a.dataMu.RLock()
		d := a.detail
		loading := a.detailLoading
		errMsg := a.detailErr
		a.dataMu.RUnlock()

		if loading {
			loadingNotice("正在解析视频分 P 与合集信息…", tokTextMuted, tokAccent)
			return
		}
		if errMsg != "" || d == nil {
			ui.Text(errMsg).Style(s.FontSize(14), s.TextColor(pal.Danger))
			return
		}

		tracks := d.ToTracks()

		ui.Row().Style(s.Width(s.Fill), s.Padding(18), s.Gap(18), s.Align(s.Center), deskCard16).Children(func() {
			ui.Box().Key("det-cov-"+d.BVID).Style(s.Width(180), s.Height(112), s.Radius(10), s.Overflow(s.Clip), s.Background(pal.SurfaceRaised)).Children(func() {
				renderFadeCover(
					func() *ui.Bitmap { return a.coverBitmap(d.CoverURL) },
					28,
					func() s.Color { return a.palette().TextMuted },
				)
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(8)).Children(func() {
				ui.Text(d.Title).Style(s.FontSize(20), s.FontWeight(s.Bold), s.TextColor(pal.Text), s.MaxLines(2)).Selectable()
				ui.Textf("UP 主：%s · 共 %d 个分 P · %s", d.Artist, len(tracks), d.BVID).Style(s.FontSize(13), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted)).Selectable()
				ui.Row().Style(s.Gap(10), s.Wrap(true)).Children(func() {
					ui.PrimaryButton("播放全部").Key("det-play-all").OnClick(func() {
						a.player.PlayQueue(tracks, 0)
					})
					ui.Button("直接看原视频").Key("det-play-mv").OnClick(func() {
						a.player.PlayQueue(tracks, 0)
						a.setVideoModeWithWindow(player.VideoTheater)
					})
					ui.Button("存为本地歌单").Key("det-save-pl").OnClick(func() {
						pl, err := a.store.CreatePlaylist(d.Title, tracks)
						if err == nil {
							bumpSig(a.libraryVer)
							a.showToast("已保存为本地歌单：" + pl.Name)
						}
					})
				})
			})
		})

		ui.Textf("分 P 曲目列表 (%d)", len(tracks)).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(pal.Text))
		a.renderTrackList(indexedTracksMemo(func() []bilibili.Track { return tracks }), "")

		if d.Season != nil && len(d.Season.Episodes) > 0 {
			ui.Textf("所属合集：%s (%d)", d.Season.Title, len(d.Season.Episodes)).Style(s.FontSize(16), s.FontWeight(s.Bold), s.TextColor(pal.Text))
			seasonTracks := make([]bilibili.Track, 0, len(d.Season.Episodes))
			for _, ep := range d.Season.Episodes {
				seasonTracks = append(seasonTracks, bilibili.Track{
					BVID:       ep.BVID,
					AID:        ep.AID,
					CID:        ep.CID,
					Title:      ep.Title,
					Artist:     d.Artist,
					ArtistMID:  d.ArtistMID,
					CoverURL:   ep.CoverURL,
					Duration:   ep.Duration,
					Page:       1,
					TotalPages: 1,
					Source:     d.Season.Title,
				})
			}
			a.renderTrackList(indexedTracksMemo(func() []bilibili.Track { return seasonTracks }), "")
		}
	})
}

func (a *App) renderTrackList(items *ui.Memo[[]indexedTrack], localPlaylistID string) {
	ts := a.newTrackSelector()
	showMultiPBadge := a.page.Peek() != PageVideoDetail

	ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
		ui.For(items.Get, func(it indexedTrack) string {
			return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
		}, func(it indexedTrack) {
			i := it.Index
			tr := it.Track
			isCurrent := func() bool { return ts.isCurrent(tr) }
			isPlaying := func() bool { return ts.isPlaying(tr) }

			row := ui.Row().Key(fmt.Sprintf("tr-%d-%s", i, tr.Key())).Style(
				trackRowBaseStyle,
				s.Dynamic(func() s.Attr {
					if isCurrent() {
						return trackRowActiveStyle
					}
					return trackRowIdleStyle
				}),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}}),
			)
			row.Children(func() {
				a.renderTrackIndexCell(i, isCurrent, isPlaying)

				ui.Box().Key(fmt.Sprintf("tr-cov-%d-%s", i, tr.Key())).Style(trackCoverBoxStyle).Children(func() {
					a.renderFixedCover(
						tr.CoverURL,
						13,
						func() s.Color { return tokTextMuted },
						nil,
					)
				})

				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Tooltip(func() string { return a.trackTooltip(tr) }).Children(func() {
					ui.Text(func() string { return a.trackTitle(tr) }).Style(
						s.FontSize(13.5),
						s.FontWeight(600),
						s.TextColor(func() s.Color {
							if isCurrent() {
								return tokAccent
							}
							return tokText
						}),
						s.SingleLine(true),
					)
					ui.Text(func() string { return a.trackSubtitle(tr) }).Style(trackSubStyle)
				})

				// 多 P 徽标置于时长列左侧，保证所有行右侧的时长与操作图标严格垂直对齐；
				// 搜索结果接口不直接带分 P 数，在后台查清前对 ≥10 分钟长视频先显示“分P”按钮供立即展开，查清后原位更新文字为精确如“100P”或隐藏单 P（不重建整行，避免打断点击）。
				if showMultiPBadge {
					hasMultiP := ui.NewMemo(func() bool {
						p := a.trackTotalPages(tr)
						return p > 1 || (p == 0 && tr.Duration >= 10*60)
					})
					ui.Show(hasMultiP.Get, func() {
						b := ui.ButtonBase().Key(fmt.Sprintf("tr-p-%d-%s", i, tr.Key())).Style(
							trackMultiPStyle,
							ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
						).FocusRing(false).Label("展开视频分 P").Tooltip("展开视频分 P")
						b.Children(func() {
							ui.Text(func() string {
								if p := a.trackTotalPages(tr); p > 1 {
									return fmt.Sprintf("%dP", p)
								}
								return "分P"
							}).Style(s.FontSize(11), s.FontWeight(700), s.LetterSpacing(0.3), s.NoWrap(true))
						})
						b.OnClick(func() {
							a.OpenVideoDetail(tr.BVID)
						})
					})
				}

				ui.Text(formatSeconds(tr.Duration)).Style(trackDurStyle)

				dlState := ui.NewMemo(func() dlBadgeState {
					a.cacheVer.Get()
					if pct, busy := a.downloadPct(tr.Key()); busy {
						return dlBadgeState{Busy: true, Pct: pct}
					}
					return dlBadgeState{Pinned: a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key())}
				})
				ui.DynamicOn(dlState.Get, func(st dlBadgeState) {
					if st.Busy {
						ui.Box().Style(s.Padding(2, 7), s.Radius(5), s.Background(tokAccentSoft)).Children(func() {
							ui.Textf("%d%%", st.Pct).Style(s.FontSize(10.5), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(tokAccent), s.NoWrap(true))
						})
					} else if st.Pinned {
						iconButtonAccent(iconCheck, 14, "已离线下载").Key(fmt.Sprintf("tr-dl-ok-%d", i)).OnClick(func() {
							a.showToast("已离线下载，可在左侧离线下载页管理")
						})
					} else {
						iconButtonMuted(iconDownload, 14, "离线下载").Key(fmt.Sprintf("tr-dl-%d", i)).OnClick(func() {
							a.DownloadTrack(tr)
						})
					}
				})

				iconButtonMuted(iconNextAdd, 14, "下一首播放").Key(fmt.Sprintf("tr-next-%d", i)).OnClick(func() {
					a.player.EnqueueNext(tr)
					a.showToast("已加入下一首播放")
				})
				iconButtonMuted(iconPlus, 14, "添加到歌单").Key(fmt.Sprintf("tr-add-%d", i)).OnClick(func() {
					a.openAddToPlaylistModal(tr)
				})
				if localPlaylistID != "" {
					iconButtonMuted(iconTrash, 14, "从歌单移除").Key(fmt.Sprintf("tr-rm-%d", i)).OnClick(func() {
						_ = a.store.RemoveTrackFromPlaylist(localPlaylistID, tr.Key())
						bumpSig(a.libraryVer)
					})
				}
			})
			row.OnClick(func() {
				tracks := extractTracks(items.Peek())
				if i < len(tracks) {
					a.player.PlayQueue(tracks, i)
				}
			})
			row.ContextMenu(func(m *ui.Menu) {
				a.buildTrackContextMenu(m, tr, trackMenuOptions{
					onPlay: func() {
						tracks := extractTracks(items.Peek())
						if i < len(tracks) {
							a.player.PlayQueue(tracks, i)
						}
					},
					localPlaylistID: localPlaylistID,
					queueIndex:      -1,
					hideDetailNav:   !showMultiPBadge,
				})
			})
		})
	})
}

func (a *App) renderSettingsPage() {
	c := ui.Current()
	deskEnabledSig := ui.NewSignal(a.deskCfg.Peek().Enabled)
	deskLockedSig := ui.NewSignal(a.deskCfg.Peek().Locked)
	ui.Watch(a.deskCfg.Get, func(cfg, _ library.DeskSettings) {
		if deskEnabledSig.Peek() != cfg.Enabled {
			deskEnabledSig.Set(cfg.Enabled)
		}
		if deskLockedSig.Peek() != cfg.Locked {
			deskLockedSig.Set(cfg.Locked)
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.MaxWidth(840), s.Gap(28)).Children(func() {
			ui.Text("外观与设置").Style(
				s.FontSize(26),
				s.FontWeight(800),
				s.LetterSpacing(-0.3),
				s.TextColor(func() s.Color { return a.palette().Text }),
			)

			// 1. B 站账号置顶卡（含真实圆形头像与大会员徽标）
			ui.Dynamic(func() {
				a.accountVer.Get()
				pal := a.palette()
				a.dataMu.RLock()
				user := a.user
				a.dataMu.RUnlock()

				ui.Row().Style(s.Width(s.Fill), s.Padding(18, 20), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16), deskCard16).Children(func() {
					ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(14)).Children(func() {
						ui.Box().Key("desk-set-avatar").Style(s.Width(48), s.Height(48),
							s.Radius(24),
							s.Overflow(s.Clip),
							s.NoShrink(true),
							s.Background(pal.SurfaceRaised),
							s.Align(s.Center),
							s.Justify(s.Center),
						).Children(func() {
							if user != nil && user.Avatar != "" {
								renderFadeCover(
									func() *ui.Bitmap { return a.coverBitmap(user.Avatar) },
									20,
									func() s.Color { return a.palette().Accent },
								)
							} else {
								col := pal.TextSecondary
								if user != nil {
									col = pal.Accent
								}
								ui.Icon(iconUser).Style(s.Width(22), s.Height(22), s.TextColor(col))
							}
						})
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
							if user != nil {
								ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
									ui.Text(user.Name).Style(s.FontSize(16), s.FontWeight(700), s.TextColor(pal.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
									if user.VIPLabel != "" {
										ui.Box().Style(s.Padding(2, 7), s.Radius(6), s.Background(pal.AccentSoft), s.NoShrink(true)).Children(func() {
											ui.Text(user.VIPLabel).Style(s.FontSize(10.5), s.FontWeight(700), s.TextColor(pal.Accent), s.NoWrap(true))
										})
									}
								})
							} else {
								ui.Text("游客模式").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(pal.Text))
								ui.Text("可直接搜索和试听；登录后同步收藏夹并解锁大会员高音质").Style(s.FontSize(12.5), s.TextColor(pal.TextSecondary))
							}
						})
					})
					if user != nil {
						ui.Button("退出登录").Key("settings-logout").OnClick(func() {
							a.Logout()
						})
					} else {
						ui.PrimaryButton("扫码登录").Key("settings-login").OnClick(func() {
							a.OpenLoginModal()
						})
					}
				})
			})

			// 2. 外观主题（macOS 系统设置风格三列实时迷你桌面窗口预览卡）
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text("界面主题").Style(
					s.FontSize(12.5),
					s.FontWeight(700),
					s.TextColor(func() s.Color { return a.palette().TextMuted }),
					s.Padding(0, 0, 0, 4),
				)

				renderMiniDesktop := func(dark bool) {
					canvas := s.Hex("#F4F5F8")
					sidebar := s.Hex("#E7E9F0")
					cardBg := s.Hex("#FFFFFF")
					barBg := s.Hex("#FFFFFF")
					lineMain := s.Hex("#18181F").Alpha(0.72)
					lineSub := s.Hex("#4A4D5E").Alpha(0.28)
					accent := s.Hex("#E4435C")
					if dark {
						canvas = s.Hex("#0F1014")
						sidebar = s.Hex("#171820")
						cardBg = s.Hex("#21232E")
						barBg = s.Hex("#161720")
						lineMain = s.RGBA(255, 255, 255, 0.72)
						lineSub = s.RGBA(255, 255, 255, 0.22)
						accent = s.Hex("#F25568")
					}
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(canvas)).Children(func() {
						ui.Row().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
							ui.Column().Style(s.Width(36), s.Height(s.Fill), s.Background(sidebar), s.Padding(8, 6), s.Gap(5)).Children(func() {
								ui.Row().Style(s.Gap(2.5)).Children(func() {
									ui.Box().Style(s.Width(4), s.Height(4), s.Radius(2), s.Background(s.Hex("#FF5F56")))
									ui.Box().Style(s.Width(4), s.Height(4), s.Radius(2), s.Background(s.Hex("#FFBD2E")))
									ui.Box().Style(s.Width(4), s.Height(4), s.Radius(2), s.Background(s.Hex("#27C93F")))
								})
								ui.Box().Style(s.Width(s.Fill), s.Height(4), s.Radius(2), s.Background(accent))
								ui.Box().Style(s.Width(s.Fill), s.Height(3.5), s.Radius(2), s.Background(lineSub))
								ui.Box().Style(s.Width(s.Fill), s.Height(3.5), s.Radius(2), s.Background(lineSub))
							})
							ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.Padding(8, 8), s.Gap(6)).Children(func() {
								ui.Box().Style(s.Width(42), s.Height(4.5), s.Radius(2), s.Background(lineMain))
								ui.Row().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
									for range 3 {
										ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(30), s.Radius(4), s.Background(cardBg))
									}
								})
								ui.Row().Style(s.Width(s.Fill), s.Gap(5)).Children(func() {
									for range 3 {
										ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(25), s.Radius(4), s.Background(cardBg))
									}
								})
							})
						})
						ui.Column().Style(s.Width(s.Fill), s.Height(15), s.Background(barBg), s.Padding(3, 8), s.Justify(s.SpaceBetween)).Children(func() {
							ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween)).Children(func() {
								ui.Box().Style(s.Width(28), s.Height(3), s.Radius(1.5), s.Background(lineMain))
								ui.Box().Style(s.Width(5), s.Height(5), s.Radius(2.5), s.Background(accent))
							})
							ui.Box().Style(s.Width(s.Fill), s.Height(2), s.Radius(1), s.Background(accent.Alpha(0.75)))
						})
					})
				}

				themeOpts := []struct {
					id    string
					title string
					label string
				}{
					{"dark", "深色主题", "深色主题"},
					{"light", "浅色主题", "浅色主题"},
					{"system", "跟随系统", "跟随系统"},
				}
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(18),
					s.Gap(16),
					deskCard16,
				).Children(func() {
					for _, opt := range themeOpts {
						opt := opt
						isAct := func() bool { return a.themePref.Get() == opt.id }
						col := ui.Column().Key("theme-"+opt.id).Group().
							Role(ui.RoleButton).Label(opt.label).Checked(isAct).
							Style(s.Grow(1), s.Basis(0), s.Align(s.Center), s.Gap(9), s.Cursor(s.CursorPointer))
						col.Children(func() {
							ui.Box().Style(
								s.Width(s.Fill),
								s.Height(108),
								s.Radius(10),
								s.Overflow(s.Clip),
								s.Dynamic(func() s.Attr {
									pal := a.palette()
									if isAct() {
										return s.Of(s.BorderWidth(2), s.BorderColor(pal.Accent))
									}
									idleBorder := pal.Border
									if !pal.Dark {
										idleBorder = s.RGBA(15, 23, 42, 0.13)
									}
									return s.Of(
										s.BorderWidth(1),
										s.BorderColor(idleBorder),
										s.GroupHover(s.BorderWidth(1.5), s.BorderColor(pal.TextMuted.Alpha(0.55))),
									)
								}),
							).Children(func() {
								switch opt.id {
								case "dark":
									renderMiniDesktop(true)
								case "light":
									renderMiniDesktop(false)
								default:
									ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
										ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
											renderMiniDesktop(true)
										})
										ui.Box().Style(s.Grow(1), s.Basis(0), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
											renderMiniDesktop(false)
										})
									})
								}
							})
							ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
								ui.Box().Style(s.Width(16), s.Height(16),
									s.Radius(8),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Dynamic(func() s.Attr {
										pal := a.palette()
										if isAct() {
											return s.Background(pal.Accent)
										}
										return s.Of(s.Background(s.Transparent), s.BorderWidth(1.5), s.BorderColor(pal.TextMuted.Alpha(0.45)))
									}),
								).Children(func() {
									ui.Show(isAct, func() {
										ui.Icon(iconCheck).Style(s.Width(10), s.Height(10), s.TextColor(colorWhite))
									})
								})
								ui.Text(opt.title).Style(
									s.FontSize(13),
									s.FontWeight(func() s.Weight {
										if isAct() {
											return 700
										}
										return 500
									}),
									s.TextColor(func() s.Color {
										pal := a.palette()
										if isAct() {
											return pal.Text
										}
										return pal.TextSecondary
									}),
									s.NoWrap(true),
								)
							})
						})
						col.OnClick(func() {
							a.applyThemePref(opt.id)
						})
					}
				})
			})

			// 3. 播放与音质（弹簧滑动音质分段 + 原生拨动开关）
			qualValues := []int{bilibili.AudioQualityAuto, bilibili.AudioQuality192K, bilibili.AudioQuality132K, bilibili.AudioQuality64K}
			qualLabels := []string{"自动最高", "192K 高品质", "132K 标准", "64K 流畅"}
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text("播放与音质").Style(
					s.FontSize(12.5),
					s.FontWeight(700),
					s.TextColor(func() s.Color { return a.palette().TextMuted }),
					s.Padding(0, 0, 0, 4),
				)
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(16, 20),
					s.Gap(14),
					deskCard16,
				).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(2)).Children(func() {
							ui.Text("默认偏好音质").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Text("「自动最高」优先 Hi-Res 无损，播放时可随时单曲切换").Style(
								s.FontSize(12),
								s.TextColor(func() s.Color { return a.palette().TextMuted }),
							)
						})
						deskSpringSegmented("set-qual", qualLabels, func() int {
							a.libraryVer.Get()
							cur := a.store.AudioQualityPref()
							for i, id := range qualValues {
								if id == cur {
									return i
								}
							}
							return 0
						}, a.palette, false, func(i int) {
							a.SetAudioQualityPref(qualValues[i])
						}).Style(s.Width(380))
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text("原视频（MV）叠加歌词").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Text("默认关闭以避免与 MV 内嵌字幕重影（L 键切换）").Style(
								s.FontSize(12),
								s.TextColor(func() s.Color { return a.palette().TextMuted }),
							)
						})
						a.appSwitch(a.mvLyricsVisible, "原视频（MV）叠加歌词", func() {
							a.SetMVLyricsVisible(a.mvLyricsVisible.Peek())
						}).Key("set-mv-lyrics")
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text("收藏单曲防重模式").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Text("收藏或加歌单时检测不同 BV 号的同名歌曲并提醒").Style(
								s.FontSize(12),
								s.TextColor(func() s.Color { return a.palette().TextMuted }),
							)
						})
						a.appSwitch(a.favoriteDedup, "收藏单曲防重模式", func() {
							a.SetFavoriteDedupEnabled(a.favoriteDedup.Peek())
						}).Key("set-fav-dedup")
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							ui.Text("自动精简 B 站视频标题").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Text("去除画质标签与冗长文案，悬停或右键可查看原视频标题").Style(
								s.FontSize(12),
								s.TextColor(func() s.Color { return a.palette().TextMuted }),
							)
						})
						a.appSwitch(a.smartTitleClean, "自动精简 B 站视频标题", func() {
							a.SetSmartTitleCleanEnabled(a.smartTitleClean.Peek())
						}).Key("set-smart-title")
					})
				})
			})

			// 4. 桌面悬浮歌词（仅桌面端显示，macOS 分组设置行）
			if deskSupported {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text("桌面悬浮歌词").Style(
						s.FontSize(12.5),
						s.FontWeight(700),
						s.TextColor(func() s.Color { return a.palette().TextMuted }),
						s.Padding(0, 0, 0, 4),
					)
					ui.Column().Style(
						s.Width(s.Fill),
						s.Padding(16, 20),
						s.Gap(14),
						deskCard16,
					).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text("开启桌面悬浮歌词").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
								ui.Text("置顶透明悬浮窗，悬停显示播控并支持自由拖拽位置").Style(s.FontSize(12), s.TextColor(func() s.Color { return a.palette().TextMuted }))
							})
							a.appSwitch(deskEnabledSig, "桌面悬浮歌词", func() {
								a.SetDeskEnabled(deskEnabledSig.Peek())
							}).Key("set-desk-en")
						})

						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
							ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
								ui.Text("锁定鼠标穿透").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
								ui.Text("锁定后鼠标可直接穿透歌词窗操作底层窗口，悬停中央热区可随时解锁").Style(s.FontSize(12), s.TextColor(func() s.Color { return a.palette().TextMuted }))
							})
							a.appSwitch(deskLockedSig, "锁定鼠标穿透", func() {
								a.SetDeskLocked(deskLockedSig.Peek())
							}).Key("set-desk-lock")
						})

						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
							ui.Text("悬浮歌词字号").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Row().Style(
								s.Padding(3),
								s.Radius(10),
								s.Background(func() s.Color { return a.palette().SurfaceRaised }),
								s.Align(s.Center),
								s.Gap(4),
							).Children(func() {
								minus := ui.ButtonBase().Key("set-desk-font-m").Style(s.Width(28), s.Height(28)).FocusRing(false).Label("减小字号").Style(
									s.Radius(7),
									s.HitSlop(4),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										return s.Of(s.Background(s.Transparent), s.Hover(s.Background(a.palette().Hover)))
									}),
								)
								minus.Children(func() {
									ui.Text("−").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(func() s.Color { return a.palette().Text }))
								})
								minus.OnClick(func() {
									a.SetDeskFontSize(a.deskCfg.Peek().FontSize - 2)
								})

								ui.Text(func() string {
									return fmt.Sprintf("%.0f pt", a.deskCfg.Get().FontSize)
								}).Style(
									s.FontSize(12.5),
									s.FontWeight(700),
									s.FontFeatures("tnum"),
									s.TextColor(func() s.Color { return a.palette().Text }),
									s.Width(52),
									s.TextAlign(s.Center),
									s.NoWrap(true),
								)

								plus := ui.ButtonBase().Key("set-desk-font-p").Style(s.Width(28), s.Height(28)).FocusRing(false).Label("增大字号").Style(
									s.Radius(7),
									s.HitSlop(4),
									s.Align(s.Center),
									s.Justify(s.Center),
									s.Cursor(s.CursorPointer),
									s.Dynamic(func() s.Attr {
										return s.Of(s.Background(s.Transparent), s.Hover(s.Background(a.palette().Hover)))
									}),
								)
								plus.Children(func() {
									ui.Text("+").Style(s.FontSize(15), s.FontWeight(700), s.TextColor(func() s.Color { return a.palette().Text }))
								})
								plus.OnClick(func() {
									a.SetDeskFontSize(a.deskCfg.Peek().FontSize + 2)
								})
							})
						})

						ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
							ui.Text("第二行显示内容").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							deskSpringSegmented("set-desk-trans", []string{"优先显示翻译", "显示下一句"}, func() int {
								if a.deskCfg.Get().ShowTrans {
									return 0
								}
								return 1
							}, a.palette, false, func(i int) {
								a.SetDeskShowTrans(i == 0)
							}).Style(s.Width(220))
						})
					})
				})
			}

			// 5. 离线缓存与下载（可视化双色存储占用进度条 + 弹簧上限分段）
			capValues := []int64{512, 1024, 2048, 5120}
			capLabels := []string{"512 MB", "1 GB", "2 GB", "5 GB"}
			tempColor := s.Hex("#3B82F6")
			pinnedColor := s.Hex("#10B981")

			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				ui.Text("离线缓存与下载").Style(
					s.FontSize(12.5),
					s.FontWeight(700),
					s.TextColor(func() s.Color { return a.palette().TextMuted }),
					s.Padding(0, 0, 0, 4),
				)
				ui.Column().Style(
					s.Width(s.Fill),
					s.Padding(16, 20),
					s.Gap(14),
					deskCard16,
				).Children(func() {
					ui.Dynamic(func() {
						a.cacheVer.Get()
						a.libraryVer.Get()
						pal := a.palette()
						var tempBytes, maxBytes, pinnedBytes int64
						var pinnedCount int
						maxBytes = a.store.CacheMaxMB() * 1024 * 1024
						if a.cacheMgr != nil {
							st := a.cacheMgr.Stats()
							tempBytes = st.TempBytes
							maxBytes = st.MaxBytes
							pinnedBytes = st.PinnedBytes
							pinnedCount = st.PinnedCount
						}

						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.End)).Children(func() {
							ui.Text("已用存储空间").Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(pal.TextSecondary))
							ui.Row().Style(s.Align(s.End), s.Gap(4)).Children(func() {
								ui.Text(formatBytes(tempBytes+pinnedBytes)).Style(s.FontSize(20), s.FontWeight(800), s.FontFeatures("tnum"), s.TextColor(pal.Text))
								ui.Text("/ "+formatBytes(maxBytes)).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted), s.Padding(0, 0, 2, 0))
							})
						})

						// 分段可视化存储条（蓝：临时流式缓存，绿：固定离线下载）
						bar := ui.Box().Style(s.Width(s.Fill), s.Height(10), s.Radius(5), s.Background(pal.SurfaceRaised), s.Overflow(s.Clip))
						bar.Draw(func(p *ui.Painter, r ui.Rect) {
							if r.W <= 0 || maxBytes <= 0 {
								return
							}
							denom := float64(max(maxBytes, tempBytes+pinnedBytes))
							x := r.X
							if tempBytes > 0 {
								w := max(float32(8), float32(float64(tempBytes)/denom)*r.W)
								w = min(w, r.W)
								p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, tempColor, r.H/2)
								x += w + 2
							}
							if pinnedBytes > 0 && x < r.X+r.W {
								avail := r.X + r.W - x
								w := max(float32(8), float32(float64(pinnedBytes)/denom)*r.W)
								w = min(w, avail)
								p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, pinnedColor, r.H/2)
							}
						})

						ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
							ui.Row().Style(s.Align(s.Center), s.Gap(18)).Children(func() {
								ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
									ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(tempColor))
									ui.Textf("临时流式缓存 %s", formatBytes(tempBytes)).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(pal.TextSecondary))
								})
								ui.Row().Style(s.Align(s.Center), s.Gap(7)).Children(func() {
									ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(pinnedColor))
									ui.Textf("固定离线下载 %d 首 · %s", pinnedCount, formatBytes(pinnedBytes)).Style(s.FontSize(12.5), s.FontFeatures("tnum"), s.TextColor(pal.TextSecondary))
								})
							})

							clrFg := pal.Danger
							clrAttrs := []s.Attr{
								s.Height(30),
								s.Padding(0, 12),
								s.Radius(8),
								s.Align(s.Center),
								s.Justify(s.Center),
								s.Cursor(s.CursorPointer),
								s.Background(pal.SurfaceRaised),
							}
							if tempBytes == 0 {
								clrFg = pal.TextMuted.Alpha(0.55)
							} else {
								clrAttrs = append(clrAttrs, s.Hover(s.Background(pal.Danger.Alpha(0.14))))
							}
							clrBtn := ui.ButtonBase().Key("cache-clear-temp").FocusRing(false).Label("清空临时缓存").Disabled(tempBytes == 0).Style(clrAttrs...)
							clrBtn.Children(func() {
								ui.Text("清空临时缓存").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(clrFg), s.NoWrap(true))
							})
							clrBtn.OnClick(func() {
								a.ClearTempCache()
							})
						})
					})

					ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

					ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12), s.Wrap(true)).Children(func() {
						ui.Column().Style(s.Grow(1), s.MinWidth(220), s.Gap(2)).Children(func() {
							ui.Text("临时缓存上限").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
							ui.Text("超出上限自动淘汰最久未听曲目，永不清理手动下载的离线歌曲").Style(s.FontSize(12), s.TextColor(func() s.Color { return a.palette().TextMuted }))
						})
						deskSpringSegmented("cache-cap", capLabels, func() int {
							a.libraryVer.Get()
							curMaxMB := a.store.CacheMaxMB()
							for i, mb := range capValues {
								if mb == curMaxMB {
									return i
								}
							}
							return 1
						}, a.palette, false, func(i int) {
							a.SetCacheMaxMB(capValues[i])
						}).Style(s.Width(300))
					})
				})
			})

			// 6. WebDAV 多端同步卡片
			a.renderWebDAVSettingsCard()

			// 7. 一起听房间卡片
			a.renderRoomSettingsCard()

			// 7. 软件更新卡片（仅桌面端显示，移动端位于二级设置页）
			ui.Show(func() bool { return !isMobileLayout(c) }, a.renderDesktopUpdateSettingsCard)

			// 8. 快捷键速查卡（双列键帽徽标，仅桌面端显示）
			ui.Show(func() bool { return !isMobileLayout(c) }, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					ui.Text("常用快捷键").Style(
						s.FontSize(12.5),
						s.FontWeight(700),
						s.TextColor(func() s.Color { return a.palette().TextMuted }),
						s.Padding(0, 0, 0, 4),
					)
					shortcuts := []struct {
						keys []string
						desc string
					}{
						{[]string{"Space"}, "播放 / 暂停"},
						{[]string{"M"}, "一键切换 纯音频 / 原视频（MV）"},
						{[]string{"L"}, "原视频（MV）显示 / 隐藏叠加歌词"},
						{[]string{"[", "]"}, "歌词时间轴提前 / 延后 0.5 秒"},
						{[]string{"Esc"}, "退出全屏或关闭弹窗"},
					}
					ui.Dynamic(func() {
						pal := a.palette()
						ui.Column().Style(s.Width(s.Fill), s.Padding(16, 20), s.Gap(12), deskCard16).Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(12)).Children(func() {
								for _, sc := range shortcuts {
									ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(10)).Children(func() {
										ui.Row().Style(s.Align(s.Center), s.Gap(4), s.MinWidth(62)).Children(func() {
											for _, k := range sc.keys {
												deskKeycap(k, pal)
											}
										})
										ui.Text(sc.desc).Style(s.FontSize(12.5), s.TextColor(pal.TextSecondary), s.SingleLine(true))
									})
								}
							})
						})
					})
				})
			})
		})
	})
}

func (a *App) renderWebDAVSettingsCard() {
	c := ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text("WebDAV 多端同步").Style(
			s.FontSize(12.5),
			s.FontWeight(700),
			s.TextColor(func() s.Color { return a.palette().TextMuted }),
			s.Padding(0, 0, 0, 4),
		)
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(16, 20),
			s.Gap(14),
			deskCard16,
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(16)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("开启自动同步").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
					ui.Text("同步自建歌单、喜欢、历史、自定义歌名与歌词偏移（不上传 B 站登录态）").Style(
						s.FontSize(12),
						s.TextColor(func() s.Color { return a.palette().TextMuted }),
					)
				})
				a.appSwitch(a.webdavAutoSync, "WebDAV 自动同步", func() {
					a.SetWebDAVAutoSync(a.webdavAutoSync.Peek())
				}).Key("wd-auto")
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

			ui.Column().Style(s.Width(s.Fill), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text("服务器地址").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
					inp := ui.TextInput(a.webdavEndpoint).Placeholder("例如 https://dav.jianguoyun.com/dav/")
					inp.Key("wd-endpoint").Style(s.Grow(1))
				})
				ui.DynamicOn(func() bool { return isMobileLayout(c) }, func(mob bool) {
					if mob {
						ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.Text("用户名").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
							inp := ui.TextInput(a.webdavUsername).Placeholder("账号或邮箱")
							inp.Key("wd-user").Style(s.Grow(1))
						})
						ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.Text("密码").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
							inp := ui.TextInput(a.webdavPassword).Password(true).Placeholder("应用专用密码")
							inp.Key("wd-pass").Style(s.Grow(1))
						})
					} else {
						ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
							ui.Text("用户名").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
							uInp := ui.TextInput(a.webdavUsername).Placeholder("账号或邮箱")
							uInp.Key("wd-user").Style(s.Grow(1))
							ui.Text("密码").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(40), s.NoWrap(true))
							pInp := ui.TextInput(a.webdavPassword).Password(true).Placeholder("应用专用密码")
							pInp.Key("wd-pass").Style(s.Grow(1))
						})
					}
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
					ui.Text("远端目录").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
					dInp := ui.TextInput(a.webdavRemoteDir).Placeholder("/MyBilibili")
					dInp.Key("wd-dir").Style(s.Grow(1))
					ui.Button("保存配置").Key("wd-save").OnClick(func() {
						a.SaveWebDAVSettings()
					})
				})
			})

			ui.Dynamic(func() {
				a.webdavVer.Get()
				pal := a.palette()
				a.dataMu.RLock()
				busy := a.webdavBusy
				statusText := a.webdavStatus
				statusErr := a.webdavStatusErr
				a.dataMu.RUnlock()
				savedCfg := a.store.WebDAVConfig()

				ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
					syncLbl := "立即双向同步"
					if busy {
						syncLbl = "正在同步…"
					}
					ui.Button(syncLbl).Key("wd-sync").Disabled(busy).OnClick(func() {
						a.RunWebDAVSync("sync", false)
					})
					ui.Button("测试连接").Key("wd-test").Disabled(busy).OnClick(func() {
						a.TestWebDAVConnection()
					})
					ui.Button("上传覆盖云端").Key("wd-push").Disabled(busy).OnClick(func() {
						a.RunWebDAVSync("push", false)
					})
					ui.Button("从云端恢复").Key("wd-pull").Disabled(busy).OnClick(func() {
						a.RunWebDAVSync("pull", false)
					})
				})

				if !savedCfg.LastSyncAt.IsZero() || statusText != "" {
					ui.Row().Style(s.Width(s.Fill), s.Gap(14), s.Align(s.Center), s.Wrap(true)).Children(func() {
						if !savedCfg.LastSyncAt.IsZero() {
							ui.Text("上次同步："+savedCfg.LastSyncAt.Local().Format("2006-01-02 15:04:05")).
								Style(s.FontSize(12), s.FontFeatures("tnum"), s.TextColor(pal.TextMuted))
						}
						if statusText != "" {
							stColor := s.Hex("#16A34A")
							if pal.Dark {
								stColor = s.Hex("#34D399")
							}
							if statusErr {
								stColor = pal.Danger
							}
							ui.Text(statusText).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(stColor))
						}
					})
				}
			})
		})
	})
}

func (a *App) applyThemePref(mode string) {
	a.themePref.Set(mode)
	switch mode {
	case "light":
		a.darkMode.Set(false)
	case "dark":
		a.darkMode.Set(true)
	default:
		if !a.isHeadless {
			a.darkMode.Set(mygo.Theme.IsDark())
		}
	}
	_ = a.store.SetThemeMode(mode)
}
