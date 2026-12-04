package app

import (
	"fmt"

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

	// 直达栏：支持直接粘贴 B 站视频链接或 BV 号展开多 P / 立即播放
	ui.Row(c).FillWidth().Padding(10, 14).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(10).AlignItems(ui.Center).Children(func() {
		inp := ui.TextInput(c.Key("direct-bv"), &a.directLinkInput).Placeholder("粘贴 B 站视频链接 / BV 号（自动展开多 P），或直接输入歌名搜索…").Grow(1)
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

func (a *App) renderTrackCard(c *ui.Context, pal Palette, snap player.Snapshot, tr bilibili.Track, list []bilibili.Track, idx int) {
	isCurrent := snap.Track != nil && snap.Track.Key() == tr.Key()
	border := pal.Border
	if isCurrent {
		border = pal.Accent
	}
	bmp, _ := a.getCover(tr.CoverURL)

	card := ui.Column(c.Key(fmt.Sprintf("card-%d-%s", idx, tr.Key()))).FillWidth().MinWidth(0).Padding(10).Radius(12).
		Background(pal.Card).Border(1, border).Gap(8).Cursor(ui.CursorPointer)
	if card.Hovered() {
		card.Background(pal.CardHover)
	}
	card.Children(func() {
		ui.Box(c).FillWidth().Height(120).Radius(8).Clip().Background(pal.Sidebar).Children(func() {
			if bmp != nil {
				ui.Image(c, bmp).Fill().Fit(ui.Cover)
			} else {
				ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, "♪").FontSize(26).TextColor(pal.TextMuted)
				})
			}
			// 右下角时长与多 P 徽标
			badge := formatSeconds(tr.Duration)
			if tr.TotalPages > 1 {
				badge = fmt.Sprintf("%dP · %s", tr.TotalPages, badge)
			}
			ui.Box(c).Absolute().Right(6).Bottom(6).Padding(2, 6).Radius(4).Background(ui.Hex("#000000").Alpha(0.72)).Children(func() {
				ui.Text(c, badge).FontSize(10).FontFeatures("tnum").TextColor(colorWhite).NoWrap()
			})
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
					a.OpenVideoDetail(tr.BVID)
				}
			}
		})
	})
	if card.Clicked() {
		a.player.PlayQueue(list, idx)
	}
}

