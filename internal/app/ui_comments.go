package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

const (
	avatarCacheLimit   = 80
	commentFoldLines   = 5
	commentFoldRunes   = 180
	commentPageSize    = 20
	commentFloorLimit  = 20
)

type commentFloorState struct {
	loading     bool
	loadingMore bool
	err         string
	total       int
	hasMore     bool
	nextCursor  string
	nextPage    int
	owner       *comments.Comment
	replies     []comments.Comment
}

// OpenCommentSongMatcher 打开「换一首网易云歌曲」搜索弹窗（复用现有搜词弹窗与移动端底部抽屉）。
func (a *App) OpenCommentSongMatcher(track bilibili.Track) {
	q := cleanLyricQuery(track)
	a.lyricModalNetEaseOnly = true
	a.lyricSearchInput = q
	a.lyricModalOpen = true
	a.SearchLyricCandidates(q)
}

// OpenLyricSearchModal 打开常规「手搜歌词」弹窗。
func (a *App) OpenLyricSearchModal(track bilibili.Track) {
	q := cleanLyricQuery(track)
	a.lyricModalNetEaseOnly = false
	a.lyricSearchInput = q
	a.lyricModalOpen = true
	a.SearchLyricCandidates(q)
}

// EnsureCommentsLoaded 在评论界面打开且当前曲目尚未加载评论时按需触发加载。
func (a *App) EnsureCommentsLoaded(track bilibili.Track) {
	key := track.Key()
	if key == "" {
		return
	}
	a.dataMu.RLock()
	sameTrack := a.commentTrackKey == key
	loading := a.commentLoading
	loaded := len(a.commentItems) > 0 || a.commentErr != "" || a.commentMatchChecked
	a.dataMu.RUnlock()
	if sameTrack && (loading || loaded) {
		return
	}
	a.loadCommentsForTrack(track, "", "", false)
}

// scheduleCommentsForTrack 在切歌且评论页正处于可见状态时，防抖 320ms 后自动切到新歌评论。
func (a *App) scheduleCommentsForTrack(track bilibili.Track) {
	a.dataMu.Lock()
	if a.commentDebounceTimer != nil {
		a.commentDebounceTimer.Stop()
		a.commentDebounceTimer = nil
	}
	// 仅在评论界面当前打开时才按需刷新，避免正常听歌切歌触发任何后台评论请求。
	visible := a.commentVisible
	if !visible {
		// 标记旧评论失效，下次用户点开评论时自动按新歌加载。
		a.commentTrackKey = ""
		a.dataMu.Unlock()
		return
	}
	a.commentDebounceTimer = time.AfterFunc(320*time.Millisecond, func() {
		a.loadCommentsForTrack(track, "", "", false)
	})
	a.dataMu.Unlock()
}

// SwitchCommentSource 手动切换评论来源（网易云热评 / B 站评论）。
func (a *App) SwitchCommentSource(track bilibili.Track, src comments.Source) {
	a.dataMu.RLock()
	curSrc := a.commentSource
	curSort := a.commentSort
	a.dataMu.RUnlock()
	if src == curSrc && a.commentTrackKey == track.Key() {
		return
	}
	if src == comments.SourceBilibili && curSort == comments.SortRecommend {
		curSort = comments.SortHot
	}
	a.commentMobileFloorID = ""
	a.loadCommentsForTrack(track, src, curSort, true)
}

// SwitchCommentSort 切换评论排序（最热 / 最新 / 推荐）。
func (a *App) SwitchCommentSort(track bilibili.Track, sort comments.SortMode) {
	a.dataMu.RLock()
	curSrc := a.commentSource
	curSort := a.commentSort
	a.dataMu.RUnlock()
	if sort == curSort && a.commentTrackKey == track.Key() {
		return
	}
	a.commentMobileFloorID = ""
	a.loadCommentsForTrack(track, curSrc, sort, true)
}

// RefreshComments 强制清空短时缓存并重新加载当前曲目评论。
func (a *App) RefreshComments(track bilibili.Track) {
	if a.commentsSvc != nil {
		a.commentsSvc.InvalidateCache()
	}
	a.dataMu.RLock()
	src := a.commentSource
	sort := a.commentSort
	manual := a.commentSourceManual
	a.dataMu.RUnlock()
	a.loadCommentsForTrack(track, src, sort, manual)
}

