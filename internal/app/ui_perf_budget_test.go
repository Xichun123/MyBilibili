package app

import (
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/netproxy"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/lyrics"
)

func makeSyntheticTracks(n int) []bilibili.Track {
	tracks := make([]bilibili.Track, n)
	for i := range n {
		tracks[i] = bilibili.Track{
			BVID:     fmt.Sprintf("BV1PERF%06d", i+1),
			CID:      int64(100000 + i),
			Title:    fmt.Sprintf("测试曲目 %02d", i+1),
			Artist:   fmt.Sprintf("UP主 %02d", i%10),
			Duration: 180 + i*5,
			Page:     1,
		}
	}
	return tracks
}

func TestPerfBudgetTrackListQueueAndTheme(t *testing.T) {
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
	t.Cleanup(a.Close)

	tracks := makeSyntheticTracks(60)
	for _, tr := range tracks[:40] {
		_, _ = a.store.ToggleFavorite(tr)
	}
	a.dataMu.Lock()
	a.searchResults = tracks
	a.dataMu.Unlock()
	bumpSig(a.searchVer)

	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue(tracks, 0)
	bumpSig(a.playerVer)

	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.page.Set(PageSearch)

	tt := ui.NewTester(a.View, 1220, 780)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 1. 打开原生 DialogBase 队列抽屉后：调节音量不得重建任何列表/队列节点，且绑定触发保持 O(1)
	a.queueDrawerOpen.Set(true)
	tt.Frame()
	tt.Frame()

	beforeVol := tt.Stats()
	a.player.SetVolume(0.42)
	bumpSig(a.playerVer)
	tt.Frame()
	afterVol := tt.Stats()
	volMade := afterVol.Made - beforeVol.Made
	volBindings := afterVol.Bindings - beforeVol.Bindings
	t.Logf("volume change with 60 search rows + 60 queue items: Made=%d Bindings=%d Restyled=%d",
		volMade, volBindings, afterVol.Restyled-beforeVol.Restyled)
	if volMade != 0 {
		t.Fatalf("expected 0 nodes rebuilt on volume change, got Made=%d", volMade)
	}
	if volBindings > 60 {
		t.Fatalf("expected O(1) bindings on volume change (not waking all 60+60 rows), got Bindings=%d", volBindings)
	}

	// 2. 验证队列抽屉原生 DialogBase 的 Escape 与遮罩点击关闭行为
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.queueDrawerOpen.Peek() {
		t.Fatalf("expected Escape to dismiss desktop queue drawer DialogBase")
	}
	a.queueDrawerOpen.Set(true)
	tt.Frame()
	tt.ClickAt(ui.Point{X: 20, Y: 20})
	if a.queueDrawerOpen.Peek() {
		t.Fatalf("expected backdrop click outside queue drawer to dismiss it")
	}

	// 3. 切到「我喜欢的音乐」（40 首）：无关曲库改动（新增搜索历史）不得重建任何曲目行
	a.page.Set(PageFavorites)
	tt.Frame()
	tt.Frame()

	beforeHist := tt.Stats()
	_ = a.store.RecordSearchHistory("周杰伦")
	bumpSig(a.libraryVer)
	tt.Frame()
	afterHist := tt.Stats()
	histMade := afterHist.Made - beforeHist.Made
	t.Logf("unrelated search history write on 40-track Favorites page: Made=%d Bindings=%d",
		histMade, afterHist.Bindings-beforeHist.Bindings)
	if histMade != 0 {
		t.Fatalf("expected 0 nodes rebuilt on unrelated libraryVer bump, got Made=%d", histMade)
	}

	// 4. 切换深浅色主题：基于 LightDark 静态样式包，40 首歌页不得重建节点且绑定数远低于 O(N*10)
	beforeTheme := tt.Stats()
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	tt.Frame()
	afterTheme := tt.Stats()
	themeMade := afterTheme.Made - beforeTheme.Made
	themeBindings := afterTheme.Bindings - beforeTheme.Bindings
	t.Logf("theme switch light->dark on 40-track Favorites page: Made=%d Bindings=%d",
		themeMade, themeBindings)
	if themeMade != 0 {
		t.Fatalf("expected 0 nodes rebuilt on theme switch, got Made=%d", themeMade)
	}
	if themeBindings > 120 {
		t.Fatalf("expected low bindings on theme switch thanks to LightDark tokens, got Bindings=%d", themeBindings)
	}

	assertCleanReactivity(t, tt)
}

func TestPerfBudgetLyricsSelectorO1(t *testing.T) {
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
	t.Cleanup(a.Close)

	lines := make([]lyrics.Line, 80)
	for i := range lines {
		lines[i] = lyrics.Line{
			Time:  time.Duration(i*3) * time.Second,
			Text:  fmt.Sprintf("第 %02d 句歌词测试内容", i+1),
			Trans: fmt.Sprintf("Line %02d translation", i+1),
		}
	}
	tr := makeSyntheticTracks(1)[0]
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{tr}, 0)
	bumpSig(a.playerVer)

	a.dataMu.Lock()
	a.lyricDoc = &lyrics.Document{Source: "测试歌词", Lines: lines}
	a.lyricOffset = 30.5 // 对应 30s -> 第 10 行高亮
	a.dataMu.Unlock()
	bumpSig(a.lyricsVer)

	a.nowPlayingOpen.Set(true)
	a.nowPlayingTab.Set(0)

	tt := ui.NewTester(a.View, 1220, 780)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	// 仅推进歌词偏移 3 秒使高亮行从第 10 行切至第 11 行：
	// ui.NewSelector 应只唤醒旧行与新行 2 行，而不是全部 80 行，且 0 节点重建。
	before := tt.Stats()
	a.dataMu.Lock()
	a.lyricOffset = 33.5
	a.dataMu.Unlock()
	bumpSig(a.playTick)
	tt.Frame()
	after := tt.Stats()

	made := after.Made - before.Made
	bindings := after.Bindings - before.Bindings
	t.Logf("lyric line transition across 80 bilingual lines: Made=%d Bindings=%d Restyled=%d",
		made, bindings, after.Restyled-before.Restyled)
	if made != 0 {
		t.Fatalf("expected 0 nodes rebuilt on lyric line change, got Made=%d", made)
	}
	if bindings > 35 {
		t.Fatalf("expected O(1) bindings on lyric line transition (2 rows of 80), got Bindings=%d", bindings)
	}

	assertCleanReactivity(t, tt)
}

func TestBilibiliHTTPClientUsesClonedNetProxyTransport(t *testing.T) {
	c := bilibili.NewClient()
	tr, ok := c.HTTPClient().Transport.(*http.Transport)
	if !ok || tr == nil {
		t.Fatalf("expected *http.Transport on bilibili client, got %T", c.HTTPClient().Transport)
	}
	if tr == netproxy.Transport() {
		t.Fatalf("bilibili client must clone netproxy.Transport() before mutating pool limits to avoid data races")
	}
	if tr.Proxy == nil {
		t.Fatalf("expected bilibili client transport to inherit netproxy.Proxy")
	}
}