func (a *App) renderSearchPage(c *ui.Context, pal Palette, snap player.Snapshot) {
	a.dataMu.RLock()
	results := append([]bilibili.Track(nil), a.searchResults...)
	loading := a.searchLoading
	errMsg := a.searchErr
	a.dataMu.RUnlock()

	ui.Text(c, "搜索").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)

	ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
		sf := ui.SearchField(c.Key("main-search"), &a.searchInput).Placeholder("搜歌名、歌手、翻唱、现场 Live，或粘贴 BV 号…").Grow(1)
		if sf.Submitted() {
			a.RunSearch(a.searchInput)
		}
		if ui.PrimaryButton(c.Key("main-search-go"), "搜索").Clicked() {
			a.RunSearch(a.searchInput)
		}
	})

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
					if ui.Button(c.Key(fmt.Sprintf("desk-shist-%d-%s", i, kw)), kw).Clicked() {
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
		ui.Text(c, "输入歌名、歌手或 B 站视频链接开始搜索").FontSize(14).TextColor(pal.TextMuted)
		return
	}

	a.renderTrackList(c, pal, snap, results, "")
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
		ui.Column(c).FillWidth().Padding(36).Radius(14).Background(pal.Card).Border(1, pal.Border).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Icon(c, iconDownload).Size(32, 32).TextColor(pal.TextMuted)
			ui.Text(c, "还没有离线下载的歌曲").FontSize(16).FontWeight(700).TextColor(pal.Text)
			ui.Text(c, "在任意歌曲列表或全屏播放页点击下载图标，即可把完整音频保存到本地随时离线播放").FontSize(13).TextColor(pal.TextMuted)
		})
		return
	}

	ui.Column(c).FillWidth().Gap(3).Children(func() {
		for i, it := range items {
			tr := it.track
			isCurrent := snap.Track != nil && snap.Track.Key() == tr.Key()
			bg := ui.Color{}
			titleColor := pal.Text
			if isCurrent {
				bg = pal.AccentSoft
				titleColor = pal.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)

			row := ui.Row(c.Key(fmt.Sprintf("dl-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 12).Radius(10).
				Background(bg).AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
			if !isCurrent && row.Hovered() {
				row.Background(pal.Hover)
			}
			row.Children(func() {
				ui.Text(c, fmt.Sprintf("%d", i+1)).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).Width(32).NoWrap().TextAlign(ui.End)

				ui.Box(c).Width(46).Height(34).Radius(6).Clip().Background(pal.Sidebar).Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					}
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
		ui.Column(c).FillWidth().Padding(32).Radius(14).Background(pal.Card).Border(1, pal.Border).AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Text(c, "尚未登录 B 站账号").FontSize(18).Bold().TextColor(pal.Text)
			ui.Text(c, "扫码登录后即可同步你的个人收藏夹、订阅合集和稍后再看，并解锁大会员高音质").FontSize(13).TextColor(pal.TextMuted)
			if ui.PrimaryButton(c.Key("bili-page-login"), "扫码登录").Clicked() {
				a.OpenLoginModal()
			}
		})
		return
	}

	ui.Row(c).Gap(8).Children(func() {
		tabs := []string{
			fmt.Sprintf("我的收藏夹 (%d)", len(folders)),
			fmt.Sprintf("订阅与合集 (%d)", len(collected)),
			fmt.Sprintf("稍后再看 (%d)", len(toView)),
		}
		for i, lbl := range tabs {
			switchTab := func(target int) {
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
			}
			if i == tab {
				if ui.PrimaryButton(c.Key(fmt.Sprintf("bf-tab-%d", i)), lbl).Clicked() {
					switchTab(i)
				}
			} else {
				if ui.Button(c.Key(fmt.Sprintf("bf-tab-%d", i)), lbl).Clicked() {
					switchTab(i)
				}
			}
		}
	})

	if tab == 2 {
		a.renderTrackCollectionPage(c, pal, snap, "稍后再看", fmt.Sprintf("共 %d 条视频", len(toView)), toView, "")
		return
	}

	listFolders := folders
	if tab == 1 {
		listFolders = collected
	}

	// 收藏夹/合集快捷胶囊栏
	ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
		for _, f := range listFolders {
			lbl := fmt.Sprintf("%s (%d)", f.Title, f.MediaCount)
			if f.ID == activeID {
				if ui.PrimaryButton(c.Key(fmt.Sprintf("fld-%d", f.ID)), lbl).Clicked() {
					a.LoadBiliFolder(f.ID, f.Title, f.IsSeason, true)
				}
			} else {
				if ui.Button(c.Key(fmt.Sprintf("fld-%d", f.ID)), lbl).Clicked() {
					a.LoadBiliFolder(f.ID, f.Title, f.IsSeason, true)
				}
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

	ui.Row(c).FillWidth().Padding(18).Radius(14).Background(pal.Card).Border(1, pal.Border).Gap(18).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Width(180).Height(112).Radius(10).Clip().Background(pal.Sidebar).Children(func() {
			if bmp != nil {
				ui.Image(c, bmp).Fill().Fit(ui.Cover)
			}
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
			isCurrent := snap.Track != nil && snap.Track.Key() == tr.Key()
			bg := ui.Color{}
			titleColor := pal.Text
			if isCurrent {
				bg = pal.AccentSoft
				titleColor = pal.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)

			row := ui.Row(c.Key(fmt.Sprintf("tr-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 12).Radius(10).
				Background(bg).AlignItems(ui.Center).Gap(12).Cursor(ui.CursorPointer)
			if !isCurrent && row.Hovered() {
				row.Background(pal.Hover)
			}
			row.Children(func() {
				ui.Text(c, fmt.Sprintf("%d", i+1)).FontSize(12).FontFeatures("tnum").TextColor(pal.TextMuted).Width(32).NoWrap().TextAlign(ui.End)

				ui.Box(c).Width(46).Height(34).Radius(6).Clip().Background(pal.Sidebar).Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					}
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
							a.OpenVideoDetail(tr.BVID)
						}
					} else if tr.TotalPages == 0 && tr.Duration >= 10*60 {
						if pillBadge(c.Key(fmt.Sprintf("tr-p-%d", i)), "分P", "展开视频分 P", false, pal.TextSecondary, pal.Canvas) {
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
						a.showToast("已离线下载，可在左侧离线下载页管理")
					}
				} else {
					if iconButton(c.Key(fmt.Sprintf("tr-dl-%d", i)), iconDownload, 14, pal.TextMuted, "离线下载").Clicked() {
						a.DownloadTrack(tr)
					}
				}

				if iconButton(c.Key(fmt.Sprintf("tr-next-%d", i)), iconNextAdd, 14, pal.TextMuted, "下一首播放").Clicked() {
					a.player.EnqueueNext(tr)
					a.showToast("已加入下一首播放")
				}
				if iconButton(c.Key(fmt.Sprintf("tr-addpl-%d", i)), iconPlus, 14, pal.TextMuted, "添加到歌单").Clicked() {
					tCopy := tr
					a.addToPlTrack = &tCopy
					a.addToPlModalOpen = true
				}
				if localPlaylistID != "" {
					if iconButton(c.Key(fmt.Sprintf("tr-del-%d", i)), iconTrash, 14, pal.TextMuted, "从歌单移除").Clicked() {
						_ = a.store.RemoveTrackFromPlaylist(localPlaylistID, tr.Key())
					}
				}
			})
			if row.Clicked() {
				a.player.PlayQueue(tracks, i)
			}
		}
	})
}

func (a *App) renderSettingsPage(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	user := a.user
	a.dataMu.RUnlock()

	ui.Text(c, "外观与设置").FontSize(26).FontWeight(800).LetterSpacing(-0.3).TextColor(pal.Text)

	// B 站账号置顶卡片（含真实圆形头像）
	ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
		ui.Text(c, "B 站账号").FontSize(16).FontWeight(700).TextColor(pal.Text)
		var avatarBmp *ui.Bitmap
		if user != nil && user.Avatar != "" {
			avatarBmp, _ = a.getCover(user.Avatar)
		}
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Box(c).Size(44, 44).Radius(22).Clip().Background(pal.Hover).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					if avatarBmp != nil {
						ui.Image(c, avatarBmp).Fill().Fit(ui.Cover)
					} else {
						col := pal.TextSecondary
						if user != nil {
							col = pal.Accent
						}
						ui.Icon(c, iconUser).Size(20, 20).TextColor(col)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					if user != nil {
						ui.Text(c, user.Name).FontSize(15).Bold().TextColor(pal.Text).SingleLine()
						sub := "已启用个人收藏夹同步与账号对应音质"
						if user.VIPLabel != "" {
							sub = user.VIPLabel + " · 已启用收藏夹同步与账号对应音质"
						}
						ui.Text(c, sub).FontSize(12).TextColor(pal.TextMuted).SingleLine()
					} else {
						ui.Text(c, "游客模式").FontSize(15).Bold().TextColor(pal.Text)
						ui.Text(c, "可直接搜索和试听；登录后可同步收藏夹并解锁高音质").FontSize(12.5).TextColor(pal.TextSecondary)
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
	})

	// 外观主题设置卡片
	ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
		ui.Text(c, "界面主题").FontSize(16).FontWeight(700).TextColor(pal.Text)
		ui.Row(c).Gap(10).Children(func() {
			modes := []struct {
				id    string
				label string
			}{
				{"dark", "深色主题"},
				{"light", "浅色主题"},
				{"system", "跟随系统"},
			}
			for _, m := range modes {
				if a.themePref == m.id {
					if ui.PrimaryButton(c.Key("theme-"+m.id), m.label).Clicked() {
						a.applyThemePref(m.id)
					}
				} else {
					if ui.Button(c.Key("theme-"+m.id), m.label).Clicked() {
						a.applyThemePref(m.id)
					}
				}
			}
		})
	})

	// 播放与音质设置卡片
	curQualPref := a.store.AudioQualityPref()
	ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(14).Children(func() {
		ui.Text(c, "播放与音质").FontSize(16).FontWeight(700).TextColor(pal.Text)

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "默认偏好音质：").FontSize(13).TextColor(pal.TextSecondary).NoWrap()
				qualOpts := []struct {
					id    int
					label string
				}{
					{bilibili.AudioQualityAuto, "自动最高"},
					{bilibili.AudioQuality192K, "192K 高品质"},
					{bilibili.AudioQuality132K, "132K 标准"},
					{bilibili.AudioQuality64K, "64K 流畅"},
				}
				for _, opt := range qualOpts {
					if curQualPref == opt.id {
						if ui.PrimaryButton(c.Key(fmt.Sprintf("set-qual-%d", opt.id)), opt.label).Clicked() {
							a.SetAudioQualityPref(opt.id)
						}
					} else {
						if ui.Button(c.Key(fmt.Sprintf("set-qual-%d", opt.id)), opt.label).Clicked() {
							a.SetAudioQualityPref(opt.id)
						}
					}
				}
			})
			ui.Text(c, "「自动最高」在原视频支持且账号有权限时优先播放 Hi-Res 无损；听歌时也可以点击底部栏或播放页左上角音质标随时切换单曲音质").
				FontSize(12).TextColor(pal.TextMuted)
		})

		ui.Box(c).FillWidth().Height(1).Background(pal.Border)

		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, "原视频（MV）叠加歌词").FontSize(14).FontWeight(600).TextColor(pal.Text)
				ui.Text(c, "B 站许多 MV 画面本身带有字幕，默认关闭以避免重影；观看 MV 时也可以点击右上角「歌词」按钮或按 L 键随时开关").
					FontSize(12.5).TextColor(pal.TextMuted)
			})
			if a.mvLyricsVisible {
				if ui.PrimaryButton(c.Key("set-mv-lrc"), "已开启（点击隐藏）").Clicked() {
					a.SetMVLyricsVisible(false)
				}
			} else {
				if ui.Button(c.Key("set-mv-lrc"), "已隐藏（点击开启）").Clicked() {
					a.SetMVLyricsVisible(true)
				}
			}
		})
	})

	// 桌面悬浮歌词设置卡片（仅桌面端显示）
	if deskSupported {
		ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Text(c, "桌面悬浮歌词").FontSize(16).FontWeight(700).TextColor(pal.Text)
					ui.Text(c, "置顶透明悬浮窗，悬停显示播控并支持拖拽，锁定后鼠标穿透不遮挡其他窗口").FontSize(12.5).TextColor(pal.TextMuted)
				})
				if a.deskCfg.Enabled {
					if ui.PrimaryButton(c.Key("set-desk-toggle"), "关闭桌面歌词").Clicked() {
						a.SetDeskEnabled(false)
					}
				} else {
					if ui.Button(c.Key("set-desk-toggle"), "开启桌面歌词").Clicked() {
						a.SetDeskEnabled(true)
					}
				}
			})

			ui.Row(c).Gap(10).AlignItems(ui.Center).Wrap().Children(func() {
				lockLbl := "锁定鼠标穿透"
				if a.deskCfg.Locked {
					lockLbl = "已锁定穿透（点击解锁）"
					if ui.PrimaryButton(c.Key("set-desk-lock"), lockLbl).Clicked() {
						a.SetDeskLocked(false)
					}
				} else {
					if ui.Button(c.Key("set-desk-lock"), lockLbl).Clicked() {
						a.SetDeskLocked(true)
					}
				}

				if ui.Button(c.Key("set-desk-font-m"), "字号 -").Clicked() {
					a.SetDeskFontSize(a.deskCfg.FontSize - 2)
				}
				ui.Text(c, fmt.Sprintf("当前字号 %.0f", a.deskCfg.FontSize)).FontSize(12.5).FontFeatures("tnum").TextColor(pal.TextSecondary)
				if ui.Button(c.Key("set-desk-font-p"), "字号 +").Clicked() {
					a.SetDeskFontSize(a.deskCfg.FontSize + 2)
				}

				transLbl := "第二行：显示下一句"
				if a.deskCfg.ShowTrans {
					transLbl = "第二行：优先显示翻译"
					if ui.PrimaryButton(c.Key("set-desk-trans"), transLbl).Clicked() {
						a.SetDeskShowTrans(false)
					}
				} else {
					if ui.Button(c.Key("set-desk-trans"), transLbl).Clicked() {
						a.SetDeskShowTrans(true)
					}
				}
			})
		})
	}

	// 离线缓存与下载设置卡片
	ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
		ui.Text(c, "离线缓存与下载").FontSize(16).FontWeight(700).TextColor(pal.Text)
		if a.cacheMgr != nil {
			st := a.cacheMgr.Stats()
			ui.Text(c, fmt.Sprintf("临时流式缓存：已用 %s / 上限 %s（听过的歌曲自动分段缓存，超出上限时自动清理最久未听曲目）",
				formatBytes(st.TempBytes), formatBytes(st.MaxBytes))).FontSize(12.5).TextColor(pal.TextSecondary)
			ui.Text(c, fmt.Sprintf("固定离线下载：%d 首 · 共占用 %s（手动下载的歌曲永久保存，不会被自动清理）",
				st.PinnedCount, formatBytes(st.PinnedBytes))).FontSize(12.5).TextColor(pal.TextSecondary)
		}
		curMaxMB := a.store.CacheMaxMB()
		ui.Row(c).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Text(c, "临时缓存上限：").FontSize(13).TextColor(pal.TextSecondary)
			caps := []struct {
				mb    int64
				label string
			}{
				{512, "512 MB"},
				{1024, "1 GB"},
				{2048, "2 GB"},
				{5120, "5 GB"},
			}
			for _, capOpt := range caps {
				if curMaxMB == capOpt.mb {
					if ui.PrimaryButton(c.Key("cache-cap-"+capOpt.label), capOpt.label).Clicked() {
						a.SetCacheMaxMB(capOpt.mb)
					}
				} else {
					if ui.Button(c.Key("cache-cap-"+capOpt.label), capOpt.label).Clicked() {
						a.SetCacheMaxMB(capOpt.mb)
					}
				}
			}
			if ui.Button(c.Key("cache-clear-temp"), "清空临时缓存").Clicked() {
				a.ClearTempCache()
			}
		})
	})

	// WebDAV 多端同步卡片
	a.renderWebDAVSettingsCard(c, pal)

	// 快捷键提示卡片（仅桌面端显示）
	if !a.isMobileLayout(c) {
		ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(8).Children(func() {
			ui.Text(c, "常用快捷键").FontSize(16).FontWeight(700).TextColor(pal.Text)
			ui.Text(c, "空格键：播放 / 暂停").FontSize(13).TextColor(pal.TextSecondary)
			ui.Text(c, "M 键：一键切换 纯音频 / 原视频（MV）").FontSize(13).TextColor(pal.TextSecondary)
			ui.Text(c, "L 键：原视频（MV）界面显示 / 隐藏叠加歌词").FontSize(13).TextColor(pal.TextSecondary)
			ui.Text(c, "[ / ] 键：歌词时间轴提前 / 延后 0.5 秒（按单曲记住）").FontSize(13).TextColor(pal.TextSecondary)
			ui.Text(c, "Esc 键：退出全屏或关闭弹窗").FontSize(13).TextColor(pal.TextSecondary)
		})
	}
}

