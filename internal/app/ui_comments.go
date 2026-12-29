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
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
)

const (
	avatarCacheLimit  = 80
	commentFoldLines  = 5
	commentFoldRunes  = 180
	commentPageSize   = 20
	commentFloorLimit = 20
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
	a.lyricModalNetEaseOnly.Set(true)
	a.lyricSearchInput.Set(q)
	a.lyricModalOpen.Set(true)
	a.SearchLyricCandidates(q)
}

// OpenLyricSearchModal 打开常规「手搜歌词」弹窗。
func (a *App) OpenLyricSearchModal(track bilibili.Track) {
	q := cleanLyricQuery(track)
	a.lyricModalNetEaseOnly.Set(false)
	a.lyricSearchInput.Set(q)
	a.lyricModalOpen.Set(true)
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
	sameKey := a.commentTrackKey == track.Key()
	a.dataMu.RUnlock()
	if src == curSrc && sameKey {
		return
	}
	if src == comments.SourceBilibili && curSort == comments.SortRecommend {
		curSort = comments.SortHot
	}
	a.postMain(func() {
		a.commentMobileFloorID.Set("")
	})
	a.loadCommentsForTrack(track, src, curSort, true)
}

// SwitchCommentSort 切换评论排序（最热 / 最新 / 推荐）。
func (a *App) SwitchCommentSort(track bilibili.Track, sort comments.SortMode) {
	a.dataMu.RLock()
	curSrc := a.commentSource
	curSort := a.commentSort
	sameKey := a.commentTrackKey == track.Key()
	a.dataMu.RUnlock()
	if sort == curSort && sameKey {
		return
	}
	a.postMain(func() {
		a.commentMobileFloorID.Set("")
	})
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
	a.postMain(func() {
		a.resetScrollState(fmt.Sprintf("desk-cmt-scroll-%s-%s-%s", track.Key(), src, sort))
		a.resetScrollState(fmt.Sprintf("mob-cmt-scroll-%s-%s-%s", track.Key(), src, sort))
	})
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
		a.commentExpanded = make(map[string]bool)
		a.commentFloorOpen = make(map[string]bool)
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

	a.postMain(func() {
		if trackChanged {
			a.commentMobileFloorID.Set("")
		}
		bumpSig(a.commentsVer)
	})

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
		a.postBump(a.commentsVer)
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
	a.postBump(a.commentsVer)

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
			a.postBump(a.commentsVer)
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
		a.postBump(a.commentsVer)
	}()
}

