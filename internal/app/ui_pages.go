package app

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/player"
)

func (a *App) renderMainContent(c *ui.Context, pal Palette, snap player.Snapshot) {
	dragH := c.TitleBar().Bottom
	if dragH < 30 {
		dragH = 30
	}
	if dragH > 38 {
		dragH = 38
	}
	scrollKey := "main-scroll-" + string(a.page)
	switch a.page {
	case PagePlaylist:
		scrollKey += "-" + a.selectedPlaylist
	case PageVideoDetail:
		a.dataMu.RLock()
		if a.detail != nil {
			scrollKey += "-" + a.detail.BVID
		}
		a.dataMu.RUnlock()
	case PageBiliFolders:
		a.dataMu.RLock()
		scrollKey += fmt.Sprintf("-%d-%d", a.biliFolderTab, a.activeFolderID)
		a.dataMu.RUnlock()
	}

	ui.Column(c).Fill().Children(func() {
		// 顶部全宽窗口拖拽区，支持双击缩放窗口
		ui.Box(c).FillWidth().Height(dragH).Shrink(0).Background(pal.Canvas).DragWindow()

		ui.Scroll(c.Key(scrollKey)).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c).FillWidth().Padding(6, 28, 36, 28).Gap(20).Children(func() {
				switch a.page {
				case PageDiscover:
					a.renderDiscoverPage(c, pal, snap)
				case PageSearch:
					a.renderSearchPage(c, pal, snap)
				case PageFavorites:
					a.renderTrackCollectionPage(c, pal, snap, "我喜欢的音乐", "所有点亮红心的歌曲都保存在这里", a.store.Favorites(), "")
				case PageBiliFolders:
					a.renderBiliFoldersPage(c, pal, snap)
				case PageDownloads:
					a.renderDownloadsPage(c, pal, snap)
				case PagePlaylist:
					a.renderLocalPlaylistPage(c, pal, snap)
				case PageHistory:
					a.renderTrackCollectionPage(c, pal, snap, "最近播放", "自动记录最近听过的 100 首曲目", a.store.History(), "")
				case PageVideoDetail:
					a.renderVideoDetailPage(c, pal, snap)
				case PageSettings:
					a.renderSettingsPage(c, pal)
				}
			})
		})
	})
}

func (a *App) renderDiscoverPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	a.dataMu.RLock()
	tracks := append([]bilibili.Track(nil), a.discoverTracks...)
	loading := a.discoverLoading
	errMsg := a.discoverErr
	a.dataMu.RUnlock()

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, "发现音乐").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)
			ui.Text(c, "B 站音乐区热门歌曲、翻唱与现场，点击即可听歌或随时切看原视频").FontSize(13).TextColor(pal.TextMuted)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if len(tracks) > 0 {
				if ui.PrimaryButton(c.Key("disc-play-all"), "播放全部").Clicked() {
					a.player.PlayQueue(tracks, 0)
				}
			}
			if iconButton(c.Key("disc-refresh"), iconRefresh, 16, pal.TextSecondary, "刷新推荐").Clicked() {
				go a.LoadDiscover()
			}
		})
	})

	// 直达栏：清爽单层输入栏（告别双层套框），支持粘贴 B 站视频链接/BV 号展开多 P 或直接搜歌
	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		inp := ui.SearchField(c.Key("direct-bv"), &a.directLinkInput).Placeholder("粘贴 B 站视频链接 / BV 号（自动展开多 P），或直接输入歌名搜索…").Grow(1)
		if inp.Submitted() {
			q := a.directLinkInput
			a.directLinkInput = ""
			a.RunSearch(q)
		}
		if ui.PrimaryButton(c.Key("direct-bv-go"), "直达 / 搜索").Clicked() {
			q := a.directLinkInput
			a.directLinkInput = ""
			a.RunSearch(q)
		}
	})

	if loading && len(tracks) == 0 {
		ui.Text(c, "正在加载 B 站音乐区热门榜单…").FontSize(14).TextColor(pal.TextMuted)
		return
	}
	if errMsg != "" && len(tracks) == 0 {
		ui.Text(c, errMsg).FontSize(14).TextColor(pal.Danger)
		return
	}

	// MySpotify 风格的自适应等宽卡片网格，左右边缘与搜索栏齐平
	cols := 4
	a.winMu.RLock()
	if a.win != nil {
		if w := a.win.Bounds().Width; w > 0 {
			switch {
			case w < 1050:
				cols = 3
			case w >= 1480:
				cols = 5
			}
		}
	}
	a.winMu.RUnlock()

	ui.Grid(c).FillWidth().Columns(cols).Gap(16).Children(func() {
		for i, tr := range tracks {
			a.renderTrackCard(c, pal, snap, tr, tracks, i)
		}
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
func renderTrackIndexCell(c *ui.Context, idx int, isCurrent, playing bool, pal Palette) {
	if isCurrent {
		icColor := pal.Accent
		lbl := "正在播放"
		if !playing {
			icColor = pal.Accent.Alpha(0.55)
			lbl = "当前已暂停"
		}
		ui.Row(c).Width(32).AlignItems(ui.Center).Justify(ui.End).Label(lbl).Children(func() {
			ui.Icon(c, iconEqualizer).Size(14, 14).TextColor(icColor)
		})
		return
	}
	ui.Text(c, fmt.Sprintf("%d", idx+1)).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).Width(32).NoWrap().TextAlign(ui.End)
}

func (a *App) renderTrackCard(c *ui.Context, pal Palette, snap player.Snapshot, tr bilibili.Track, list []bilibili.Track, idx int) {
	isCurrent := isCurrentTrack(snap.Track, tr)
	bmp, _ := a.getCover(tr.CoverURL)

	card := ui.Column(c.Key(fmt.Sprintf("card-%d-%s", idx, tr.Key()))).FillWidth().MinWidth(0).Padding(10).Gap(8).Cursor(ui.CursorPointer)
	deskCardStyle(card, pal, 14)
	if isCurrent {
		card.Border(1.5, pal.Accent)
	}
	targetBg := pal.Card
	hovered := card.Hovered()
	if hovered {
		targetBg = pal.CardHover
	}
	card.Background(card.AnimateColor("card-bg", targetBg, ui.Animation{Duration: 130 * time.Millisecond}))
	if !a.isHeadless {
		pose := ui.Pose{}
		if card.Pressed() {
			pose.Scale = 0.98
		}
		card.AnimatePose(pose, ui.Snappy)
	}

	badgeClicked := false
	playOpTarget := float32(0)
	if hovered || isCurrent {
		playOpTarget = 1
	}
	playOp := card.AnimateTo("card-play-op", playOpTarget, ui.Snappy)

	card.Children(func() {
		cov := ui.Box(c.Key(fmt.Sprintf("card-cov-%d-%s", idx, tr.Key()))).FillWidth().Height(124).Radius(10).Clip().Background(pal.SurfaceRaised)
		cov.Children(func() {
			renderFadeCover(c, cov, bmp, 26, pal.TextMuted)
			// 右下角纯时长角标（多 P 数由底栏独立可点击胶囊展示，避免同一卡片重复显示 2P）
			badge := formatSeconds(tr.Duration)
			ui.Box(c).Absolute().Right(6).Bottom(6).Padding(2, 6).Radius(5).Background(ui.Hex("#000000").Alpha(0.70)).PassThrough().Children(func() {
				ui.Text(c, badge).FontSize(10).FontFeatures("tnum").TextColor(colorWhite).NoWrap()
			})
			// 悬停或正在播放时浮现轻盈圆角播放指示钮（Motion Primitives 微动效）
			if playOp > 0.02 {
				sc := 0.82 + 0.18*playOp
				ui.Box(c).Absolute().Left(8).Bottom(8).Size(32, 32).Radius(16).
					Background(pal.Accent).Shadow(0, 4, 12, 0, ui.RGBA(0, 0, 0, 0.34)).
					AlignItems(ui.Center).Justify(ui.Center).
					Scale(sc, sc).Opacity(min(playOp, 1)).PassThrough().Children(func() {
					ic := iconPlay
					if isCurrent && snap.Playing {
						ic = iconPause
					}
					ui.Icon(c, ic).Size(14, 14).TextColor(colorWhite)
				})
			}
		})

		titleColor := pal.Text
		if isCurrent {
			titleColor = pal.Accent
		}
		ui.Text(c, tr.DisplayTitle()).FontSize(13).FontWeight(600).TextColor(titleColor).MaxLines(2).Height(36)
		// 统一底栏高度，保证含多 P 徽标与普通单曲卡片高度完全齐平
		ui.Row(c).FillWidth().Height(24).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, tr.Artist).FontSize(11.5).TextColor(pal.TextMuted).SingleLine().Grow(1)
			if tr.TotalPages > 1 {
				if pillBadge(c.Key(fmt.Sprintf("card-p-%d", idx)), fmt.Sprintf("%dP", tr.TotalPages), "查看全部视频分 P", false, pal.TextSecondary, pal.Canvas) {
					badgeClicked = true
					a.OpenVideoDetail(tr.BVID)
				}
			}
		})
	})
	if !badgeClicked && card.Clicked() {
		a.player.PlayQueue(list, idx)
	}
}

