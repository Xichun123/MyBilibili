package app

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/plimport"
)

func TestSearchInputAllowsShortcutKeysWithoutHijack(t *testing.T) {
	audioInst := &testFakeAudioInst{playing: true, pos: 30 * time.Second, dur: 235 * time.Second}
	videoInst := &testFakeVideoInst{pos: 30 * time.Second, dur: 235 * time.Second}
	a, _, _, tt, _ := setupVideoTestApp(t, 1280, 840, audioInst, videoInst)
	ctx := a.uiCtxs[0]

	assertIsolated := func(t *testing.T, label string, readVal func() string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click input %q: %v", label, err)
		}
		origOffset := a.lyricOffset
		origMVLyrics := a.mvLyricsVisible.Peek()
		origPlaying := a.player.Snapshot().Playing
		origMode := a.player.Snapshot().VideoMode

		for _, k := range []ui.Key{ui.KeyL, ui.KeyM, ui.KeyBracketLeft, ui.KeyBracketRight, ui.KeySpace} {
			tt.Key(0, k)
		}
		tt.Type("love [music] l m")
		tt.Frame()

		if readVal() != "love [music] l m" {
			t.Fatalf("%s input = %q, want %q", label, readVal(), "love [music] l m")
		}
		if a.lyricOffset != origOffset || a.mvLyricsVisible.Peek() != origMVLyrics ||
			a.player.Snapshot().Playing != origPlaying || a.player.Snapshot().VideoMode != origMode || a.nowPlayingOpen.Peek() {
			t.Fatalf("global shortcuts leaked into focused input %q", label)
		}
	}

	a.page.Set(PageSearch)
	tt.Frame()
	assertIsolated(t, "搜歌名、歌手、歌单、现场 Live，或粘贴 BV 号…", a.searchInput.Peek)

	a.page.Set(PageImport)
	tt.Frame()
	assertIsolated(t, "歌单链接或曲目文本", a.importInput.Peek)

	// 离开文本焦点后单键快捷键恢复生效
	ctx.Blur()
	tt.Frame()
	origOffset := a.lyricOffset
	tt.Key(0, ui.KeyBracketRight)
	if a.lyricOffset != origOffset+0.5 {
		t.Fatalf("expected KeyBracketRight to adjust lyric offset by +0.5 after blur, got %v", a.lyricOffset)
	}
	wasPlaying := a.player.Snapshot().Playing
	tt.Key(0, ui.KeySpace)
	if a.player.Snapshot().Playing == wasPlaying {
		t.Fatalf("expected KeySpace to toggle playback after blur")
	}
	assertCleanReactivity(t, tt)
}

type failingRoundTripper struct{}

func (failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("offline test transport")
}