func (a *App) loadCommentsForTrack(track bilibili.Track, desiredSource comments.Source, desiredSort comments.SortMode, manualSource bool) {
	if a.commentsSvc == nil || track.Key() == "" {
		return
	}
	key := track.Key()
	if desiredSort == "" {
		desiredSort = comments.SortHot
	}

	a.dataMu.Lock()
	a.commentSeq++
	seq := a.commentSeq
	trackChanged := a.commentTrackKey != key
	a.commentTrackKey = key
	if desiredSource != "" {
		a.commentSource = desiredSource
	} else if a.commentSource == "" || trackChanged {
		a.commentSource = comments.SourceNetEase
	}
	a.commentSourceManual = manualSource
	a.commentSort = desiredSort
	a.commentLoading = true
	a.commentLoadingMore = false
	a.commentErr = ""
	a.commentItems = nil
	a.commentTotal = 0
	a.commentHasMore = false
	a.commentNextCursor = ""
	a.commentNextPage = 1
	a.commentGuestLimited = false
	a.commentFloors = make(map[string]*commentFloorState)
	if trackChanged {
		a.commentMatchSongID = ""
		a.commentMatchTitle = ""
		a.commentMatchArtist = ""
		a.commentMatchManual = false
		a.commentMatchChecked = false
		a.commentBiliAID = track.AID
	}
	activeSource := a.commentSource
	existingSongID := a.commentMatchSongID
	existingTitle := a.commentMatchTitle
	existingArtist := a.commentMatchArtist
	existingManual := a.commentMatchManual
	existingChecked := a.commentMatchChecked
	lyricDoc := a.lyricDoc
	lyricKey := a.lyricTrackKey
	a.dataMu.Unlock()

	if trackChanged {
		a.commentExpanded = make(map[string]bool)
		a.commentFloorOpen = make(map[string]bool)
		a.commentMobileFloorID = ""
	}
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		// 1. 解析网易云歌曲绑定：优先读持久化手动绑定 -> 其次复用同曲目已命中的歌词网易云 ID -> 最后做高置信度自动匹配。
		songID, matchTitle, matchArtist, matchManual := existingSongID, existingTitle, existingArtist, existingManual
		checked := existingChecked
		if b, ok := a.store.NetEaseBinding(key); ok {
			songID, matchTitle, matchArtist, matchManual, checked = b.SongID, b.Title, b.Artist, true, true
		} else if !checked && lyricKey == key && lyricDoc != nil && strings.TrimSpace(lyricDoc.SongID) != "" {
			songID, matchTitle, matchArtist, matchManual, checked = lyricDoc.SongID, lyricDoc.Title, lyricDoc.Artist, false, true
		}

		if activeSource == comments.SourceNetEase && songID == "" && !checked {
			if cand, err := a.lyrics.MatchNetEaseSong(ctx, track, a.store.CustomNoiseWords()); err == nil && cand != nil && strings.TrimSpace(cand.ID) != "" {
				songID, matchTitle, matchArtist, matchManual = cand.ID, cand.Title, cand.Artist, false
			}
			checked = true
		}

		// 若非用户手动指定网易云且自动匹配不到原曲，则自动平滑切换到 B 站原视频评论。
		targetSource := activeSource
		if targetSource == comments.SourceNetEase && songID == "" && !manualSource {
			targetSource = comments.SourceBilibili
		}

		var (
			page *comments.Page
			aid  int64 = track.AID
			err  error
		)
		switch targetSource {
		case comments.SourceNetEase:
			if songID != "" {
				page, err = a.commentsSvc.FetchNetEase(ctx, songID, desiredSort, "", 1, commentPageSize)
			}
		case comments.SourceBilibili:
			bSort := desiredSort
			if bSort == comments.SortRecommend {
				bSort = comments.SortHot
			}
			page, aid, err = a.commentsSvc.FetchBilibili(ctx, track, bSort, "")
		}

		a.dataMu.Lock()
		if a.commentSeq != seq || a.commentTrackKey != key {
			a.dataMu.Unlock()
			return
		}
		a.commentLoading = false
		a.commentSource = targetSource
		a.commentMatchSongID = songID
		a.commentMatchTitle = matchTitle
		a.commentMatchArtist = matchArtist
		a.commentMatchManual = matchManual
		a.commentMatchChecked = checked
		if aid > 0 {
			a.commentBiliAID = aid
		}
		if err != nil {
			a.commentErr = friendlyCommentError(targetSource, err)
		} else if page != nil {
			a.commentItems = page.Comments
			a.commentTotal = page.TotalCount
			a.commentHasMore = page.HasMore
			a.commentNextCursor = page.NextCursor
			a.commentNextPage = page.NextPage
			a.commentGuestLimited = page.GuestLimited
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// LoadMoreComments 加载下一页评论并去重追加到当前列表。
func (a *App) LoadMoreComments(track bilibili.Track) {
	if a.commentsSvc == nil || track.Key() == "" {
		return
	}
	a.dataMu.Lock()
	if a.commentLoading || a.commentLoadingMore || !a.commentHasMore || a.commentTrackKey != track.Key() {
		a.dataMu.Unlock()
		return
	}
	seq := a.commentSeq
	src := a.commentSource
	sort := a.commentSort
	songID := a.commentMatchSongID
	cursor := a.commentNextCursor
	nextPage := a.commentNextPage
	aid := a.commentBiliAID
	a.commentLoadingMore = true
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()

		var (
			page *comments.Page
			err  error
		)
		if src == comments.SourceNetEase {
			page, err = a.commentsSvc.FetchNetEase(ctx, songID, sort, cursor, nextPage, commentPageSize)
		} else {
			tr := track
			if aid > 0 {
				tr.AID = aid
			}
			page, _, err = a.commentsSvc.FetchBilibili(ctx, tr, sort, cursor)
		}

		a.dataMu.Lock()
		if a.commentSeq != seq {
			a.dataMu.Unlock()
			return
		}
		a.commentLoadingMore = false
		if err != nil {
			a.dataMu.Unlock()
			a.showToast("加载更多评论失败，请稍后重试")
			return
		}
		if page != nil {
			seen := make(map[string]struct{}, len(a.commentItems))
			for _, it := range a.commentItems {
				seen[it.ID] = struct{}{}
			}
			for _, it := range page.Comments {
				if _, dup := seen[it.ID]; dup {
					continue
				}
				seen[it.ID] = struct{}{}
				a.commentItems = append(a.commentItems, it)
			}
			a.commentHasMore = page.HasMore
			a.commentNextCursor = page.NextCursor
			a.commentNextPage = page.NextPage
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// ToggleCommentFloor 展开或收起某条主评论的楼中楼回复；首次展开时按需拉取第一页。
func (a *App) ToggleCommentFloor(track bilibili.Track, comment comments.Comment, mobile bool) {
	if mobile {
		a.commentMobileFloorID = comment.ID
	} else {
		if a.commentFloorOpen == nil {
			a.commentFloorOpen = make(map[string]bool)
		}
		if a.commentFloorOpen[comment.ID] {
			a.commentFloorOpen[comment.ID] = false
			a.invalidate()
			return
		}
		a.commentFloorOpen[comment.ID] = true
	}

	a.dataMu.RLock()
	st := a.commentFloors[comment.ID]
	alreadyLoaded := st != nil && (st.loading || len(st.replies) > 0)
	a.dataMu.RUnlock()
	if alreadyLoaded {
		a.invalidate()
		return
	}
	a.loadCommentFloor(track, comment, false)
}

func (a *App) loadCommentFloor(track bilibili.Track, parent comments.Comment, more bool) {
	if a.commentsSvc == nil || parent.ID == "" {
		return
	}
	a.dataMu.Lock()
	if a.commentFloors == nil {
		a.commentFloors = make(map[string]*commentFloorState)
	}
	st := a.commentFloors[parent.ID]
	if st == nil {
		st = &commentFloorState{nextPage: 1}
		a.commentFloors[parent.ID] = st
	}
	if more {
		if st.loading || st.loadingMore || !st.hasMore {
			a.dataMu.Unlock()
			return
		}
		st.loadingMore = true
	} else {
		st.loading = true
		st.err = ""
		st.nextCursor = ""
		st.nextPage = 1
	}
	seq := a.commentSeq
	src := parent.Source
	songID := a.commentMatchSongID
	aid := a.commentBiliAID
	if aid <= 0 {
		aid = track.AID
	}
	cursor := st.nextCursor
	nextPage := st.nextPage
	a.dataMu.Unlock()
	a.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var (
			fp  *comments.FloorPage
			err error
		)
		if src == comments.SourceNetEase {
			fp, err = a.commentsSvc.FetchNetEaseFloor(ctx, songID, parent.ID, cursor, commentFloorLimit)
		} else {
			fp, err = a.commentsSvc.FetchBilibiliFloor(ctx, aid, parent.ID, nextPage, track.Duration)
		}

		a.dataMu.Lock()
		if a.commentSeq != seq {
			a.dataMu.Unlock()
			return
		}
		cur := a.commentFloors[parent.ID]
		if cur == nil {
			a.dataMu.Unlock()
			return
		}
		cur.loading = false
		cur.loadingMore = false
		if err != nil {
			cur.err = "回复加载受限，请稍后重试"
		} else if fp != nil {
			if !more {
				cur.replies = fp.Replies
			} else {
				seen := make(map[string]struct{}, len(cur.replies))
				for _, r := range cur.replies {
					seen[r.ID] = struct{}{}
				}
				for _, r := range fp.Replies {
					if _, dup := seen[r.ID]; dup {
						continue
					}
					seen[r.ID] = struct{}{}
					cur.replies = append(cur.replies, r)
				}
			}
			cur.total = fp.TotalCount
			cur.hasMore = fp.HasMore
			cur.nextCursor = fp.NextCursor
			cur.nextPage = fp.NextPage
			if fp.Owner != nil {
				cur.owner = fp.Owner
			}
		}
		a.dataMu.Unlock()
		a.invalidate()
	}()
}

// BindNetEaseSongForTrack 持久化当前曲目的网易云歌曲绑定，同步刷新评论与（按需）歌词。
func (a *App) BindNetEaseSongForTrack(track bilibili.Track, cand lyrics.Candidate, reloadLyrics bool) {
	if track.Key() == "" || strings.TrimSpace(cand.ID) == "" {
		return
	}
	binding := library.NetEaseBinding{
		SongID: strings.TrimSpace(cand.ID),
		Title:  strings.TrimSpace(cand.Title),
		Artist: strings.TrimSpace(cand.Artist),
	}
	_ = a.store.SetNetEaseBinding(track.Key(), binding)

	a.dataMu.Lock()
	a.commentMatchSongID = binding.SongID
	a.commentMatchTitle = binding.Title
	a.commentMatchArtist = binding.Artist
	a.commentMatchManual = true
	a.commentMatchChecked = true
	sort := a.commentSort
	a.dataMu.Unlock()

	if a.commentsSvc != nil {
		a.commentsSvc.InvalidateCache()
	}
	a.loadCommentsForTrack(track, comments.SourceNetEase, sort, true)
	if reloadLyrics {
		a.ApplyLyricCandidate(cand)
	} else {
		a.showToast("已绑定网易云歌曲：" + binding.Title)
	}
}

func friendlyCommentError(src comments.Source, err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "-460") || strings.Contains(msg, "-352") || strings.Contains(msg, "-412") {
		if src == comments.SourceNetEase {
			return "网易云评论请求频率受限，请稍后点击重试"
		}
		return "B 站评论触发安全校验，请稍后重试"
	}
	if src == comments.SourceNetEase {
		return "网易云评论加载失败，请检查网络或点击重试"
	}
	return "B 站评论加载失败，请检查网络或点击重试"
}

// getCommentAvatar 从独立有界 LRU 缓存读取评论头像，未命中时异步按缩略图拉取（最多 4 并发，总上限 80 张）。
func (a *App) getCommentAvatar(rawURL string) *ui.Bitmap {
	u := comments.NormalizeAvatarURL(rawURL)
	if u == "" {
		return nil
	}
	a.avatarMu.RLock()
	if bmp, ok := a.avatars[u]; ok {
		a.avatarMu.RUnlock()
		return bmp
	}
	loading := a.avatarLoading[u]
	a.avatarMu.RUnlock()

	if loading || a.isHeadless {
		return nil
	}
	a.avatarMu.Lock()
	if a.avatarLoading[u] {
		a.avatarMu.Unlock()
		return nil
	}
	a.avatarLoading[u] = true
	a.avatarMu.Unlock()

	go func() {
		if a.avatarSem != nil {
			a.avatarSem <- struct{}{}
			defer func() { <-a.avatarSem }()
		}
		defer func() {
			a.avatarMu.Lock()
			delete(a.avatarLoading, u)
			a.avatarMu.Unlock()
		}()

		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return
		}
		req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
		if strings.Contains(u, "music.126.net") {
			req.Header.Set("Referer", "https://music.163.com/")
		} else {
			req.Header.Set("Referer", bilibili.DefaultReferer)
		}
		resp, err := a.bili.HTTPClient().Do(req)
		if err != nil {
			return
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return
		}
		bmp := ui.NewBitmap(img)

		a.avatarMu.Lock()
		if len(a.avatarOrder) >= avatarCacheLimit && len(a.avatarOrder) > 0 {
			evict := a.avatarOrder[0]
			a.avatarOrder = a.avatarOrder[1:]
			delete(a.avatars, evict)
		}
		a.avatars[u] = bmp
		a.avatarOrder = append(a.avatarOrder, u)
		a.avatarMu.Unlock()
		a.invalidate()
	}()
	return nil
}

func authorInitial(name string) string {
	s := strings.TrimSpace(name)
	if s == "" {
		return "评"
	}
	r, _ := utf8.DecodeRuneInString(s)
	return strings.ToUpper(string(r))
}

func (a *App) renderCommentAvatar(c *ui.Context, url, author string, size float32, fallbackBg, fallbackFg ui.Color) {
	if bmp := a.getCommentAvatar(url); bmp != nil {
		ui.Image(c, bmp).Size(size, size).Radius(size / 2).Clip().Fit(ui.Cover).Shrink(0)
		return
	}
	ui.Box(c).Size(size, size).Radius(size / 2).Background(fallbackBg).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
		ui.Text(c, authorInitial(author)).FontSize(size * 0.42).FontWeight(700).TextColor(fallbackFg).NoWrap()
	})
}