func (a *App) renderSearchPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	a.dataMu.RLock()
	results := append([]bilibili.Track(nil), a.searchResults...)
	activeKeyword := a.searchKeyword
	order := a.searchOrder
	total := a.searchTotal
	hasMore := a.searchHasMore
	loading := a.searchLoading
	loadingMore := a.searchLoadingMore
	errMsg := a.searchErr
	a.dataMu.RUnlock()

	ui.Text(c, "搜索").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)

	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		sf := ui.SearchField(c.Key("main-search"), &a.searchInput).Placeholder("搜歌名、UP主、现场 Live，或粘贴 BV / b23.tv 链接…").Grow(1)
		if sf.Submitted() {
			a.RunSearch(a.searchInput)
		}
		if ui.PrimaryButton(c.Key("main-search-go"), "搜索").Clicked() {
			a.RunSearch(a.searchInput)
		}
	})

	// 排序切换栏（短链解析 loading 期间不展示）
	if activeKeyword != "" || len(results) > 0 {
		ui.Row(c).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			for _, opt := range searchOrderOptions {
				if deskChip(c.Key("desk-sord-"+string(opt.order)), opt.label, order == opt.order, pal).Clicked() {
					a.SetSearchOrder(opt.order)
				}
			}
		})
	}

	// 本地最近搜索历史
	if searchHist := a.store.SearchHistory(); len(searchHist) > 0 {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "最近搜索").FontSize(12.5).FontWeight(600).TextColor(pal.TextMuted)
				clr := ui.ButtonBase(c.Key("desk-shist-clear")).Height(24).Padding(0, 8).Radius(6).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("清空搜索历史").Cursor(ui.CursorPointer)
				if clr.Hovered() {
					clr.Background(pal.Hover)
				}
				clr.Children(func() {
					ui.Text(c, "清空").FontSize(12).TextColor(pal.TextMuted).NoWrap()
				})
				if clr.Clicked() {
					_ = a.store.ClearSearchHistory()
				}
			})
			ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
				for i, kw := range searchHist {
					if deskChip(c.Key(fmt.Sprintf("desk-shist-%d-%s", i, kw)), kw, false, pal).Clicked() {
						a.RunSearch(kw)
					}
				}
			})
		})
	}

	if loading {
		ui.Text(c, "正在搜索 B 站曲库…").FontSize(14).TextColor(pal.TextMuted)
		return
	}
	if errMsg != "" {
		ui.Text(c, errMsg).FontSize(14).TextColor(pal.Danger)
		return
	}
	if len(results) == 0 {
		ui.Text(c, "输入歌名、UP主或粘贴 BV / b23.tv 视频链接开始搜索").FontSize(14).TextColor(pal.TextMuted)
		return
	}

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, formatSearchCountLabel(len(results), total)).FontSize(12.5).FontWeight(600).TextColor(pal.TextMuted)
		if ui.Button(c.Key("desk-search-reset"), "清除结果").Clicked() {
			a.ClearSearchResults()
		}
	})

	a.renderTrackList(c, pal, snap, results, "")

	if hasMore {
		ui.Row(c).FillWidth().Justify(ui.Center).PaddingTop(8).Children(func() {
			lbl := "加载更多"
			if loadingMore {
				lbl = "正在加载…"
			}
			if ui.Button(c.Key("desk-search-more"), lbl).Disabled(loadingMore).Clicked() {
				a.LoadMoreSearch()
			}
		})
	}
}

