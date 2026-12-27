package app

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

type fakeDiscoverProvider struct {
	mu           sync.Mutex
	hotPages     []int
	relatedSeeds []string
}

func (f *fakeDiscoverProvider) MusicHotRank(_ context.Context, page int) ([]bilibili.Track, error) {
	f.mu.Lock()
	f.hotPages = append(f.hotPages, page)
	f.mu.Unlock()
	return []bilibili.Track{
		{BVID: fmt.Sprintf("BV1hotP%dA", page), CID: int64(page*10 + 1), Title: fmt.Sprintf("热歌第%d批A", page), Artist: "歌手甲", Duration: 240},
		{BVID: fmt.Sprintf("BV1hotP%dB", page), CID: int64(page*10 + 2), Title: fmt.Sprintf("热歌第%d批B", page), Artist: "歌手乙", Duration: 215},
	}, nil
}

func (f *fakeDiscoverProvider) MusicNewReleases(_ context.Context) ([]bilibili.Track, error) {
	return []bilibili.Track{{BVID: "BV1new001", Title: "新歌首发单曲", Artist: "新锐歌手"}}, nil
}

func (f *fakeDiscoverProvider) MusicZoneFeed(_ context.Context, displayID int) ([]bilibili.Track, error) {
	return []bilibili.Track{
		{BVID: fmt.Sprintf("BV1zoneB%dA", displayID), CID: int64(displayID*10 + 1), Title: fmt.Sprintf("音乐区第%d批推荐", displayID), Artist: "UP主", Duration: 198},
	}, nil
}

func (f *fakeDiscoverProvider) RelatedTracks(_ context.Context, bvid string) ([]bilibili.Track, error) {
	f.mu.Lock()
	f.relatedSeeds = append(f.relatedSeeds, bvid)
	f.mu.Unlock()
	return []bilibili.Track{
		{BVID: bvid, Title: "种子自身应被排除", Artist: "原歌手", Duration: 200},
		{BVID: "BV1rel_" + bvid + "_1", Title: "相似推荐_" + bvid, Artist: "推荐歌手", Duration: 222},
		{BVID: "BV1rel_shared", Title: "共同相似曲目", Artist: "去重歌手", Duration: 185},
	}, nil
}

func (f *fakeDiscoverProvider) MusicPlaylists(_ context.Context, cat bilibili.PlaylistCategory, page int) ([]bilibili.PlaylistItem, error) {
	return []bilibili.PlaylistItem{
		{
			BVID:      fmt.Sprintf("BV1pl_%s_p%d_1", cat, page),
			Title:     fmt.Sprintf("[%s] 第%d批百首精选歌单", cat, page),
			Artist:    "宝藏歌单UP",
			Duration:  24000,
			PageCount: 120,
			Favorites: 56800,
		},
	}, nil
}

