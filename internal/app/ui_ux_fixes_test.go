package app

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
	"mybilibili/internal/player"
)

func saveVisualSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	outDir := os.Getenv("MYBILI_VISUAL_OUT")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir visual out: %v", err)
	}
	f, err := os.Create(filepath.Join(outDir, name))
	if err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatalf("encode %s: %v", name, err)
	}
}

func TestSearchInputAllowsShortcutKeysWithoutHijack(t *testing.T) {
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

	track := bilibili.Track{
		BVID:     "BV1TESTSHORT1",
		CID:      1001,
		Title:    "Love Story - Taylor Swift",
		Artist:   "音乐馆",
		Duration: 235,
	}
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{track}, 0)
	bumpSig(a.playerVer)
	a.page.Set(PageSearch)

	tt := ui.NewTester(a.View, 1280, 840)
	tt.Frame()

	// 1. 聚焦搜索栏后，全局单键快捷键必须卸载（textInputFocused=true），输入 l/m/[/]/空格 均不触发快捷键
	if err := tt.Click("搜歌名、歌手、歌单、现场 Live，或粘贴 BV 号…"); err != nil {
		t.Fatalf("click search field: %v", err)
	}
	if !a.textInputFocused.Peek() {
		t.Fatalf("expected textInputFocused=true while SearchField is focused")
	}

	origOffset := a.lyricOffset
	origMVLyrics := a.mvLyricsVisible.Peek()

	tt.Key(0, ui.KeyL)
	tt.Key(0, ui.KeyM)
	tt.Key(0, ui.KeyBracketLeft)
	tt.Key(0, ui.KeyBracketRight)
	tt.Key(0, ui.KeySpace)
	tt.Type("love [music] l m")

	if a.searchInput.Peek() != "love [music] l m" {
		t.Fatalf("expected searchInput=%q, got %q", "love [music] l m", a.searchInput.Peek())
	}
	if a.lyricOffset != origOffset {
		t.Fatalf("lyric offset changed while typing in search field: %v -> %v", origOffset, a.lyricOffset)
	}
	if a.mvLyricsVisible.Peek() != origMVLyrics {
		t.Fatalf("mvLyricsVisible changed while typing l in search field")
	}

	// 2. 焦点离开搜索栏后，textInputFocused 恢复 false，单键快捷键恢复生效
	if err := tt.Click("发现音乐"); err != nil {
		t.Fatalf("click nav discover to blur search field: %v", err)
	}
	if a.textInputFocused.Peek() {
		t.Fatalf("expected textInputFocused=false after leaving SearchField")
	}

	tt.Key(0, ui.KeyBracketRight)
	if a.lyricOffset != origOffset+0.5 {
		t.Fatalf("expected KeyBracketRight shortcut to adjust lyric offset by +0.5, got %v", a.lyricOffset)
	}

	assertCleanReactivity(t, tt)
}