func (a *App) renderDownloadsPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	var items []struct {
		track   bilibili.Track
		quality string
		size    int64
	}
	var totalBytes int64
	if a.cacheMgr != nil {
		for _, it := range a.cacheMgr.ListPinned() {
			items = append(items, struct {
				track   bilibili.Track
				quality string
				size    int64
			}{track: it.Track, quality: it.QualityLabel, size: it.SizeBytes})
			totalBytes += it.SizeBytes
		}
	}

	tracks := make([]bilibili.Track, 0, len(items))
	for _, it := range items {
		tracks = append(tracks, it.track)
	}

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, "离线下载").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)
			ui.Text(c, fmt.Sprintf("共 %d 首 · 占用 %s · 永久保留不被自动清理，无网也能直接播放", len(items), formatBytes(totalBytes))).
				FontSize(13).TextColor(pal.TextMuted)
		})
		if len(tracks) > 0 {
			if ui.PrimaryButton(c.Key("dl-play-all"), "播放全部").Clicked() {
				a.player.PlayQueue(tracks, 0)
			}
		}
	})

	if len(items) == 0 {
		empty := ui.Column(c).FillWidth().Padding(36).AlignItems(ui.Center).Gap(10)
		deskCardStyle(empty, pal, 16)
		empty.Children(func() {
			ui.Icon(c, iconDownload).Size(32, 32).TextColor(pal.TextMuted)
			ui.Text(c, "还没有离线下载的歌曲").FontSize(16).FontWeight(700).TextColor(pal.Text)
			ui.Text(c, "在任意歌曲列表或全屏播放页点击下载图标，即可把完整音频保存到本地随时离线播放").FontSize(13).TextColor(pal.TextMuted)
		})
		return
	}

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for i, it := range items {
			tr := it.track
			isCurrent := isCurrentTrack(snap.Track, tr)
			bg := ui.Color{}
			titleColor := pal.Text
			if isCurrent {
				bg = pal.AccentSoft
				titleColor = pal.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)

			row := ui.Row(c.Key(fmt.Sprintf("dl-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 12).Radius(10).
				AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
			if !isCurrent && row.Hovered() {
				bg = pal.Hover
			}
			row.Background(row.AnimateColor("dl-row-bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
			row.Children(func() {
				renderTrackIndexCell(c, i, isCurrent, snap.Playing, pal)

				thumb := ui.Box(c.Key(fmt.Sprintf("dl-cov-%d-%s", i, tr.Key()))).Width(46).Height(34).Radius(6).Clip().Background(pal.SurfaceRaised)
				thumb.Children(func() {
					renderFadeCover(c, thumb, bmp, 13, pal.TextMuted)
				})

				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, tr.DisplayTitle()).FontSize(13.5).FontWeight(600).TextColor(titleColor).SingleLine()
					ui.Text(c, tr.Subtitle()).FontSize(12).TextColor(pal.TextMuted).SingleLine()
				})

				if it.quality != "" {
					ui.Box(c).Padding(2, 7).Radius(5).Background(pal.BadgeBg).Children(func() {
						ui.Text(c, it.quality).FontSize(10.5).FontWeight(600).TextColor(pal.TextSecondary).NoWrap()
					})
				}
				ui.Text(c, formatBytes(it.size)).FontSize(11.5).FontFeatures("tnum").TextColor(pal.TextMuted).Width(68).NoWrap().TextAlign(ui.End)
				ui.Text(c, formatSeconds(tr.Duration)).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).Width(66).NoWrap().TextAlign(ui.End)

				if iconButton(c.Key(fmt.Sprintf("dl-next-%d", i)), iconNextAdd, 14, pal.TextMuted, "下一首播放").Clicked() {
					a.player.EnqueueNext(tr)
					a.showToast("已加入下一首播放")
				}
				if iconButton(c.Key(fmt.Sprintf("dl-addpl-%d", i)), iconPlus, 14, pal.TextMuted, "添加到歌单").Clicked() {
					tCopy := tr
					a.addToPlTrack = &tCopy
					a.addToPlModalOpen = true
				}
				if iconButton(c.Key(fmt.Sprintf("dl-del-%d", i)), iconTrash, 14, pal.TextMuted, "删除离线文件").Clicked() {
					if a.cacheMgr != nil {
						_ = a.cacheMgr.DeletePinned(tr.Key())
					}
					a.showToast("已删除离线文件")
				}
			})
			if row.Clicked() {
				a.player.PlayQueue(tracks, i)
			}
		}
	})
}

func (a *App) renderTrackCollectionPage(c *ui.Context, pal Palette, snap player.Snapshot, title, subtitle string, tracks []bilibili.Track, playlistID string) {
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, title).FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)
			ui.Text(c, subtitle).FontSize(13).TextColor(pal.TextMuted)
		})
		ui.Row(c).Gap(8).Children(func() {
			if len(tracks) > 0 {
				if ui.PrimaryButton(c.Key("col-play-all-"+title), "播放全部").Clicked() {
					a.player.PlayQueue(tracks, 0)
				}
			}
			if playlistID != "" {
				renameBtn := ui.Button(c.Key("rename-pl-"+playlistID), "").Label("重命名").Children(func() {
					ui.Icon(c, iconEdit).Size(14, 14)
					ui.Text(c, "重命名").SingleLine()
				})
				if renameBtn.Clicked() {
					if pl, ok := a.playlistByID(playlistID); ok {
						a.openRenamePlaylist(pl)
					}
				}
				if ui.Button(c.Key("del-pl-"+playlistID), "删除歌单").Clicked() {
					_ = a.store.DeletePlaylist(playlistID)
					a.page = PageDiscover
					a.showToast("已删除歌单")
				}
			}
		})
	})

	if len(tracks) == 0 {
		ui.Text(c, "列表里还没有歌曲").FontSize(14).TextColor(pal.TextMuted)
		return
	}
	a.renderTrackList(c, pal, snap, tracks, playlistID)
}

func (a *App) renderLocalPlaylistPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	for _, pl := range a.store.Playlists() {
		if pl.ID == a.selectedPlaylist {
			a.renderTrackCollectionPage(c, pal, snap, pl.Name, fmt.Sprintf("本地自建歌单 · 共 %d 首", len(pl.Tracks)), pl.Tracks, pl.ID)
			return
		}
	}
	ui.Text(c, "歌单不存在或已被删除").FontSize(14).TextColor(pal.TextMuted)
}