// ToggleCommentFloor 展开或收起某条主评论的楼中楼回复；首次展开时按需拉取第一页。
func (a *App) ToggleCommentFloor(track bilibili.Track, comment comments.Comment, mobile bool) {
	if mobile {
		a.commentMobileFloorID.Set(comment.ID)
	} else {
		a.dataMu.Lock()
		if a.commentFloorOpen == nil {
			a.commentFloorOpen = make(map[string]bool)
		}
		if a.commentFloorOpen[comment.ID] {
			a.commentFloorOpen[comment.ID] = false
			a.dataMu.Unlock()
			a.postBump(a.commentsVer)
			return
		}
		a.commentFloorOpen[comment.ID] = true
		a.dataMu.Unlock()
	}

	a.dataMu.RLock()
	st := a.commentFloors[comment.ID]
	alreadyLoaded := st != nil && (st.loading || len(st.replies) > 0)
	a.dataMu.RUnlock()
	if alreadyLoaded {
		a.postBump(a.commentsVer)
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
	a.postBump(a.commentsVer)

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
		a.postBump(a.commentsVer)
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
		a.postBump(a.avatarVer)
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

func (a *App) renderCommentAvatar(url, author string, size float32, fallbackBg, fallbackFg style.Color) {
	getBmp := func() *ui.Bitmap {
		a.avatarVer.Get()
		return a.getCommentAvatar(url)
	}
	ui.Show(func() bool { return getBmp() != nil }, func() {
		ui.Image(func() ui.ImageSource { return getBmp() }).Fit(ui.Cover).Style(style.Width(size), style.Height(size)).
			Style(style.Radius(size/2), style.Overflow(style.Clip), style.NoShrink(true))
	})
	ui.Show(func() bool { return getBmp() == nil }, func() {
		ui.Box().Style(style.Width(size), style.Height(size), 
			style.Radius(size/2),
			style.Background(fallbackBg),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.NoShrink(true),
		).Children(func() {
			ui.Text(authorInitial(author)).Style(style.FontSize(size*0.42), style.FontWeight(700), style.TextColor(fallbackFg), style.NoWrap(true))
		})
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

// commentBodyFrameKey 用于稳定评论区主体容器，仅在曲目/评论源/排序/页面态切换时重建 ScrollView，
// 展开全文、展开/收起楼中楼或加载更多时保持 ScrollView 存活与滚动位置不跳顶。
type commentBodyFrameKey struct {
	trackKey string
	source   comments.Source
	sort     comments.SortMode
	mode     int // 0 no-track, 1 loading, 2 no-match, 3 error, 4 empty, 5 list
}

func (a *App) currentCommentBodyFrameKey() commentBodyFrameKey {
	a.playerVer.Get()
	a.commentsVer.Get()
	snap := a.player.Snapshot()
	if snap.Track == nil {
		return commentBodyFrameKey{mode: 0}
	}
	a.dataMu.RLock()
	src := a.commentSource
	sort := a.commentSort
	loading := a.commentLoading
	errMsg := a.commentErr
	matchSongID := a.commentMatchSongID
	itemCount := len(a.commentItems)
	a.dataMu.RUnlock()

	mode := 5
	switch {
	case loading:
		mode = 1
	case src == comments.SourceNetEase && matchSongID == "":
		mode = 2
	case errMsg != "":
		mode = 3
	case itemCount == 0:
		mode = 4
	}
	return commentBodyFrameKey{
		trackKey: snap.Track.Key(),
		source:   src,
		sort:     sort,
		mode:     mode,
	}
}

// renderDesktopCommentsPanel 渲染桌面端全屏正在播放页右侧「评论」面板（双源：网易云热评 + B 站评论）。
func (a *App) renderDesktopCommentsPanel(pal Palette, textMain, textSub, textMuted style.Color) {
	// 按需加载当前播放曲目的评论（放在 Watch 中避免在组件体写入信号）
	ui.Watch(func() string {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.Key()
		}
		return ""
	}, func(tk, _ string) {
		if tk != "" {
			if tr := a.player.Snapshot().Track; tr != nil {
				a.EnsureCommentsLoaded(*tr)
			}
		}
	})

	smallGlassPill := func(key, label, tip string, active bool, onClick func()) {
		bg := colorWhite.Alpha(0.08)
		fg := textSub
		if active {
			bg = colorWhite.Alpha(0.22)
			fg = textMain
		}
		attrs := []style.Attr{
			style.Padding(4, 10),
			style.Radius(12),
			style.HitSlop(4),
			style.Background(bg),
			style.Cursor(style.CursorPointer),
		}
		if !active {
			attrs = append(attrs, style.Hover(style.Background(colorWhite.Alpha(0.14))))
		}
		el := ui.Box().Key(key).Role(ui.RoleButton).Label(tip).Style(attrs...)
		el.Children(func() {
			ui.Text(label).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(fg), style.NoWrap(true))
		})
		el.OnClick(onClick)
	}

	ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill), style.Gap(10)).Children(func() {
		// 顶栏（双源切换、排序、来源匹配条）独立响应更新，不包裹 ScrollView
		ui.Dynamic(func() {
			a.playerVer.Get()
			a.commentsVer.Get()
			snap := a.player.Snapshot()
			if snap.Track == nil {
				return
			}
			track := *snap.Track

			a.dataMu.RLock()
			src := a.commentSource
			sort := a.commentSort
			loading := a.commentLoading
			total := a.commentTotal
			matchSongID := a.commentMatchSongID
			matchTitle := a.commentMatchTitle
			matchArtist := a.commentMatchArtist
			matchManual := a.commentMatchManual
			a.dataMu.RUnlock()

			// 工具栏：双源切换 + 排序切换 + 刷新
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					smallGlassPill("cmt-src-ne", "网易云热评", "切换至网易云音乐评论", src == comments.SourceNetEase, func() {
						a.SwitchCommentSource(track, comments.SourceNetEase)
					})
					smallGlassPill("cmt-src-bili", "B站评论", "切换至 B 站原视频评论", src == comments.SourceBilibili, func() {
						a.SwitchCommentSource(track, comments.SourceBilibili)
					})
					if total > 0 && !loading {
						ui.Text(comments.FormatCount(total)+" 条").Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true), style.Padding(0, 2))
					}
				})

				if !(src == comments.SourceNetEase && matchSongID == "" && !loading) {
					ui.Row().Style(style.Gap(5), style.Align(style.Center)).Children(func() {
						smallGlassPill("cmt-sort-hot", "最热", "按热度排序", sort == comments.SortHot, func() {
							a.SwitchCommentSort(track, comments.SortHot)
						})
						if src == comments.SourceNetEase {
							smallGlassPill("cmt-sort-rec", "推荐", "按网易云推荐排序", sort == comments.SortRecommend, func() {
								a.SwitchCommentSort(track, comments.SortRecommend)
							})
						}
						smallGlassPill("cmt-sort-new", "最新", "按时间排序", sort == comments.SortLatest, func() {
							a.SwitchCommentSort(track, comments.SortLatest)
						})
						iconButton(iconRefresh, 13, textMuted, "刷新评论").Key("cmt-refresh").OnClick(func() {
							a.RefreshComments(track)
						})
					})
				}
			})

			// 来源归属与纠偏提示条（解决 B 站标题噪声错配的核心入口）
			if src == comments.SourceNetEase && matchSongID != "" {
				ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Radius(9), style.Background(colorWhite.Alpha(0.055)), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
					prefix := "自动匹配："
					if matchManual {
						prefix = "已绑定："
					}
					label := prefix + "《" + matchTitle + "》"
					if matchArtist != "" {
						label += " - " + matchArtist
					}
					ui.Text(label).Style(style.FontSize(11.5), style.TextColor(textSub), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					btn := ui.Row().Key("cmt-rebind").Role(ui.RoleButton).Label("更换匹配的网易云歌曲").Style(
						style.Padding(3, 8),
						style.Radius(8),
						style.HitSlop(4),
						style.Gap(4),
						style.Align(style.Center),
						style.Background(colorWhite.Alpha(0.09)),
						style.Hover(style.Background(colorWhite.Alpha(0.16))),
						style.Cursor(style.CursorPointer),
					)
					btn.Children(func() {
						ui.Icon(iconSwap).Style(style.Width(11), style.Height(11), style.TextColor(textMain))
						ui.Text("换一首").Style(style.FontSize(11), style.TextColor(textMain), style.NoWrap(true))
					})
					btn.OnClick(func() {
						a.OpenCommentSongMatcher(track)
					})
				})
			} else if src == comments.SourceBilibili && track.TotalPages > 1 {
				ui.Row().Style(style.Width(style.Fill), style.Padding(5, 10), style.Radius(9), style.Background(colorWhite.Alpha(0.045)), style.Align(style.Center)).Children(func() {
					ui.Textf("该视频共 %dP，B 站评论区为整部合集共用", track.TotalPages).Style(style.FontSize(11.5), style.TextColor(textMuted), style.SingleLine(true))
				})
			}
		})

		// 评论主体区域：按结构帧键隔离，ScrollView 在列表态内持久存活，展开长评/楼中楼/加载更多绝不回顶
		ui.DynamicOn(a.currentCommentBodyFrameKey, func(fk commentBodyFrameKey) {
			switch fk.mode {
			case 0:
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text("播放歌曲后即可查看评论").Style(style.FontSize(14), style.TextColor(textMuted))
				})

			case 1:
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
					msg := "正在匹配网易云歌曲并加载热评…"
					if fk.source == comments.SourceBilibili {
						msg = "正在加载 B 站原视频评论…"
					}
					loadingNotice(msg, textSub, pal.Accent)
				})

			case 2:
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(0, 24)).Children(func() {
					ui.Icon(iconComment).Style(style.Width(28), style.Height(28), style.TextColor(textMuted))
					ui.Text("暂未自动匹配到对应的网易云原曲").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(textMain))
					ui.Text("B 站原创、翻唱或带修饰词的标题可能无法自动定位原曲，可手动搜索绑定，或直接看 B 站评论").Style(style.FontSize(12), style.TextColor(textMuted), style.TextAlign(style.Center), style.MaxWidth(360))
					ui.Row().Style(style.Gap(8), style.Padding(4, 0, 0, 0), style.Align(style.Center)).Children(func() {
						cta := ui.Box().Key("cmt-manual-match").Style(style.Padding(6, 14), style.Radius(14), style.Background(pal.Accent), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("手动搜索并绑定网易云歌曲")
						cta.Children(func() {
							ui.Text("手动搜索网易云歌曲").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(colorWhite), style.NoWrap(true))
						})
						cta.OnClick(func() {
							if tr := a.player.Snapshot().Track; tr != nil {
								a.OpenCommentSongMatcher(*tr)
							}
						})
						smallGlassPill("cmt-fallback-bili", "切到 B 站评论", "切换查看 B 站原视频评论", false, func() {
							if tr := a.player.Snapshot().Track; tr != nil {
								a.SwitchCommentSource(*tr, comments.SourceBilibili)
							}
						})
					})
				})

			case 3:
				ui.Dynamic(func() {
					a.commentsVer.Get()
					a.dataMu.RLock()
					errMsg := a.commentErr
					a.dataMu.RUnlock()
					ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(13.5), style.TextColor(textSub))
						smallGlassPill("cmt-retry", "重新加载", "重新加载评论", true, func() {
							if tr := a.player.Snapshot().Track; tr != nil {
								a.RefreshComments(*tr)
							}
						})
					})
				})

			case 4:
				ui.Column().Style(style.Grow(1), style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
					ui.Text("暂无评论").Style(style.FontSize(14), style.TextColor(textSub))
					if fk.source == comments.SourceNetEase {
						smallGlassPill("cmt-empty-rebind", "换一首匹配歌曲", "重新搜索网易云歌曲", false, func() {
							if tr := a.player.Snapshot().Track; tr != nil {
								a.OpenCommentSongMatcher(*tr)
							}
						})
					}
				})

			default:
				scrollKey := fmt.Sprintf("desk-cmt-scroll-%s-%s-%s", fk.trackKey, fk.source, fk.sort)
				ui.ScrollView().Key(scrollKey).ScrollbarStyle(ui.ScrollbarStyle{
					Thumb:  colorWhite.Alpha(0.24),
					Hover:  colorWhite.Alpha(0.42),
					Active: colorWhite.Alpha(0.56),
				}).TrackScroll(a.scrollStateFor(scrollKey)).Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(0, 12, 16, 0)).Children(func() {
						ui.Dynamic(func() {
							a.commentsVer.Get()
							snap := a.player.Snapshot()
							if snap.Track == nil {
								return
							}
							track := *snap.Track
							a.dataMu.RLock()
							items := append([]comments.Comment(nil), a.commentItems...)
							loadingMore := a.commentLoadingMore
							hasMore := a.commentHasMore
							guestLimited := a.commentGuestLimited
							a.dataMu.RUnlock()

							for i, item := range items {
								a.renderDesktopCommentCard(pal, track, item, i, textMain, textSub, textMuted)
							}

							if guestLimited {
								ui.Row().Style(style.Width(style.Fill), style.Padding(12, 14), style.Radius(12), style.Background(colorWhite.Alpha(0.075)), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(10)).Children(func() {
									ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
										ui.Text("未登录 B 站仅展示前 3 条热评").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(textMain))
										ui.Text("登录 B 站账号即可浏览完整评论区与楼中楼").Style(style.FontSize(11.5), style.TextColor(textMuted))
									})
									btn := ui.Box().Key("cmt-bili-login").Style(style.Padding(6, 12), style.Radius(14), style.Background(pal.Accent), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label("登录 B 站")
									btn.Children(func() {
										ui.Text("登录 B 站").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(colorWhite), style.NoWrap(true))
									})
									btn.OnClick(func() {
										a.OpenLoginModal()
									})
								})
							} else if hasMore {
								ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
									lbl := "加载更多评论"
									if loadingMore {
										lbl = "正在加载更多…"
									}
									smallGlassPill("cmt-load-more", lbl, "加载下一页评论", false, func() {
										if !loadingMore {
											a.LoadMoreComments(track)
										}
									})
								})
							} else if len(items) > 0 {
								ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(6, 0)).Children(func() {
									ui.Text("已展示全部评论").Style(style.FontSize(11.5), style.TextColor(textMuted))
								})
							}
						})
					})
				})
			}
		})
	})
}