func TestIncomingShareRouting(t *testing.T) {
	// av -> BV 官方算法转换精确性
	for _, tc := range []struct {
		aid  int64
		bvid string
	}{
		{2, "BV1xx411c7mD"},
		{170001, "BV17x411w7KC"},
		{455017605, "BV1Q541167Qg"},
		{882584971, "BV1mK4y1C7Bz"},
	} {
		if got := aidToBVID(tc.aid); got != tc.bvid {
			t.Fatalf("aidToBVID(%d) = %q, want %q", tc.aid, got, tc.bvid)
		}
	}

	newOfflineApp := func(t *testing.T) (*App, *ui.Tester) {
		t.Helper()
		a := newTestApp(t)
		offlineClient := &http.Client{Transport: failingRoundTripper{}}
		a.bili.HTTPClient().Transport = failingRoundTripper{}
		a.importParser = plimport.NewParserWithClient(offlineClient)
		a.roomServerOverride = "http://127.0.0.1:1"
		a.searchSvc = &fakeSearchProvider{}
		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		return a, tt
	}

	t.Run("EmptyIgnored", func(t *testing.T) {
		a, _ := newOfflineApp(t)
		if a.HandleIncomingShare(mygo.IncomingShare{Text: "   "}) {
			t.Fatalf("expected empty share to return false")
		}
	})

	t.Run("BareBilibiliURL", func(t *testing.T) {
		a, tt := newOfflineApp(t)
		a.nowPlayingOpen.Set(true)
		if !a.HandleIncomingShare(mygo.IncomingShare{URL: "https://www.bilibili.com/video/BV1GJ411x7h7"}) {
			t.Fatalf("expected bare URL handled")
		}
		tt.Frame()
		if a.page.Peek() != PageVideoDetail || a.nowPlayingOpen.Peek() {
			t.Fatalf("expected PageVideoDetail with nowPlaying closed, page=%v np=%v", a.page.Peek(), a.nowPlayingOpen.Peek())
		}
	})

	t.Run("BilibiliMixedTitleAndShortURL", func(t *testing.T) {
		a, tt := newOfflineApp(t)
		redirSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://www.bilibili.com/video/BV1GJ411x7h7?p=1", http.StatusFound)
		}))
		defer redirSrv.Close()

		var resolvedCalled string
		a.resolveShortURLFn = func(ctx context.Context, shortURL string) (string, error) {
			resolvedCalled = shortURL
			a.resolveShortURLFn = nil
			a.bili.HTTPClient().Transport = redirSrv.Client().Transport
			return a.resolveBilibiliShortURL(ctx, redirSrv.URL+"/abc123")
		}

		if !a.HandleIncomingShare(mygo.IncomingShare{Text: "【周杰伦 - 晴天 4K修复】 https://b23.tv/abc123"}) {
			t.Fatalf("expected mixed title + b23.tv share handled")
		}
		waitCondition(t, 2*time.Second, func() bool {
			tt.Frame()
			return a.page.Peek() == PageVideoDetail
		})
		if resolvedCalled != "https://b23.tv/abc123" {
			t.Fatalf("resolved shortURL = %q, want https://b23.tv/abc123", resolvedCalled)
		}
	})

	t.Run("BilibiliAVLinkAndShortURLFallback", func(t *testing.T) {
		a, tt := newOfflineApp(t)
		if !a.HandleIncomingShare(mygo.IncomingShare{Text: "【经典现场】 https://www.bilibili.com/video/av170001"}) {
			t.Fatalf("expected av link handled")
		}
		tt.Frame()
		if a.page.Peek() != PageVideoDetail {
			t.Fatalf("expected av link to open PageVideoDetail, got %v", a.page.Peek())
		}

		// 短链解析失败时，清洗标题后回退到搜索
		a.page.Set(PageDiscover)
		a.resolveShortURLFn = func(context.Context, string) (string, error) {
			return "", errors.New("network unavailable")
		}
		if !a.HandleIncomingShare(mygo.IncomingShare{Text: "【周杰伦 晴天】 https://b23.tv/deadlink"}) {
			t.Fatalf("expected failed short link share handled")
		}
		waitCondition(t, 2*time.Second, func() bool {
			tt.Frame()
			return a.page.Peek() == PageSearch && a.searchInput.Peek() == "周杰伦 晴天"
		})
	})

	t.Run("RoomInviteAndExternalPlaylistAndPlainText", func(t *testing.T) {
		a, tt := newOfflineApp(t)
		invite := "来 MyBilibili 一起听《晴天》吧！打开 https://mybilibili.ixichun.com/join/AB23CD（房间号：AB23CD）"
		if !a.HandleIncomingShare(mygo.IncomingShare{Text: invite}) {
			t.Fatalf("expected room invite handled")
		}
		tt.Frame()
		if !a.roomModalOpen.Peek() || a.roomCodeInput.Peek() != "AB23CD" {
			t.Fatalf("expected room modal opened with AB23CD, open=%v code=%q", a.roomModalOpen.Peek(), a.roomCodeInput.Peek())
		}
		a.CloseRoomModal()

		share := "分享听友创建的歌单「夏日单曲循环」https://163cn.tv/xyz123"
		if !a.HandleIncomingShare(mygo.IncomingShare{Text: share}) {
			t.Fatalf("expected external playlist share handled")
		}
		tt.Frame()
		if a.page.Peek() != PageImport || a.importInput.Peek() != share {
			t.Fatalf("expected PageImport prefilled, page=%v input=%q", a.page.Peek(), a.importInput.Peek())
		}

		if !a.HandleIncomingShare(mygo.IncomingShare{Text: "  周杰伦 晴天 现场  "}) {
			t.Fatalf("expected plain text share handled")
		}
		tt.Frame()
		if a.page.Peek() != PageSearch || a.searchInput.Peek() != "周杰伦 晴天 现场" {
			t.Fatalf("expected fallback search, page=%v input=%q", a.page.Peek(), a.searchInput.Peek())
		}
	})
}