func (a *App) renderBiliFoldersPage(c *ui.Context, pal Palette, snap player.Snapshot) {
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

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, "B 站收藏与合集").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)
			ui.Text(c, "直接把 B 站收藏夹、订阅合集和稍后再看当作歌单播放").FontSize(13).TextColor(pal.TextMuted)
		})
		if user != nil {
			if iconButton(c.Key("bili-refresh-acc"), iconRefresh, 16, pal.TextSecondary, "刷新账号内容").Clicked() {
				go a.RefreshAccount()
			}
		}
	})

	if user == nil {
		loginCard := ui.Column(c).FillWidth().Padding(32).AlignItems(ui.Center).Gap(12)
		deskCardStyle(loginCard, pal, 16)
		loginCard.Children(func() {
			ui.Text(c, "尚未登录 B 站账号").FontSize(18).Bold().TextColor(pal.Text)
			ui.Text(c, "扫码登录后即可同步你的个人收藏夹、订阅合集和稍后再看，并解锁大会员高音质").FontSize(13).TextColor(pal.TextMuted)
			if ui.PrimaryButton(c.Key("bili-page-login"), "扫码登录").Clicked() {
				a.OpenLoginModal()
			}
		})
		return
	}

	tabs := []string{
		fmt.Sprintf("我的收藏夹 (%d)", len(folders)),
		fmt.Sprintf("订阅与合集 (%d)", len(collected)),
		fmt.Sprintf("稍后再看 (%d)", len(toView)),
	}
	deskSpringSegmented(c, "bf-tab", tabs, tab, pal, false, func(target int) {
		a.dataMu.Lock()
		a.biliFolderTab = target
		a.dataMu.Unlock()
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
	}).Width(440)

	if tab == 2 {
		a.renderTrackCollectionPage(c, pal, snap, "稍后再看", fmt.Sprintf("共 %d 条视频", len(toView)), toView, "")
		return
	}

	listFolders := folders
	if tab == 1 {
		listFolders = collected
	}

	// 收藏夹/合集轻盈圆角胶囊栏
	ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
		for _, f := range listFolders {
			lbl := fmt.Sprintf("%s (%d)", f.Title, f.MediaCount)
			if deskChip(c.Key(fmt.Sprintf("fld-%d", f.ID)), lbl, f.ID == activeID, pal).Clicked() {
				a.LoadBiliFolder(f.ID, f.Title, f.IsSeason, true)
			}
		}
	})

	if activeName != "" {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Text(c, fmt.Sprintf("%s（已加载 %d 首）", activeName, len(activeList))).FontSize(17).Bold().TextColor(pal.Text).SingleLine().Grow(1)
			ui.Row(c).Gap(8).Children(func() {
				if len(activeList) > 0 {
					if ui.PrimaryButton(c.Key("fld-play-all"), "播放全部").Clicked() {
						a.player.PlayQueue(activeList, 0)
					}
					if ui.Button(c.Key("fld-import"), "导入为本地歌单").Clicked() {
						pl, err := a.store.CreatePlaylist(activeName, activeList)
						if err == nil {
							a.showToast(fmt.Sprintf("已导入为本地歌单：%s（%d 首）", pl.Name, len(pl.Tracks)))
						}
					}
				}
			})
		})
	}

	if activeLoad && len(activeList) == 0 {
		ui.Text(c, "正在加载曲目列表…").FontSize(13).TextColor(pal.TextMuted)
		return
	}
	a.renderTrackList(c, pal, snap, activeList, "")

	if activeMore {
		ui.Row(c).FillWidth().Justify(ui.Center).PaddingTop(8).Children(func() {
			lbl := "加载下一页"
			if activeLoad {
				lbl = "正在加载…"
			}
			if ui.Button(c.Key("fld-more"), lbl).Clicked() {
				a.LoadBiliFolder(activeID, activeName, false, false)
			}
		})
	}
}

func (a *App) renderVideoDetailPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		if ui.Button(c.Key("det-back"), "← 返回").Clicked() {
			if a.prevPage != "" && a.prevPage != PageVideoDetail {
				a.page = a.prevPage
			} else {
				a.page = PageDiscover
			}
		}
	})

	a.dataMu.RLock()
	d := a.detail
	loading := a.detailLoading
	errMsg := a.detailErr
	a.dataMu.RUnlock()

	if loading {
		ui.Text(c, "正在解析视频分 P 与合集信息…").FontSize(14).TextColor(pal.TextMuted)
		return
	}
	if errMsg != "" || d == nil {
		ui.Text(c, errMsg).FontSize(14).TextColor(pal.Danger)
		return
	}

	tracks := d.ToTracks()
	bmp, _ := a.getCover(d.CoverURL)

	hero := ui.Row(c).FillWidth().Padding(18).Gap(18).AlignItems(ui.Center)
	deskCardStyle(hero, pal, 16)
	hero.Children(func() {
		cov := ui.Box(c.Key("det-cov-"+d.BVID)).Width(180).Height(112).Radius(10).Clip().Background(pal.SurfaceRaised)
		cov.Children(func() {
			renderFadeCover(c, cov, bmp, 28, pal.TextMuted)
		})
		ui.Column(c).Grow(1).Gap(8).Children(func() {
			ui.Text(c, d.Title).FontSize(20).Bold().TextColor(pal.Text).MaxLines(2)
			ui.Text(c, fmt.Sprintf("UP 主：%s · 共 %d 个分 P · %s", d.Artist, len(tracks), d.BVID)).FontSize(13).TextColor(pal.TextMuted)
			ui.Row(c).Gap(10).Children(func() {
				if ui.PrimaryButton(c.Key("det-play-all"), "播放全部").Clicked() {
					a.player.PlayQueue(tracks, 0)
				}
				if ui.Button(c.Key("det-play-mv"), "直接看原视频").Clicked() {
					a.player.PlayQueue(tracks, 0)
					a.setVideoModeWithWindow(player.VideoTheater)
				}
				if ui.Button(c.Key("det-save-pl"), "存为本地歌单").Clicked() {
					pl, err := a.store.CreatePlaylist(d.Title, tracks)
					if err == nil {
						a.showToast("已保存为本地歌单：" + pl.Name)
					}
				}
			})
		})
	})

	ui.Text(c, fmt.Sprintf("分 P 曲目列表 (%d)", len(tracks))).FontSize(16).Bold().TextColor(pal.Text)
	a.renderTrackList(c, pal, snap, tracks, "")

	if d.Season != nil && len(d.Season.Episodes) > 0 {
		ui.Text(c, fmt.Sprintf("所属合集：%s (%d)", d.Season.Title, len(d.Season.Episodes))).FontSize(16).Bold().TextColor(pal.Text)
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
		a.renderTrackList(c, pal, snap, seasonTracks, "")
	}
}

