package app

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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
	if fellThrough != 0 || !a.mobileExitArmed.Peek() || a.toastMsg.Peek() != mobileExitConfirmToast {
		t.Fatalf("1st KeyBack on home should arm exit confirm, fellThrough=%d armed=%v toast=%q", fellThrough, a.mobileExitArmed.Peek(), a.toastMsg.Peek())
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
