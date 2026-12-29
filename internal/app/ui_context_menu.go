package app

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/player"
)

var nativeShareSupported = runtime.GOOS != "linux"

type trackMenuOptions struct {
	onPlay          func()
	localPlaylistID string
	queueIndex      int // >= 0 表示待播队列抽屉中的条目，-1 表示非队列列表
	inDownloads     bool
	hideDetailNav   bool
}

func bilibiliVideoURL(bvid string, page int) string {
	bvid = strings.TrimSpace(bvid)
	if bvid == "" {
		return ""
	}
	if page > 1 {
		return fmt.Sprintf("https://www.bilibili.com/video/%s?p=%d", bvid, page)
	}
	return "https://www.bilibili.com/video/" + bvid
}

func (a *App) copyTextWithToast(text, toastMsg string) {
	if text == "" {
		return
	}
	if !a.isHeadless {
		mygo.Clipboard.WriteText(text)
	}
	if toastMsg != "" {
		a.showToast(toastMsg)
	}
}

// buildTrackContextMenu 为桌面端所有曲目行、发现卡片与队列条目构建统一的原生右键上下文菜单。
// 菜单构建回调仅在右键打开时按需读取最新状态，不给列表行引入额外响应式信号订阅。
func (a *App) buildTrackContextMenu(m *ui.Menu, tr bilibili.Track, opts trackMenuOptions) {
	playNow := func() {
		if opts.onPlay != nil {
			opts.onPlay()
			return
		}
		a.player.PlayQueue([]bilibili.Track{tr}, 0)
	}

	m.Item("立即播放").OnClick(playNow)
	if opts.queueIndex < 0 {
		m.Item("下一首播放").OnClick(func() {
			a.player.EnqueueNext(tr)
			a.showToast("已加入下一首播放")
		})
	}
	m.Item("看原视频 / MV").OnClick(func() {
		if opts.queueIndex >= 0 {
			a.queueDrawerOpen.Set(false)
		}
		playNow()
		a.setVideoModeWithWindow(player.VideoTheater)
	})

	m.Separator()

	if a.store.IsFavoriteTrack(tr) {
		m.Item("取消喜欢").OnClick(func() {
			a.RequestToggleFavorite(tr)
		})
	} else {
		m.Item("喜欢").OnClick(func() {
			a.RequestToggleFavorite(tr)
		})
	}

	playlists := a.store.Playlists()
	if len(playlists) > 0 {
		m.Submenu("添加到歌单", func(sub *ui.Menu) {
			for _, pl := range playlists {
				plID, plName := pl.ID, pl.Name
				sub.Item(plName).OnClick(func() {
					if opts.queueIndex >= 0 {
						a.queueDrawerOpen.Set(false)
					}
					a.RequestAddTrackToPlaylist(plID, plName, tr)
				})
			}
			sub.Separator()
			sub.Item("新建歌单并添加…").OnClick(func() {
				if opts.queueIndex >= 0 {
					a.queueDrawerOpen.Set(false)
				}
				a.openAddToPlaylistModal(tr)
			})
		})
	} else {
		m.Item("添加到歌单…").OnClick(func() {
			if opts.queueIndex >= 0 {
				a.queueDrawerOpen.Set(false)
			}
			a.openAddToPlaylistModal(tr)
		})
	}

	m.Separator()

	m.Item("编辑歌名 / 歌手…").OnClick(func() {
		if opts.queueIndex >= 0 {
			a.queueDrawerOpen.Set(false)
		}
		a.OpenEditTrackMeta(tr)
	})

	pct, downloadBusy := a.downloadPct(tr.Key())
	isPinned := !downloadBusy && a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key())
	if downloadBusy {
		m.Item(fmt.Sprintf("正在离线下载 (%d%%)", pct)).Disabled(true)
	} else if !isPinned && !opts.inDownloads {
		m.Item("离线下载").OnClick(func() {
			a.DownloadTrack(tr)
		})
	}

	if tr.BVID != "" {
		if !opts.hideDetailNav {
			detailLabel := "查看视频详情"
			if pages := a.peekTrackTotalPages(tr); pages > 1 {
				detailLabel = fmt.Sprintf("查看全部 %dP 分集", pages)
			}
			m.Item(detailLabel).OnClick(func() {
				if opts.queueIndex >= 0 {
					a.queueDrawerOpen.Set(false)
				}
				a.OpenVideoDetail(tr.BVID)
			})
		}
		videoURL := bilibiliVideoURL(tr.BVID, tr.Page)
		m.Item("复制 B 站链接").OnClick(func() {
			a.copyTextWithToast(videoURL, "已复制视频链接")
		})
		if nativeShareSupported {
			m.Item("分享…").OnClick(func() {
				meta := a.resolveTrackDisplayRaw(tr)
				shareText := meta.Title
				if meta.Artist != "" {
					shareText += " - " + meta.Artist
				}
				a.ShareContent(meta.Title, shareText, videoURL)
			})
		}
		m.Item("在浏览器中打开").OnClick(func() {
			a.openExternalURL(videoURL, "已在浏览器打开 B 站视频")
		})
	}

	// 所有破坏性操作统一沉底，并用分隔线与常规菜单项隔离以防误触。
	if opts.localPlaylistID != "" || isPinned || opts.queueIndex >= 0 {
		m.Separator()
		if opts.localPlaylistID != "" {
			plID := opts.localPlaylistID
			m.Item("从当前歌单移除").Danger().OnClick(func() {
				if err := a.store.RemoveTrackFromPlaylist(plID, tr.Key()); err == nil {
					bumpSig(a.libraryVer)
					a.showToast("已从歌单移除")
				}
			})
		}
		if isPinned {
			m.Item("删除离线文件").Danger().OnClick(func() {
				if a.cacheMgr != nil {
					_ = a.cacheMgr.DeletePinned(tr.Key())
				}
				bumpSig(a.cacheVer)
				a.showToast("已删除离线文件")
			})
		}
		if opts.queueIndex >= 0 {
			idx := opts.queueIndex
			m.Item("从队列移除").Danger().OnClick(func() {
				a.player.RemoveFromQueue(idx)
			})
		}
	}
}