func (a *App) renderTrackList(c *ui.Context, pal Palette, snap player.Snapshot, tracks []bilibili.Track, localPlaylistID string) {
	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for i, tr := range tracks {
			isCurrent := isCurrentTrack(snap.Track, tr)
			bg := ui.Color{}
			titleColor := pal.Text
			if isCurrent {
				bg = pal.AccentSoft
				titleColor = pal.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)

			row := ui.Row(c.Key(fmt.Sprintf("tr-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 12).Radius(10).
				AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
			if !isCurrent && row.Hovered() {
				bg = pal.Hover
			}
			row.Background(row.AnimateColor("tr-row-bg", bg, ui.Animation{Duration: 110 * time.Millisecond}))
			subActionClicked := false
			row.Children(func() {
				renderTrackIndexCell(c, i, isCurrent, snap.Playing, pal)

				thumb := ui.Box(c.Key(fmt.Sprintf("tr-cov-%d-%s", i, tr.Key()))).Width(46).Height(34).Radius(6).Clip().Background(pal.SurfaceRaised)
				thumb.Children(func() {
					renderFadeCover(c, thumb, bmp, 13, pal.TextMuted)
				})

				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, tr.DisplayTitle()).FontSize(13.5).FontWeight(600).TextColor(titleColor).SingleLine()
					ui.Text(c, tr.Subtitle()).FontSize(12).TextColor(pal.TextMuted).SingleLine()
				})

				// 多 P 徽标置于时长列左侧，保证所有行右侧的时长与操作图标严格垂直对齐；
				// 搜索结果接口不直接带分 P 数，在后台查清前对 ≥10 分钟长视频先显示“分P”按钮供立即展开，查清后自动更新为精确如“100P”或隐藏单 P。
				if a.page != PageVideoDetail {
					if tr.TotalPages > 1 {
						if pillBadge(c.Key(fmt.Sprintf("tr-p-%d", i)), fmt.Sprintf("%dP", tr.TotalPages), "展开视频分 P", false, pal.TextSecondary, pal.Canvas) {
							subActionClicked = true
							a.OpenVideoDetail(tr.BVID)
						}
					} else if tr.TotalPages == 0 && tr.Duration >= 10*60 {
						if pillBadge(c.Key(fmt.Sprintf("tr-p-%d", i)), "分P", "展开视频分 P", false, pal.TextSecondary, pal.Canvas) {
							subActionClicked = true
							a.OpenVideoDetail(tr.BVID)
						}
					}
				}

				ui.Text(c, formatSeconds(tr.Duration)).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).Width(66).NoWrap().TextAlign(ui.End)

				if pct, busy := a.downloadPct(tr.Key()); busy {
					ui.Box(c).Padding(2, 7).Radius(5).Background(pal.AccentSoft).Children(func() {
						ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(10.5).FontWeight(700).FontFeatures("tnum").TextColor(pal.Accent).NoWrap()
					})
				} else if a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key()) {
					if iconButton(c.Key(fmt.Sprintf("tr-dl-ok-%d", i)), iconCheck, 14, pal.Accent, "已离线下载").Clicked() {
						subActionClicked = true
						a.showToast("已离线下载，可在左侧离线下载页管理")
					}
				} else {
					if iconButton(c.Key(fmt.Sprintf("tr-dl-%d", i)), iconDownload, 14, pal.TextMuted, "离线下载").Clicked() {
						subActionClicked = true
						a.DownloadTrack(tr)
					}
				}

				if iconButton(c.Key(fmt.Sprintf("tr-next-%d", i)), iconNextAdd, 14, pal.TextMuted, "下一首播放").Clicked() {
					subActionClicked = true
					a.player.EnqueueNext(tr)
					a.showToast("已加入下一首播放")
				}
				if iconButton(c.Key(fmt.Sprintf("tr-addpl-%d", i)), iconPlus, 14, pal.TextMuted, "添加到歌单").Clicked() {
					subActionClicked = true
					tCopy := tr
					a.addToPlTrack = &tCopy
					a.addToPlModalOpen = true
				}
				if localPlaylistID != "" {
					if iconButton(c.Key(fmt.Sprintf("tr-del-%d", i)), iconTrash, 14, pal.TextMuted, "从歌单移除").Clicked() {
						subActionClicked = true
						_ = a.store.RemoveTrackFromPlaylist(localPlaylistID, tr.Key())
					}
				}
			})
			if !subActionClicked && row.Clicked() {
				a.player.PlayQueue(tracks, i)
			}
		}
	})
}

