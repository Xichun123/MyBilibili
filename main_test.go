package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/app"
)

func assertCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("unexpected static effects:\n%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("unexpected owned writes:\n%v", got)
	}
}

func newSmokeApp(t *testing.T) *app.App {
	t.Helper()
	tmp := t.TempDir()
	application, err := app.New(app.Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(application.Close)
	return application
}

func TestAppSmokeNavigationAndMobileBackStack(t *testing.T) {
	t.Run("DesktopTabs", func(t *testing.T) {
		application := newSmokeApp(t)
		tt := ui.NewTester(application.View, 1220, 780)
		if !tt.HasText("发现音乐") {
			t.Fatalf("expected initial discover view")
		}
		for _, nav := range []struct {
			click, expect string
		}{
			{"搜索", "输入歌名、歌手或 B 站视频链接开始搜索"},
			{"离线下载", "还没有离线下载的歌曲"},
			{"外观与设置", "WebDAV 多端同步"},
			{"B 站收藏与合集", "尚未登录 B 站账号"},
		} {
			if err := tt.Click(nav.click); err != nil {
				t.Fatalf("click %s: %v", nav.click, err)
			}
			if !tt.HasText(nav.expect) {
				t.Fatalf("after clicking %s expected %q", nav.click, nav.expect)
			}
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileTabsAndKeyBackStack", func(t *testing.T) {
		application := newSmokeApp(t)
		tt := ui.NewTester(application.View, 390, 844)
		tt.SetInsets(44, 0, 34, 0)
		tt.Frame()

		// 曲库 -> B站收藏 -> 登录弹窗 -> Android 返回键优先关闭弹窗
		if err := tt.Click("曲库"); err != nil {
			t.Fatalf("click 曲库: %v", err)
		}
		if err := tt.Click("B站收藏"); err != nil {
			t.Fatalf("click B站收藏: %v", err)
		}
		if err := tt.Click("立即登录"); err != nil {
			t.Fatalf("click 立即登录: %v", err)
		}
		if !tt.HasText("粘贴 Cookie") {
			t.Fatalf("expected login modal opened")
		}
		tt.Key(0, ui.KeyBack)
		if tt.HasText("粘贴 Cookie") {
			t.Fatalf("expected KeyBack to close login modal")
		}

		// 设置一级概览 -> 二级子页 -> KeyBack 退回概览 -> KeyBack 回首页
		if err := tt.Click("设置"); err != nil {
			t.Fatalf("click 设置: %v", err)
		}
		if err := tt.Click("播放与音质"); err != nil {
			t.Fatalf("click 播放与音质: %v", err)
		}
		if !tt.HasText("默认偏好音质") {
			t.Fatalf("expected playback settings sub-page")
		}
		tt.Key(0, ui.KeyBack)
		if tt.HasText("默认偏好音质") || !tt.HasText("WebDAV 多端同步") {
			t.Fatalf("expected KeyBack to pop to Settings overview")
		}
		tt.Key(0, ui.KeyBack)
		if !tt.HasText("发现音乐") {
			t.Fatalf("expected KeyBack from Settings to return to Discover")
		}
		assertCleanReactivity(t, tt)
	})
}

func TestIncomingDispatcherColdStartAndLiveShare(t *testing.T) {
	var (
		shows  int
		links  []string
		shares []mygo.IncomingShare
	)
	d := &incomingDispatcher{
		onShowMain: func() { shows++ },
		onDeepLink: func(u string) bool {
			links = append(links, u)
			return true
		},
		onShare: func(s mygo.IncomingShare) bool {
			shares = append(shares, s)
			return true
		},
	}

	// 冷启动窗口尚未就绪：空白条目忽略，有效链接与分享入队等待
	d.dispatchURL("   ")
	d.dispatchShare(mygo.IncomingShare{Text: "  ", URL: ""})
	d.dispatchURL("mybilibili://room/AB23CD")
	d.dispatchShare(mygo.IncomingShare{Text: "【周杰伦 晴天】 https://b23.tv/abc123"})
	if len(links) != 0 || len(shares) != 0 || shows != 0 {
		t.Fatalf("cold-start events must wait until ready: links=%v shares=%v shows=%d", links, shares, shows)
	}

	// 窗口就绪后一次性冲刷队列
	d.markReadyAndFlush()
	if len(links) != 1 || links[0] != "mybilibili://room/AB23CD" || len(shares) != 1 {
		t.Fatalf("expected queued events flushed: links=%v shares=%+v", links, shares)
	}

	// 热启动到达新分享与新链接时立即唤起主窗口并派发
	d.dispatchShare(mygo.IncomingShare{URL: "https://www.bilibili.com/video/BV1GJ411x7h7"})
	d.dispatchURL("mybilibili://room/XY89ZT")
	if shows != 2 || len(shares) != 2 || len(links) != 2 {
		t.Fatalf("live dispatch mismatch: shows=%d links=%v shares=%+v", shows, links, shares)
	}
}