func (a *App) renderDesktopCommentCard(pal Palette, track bilibili.Track, item comments.Comment, idx int, textMain, textSub, textMuted style.Color) {
	a.dataMu.RLock()
	expanded := a.commentExpanded[item.ID]
	floorOpen := a.commentFloorOpen[item.ID]
	a.dataMu.RUnlock()

	card := ui.Column().Key(fmt.Sprintf("desk-cmt-%d-%s", idx, item.ID)).Style(
		style.Width(style.Fill),
		style.Padding(12, 14),
		style.Radius(12),
		style.Gap(8),
		style.Background(colorWhite.Alpha(0.055)),
		style.Hover(style.Background(colorWhite.Alpha(0.08))),
	)

	card.Children(func() {
		// 顶部行：头像 + 作者/置顶/时间属地 + 右侧只读点赞数与复制按钮
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(10)).Children(func() {
				a.renderCommentAvatar(item.AvatarURL, item.Author, 30, colorWhite.Alpha(0.14), textMain)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Text(item.Author).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(textMain), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						if item.Pinned {
							ui.Box().Style(style.Padding(1, 6), style.Radius(6), style.Background(pal.Accent.Alpha(0.22)), style.NoShrink(true)).Children(func() {
								ui.Text("UP主置顶").Style(style.FontSize(10), style.FontWeight(600), style.TextColor(pal.AccentHover), style.NoWrap(true))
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
						ui.Text(meta).Style(style.FontSize(11), style.TextColor(textMuted), style.SingleLine(true))
					}
				})
			})

			ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
				if cnt := comments.FormatCount(item.LikedCount); cnt != "" {
					ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
						ui.Icon(iconThumbUp).Style(style.Width(12), style.Height(12), style.TextColor(textMuted))
						ui.Text(cnt).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true))
					})
				}
				iconButton(iconCopy, 13, textMuted, "复制评论").Key("desk-cmt-cp-" + item.ID).OnClick(func() {
					a.copyCommentText(item.Content)
				})
			})
		})

		// 评论正文（长评折叠支持展开全文/收起）
		displayText := item.Content
		folded, truncated := comments.FoldText(item.Content, commentFoldLines, commentFoldRunes)
		if truncated && !expanded {
			displayText = folded
		}
		ui.Text(displayText).Selectable().Style(style.FontSize(13.5), style.LineHeight(1.65), style.TextColor(textMain.Alpha(0.92)), style.Width(style.Fill))
		if truncated {
			lbl := "展开全文"
			if expanded {
				lbl = "收起"
			}
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				toggle := ui.Box().Key(fmt.Sprintf("desk-cmt-fold-%s", item.ID)).Style(style.Padding(2, 0), style.HitSlop(4), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(lbl)
				toggle.Children(func() {
					ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(pal.AccentHover), style.NoWrap(true))
				})
				toggle.OnClick(func() {
					a.dataMu.Lock()
					if a.commentExpanded == nil {
						a.commentExpanded = make(map[string]bool)
					}
					a.commentExpanded[item.ID] = !expanded
					a.dataMu.Unlock()
					bumpSig(a.commentsVer)
				})
			})
		}

		// B 站评论可点击空降时间戳胶囊
		if len(item.Timestamps) > 0 {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				for ti, ts := range item.Timestamps {
					ti, ts := ti, ts
					pill := ui.Box().Key(fmt.Sprintf("desk-cmt-ts-%s-%d", item.ID, ti)).
						Role(ui.RoleButton).Label("空降至 " + ts.Label).
						Style(
							style.Padding(3, 8),
							style.Radius(10),
							style.HitSlop(4),
							style.Background(pal.Accent.Alpha(0.18)),
							style.Hover(style.Background(pal.Accent.Alpha(0.28))),
							style.Cursor(style.CursorPointer),
						)
					pill.Children(func() {
						ui.Text("空降 "+ts.Label).Style(style.FontSize(11), style.FontFeatures("tnum"), style.FontWeight(600), style.TextColor(pal.AccentHover), style.NoWrap(true))
					})
					pill.OnClick(func() {
						a.player.Seek(time.Duration(ts.Seconds) * time.Second)
						a.showToast("已空降至 " + ts.Label)
					})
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
			ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(8), style.Background(colorWhite.Alpha(0.045)), style.Gap(8)).Children(func() {
				ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Radius(1), style.Background(pal.Accent.Alpha(0.55)), style.NoShrink(true))
				ui.Text(qText).Selectable().Style(style.FontSize(12), style.LineHeight(1.45), style.TextColor(qColor), style.Grow(1), style.MinWidth(0))
			})
		}

		// 楼中楼回复入口与内联展开列表
		if item.ReplyCount > 0 || len(item.PreviewReplies) > 0 {
			replyLabel := fmt.Sprintf("查看 %d 条回复", max(item.ReplyCount, len(item.PreviewReplies)))
			if floorOpen {
				replyLabel = "收起回复"
			}
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				floorBtn := ui.Row().Key(fmt.Sprintf("desk-cmt-floor-btn-%s", item.ID)).
					Role(ui.RoleButton).Label(replyLabel).
					Style(
						style.Padding(4, 10),
						style.Radius(8),
						style.HitSlop(4),
						style.Gap(4),
						style.Align(style.Center),
						style.Background(colorWhite.Alpha(0.065)),
						style.Hover(style.Background(colorWhite.Alpha(0.12))),
						style.Cursor(style.CursorPointer),
					)
				floorBtn.Children(func() {
					ui.Text(replyLabel).Style(style.FontSize(11.5), style.TextColor(textSub), style.NoWrap(true))
				})
				floorBtn.OnClick(func() {
					a.ToggleCommentFloor(track, item, false)
				})
			})

			if floorOpen {
				a.renderDesktopFloorReplies(track, item, textMain, textSub, textMuted)
			}
		}
	})
}