func (a *App) renderSettingsPage(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	user := a.user
	a.dataMu.RUnlock()

	ui.Column(c).FillWidth().MaxWidth(860).Gap(20).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			ui.Text(c, "外观与设置").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)
			ui.Text(c, "主题外观、音质偏好、桌面悬浮歌词、缓存空间与多端同步").FontSize(13).TextColor(pal.TextMuted)
		})

		// 1. B 站账号置顶卡（含真实圆形头像与大会员徽标）
		accCard := ui.Row(c).FillWidth().Padding(18, 20).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16)
		deskCardStyle(accCard, pal, 16)
		accCard.Children(func() {
			var avatarBmp *ui.Bitmap
			if user != nil && user.Avatar != "" {
				avatarBmp, _ = a.getCover(user.Avatar)
			}
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(14).Children(func() {
				avBox := ui.Box(c.Key("desk-set-avatar")).Size(48, 48).Radius(24).Clip().Shrink(0).Background(pal.SurfaceRaised).
					AlignItems(ui.Center).Justify(ui.Center)
				avBox.Children(func() {
					if avatarBmp != nil {
						renderFadeCover(c, avBox, avatarBmp, 20, pal.Accent)
					} else {
						col := pal.TextSecondary
						if user != nil {
							col = pal.Accent
						}
						ui.Icon(c, iconUser).Size(22, 22).TextColor(col)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					if user != nil {
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Text(c, user.Name).FontSize(16).FontWeight(700).TextColor(pal.Text).SingleLine()
							if user.VIPLabel != "" {
								ui.Box(c).Padding(2, 7).Radius(6).Background(pal.AccentSoft).Children(func() {
									ui.Text(c, user.VIPLabel).FontSize(10.5).FontWeight(700).TextColor(pal.Accent).NoWrap()
								})
							}
						})
						ui.Text(c, "已启用个人收藏夹同步与账号对应高音质").FontSize(12.5).TextColor(pal.TextMuted).SingleLine()
					} else {
						ui.Text(c, "游客模式").FontSize(16).FontWeight(700).TextColor(pal.Text)
						ui.Text(c, "可直接搜索和试听；登录后同步收藏夹并解锁大会员高音质").FontSize(12.5).TextColor(pal.TextSecondary)
					}
				})
			})
			if user != nil {
				if ui.Button(c.Key("settings-logout"), "退出登录").Clicked() {
					a.Logout()
				}
			} else {
				if ui.PrimaryButton(c.Key("settings-login"), "扫码登录").Clicked() {
					a.OpenLoginModal()
				}
			}
		})

		// 2. 外观主题（macOS 系统设置风格三列实时迷你桌面窗口预览卡）
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "界面主题").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
			themeCard := ui.Row(c).FillWidth().Padding(18).Gap(16)
			deskCardStyle(themeCard, pal, 16)

			renderMiniDesktop := func(dark bool) {
				canvas := ui.Hex("#F4F5F8")
				sidebar := ui.Hex("#E7E9F0")
				cardBg := ui.Hex("#FFFFFF")
				barBg := ui.Hex("#FFFFFF")
				lineMain := ui.Hex("#18181F").Alpha(0.72)
				lineSub := ui.Hex("#4A4D5E").Alpha(0.28)
				accent := ui.Hex("#E4435C")
				if dark {
					canvas = ui.Hex("#0F1014")
					sidebar = ui.Hex("#171820")
					cardBg = ui.Hex("#21232E")
					barBg = ui.Hex("#161720")
					lineMain = ui.RGBA(255, 255, 255, 0.72)
					lineSub = ui.RGBA(255, 255, 255, 0.22)
					accent = ui.Hex("#F25568")
				}
				ui.Column(c).Fill().Background(canvas).Children(func() {
					ui.Row(c).Grow(1).FillWidth().Children(func() {
						// 迷你侧边栏
						ui.Column(c).Width(36).FillHeight().Background(sidebar).Padding(8, 6).Gap(5).Children(func() {
							ui.Row(c).Gap(2.5).Children(func() {
								ui.Box(c).Size(4, 4).Radius(2).Background(ui.Hex("#FF5F56"))
								ui.Box(c).Size(4, 4).Radius(2).Background(ui.Hex("#FFBD2E"))
								ui.Box(c).Size(4, 4).Radius(2).Background(ui.Hex("#27C93F"))
							})
							ui.Box(c).FillWidth().Height(4).Radius(2).Background(accent)
							ui.Box(c).FillWidth().Height(3.5).Radius(2).Background(lineSub)
							ui.Box(c).FillWidth().Height(3.5).Radius(2).Background(lineSub)
						})
						// 迷你主内容卡片网格
						ui.Column(c).Grow(1).FillHeight().Padding(8, 8).Gap(6).Children(func() {
							ui.Box(c).Width(42).Height(4.5).Radius(2).Background(lineMain)
							ui.Row(c).FillWidth().Gap(5).Children(func() {
								for range 3 {
									ui.Box(c).Grow(1).Basis(0).Height(26).Radius(4).Background(cardBg)
								}
							})
							ui.Row(c).FillWidth().Gap(5).Children(func() {
								for range 3 {
									ui.Box(c).Grow(1).Basis(0).Height(22).Radius(4).Background(cardBg)
								}
							})
						})
					})
					// 迷你底部播放条 + 玫瑰进度线
					ui.Column(c).FillWidth().Height(15).Background(barBg).Padding(3, 8).Justify(ui.SpaceBetween).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
							ui.Box(c).Width(28).Height(3).Radius(1.5).Background(lineMain)
							ui.Box(c).Size(5, 5).Radius(2.5).Background(accent)
						})
						ui.Box(c).FillWidth().Height(2).Radius(1).Background(accent.Alpha(0.75))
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
			themeCard.Children(func() {
				for _, opt := range themeOpts {
					active := a.themePref == opt.id
					col := ui.Column(c.Key("theme-"+opt.id)).Grow(1).Basis(0).AlignItems(ui.Center).Gap(9).
						Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(opt.label).Checked(active)
					col.Children(func() {
						preview := ui.Box(c).FillWidth().Height(96).Radius(10).Clip()
						idleBorder := pal.Border
						if !pal.Dark {
							idleBorder = ui.RGBA(15, 23, 42, 0.13)
						}
						if active {
							preview.Border(2, pal.Accent)
						} else if col.Hovered() {
							preview.Border(1.5, pal.TextMuted.Alpha(0.55))
						} else {
							preview.Border(1, idleBorder)
						}
						preview.Children(func() {
							switch opt.id {
							case "dark":
								renderMiniDesktop(true)
							case "light":
								renderMiniDesktop(false)
							default:
								ui.Row(c).Fill().Children(func() {
									ui.Box(c).Grow(1).Basis(0).FillHeight().Clip().Children(func() {
										renderMiniDesktop(true)
									})
									ui.Box(c).Grow(1).Basis(0).FillHeight().Clip().Children(func() {
										renderMiniDesktop(false)
									})
								})
							}
						})
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							radio := ui.Box(c).Size(16, 16).Radius(8).AlignItems(ui.Center).Justify(ui.Center)
							if active {
								radio.Background(pal.Accent).Children(func() {
									ui.Icon(c, iconCheck).Size(10, 10).TextColor(colorWhite)
								})
							} else {
								radio.Border(1.5, pal.TextMuted.Alpha(0.45))
							}
							fg := pal.TextSecondary
							w := 500
							if active {
								fg = pal.Text
								w = 700
							}
							ui.Text(c, opt.title).FontSize(13).FontWeight(w).TextColor(fg).NoWrap()
						})
					})
					if col.Clicked() {
						a.applyThemePref(opt.id)
					}
				}
			})
		})

		// 3. 播放与音质（弹簧滑动音质分段 + 原生拨动开关）
		curQualPref := a.store.AudioQualityPref()
		qualValues := []int{bilibili.AudioQualityAuto, bilibili.AudioQuality192K, bilibili.AudioQuality132K, bilibili.AudioQuality64K}
		qualLabels := []string{"自动最高", "192K 高品质", "132K 标准", "64K 流畅"}
		qualIdx := 0
		for i, id := range qualValues {
			if id == curQualPref {
				qualIdx = i
				break
			}
		}
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "播放与音质").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
			playCard := ui.Column(c).FillWidth().Padding(16, 20).Gap(14)
			deskCardStyle(playCard, pal, 16)
			playCard.Children(func() {
				ui.Column(c).FillWidth().Gap(10).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, "默认偏好音质").FontSize(14).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, "「自动最高」在原视频支持且账号有权限时优先播放 Hi-Res 无损，播放时可随时单曲切换").
								FontSize(12).TextColor(pal.TextMuted)
						})
						deskSpringSegmented(c, "set-qual", qualLabels, qualIdx, pal, false, func(i int) {
							a.SetAudioQualityPref(qualValues[i])
						}).Width(380)
					})
				})

				ui.Box(c).FillWidth().Height(1).Background(pal.Border)

				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "原视频（MV）叠加歌词").FontSize(14).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, "B 站许多 MV 画面自带内嵌字幕，默认关闭以避免重影；观看 MV 时可按 L 键随时开关").
							FontSize(12).TextColor(pal.TextMuted)
					})
					if deskSwitch(c.Key("set-mv-lrc"), a.mvLyricsVisible, "原视频（MV）叠加歌词", pal) {
						a.SetMVLyricsVisible(!a.mvLyricsVisible)
					}
				})
			})
		})

		// 4. 桌面悬浮歌词（仅桌面端显示，macOS 分组设置行）
		if deskSupported {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "桌面悬浮歌词").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
				deskCard := ui.Column(c).FillWidth().Padding(16, 20).Gap(14)
				deskCardStyle(deskCard, pal, 16)
				deskCard.Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, "开启桌面悬浮歌词").FontSize(14).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, "置顶透明悬浮窗，悬停显示播控并支持自由拖拽位置").FontSize(12).TextColor(pal.TextMuted)
						})
						if deskSwitch(c.Key("set-desk-toggle"), a.deskCfg.Enabled, "桌面悬浮歌词", pal) {
							a.SetDeskEnabled(!a.deskCfg.Enabled)
						}
					})

					ui.Box(c).FillWidth().Height(1).Background(pal.Border)

					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
							ui.Text(c, "锁定鼠标穿透").FontSize(14).FontWeight(600).TextColor(pal.Text)
							ui.Text(c, "锁定后鼠标可直接穿透歌词窗操作底层窗口，悬停中央热区可随时解锁").FontSize(12).TextColor(pal.TextMuted)
						})
						if deskSwitch(c.Key("set-desk-lock"), a.deskCfg.Locked, "锁定鼠标穿透", pal) {
							a.SetDeskLocked(!a.deskCfg.Locked)
						}
					})

					ui.Box(c).FillWidth().Height(1).Background(pal.Border)

					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Text(c, "悬浮歌词字号").FontSize(14).FontWeight(600).TextColor(pal.Text)
						ui.Row(c).Padding(3).Radius(10).Background(pal.SurfaceRaised).AlignItems(ui.Center).Gap(4).Children(func() {
							minus := ui.ButtonBase(c.Key("set-desk-font-m")).Size(28, 28).Radius(7).AlignItems(ui.Center).Justify(ui.Center).
								FocusRing(false).Label("减小字号").Cursor(ui.CursorPointer)
							if minus.Hovered() {
								minus.Background(pal.Hover)
							}
							minus.Children(func() {
								ui.Text(c, "−").FontSize(15).FontWeight(700).TextColor(pal.Text)
							})
							if minus.Clicked() {
								a.SetDeskFontSize(a.deskCfg.FontSize - 2)
							}

							ui.Text(c, fmt.Sprintf("%.0f pt", a.deskCfg.FontSize)).FontSize(12.5).FontWeight(700).FontFeatures("tnum").
								TextColor(pal.Text).Width(52).TextAlign(ui.Center).NoWrap()

							plus := ui.ButtonBase(c.Key("set-desk-font-p")).Size(28, 28).Radius(7).AlignItems(ui.Center).Justify(ui.Center).
								FocusRing(false).Label("增大字号").Cursor(ui.CursorPointer)
							if plus.Hovered() {
								plus.Background(pal.Hover)
							}
							plus.Children(func() {
								ui.Text(c, "+").FontSize(15).FontWeight(700).TextColor(pal.Text)
							})
							if plus.Clicked() {
								a.SetDeskFontSize(a.deskCfg.FontSize + 2)
							}
						})
					})

					ui.Box(c).FillWidth().Height(1).Background(pal.Border)

					transIdx := 1
					if a.deskCfg.ShowTrans {
						transIdx = 0
					}
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
						ui.Text(c, "第二行显示内容").FontSize(14).FontWeight(600).TextColor(pal.Text)
						deskSpringSegmented(c, "set-desk-trans", []string{"优先显示翻译", "显示下一句"}, transIdx, pal, false, func(i int) {
							a.SetDeskShowTrans(i == 0)
						}).Width(220)
					})
				})
			})
		}

		// 5. 离线缓存与下载（可视化双色存储占用进度条 + 弹簧上限分段）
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
		tempColor := ui.Hex("#3B82F6")
		pinnedColor := ui.Hex("#10B981")

		capValues := []int64{512, 1024, 2048, 5120}
		capLabels := []string{"512 MB", "1 GB", "2 GB", "5 GB"}
		curMaxMB := a.store.CacheMaxMB()
		capIdx := 1
		for i, mb := range capValues {
			if mb == curMaxMB {
				capIdx = i
				break
			}
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Text(c, "离线缓存与下载").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
			cacheCard := ui.Column(c).FillWidth().Padding(16, 20).Gap(14)
			deskCardStyle(cacheCard, pal, 16)
			cacheCard.Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.End).Children(func() {
					ui.Text(c, "已用存储空间").FontSize(13.5).FontWeight(600).TextColor(pal.TextSecondary)
					ui.Row(c).AlignItems(ui.End).Gap(4).Children(func() {
						ui.Text(c, formatBytes(tempBytes+pinnedBytes)).FontSize(20).FontWeight(800).FontFeatures("tnum").TextColor(pal.Text)
						ui.Text(c, "/ "+formatBytes(maxBytes)).FontSize(12.5).FontFeatures("tnum").TextColor(pal.TextMuted).PaddingBottom(2)
					})
				})

				// 分段可视化存储条（蓝：临时流式缓存，绿：固定离线下载）
				bar := ui.Box(c).FillWidth().Height(10).Radius(5).Background(pal.SurfaceRaised).Clip()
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

				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(18).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
							ui.Box(c).Size(8, 8).Radius(4).Background(tempColor)
							ui.Text(c, fmt.Sprintf("临时流式缓存 %s", formatBytes(tempBytes))).FontSize(12.5).FontFeatures("tnum").TextColor(pal.TextSecondary)
						})
						ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
							ui.Box(c).Size(8, 8).Radius(4).Background(pinnedColor)
							ui.Text(c, fmt.Sprintf("固定离线下载 %d 首 · %s", pinnedCount, formatBytes(pinnedBytes))).FontSize(12.5).FontFeatures("tnum").TextColor(pal.TextSecondary)
						})
					})
					clrBtn := ui.ButtonBase(c.Key("cache-clear-temp")).Height(30).Padding(0, 12).Radius(8).
						AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("清空临时缓存").Disabled(tempBytes == 0).Cursor(ui.CursorPointer)
					clrBg := pal.SurfaceRaised
					clrFg := pal.Danger
					if tempBytes == 0 {
						clrFg = pal.TextMuted.Alpha(0.55)
					} else if clrBtn.Hovered() {
						clrBg = pal.Danger.Alpha(0.14)
					}
					clrBtn.Background(clrBg).Children(func() {
						ui.Text(c, "清空临时缓存").FontSize(12).FontWeight(600).TextColor(clrFg).NoWrap()
					})
					if clrBtn.Clicked() {
						a.ClearTempCache()
					}
				})

				ui.Box(c).FillWidth().Height(1).Background(pal.Border)

				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, "临时缓存上限").FontSize(14).FontWeight(600).TextColor(pal.Text)
						ui.Text(c, "超出上限自动淘汰最久未听曲目，永不清理手动下载的离线歌曲").FontSize(12).TextColor(pal.TextMuted)
					})
					deskSpringSegmented(c, "cache-cap", capLabels, capIdx, pal, false, func(i int) {
						a.SetCacheMaxMB(capValues[i])
					}).Width(300)
				})
			})
		})

		// 6. WebDAV 多端同步卡片
		a.renderWebDAVSettingsCard(c, pal)

		// 7. 软件更新卡片（仅桌面端显示，移动端位于二级设置页）
		if !a.isMobileLayout(c) {
			a.renderDesktopUpdateSettingsCard(c, pal)
		}

		// 8. 快捷键速查卡（双列键帽徽标，仅桌面端显示）
		if !a.isMobileLayout(c) {
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				ui.Text(c, "常用快捷键").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
				keyCard := ui.Column(c).FillWidth().Padding(16, 20).Gap(12)
				deskCardStyle(keyCard, pal, 16)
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
				keyCard.Children(func() {
					ui.Grid(c).FillWidth().Columns(2).Gap(12).Children(func() {
						for _, sc := range shortcuts {
							ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(10).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Gap(4).MinWidth(62).Children(func() {
									for _, k := range sc.keys {
										deskKeycap(c, k, pal)
									}
								})
								ui.Text(c, sc.desc).FontSize(12.5).TextColor(pal.TextSecondary).SingleLine()
							})
						}
					})
				})
			})
		}
	})
}