func (a *App) renderWebDAVSettingsCard(c *ui.Context, pal Palette) {
	a.dataMu.RLock()
	busy := a.webdavBusy
	statusText := a.webdavStatus
	statusErr := a.webdavStatusErr
	a.dataMu.RUnlock()

	savedCfg := a.store.WebDAVConfig()

	ui.Column(c).FillWidth().Padding(18).Radius(12).Background(pal.Card).Border(1, pal.Border).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(16).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, "WebDAV 多端同步").FontSize(16).FontWeight(700).TextColor(pal.Text)
				ui.Text(c, "同步自建歌单、我喜欢的音乐、最近播放与歌词偏移（兼容坚果云、Alist、Nextcloud、NAS；绝不上传 B 站登录态）").
					FontSize(12.5).TextColor(pal.TextMuted)
			})
			if a.webdavAutoSync {
				if ui.PrimaryButton(c.Key("wd-auto"), "已开启自动同步").Clicked() {
					a.ToggleWebDAVAutoSync()
				}
			} else {
				if ui.Button(c.Key("wd-auto"), "开启自动同步").Clicked() {
					a.ToggleWebDAVAutoSync()
				}
			}
		})

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "服务器地址").FontSize(12.5).TextColor(pal.TextSecondary).Width(78).NoWrap()
				ui.TextInput(c.Key("wd-endpoint"), &a.webdavEndpoint).Placeholder("例如 https://dav.jianguoyun.com/dav/").Grow(1)
			})
			if a.isMobileLayout(c) {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "用户名").FontSize(12.5).TextColor(pal.TextSecondary).Width(78).NoWrap()
					ui.TextInput(c.Key("wd-user"), &a.webdavUsername).Placeholder("账号或邮箱").Grow(1)
				})
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "密码").FontSize(12.5).TextColor(pal.TextSecondary).Width(78).NoWrap()
					ui.TextInput(c.Key("wd-pass"), &a.webdavPassword).Password().Placeholder("应用专用密码").Grow(1)
				})
			} else {
				ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "用户名").FontSize(12.5).TextColor(pal.TextSecondary).Width(78).NoWrap()
					ui.TextInput(c.Key("wd-user"), &a.webdavUsername).Placeholder("账号或邮箱").Grow(1)
					ui.Text(c, "密码").FontSize(12.5).TextColor(pal.TextSecondary).Width(42).NoWrap()
					ui.TextInput(c.Key("wd-pass"), &a.webdavPassword).Password().Placeholder("应用专用密码").Grow(1)
				})
			}
			ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "远端目录").FontSize(12.5).TextColor(pal.TextSecondary).Width(78).NoWrap()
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
					stColor := pal.Accent
					if statusErr {
						stColor = pal.Danger
					}
					ui.Text(c, statusText).FontSize(12).TextColor(stColor)
				}
			})
		}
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