func (a *App) renderDesktopFloorReplies(track bilibili.Track, parent comments.Comment, textMain, textSub, textMuted style.Color) {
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
		replies = append([]comments.Comment(nil), st.replies...)
	}
	a.dataMu.RUnlock()

	if len(replies) == 0 && !loading && errMsg == "" && len(parent.PreviewReplies) > 0 {
		replies = parent.PreviewReplies
	}

	ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(10), style.Background(colorWhite.Alpha(0.04)), style.Gap(8)).Children(func() {
		switch {
		case loading:
			ui.Text("正在加载楼中楼回复…").Style(style.FontSize(12), style.TextColor(textMuted))
		case errMsg != "":
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text(errMsg).Style(style.FontSize(12), style.TextColor(textMuted))
				retry := ui.Box().Key("desk-fl-retry-"+parent.ID).Style(style.Padding(2, 8), style.Radius(8), style.HitSlop(4), style.Background(colorWhite.Alpha(0.1)), style.Cursor(style.CursorPointer))
				retry.Children(func() {
					ui.Text("重试").Style(style.FontSize(11), style.TextColor(textMain))
				})
				retry.OnClick(func() {
					a.loadCommentFloor(track, parent, false)
				})
			})
		case len(replies) == 0:
			ui.Text("暂无更多回复").Style(style.FontSize(12), style.TextColor(textMuted))
		default:
			for ri, rep := range replies {
				ui.Column().Key(fmt.Sprintf("desk-fl-%s-%d-%s", parent.ID, ri, rep.ID)).Style(style.Width(style.Fill), style.Gap(3)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(6)).Children(func() {
						ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).Children(func() {
							a.renderCommentAvatar(rep.AvatarURL, rep.Author, 20, colorWhite.Alpha(0.12), textMain)
							ui.Text(rep.Author).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(textMain), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
							meta := rep.TimeStr
							if rep.IPLocation != "" {
								if meta != "" {
									meta += " · "
								}
								meta += rep.IPLocation
							}
							if meta != "" {
								ui.Text(meta).Style(style.FontSize(10.5), style.TextColor(textMuted), style.SingleLine(true), style.NoShrink(true))
							}
						})
						if cnt := comments.FormatCount(rep.LikedCount); cnt != "" {
							ui.Row().Style(style.Align(style.Center), style.Gap(3), style.NoShrink(true)).Children(func() {
								ui.Icon(iconThumbUp).Style(style.Width(10.5), style.Height(10.5), style.TextColor(textMuted))
								ui.Text(cnt).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true))
							})
						}
					})
					body := rep.Content
					if rep.BeReplied != nil && !rep.BeReplied.Deleted && rep.BeReplied.Author != "" && rep.BeReplied.ID != parent.ID {
						body = "回复 @" + rep.BeReplied.Author + "：" + body
					}
					ui.Text(body).Selectable().Style(style.FontSize(12.5), style.LineHeight(1.45), style.TextColor(textMain.Alpha(0.86)), style.Padding(0, 0, 0, 26))
				})
			}
			if hasMore {
				moreLbl := "加载更多回复"
				if loadingMore {
					moreLbl = "正在加载…"
				}
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(2, 0, 0, 0)).Children(func() {
					moreBtn := ui.Box().Key("desk-fl-more-"+parent.ID).Role(ui.RoleButton).Label(moreLbl).Style(
						style.Padding(4, 12),
						style.Radius(10),
						style.HitSlop(4),
						style.Background(colorWhite.Alpha(0.08)),
						style.Hover(style.Background(colorWhite.Alpha(0.14))),
						style.Cursor(style.CursorPointer),
					)
					moreBtn.Children(func() {
						ui.Text(moreLbl).Style(style.FontSize(11.5), style.TextColor(darkPal.AccentHover), style.NoWrap(true))
					})
					moreBtn.OnClick(func() {
						if !loadingMore {
							a.loadCommentFloor(track, parent, true)
						}
					})
				})
			}
		}
	})
}