func TestCommentExpandPreservesScrollPositionDesktopAndMobile(t *testing.T) {
	makeLongComments := func() ([]comments.Comment, map[string]*commentFloorState) {
		longBody := strings.Join([]string{
			"第一行：夜风吹过窗台，耳机里循环着熟悉的旋律。",
			"第二行：有些歌曲总能把人瞬间拉回到某个夏天。",
			"第三行：以前用 MP3 一首一首拷歌的日子一去不返。",
			"第四行：现在在 B 站翻到这个无损现场版真的很惊喜。",
			"第五行：评论区的大家都在怀念自己的学生时代。",
			"第六行：希望多年以后再听到前奏，心里依然有光。",
			"第七行：完整展开后的额外段落内容用于测试高度增长。",
		}, "\n")
		items := make([]comments.Comment, 0, 10)
		for i := 1; i <= 10; i++ {
			body := fmt.Sprintf("第 %d 条热评：这首歌的编曲和人声太舒服了，百听不腻。", i)
			replies := 0
			if i == 5 {
				body = longBody
				replies = 12
			}
			items = append(items, comments.Comment{
				ID:         fmt.Sprintf("c%d", i),
				Source:     comments.SourceNetEase,
				Author:     fmt.Sprintf("听友%d", i),
				Content:    body,
				TimeStr:    "2025-05-01",
				LikedCount: 1000 - i*30,
				ReplyCount: replies,
			})
		}
		floors := map[string]*commentFloorState{
			"c5": {
				total: 12,
				replies: []comments.Comment{
					{ID: "r1", Source: comments.SourceNetEase, Author: "路人甲", Content: "同感！这版现场氛围绝了。", TimeStr: "1小时前"},
					{ID: "r2", Source: comments.SourceNetEase, Author: "路人乙", Content: "前奏一响眼泪差点下来。", TimeStr: "30分钟前"},
				},
			},
		}
		return items, floors
	}

	t.Run("DesktopExpandLongCommentAndFloorKeepsScroll", func(t *testing.T) {
		a, track := seedCommentsTestApp(t, true)
		items, floors := makeLongComments()
		a.dataMu.Lock()
		a.commentItems = items
		a.commentFloors = floors
		a.dataMu.Unlock()
		bumpSig(a.commentsVer)

		tt := ui.NewTester(a.View, 1280, 820)
		tt.Frame()

		scrollKey := fmt.Sprintf("desk-cmt-scroll-%s-%s-%s", track.Key(), comments.SourceNetEase, comments.SortHot)
		st := a.scrollStateFor(scrollKey)
		// 向下滚动评论区至第 5 条附近
		for range 5 {
			tt.Scroll(ui.Point{X: 900, Y: 420}, 0, 120)
		}
		beforeY := st.Y()
		if beforeY < 100 {
			t.Fatalf("expected desktop comment scroll Y >= 100 before expand, got %.1f", beforeY)
		}

		// 展开长评：ScrollView 不应重建或跳回顶部
		if err := tt.Click("展开全文"); err != nil {
			t.Fatalf("click 展开全文: %v", err)
		}
		if !tt.HasText("第七行：完整展开后的额外段落内容用于测试高度增长。") {
			t.Fatalf("expected expanded long comment body visible")
		}
		afterFoldY := st.Y()
		if afterFoldY < beforeY-20 {
			t.Fatalf("desktop comment jumped back toward top after expanding text: before=%.1f after=%.1f", beforeY, afterFoldY)
		}

		// 展开楼中楼回复：同样不能跳回顶部
		if err := tt.Click("查看 12 条回复"); err != nil {
			t.Fatalf("click 查看 12 条回复: %v", err)
		}
		if !tt.HasText("同感！这版现场氛围绝了。") {
			t.Fatalf("expected inline floor replies visible")
		}
		afterFloorY := st.Y()
		if afterFloorY < beforeY-20 {
			t.Fatalf("desktop comment jumped back toward top after opening replies: before=%.1f after=%.1f", beforeY, afterFloorY)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileExpandLongCommentAndReturnFromFloorKeepsScroll", func(t *testing.T) {
		a, track := seedCommentsTestApp(t, true)
		items, floors := makeLongComments()
		a.dataMu.Lock()
		a.commentItems = items
		a.commentFloors = floors
		a.dataMu.Unlock()
		a.commentSheetOpen.Set(true)
		a.mobSheetDepth.Set(1)
		bumpSig(a.commentsVer)

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()

		scrollKey := fmt.Sprintf("mob-cmt-scroll-%s-%s-%s", track.Key(), comments.SourceNetEase, comments.SortHot)
		st := a.scrollStateFor(scrollKey)
		// 逐步向下滚动直到第 5 条长评的「展开全文」落在抽屉可视区中段
		for range 8 {
			if r, ok := tt.Find("展开全文"); ok && r.Y >= 360 && r.Y <= 720 && st.Y() >= 100 {
				break
			}
			tt.Scroll(ui.Point{X: 195, Y: 540}, 0, 80)
		}
		beforeY := st.Y()
		if beforeY < 100 {
			t.Fatalf("expected mobile comment scroll Y >= 100 before expand, got %.1f", beforeY)
		}

		if err := tt.Click("展开全文"); err != nil {
			t.Fatalf("click mobile 展开全文: %v", err)
		}
		afterFoldY := st.Y()
		if afterFoldY < beforeY-20 {
			t.Fatalf("mobile comment jumped back toward top after expanding text: before=%.1f after=%.1f", beforeY, afterFoldY)
		}

		// 进入楼中楼子视图再返回全部评论，主列表滚动位置也应恢复
		if err := tt.Click("查看 12 条回复"); err != nil {
			t.Fatalf("click mobile 查看 12 条回复: %v", err)
		}
		if !tt.HasText("返回全部评论") {
			t.Fatalf("expected mobile floor subview open")
		}
		if err := tt.Click("返回全部评论"); err != nil {
			t.Fatalf("click 返回全部评论: %v", err)
		}
		afterReturnY := st.Y()
		if afterReturnY < beforeY-20 {
			t.Fatalf("mobile comment scroll lost after returning from floor subview: before=%.1f after=%.1f", beforeY, afterReturnY)
		}
		assertCleanReactivity(t, tt)
	})
}

func TestLoopModeDropdownDesktopAndMobile(t *testing.T) {
	t.Run("DesktopBarAndNowPlayingDropdown", func(t *testing.T) {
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

		track := bilibili.Track{BVID: "BV1LOOP001", CID: 11, Title: "测试曲目", Artist: "歌手", Duration: 180}
		a.player.SetCallbacks(nil, nil)
		a.player.PlayQueue([]bilibili.Track{track}, 0)
		bumpSig(a.playerVer)

		tt := ui.NewTester(a.View, 1280, 820)
		tt.Frame()

		// 点击底栏单按钮展开下拉选单，直接选择「随机播放」
		if err := tt.Click("播放模式：列表循环"); err != nil {
			t.Fatalf("open bar loop dropdown: %v", err)
		}
		if !tt.HasText("单曲循环") || !tt.HasText("随机播放") {
			t.Fatalf("expected all 3 loop options visible in dropdown, texts=%q", tt.Texts())
		}
		saveVisualSnapshot(t, tt, "desk_loop_dropdown_dark.png")

		if err := tt.Click("随机播放"); err != nil {
			t.Fatalf("select 随机播放: %v", err)
		}
		if got := a.player.Snapshot().LoopMode; got != player.LoopShuffle {
			t.Fatalf("LoopMode = %v, want LoopShuffle", got)
		}
		if a.barLoopMenuOpen.Peek() {
			t.Fatalf("expected bar loop dropdown closed after selecting option")
		}
		if got := a.store.LoopMode(); got != int(player.LoopShuffle) {
			t.Fatalf("persisted LoopMode = %d, want %d", got, int(player.LoopShuffle))
		}

		// 进入全屏正在播放页，点击单按钮下拉直接切到「单曲循环」
		a.nowPlayingOpen.Set(true)
		tt.Frame()
		if err := tt.Click("播放模式：随机播放"); err != nil {
			t.Fatalf("open now-playing loop dropdown: %v", err)
		}
		if err := tt.Click("单曲循环"); err != nil {
			t.Fatalf("select 单曲循环: %v", err)
		}
		if got := a.player.Snapshot().LoopMode; got != player.LoopOne {
			t.Fatalf("LoopMode = %v, want LoopOne", got)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileLoopModeSheet", func(t *testing.T) {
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

		track := bilibili.Track{BVID: "BV1LOOP002", CID: 22, Title: "移动测试曲", Artist: "歌手", Duration: 190}
		a.player.SetCallbacks(nil, nil)
		a.player.PlayQueue([]bilibili.Track{track}, 0)
		bumpSig(a.playerVer)
		a.nowPlayingOpen.Set(true)

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()

		if err := tt.Click("播放模式：列表循环"); err != nil {
			t.Fatalf("open mobile loop mode sheet: %v", err)
		}
		if !tt.HasText("选择播放模式") || !tt.HasText("单曲循环") || !tt.HasText("随机播放") {
			t.Fatalf("expected mobile loop mode sheet options visible, texts=%q", tt.Texts())
		}
		saveVisualSnapshot(t, tt, "mob_loop_sheet_dark.png")

		if err := tt.Click("随机播放"); err != nil {
			t.Fatalf("select mobile 随机播放: %v", err)
		}
		if got := a.player.Snapshot().LoopMode; got != player.LoopShuffle {
			t.Fatalf("mobile LoopMode = %v, want LoopShuffle", got)
		}
		if a.mobileLoopSheetOpen.Peek() {
			t.Fatalf("expected mobile loop mode sheet closed")
		}
		assertCleanReactivity(t, tt)
	})
}

func TestFavoriteDedupModeCrossBVIDDesktopAndMobile(t *testing.T) {
	trackA := bilibili.Track{BVID: "BV1DEDUP001", CID: 101, Title: "【4K修复】周杰伦《夜曲》官方MV", Artist: "搬运号A", Duration: 226}
	trackB := bilibili.Track{BVID: "BV1DEDUP002", CID: 202, Title: "周杰伦 - 夜曲 现场纯享版", Artist: "搬运号B", Duration: 230}
	trackC := bilibili.Track{BVID: "BV1DEDUP003", CID: 303, Title: "夜曲 - 周杰伦 (无损音质)", Artist: "搬运号C", Duration: 228}

	t.Run("DesktopToggleSwitchAndDedupPrompt", func(t *testing.T) {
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

		_, _ = a.store.AddFavorite(trackA)
		pl, err := a.store.CreatePlaylist("我的精选", []bilibili.Track{trackA})
		if err != nil {
			t.Fatalf("CreatePlaylist: %v", err)
		}
		bumpSig(a.libraryVer)

		// 默认开启「收藏单曲防重模式」
		if !a.favoriteDedup.Peek() || !a.store.FavoriteDedupEnabled() {
			t.Fatalf("expected favoriteDedup enabled by default")
		}

		// 在桌面设置页先关闭防重，验证关闭后跨 BV 号同歌直接收藏不拦截，再重新开启
		a.page.Set(PageSettings)
		a.player.SetCallbacks(nil, nil)
		a.player.PlayQueue([]bilibili.Track{trackC}, 0)
		bumpSig(a.playerVer)

		tt := ui.NewTester(a.View, 1280, 840)
		tt.Frame()
		for range 4 {
			tt.Scroll(ui.Point{X: 700, Y: 420}, 0, 120)
		}
		if err := tt.Click("收藏单曲防重模式"); err != nil {
			t.Fatalf("disable desktop dedup switch: %v", err)
		}
		if a.favoriteDedup.Peek() || a.store.FavoriteDedupEnabled() {
			t.Fatalf("expected favoriteDedup disabled and persisted")
		}
		a.RequestToggleFavorite(trackB)
		if a.dedupModalOpen.Peek() || len(a.store.Favorites()) != 2 {
			t.Fatalf("expected cross-BVID allowed when dedup disabled: modal=%v favs=%d", a.dedupModalOpen.Peek(), len(a.store.Favorites()))
		}
		if err := tt.Click("收藏单曲防重模式"); err != nil {
			t.Fatalf("re-enable desktop dedup switch: %v", err)
		}
		if !a.favoriteDedup.Peek() || !a.store.FavoriteDedupEnabled() {
			t.Fatalf("expected favoriteDedup re-enabled and persisted")
		}
		// 滚动至底部截取美化后的 GitHub 开源仓库卡片
		for range 12 {
			tt.Scroll(ui.Point{X: 700, Y: 420}, 0, 320)
		}
		saveVisualSnapshot(t, tt, "desk_settings_github_dark.png")
		a.applyThemePref("light")
		tt.Advance(500 * time.Millisecond)
		saveVisualSnapshot(t, tt, "desk_settings_github_light.png")
		a.applyThemePref("dark")
		tt.Advance(500 * time.Millisecond)

		// 点击底栏红心收藏 trackC：应被防重拦截并弹出确认弹窗
		if err := tt.Click("喜欢"); err != nil {
			t.Fatalf("click bar-like: %v", err)
		}
		if !a.dedupModalOpen.Peek() || !tt.HasText("检测到同名收藏") {
			t.Fatalf("expected dedup modal open on cross-BVID favorite, open=%v texts=%q", a.dedupModalOpen.Peek(), tt.Texts())
		}
		saveVisualSnapshot(t, tt, "desk_dedup_modal_dark.png")

		// 点「取消」不写入
		if err := tt.Click("取消"); err != nil {
			t.Fatalf("click dedup cancel: %v", err)
		}
		if a.dedupModalOpen.Peek() || len(a.store.Favorites()) != 2 {
			t.Fatalf("expected canceled dedup not to add track: open=%v favs=%d", a.dedupModalOpen.Peek(), len(a.store.Favorites()))
		}

		// 再次点击红心并点「仍然收藏」→ 写入成功
		if err := tt.Click("喜欢"); err != nil {
			t.Fatalf("click bar-like second time: %v", err)
		}
		if err := tt.Click("仍然收藏"); err != nil {
			t.Fatalf("click dedup confirm: %v", err)
		}
		if a.dedupModalOpen.Peek() || len(a.store.Favorites()) != 3 {
			t.Fatalf("expected confirmed dedup to add track: open=%v favs=%d", a.dedupModalOpen.Peek(), len(a.store.Favorites()))
		}

		// 加入歌单弹窗应标出「已有同名」，点击后触发防重确认
		a.openAddToPlaylistModal(trackC)
		tt.Frame()
		if !tt.HasText("已有同名") {
			t.Fatalf("expected 已有同名 badge in add-to-playlist modal, texts=%q", tt.Texts())
		}
		if err := tt.Click(pl.Name); err != nil {
			t.Fatalf("click playlist row: %v", err)
		}
		if !a.dedupModalOpen.Peek() || !tt.HasText("检测到同名收藏") {
			t.Fatalf("expected dedup modal for playlist add")
		}
		if err := tt.Click("取消"); err != nil {
			t.Fatalf("cancel playlist dedup: %v", err)
		}
		pls := a.store.Playlists()
		if len(pls[0].Tracks) != 1 {
			t.Fatalf("expected playlist track count unchanged at 1, got %d", len(pls[0].Tracks))
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileDedupSwitchAndSheet", func(t *testing.T) {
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

		_, _ = a.store.AddFavorite(trackA)
		bumpSig(a.libraryVer)

		a.page.Set(PageSettings)
		a.mobileSettingsSub.Set("update")
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		saveVisualSnapshot(t, tt, "mob_settings_github_dark.png")
		a.applyThemePref("light")
		tt.Frame()
		saveVisualSnapshot(t, tt, "mob_settings_github_light.png")
		a.applyThemePref("dark")

		// 默认开启防重；进入移动端「播放与音质」二级页验证开关可关闭并重新打开
		if !a.favoriteDedup.Peek() {
			t.Fatalf("expected mobile favoriteDedup enabled by default")
		}
		a.mobileSettingsSub.Set("playback")
		tt.Frame()
		for range 4 {
			tt.Scroll(ui.Point{X: 195, Y: 500}, 0, 160)
		}
		if err := tt.Click("收藏单曲防重模式"); err != nil {
			t.Fatalf("disable mobile dedup switch: %v", err)
		}
		if a.favoriteDedup.Peek() {
			t.Fatalf("expected mobile favoriteDedup disabled")
		}
		if err := tt.Click("收藏单曲防重模式"); err != nil {
			t.Fatalf("re-enable mobile dedup switch: %v", err)
		}
		if !a.favoriteDedup.Peek() {
			t.Fatalf("expected mobile favoriteDedup re-enabled")
		}

		// 在移动端播放页点红心收藏跨 BV 同名歌 → 弹出防重底部抽屉
		a.player.SetCallbacks(nil, nil)
		a.player.PlayQueue([]bilibili.Track{trackC}, 0)
		bumpSig(a.playerVer)
		a.nowPlayingOpen.Set(true)
		tt.Frame()

		if err := tt.Click("喜欢"); err != nil {
			t.Fatalf("click mobile np like: %v", err)
		}
		if !a.dedupModalOpen.Peek() || !tt.HasText("检测到同名收藏") {
			t.Fatalf("expected mobile dedup sheet open, open=%v texts=%q", a.dedupModalOpen.Peek(), tt.Texts())
		}
		saveVisualSnapshot(t, tt, "mob_dedup_sheet_dark.png")
		if err := tt.Click("取消"); err != nil {
			t.Fatalf("click mobile dedup cancel: %v", err)
		}
		if len(a.store.Favorites()) != 1 {
			t.Fatalf("expected mobile canceled dedup not to add track, got %d", len(a.store.Favorites()))
		}
		assertCleanReactivity(t, tt)
	})
}

func TestMobileHomeReleasesBackToSystem(t *testing.T) {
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

	// MyGo 快捷键按后注册优先（最内层优先）派发：先注册外层兜底 KeyBack，再挂载 a.View()，
	// 仅当 a.View() 主动卸载自身 KeyBack 时按键才会穿透到此处。
	fellThrough := 0
	tt := ui.NewTester(func() {
		ui.Shortcut(0, ui.KeyBack, func() {
			fellThrough++
		})
		a.View()
	}, 390, 844)
	tt.Frame()
	if len(a.uiCtxs) == 0 {
		t.Fatalf("expected registered ui context")
	}
	ctx := a.uiCtxs[0]

	// 1. 移动端首页（发现）无弹层时：首次返回应拦截并提示二次确认（防误触），2 秒内第二次返回交还系统退出到桌面
	if a.page.Peek() != PageDiscover {
		t.Fatalf("initial page = %v, want PageDiscover", a.page.Peek())
	}
	if !a.canHandleEscapeOrBack(ctx) {
		t.Fatalf("expected canHandleEscapeOrBack=true on mobile home before 1st back")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 0 {
		t.Fatalf("1st KeyBack on mobile home should be intercepted for double-back confirm, fellThrough=%d", fellThrough)
	}
	if !a.mobileExitArmed.Peek() || a.toastMsg.Peek() != mobileExitConfirmToast {
		t.Fatalf("expected exit confirm armed with toast, armed=%v toast=%q", a.mobileExitArmed.Peek(), a.toastMsg.Peek())
	}
	if a.canHandleEscapeOrBack(ctx) {
		t.Fatalf("expected canHandleEscapeOrBack=false while mobile exit confirm is armed")
	}
	// 2 秒内第二次返回应直接穿透给系统退出到桌面
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 1 {
		t.Fatalf("2nd KeyBack within window should pass through to system, fellThrough=%d", fellThrough)
	}

	// 超过 2 秒未再按返回则自动解除确认态，下次返回重新拦截防误触
	tt.Advance(mobileExitConfirmWindow + 100*time.Millisecond)
	tt.Frame()
	if a.mobileExitArmed.Peek() {
		t.Fatalf("expected mobileExitArmed auto-disarmed after timeout")
	}
	if !a.canHandleEscapeOrBack(ctx) {
		t.Fatalf("expected canHandleEscapeOrBack=true after confirm window expired")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 1 || !a.mobileExitArmed.Peek() {
		t.Fatalf("expected back after timeout to re-arm instead of exiting, fellThrough=%d armed=%v", fellThrough, a.mobileExitArmed.Peek())
	}

	// 2. 离开首页（进入设置 -> 二级页）自动解除确认态，逐级返回至首页后仍需二次确认
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("playback")
	tt.Frame()
	if a.mobileExitArmed.Peek() {
		t.Fatalf("expected navigating away from home to disarm exit confirm")
	}
	if !a.canHandleEscapeOrBack(ctx) {
		t.Fatalf("expected canHandleEscapeOrBack=true on mobile settings subpage")
	}

	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.mobileSettingsSub.Peek() != "" || a.page.Peek() != PageSettings {
		t.Fatalf("after 1st back: page=%v sub=%q, want PageSettings/empty", a.page.Peek(), a.mobileSettingsSub.Peek())
	}
	if fellThrough != 1 {
		t.Fatalf("settings subpage back should be consumed by app, fellThrough=%d", fellThrough)
	}

	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.page.Peek() != PageDiscover {
		t.Fatalf("after 2nd back: page=%v, want PageDiscover", a.page.Peek())
	}
	if fellThrough != 1 || a.mobileExitArmed.Peek() {
		t.Fatalf("returning to home from settings should not exit or pre-arm, fellThrough=%d armed=%v", fellThrough, a.mobileExitArmed.Peek())
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 1 || !a.mobileExitArmed.Peek() {
		t.Fatalf("1st back on home after returning should arm confirm, fellThrough=%d armed=%v", fellThrough, a.mobileExitArmed.Peek())
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 2 {
		t.Fatalf("2nd back on home after returning should pass through to system, fellThrough=%d", fellThrough)
	}

	// 3. 退后台恢复后清除退出确认态；首页有正在播放页时先收起播放页，再需二次确认才退出
	a.HandleSuspend()
	tt.Frame()
	if a.mobileExitArmed.Peek() {
		t.Fatalf("expected HandleSuspend to disarm exit confirm")
	}
	a.nowPlayingOpen.Set(true)
	tt.Frame()
	if !a.canHandleEscapeOrBack(ctx) {
		t.Fatalf("expected canHandleEscapeOrBack=true when mobile now-playing is open")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.nowPlayingOpen.Peek() {
		t.Fatalf("expected now-playing closed on back")
	}
	if fellThrough != 2 || a.mobileExitArmed.Peek() {
		t.Fatalf("now-playing back should close now-playing without exiting/arming, fellThrough=%d armed=%v", fellThrough, a.mobileExitArmed.Peek())
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 3 {
		t.Fatalf("expected double back after closing now-playing to pass through to system, fellThrough=%d", fellThrough)
	}
	assertCleanReactivity(t, tt)
}