func (a *App) copyCommentText(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	if !a.isHeadless {
		mygo.Clipboard.WriteText(text)
	}
	a.showToast("已复制评论内容")
}

// renderDesktopCommentsPanel 渲染桌面端全屏正在播放页右侧「评论」面板（双源：网易云热评 + B 站评论）。
func (a *App) renderDesktopCommentsPanel(c *ui.Context, pal Palette, snap player.Snapshot, textMain, textSub, textMuted ui.Color) {
	if snap.Track == nil {
		ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, "播放歌曲后即可查看评论").FontSize(14).TextColor(textMuted)
		})
		return
	}
	track := *snap.Track
	a.EnsureCommentsLoaded(track)

	a.dataMu.RLock()
	src := a.commentSource
	sort := a.commentSort
	loading := a.commentLoading
	loadingMore := a.commentLoadingMore
	errMsg := a.commentErr
	items := a.commentItems
	total := a.commentTotal
	hasMore := a.commentHasMore
	guestLimited := a.commentGuestLimited
	matchSongID := a.commentMatchSongID
	matchTitle := a.commentMatchTitle
	matchArtist := a.commentMatchArtist
	matchManual := a.commentMatchManual
	a.dataMu.RUnlock()

	smallGlassPill := func(key *ui.Context, label, tip string, active bool) bool {
		bg := colorWhite.Alpha(0.08)
		fg := textSub
		if active {
			bg = colorWhite.Alpha(0.22)
			fg = textMain
		}
		el := ui.Box(key).Padding(4, 10).Radius(12).Background(bg).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(tip)
		if el.Hovered() && !active {
			el.Background(colorWhite.Alpha(0.14))
		}
		el.Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(500).TextColor(fg).NoWrap()
		})
		return el.Clicked()
	}

	ui.Column(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Gap(10).Children(func() {
		// 工具栏：双源切换 + 排序切换 + 刷新
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				if smallGlassPill(c.Key("cmt-src-ne"), "网易云热评", "切换至网易云音乐评论", src == comments.SourceNetEase) {
					a.SwitchCommentSource(track, comments.SourceNetEase)
				}
				if smallGlassPill(c.Key("cmt-src-bili"), "B站评论", "切换至 B 站原视频评论", src == comments.SourceBilibili) {
					a.SwitchCommentSource(track, comments.SourceBilibili)
				}
				if total > 0 && !loading {
					ui.Text(c, comments.FormatCount(total)+" 条").FontSize(11).FontFeatures("tnum").TextColor(textMuted).NoWrap().Padding(0, 2)
				}
			})

			if !(src == comments.SourceNetEase && matchSongID == "" && !loading) {
				ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
					if smallGlassPill(c.Key("cmt-sort-hot"), "最热", "按热度排序", sort == comments.SortHot) {
						a.SwitchCommentSort(track, comments.SortHot)
					}
					if src == comments.SourceNetEase {
						if smallGlassPill(c.Key("cmt-sort-rec"), "推荐", "按网易云推荐排序", sort == comments.SortRecommend) {
							a.SwitchCommentSort(track, comments.SortRecommend)
						}
					}
					if smallGlassPill(c.Key("cmt-sort-new"), "最新", "按时间排序", sort == comments.SortLatest) {
						a.SwitchCommentSort(track, comments.SortLatest)
					}
					if iconButton(c.Key("cmt-refresh"), iconRefresh, 13, textMuted, "刷新评论").Clicked() {
						a.RefreshComments(track)
					}
				})
			}
		})

		// 来源归属与纠偏提示条（解决 B 站标题噪声错配的核心入口）
		if src == comments.SourceNetEase && matchSongID != "" {
			ui.Row(c).FillWidth().Padding(6, 10).Radius(9).Background(colorWhite.Alpha(0.055)).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
				prefix := "自动匹配："
				if matchManual {
					prefix = "已绑定："
				}
				label := prefix + "《" + matchTitle + "》"
				if matchArtist != "" {
					label += " - " + matchArtist
				}
				ui.Text(c, label).FontSize(11.5).TextColor(textSub).SingleLine().Grow(1).MinWidth(0)
				btn := ui.Row(c.Key("cmt-rebind")).Padding(3, 8).Radius(8).Gap(4).AlignItems(ui.Center).Background(colorWhite.Alpha(0.09)).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("更换匹配的网易云歌曲")
				if btn.Hovered() {
					btn.Background(colorWhite.Alpha(0.16))
				}
				btn.Children(func() {
					ui.Icon(c, iconSwap).Size(11, 11).TextColor(textMain)
					ui.Text(c, "换一首").FontSize(11).TextColor(textMain).NoWrap()
				})
				if btn.Clicked() {
					a.OpenCommentSongMatcher(track)
				}
			})
		} else if src == comments.SourceBilibili && track.TotalPages > 1 {
			ui.Row(c).FillWidth().Padding(5, 10).Radius(9).Background(colorWhite.Alpha(0.045)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("该视频共 %dP，B 站评论区为整部合集共用", track.TotalPages)).FontSize(11.5).TextColor(textMuted).SingleLine()
			})
		}

		// 评论主体区域
		switch {
		case loading:
			ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				msg := "正在匹配网易云歌曲并加载热评…"
				if src == comments.SourceBilibili {
					msg = "正在加载 B 站原视频评论…"
				}
				ui.Text(c, msg).FontSize(13.5).TextColor(textSub)
			})

		case src == comments.SourceNetEase && matchSongID == "":
			ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Padding(0, 24).Children(func() {
				ui.Icon(c, iconComment).Size(28, 28).TextColor(textMuted)
				ui.Text(c, "暂未自动匹配到对应的网易云原曲").FontSize(14.5).FontWeight(600).TextColor(textMain)
				ui.Text(c, "B 站原创、翻唱或带修饰词的标题可能无法自动定位原曲，可手动搜索绑定，或直接看 B 站评论").FontSize(12).TextColor(textMuted).TextAlign(ui.Center).MaxWidth(360)
				ui.Row(c).Gap(8).Padding(4, 0, 0, 0).AlignItems(ui.Center).Children(func() {
					cta := ui.Box(c.Key("cmt-manual-match")).Padding(6, 14).Radius(14).Background(pal.Accent).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("手动搜索并绑定网易云歌曲")
					cta.Children(func() {
						ui.Text(c, "手动搜索网易云歌曲").FontSize(12).FontWeight(600).TextColor(colorWhite).NoWrap()
					})
					if cta.Clicked() {
						a.OpenCommentSongMatcher(track)
					}
					if smallGlassPill(c.Key("cmt-fallback-bili"), "切到 B 站评论", "切换查看 B 站原视频评论", false) {
						a.SwitchCommentSource(track, comments.SourceBilibili)
					}
				})
			})

		case errMsg != "":
			ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
				ui.Text(c, errMsg).FontSize(13.5).TextColor(textSub)
				if smallGlassPill(c.Key("cmt-retry"), "重新加载", "重新加载评论", true) {
					a.RefreshComments(track)
				}
			})

		case len(items) == 0:
			ui.Column(c).Grow(1).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "暂无评论").FontSize(14).TextColor(textSub)
				if src == comments.SourceNetEase {
					if smallGlassPill(c.Key("cmt-empty-rebind"), "换一首匹配歌曲", "重新搜索网易云歌曲", false) {
						a.OpenCommentSongMatcher(track)
					}
				}
			})

		default:
			scrollKey := fmt.Sprintf("desk-cmt-scroll-%s-%s-%s", track.Key(), src, sort)
			ui.Scroll(c.Key(scrollKey)).Grow(1).Basis(0).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(10).Padding(0, 12, 16, 0).Children(func() {
					for i, item := range items {
						a.renderDesktopCommentCard(c, pal, track, item, i, textMain, textSub, textMuted)
					}

					if guestLimited {
						ui.Row(c).FillWidth().Padding(12, 14).Radius(12).Background(colorWhite.Alpha(0.075)).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, "未登录 B 站仅展示前 3 条热评").FontSize(12.5).FontWeight(600).TextColor(textMain)
								ui.Text(c, "登录 B 站账号即可浏览完整评论区与楼中楼").FontSize(11.5).TextColor(textMuted)
							})
							btn := ui.Box(c.Key("cmt-bili-login")).Padding(6, 12).Radius(14).Background(pal.Accent).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label("登录 B 站")
							btn.Children(func() {
								ui.Text(c, "登录 B 站").FontSize(12).FontWeight(600).TextColor(colorWhite).NoWrap()
							})
							if btn.Clicked() {
								a.OpenLoginModal()
							}
						})
					} else if hasMore {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(4, 0).Children(func() {
							lbl := "加载更多评论"
							if loadingMore {
								lbl = "正在加载更多…"
							}
							if smallGlassPill(c.Key("cmt-load-more"), lbl, "加载下一页评论", false) && !loadingMore {
								a.LoadMoreComments(track)
							}
						})
					} else if len(items) > 0 {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(6, 0).Children(func() {
							ui.Text(c, "已展示全部评论").FontSize(11.5).TextColor(textMuted)
						})
					}
				})
			})
		}
	})
}

