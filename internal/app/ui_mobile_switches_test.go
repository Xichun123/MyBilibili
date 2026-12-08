package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/library"
)

func switchChecked(t *testing.T, tt *ui.Tester, label string) bool {
	t.Helper()
	const accessChecked = 1 << 2 // platform.AccessChecked
	for _, n := range tt.Access().Nodes {
		if n.Role == ui.RoleSwitch && n.Label == label {
			return n.States&accessChecked != 0
		}
	}
	t.Fatalf("switch %q not found in accessibility tree", label)
	return false
}

func TestMobileSwitchesPersistOnClick(t *testing.T) {
	newMobileApp := func(t *testing.T) (*App, string, *ui.Tester) {
		t.Helper()
		statePath := filepath.Join(t.TempDir(), "state.json")
		a, err := New(Options{
			StatePath:       statePath,
			CacheDir:        filepath.Join(t.TempDir(), "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		t.Cleanup(func() { a.Close() })
		a.page.Set(PageSettings)
		tt := ui.NewTester(a.View, 390, 844)
		return a, statePath, tt
	}

	t.Run("WebDAVAutoSyncPersistsAcrossSaveAndReentry", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.webdavEndpoint.Set("https://dav.example.com/dav/")
		a.webdavUsername.Set("tester")
		a.webdavPassword.Set("secret")
		a.mobileSettingsSub.Set("webdav")
		tt.Frame()

		if switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected WebDAV auto-sync switch initially unchecked")
		}
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync switch: %v", err)
		}
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected switch to appear checked after click")
		}
		if err := tt.Click("保存配置"); err != nil {
			t.Fatalf("click save config: %v", err)
		}
		tt.Frame()

		// 退出子页再重新进入：一级页摘要和二级页开关状态都应保持开启
		if err := tt.Click("返回设置"); err != nil {
			t.Fatalf("click back to settings: %v", err)
		}
		tt.Frame()
		if !tt.HasText("自动同步已开") {
			t.Fatalf("expected settings overview to show 自动同步已开, texts=%q", tt.Texts())
		}

		a.mobileSettingsSub.Set("webdav")
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected WebDAV auto-sync switch to remain checked after re-entering page")
		}
		if !a.webdavAutoSync.Peek() {
			t.Fatalf("expected app webdavAutoSync signal true")
		}

		reloaded, err := library.Open(statePath)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		if !reloaded.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=true persisted in state.json, got %+v", reloaded.WebDAVConfig())
		}

		// 再次点击应能关闭并持久化
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync switch off: %v", err)
		}
		tt.Frame()
		if switchChecked(t, tt, "自动同步歌单与偏好") || a.webdavAutoSync.Peek() {
			t.Fatalf("expected WebDAV auto-sync switch turned off")
		}
		reloadedOff, err := library.Open(statePath)
		if err != nil {
			t.Fatalf("reopen store after toggle off: %v", err)
		}
		if reloadedOff.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=false persisted after toggling off")
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MVLyricsAndAutoUpdateSwitchesPersist", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)

		a.mobileSettingsSub.Set("playback")
		tt.Frame()
		if err := tt.Click("原视频（MV）叠加歌词"); err != nil {
			t.Fatalf("click MV lyrics switch: %v", err)
		}
		tt.Frame()
		reloaded, err := library.Open(statePath)
		if err != nil {
			t.Fatalf("reopen store after MV switch: %v", err)
		}
		if !reloaded.MVLyricsVisible() {
			t.Fatalf("expected MVLyricsVisible=true persisted to disk")
		}

		a.mobileSettingsSub.Set("update")
		tt.Frame()
		if !switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update switch initially checked")
		}
		if err := tt.Click("启动时自动检查更新"); err != nil {
			t.Fatalf("click auto-update switch: %v", err)
		}
		tt.Frame()
		if switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update switch unchecked after click")
		}
		reloadedUpd, err := library.Open(statePath)
		if err != nil {
			t.Fatalf("reopen store after auto-update switch: %v", err)
		}
		if reloadedUpd.AutoCheckUpdate() {
			t.Fatalf("expected AutoCheckUpdate=false persisted to disk")
		}
		assertCleanReactivity(t, tt)
	})
}
