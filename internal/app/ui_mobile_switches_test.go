package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/library"
)

func switchChecked(t *testing.T, tt *ui.Tester, label string) bool {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("switch %q not found in accessibility tree", label)
	}
	return info.Checked
}

// TestMobileSwitchesPersistOnClick 守卫自定义 mobSwitch 点击持久化与高频信号更新稳定（规避 MyGo mobile.Switch 状态回滚缺陷）。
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
		t.Cleanup(a.Close)
		a.page.Set(PageSettings)
		return a, statePath, ui.NewTester(a.View, 390, 844)
	}

	t.Run("WebDAVAutoSyncPersistsAcrossSaveAndReentry", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.webdavEndpoint.Set("https://dav.example.com/dav/")
		a.webdavUsername.Set("tester")
		a.webdavPassword.Set("secret")
		a.mobileSettingsSub.Set("webdav")
		tt.Frame()

		if switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected WebDAV auto-sync initially unchecked")
		}
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync: %v", err)
		}
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected switch checked after click")
		}
		if err := tt.Click("保存配置"); err != nil {
			t.Fatalf("click 保存配置: %v", err)
		}
		if err := tt.Click("返回设置"); err != nil {
			t.Fatalf("click 返回设置: %v", err)
		}
		tt.Frame()
		if !tt.HasText("自动同步已开") {
			t.Fatalf("expected settings overview to show 自动同步已开, texts=%q", tt.Texts())
		}

		a.mobileSettingsSub.Set("webdav")
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") || !a.webdavAutoSync.Peek() {
			t.Fatalf("expected WebDAV auto-sync to remain checked after re-entry")
		}
		if reloaded, err := library.Open(statePath); err != nil || !reloaded.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=true persisted in state.json, err=%v", err)
		}

		// 再次点击关闭并持久化
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync off: %v", err)
		}
		tt.Frame()
		if switchChecked(t, tt, "自动同步歌单与偏好") || a.webdavAutoSync.Peek() {
			t.Fatalf("expected WebDAV auto-sync turned off")
		}
		if reloaded, err := library.Open(statePath); err != nil || reloaded.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=false persisted after toggling off, err=%v", err)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("AutoUpdateSwitchSurvivesSignalBumps", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.mobileSettingsSub.Set("update")
		tt.Frame()

		if !switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update initially checked")
		}
		if err := tt.Click("启动时自动检查更新"); err != nil {
			t.Fatalf("click auto-update switch: %v", err)
		}
		tt.Frame()
		// 高频刷新 updateVer 不得令开关回弹或丢失状态
		for range 5 {
			bumpSig(a.updateVer)
			tt.Frame()
		}
		if switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update switch to stay unchecked across updateVer bumps")
		}
		if reloaded, err := library.Open(statePath); err != nil || reloaded.AutoCheckUpdate() {
			t.Fatalf("expected AutoCheckUpdate=false persisted to disk, err=%v", err)
		}
		assertCleanReactivity(t, tt)
	})
}