func (a *App) renderDesktopCommentCard(c *ui.Context, pal Palette, track bilibili.Track, item comments.Comment, idx int, textMain, textSub, textMuted ui.Color) {
	card := ui.Column(c.Key(fmt.Sprintf("desk-cmt-%d-%s", idx, item.ID))).FillWidth().Padding(12, 14).Radius(12).Gap(8)
	bg := colorWhite.Alpha(0.055)
	if card.Hovered() {
		bg = colorWhite.Alpha(0.08)
	}
	card.Background(bg)

	card.Children(func() {
		// 顶部行：头像 + 作者/置顶/时间属地 + 右侧只读点赞数与复制按钮
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(10).Children(func() {
				a.renderCommentAvatar(c, item.AvatarURL, item.Author, 30, colorWhite.Alpha(0.14), textMain)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, item.Author).FontSize(12.5).FontWeight(600).TextColor(textMain).SingleLine()
						if item.Pinned {
							ui.Box(c).Padding(1, 6).Radius(6).Background(pal.Accent.Alpha(0.22)).Children(func() {
								ui.Text(c, "UP主置顶").FontSize(10).FontWeight(600).TextColor(ui.Hex("#FF7A93")).NoWrap()
							})
						}
					})
					meta := item.TimeStr
					if item.IPLocation != "" {
						if meta != "" {
							meta += " · "
						}
						meta += item.IPLocation
					}
					if meta != "" {
						ui.Text(c, meta).FontSize(11).TextColor(textMuted).SingleLine()
					}
				})
			})

			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
				if cnt := comments.FormatCount(item.LikedCount); cnt != "" {
					ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
						ui.Icon(c, iconThumbUp).Size(12, 12).TextColor(textMuted)
						ui.Text(c, cnt).FontSize(11.5).FontFeatures("tnum").TextColor(textMuted).NoWrap()
					})
				}
				if iconButton(c.Key(fmt.Sprintf("desk-cmt-copy-%s", item.ID)), iconCopy, 13, textMuted, "复制评论").Clicked() {
					a.copyCommentText(item.Content)
				}
			})
		})

		// 评论正文（长评折叠支持展开全文/收起）
		expanded := a.commentExpanded[item.ID]
		displayText := item.Content
		folded, truncated := comments.FoldText(item.Content, commentFoldLines, commentFoldRunes)
		if truncated && !expanded {
			displayText = folded
		}
		ui.Text(c, displayText).FontSize(13.5).LineHeight(1.55).TextColor(textMain.Alpha(0.92)).FillWidth()
		if truncated {
			lbl := "展开全文"
			if expanded {
				lbl = "收起"
			}
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				toggle := ui.Box(c.Key(fmt.Sprintf("desk-cmt-fold-%s", item.ID))).Padding(2, 0).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(lbl)
				toggle.Children(func() {
					ui.Text(c, lbl).FontSize(11.5).FontWeight(500).TextColor(ui.Hex("#FF7A93")).NoWrap()
				})
				if toggle.Clicked() {
					if a.commentExpanded == nil {
						a.commentExpanded = make(map[string]bool)
					}
					a.commentExpanded[item.ID] = !expanded
				}
			})
		}

		// B 站评论可点击空降时间戳胶囊
		if len(item.Timestamps) > 0 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				for ti, ts := range item.Timestamps {
					pill := ui.Box(c.Key(fmt.Sprintf("desk-cmt-ts-%s-%d", item.ID, ti))).
						Padding(3, 8).Radius(10).Background(pal.Accent.Alpha(0.18)).Cursor(ui.CursorPointer).
						Role(ui.RoleButton).Label("空降至 " + ts.Label)
					if pill.Hovered() {
						pill.Background(pal.Accent.Alpha(0.28))
					}
					pill.Children(func() {
						ui.Text(c, "空降 "+ts.Label).FontSize(11).FontFeatures("tnum").FontWeight(600).TextColor(ui.Hex("#FF7A93")).NoWrap()
					})
					if pill.Clicked() {
						a.player.Seek(time.Duration(ts.Seconds) * time.Second)
						a.showToast("已空降至 " + ts.Label)
					}
				}
			})
		}

		// 被回复原评引用块（安全处理已删除评论）
		if item.BeReplied != nil {
			qText := item.BeReplied.Content
			if !item.BeReplied.Deleted && item.BeReplied.Author != "" {
				qText = "@" + item.BeReplied.Author + "：" + qText
			}
			qColor := textSub
			if item.BeReplied.Deleted {
				qColor = textMuted
			}
			ui.Row(c).FillWidth().Padding(7, 10).Radius(8).Background(colorWhite.Alpha(0.045)).Gap(8).Children(func() {
				ui.Box(c).Width(2).FillHeight().Radius(1).Background(pal.Accent.Alpha(0.55)).Shrink(0)
				ui.Text(c, qText).FontSize(12).LineHeight(1.45).TextColor(qColor).Grow(1).MinWidth(0)
			})
		}

		// 楼中楼回复入口与内联展开列表
		if item.ReplyCount > 0 || len(item.PreviewReplies) > 0 {
			open := a.commentFloorOpen[item.ID]
			replyLabel := fmt.Sprintf("查看 %d 条回复", max(item.ReplyCount, len(item.PreviewReplies)))
			if open {
				replyLabel = "收起回复"
			}
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				floorBtn := ui.Row(c.Key(fmt.Sprintf("desk-cmt-floor-btn-%s", item.ID))).
					Padding(4, 10).Radius(8).Gap(4).AlignItems(ui.Center).Background(colorWhite.Alpha(0.065)).
					Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(replyLabel)
				if floorBtn.Hovered() {
					floorBtn.Background(colorWhite.Alpha(0.12))
				}
				floorBtn.Children(func() {
					ui.Text(c, replyLabel).FontSize(11.5).TextColor(textSub).NoWrap()
				})
				if floorBtn.Clicked() {
					a.ToggleCommentFloor(track, item, false)
				}
			})

			if open {
				a.renderDesktopFloorReplies(c, pal, track, item, textMain, textSub, textMuted)
			}
		}
	})
}

