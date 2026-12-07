package app

import (
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/library"
	"mybilibili/internal/updater"
)

func waitCondition(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("condition not met within %v", timeout)
}

func TestStoreUpdatePreferences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := library.Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !st.AutoCheckUpdate() {
		t.Fatalf("expected AutoCheckUpdate default true")
	}
	if err := st.SetAutoCheckUpdate(false); err != nil {
		t.Fatalf("SetAutoCheckUpdate: %v", err)
	}
	if err := st.SetIgnoredUpdateVersion("0.0.3"); err != nil {
		t.Fatalf("SetIgnoredUpdateVersion: %v", err)
	}

	reloaded, err := library.Open(path)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if reloaded.AutoCheckUpdate() {
		t.Fatalf("expected AutoCheckUpdate persisted as false")
	}
	if reloaded.IgnoredUpdateVersion() != "0.0.3" {
		t.Fatalf("expected IgnoredUpdateVersion 0.0.3, got %q", reloaded.IgnoredUpdateVersion())
	}
}

func TestDesktopAndMobileUpdateWorkflows(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.0.3",
			"body":         "- 新增状态栏迷你播控卡片\n- 支持本地歌单重命名\n- 支持应用内自动检查更新",
			"html_url":     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
			"published_at": time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC),
			"assets": []map[string]any{
				{
					"name":                 "mybilibili-0.0.3-arm64.dmg",
					"browser_download_url": "https://dl.example/mybilibili-0.0.3-arm64.dmg",
					"size":                 5242880,
				},
				{
					"name":                 "mybilibili-0.0.3-android-arm64.apk",
					"browser_download_url": "https://dl.example/mybilibili-0.0.3-android-arm64.apk",
					"size":                 24117248,
				},
				{
					"name":                 "mybilibili-0.0.3-ios-arm64.ipa",
					"browser_download_url": "https://dl.example/mybilibili-0.0.3-ios-arm64.ipa",
					"size":                 18874368,
				},
			},
		})
	}))
	defer srv.Close()

	newTestApp := func(t *testing.T, goos string) *App {
		t.Helper()
		tmp := t.TempDir()
		a, err := New(Options{
			StatePath:       filepath.Join(tmp, "state.json"),
			CacheDir:        filepath.Join(tmp, "cache"),
			AppVersion:      "0.0.2",
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		t.Cleanup(func() { a.Close() })
		a.updaterSvc = &updater.Service{
			Repo:           updater.DefaultGitHubRepo,
			APIBase:        srv.URL,
			Client:         srv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.0.2" },
			GOOS:           goos,
			GOARCH:         "arm64",
		}
		return a
	}

	t.Run("DesktopManualCheckModalAndDownloadFallback", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		a.darkMode = false
		a.themePref = "light"
		a.page = PageSettings

		var openedURL string
		a.openExternalFn = func(u string) error {
			openedURL = u
			return nil
		}

		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()

		// 触发手动检查更新
		a.CheckForUpdates(false)
		waitCondition(t, 2*time.Second, func() bool {
			st := a.snapshotUpdate()
			return !st.checking && st.info != nil && st.info.HasUpdate
		})

		tt.Frame()
		if !a.isUpdateModalOpen() {
			t.Fatalf("expected update modal to open on manual check")
		}
		if !tt.HasText("发现新版本") || !tt.HasText("下载安装包") {
			t.Fatalf("expected update modal text, got %q", tt.Texts())
		}

		// 像素校验：浅色模式下弹窗卡片保持纯白，弹窗外遮罩压暗
		if r, ok := tt.Find("发现新版本"); ok {
			img := tt.Image()
			cardPx := img.RGBAAt(int(r.X+160), int(r.Y+4))
			scrimPx := img.RGBAAt(20, 20)
			if cardPx.R < 245 || cardPx.G < 245 || cardPx.B < 245 {
				t.Fatalf("expected white update modal card above scrim, got %+v", cardPx)
			}
			if scrimPx.R > 210 || scrimPx.G > 210 || scrimPx.B > 210 {
				t.Fatalf("expected dimmed scrim outside update modal, got %+v", scrimPx)
			}
		} else {
			t.Fatalf("could not locate update modal header")
		}

		// 点击下载安装包 -> 打开匹配到的 arm64.dmg 链接
		if err := tt.Click("下载安装包"); err != nil {
			t.Fatalf("click 下载安装包: %v", err)
		}
		if openedURL != "https://dl.example/mybilibili-0.0.3-arm64.dmg" {
			t.Fatalf("unexpected download URL: %q", openedURL)
		}

		// 点击忽略此版本 -> 持久化并隐藏小红点
		if err := tt.Click("忽略此版本"); err != nil {
			t.Fatalf("click 忽略此版本: %v", err)
		}
		if a.isUpdateModalOpen() {
			t.Fatalf("expected modal closed after ignoring update")
		}
		if a.hasVisibleUpdateBadge() {
			t.Fatalf("expected update badge hidden for ignored version")
		}
		if a.store.IgnoredUpdateVersion() != "0.0.3" {
			t.Fatalf("expected ignored version persisted")
		}
	})

	t.Run("DesktopNativeSelfInstallAndRestart", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		var relaunched atomic.Bool
		a.relaunchFn = func() { relaunched.Store(true) }

		info := &updater.ReleaseInfo{
			CurrentVersion: "0.0.2",
			LatestVersion:  "0.0.3",
			HasUpdate:      true,
			CanSelfInstall: true,
			ReleaseNotes:   "- 原地增量自动更新测试",
			ReleaseURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
		}
		info.SetInstallFunc(func(_ context.Context, progress func(downloaded, total int64)) error {
			if progress != nil {
				progress(512<<10, 1024<<10)
				progress(1024<<10, 1024<<10)
			}
			return nil
		})
		a.dataMu.Lock()
		a.updateInfo = info
		a.updateModalOpen = true
		a.dataMu.Unlock()

		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()
		if err := tt.Click("下载并更新"); err != nil {
			t.Fatalf("click 下载并更新: %v", err)
		}
		waitCondition(t, 2*time.Second, func() bool {
			return a.snapshotUpdate().readyToRestart
		})
		tt.Frame()
		if !tt.HasText("立即重启应用") {
			t.Fatalf("expected restart button after install ready, texts=%q", tt.Texts())
		}
		if err := tt.Click("立即重启应用"); err != nil {
			t.Fatalf("click 立即重启应用: %v", err)
		}
		if !relaunched.Load() {
			t.Fatalf("expected relaunchFn invoked")
		}
	})

	t.Run("MobileUpdateSubPageAPKDownload", func(t *testing.T) {
		a := newTestApp(t, "android")
		a.page = PageSettings
		a.mobileSettingsSub = "update"
		var openedURL string
		a.openExternalFn = func(u string) error {
			openedURL = u
			return nil
		}

		a.CheckForUpdates(true)
		waitCondition(t, 2*time.Second, func() bool {
			st := a.snapshotUpdate()
			return !st.checking && st.info != nil && st.info.HasUpdate
		})

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		if !tt.HasText("下载安装包 (APK)") {
			t.Fatalf("expected mobile APK download button, texts=%q", tt.Texts())
		}
		if err := tt.Click("下载安装包 (APK)"); err != nil {
			t.Fatalf("click mobile APK download: %v", err)
		}
		if openedURL != "https://dl.example/mybilibili-0.0.3-android-arm64.apk" {
			t.Fatalf("unexpected android download URL: %q", openedURL)
		}
	})

	t.Run("MobileUpdateSubPageIPADownload", func(t *testing.T) {
		a := newTestApp(t, "ios")
		a.page = PageSettings
		a.mobileSettingsSub = "update"
		var openedURL string
		a.openExternalFn = func(u string) error {
			openedURL = u
			return nil
		}

		a.CheckForUpdates(true)
		waitCondition(t, 2*time.Second, func() bool {
			st := a.snapshotUpdate()
			return !st.checking && st.info != nil && st.info.HasUpdate
		})

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		if !tt.HasText("下载安装包 (IPA)") {
			t.Fatalf("expected mobile IPA download button, texts=%q", tt.Texts())
		}
		if err := tt.Click("下载安装包 (IPA)"); err != nil {
			t.Fatalf("click mobile IPA download: %v", err)
		}
		if openedURL != "https://dl.example/mybilibili-0.0.3-ios-arm64.ipa" {
			t.Fatalf("unexpected ios download URL: %q", openedURL)
		}
	})

	t.Run("TrayMenuUpdateItemReflectsState", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		tc := &trayController{a: a}
		findItem := func(items []*mygo.MenuItem, id string) *mygo.MenuItem {
			for _, it := range items {
				if it.ID == id {
					return it
				}
			}
			return nil
		}

		it := findItem(tc.menuItems(), "tray-update")
		if it == nil || it.Label != "检查更新" || it.Disabled {
			t.Fatalf("expected idle tray-update item, got %+v", it)
		}

		a.dataMu.Lock()
		a.updateInfo = &updater.ReleaseInfo{CurrentVersion: "0.0.2", LatestVersion: "0.0.3", HasUpdate: true}
		a.dataMu.Unlock()
		it = findItem(tc.menuItems(), "tray-update")
		if it == nil || it.Label != "发现新版本 0.0.3" {
			t.Fatalf("expected available update label, got %+v", it)
		}

		a.dataMu.Lock()
		a.updateReadyToRestart = true
		a.dataMu.Unlock()
		it = findItem(tc.menuItems(), "tray-update")
		if it == nil || it.Label != "重启以完成更新" {
			t.Fatalf("expected restart label, got %+v", it)
		}
	})

	// 可选：当设置了 MYBILI_EXPORT_UPDATE_SHOTS=1 时导出深浅双主题截图供独立视觉审查。
	if os.Getenv("MYBILI_EXPORT_UPDATE_SHOTS") == "1" {
		dir := "/tmp/mybilibili-update-review"
		_ = os.MkdirAll(dir, 0o755)
		savePNG := func(tt *ui.Tester, path string) {
			f, err := os.Create(path)
			if err != nil {
				return
			}
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
		exportShots := func(prefix string, dark bool) {
			a := newTestApp(t, "darwin")
			a.darkMode = dark
			a.themePref = "light"
			if dark {
				a.themePref = "dark"
			}
			a.page = PageSettings
			a.dataMu.Lock()
			a.updateInfo = &updater.ReleaseInfo{
				CurrentVersion: "0.0.2",
				LatestVersion:  "0.0.3",
				HasUpdate:      true,
				CanSelfInstall: true,
				PublishedAt:    time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC),
				ReleaseNotes:   "- 新增状态栏迷你播控卡片与右键快捷菜单\n- 支持本地歌单重命名（桌面端 + 移动端 + 多端同步）\n- 支持 GitHub 应用内检查更新与一键重启升级",
				ReleaseURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
			}
			a.updateLastChecked = time.Date(2026, 12, 6, 14, 50, 0, 0, time.Local)
			a.updateStatusText = "发现新版本 0.0.3"
			a.updateModalOpen = true
			a.dataMu.Unlock()

			tt := ui.NewTester(a.View, 1220, 820)
			tt.Frame()
			savePNG(tt, filepath.Join(dir, prefix+"-desk-modal.png"))

			a.dataMu.Lock()
			a.updateModalOpen = false
			a.dataMu.Unlock()
			tt.Frame()
			// 滚动设置页到底部以展示软件更新卡片
			tt.Scroll(700, 400, 0, 1200)
			tt.Frame()
			savePNG(tt, filepath.Join(dir, prefix+"-desk-settings.png"))

			// 移动端更新二级页
			m := newTestApp(t, "android")
			m.darkMode = dark
			m.themePref = a.themePref
			m.page = PageSettings
			m.mobileSettingsSub = "update"
			m.dataMu.Lock()
			m.updateInfo = &updater.ReleaseInfo{
				CurrentVersion: "0.0.2",
				LatestVersion:  "0.0.3",
				HasUpdate:      true,
				CanSelfInstall: false,
				PublishedAt:    time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC),
				AssetName:      "mybilibili-0.0.3-android-arm64.apk",
				AssetSize:      24117248,
				ReleaseNotes:   "- 支持本地歌单重命名与多端同步\n- 新增应用内检查更新与一键下载 APK",
				DownloadURL:    "https://dl.example/app.apk",
				ReleaseURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
			}
			m.updateLastChecked = time.Date(2026, 12, 6, 14, 50, 0, 0, time.Local)
			m.updateStatusText = "发现新版本 0.0.3"
			m.dataMu.Unlock()
			mt := ui.NewTester(m.View, 390, 844)
			mt.Frame()
			savePNG(mt, filepath.Join(dir, prefix+"-mobile-update.png"))
		}
		exportShots("light", false)
		exportShots("dark", true)
	}
}
