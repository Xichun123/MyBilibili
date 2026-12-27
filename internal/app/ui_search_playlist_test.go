package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

type fakeSearchProvider struct {
	mu           sync.Mutex
	videoQueries []string
	plQueries    []string
	videoPages   map[string]map[int][]bilibili.Track
	plPages      map[string]map[int][]bilibili.PlaylistItem
	pageCounts   map[string]int
}

func (f *fakeSearchProvider) SearchVideosPage(_ context.Context, keyword string, page int) ([]bilibili.Track, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.videoQueries = append(f.videoQueries, keyword)
	pages := f.videoPages[keyword]
	res := append([]bilibili.Track(nil), pages[page]...)
	_, hasNext := pages[page+1]
	return res, hasNext, nil
}

func (f *fakeSearchProvider) SearchPlaylistsPage(_ context.Context, keyword string, page int) ([]bilibili.PlaylistItem, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.plQueries = append(f.plQueries, keyword)
	pages := f.plPages[keyword]
	res := append([]bilibili.PlaylistItem(nil), pages[page]...)
	_, hasNext := pages[page+1]
	return res, hasNext, nil
}

func (f *fakeSearchProvider) PageCount(_ context.Context, bvid string) (int, error) {
	f.mu.Lock()
	n := f.pageCounts[bvid]
	f.mu.Unlock()
	if n <= 0 {
		return 1, nil
	}
	return n, nil
}