func (a *App) renderDesktopFloorReplies(c *ui.Context, pal Palette, track bilibili.Track, parent comments.Comment, textMain, textSub, textMuted ui.Color) {
	a.dataMu.RLock()
	st := a.commentFloors[parent.ID]
	var (
		loading     bool
		loadingMore bool
		errMsg      string
		hasMore     bool
		replies     []comments.Comment
	)
	if st != nil {
		loading = st.loading
		loadingMore = st.loadingMore
		errMsg = st.err
		hasMore = st.hasMore
		replies = st.replies
	}
	a.dataMu.RUnlock()

	if len(replies) == 0 && !loading && errMsg == "" && len(parent.PreviewReplies) > 0 {
		replies = parent.PreviewReplies
	}

	ui.Column(c).FillWidth().Padding(10, 12).Radius(10).Background(colorWhite.Alpha(0.04)).Gap(8).Children(func() {
		switch {
		case loading:
			ui.Text(c, "正在加载楼中楼回复…").FontSize(12).TextColor(textMuted)
		case errMsg != "":
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, errMsg).FontSize(12).TextColor(textMuted)
				retry := ui.Box(c.Key("desk-fl-retry-"+parent.ID)).Padding(2, 8).Radius(8).Background(colorWhite.Alpha(0.1)).Cursor(ui.CursorPointer)
				retry.Children(func() {
					ui.Text(c, "重试").FontSize(11).TextColor(textMain)
				})
				if retry.Clicked() {
					a.loadCommentFloor(track, parent, false)
				}
			})
		case len(replies) == 0:
			ui.Text(c, "暂无更多回复").FontSize(12).TextColor(textMuted)
		default:
			for ri, rep := range replies {
				ui.Column(c.Key(fmt.Sprintf("desk-fl-%s-%d-%s", parent.ID, ri, rep.ID))).FillWidth().Gap(3).Children(func() {
					ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
							a.renderCommentAvatar(c, rep.AvatarURL, rep.Author, 20, colorWhite.Alpha(0.12), textMain)
							ui.Text(c, rep.Author).FontSize(12).FontWeight(600).TextColor(textMain).SingleLine()
							meta := rep.TimeStr
							if rep.IPLocation != "" {
								if meta != "" {
									meta += " · "
								}
								meta += rep.IPLocation
							}
							if meta != "" {
								ui.Text(c, meta).FontSize(10.5).TextColor(textMuted).SingleLine()
							}
						})
						if cnt := comments.FormatCount(rep.LikedCount); cnt != "" {
							ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
								ui.Icon(c, iconThumbUp).Size(10.5, 10.5).TextColor(textMuted)
								ui.Text(c, cnt).FontSize(10.5).FontFeatures("tnum").TextColor(textMuted).NoWrap()
							})
						}
					})
					body := rep.Content
					if rep.BeReplied != nil && !rep.BeReplied.Deleted && rep.BeReplied.Author != "" && rep.BeReplied.ID != parent.ID {
						body = "回复 @" + rep.BeReplied.Author + "：" + body
					}
					ui.Text(c, body).FontSize(12.5).LineHeight(1.45).TextColor(textMain.Alpha(0.86)).Padding(0, 0, 0, 26)
				})
			}
			if hasMore {
				moreLbl := "加载更多回复"
				if loadingMore {
					moreLbl = "正在加载…"
				}
				ui.Row(c).FillWidth().Justify(ui.Center).Padding(2, 0, 0, 0).Children(func() {
					moreBtn := ui.Box(c.Key("desk-fl-more-"+parent.ID)).Padding(4, 12).Radius(10).Background(colorWhite.Alpha(0.08)).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(moreLbl)
					if moreBtn.Hovered() {
						moreBtn.Background(colorWhite.Alpha(0.14))
					}
					moreBtn.Children(func() {
						ui.Text(c, moreLbl).FontSize(11.5).TextColor(ui.Hex("#FF7A93")).NoWrap()
					})
					if moreBtn.Clicked() && !loadingMore {
						a.loadCommentFloor(track, parent, true)
					}
				})
			}
		}
	})
}