// renderMobileCommentsSheet 渲染移动端 Vaul 风格底部评论抽屉（支持网易云热评 + B 站评论双源与抽屉内楼中楼子视图）。
func (a *App) renderMobileCommentsSheet() {
	c := ui.Current()
	mp := mobilePaletteFor(true) // 正在播放页上呼出的深色评论抽屉，与全屏播放页视觉连贯

	ui.Watch(func() string {
		a.playerVer.Get()
		if tr := a.player.Snapshot().Track; tr != nil {
			return tr.Key()
		}
		return ""
	}, func(tk, _ string) {
		if tk == "" {
			a.commentSheetOpen.Set(false)
			return
		}
		if tr := a.player.Snapshot().Track; tr != nil {
			a.EnsureCommentsLoaded(*tr)
		}
	})

	getListH := func() float32 {
		winH := c.Size().Get().Height
		if winH <= 0 {
			winH = 844
		}
		return min(float32(520), max(float32(220), winH*0.56))
	}

	getTitle := func() string {
		a.commentsVer.Get()
		if a.commentMobileFloorID.Get() != "" {
			return "回复详情"
		}
		a.dataMu.RLock()
		total := a.commentTotal
		loading := a.commentLoading
		a.dataMu.RUnlock()
		if total > 0 && !loading {
			return "评论 · " + comments.FormatCount(total)
		}
		return "评论"
	}

	a.renderMobileBottomSheet(
		"mob-cmt",
		getTitle,
		"关闭评论",
		0.86,
		func() mobilePalette { return mp },
		func() {
			a.commentSheetOpen.Set(false)
			a.commentMobileFloorID.Set("")
		},
		func() {
			ui.DynamicOn(a.commentMobileFloorID.Get, func(floorID string) {
				if floorID != "" {
					a.renderMobileFloorSubView(mp, floorID, getListH)
					return
				}

				// 顶栏（双源切换、排序、归属条）独立响应更新，不包裹 ScrollView
				ui.Dynamic(func() {
					a.playerVer.Get()
					a.commentsVer.Get()
					snap := a.player.Snapshot()
					if snap.Track == nil {
						return
					}
					track := *snap.Track

					a.dataMu.RLock()
					src := a.commentSource
					sort := a.commentSort
					matchSongID := a.commentMatchSongID
					matchTitle := a.commentMatchTitle
					matchArtist := a.commentMatchArtist
					matchManual := a.commentMatchManual
					a.dataMu.RUnlock()

					// 双源分段切换
					mobSegmentedControl("mob-cmt-src", []string{"网易云热评", "B站评论"}, func() int {
						a.commentsVer.Get()
						a.dataMu.RLock()
						s := a.commentSource
						a.dataMu.RUnlock()
						if s == comments.SourceBilibili {
							return 1
						}
						return 0
					}, func() mobilePalette { return mp }, func(idx int) {
						if idx == 0 {
							a.SwitchCommentSource(track, comments.SourceNetEase)
						} else {
							a.SwitchCommentSource(track, comments.SourceBilibili)
						}
					})

					// 排序胶囊 + 刷新
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(6)).Children(func() {
						sortChip := func(key, lbl string, active bool, onClick func()) {
							bg, fg := mp.SurfaceRaised, mp.TextSub
							if active {
								bg, fg = mp.Accent, colorWhite
							}
							mobActionPill(nil, lbl, bg, fg, 28).Key(key).OnClick(onClick)
						}
						ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
							sortChip("mob-cmt-hot", "最热", sort == comments.SortHot, func() {
								a.SwitchCommentSort(track, comments.SortHot)
							})
							if src == comments.SourceNetEase {
								sortChip("mob-cmt-rec", "推荐", sort == comments.SortRecommend, func() {
									a.SwitchCommentSort(track, comments.SortRecommend)
								})
							}
							sortChip("mob-cmt-new", "最新", sort == comments.SortLatest, func() {
								a.SwitchCommentSort(track, comments.SortLatest)
							})
						})
						mobCircleIconBtn(iconRefresh, 15, 30, mp.TextSub, mp.SurfaceRaised, "刷新评论").Key("mob-cmt-refresh").OnClick(func() {
							a.RefreshComments(track)
						})
					})

					// 网易云歌曲匹配归属栏（含一键换绑）
					if src == comments.SourceNetEase && matchSongID != "" {
						ui.Row().Style(style.Width(style.Fill), style.Padding(7, 10), style.Radius(10), style.Background(mp.SurfaceRaised), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
							prefix := "自动匹配："
							if matchManual {
								prefix = "已绑定："
							}
							lbl := prefix + "《" + matchTitle + "》"
							if matchArtist != "" {
								lbl += " - " + matchArtist
							}
							ui.Text(lbl).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
							mobActionPill(iconSwap, "换一首", colorWhite.Alpha(0.10), mp.Text, 26).Key("mob-cmt-rebind").OnClick(func() {
								a.OpenCommentSongMatcher(track)
							})
						})
					} else if src == comments.SourceBilibili && track.TotalPages > 1 {
						ui.Row().Style(style.Width(style.Fill), style.Padding(6, 10), style.Radius(10), style.Background(mp.SurfaceRaised)).Children(func() {
							ui.Textf("合集共 %dP 共用原视频评论区", track.TotalPages).Style(style.FontSize(11.5), style.TextColor(mp.TextMuted), style.SingleLine(true))
						})
					}
				})

				// 主体列表区：ScrollView 随结构帧键持久存活并绑定 ScrollState，展开全文/加载更多/楼中楼返回均保持滚动位置
				ui.DynamicOn(a.currentCommentBodyFrameKey, func(fk commentBodyFrameKey) {
					switch fk.mode {
					case 0:
						return
					case 1:
						ui.Column().Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(getListH()) }), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
							msg := "正在加载网易云热评…"
							if fk.source == comments.SourceBilibili {
								msg = "正在加载 B 站评论…"
							}
							ui.Text(msg).Style(style.FontSize(13), style.TextColor(mp.TextSub))
						})

					case 2:
						ui.Column().Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(min(getListH(), 240)) }), style.Align(style.Center), style.Justify(style.Center), style.Gap(10), style.Padding(0, 12)).Children(func() {
							ui.Text("暂未自动匹配到网易云原曲").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text))
							ui.Text("可手动搜索对应原曲，或切到 B 站原视频评论").Style(style.FontSize(12), style.TextColor(mp.TextSub), style.TextAlign(style.Center))
							ui.Row().Style(style.Gap(8)).Children(func() {
								mobActionPill(iconSearch, "手动搜索歌曲", mp.Accent, colorWhite, 34).Key("mob-cmt-manual").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.OpenCommentSongMatcher(*tr)
									}
								})
								mobActionPill(nil, "B站评论", mp.SurfaceRaised, mp.Text, 34).Key("mob-cmt-bili").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.SwitchCommentSource(*tr, comments.SourceBilibili)
									}
								})
							})
						})

					case 3:
						ui.Dynamic(func() {
							a.commentsVer.Get()
							a.dataMu.RLock()
							errMsg := a.commentErr
							a.dataMu.RUnlock()
							ui.Column().Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(min(getListH(), 200)) }), style.Align(style.Center), style.Justify(style.Center), style.Gap(10)).Children(func() {
								ui.Text(errMsg).Style(style.FontSize(13), style.TextColor(mp.TextSub), style.TextAlign(style.Center))
								mobActionPill(iconRefresh, "重新加载", mp.Accent, colorWhite, 32).Key("mob-cmt-retry").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.RefreshComments(*tr)
									}
								})
							})
						})

					case 4:
						ui.Column().Style(style.Width(style.Fill), style.Height(func() style.Length { return style.Px(min(getListH(), 180)) }), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
							ui.Text("暂无评论").Style(style.FontSize(14), style.TextColor(mp.TextSub))
						})

					default:
						scrollKey := fmt.Sprintf("mob-cmt-scroll-%s-%s-%s", fk.trackKey, fk.source, fk.sort)
						scrollPadR := float32(12)
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							scrollPadR = 0
						}
						ui.ScrollView().Key(scrollKey).KeyboardDismiss().TrackScroll(a.scrollStateFor(scrollKey)).Style(style.Height(func() style.Length { return style.Px(getListH()) }), style.Width(style.Fill)).Children(func() {
							ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(0, scrollPadR, 16, 0)).Children(func() {
								ui.Dynamic(func() {
									a.commentsVer.Get()
									snap := a.player.Snapshot()
									if snap.Track == nil {
										return
									}
									track := *snap.Track
									a.dataMu.RLock()
									items := append([]comments.Comment(nil), a.commentItems...)
									loadingMore := a.commentLoadingMore
									hasMore := a.commentHasMore
									guestLimited := a.commentGuestLimited
									a.dataMu.RUnlock()

									for i, item := range items {
										a.renderMobileCommentCard(mp, track, item, i)
									}

									if guestLimited {
										ui.Row().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(12), style.Background(mp.SurfaceRaised), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(8)).Children(func() {
											ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
												ui.Text("未登录仅显示前 3 条热评").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(mp.Text))
												ui.Text("登录 B 站查看完整评论区").Style(style.FontSize(11), style.TextColor(mp.TextMuted))
											})
											mobActionPill(nil, "登录 B 站", mp.Accent, colorWhite, 30).Key("mob-cmt-login").OnClick(func() {
												a.OpenLoginModal()
											})
										})
									} else if hasMore {
										ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
											lbl := "加载更多评论"
											if loadingMore {
												lbl = "正在加载…"
											}
											mobActionPill(nil, lbl, mp.SurfaceRaised, mp.Text, 32).Key("mob-cmt-more").OnClick(func() {
												if !loadingMore {
													a.LoadMoreComments(track)
												}
											})
										})
									} else {
										ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
											ui.Text("已展示全部评论").Style(style.FontSize(11.5), style.TextColor(mp.TextMuted))
										})
									}
								})
							})
						})
					}
				})
			})
		},
	)
}