func TestSearchPaginationDedupAndModeCache(t *testing.T) {
	a := newTestApp(t)
	fp := &fakeSearchProvider{
		videoPages: map[string]map[int][]bilibili.Track{
			"王力宏": {
				1: {{BVID: "BV1WLH001", Title: "王力宏 - 爱错 Live", Artist: "音乐现场", Duration: 245, Page: 1}},
				2: {
					{BVID: "BV1WLH001", Title: "王力宏 - 爱错 Live（重复应去重）", Artist: "音乐现场", Duration: 245, Page: 1},
					{BVID: "BV1WLH002", Title: "王力宏 - 唯一 无损现场", Artist: "音乐现场", Duration: 262, Page: 1},
				},
			},
			"生僻词": {
				1: {{BVID: "BV1RARE01", Title: "生僻词单曲翻唱", Artist: "翻唱UP", Duration: 210, Page: 1}},
			},
		},
		plPages: map[string]map[int][]bilibili.PlaylistItem{
			"王力宏": {
				1: {{BVID: "BV1WLHPL1", Title: "王力宏100首精选合集", Artist: "皓晨音乐", PageCount: 97, Favorites: 10707}},
				2: {
					{BVID: "BV1WLHPL1", Title: "王力宏100首精选合集", Artist: "皓晨音乐", PageCount: 97},
					{BVID: "BV1WLHPL3", Title: "王力宏第二页无损75首歌单", Artist: "经典馆", PageCount: 75},
				},
			},
			"生僻词": {1: nil},
		},
	}
	a.searchSvc = fp
	a.page.Set(PageSearch)

	tt := ui.NewTester(a.View, 1220, 780)
	tt.Frame()

	// 单曲搜 -> 切歌单自动加载 -> 加载更多去重 -> 切回单曲命中缓存不重发请求
	a.RunSearch("王力宏")
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && a.searchTracksLoaded
	})
	tt.Frame()

	if err := tt.Click("歌单"); err != nil {
		t.Fatalf("click 歌单: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoading && a.searchPlaylistLoaded
	})
	tt.Frame()
	if err := tt.Click("加载更多歌单"); err != nil {
		t.Fatalf("click 加载更多歌单: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoadingMore && a.searchPlaylistPage == 2
	})
	tt.Frame()
	if !tt.HasText("王力宏第二页无损75首歌单") || !tt.HasText("找到 2 个多 P 歌单 · 点卡片看全部曲目或直接连播") {
		t.Fatalf("expected deduplicated page 2 playlist appended, texts=%q", tt.Texts())
	}

	if err := tt.Click("单曲"); err != nil {
		t.Fatalf("click 单曲: %v", err)
	}
	tt.Frame()
	fp.mu.Lock()
	vCalls, plCalls := len(fp.videoQueries), len(fp.plQueries)
	fp.mu.Unlock()
	if vCalls != 1 || plCalls != 2 {
		t.Fatalf("expected cached track tab (1 video, 2 playlist calls), got video=%d playlist=%d", vCalls, plCalls)
	}

	// 空歌单结果支持一键切到单曲搜索
	a.SelectSearchMode(SearchModePlaylists)
	a.RunSearch("生僻词")
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoading && a.searchPlaylistLoaded && a.searchPlaylistQuery == "生僻词"
	})
	tt.Frame()
	if err := tt.Click("切到单曲搜索"); err != nil {
		t.Fatalf("click 切到单曲搜索: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && a.searchTracksLoaded && a.searchTracksQuery == "生僻词"
	})
	tt.Frame()
	if !tt.HasText("生僻词单曲翻唱") {
		t.Fatalf("expected fallback track result, texts=%q", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}

func makeSyntheticPlaylists(offset, n int) []bilibili.PlaylistItem {
	items := make([]bilibili.PlaylistItem, n)
	for i := range n {
		idx := offset + i + 1
		items[i] = bilibili.PlaylistItem{
			BVID:      fmt.Sprintf("BV1PL%07d", idx),
			Title:     fmt.Sprintf("王力宏无损歌单合集 #%02d", idx),
			Artist:    fmt.Sprintf("音乐馆 %02d", idx%8),
			CoverURL:  fmt.Sprintf("https://i0.hdslb.com/bfs/archive/pl_%02d.jpg", idx),
			Duration:  18000 + idx*60,
			PageCount: 20 + idx,
			Favorites: 500 + idx*10,
		}
	}
	return items
}

// TestMobileSearchPlaylistLoadMoreIncrementalAndScroll 守卫移动端歌单加载更多增量追加、
// 封面缓存隔离（renderFixedCover）及加载后可滚动性（规避 Android overscrollStretch 缺陷）。
func TestMobileSearchPlaylistLoadMoreIncrementalAndScroll(t *testing.T) {
	a := newTestApp(t)

	page1 := makeSyntheticPlaylists(0, 40)
	page2 := makeSyntheticPlaylists(40, 10)

	dummyImg := image.NewRGBA(image.Rect(0, 0, 8, 8))
	dummyImg.Set(0, 0, color.RGBA{R: 120, G: 80, B: 200, A: 255})
	dummyBmp := ui.NewBitmap(dummyImg)
	a.coverMu.Lock()
	for _, it := range page1 {
		a.covers[it.CoverURL] = &cachedCover{bmp: dummyBmp}
		a.coverOrder = append(a.coverOrder, it.CoverURL)
	}
	a.coverMu.Unlock()

	a.dataMu.Lock()
	a.searchPlaylists = append([]bilibili.PlaylistItem(nil), page1...)
	a.searchPlaylistLoaded = true
	a.searchPlaylistQuery = "王力宏"
	a.searchPlaylistPage = 1
	a.searchPlaylistHasMore = true
	a.dataMu.Unlock()
	a.searchMode.Set(SearchModePlaylists)
	a.page.Set(PageSearch)

	mt := ui.NewTester(a.View, 390, 844)
	mt.Frame()
	mt.Advance(350 * time.Millisecond)
	mt.Frame()

	// 1. loadingMore=true 仅增量构建骨架卡并立即扩展底部可滚动高度
	scrollSt := a.scrollStateFor("mob-scroll-search-0")
	maxYBeforeLoad := scrollSt.MaxY()
	beforeLoading := mt.Stats()
	a.dataMu.Lock()
	a.searchPlaylistLoadingMore = true
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
	mt.Frame()
	if made := mt.Stats().Made - beforeLoading.Made; made > 55 {
		t.Fatalf("loadingMore toggle rebuilt too many nodes (expected only skeleton cards + status, got Made=%d)", made)
	}
	if maxYDuringLoad := scrollSt.MaxY(); maxYDuringLoad < maxYBeforeLoad+280 {
		t.Fatalf("expected loading skeletons to expand scrollable room, before=%.1f during=%.1f", maxYBeforeLoad, maxYDuringLoad)
	}

	// 2. 追加第 2 页 10 张歌单（40 -> 50）不得重建已有 40 张卡
	beforeAppend := mt.Stats()
	a.dataMu.Lock()
	a.searchPlaylistLoadingMore = false
	a.searchPlaylists = append(a.searchPlaylists, page2...)
	a.searchPlaylistPage = 2
	a.searchPlaylistHasMore = true
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
	mt.Frame()
	if made := mt.Stats().Made - beforeAppend.Made; made > 260 {
		t.Fatalf("appending 10 playlists rebuilt existing cards (got Made=%d)", made)
	}
	if !mt.HasText("歌单结果 · 50 个") || !mt.HasText("王力宏无损歌单合集 #50") {
		t.Fatalf("expected 50 playlists after append, texts=%q", mt.Texts())
	}

	// 3. 新封面就绪触发 coverVer 广播时，已加载封面的旧卡片不得被唤醒
	beforeCover := mt.Stats()
	a.coverMu.Lock()
	a.covers[page2[0].CoverURL] = &cachedCover{bmp: dummyBmp}
	a.coverMu.Unlock()
	bumpSig(a.coverVer)
	mt.Frame()
	if bindings := mt.Stats().Bindings - beforeCover.Bindings; bindings > 40 {
		t.Fatalf("expected fixedCoverGetter to isolate already-loaded cards on coverVer bump, got Bindings=%d", bindings)
	}

	// 4. 追加后 ScrollView 必须能顺滑滚动到新卡片
	rBefore, ok := mt.Find("王力宏无损歌单合集 #50")
	if !ok {
		t.Fatalf("expected card #50 rect")
	}
	for range 8 {
		mt.Scroll(ui.Point{X: 195, Y: 420}, 0, 400)
		mt.Frame()
	}
	rAfter, ok := mt.Find("王力宏无损歌单合集 #50")
	if !ok || rAfter.Y >= rBefore.Y-500 {
		t.Fatalf("expected scroll to move card #50 upward significantly, beforeY=%.1f afterY=%.1f ok=%v", rBefore.Y, rAfter.Y, ok)
	}
	assertCleanReactivity(t, mt)
}
