package main

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/app"
)

func TestAppViewNavigationAndPlaylistFlow(t *testing.T) {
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
	defer application.Close()

	tt := ui.NewTester(application.View, 1220, 780)
	if !tt.HasText("MyBilibili") || !tt.HasText("发现音乐") {
		t.Fatalf("expected initial discover view, got texts: %q", tt.Texts())
	}

	// 1. 切换到搜索页（无写死热门词，保留干净输入引导）
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索: %v", err)
	}
	if !tt.HasText("输入歌名、歌手或 B 站视频链接开始搜索") || tt.HasText("热门搜索") {
		t.Fatalf("expected clean Search page without hardcoded hot chips, got texts: %q", tt.Texts())
	}

	// 2. 切换到离线下载页
	if err := tt.Click("离线下载"); err != nil {
		t.Fatalf("click 离线下载: %v", err)
	}
	if !tt.HasText("还没有离线下载的歌曲") {
		t.Fatalf("expected empty downloads page, got texts: %q", tt.Texts())
	}

	// 3. 切换到设置页：验证主题、偏好音质、MV 歌词开关、桌面歌词开关、缓存上限与 WebDAV 自动同步
	if err := tt.Click("外观与设置"); err != nil {
		t.Fatalf("click 外观与设置: %v", err)
	}
	if !tt.HasText("播放与音质") || !tt.HasText("桌面悬浮歌词") || !tt.HasText("离线缓存与下载") || !tt.HasText("WebDAV 多端同步") || !tt.HasText("常用快捷键") {
		t.Fatalf("expected full settings page sections, got texts: %q", tt.Texts())
	}
	if err := tt.Click("浅色主题"); err != nil {
		t.Fatalf("click 浅色主题: %v", err)
	}
	if err := tt.Click("132K 标准"); err != nil {
		t.Fatalf("click 132K 标准: %v", err)
	}
	if err := tt.Click("原视频（MV）叠加歌词"); err != nil {
		t.Fatalf("click MV lyrics switch: %v", err)
	}
	if err := tt.Click("桌面悬浮歌词"); err != nil {
		t.Fatalf("click desk lyrics switch: %v", err)
	}
	tt.Scroll(ui.Point{X: 600, Y: 400}, 0, 640)
	tt.Frame()
	if err := tt.Click("2 GB"); err != nil {
		t.Fatalf("click 2 GB cache cap: %v", err)
	}
	if err := tt.Click("WebDAV 自动同步"); err != nil {
		t.Fatalf("click WebDAV auto-sync switch: %v", err)
	}

	// 4. 切换到 B 站收藏页（游客态应显示扫码登录引导）
	if err := tt.Click("B 站收藏与合集"); err != nil {
		t.Fatalf("click B 站收藏与合集: %v", err)
	}
	if !tt.HasText("尚未登录 B 站账号") {
		t.Fatalf("expected login prompt on BiliFolders page")
	}
	assertCleanReactivity(t, tt)
}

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

func TestMobileViewportNavigationAndBackFlow(t *testing.T) {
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
	defer application.Close()

	// 模拟 Android 竖屏真机（390x844）及状态栏/手势导航条安全区
	tt := ui.NewTester(application.View, 390, 844)
	tt.SetInsets(44, 0, 34, 0)
	tt.Frame()

	// 1. 应渲染手机端 4 标签底栏，而非桌面左侧栏
	for _, tab := range []string{"发现", "搜索", "曲库", "设置"} {
		if !tt.HasText(tab) {
			t.Fatalf("expected mobile bottom nav tab %q, got texts: %q", tab, tt.Texts())
		}
	}
	if !tt.HasText("发现音乐") {
		t.Fatalf("expected Discover page on mobile launch")
	}

	// 2. 切换至搜索标签页（无写死热门词，仅在有记录时展示本地搜索历史）
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click mobile 搜索: %v", err)
	}
	if !tt.HasText("发现想听的音乐") || tt.HasText("热门搜索") {
		t.Fatalf("expected clean mobile Search page without hot keywords, got texts: %q", tt.Texts())
	}

	// 3. 切换至曲库标签页并验证子分类切换（我喜欢 / B站收藏 / 歌单 / 离线 / 历史）
	if err := tt.Click("曲库"); err != nil {
		t.Fatalf("click mobile 曲库: %v", err)
	}
	if !tt.HasText("音乐库") || !tt.HasText("我喜欢") || !tt.HasText("B站收藏") || !tt.HasText("歌单") || !tt.HasText("离线") {
		t.Fatalf("expected mobile library sub-tabs, got texts: %q", tt.Texts())
	}
	if err := tt.Click("离线"); err != nil {
		t.Fatalf("click mobile 离线 sub-tab: %v", err)
	}
	if !tt.HasText("还没有离线下载的歌曲") {
		t.Fatalf("expected empty mobile offline downloads state, got texts: %q", tt.Texts())
	}
	if err := tt.Click("B站收藏"); err != nil {
		t.Fatalf("click mobile B站收藏 sub-tab: %v", err)
	}
	if !tt.HasText("立即登录") {
		t.Fatalf("expected login prompt on mobile B站收藏, got texts: %q", tt.Texts())
	}

	// 4. 打开登录弹窗，验证支持「扫码登录」与移动端「粘贴 Cookie」双路径，并用 Android 返回键关闭
	if err := tt.Click("立即登录"); err != nil {
		t.Fatalf("click 立即登录: %v", err)
	}
	if !tt.HasText("粘贴 Cookie") {
		t.Fatalf("expected Cookie paste login tab in login modal, got texts: %q", tt.Texts())
	}
	if err := tt.Click("粘贴 Cookie"); err != nil {
		t.Fatalf("click 粘贴 Cookie tab: %v", err)
	}
	if !tt.HasText("验证并登录") {
		t.Fatalf("expected Cookie submit button, got texts: %q", tt.Texts())
	}

	// 5. Android 系统返回键优先关闭弹窗
	tt.Key(0, ui.KeyBack)
	if tt.HasText("验证并登录") {
		t.Fatalf("expected KeyBack to close login modal")
	}

	// 6. 切换至设置标签页：一级清爽菜单 -> 点进二级「播放与音质」子页 -> 返回键退回一级 -> 再按返回回首页
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click mobile 设置: %v", err)
	}
	if !tt.HasText("外观主题") || !tt.HasText("播放与音质") || !tt.HasText("离线缓存") || !tt.HasText("WebDAV 多端同步") {
		t.Fatalf("expected 4 mobile Settings overview entries, got texts: %q", tt.Texts())
	}
	if tt.HasText("常用快捷键") || tt.HasText("服务器地址") {
		t.Fatalf("expected desktop shortcuts and WebDAV form hidden on Settings level-1 overview")
	}
	if err := tt.Click("播放与音质"); err != nil {
		t.Fatalf("click mobile 播放与音质 sub-page: %v", err)
	}
	if !tt.HasText("默认偏好音质") || !tt.HasText("返回设置") {
		t.Fatalf("expected playback settings sub-page, got texts: %q", tt.Texts())
	}
	// 第一次按系统返回键退回设置一级概览
	tt.Key(0, ui.KeyBack)
	if tt.HasText("默认偏好音质") || !tt.HasText("WebDAV 多端同步") {
		t.Fatalf("expected KeyBack to pop from sub-page back to Settings overview, got texts: %q", tt.Texts())
	}

	// 7. 非首页标签按 Android 返回键回到「发现」首页
	tt.Key(0, ui.KeyBack)
	if !tt.HasText("发现音乐") {
		t.Fatalf("expected KeyBack from Settings to return to Discover, got texts: %q", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}
