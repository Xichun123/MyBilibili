package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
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

func TestSearchTracksAndPlaylistsDesktopAndMobile(t *testing.T) {
	tmp := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(a.Close)

	fp := &fakeSearchProvider{
		videoPages: map[string]map[int][]bilibili.Track{
			"王力宏": {
				1: {
					{BVID: "BV1WLH001", Title: "王力宏 - 爱错 Live", Artist: "音乐现场", Duration: 245, Page: 1, Source: "搜索"},
				},
				2: {
					{BVID: "BV1WLH001", Title: "王力宏 - 爱错 Live（重复应去重）", Artist: "音乐现场", Duration: 245, Page: 1, Source: "搜索"},
					{BVID: "BV1WLH002", Title: "王力宏 - 唯一 无损现场", Artist: "音乐现场", Duration: 262, Page: 1, Source: "搜索"},
				},
			},
			"生僻词": {
				1: {
					{BVID: "BV1RARE01", Title: "生僻词单曲翻唱", Artist: "翻唱UP", Duration: 210, Page: 1, Source: "搜索"},
				},
			},
		},
		plPages: map[string]map[int][]bilibili.PlaylistItem{
			"王力宏": {
				1: {
					{
						BVID:      "BV1WLHPL1",
						Title:     "【Hi-Res无损】王力宏100首精选歌曲合集",
						Artist:    "皓晨音乐",
						Duration:  24098,
						PageCount: 97,
						Favorites: 10707,
						PlayCount: 920000,
					},
					{
						BVID:      "BV1WLHPL2",
						Title:     "王力宏MV和专辑歌曲全整理合集",
						Artist:    "Win7旗舰版",
						Duration:  50693,
						PageCount: 197,
						Favorites: 15234,
						PlayCount: 1800000,
					},
				},
				2: {
					{
						BVID:      "BV1WLHPL1", // 与第 1 页重复，应自动去重
						Title:     "【Hi-Res无损】王力宏100首精选歌曲合集",
						Artist:    "皓晨音乐",
						PageCount: 97,
					},
					{
						BVID:      "BV1WLHPL3",
						Title:     "王力宏第二页无损75首歌单",
						Artist:    "经典馆",
						Duration:  18200,
						PageCount: 75,
						Favorites: 3431,
					},
				},
			},
			"生僻词": {
				1: nil,
			},
		},
	}
	a.searchSvc = fp
	a.page.Set(PageSearch)

	// 1. 桌面端：先搜「王力宏」（默认单曲）-> 切到「歌单」自动触发歌单搜索 -> 切回「单曲」命中缓存不重复请求
	tt := ui.NewTester(a.View, 1220, 780)
	tt.Frame()

	a.RunSearch("王力宏")
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && a.searchTracksLoaded
	})
	tt.Frame()
	if !tt.HasText("王力宏 - 爱错 Live") {
		t.Fatalf("expected track search result, texts=%q", tt.Texts())
	}

	if err := tt.Click("歌单"); err != nil {
		t.Fatalf("click 歌单 segment: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoading && a.searchPlaylistLoaded
	})
	tt.Frame()
	if !tt.HasText("【Hi-Res无损】王力宏100首精选歌曲合集") || !tt.HasText("97P") || !tt.HasText("197P") {
		t.Fatalf("expected playlist search cards with page counts, texts=%q", tt.Texts())
	}
	if !tt.HasText("找到 2 个多 P 歌单 · 点卡片看全部曲目或直接连播") {
		t.Fatalf("expected playlist summary text, texts=%q", tt.Texts())
	}
	// 点击「加载更多歌单」应翻至第 2 页并自动去重追加（2 -> 3 个，同时隐藏加载更多按钮显示已加载全部）
	if err := tt.Click("加载更多歌单"); err != nil {
		t.Fatalf("click 加载更多歌单: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoadingMore && a.searchPlaylistPage == 2
	})
	for range 6 {
		tt.Advance(15 * time.Millisecond)
		tt.Frame()
		if tt.HasText("王力宏第二页无损75首歌单") {
			break
		}
	}
	if !tt.HasText("王力宏第二页无损75首歌单") || !tt.HasText("找到 3 个多 P 歌单 · 点卡片看全部曲目或直接连播") || !tt.HasText("已加载全部相关歌单") {
		t.Fatalf("expected page 2 deduplicated playlist appended and end notice shown, texts=%q", tt.Texts())
	}
	if shotDir := os.Getenv("MYBILI_AUDIT_SHOT_DIR"); shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
		a.darkMode.Set(true)
		for range 8 {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		saveTestPNG(t, tt, filepath.Join(shotDir, "01-desktop-search-playlists-dark.png"))
		a.darkMode.Set(false)
		for range 8 {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		saveTestPNG(t, tt, filepath.Join(shotDir, "02-desktop-search-playlists-light.png"))
	}

	// 切回「单曲」应复用已缓存结果，不再重复请求 SearchVideos
	if err := tt.Click("单曲"); err != nil {
		t.Fatalf("click 单曲 segment: %v", err)
	}
	tt.Frame()
	if !tt.HasText("王力宏 - 爱错 Live") {
		t.Fatalf("expected cached track result on return, texts=%q", tt.Texts())
	}
	fp.mu.Lock()
	vCalls := len(fp.videoQueries)
	plCalls := len(fp.plQueries)
	fp.mu.Unlock()
	if vCalls != 1 || plCalls != 2 {
		t.Fatalf("expected 1 video call and 2 playlist calls (page 1 + page 2), got video=%d playlist=%d", vCalls, plCalls)
	}
	// 单曲模式点击「加载更多」应翻至第 2 页并去重追加
	if err := tt.Click("加载更多"); err != nil {
		t.Fatalf("click 加载更多 tracks: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoadingMore && a.searchPage == 2
	})
	for range 6 {
		tt.Advance(15 * time.Millisecond)
		tt.Frame()
		if tt.HasText("王力宏 - 唯一 无损现场") {
			break
		}
	}
	if !tt.HasText("王力宏 - 唯一 无损现场") || !tt.HasText("共 2 条结果") {
		t.Fatalf("expected page 2 deduplicated track appended, texts=%q", tt.Texts())
	}

	// 2. 在歌单模式下搜索无多 P 歌单的生僻词，展示空态并可一键「切到单曲搜索」
	a.SelectSearchMode(SearchModePlaylists)
	a.RunSearch("生僻词")
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		done := !a.searchPlaylistLoading && a.searchPlaylistLoaded && a.searchPlaylistQuery == "生僻词"
		a.dataMu.RUnlock()
		return done
	})
	for range 6 {
		tt.Advance(15 * time.Millisecond)
		tt.Frame()
		if tt.HasText("切到单曲搜索") {
			break
		}
	}
	if !tt.HasText("未找到与「生僻词」相关的多 P 歌单") || !tt.HasText("切到单曲搜索") {
		t.Fatalf("expected empty playlist state with fallback button, texts=%q", tt.Texts())
	}
	if err := tt.Click("切到单曲搜索"); err != nil {
		t.Fatalf("click 切到单曲搜索: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && a.searchTracksLoaded && a.searchTracksQuery == "生僻词"
	})
	for range 6 {
		tt.Advance(15 * time.Millisecond)
		tt.Frame()
		if tt.HasText("生僻词单曲翻唱") {
			break
		}
	}
	if !tt.HasText("生僻词单曲翻唱") {
		t.Fatalf("expected fallback track search result, texts=%q", tt.Texts())
	}
	assertCleanReactivity(t, tt)

	// 3. 移动端（390x844 深/浅双主题）与窄屏桌面端截图：验证单曲/歌单切换、多 P 歌单卡片与清除结果
	a.SelectSearchMode(SearchModePlaylists)
	a.RunSearch("王力宏")
	waitCondition(t, 2*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchPlaylistLoading && a.searchPlaylistLoaded && a.searchPlaylistQuery == "王力宏"
	})
	if shotDir := os.Getenv("MYBILI_AUDIT_SHOT_DIR"); shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
		a.darkMode.Set(false)
		nt := ui.NewTester(a.View, 960, 700)
		for range 8 {
			nt.Advance(25 * time.Millisecond)
			nt.Frame()
		}
		saveTestPNG(t, nt, filepath.Join(shotDir, "03-desktop-search-playlists-narrow.png"))
	}
	mt := ui.NewTester(a.View, 390, 844)
	for _, dark := range []bool{true, false} {
		a.darkMode.Set(dark)
		for range 6 {
			mt.Advance(25 * time.Millisecond)
			mt.Frame()
		}
		if !mt.HasText("歌单结果 · 2 个") || !mt.HasText("【Hi-Res无损】王力宏100首精选歌曲合集") || !mt.HasText("97P") {
			t.Fatalf("mobile dark=%v: expected mobile playlist search cards, texts=%q", dark, mt.Texts())
		}
		if shotDir := os.Getenv("MYBILI_AUDIT_SHOT_DIR"); shotDir != "" {
			_ = os.MkdirAll(shotDir, 0o755)
			name := "06-mobile-search-playlists-light.png"
			if dark {
				name = "05-mobile-search-playlists-dark.png"
			}
			saveTestPNG(t, mt, filepath.Join(shotDir, name))
		}
		assertCleanReactivity(t, mt)
	}
	if err := mt.Click("清除结果"); err != nil {
		t.Fatalf("mobile click 清除结果: %v", err)
	}
	mt.Frame()
	if !mt.HasText("单独搜索 B 站歌单") {
		t.Fatalf("expected idle playlist search prompt after clear, texts=%q", mt.Texts())
	}
	assertCleanReactivity(t, mt)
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