func (a *App) renderMobileCommentCard(mp mobilePalette, track bilibili.Track, item comments.Comment, idx int) {
	a.dataMu.RLock()
	expanded := a.commentExpanded[item.ID]
	a.dataMu.RUnlock()

	ui.Column().Key(fmt.Sprintf("mob-cmt-%d-%s", idx, item.ID)).Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(12), style.Background(mp.SurfaceRaised), style.Gap(7)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(6)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(8)).Children(func() {
				a.renderCommentAvatar(item.AvatarURL, item.Author, 28, colorWhite.Alpha(0.12), mp.Text)
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(1)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
						ui.Text(item.Author).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						if item.Pinned {
							ui.Box().Style(style.Padding(1, 5), style.Radius(6), style.Background(mp.Accent.Alpha(0.22)), style.NoShrink(true)).Children(func() {
								ui.Text("置顶").Style(style.FontSize(9.5), style.FontWeight(600), style.TextColor(darkPal.AccentHover), style.NoWrap(true))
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
						ui.Text(meta).Style(style.FontSize(10.5), style.TextColor(mp.TextMuted), style.SingleLine(true))
					}
				})
			})
			ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
				if cnt := comments.FormatCount(item.LikedCount); cnt != "" {
					ui.Row().Style(style.Align(style.Center), style.Gap(3)).Children(func() {
						ui.Icon(iconThumbUp).Style(style.Width(11.5), style.Height(11.5), style.TextColor(mp.TextMuted))
						ui.Text(cnt).Style(style.FontSize(11), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.NoWrap(true))
					})
				}
				mobCircleIconBtn(iconCopy, 13, 26, mp.TextMuted, style.Transparent, "复制评论").Key("mob-cmt-cp-" + item.ID).OnClick(func() {
					a.copyCommentText(item.Content)
				})
			})
		})

		displayText := item.Content
		folded, truncated := comments.FoldText(item.Content, commentFoldLines, commentFoldRunes)
		if truncated && !expanded {
			displayText = folded
		}
		ui.Text(displayText).Selectable().Style(style.FontSize(13.5), style.FontWeight(400), style.LineHeight(1.5), style.TextColor(mp.Text.Alpha(0.92)), style.Width(style.Fill))
		if truncated {
			lbl := "展开全文"
			if expanded {
				lbl = "收起"
			}
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				toggle := ui.Box().Key("mob-cmt-fold-"+item.ID).Style(style.Padding(2, 0), style.HitSlop(6, 4), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(lbl)
				toggle.Children(func() {
					ui.Text(lbl).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(darkPal.AccentHover), style.NoWrap(true))
				})
				toggle.OnClick(func() {
					a.dataMu.Lock()
					if a.commentExpanded == nil {
						a.commentExpanded = make(map[string]bool)
					}
					a.commentExpanded[item.ID] = !expanded
					a.dataMu.Unlock()
					bumpSig(a.commentsVer)
				})
			})
		}

		if len(item.Timestamps) > 0 {
			ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center), style.Wrap(true)).Children(func() {
				for ti, ts := range item.Timestamps {
					ti, ts := ti, ts
					mobActionPill(nil, "空降 "+ts.Label, mp.Accent.Alpha(0.20), darkPal.AccentHover, 24).
						Key(fmt.Sprintf("mob-cmt-ts-%s-%d", item.ID, ti)).
						OnClick(func() {
							a.player.Seek(time.Duration(ts.Seconds) * time.Second)
							a.showToast("已空降至 " + ts.Label)
						})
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
			ui.Row().Style(style.Width(style.Fill), style.Padding(6, 9), style.Radius(8), style.Background(colorWhite.Alpha(0.05)), style.Gap(7)).Children(func() {
				ui.Box().Style(style.Width(2), style.Height(style.Fill), style.Radius(1), style.Background(mp.Accent.Alpha(0.55)), style.NoShrink(true))
				ui.Text(qText).Selectable().Style(style.FontSize(11.5), style.LineHeight(1.4), style.TextColor(qCol), style.Grow(1), style.MinWidth(0))
			})
		}

		if item.ReplyCount > 0 || len(item.PreviewReplies) > 0 {
			lbl := fmt.Sprintf("查看 %d 条回复", max(item.ReplyCount, len(item.PreviewReplies)))
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				btn := ui.Row().Key("mob-cmt-fl-"+item.ID).Style(style.Height(26), style.Padding(0, 10), style.Radius(13), style.HitSlop(6, 4), style.Background(colorWhite.Alpha(0.08)), style.Align(style.Center), style.Gap(4), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(lbl)
				btn.Children(func() {
					ui.Text(lbl).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.NoWrap(true))
					ui.Icon(iconChevronRight).Style(style.Width(12), style.Height(12), style.TextColor(mp.TextMuted))
				})
				btn.OnClick(func() {
					a.ToggleCommentFloor(track, item, true)
				})
			})
		}
	})
}