// renderMobileCommentsSheet 渲染移动端 Vaul 风格底部评论抽屉（支持网易云热评 + B 站评论双源与抽屉内楼中楼子视图）。
func (a *App) renderMobileCommentsSheet(c *ui.Context, snap player.Snapshot) {
	if snap.Track == nil {
		a.commentSheetOpen = false
		return
	}
	track := *snap.Track
	a.EnsureCommentsLoaded(track)

	mp := mobilePaletteFor(true) // 正在播放页上呼出的深色评论抽屉，与全屏播放页视觉连贯
	_, winH := c.Size()
	if winH <= 0 {
		winH = 844
	}
	listH := min(float32(520), max(float32(220), winH*0.56))

	a.dataMu.RLock()
	src := a.commentSource
	sort := a.commentSort
	loading := a.commentLoading
	loadingMore := a.commentLoadingMore
	errMsg := a.commentErr
	items := a.commentItems
	total := a.commentTotal
	hasMore := a.commentHasMore
	guestLimited := a.commentGuestLimited
	matchSongID := a.commentMatchSongID
	matchTitle := a.commentMatchTitle
	matchArtist := a.commentMatchArtist
	matchManual := a.commentMatchManual
	a.dataMu.RUnlock()

	sheetTitle := "评论"
	if a.commentMobileFloorID != "" {
		sheetTitle = "回复详情"
	} else if total > 0 && !loading {
		sheetTitle = "评论 · " + comments.FormatCount(total)
	}

	a.renderMobileBottomSheet(
		c,
		"mob-cmt",
		sheetTitle,
		"关闭评论",
		0.86,
		mp,
		func() {
			a.commentSheetOpen = false
			a.commentMobileFloorID = ""
		},
		func() {
			// 抽屉内楼中楼子视图（避免移动端双层堆叠抽屉与多层缩进）
			if a.commentMobileFloorID != "" {
				var parent *comments.Comment
				for i := range items {
					if items[i].ID == a.commentMobileFloorID {
						cp := items[i]
						parent = &cp
						break
					}
				}
				if parent == nil {
					a.commentMobileFloorID = ""
				} else {
					a.renderMobileFloorSubView(c, mp, track, *parent, listH)
					return
				}
			}

			// 双源分段切换
			srcIdx := 0
			if src == comments.SourceBilibili {
				srcIdx = 1
			}
			mobSegmentedControl(c, "mob-cmt-src", []string{"网易云热评", "B站评论"}, srcIdx, mp, func(idx int) {
				if idx == 0 {
					a.SwitchCommentSource(track, comments.SourceNetEase)
				} else {
					a.SwitchCommentSource(track, comments.SourceBilibili)
				}
			})

			// 排序胶囊 + 刷新
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
				sortChip := func(key *ui.Context, lbl string, active bool) bool {
					bg, fg := mp.SurfaceRaised, mp.TextSub
					if active {
						bg, fg = mp.Accent, colorWhite
					}
					return mobActionPill(key, nil, lbl, bg, fg, 28).Clicked()
				}
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if sortChip(c.Key("mob-cmt-hot"), "最热", sort == comments.SortHot) {
						a.SwitchCommentSort(track, comments.SortHot)
					}
					if src == comments.SourceNetEase {
						if sortChip(c.Key("mob-cmt-rec"), "推荐", sort == comments.SortRecommend) {
							a.SwitchCommentSort(track, comments.SortRecommend)
						}
					}
					if sortChip(c.Key("mob-cmt-new"), "最新", sort == comments.SortLatest) {
						a.SwitchCommentSort(track, comments.SortLatest)
					}
				})
				if mobCircleIconBtn(c.Key("mob-cmt-refresh"), iconRefresh, 15, 30, mp.TextSub, mp.SurfaceRaised, "刷新评论").Clicked() {
					a.RefreshComments(track)
				}
			})

			// 网易云歌曲匹配归属栏（含一键换绑）
			if src == comments.SourceNetEase && matchSongID != "" {
				ui.Row(c).FillWidth().Padding(7, 10).Radius(10).Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					prefix := "自动匹配："
					if matchManual {
						prefix = "已绑定："
					}
					lbl := prefix + "《" + matchTitle + "》"
					if matchArtist != "" {
						lbl += " - " + matchArtist
					}
					ui.Text(c, lbl).FontSize(11.5).TextColor(mp.TextSub).SingleLine().Grow(1).MinWidth(0)
					if mobActionPill(c.Key("mob-cmt-rebind"), iconSwap, "换一首", colorWhite.Alpha(0.10), mp.Text, 26).Clicked() {
						a.OpenCommentSongMatcher(track)
					}
				})
			} else if src == comments.SourceBilibili && track.TotalPages > 1 {
				ui.Row(c).FillWidth().Padding(6, 10).Radius(10).Background(mp.SurfaceRaised).Children(func() {
					ui.Text(c, fmt.Sprintf("合集共 %dP 共用原视频评论区", track.TotalPages)).FontSize(11.5).TextColor(mp.TextMuted).SingleLine()
				})
			}

			switch {
			case loading:
				ui.Column(c).FillWidth().Height(listH).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
					msg := "正在加载网易云热评…"
					if src == comments.SourceBilibili {
						msg = "正在加载 B 站评论…"
					}
					ui.Text(c, msg).FontSize(13).TextColor(mp.TextSub)
				})

			case src == comments.SourceNetEase && matchSongID == "":
				ui.Column(c).FillWidth().Height(min(listH, 240)).AlignItems(ui.Center).Justify(ui.Center).Gap(10).Padding(0, 12).Children(func() {
					ui.Text(c, "暂未自动匹配到网易云原曲").FontSize(14.5).FontWeight(600).TextColor(mp.Text)
					ui.Text(c, "可手动搜索对应原曲，或切到 B 站原视频评论").FontSize(12).TextColor(mp.TextSub).TextAlign(ui.Center)
					ui.Row(c).Gap(8).Children(func() {
						if mobActionPill(c.Key("mob-cmt-match"), iconSearch, "手动搜索歌曲", mp.Accent, colorWhite, 34).Clicked() {
							a.OpenCommentSongMatcher(track)
						}
						if mobActionPill(c.Key("mob-cmt-to-bili"), nil, "B站评论", mp.SurfaceRaised, mp.Text, 34).Clicked() {
							a.SwitchCommentSource(track, comments.SourceBilibili)
						}
					})
				})

			case errMsg != "":
				ui.Column(c).FillWidth().Height(min(listH, 200)).AlignItems(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
					ui.Text(c, errMsg).FontSize(13).TextColor(mp.TextSub).TextAlign(ui.Center)
					if mobActionPill(c.Key("mob-cmt-retry"), iconRefresh, "重新加载", mp.Accent, colorWhite, 32).Clicked() {
						a.RefreshComments(track)
					}
				})

			case len(items) == 0:
				ui.Column(c).FillWidth().Height(min(listH, 180)).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "暂无评论").FontSize(14).TextColor(mp.TextSub)
				})

			default:
				scrollKey := fmt.Sprintf("mob-cmt-scroll-%s-%s-%s", track.Key(), src, sort)
				scrollPadR := float32(12)
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					scrollPadR = 0
				}
				ui.Scroll(c.Key(scrollKey)).Height(listH).FillWidth().Children(func() {
					ui.Column(c).FillWidth().Gap(8).Padding(0, scrollPadR, 16, 0).Children(func() {
						for i, item := range items {
							a.renderMobileCommentCard(c, mp, track, item, i)
						}

						if guestLimited {
							ui.Row(c).FillWidth().Padding(10, 12).Radius(12).Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
								ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
									ui.Text(c, "未登录仅显示前 3 条热评").FontSize(12.5).FontWeight(600).TextColor(mp.Text)
									ui.Text(c, "登录 B 站查看完整评论区").FontSize(11).TextColor(mp.TextMuted)
								})
								if mobActionPill(c.Key("mob-cmt-bili-login"), nil, "登录 B 站", mp.Accent, colorWhite, 30).Clicked() {
									a.OpenLoginModal()
								}
							})
						} else if hasMore {
							ui.Row(c).FillWidth().Justify(ui.Center).Padding(4, 0).Children(func() {
								lbl := "加载更多评论"
								if loadingMore {
									lbl = "正在加载…"
								}
								if mobActionPill(c.Key("mob-cmt-more"), nil, lbl, mp.SurfaceRaised, mp.Text, 32).Clicked() && !loadingMore {
									a.LoadMoreComments(track)
								}
							})
						} else {
							ui.Row(c).FillWidth().Justify(ui.Center).Padding(4, 0).Children(func() {
								ui.Text(c, "已展示全部评论").FontSize(11.5).TextColor(mp.TextMuted)
							})
						}
					})
				})
			}
		},
	)
}