// buildPlaylistCardContextMenu 为发现页与搜索页的 B 站多 P 歌单卡片构建右键菜单。
func (a *App) buildPlaylistCardContextMenu(m *ui.Menu, item bilibili.PlaylistItem) {
	detailLabel := "查看歌单详情"
	if item.PageCount > 1 {
		detailLabel = fmt.Sprintf("查看全部曲目 (%dP)", item.PageCount)
	}
	m.Item(detailLabel).OnClick(func() {
		a.OpenVideoDetail(item.BVID)
	})
	m.Item("连播整张歌单").OnClick(func() {
		a.PlayMultiPPlaylist(item)
	})
	if videoURL := bilibiliVideoURL(item.BVID, 1); videoURL != "" {
		m.Separator()
		m.Item("复制 B 站链接").OnClick(func() {
			a.copyTextWithToast(videoURL, "已复制歌单链接")
		})
		if nativeShareSupported {
			m.Item("分享…").OnClick(func() {
				shareText := item.Title
				if item.Artist != "" {
					shareText += " - " + item.Artist
				}
				a.ShareContent(item.Title, shareText, videoURL)
			})
		}
		m.Item("在浏览器中打开").OnClick(func() {
			a.openExternalURL(videoURL, "已在浏览器打开 B 站视频")
		})
	}
}

// buildSidebarPlaylistContextMenu 为左侧栏本地自建歌单条目构建右键菜单。
func (a *App) buildSidebarPlaylistContextMenu(m *ui.Menu, pl library.Playlist) {
	plID := pl.ID
	m.Item("播放歌单").Disabled(len(pl.Tracks) == 0).OnClick(func() {
		if latest, ok := a.playlistByID(plID); ok && len(latest.Tracks) > 0 {
			a.player.PlayQueue(latest.Tracks, 0)
		}
	})
	m.Item("打开歌单").OnClick(func() {
		a.selectedPlaylist.Set(plID)
		a.page.Set(PagePlaylist)
	})
	m.Separator()
	m.Item("重命名歌单…").OnClick(func() {
		if latest, ok := a.playlistByID(plID); ok {
			a.openRenamePlaylist(latest)
		}
	})
	m.Separator()
	m.Item("删除歌单").Danger().OnClick(func() {
		_ = a.store.DeletePlaylist(plID)
		bumpSig(a.libraryVer)
		if a.page.Peek() == PagePlaylist && a.selectedPlaylist.Peek() == plID {
			a.page.Set(PageDiscover)
		}
		a.showToast("已删除歌单")
	})
}