func (a *App) renderWebDAVSettingsCard(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	busy := a.webdavBusy
	statusText := a.webdavStatus
	statusErr := a.webdavStatusErr
	a.dataMu.RUnlock()

	savedCfg := a.store.WebDAVConfig()

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "WebDAV 多端同步").FontSize(12.5).FontWeight(700).TextColor(pal.TextMuted).PaddingLeft(4)
		card := ui.Column(c).FillWidth().Padding(16, 20).Gap(14)
		deskCardStyle(card, pal, 16)
		card.Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, "开启自动同步").FontSize(14).FontWeight(600).TextColor(pal.Text)
					ui.Text(c, "同步自建歌单、我喜欢的音乐、最近播放与歌词偏移（兼容坚果云、Alist、Nextcloud、NAS；绝不上传 B 站登录态）").
						FontSize(12).TextColor(pal.TextMuted)
				})
				if deskSwitch(c.Key("wd-auto"), a.webdavAutoSync, "WebDAV 自动同步", pal) {
					a.ToggleWebDAVAutoSync()
				}
			})

			ui.Box(c).FillWidth().Height(1).Background(pal.Border)

			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "服务器地址").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(74).NoWrap()
					ui.TextInput(c.Key("wd-endpoint"), &a.webdavEndpoint).Placeholder("例如 https://dav.jianguoyun.com/dav/").Grow(1)
				})
				if a.isMobileLayout(c) {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "用户名").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(74).NoWrap()
						ui.TextInput(c.Key("wd-user"), &a.webdavUsername).Placeholder("账号或邮箱").Grow(1)
					})
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "密码").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(74).NoWrap()
						ui.TextInput(c.Key("wd-pass"), &a.webdavPassword).Password().Placeholder("应用专用密码").Grow(1)
					})
				} else {
					ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "用户名").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(74).NoWrap()
						ui.TextInput(c.Key("wd-user"), &a.webdavUsername).Placeholder("账号或邮箱").Grow(1)
						ui.Text(c, "密码").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(40).NoWrap()
						ui.TextInput(c.Key("wd-pass"), &a.webdavPassword).Password().Placeholder("应用专用密码").Grow(1)
					})
				}
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "远端目录").FontSize(12.5).FontWeight(500).TextColor(pal.TextSecondary).Width(74).NoWrap()
					ui.TextInput(c.Key("wd-dir"), &a.webdavRemoteDir).Placeholder("/MyBilibili").Grow(1)
					if ui.Button(c.Key("wd-save"), "保存配置").Clicked() {
						a.SaveWebDAVSettings()
					}
				})
			})

			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				syncLbl := "立即双向同步"
				if busy {
					syncLbl = "正在同步…"
				}
				if ui.PrimaryButton(c.Key("wd-sync"), syncLbl).Disabled(busy).Clicked() {
					a.RunWebDAVSync("sync", false)
				}
				if ui.Button(c.Key("wd-test"), "测试连接").Disabled(busy).Clicked() {
					a.TestWebDAVConnection()
				}
				if ui.Button(c.Key("wd-push"), "上传覆盖云端").Disabled(busy).Clicked() {
					a.RunWebDAVSync("push", false)
				}
				if ui.Button(c.Key("wd-pull"), "从云端恢复").Disabled(busy).Clicked() {
					a.RunWebDAVSync("pull", false)
				}
			})

			if !savedCfg.LastSyncAt.IsZero() || statusText != "" {
				ui.Row(c).FillWidth().Gap(14).AlignItems(ui.Center).Wrap().Children(func() {
					if !savedCfg.LastSyncAt.IsZero() {
						ui.Text(c, "上次同步："+savedCfg.LastSyncAt.Local().Format("2006-01-02 15:04:05")).
							FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted)
					}
					if statusText != "" {
						stColor := ui.Hex("#16A34A")
						if pal.Dark {
							stColor = ui.Hex("#34D399")
						}
						if statusErr {
							stColor = pal.Danger
						}
						ui.Text(c, statusText).FontSize(12).FontWeight(500).TextColor(stColor)
					}
				})
			}
		})
	})
}

func (a *App) applyThemePref(mode string) {
	a.themePref = mode
	switch mode {
	case "light":
		a.darkMode = false
	case "dark":
		a.darkMode = true
	default:
		if !a.isHeadless {
			a.darkMode = mygo.Theme.IsDark()
		}
	}
	_ = a.store.SetThemeMode(mode)
	a.invalidate()
}