func (a *App) renderMobileCommentCard(c *ui.Context, mp mobilePalette, track bilibili.Track, item comments.Comment, idx int) {
	ui.Column(c.Key(fmt.Sprintf("mob-cmt-%d-%s", idx, item.ID))).FillWidth().Padding(10, 12).Radius(12).Background(mp.SurfaceRaised).Gap(7).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
				a.renderCommentAvatar(c, item.AvatarURL, item.Author, 28, colorWhite.Alpha(0.12), mp.Text)
				ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
						ui.Text(c, item.Author).FontSize(12.5).FontWeight(600).TextColor(mp.Text).SingleLine()
						if item.Pinned {
							ui.Box(c).Padding(1, 5).Radius(5).Background(mp.Accent.Alpha(0.22)).Children(func() {
								ui.Text(c, "置顶").FontSize(9.5).FontWeight(600).TextColor(ui.Hex("#FF7A93")).NoWrap()
							})
						}
					})
					meta := item.TimeStr
					if item.IPLocation != "" {
						if meta != "" {
							meta += " · "
						}
						meta += item.IPLocation
					}
					if meta != "" {
						ui.Text(c, meta).FontSize(10.5).TextColor(mp.TextMuted).SingleLine()
					}
				})
			})
			ui.Row(c).AlignItems(ui.Center).Gap(6).Shrink(0).Children(func() {
				if cnt := comments.FormatCount(item.LikedCount); cnt != "" {
					ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
						ui.Icon(c, iconThumbUp).Size(11.5, 11.5).TextColor(mp.TextMuted)
						ui.Text(c, cnt).FontSize(11).FontFeatures("tnum").TextColor(mp.TextMuted).NoWrap()
					})
				}
				if mobCircleIconBtn(c.Key("mob-cmt-copy-"+item.ID), iconCopy, 13, 26, mp.TextMuted, ui.Color{}, "复制评论").Clicked() {
					a.copyCommentText(item.Content)
				}
			})
		})

		expanded := a.commentExpanded[item.ID]
		displayText := item.Content
		folded, truncated := comments.FoldText(item.Content, commentFoldLines, commentFoldRunes)
		if truncated && !expanded {
			displayText = folded
		}
		ui.Text(c, displayText).FontSize(13.5).FontWeight(400).LineHeight(1.5).TextColor(mp.Text.Alpha(0.92)).FillWidth()
		if truncated {
			lbl := "展开全文"
			if expanded {
				lbl = "收起"
			}
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				toggle := ui.Box(c.Key("mob-cmt-fold-"+item.ID)).Padding(2, 0).Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(lbl)
				toggle.Children(func() {
					ui.Text(c, lbl).FontSize(11.5).FontWeight(500).TextColor(ui.Hex("#FF7A93")).NoWrap()
				})
				if toggle.Clicked() {
					if a.commentExpanded == nil {
						a.commentExpanded = make(map[string]bool)
					}
					a.commentExpanded[item.ID] = !expanded
				}
			})
		}

		if len(item.Timestamps) > 0 {
			ui.Row(c).Gap(6).Children(func() {
				for ti, ts := range item.Timestamps {
					if mobActionPill(c.Key(fmt.Sprintf("mob-cmt-ts-%s-%d", item.ID, ti)), nil, "空降 "+ts.Label, mp.Accent.Alpha(0.20), ui.Hex("#FF7A93"), 24).Clicked() {
						a.player.Seek(time.Duration(ts.Seconds) * time.Second)
						a.showToast("已空降至 " + ts.Label)
					}
				}
			})
		}

		if item.BeReplied != nil {
			qText := item.BeReplied.Content
			if !item.BeReplied.Deleted && item.BeReplied.Author != "" {
				qText = "@" + item.BeReplied.Author + "：" + qText
			}
			qCol := mp.TextSub
			if item.BeReplied.Deleted {
				qCol = mp.TextMuted
			}
			ui.Row(c).FillWidth().Padding(6, 9).Radius(8).Background(colorWhite.Alpha(0.05)).Gap(7).Children(func() {
				ui.Box(c).Width(2).FillHeight().Radius(1).Background(mp.Accent.Alpha(0.55)).Shrink(0)
				ui.Text(c, qText).FontSize(11.5).LineHeight(1.4).TextColor(qCol).Grow(1).MinWidth(0)
			})
		}

		if item.ReplyCount > 0 || len(item.PreviewReplies) > 0 {
			lbl := fmt.Sprintf("查看 %d 条回复", max(item.ReplyCount, len(item.PreviewReplies)))
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				btn := ui.Row(c.Key("mob-cmt-fl-"+item.ID)).Height(26).Padding(0, 10).Radius(13).
					Background(colorWhite.Alpha(0.08)).AlignItems(ui.Center).Gap(4).
					Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(lbl)
				btn.Children(func() {
					ui.Text(c, lbl).FontSize(11.5).TextColor(mp.TextSub).NoWrap()
					ui.Icon(c, iconChevronRight).Size(12, 12).TextColor(mp.TextMuted)
				})
				if btn.Clicked() {
					a.ToggleCommentFloor(track, item, true)
				}
			})
		}
	})
}

