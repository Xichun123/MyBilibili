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

	// 1. 切换到搜索页
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索: %v", err)
	}
	if !tt.HasText("周杰伦 现场") {
		t.Fatalf("expected hot search chips on Search page, got texts: %q", tt.Texts())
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
	if err := tt.Click("已隐藏（点击开启）"); err != nil {
		t.Fatalf("click MV lyrics toggle: %v", err)
	}
	if !tt.HasText("已开启（点击隐藏）") {
		t.Fatalf("expected MV lyrics toggle to update to 已开启（点击隐藏）")
	}
	if err := tt.Click("开启桌面歌词"); err != nil {
		t.Fatalf("click 开启桌面歌词: %v", err)
	}
	if !tt.HasText("关闭桌面歌词") {
		t.Fatalf("expected desk lyrics toggle to update to 关闭桌面歌词")
	}
	tt.Scroll(600, 400, 0, 480)
	tt.Frame()
	if err := tt.Click("2 GB"); err != nil {
		t.Fatalf("click 2 GB cache cap: %v", err)
	}
	if err := tt.Click("开启自动同步"); err != nil {
		t.Fatalf("click 开启自动同步: %v", err)
	}
	if !tt.HasText("已开启自动同步") {
		t.Fatalf("expected WebDAV auto-sync toggle to update to 已开启自动同步")
	}

	// 4. 切换到 B 站收藏页（游客态应显示扫码登录引导）
	if err := tt.Click("B 站收藏与合集"); err != nil {
		t.Fatalf("click B 站收藏与合集: %v", err)
	}
	if !tt.HasText("尚未登录 B 站账号") {
		t.Fatalf("expected login prompt on BiliFolders page")
	}
}