func TestDiscoverTabsAndRefreshWorkflows(t *testing.T) {
	newDiscoverApp := func(t *testing.T, withSeeds bool) (*App, *fakeDiscoverProvider) {
		t.Helper()
		a := newTestApp(t)
		fp := &fakeDiscoverProvider{}
		a.discoverSvc = fp
		if withSeeds {
			for i := 1; i <= 5; i++ {
				_, _ = a.store.ToggleFavorite(bilibili.Track{
					BVID:   fmt.Sprintf("BV1seed0%d", i),
					CID:    int64(i),
					Title:  fmt.Sprintf("我的红心%d", i),
					Artist: "收藏歌手",
				})
			}
			a.discoverTab.Set(DiscoverTabForYou)
		}
		return a, fp
	}

	t.Run("TabPaginationAndCaching", func(t *testing.T) {
		a, fp := newDiscoverApp(t, false)
		if a.discoverTab.Peek() != DiscoverTabHot {
			t.Fatalf("cold start should default to DiscoverTabHot, got %v", a.discoverTab.Peek())
		}
		a.LoadDiscover()

		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		if !tt.HasText("热歌第1批A") {
			t.Fatalf("expected page 1 hot rank track, texts=%q", tt.Texts())
		}

		// 刷新热歌榜应翻到第 2 批
		if err := tt.Click("换一批 / 刷新"); err != nil {
			t.Fatalf("click refresh: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			st := a.discoverSnapshot(DiscoverTabHot)
			return !st.loading && st.page == 2
		})
		tt.Frame()
		if !tt.HasText("热歌第2批A") {
			t.Fatalf("expected page 2 hot rank track after refresh, texts=%q", tt.Texts())
		}

		// 冷启动无曲库时切到「猜你喜欢」显示引导，返回热歌榜命中缓存不重发请求
		if err := tt.Click("猜你喜欢"); err != nil {
			t.Fatalf("click 猜你喜欢: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.discoverSnapshot(DiscoverTabForYou).loaded
		})
		tt.Frame()
		if err := tt.Click("先去逛热歌榜"); err != nil {
			t.Fatalf("click 先去逛热歌榜: %v", err)
		}
		tt.Frame()
		if a.discoverTab.Peek() != DiscoverTabHot || !tt.HasText("热歌第2批A") {
			t.Fatalf("expected cached hot tab page 2 on return, tab=%v", a.discoverTab.Peek())
		}

		fp.mu.Lock()
		hotCalls := len(fp.hotPages)
		fp.mu.Unlock()
		if hotCalls != 2 {
			t.Fatalf("expected hot rank cached on tab return (2 calls total), got %d", hotCalls)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("ForYouSeedSamplingAndDedup", func(t *testing.T) {
		a, fp := newDiscoverApp(t, true)
		a.LoadDiscover()

		st1 := a.discoverSnapshot(DiscoverTabForYou)
		if !st1.loaded || st1.emptyNoSeeds || len(st1.tracks) == 0 {
			t.Fatalf("expected ForYou tracks from local seeds, got %+v", st1)
		}
		// 种子自身应被剔除，共同相似推荐去重为 1 条
		sharedCount := 0
		for _, tr := range st1.tracks {
			if _, isSeed := st1.lastSeeds[tr.BVID]; isSeed {
				t.Fatalf("seed track %s should be excluded from ForYou results", tr.BVID)
			}
			if tr.BVID == "BV1rel_shared" {
				sharedCount++
			}
		}
		if sharedCount != 1 {
			t.Fatalf("expected shared related track deduplicated to 1, got %d", sharedCount)
		}

		// 刷新一次：5 首曲库抽 3 首，应优先抽到上次未用的 2 首新种子
		firstSeeds := st1.lastSeeds
		a.RefreshDiscover()
		st2 := a.discoverSnapshot(DiscoverTabForYou)
		newSeedCount := 0
		for bv := range st2.lastSeeds {
			if _, wasUsed := firstSeeds[bv]; !wasUsed {
				newSeedCount++
			}
		}
		if newSeedCount != 2 {
			t.Fatalf("expected 2 previously unused seeds prioritized on refresh, got %d (first=%v second=%v)", newSeedCount, firstSeeds, st2.lastSeeds)
		}
		fp.mu.Lock()
		relatedCalls := len(fp.relatedSeeds)
		fp.mu.Unlock()
		if relatedCalls != 6 {
			t.Fatalf("expected 6 related seed calls across two loads (3+3), got %d", relatedCalls)
		}
	})

	// 守卫自定义下拉刷新手势与底部过滚不误触刷新（规避 MyGo PullToRefresh 截获向上滚动缺陷）。
	t.Run("MobileDiscoverTouchPullToRefreshAndBottomSwipe", func(t *testing.T) {
		a, fp := newDiscoverApp(t, false)
		manyTracks := make([]bilibili.Track, 0, 16)
		for i := 1; i <= 16; i++ {
			manyTracks = append(manyTracks, bilibili.Track{
				BVID:     fmt.Sprintf("BV1mob%02d", i),
				CID:      int64(100 + i),
				Title:    fmt.Sprintf("移动端测试曲目%02d", i),
				Artist:   "测试歌手",
				Duration: 210,
			})
		}
		a.dataMu.Lock()
		a.discoverTabs[DiscoverTabHot] = discoverTabState{tracks: manyTracks, page: 1, loaded: true}
		a.dataMu.Unlock()

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		firstBefore, ok := tt.Find("移动端测试曲目01")
		if !ok {
			t.Fatalf("expected first mobile discover track visible")
		}

		// 1. 停顿超过 pressDelay (100ms) 后向上拖动，应正常滚动且不触发刷新
		tt.FingerDown(ui.Point{X: 195, Y: 520})
		tt.Advance(140 * time.Millisecond)
		tt.Frame()
		tt.FingerMove(ui.Point{X: 195, Y: 480})
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 195, Y: 220})
		tt.Advance(16 * time.Millisecond)
		tt.FingerUp(ui.Point{X: 195, Y: 220})
		tt.Advance(500 * time.Millisecond)
		tt.Frame()

		if firstAfter, ok := tt.Find("移动端测试曲目01"); ok && firstAfter.Y >= firstBefore.Y-20 {
			t.Fatalf("expected upward touch drag after hold to scroll list, beforeY=%.1f afterY=%.1f", firstBefore.Y, firstAfter.Y)
		}

		// 2. 连续向上滑到底部过滚不得触发刷新
		for range 6 {
			tt.FingerDown(ui.Point{X: 195, Y: 620})
			tt.Advance(16 * time.Millisecond)
			tt.FingerMove(ui.Point{X: 195, Y: 180})
			tt.Advance(16 * time.Millisecond)
			tt.FingerUp(ui.Point{X: 195, Y: 180})
			tt.Advance(400 * time.Millisecond)
			tt.Frame()
		}
		fp.mu.Lock()
		callsAtBottom := len(fp.hotPages)
		fp.mu.Unlock()
		if callsAtBottom != 0 {
			t.Fatalf("upward/bottom overscroll must not trigger refresh, got %d calls", callsAtBottom)
		}

		// 3. 滚回顶部后下拉超过阈值，触发 RefreshDiscover 换下一批
		for range 12 {
			tt.Scroll(ui.Point{X: 195, Y: 400}, 0, -500)
			tt.Frame()
		}
		tt.FingerDown(ui.Point{X: 195, Y: 260})
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 195, Y: 300})
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 195, Y: 480})
		tt.Advance(16 * time.Millisecond)
		tt.FingerMove(ui.Point{X: 195, Y: 620})
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
		tt.FingerUp(ui.Point{X: 195, Y: 620})

		waitCondition(t, 2*time.Second, func() bool {
			st := a.discoverSnapshot(DiscoverTabHot)
			return !st.loading && st.page == 2
		})
		for range 20 {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		if !tt.HasText("热歌第2批A") {
			t.Fatalf("expected page 2 hot rank after top pull-to-refresh, texts=%q", tt.Texts())
		}
		assertCleanReactivity(t, tt)
	})
}