func (a *App) renderMobileFloorSubView(c *ui.Context, mp mobilePalette, track bilibili.Track, parent comments.Comment, listH float32) {
	a.dataMu.RLock()
	st := a.commentFloors[parent.ID]
	var (
		loading     bool
		loadingMore bool
		errMsg      string
		hasMore     bool
		replies     []comments.Comment
	)
	if st != nil {
		loading = st.loading
		loadingMore = st.loadingMore
		errMsg = st.err
		hasMore = st.hasMore
		replies = st.replies
	}
	a.dataMu.RUnlock()

	if len(replies) == 0 && !loading && errMsg == "" && len(parent.PreviewReplies) > 0 {
		replies = parent.PreviewReplies
	}

	ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		if mobActionPill(c.Key("mob-fl-back"), iconChevronLeft, "返回全部评论", mp.SurfaceRaised, mp.Text, 30).Clicked() {
			a.commentMobileFloorID = ""
		}
		if parent.ReplyCount > 0 {
			ui.Text(c, fmt.Sprintf("共 %d 条回复", parent.ReplyCount)).FontSize(12).TextColor(mp.TextMuted).NoWrap()
		}
	})

	flPadR := float32(12)
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		flPadR = 0
	}
	ui.Scroll(c.Key("mob-fl-scroll-"+parent.ID)).Height(listH).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(8).Padding(0, flPadR, 16, 0).Children(func() {
			// 原主评论卡片
			ui.Column(c).FillWidth().Padding(10, 12).Radius(12).Background(mp.SurfaceRaised).Gap(6).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					a.renderCommentAvatar(c, parent.AvatarURL, parent.Author, 26, colorWhite.Alpha(0.12), mp.Text)
					ui.Text(c, parent.Author).FontSize(12.5).FontWeight(600).TextColor(mp.Text).SingleLine()
					ui.Text(c, "楼主").FontSize(10.5).TextColor(mp.Accent).NoWrap()
				})
				ui.Text(c, parent.Content).FontSize(13.5).LineHeight(1.5).TextColor(mp.Text)
			})

			switch {
			case loading:
				ui.Row(c).FillWidth().Justify(ui.Center).Padding(20, 0).Children(func() {
					ui.Text(c, "正在加载回复…").FontSize(13).TextColor(mp.TextSub)
				})
			case errMsg != "":
				ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(8).Padding(16, 0).Children(func() {
					ui.Text(c, errMsg).FontSize(12.5).TextColor(mp.TextSub)
					if mobActionPill(c.Key("mob-fl-retry"), iconRefresh, "重试", mp.Accent, colorWhite, 30).Clicked() {
						a.loadCommentFloor(track, parent, false)
					}
				})
			case len(replies) == 0:
				ui.Row(c).FillWidth().Justify(ui.Center).Padding(16, 0).Children(func() {
					ui.Text(c, "暂无更多回复").FontSize(12.5).TextColor(mp.TextMuted)
				})
			default:
				for ri, rep := range replies {
					ui.Column(c.Key(fmt.Sprintf("mob-fl-item-%d-%s", ri, rep.ID))).FillWidth().Padding(9, 12).Radius(10).Background(colorWhite.Alpha(0.05)).Gap(4).Children(func() {
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
								a.renderCommentAvatar(c, rep.AvatarURL, rep.Author, 22, colorWhite.Alpha(0.12), mp.Text)
								ui.Text(c, rep.Author).FontSize(12).FontWeight(600).TextColor(mp.Text).SingleLine()
								if rep.TimeStr != "" {
									ui.Text(c, rep.TimeStr).FontSize(10.5).TextColor(mp.TextMuted).SingleLine()
								}
							})
							if cnt := comments.FormatCount(rep.LikedCount); cnt != "" {
								ui.Row(c).AlignItems(ui.Center).Gap(3).Shrink(0).Children(func() {
									ui.Icon(c, iconThumbUp).Size(11, 11).TextColor(mp.TextMuted)
									ui.Text(c, cnt).FontSize(10.5).FontFeatures("tnum").TextColor(mp.TextMuted).NoWrap()
								})
							}
						})
						body := rep.Content
						if rep.BeReplied != nil && !rep.BeReplied.Deleted && rep.BeReplied.Author != "" && rep.BeReplied.ID != parent.ID {
							body = "回复 @" + rep.BeReplied.Author + "：" + body
						}
						ui.Text(c, body).FontSize(13).FontWeight(400).LineHeight(1.48).TextColor(mp.Text.Alpha(0.88))
					})
				}
				if hasMore {
					ui.Row(c).FillWidth().Justify(ui.Center).Padding(4, 0).Children(func() {
						lbl := "加载更多回复"
						if loadingMore {
							lbl = "正在加载…"
						}
						if mobActionPill(c.Key("mob-fl-more"), nil, lbl, mp.SurfaceRaised, mp.Text, 30).Clicked() && !loadingMore {
							a.loadCommentFloor(track, parent, true)
						}
					})
				}
			}
		})
	})
}