func TestMobileSearchPlaylistLoadMoreIncrementalAndScroll(t *testing.T) {
	tmp := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(a.Close)

	page1 := makeSyntheticPlaylists(0, 40)
	page2 := makeSyntheticPlaylists(40, 10)

	// 预置前 40 张歌单封面缓存，验证已加载卡片脱离 coverVer 广播，不再被后续新封面唤醒。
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
	if !mt.HasText("歌单结果 · 40 个") || !mt.HasText("加载更多歌单") {
		t.Fatalf("expected 40 mobile playlists with load more button, texts=%q", mt.Texts())
	}

	// 1. 切换 loadingMore=true 时只应构建底部 4 张骨架卡片与状态行，不得销毁重建已挂载的 40 张歌单卡片；
	//    并且应立即提供额外可向下滚动的缓冲高度，确保在加载过程中继续下滑不会顶到死边。
	scrollSt := a.scrollStateFor("mob-scroll-search-0")
	maxYBeforeLoad := scrollSt.MaxY()
	beforeLoading := mt.Stats()
	a.dataMu.Lock()
	a.searchPlaylistLoadingMore = true
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
	mt.Frame()
	afterLoading := mt.Stats()
	loadingMade := afterLoading.Made - beforeLoading.Made
	maxYDuringLoad := scrollSt.MaxY()
	t.Logf("mobile load-more loading toggle (40 cards): Made=%d Bindings=%d maxY %.1f->%.1f", loadingMade, afterLoading.Bindings-beforeLoading.Bindings, maxYBeforeLoad, maxYDuringLoad)
	if loadingMade > 55 {
		t.Fatalf("loadingMore toggle rebuilt too many nodes (expected only 4 skeleton cards + status, got Made=%d)", loadingMade)
	}
	if maxYDuringLoad < maxYBeforeLoad+280 {
		t.Fatalf("expected loading skeleton cards to immediately expand scrollable room during load, before=%.1f during=%.1f", maxYBeforeLoad, maxYDuringLoad)
	}

	// 2. 追加第 2 页 10 张歌单（40 -> 50）应仅增量构建 10 张新卡，绝不重建已有 40 张卡。
	beforeAppend := mt.Stats()
	a.dataMu.Lock()
	a.searchPlaylistLoadingMore = false
	a.searchPlaylists = append(a.searchPlaylists, page2...)
	a.searchPlaylistPage = 2
	a.searchPlaylistHasMore = true
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
	mt.Frame()
	afterAppend := mt.Stats()
	appendMade := afterAppend.Made - beforeAppend.Made
	t.Logf("mobile load-more append 10 playlists (40->50): Made=%d Bindings=%d", appendMade, afterAppend.Bindings-beforeAppend.Bindings)
	if appendMade > 260 {
		t.Fatalf("appending 10 playlists rebuilt existing cards (got Made=%d, expected only 10 new cards + footer)", appendMade)
	}
	if !mt.HasText("歌单结果 · 50 个") || !mt.HasText("王力宏无损歌单合集 #50") {
		t.Fatalf("expected 50 playlists after append, texts=%q", mt.Texts())
	}

	// 3. 新封面就绪触发 coverVer 广播时，前 40 张已锁定封面的旧卡片不得被唤醒。
	beforeCover := mt.Stats()
	a.coverMu.Lock()
	a.covers[page2[0].CoverURL] = &cachedCover{bmp: dummyBmp}
	a.coverMu.Unlock()
	bumpSig(a.coverVer)
	mt.Frame()
	afterCover := mt.Stats()
	coverBindings := afterCover.Bindings - beforeCover.Bindings
	t.Logf("single new cover arrival with 50 mounted cards: Made=%d Bindings=%d", afterCover.Made-beforeCover.Made, coverBindings)
	if coverBindings > 40 {
		t.Fatalf("expected fixedCoverGetter to isolate already-loaded cards on coverVer bump, got Bindings=%d", coverBindings)
	}

	// 4. 追加后立刻向下滑动 ScrollView 必须可顺滑滚动到底部新卡片（无卡死/无法继续下拉）。
	rBefore, ok := mt.Find("王力宏无损歌单合集 #50")
	if !ok {
		t.Fatalf("expected card #50 rect")
	}
	for range 8 {
		mt.Scroll(ui.Point{X: 195, Y: 420}, 0, 400)
		mt.Frame()
	}
	rAfter, ok := mt.Find("王力宏无损歌单合集 #50")
	if !ok {
		t.Fatalf("expected card #50 rect after scroll")
	}
	if rAfter.Y >= rBefore.Y-500 {
		t.Fatalf("expected scroll to move card #50 upward significantly, beforeY=%.1f afterY=%.1f", rBefore.Y, rAfter.Y)
	}
	assertCleanReactivity(t, mt)
}
