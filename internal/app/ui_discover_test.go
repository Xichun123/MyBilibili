package app

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

type fakeDiscoverProvider struct {
	mu            sync.Mutex
	hotPages      []int
	newCalls      int
	zoneBatches   []int
	relatedSeeds  []string
	playlistCalls []string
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

func (f *fakeDiscoverProvider) MusicPlaylists(_ context.Context, cat bilibili.PlaylistCategory, page int) ([]bilibili.PlaylistItem, error) {
	f.mu.Lock()
	f.playlistCalls = append(f.playlistCalls, fmt.Sprintf("%s:%d", cat, page))
	f.mu.Unlock()
	return []bilibili.PlaylistItem{
		{
			BVID:      fmt.Sprintf("BV1pl_%s_p%d_1", cat, page),
			Title:     fmt.Sprintf("[%s] 第%d批百首精选歌单", cat, page),
			Artist:    "宝藏歌单UP",
			Duration:  24000,
			PageCount: 120,
			Favorites: 56800,
			PlayCount: 1200000,
		},
		{
			BVID:      fmt.Sprintf("BV1pl_%s_p%d_2", cat, page),
			Title:     fmt.Sprintf("[%s] 第%d批舒缓合集", cat, page),
			Artist:    "听歌小站",
			Duration:  14400,
			PageCount: 60,
			Favorites: 4200,
			PlayCount: 180000,
		},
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

		// 移动端界面验证 5 段切换与渲染无响应式问题
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		for _, lbl := range mobileDiscoverTabLabels {
			if !tt.HasText(lbl) {
				t.Fatalf("expected discover segment %q visible on mobile, texts=%q", lbl, tt.Texts())
			}
		}
		if err := tt.Click("热歌"); err != nil {
			t.Fatalf("mobile click 热歌: %v", err)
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

	t.Run("MobileDiscoverTouchPullToRefreshAndBottomSwipe", func(t *testing.T) {
		a, fp := newTestDiscoverApp(t, false)
		// 生成足够多曲目确保移动端发现页可滚动到底部
		var manyTracks []bilibili.Track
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
		a.discoverTabs[DiscoverTabHot] = discoverTabState{
			tracks: manyTracks,
			page:   1,
			loaded: true,
		}
		a.dataMu.Unlock()

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		firstBefore, ok := tt.Find("移动端测试曲目01")
		if !ok {
			t.Fatalf("expected first mobile discover track visible")
		}

		// 1) 在空白处停顿超过 pressDelay (100ms) 后向上拖动，应正常滚动而不是被外层下拉刷新截获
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
		fp.mu.Lock()
		callsAfterScroll := len(fp.hotPages)
		fp.mu.Unlock()
		if callsAfterScroll != 0 {
			t.Fatalf("upward scroll must not trigger refresh, got %d calls", callsAfterScroll)
		}

		// 2) 连续向上滑到底部再向上划一次，不应触发刷新且保持响应式纯净
		for i := 0; i < 6; i++ {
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
			t.Fatalf("bottom overscroll swipe must not trigger refresh, got %d calls", callsAtBottom)
		}

		// 3) 滚回顶部后下拉超过阈值，应触发 RefreshDiscover 换下一批
		for i := 0; i < 12; i++ {
			tt.Scroll(ui.Point{X: 195, Y: 400}, 0, -500)
			tt.Frame()
		}
		if firstTop, ok := tt.Find("移动端测试曲目01"); !ok || firstTop.Y < firstBefore.Y-2 {
			t.Fatalf("expected scrolled back to top before pull test, ok=%v topY=%.1f wantY=%.1f", ok, firstTop.Y, firstBefore.Y)
		}
		fp.mu.Lock()
		callsBeforePull := len(fp.hotPages)
		fp.mu.Unlock()
		if callsBeforePull != 0 {
			t.Fatalf("scrolling back to top must not trigger refresh, got %d calls", callsBeforePull)
		}

		// 在顶部执行一次标准下拉刷新手势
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
		for i := 0; i < 20; i++ {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		if !tt.HasText("热歌第2批A") {
			t.Fatalf("expected page 2 hot rank after top pull-to-refresh, texts=%q", tt.Texts())
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MultiPPlaylistsDesktopAndMobileCategories", func(t *testing.T) {
		a, fp := newTestDiscoverApp(t, false)
		a.LoadDiscover()

		// 桌面端：切换到「歌单」，验证默认精选、切换「学习」分类、刷新换一批、返回已缓存分类不重复请求
		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		if err := tt.Click("歌单"); err != nil {
			t.Fatalf("desktop click 歌单: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.playlistSnapshot(bilibili.PlaylistCatFeatured).loaded
		})
		tt.Frame()
		if !tt.HasText("[featured] 第1批百首精选歌单") || !tt.HasText("120P") || !tt.HasText("5.7万收藏") {
			t.Fatalf("expected featured playlist card with 120P and favorites badge, texts=%q", tt.Texts())
		}
		if tt.HasText("播放全部") {
			t.Fatalf("did not expect top 播放全部 button on playlists tab")
		}
		// 切换到「学习」分类
		if err := tt.Click("学习"); err != nil {
			t.Fatalf("desktop click 学习: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.playlistSnapshot(bilibili.PlaylistCatStudy).loaded
		})
		tt.Frame()
		if !tt.HasText("[study] 第1批百首精选歌单") {
			t.Fatalf("expected study playlist card, texts=%q", tt.Texts())
		}
		// 刷新「学习」分类换第 2 批
		if err := tt.Click("换一批 / 刷新"); err != nil {
			t.Fatalf("desktop refresh study playlists: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			st := a.playlistSnapshot(bilibili.PlaylistCatStudy)
			return !st.loading && st.page == 2
		})
		tt.Frame()
		if !tt.HasText("[study] 第2批百首精选歌单") {
			t.Fatalf("expected study page 2 after refresh, texts=%q", tt.Texts())
		}
		// 切回「精选」命中缓存，不应多发请求
		if err := tt.Click("精选"); err != nil {
			t.Fatalf("desktop click 精选: %v", err)
		}
		tt.Frame()
		if !tt.HasText("[featured] 第1批百首精选歌单") {
			t.Fatalf("expected cached featured playlist on return, texts=%q", tt.Texts())
		}
		fp.mu.Lock()
		callsCount := len(fp.playlistCalls)
		fp.mu.Unlock()
		if callsCount != 3 {
			t.Fatalf("expected 3 playlist fetches (featured:1, study:1, study:2), got %d (%v)", callsCount, fp.playlistCalls)
		}
		assertCleanReactivity(t, tt)

		// 移动端：390x844 验证歌单 Tab、分类胶囊与深浅双主题渲染
		mtt := ui.NewTester(a.View, 390, 844)
		for _, dark := range []bool{true, false} {
			a.darkMode.Set(dark)
			for step := 0; step < 8; step++ {
				mtt.Advance(25 * time.Millisecond)
				mtt.Frame()
			}
			if !mtt.HasText("[featured] 第1批百首精选歌单") || !mtt.HasText("120P") {
				t.Fatalf("mobile dark=%v: expected featured playlist rendered, texts=%q", dark, mtt.Texts())
			}
			assertCleanReactivity(t, mtt)
		}
		// 移动端点击「学习」胶囊切回已缓存的第 2 批
		if err := mtt.Click("学习"); err != nil {
			t.Fatalf("mobile click 学习: %v", err)
		}
		mtt.Frame()
		if !mtt.HasText("[study] 第2批百首精选歌单") {
			t.Fatalf("mobile expected cached study page 2, texts=%q", mtt.Texts())
		}
		assertCleanReactivity(t, mtt)
	})
}

func TestDeskSpringSegmentedEqualColumnsAndCenteredPill(t *testing.T) {
	cases := []struct {
		name  string
		width float32 // 0 表示自适应宽度（auto），>0 表示显式定宽
	}{
		{name: "AutoWidthUnequalLabels", width: 0},
		{name: "FixedWidthUnequalLabels", width: 360},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			active := ui.NewSignal(0)
			pal := paletteFor(false)
			labels := []string{"猜你喜欢", "热歌榜", "新歌速递", "音乐区"}
			tt := ui.NewTester(func() {
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(16), style.Align(style.Start), style.Background(pal.Canvas)).Children(func() {
					seg := deskSpringSegmented("seg-eq", labels, active.Get, func() Palette { return pal }, false, func(i int) {
						active.Set(i)
					})
					if tc.width > 0 {
						seg.Style(style.Width(tc.width))
					}
				})
			}, 600, 120)
			tt.Frame()

			var rects [4]ui.Rect
			for i, lbl := range labels {
				r, ok := tt.Find(lbl)
				if !ok {
					t.Fatalf("segment %q not found", lbl)
				}
				rects[i] = r
			}

			// 所有分段宽度必须一致，且连续贴合，从而与 track.Draw 按 segW=innerW/n 绘制的胶囊和分隔线严格对齐。
			w0 := rects[0].W
			for i := 1; i < len(rects); i++ {
				if diff := rects[i].W - w0; diff < -0.5 || diff > 0.5 {
					t.Fatalf("unequal segment widths: seg[0](%q)=%.2f vs seg[%d](%q)=%.2f (all=%+v)",
						labels[0], w0, i, labels[i], rects[i].W, rects)
				}
				wantX := rects[0].X + float32(i)*w0
				if diff := rects[i].X - wantX; diff < -0.5 || diff > 0.5 {
					t.Fatalf("misaligned segment[%d] (%q): X=%.2f want=%.2f (all=%+v)",
						i, labels[i], rects[i].X, wantX, rects)
				}
			}

			// 像素级验证：分别选中「猜你喜欢」和「热歌榜」时，白色激活胶囊的左右边界与目标按钮边界重合。
			for _, targetIdx := range []int{0, 1} {
				active.Set(targetIdx)
				for step := 0; step < 30; step++ {
					tt.Advance(25 * time.Millisecond)
					tt.Frame()
				}
				img := tt.Image()
				b := img.Bounds()
				sampleY := int(rects[targetIdx].Y + 4)
				// 仅在轨道内部区域 [rects[0].X-2, rects[3].X+rects[3].W+2] 扫描纯白激活胶囊像素
				scanL := max(b.Min.X, int(rects[0].X)-2)
				scanR := min(b.Max.X, int(rects[len(rects)-1].X+rects[len(rects)-1].W)+2)
				minX, maxX := scanR, scanL
				for x := scanL; x < scanR; x++ {
					r, g, bl, _ := img.At(x, sampleY).RGBA()
					if r>>8 >= 252 && g>>8 >= 252 && bl>>8 >= 252 {
						if x < minX {
							minX = x
						}
						if x > maxX {
							maxX = x
						}
					}
				}
				wantL := int(rects[targetIdx].X)
				wantR := int(rects[targetIdx].X + rects[targetIdx].W)
				if minX > maxX || absInt(minX-wantL) > 2 || absInt(maxX-wantR) > 2 {
					t.Fatalf("active=%d (%q) white pill pixels [%d..%d] misaligned with button [%d..%d]",
						targetIdx, labels[targetIdx], minX, maxX, wantL, wantR)
				}
			}
			assertCleanReactivity(t, tt)
		})
	}
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func TestMobileDiscoverLightDarkAndFadeCoverIntegrity(t *testing.T) {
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
	defer a.Close()

	// 预置两条曲目与一张真实纯色封面位图，验证占位淡入与深浅双主题无嵌套 Clip 渲染一致性
	covImg := image.NewRGBA(image.Rect(0, 0, 80, 50))
	for y := 0; y < 50; y++ {
		for x := 0; x < 80; x++ {
			covImg.SetRGBA(x, y, color.RGBA{R: 220, G: 72, B: 96, A: 255})
		}
	}
	const covURL = "https://example.com/test-cover-mob.jpg"
	a.coverMu.Lock()
	a.covers[covURL] = &cachedCover{bmp: ui.NewBitmap(covImg), accent: style.Hex("#DC4860")}
	a.coverMu.Unlock()

	tracks := []bilibili.Track{
		{BVID: "BV1cov001", CID: 1, Title: "带封面卡片测试", Artist: "测试歌手", Duration: 195, CoverURL: covURL},
		{BVID: "BV1cov002", CID: 2, Title: "占位加载卡片测试", Artist: "占位歌手", Duration: 210},
	}
	a.dataMu.Lock()
	a.discoverTabs[DiscoverTabHot] = discoverTabState{tracks: tracks, page: 1, loaded: true}
	a.dataMu.Unlock()

	tt := ui.NewTester(a.View, 390, 844)
	for _, dark := range []bool{true, false} {
		a.darkMode.Set(dark)
		for step := 0; step < 15; step++ {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		if !tt.HasText("带封面卡片测试") || !tt.HasText("占位加载卡片测试") {
			t.Fatalf("dark=%v: expected both discover cards rendered, texts=%q", dark, tt.Texts())
		}
		// 检查加载完成后的封面像素已实际绘制到卡片封面区域（cardRect.Y 为卡片顶部）
		cardRect, ok := tt.Find("带封面卡片测试")
		if !ok {
			t.Fatalf("dark=%v: card rect not found", dark)
		}
		img := tt.Image()
		sampleX := int(cardRect.X + cardRect.W*0.5)
		sampleY := int(cardRect.Y + 40)
		r, g, b, _ := img.At(sampleX, sampleY).RGBA()
		if r>>8 < 180 || g>>8 > 110 || b>>8 > 130 {
			t.Fatalf("dark=%v: expected red cover pixel at (%d,%d), got rgb(%d,%d,%d)", dark, sampleX, sampleY, r>>8, g>>8, b>>8)
		}
		// 展开并收起底部抽屉，确保无抽屉时透明优化与有抽屉时景深底色正常切换
		a.queueDrawerOpen.Set(true)
		for step := 0; step < 10; step++ {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		a.queueDrawerOpen.Set(false)
		for step := 0; step < 10; step++ {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		assertCleanReactivity(t, tt)
	}
}

func TestDiscoverSeedSummaryTruncatesLongTitle(t *testing.T) {
	got := formatDiscoverSeedSummary([]bilibili.Track{
		{BVID: "BV1LONG1", CID: 1, Title: "终于明白为什么反派会因为一首歌而住手了现场无损完整版"},
		{BVID: "BV1LONG2", CID: 2, Title: "第二首"},
		{BVID: "BV1LONG3", CID: 3, Title: "第三首"},
	})
	want := "根据《终于明白为什么反派会因为…》等 3 首喜欢与常听推荐，点刷新换一批"
	if got != want {
		t.Fatalf("formatDiscoverSeedSummary = %q, want %q", got, want)
	}

	short := formatDiscoverSeedSummary([]bilibili.Track{
		{BVID: "BV1SHORT1", CID: 1, Title: "夜曲"},
	})
	if short != "根据《夜曲》推荐相似曲风" {
		t.Fatalf("unexpected short summary: %q", short)
	}
}

func TestMobileCardBadgeReflectsPausedState(t *testing.T) {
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
	tr := bilibili.Track{BVID: "BV1BADGE001", CID: 11, Title: "徽章状态测试曲", Artist: "测试歌手", Duration: 185}

	a.dataMu.Lock()
	a.discoverTabs[DiscoverTabHot] = discoverTabState{
		tracks: []bilibili.Track{tr},
		loaded: true,
	}
	a.dataMu.Unlock()
	a.discoverTab.Set(DiscoverTabHot)
	bumpSig(a.discoverVer)

	// 将该曲设为当前曲目且保持暂停态（Headless 无音频后端，Playing=false）
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{tr}, 0)
	a.player.Pause()
	bumpSig(a.playerVer)

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText("已暂停") {
		t.Fatalf("expected 已暂停 badge when current track is paused, texts=%q", tt.Texts())
	}
	if tt.HasText("播放中") {
		t.Fatalf("did not expect 播放中 badge when current track is paused, texts=%q", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}