func TestMobileHomeReleasesBackToSystem(t *testing.T) {
	a := newTestApp(t)

	fellThrough := 0
	tt := ui.NewTester(func() {
		ui.Shortcut(0, ui.KeyBack, func() { fellThrough++ })
		a.View()
	}, 390, 844)
	tt.Frame()

	// 1. 首页无弹层时首次返回拦截并进入二次确认；窗口内第二次返回交还系统
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 0 || !a.mobileExitArmed.Peek() || !tt.HasText(mobileExitConfirmToast) {
		t.Fatalf("1st KeyBack on home should arm exit confirm, fellThrough=%d armed=%v texts=%q", fellThrough, a.mobileExitArmed.Peek(), tt.Texts())
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if fellThrough != 1 {
		t.Fatalf("2nd KeyBack within window should pass through to system, fellThrough=%d", fellThrough)
	}

	// 超时自动解除确认态
	tt.Advance(mobileExitConfirmWindow + 100*time.Millisecond)
	tt.Frame()
	if a.mobileExitArmed.Peek() {
		t.Fatalf("expected mobileExitArmed disarmed after timeout")
	}

	// 2. 二级页逐级返回至首页，不提前触发退出或预置确认态；退后台 HandleSuspend 解除确认态
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("playback")
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.mobileSettingsSub.Peek() != "" || a.page.Peek() != PageSettings || fellThrough != 1 {
		t.Fatalf("expected settings subpage popped first, page=%v sub=%q fell=%d", a.page.Peek(), a.mobileSettingsSub.Peek(), fellThrough)
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.page.Peek() != PageDiscover || fellThrough != 1 || a.mobileExitArmed.Peek() {
		t.Fatalf("returning to home must not exit or pre-arm, page=%v fell=%d armed=%v", a.page.Peek(), fellThrough, a.mobileExitArmed.Peek())
	}

	// 正在播放页先收起，再二次返回才退出
	a.nowPlayingOpen.Set(true)
	tt.Frame()
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.nowPlayingOpen.Peek() || fellThrough != 1 || a.mobileExitArmed.Peek() {
		t.Fatalf("now-playing back must close now-playing without arming")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	a.HandleSuspend()
	tt.Frame()
	if a.mobileExitArmed.Peek() {
		t.Fatalf("HandleSuspend must disarm exit confirm")
	}
	assertCleanReactivity(t, tt)
}

func TestDesktopDeletePlaylistRequiresConfirmation(t *testing.T) {
	a := newTestApp(t)
	tracks := makeSyntheticTracks(2)
	pl, err := a.store.CreatePlaylist("夜跑精选", tracks)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	bumpSig(a.libraryVer)
	a.selectedPlaylist.Set(pl.ID)
	a.page.Set(PagePlaylist)

	tt := ui.NewTester(a.View, 1220, 780)
	defer tt.Close()
	tt.Frame()

	// 首次点击「删除歌单」只弹确认框，不得立刻删库
	if err := tt.Click("删除歌单"); err != nil {
		t.Fatalf("click 删除歌单: %v", err)
	}
	tt.Frame()
	if _, ok := a.playlistByID(pl.ID); !ok {
		t.Fatalf("playlist must not be deleted before confirmation")
	}
	if !tt.HasText("确认删除") {
		t.Fatalf("expected delete confirmation dialog with 确认删除, texts=%q", tt.Texts())
	}

	// 点击「取消」保留歌单并关闭弹窗
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click 取消: %v", err)
	}
	tt.Frame()
	if _, ok := a.playlistByID(pl.ID); !ok {
		t.Fatalf("playlist must remain after cancel")
	}
	if tt.HasText("确认删除") {
		t.Fatalf("expected confirmation dialog closed after cancel")
	}

	// 按 Escape 同样取消删除
	if err := tt.Click("删除歌单"); err != nil {
		t.Fatalf("re-click 删除歌单: %v", err)
	}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if _, ok := a.playlistByID(pl.ID); !ok || tt.HasText("确认删除") {
		t.Fatalf("Escape must dismiss confirmation without deleting playlist")
	}

	// 点击「确认删除」才真正删除并返回发现页
	if err := tt.Click("删除歌单"); err != nil {
		t.Fatalf("click 删除歌单 for confirm: %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	tt.Frame()
	if _, ok := a.playlistByID(pl.ID); ok {
		t.Fatalf("expected playlist deleted after confirmation")
	}
	if a.page.Peek() != PageDiscover {
		t.Fatalf("expected navigation back to PageDiscover after delete, got %v", a.page.Peek())
	}
	assertCleanReactivity(t, tt)
}

func TestDesktopNowPlayingNarrowLayoutAndLyricToolsPopover(t *testing.T) {
	a := newTestApp(t)
	tr := bilibili.Track{
		BVID:     "BV1NP960001",
		CID:      20001,
		Title:    "【4K无损修复】周杰伦《晴天》官方MV完整版",
		Artist:   "怀旧音乐馆",
		Duration: 269,
		Page:     1,
	}
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{tr}, 0)
	bumpSig(a.playerVer)

	lines := make([]lyrics.Line, 20)
	for i := range lines {
		lines[i] = lyrics.Line{
			Time: time.Duration(i*5) * time.Second,
			Text: "故事的小黄花 从出生那年就飘着",
		}
	}
	a.dataMu.Lock()
	a.lyricDoc = &lyrics.Document{Source: "网易云歌词", Lines: lines}
	a.dataMu.Unlock()
	bumpSig(a.lyricsVer)

	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.nowPlayingOpen.Set(true)
	a.nowPlayingTab.Set(0)

	const winW float32 = 960
	tt := ui.NewTester(a.View, winW, 720)
	defer tt.Close()
	tt.Frame()

	// 精简标题下方不再重复输出「原视频：…」行；来源文案精简为「来源：…」
	if tt.HasText("原视频：") {
		t.Fatalf("expected redundant 原视频： caption removed from desktop now-playing")
	}
	if !tt.HasText("来源：网易云歌词") {
		t.Fatalf("expected simplified lyric source label, texts=%q", tt.Texts())
	}

	// 960px 最小桌面宽度下，右栏分段器与「歌词调整」触发钮均不得超出右边界
	for _, label := range []string{"显示待播队列", "歌词调整"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("expected control %q visible at 960px", label)
		}
		if r.X+r.W > winW+0.5 {
			t.Fatalf("control %q overflows right edge at 960px: rect=%+v", label, r)
		}
	}

	// 展开「歌词调整」弹出面板：偏移微调 + B站字幕 + 手搜歌词全部可达
	if err := tt.Click("歌词调整"); err != nil {
		t.Fatalf("click 歌词调整: %v", err)
	}
	tt.Frame()
	if err := tt.Click("歌词延后 0.5 秒 (])"); err != nil {
		t.Fatalf("click +0.5s in popover: %v", err)
	}
	tt.Frame()
	a.dataMu.RLock()
	off := a.lyricOffset
	a.dataMu.RUnlock()
	if off != 0.5 {
		t.Fatalf("lyricOffset = %v, want 0.5", off)
	}
	if !tt.HasText("B站字幕") {
		t.Fatalf("expected B站字幕 inside lyric tools popover")
	}
	if err := tt.Click("手搜歌词"); err != nil {
		t.Fatalf("click 手搜歌词 in popover: %v", err)
	}
	tt.Frame()
	if !a.lyricModalOpen.Peek() {
		t.Fatalf("expected 手搜歌词 to open lyric search modal")
	}
	a.lyricModalOpen.Set(false)
	tt.Frame()
	assertCleanReactivity(t, tt)
}

func TestCommentTimestampsWrapOnDesktopAndMobile(t *testing.T) {
	timestamps := []comments.TimestampRef{
		{Label: "00:15", Seconds: 15},
		{Label: "00:42", Seconds: 42},
		{Label: "01:10", Seconds: 70},
		{Label: "01:38", Seconds: 98},
		{Label: "02:05", Seconds: 125},
		{Label: "02:33", Seconds: 153},
		{Label: "03:01", Seconds: 181},
		{Label: "03:29", Seconds: 209},
		{Label: "03:57", Seconds: 237},
		{Label: "04:20", Seconds: 260},
	}

	for _, tc := range []struct {
		name   string
		width  float32
		height float32
		mobile bool
	}{
		{name: "Desktop960", width: 960, height: 720, mobile: false},
		{name: "Mobile390", width: 390, height: 844, mobile: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := seedCommentsTestApp(t)
			a.dataMu.Lock()
			a.commentSource = comments.SourceBilibili
			a.commentItems = []comments.Comment{
				{
					ID:         "ts-many",
					Source:     comments.SourceBilibili,
					Author:     "超长昵称测试用户名称非常非常非常非常非常非常非常长",
					Content:    "合集空降指路，十个高能片段",
					TimeStr:    "2025-01-01",
					Pinned:     true,
					Timestamps: timestamps,
				},
			}
			a.dataMu.Unlock()
			bumpSig(a.commentsVer)
			if tc.mobile {
				a.commentSheetOpen.Set(true)
			}

			tt := ui.NewTester(a.View, tc.width, tc.height)
			defer tt.Close()
			tt.Frame()

			minY := float32(1e9)
			maxY := float32(-1)
			for _, ts := range timestamps {
				r, ok := tt.Find("空降 " + ts.Label)
				if !ok {
					t.Fatalf("timestamp pill %q not found", ts.Label)
				}
				if r.X+r.W > tc.width+0.5 {
					t.Fatalf("timestamp pill %q overflows viewport %.0f: rect=%+v", ts.Label, tc.width, r)
				}
				if r.Y < minY {
					minY = r.Y
				}
				if r.Y > maxY {
					maxY = r.Y
				}
			}
			if maxY <= minY+10 {
				t.Fatalf("expected 10 timestamp pills to wrap onto multiple lines, minY=%.1f maxY=%.1f", minY, maxY)
			}
			assertCleanReactivity(t, tt)
		})
	}
}

func TestMobileRoomPaletteFollowsDarkNowPlaying(t *testing.T) {
	a := newTestApp(t)
	a.darkMode.Set(false)
	a.nowPlayingOpen.Set(true)
	if !a.mobileRoomPalette().Dark {
		t.Fatalf("expected dark mobile room palette when opened over dark Now Playing in light mode")
	}
	a.nowPlayingOpen.Set(false)
	if a.mobileRoomPalette().Dark {
		t.Fatalf("expected light mobile room palette when Now Playing is closed in light mode")
	}
}

func testRelativeLuminance(c style.Color) float64 {
	lin := func(u uint8) float64 {
		v := float64(u) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func testContrastRatio(a, b style.Color) float64 {
	la, lb := testRelativeLuminance(a), testRelativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestDesktopNativeThemeSwitchSegmentedToastAndDeskRegion(t *testing.T) {
	// 1. 主题令牌：MenuHighlight/MenuHighlightText、npDarkTheme 滚动条与 ui.Switch 关闭态 WCAG >= 3:1 对比度
	for _, dark := range []bool{false, true} {
		th := buildUITheme(dark)
		if th.MenuHighlight != th.SurfaceHover || th.MenuHighlightText != th.Text {
			t.Fatalf("dark=%v: expected MenuHighlight=SurfaceHover & MenuHighlightText=Text", dark)
		}
		swTh := buildSwitchTheme(dark)
		off := swTh.Resolve(swTh.Border).Mix(swTh.Resolve(swTh.Text), 0.15)
		cardBg := paletteFor(dark).Card
		if cr := testContrastRatio(off.Over(cardBg), cardBg); cr < 3.0 {
			t.Fatalf("dark=%v: switch off-track contrast vs card = %.2f < 3.0", dark, cr)
		}
		if cr := testContrastRatio(off.Over(cardBg), colorWhite); cr < 3.0 {
			t.Fatalf("dark=%v: switch off-track contrast vs white knob = %.2f < 3.0", dark, cr)
		}
	}
	if npTh := npDarkTheme(); !npTh.Dark || npTh.ScrollbarStyle != npDarkScrollbarStyle {
		t.Fatalf("npDarkTheme must be dark with npDarkScrollbarStyle")
	}

	// 2. 桌面原生 ui.Switch：全部 7 处开关具备 RoleSwitch、点击持久化且外部写入无反馈环路
	a := newTestApp(t)
	a.page.Set(PageSettings)
	tt := ui.NewTester(a.View, 1220, 2600)
	defer tt.Close()
	tt.Frame()

	for _, tc := range []struct {
		label string
		read  func() bool
	}{
		{"原视频（MV）叠加歌词", a.mvLyricsVisible.Peek},
		{"收藏单曲防重模式", a.favoriteDedup.Peek},
		{"自动精简 B 站视频标题", a.smartTitleClean.Peek},
		{"桌面悬浮歌词", func() bool { return a.deskCfg.Peek().Enabled }},
		{"锁定鼠标穿透", func() bool { return a.deskCfg.Peek().Locked }},
		{"WebDAV 自动同步", a.webdavAutoSync.Peek},
		{"启动时自动检查更新", func() bool { return a.snapshotUpdate().autoCheck }},
	} {
		before := tc.read()
		info, ok := tt.AccessByRole(ui.RoleSwitch, tc.label)
		if !ok {
			t.Fatalf("desktop switch %q missing RoleSwitch", tc.label)
		}
		if info.Checked != before {
			t.Fatalf("desktop switch %q initial Checked=%v, want %v", tc.label, info.Checked, before)
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatalf("click desktop switch %q: %v", tc.label, err)
		}
		tt.Frame()
		if tc.read() == before {
			t.Fatalf("desktop switch %q did not toggle state on click", tc.label)
		}
		afterInfo, _ := tt.AccessByRole(ui.RoleSwitch, tc.label)
		if afterInfo.Checked != tc.read() {
			t.Fatalf("desktop switch %q a11y Checked=%v != state=%v", tc.label, afterInfo.Checked, tc.read())
		}
	}

	// 3. 原生 ui.SegmentedBase：RoleRadioGroup/RoleRadio + 键盘方向键/Home/End 导航
	a.page.Set(PageDiscover)
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleRadio, "热歌榜"); !ok {
		t.Fatalf("expected deskSpringSegmented segment 热歌榜 to expose RoleRadio")
	}
	if err := tt.Click("热歌榜"); err != nil {
		t.Fatalf("click segmented 热歌榜: %v", err)
	}
	tt.Frame()
	if a.discoverTab.Peek() != DiscoverTabHot {
		t.Fatalf("discoverTab = %v, want DiscoverTabHot", a.discoverTab.Peek())
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if a.discoverTab.Peek() != DiscoverTabNew {
		t.Fatalf("KeyRight on SegmentedBase: discoverTab = %v, want DiscoverTabNew", a.discoverTab.Peek())
	}
	tt.Key(0, ui.KeyHome)
	tt.Frame()
	if a.discoverTab.Peek() != DiscoverTabForYou {
		t.Fatalf("KeyHome on SegmentedBase: discoverTab = %v, want DiscoverTabForYou", a.discoverTab.Peek())
	}

	// 4. 原生 ui.ToastViewportBase：展示、非阻塞穿透与自动消失
	a.showToast("原生通知测试")
	tt.Frame()
	if !tt.HasText("原生通知测试") {
		t.Fatalf("expected native toast visible after Frame(), texts=%q", tt.Texts())
	}
	tt.Advance(3200 * time.Millisecond)
	if tt.HasText("原生通知测试") {
		t.Fatalf("expected native toast auto-dismissed after timeout")
	}

	// 5. 桌面歌词 SetInputRegion 几何热区与无头视图响应干净性
	rect := deskUnlockRect(deskWidth)
	if rect.Width < 52 || rect.Height < deskTopPad+deskBarH || rect.X <= 0 || rect.X+rect.Width >= deskWidth {
		t.Fatalf("unexpected deskUnlockRect(%d) = %+v", deskWidth, rect)
	}
	d := newDeskLyrics(a)
	dtt := ui.NewTester(d.view, deskWidth, deskHeight)
	defer dtt.Close()
	dtt.Frame()
	a.SetDeskLocked(true)
	dtt.Frame()
	assertCleanReactivity(t, dtt)

	// 6. 桌面 scrubber PointerCancel 不触发 seek 且恢复外部进度同步
	posSig := ui.NewSignal(20 * time.Second)
	seekCount := 0
	stt := ui.NewTester(func() {
		scrubber(
			posSig.Get,
			func() time.Duration { return 200 * time.Second },
			func() float64 { return 1 },
			func() bool { return false },
			func() style.Color { return colorWhite.Alpha(0.2) },
			func() style.Color { return colorWhite },
			16,
			func(time.Duration) { seekCount++ },
		).Style(style.Width(200))
	}, 240, 40)
	defer stt.Close()
	stt.Frame()
	r, ok := stt.Find("播放进度")
	if !ok {
		t.Fatalf("desktop scrubber missing label 播放进度")
	}
	stt.Press(ui.Point{X: r.X + r.W*0.75, Y: r.Y + r.H/2}, 0)
	stt.CancelPress()
	if seekCount != 0 {
		t.Fatalf("desktop scrubber PointerCancel must not seek, got %d seeks", seekCount)
	}
	posSig.Set(90 * time.Second)
	stt.Frame()
	if info, ok := stt.AccessByRole(ui.RoleSlider, "播放进度"); !ok || math.Abs(info.Now-90) > 1 {
		t.Fatalf("desktop scrubber did not resume external position sync after PointerCancel: ok=%v now=%v", ok, info.Now)
	}
	assertCleanReactivity(t, stt)
	assertCleanReactivity(t, tt)
}