func (a *App) renderMobileFloorSubView(mp mobilePalette, floorID string, getListH func() float32) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
		mobActionPill(iconChevronLeft, "返回全部评论", mp.SurfaceRaised, mp.Text, 30).Key("mob-fl-back").OnClick(func() {
			a.commentMobileFloorID.Set("")
		})
		ui.Dynamic(func() {
			a.commentsVer.Get()
			a.dataMu.RLock()
			var replyCnt int
			for i := range a.commentItems {
				if a.commentItems[i].ID == floorID {
					replyCnt = a.commentItems[i].ReplyCount
					break
				}
			}
			a.dataMu.RUnlock()
			if replyCnt > 0 {
				ui.Textf("共 %d 条回复", replyCnt).Style(style.FontSize(12), style.TextColor(mp.TextMuted), style.NoWrap(true))
			}
		})
	})

	flPadR := float32(12)
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		flPadR = 0
	}
	scrollKey := "mob-fl-scroll-" + floorID
	ui.ScrollView().Key(scrollKey).KeyboardDismiss().TrackScroll(a.scrollStateFor(scrollKey)).Style(style.Height(func() style.Length { return style.Px(getListH()) }), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(0, flPadR, 16, 0)).Children(func() {
			ui.Dynamic(func() {
				a.commentsVer.Get()
				snap := a.player.Snapshot()
				if snap.Track == nil {
					return
				}
				track := *snap.Track

				a.dataMu.RLock()
				var parent *comments.Comment
				for i := range a.commentItems {
					if a.commentItems[i].ID == floorID {
						cp := a.commentItems[i]
						parent = &cp
						break
					}
				}
				st := a.commentFloors[floorID]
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
					replies = append([]comments.Comment(nil), st.replies...)
				}
				a.dataMu.RUnlock()

				if parent == nil {
					return
				}
				if len(replies) == 0 && !loading && errMsg == "" && len(parent.PreviewReplies) > 0 {
					replies = parent.PreviewReplies
				}

				// 原主评论卡片
				ui.Column().Style(style.Width(style.Fill), style.Padding(10, 12), style.Radius(12), style.Background(mp.SurfaceRaised), style.Gap(6)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
						a.renderCommentAvatar(parent.AvatarURL, parent.Author, 26, colorWhite.Alpha(0.12), mp.Text)
						ui.Text(parent.Author).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
						ui.Text("楼主").Style(style.FontSize(10.5), style.TextColor(mp.Accent), style.NoWrap(true), style.NoShrink(true))
					})
					ui.Text(parent.Content).Selectable().Style(style.FontSize(13.5), style.LineHeight(1.5), style.TextColor(mp.Text))
				})

				switch {
				case loading:
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(20, 0)).Children(func() {
						ui.Text("正在加载回复…").Style(style.FontSize(13), style.TextColor(mp.TextSub))
					})
				case errMsg != "":
					ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8), style.Padding(16, 0)).Children(func() {
						ui.Text(errMsg).Style(style.FontSize(12.5), style.TextColor(mp.TextSub))
						mobActionPill(iconRefresh, "重试", mp.Accent, colorWhite, 30).Key("mob-fl-retry").OnClick(func() {
							a.loadCommentFloor(track, *parent, false)
						})
					})
				case len(replies) == 0:
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(16, 0)).Children(func() {
						ui.Text("暂无更多回复").Style(style.FontSize(12.5), style.TextColor(mp.TextMuted))
					})
				default:
					for ri, rep := range replies {
						ui.Column().Key(fmt.Sprintf("mob-fl-item-%d-%s", ri, rep.ID)).Style(style.Width(style.Fill), style.Padding(9, 12), style.Radius(10), style.Background(colorWhite.Alpha(0.05)), style.Gap(4)).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(6)).Children(func() {
									a.renderCommentAvatar(rep.AvatarURL, rep.Author, 22, colorWhite.Alpha(0.12), mp.Text)
									ui.Text(rep.Author).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.Shrink(1), style.MinWidth(0))
									if rep.TimeStr != "" {
										ui.Text(rep.TimeStr).Style(style.FontSize(10.5), style.TextColor(mp.TextMuted), style.SingleLine(true), style.NoShrink(true))
									}
								})
								if cnt := comments.FormatCount(rep.LikedCount); cnt != "" {
									ui.Row().Style(style.Align(style.Center), style.Gap(3), style.NoShrink(true)).Children(func() {
										ui.Icon(iconThumbUp).Style(style.Width(11), style.Height(11), style.TextColor(mp.TextMuted))
										ui.Text(cnt).Style(style.FontSize(10.5), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.NoWrap(true))
									})
								}
							})
							body := rep.Content
							if rep.BeReplied != nil && !rep.BeReplied.Deleted && rep.BeReplied.Author != "" && rep.BeReplied.ID != parent.ID {
								body = "回复 @" + rep.BeReplied.Author + "：" + body
							}
							ui.Text(body).Selectable().Style(style.FontSize(13), style.FontWeight(400), style.LineHeight(1.48), style.TextColor(mp.Text.Alpha(0.88)))
						})
					}
					if hasMore {
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
							lbl := "加载更多回复"
							if loadingMore {
								lbl = "正在加载…"
							}
							mobActionPill(nil, lbl, mp.SurfaceRaised, mp.Text, 30).Key("mob-fl-more").OnClick(func() {
								if !loadingMore {
									a.loadCommentFloor(track, *parent, true)
								}
							})
						})
					}
				}
			})
		})
	})
}
