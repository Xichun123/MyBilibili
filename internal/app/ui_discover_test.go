package app

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

type fakeDiscoverProvider struct {
	mu           sync.Mutex
	hotPages     []int
	newCalls     int
	zoneBatches  []int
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
	f.mu.Lock()
	f.newCalls++
	f.mu.Unlock()
	return []bilibili.Track{
		{BVID: "BV1new001", Title: "新歌首发单曲", Artist: "新锐歌手", Duration: 0},
	}, nil
}

func (f *fakeDiscoverProvider) MusicZoneFeed(_ context.Context, displayID int) ([]bilibili.Track, error) {
	f.mu.Lock()
	f.zoneBatches = append(f.zoneBatches, displayID)
	f.mu.Unlock()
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

func TestDiscoverTabsAndRefreshWorkflows(t *testing.T) {
	newTestDiscoverApp := func(t *testing.T, withSeeds bool) (*App, *fakeDiscoverProvider) {
		t.Helper()
		tmp := t.TempDir()
		a, err := New(Options{
			StatePath:       filepath.Join(tmp, "state.json"),
			CacheDir:        filepath.Join(tmp, "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		t.Cleanup(func() { a.Close() })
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

	t.Run("ColdStartDesktopTabsAndRefreshPagination", func(t *testing.T) {
		a, fp := newTestDiscoverApp(t, false)
		if a.discoverTab.Peek() != DiscoverTabHot {
			t.Fatalf("cold start should default to DiscoverTabHot, got %v", a.discoverTab.Peek())
		}
		a.LoadDiscover()

		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		if !tt.HasText("热歌第1批A") {
			t.Fatalf("expected page 1 hot rank track, texts=%q", tt.Texts())
		}

		// 点击刷新按钮应翻到热歌榜第 2 批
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

		// 切到「新歌速递」：无时长条目的卡片不应渲染 00:00 角标
		if err := tt.Click("新歌速递"); err != nil {
			t.Fatalf("click 新歌速递: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.discoverSnapshot(DiscoverTabNew).loaded
		})
		tt.Frame()
		if !tt.HasText("新歌首发单曲") {
			t.Fatalf("expected new release track, texts=%q", tt.Texts())
		}

		// 切到「音乐区」并刷新两次，验证 display_id 递增换一批
		if err := tt.Click("音乐区"); err != nil {
			t.Fatalf("click 音乐区: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.discoverSnapshot(DiscoverTabZoneFeed).loaded
		})
		tt.Frame()
		if !tt.HasText("音乐区第1批推荐") {
			t.Fatalf("expected zone batch 1, texts=%q", tt.Texts())
		}
		if err := tt.Click("换一批 / 刷新"); err != nil {
			t.Fatalf("click refresh zone: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			st := a.discoverSnapshot(DiscoverTabZoneFeed)
			return !st.loading && st.page == 2
		})
		tt.Frame()
		if !tt.HasText("音乐区第2批推荐") {
			t.Fatalf("expected zone batch 2 after refresh, texts=%q", tt.Texts())
		}

		// 冷启动无曲库时切到「猜你喜欢」应显示引导并可一键回到热歌榜
		if err := tt.Click("猜你喜欢"); err != nil {
			t.Fatalf("click 猜你喜欢: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.discoverSnapshot(DiscoverTabForYou).loaded
		})
		tt.Frame()
		if !tt.HasText("先去逛热歌榜") {
			t.Fatalf("expected empty seed guide button, texts=%q", tt.Texts())
		}
		if err := tt.Click("先去逛热歌榜"); err != nil {
			t.Fatalf("click goto hot: %v", err)
		}
		tt.Frame()
		if a.discoverTab.Peek() != DiscoverTabHot || !tt.HasText("热歌第2批A") {
			t.Fatalf("expected cached hot tab page 2 without refetch, tab=%v", a.discoverTab.Peek())
		}

		fp.mu.Lock()
		hotCalls := len(fp.hotPages)
		fp.mu.Unlock()
		if hotCalls != 2 {
			t.Fatalf("expected hot rank cached on tab return (2 calls total), got %d", hotCalls)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("ForYouSeedSamplingDedupAndMobileUI", func(t *testing.T) {
		a, fp := newTestDiscoverApp(t, true)
		a.LoadDiscover()

		st1 := a.discoverSnapshot(DiscoverTabForYou)
		if !st1.loaded || st1.emptyNoSeeds || len(st1.tracks) == 0 {
			t.Fatalf("expected ForYou tracks from local seeds, got %+v", st1)
		}
		if st1.seedSummary == "" {
			t.Fatalf("expected non-empty seed summary")
		}
		// 种子自身应被剔除，共同推荐项应去重只保留一次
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

		// 移动端界面验证 4 段切换与渲染无响应式问题
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		if !tt.HasText("猜你喜欢") || !tt.HasText("热歌榜") || !tt.HasText("新歌速递") || !tt.HasText("音乐区") {
			t.Fatalf("expected all 4 discover segments visible on mobile, texts=%q", tt.Texts())
		}
		if err := tt.Click("热歌榜"); err != nil {
			t.Fatalf("mobile click 热歌榜: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.discoverSnapshot(DiscoverTabHot).loaded
		})
		tt.Frame()
		if !tt.HasText("热歌第1批A") {
			t.Fatalf("expected mobile hot rank track, texts=%q", tt.Texts())
		}
		fp.mu.Lock()
		relatedCalls := len(fp.relatedSeeds)
		fp.mu.Unlock()
		if relatedCalls != 6 {
			t.Fatalf("expected 6 related seed calls across two loads (3+3), got %d", relatedCalls)
		}
		assertCleanReactivity(t, tt)
	})
}
