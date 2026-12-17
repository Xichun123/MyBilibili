package app

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
			},
		})
	}))
	defer srv.Close()

	newTestAppWith := func(t *testing.T, goos string, api *httptest.Server, current string) *App {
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
			APIBase:        api.URL,
			Client:         api.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return current },
			GOOS:           goos,
			GOARCH:         "arm64",
		}
		return a
	}
	newTestApp := func(t *testing.T, goos string) *App {
		t.Helper()
		return newTestAppWith(t, goos, srv, "0.0.2")
	}
	// runCheck 触发一次检查，等待后台检查结束后再渲染一帧（执行主线程投递的弹窗与提示回调）。
	runCheck := func(t *testing.T, a *App, tt *ui.Tester, silent bool) {
		t.Helper()
		a.CheckForUpdates(silent)
		waitCondition(t, 2*time.Second, func() bool { return !a.snapshotUpdate().checking })
		tt.Frame()
		tt.Frame()
	}

	t.Run("DesktopManualCheckModalAndDownloadFallback", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		a.darkMode.Set(false)
		a.themePref.Set("light")
		a.page.Set(PageSettings)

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
		if !a.updateModalOpen.Peek() {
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
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected modal closed after ignoring update")
		}
		if a.hasVisibleUpdateBadge() {
			t.Fatalf("expected update badge hidden for ignored version")
		}
		if a.store.IgnoredUpdateVersion() != "0.0.3" {
			t.Fatalf("expected ignored version persisted")
		}

		// 桌面端设置页「软件更新」卡片应展示美化后的 GitHub 开源仓库行并可打开/复制
		for i := 0; i < 10; i++ {
			tt.Scroll(ui.Point{X: 700, Y: 500}, 0, 400)
		}
		if !tt.HasText("github.com/Xichun123/MyBilibili") {
			t.Fatalf("expected GitHub repo short URL in desktop update settings card, texts=%q", tt.Texts())
		}
		if err := tt.Click("打开 GitHub"); err != nil {
			t.Fatalf("click 打开 GitHub: %v", err)
		}
		if openedURL != "https://github.com/Xichun123/MyBilibili" {
			t.Fatalf("unexpected desktop GitHub repo URL: %q", openedURL)
		}
		if err := tt.Click("复制 GitHub 地址"); err != nil {
			t.Fatalf("click 复制 GitHub 地址: %v", err)
		}
		if a.toastMsg.Peek() != "已复制 GitHub 仓库地址" {
			t.Fatalf("expected copy toast, got %q", a.toastMsg.Peek())
		}
		assertCleanReactivity(t, tt)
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
		a.dataMu.Unlock()
		a.updateModalOpen.Set(true)
		a.notifyUpdateState()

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
		a.page.Set(PageSettings)
		a.mobileSettingsSub.Set("update")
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
		if !tt.HasText("github.com/Xichun123/MyBilibili") {
			t.Fatalf("expected GitHub repo URL in mobile version card, texts=%q", tt.Texts())
		}
		if err := tt.Click("GitHub 地址"); err != nil {
			t.Fatalf("click mobile GitHub repo row: %v", err)
		}
		if openedURL != "https://github.com/Xichun123/MyBilibili" {
			t.Fatalf("unexpected mobile GitHub repo URL: %q", openedURL)
		}
		if err := tt.Click("下载安装包 (APK)"); err != nil {
			t.Fatalf("click mobile APK download: %v", err)
		}
		if openedURL != "https://dl.example/mybilibili-0.0.3-android-arm64.apk" {
			t.Fatalf("unexpected android download URL: %q", openedURL)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("DesktopStartupAutoCheckOpensModal", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		a.page.Set(PageDiscover)
		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()

		runCheck(t, a, tt, true)
		if st := a.snapshotUpdate(); st.info == nil || !st.info.HasUpdate {
			t.Fatalf("expected update info after auto check, got %+v", st.info)
		}
		if !a.updateModalOpen.Peek() {
			t.Fatalf("expected update modal to open on startup auto check")
		}
		for _, want := range []string{"发现新版本", "下载安装包", "稍后再说", "忽略此版本", "新增状态栏迷你播控卡片"} {
			if !tt.HasText(want) {
				t.Fatalf("expected %q in auto update modal, texts=%q", want, tt.Texts())
			}
		}
		if msg := a.toastMsg.Peek(); msg != "" {
			t.Fatalf("expected no toast on startup auto check, got %q", msg)
		}

		// 点击弹窗外空白遮罩区域不得误关闭弹窗
		tt.ClickAt(ui.Point{X: 12, Y: 12})
		tt.Frame()
		tt.ClickAt(ui.Point{X: 1208, Y: 808})
		tt.Frame()
		if !a.updateModalOpen.Peek() || !tt.HasText("发现新版本") {
			t.Fatalf("expected desktop update modal to stay open after clicking backdrop")
		}

		if err := tt.Click("稍后再说"); err != nil {
			t.Fatalf("click 稍后再说: %v", err)
		}
		tt.Frame()
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected modal closed after 稍后再说")
		}
		if a.store.IgnoredUpdateVersion() != "" {
			t.Fatalf("expected 稍后再说 not to ignore version")
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("DesktopStartupAutoCheckRespectsIgnoredVersion", func(t *testing.T) {
		a := newTestApp(t, "darwin")
		a.page.Set(PageDiscover)
		a.dataMu.Lock()
		a.ignoredUpdateVer = "0.0.3"
		a.dataMu.Unlock()
		_ = a.store.SetIgnoredUpdateVersion("0.0.3")

		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()

		runCheck(t, a, tt, true)
		if st := a.snapshotUpdate(); st.info == nil || !st.info.HasUpdate {
			t.Fatalf("expected update info after auto check, got %+v", st.info)
		}
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected no modal for ignored version on auto check")
		}
		if msg := a.toastMsg.Peek(); msg != "" {
			t.Fatalf("expected no toast for ignored version, got %q", msg)
		}
		if a.store.IgnoredUpdateVersion() != "0.0.3" {
			t.Fatalf("expected auto check to keep ignored version")
		}

		// 手动检查清除忽略标记并弹窗
		runCheck(t, a, tt, false)
		if !a.updateModalOpen.Peek() {
			t.Fatalf("expected modal to open on manual check of ignored version")
		}
		if !tt.HasText("发现新版本") {
			t.Fatalf("expected update modal text after manual check, texts=%q", tt.Texts())
		}
		if a.store.IgnoredUpdateVersion() != "" || a.snapshotUpdate().ignoredVersion != "" {
			t.Fatalf("expected manual check to clear ignored version")
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("DesktopStartupAutoCheckSilentWhenNoUpdateOrError", func(t *testing.T) {
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "boom", http.StatusInternalServerError)
		}))
		defer failSrv.Close()
		emptySrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.NotFound(w, r)
		}))
		defer emptySrv.Close()

		cases := []struct {
			name    string
			api     *httptest.Server
			current string
			check   func(t *testing.T, st updateSnapshot)
		}{
			{"UpToDate", srv, "0.0.3", func(t *testing.T, st updateSnapshot) {
				if st.info == nil || st.info.HasUpdate {
					t.Fatalf("expected up-to-date info, got %+v", st.info)
				}
			}},
			{"NoReleaseYet", emptySrv, "0.0.2", func(t *testing.T, st updateSnapshot) {
				if st.info == nil || st.info.HasUpdate {
					t.Fatalf("expected no update info, got %+v", st.info)
				}
			}},
			{"RequestFailed", failSrv, "0.0.2", func(t *testing.T, st updateSnapshot) {
				if st.info != nil && st.info.HasUpdate {
					t.Fatalf("expected no update on failed request, got %+v", st.info)
				}
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				a := newTestAppWith(t, "darwin", tc.api, tc.current)
				a.page.Set(PageDiscover)
				tt := ui.NewTester(a.View, 1220, 820)
				tt.Frame()

				runCheck(t, a, tt, true)
				tc.check(t, a.snapshotUpdate())
				if a.updateModalOpen.Peek() {
					t.Fatalf("expected no modal on silent auto check")
				}
				if msg := a.toastMsg.Peek(); msg != "" {
					t.Fatalf("expected no toast on silent auto check, got %q", msg)
				}
				if tt.HasText("发现新版本") {
					t.Fatalf("unexpected update prompt, texts=%q", tt.Texts())
				}
				assertCleanReactivity(t, tt)
			})
		}
	})

	t.Run("MobileStartupAutoCheckOpensModal", func(t *testing.T) {
		a := newTestApp(t, "android")
		a.darkMode.Set(false)
		a.themePref.Set("light")
		a.page.Set(PageDiscover)
		var openedURL string
		a.openExternalFn = func(u string) error {
			openedURL = u
			return nil
		}

		const winW, winH = 390, 844
		tt := ui.NewTester(a.View, winW, winH)
		tt.Frame()

		runCheck(t, a, tt, true)
		if !a.updateModalOpen.Peek() {
			t.Fatalf("expected mobile update modal to open on startup auto check")
		}
		if a.hasMobileSheetOpen() {
			t.Fatalf("expected centered update modal not to trigger bottom-sheet depth effect")
		}
		for _, want := range []string{"发现新版本", "0.0.2 → 0.0.3", "新增状态栏迷你播控卡片", "下载安装包 (APK)", "稍后再说", "忽略此版本", "发布页"} {
			if !tt.HasText(want) {
				t.Fatalf("expected %q in mobile update modal, texts=%q", want, tt.Texts())
			}
		}
		if msg := a.toastMsg.Peek(); msg != "" {
			t.Fatalf("expected no toast on mobile startup auto check, got %q", msg)
		}

		// 居中与层级校验：标题位于屏幕中部（非贴底抽屉），卡片纯白浮于压暗遮罩之上
		r, ok := tt.Find("发现新版本")
		if !ok {
			t.Fatalf("could not locate mobile update modal header")
		}
		if r.X < 24 || r.Y < winH*0.12 || r.Y > winH*0.5 {
			t.Fatalf("expected modal header in centered card, got rect %+v", r)
		}
		if gh, ok := tt.Find("发布页"); !ok || gh.Y+gh.H > winH-80 {
			t.Fatalf("expected modal actions well above screen bottom (not a bottom sheet), got %+v ok=%v", gh, ok)
		}
		img := tt.Image()
		// 标题列为弹性宽度，取卡片左侧内边距区域（图标左侧）采样卡片底色
		cardPx := img.RGBAAt(int(r.X-66), int(r.Y+4))
		if cardPx.R < 245 || cardPx.G < 245 || cardPx.B < 245 {
			t.Fatalf("expected white mobile update modal card above scrim, got %+v", cardPx)
		}
		for _, pt := range [][2]int{{8, 8}, {8, winH - 8}, {winW - 8, winH / 2}} {
			px := img.RGBAAt(pt[0], pt[1])
			if px.R > 160 || px.G > 160 || px.B > 160 {
				t.Fatalf("expected dimmed scrim at %v outside mobile modal, got %+v", pt, px)
			}
		}

		// 点击弹窗外空白遮罩区域不得误关闭弹窗
		tt.ClickAt(ui.Point{X: 8, Y: 8})
		tt.Frame()
		tt.ClickAt(ui.Point{X: 8, Y: winH - 8})
		tt.Frame()
		if !a.updateModalOpen.Peek() || !tt.HasText("发现新版本") {
			t.Fatalf("expected mobile update modal to stay open after tapping backdrop")
		}

		if err := tt.Click("下载安装包 (APK)"); err != nil {
			t.Fatalf("click mobile modal APK download: %v", err)
		}
		if openedURL != "https://dl.example/mybilibili-0.0.3-android-arm64.apk" {
			t.Fatalf("unexpected android download URL: %q", openedURL)
		}
		tt.Frame()

		if err := tt.Click("忽略此版本"); err != nil {
			t.Fatalf("click mobile modal 忽略此版本: %v", err)
		}
		tt.Frame()
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected mobile modal closed after ignoring")
		}
		if a.store.IgnoredUpdateVersion() != "0.0.3" {
			t.Fatalf("expected ignored version persisted")
		}
		assertCleanReactivity(t, tt)

		// 再次启动自动检查：已忽略版本不再弹出
		a.toastMsg.Set("")
		runCheck(t, a, tt, true)
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected ignored version not to reopen mobile modal")
		}
		if msg := a.toastMsg.Peek(); msg != "" {
			t.Fatalf("expected no toast for ignored version, got %q", msg)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileUpdateSubPageSkipsModal", func(t *testing.T) {
		a := newTestApp(t, "android")
		a.page.Set(PageSettings)
		a.mobileSettingsSub.Set("update")
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()

		runCheck(t, a, tt, true)
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected no extra modal while on mobile update sub page")
		}
		if !tt.HasText("下载安装包 (APK)") {
			t.Fatalf("expected update card on sub page, texts=%q", tt.Texts())
		}
		assertCleanReactivity(t, tt)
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
			a.darkMode.Set(dark)
			if dark {
				a.themePref.Set("dark")
			} else {
				a.themePref.Set("light")
			}
			a.page.Set(PageSettings)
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
			a.dataMu.Unlock()
			a.updateModalOpen.Set(true)

			tt := ui.NewTester(a.View, 1220, 820)
			tt.Frame()
			savePNG(tt, filepath.Join(dir, prefix+"-desk-modal.png"))

			a.updateModalOpen.Set(false)
			a.notifyUpdateState()
			tt.Frame()
			// 滚动设置页到底部以展示软件更新卡片
			tt.Scroll(ui.Point{X: 700, Y: 400}, 0, 1200)
			tt.Frame()
			savePNG(tt, filepath.Join(dir, prefix+"-desk-settings.png"))

			// 移动端更新二级页
			m := newTestApp(t, "android")
			m.darkMode.Set(dark)
			m.themePref.Set(a.themePref.Peek())
			m.page.Set(PageSettings)
			m.mobileSettingsSub.Set("update")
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

			// 移动端启动自动检查弹出的居中更新弹窗
			m.page.Set(PageDiscover)
			m.mobileSettingsSub.Set("")
			m.updateModalOpen.Set(true)
			mt.Frame()
			savePNG(mt, filepath.Join(dir, prefix+"-mobile-modal.png"))
		}
		exportShots("light", false)
		exportShots("dark", true)
	}
}

type stubAndroidInstaller struct {
	canInstall atomic.Bool
}

func (s *stubAndroidInstaller) SourceAPKPath() string           { return "" }
func (s *stubAndroidInstaller) CanRequestPackageInstalls() bool { return s.canInstall.Load() }
func (s *stubAndroidInstaller) OpenInstallPermissionSettings() error {
	return nil
}
func (s *stubAndroidInstaller) InstallAPK(string) error { return nil }
func (s *stubAndroidInstaller) OnInstallEvent(func(updater.AndroidInstallEvent)) io.Closer {
	return io.NopCloser(bytes.NewReader(nil))
}

func TestMobileAndroidDeltaUpdateWorkflow(t *testing.T) {
	dir := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(dir, "state.json"),
		CacheDir:        filepath.Join(dir, "cache"),
		AppVersion:      "0.1.14",
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { a.Close() })

	stub := &stubAndroidInstaller{}
	a.updaterSvc.AndroidInstaller = stub

	var installCalls atomic.Int32
	info := &updater.ReleaseInfo{
		CurrentVersion:     "0.1.14",
		LatestVersion:      "0.1.15",
		HasUpdate:          true,
		CanSelfInstall:     true,
		NeedsSystemInstall: true,
		IsDelta:            true,
		DeltaSize:          3_600_000,
		AssetSize:          23_500_000,
		AssetName:          "mybilibili-0.1.15-android-arm64.apk",
		ReleaseNotes:       "- 支持 Android 应用内增量更新",
	}
	info.SetInstallFunc(func(_ context.Context, progress func(downloaded, total int64)) error {
		n := installCalls.Add(1)
		if progress != nil {
			progress(1_800_000, 3_600_000)
			progress(3_600_000, 3_600_000)
		}
		if n == 1 {
			return updater.ErrInstallPermissionRequired
		}
		return nil
	})

	a.dataMu.Lock()
	a.updateInfo = info
	a.updateStatusText = "发现新版本 0.1.15"
	a.dataMu.Unlock()

	// 1. 验证增量更新文案与按钮渲染（弹窗 + 设置二级页）
	desc := updateModeDescription(info, true)
	if !strings.Contains(desc, "增量更新") || !strings.Contains(desc, "省") {
		t.Fatalf("expected delta savings description, got %q", desc)
	}
	a.updateModalOpen.Set(true)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()
	if !tt.HasText("增量更新") || !tt.HasText("省 85% 流量") {
		t.Fatalf("expected delta update button & savings in mobile modal, texts=%q", tt.Texts())
	}

	// 2. 点击增量更新按钮 -> 首次触发缺少未知来源权限 -> 进入 awaitingPerm 状态并显示「继续安装」
	if err := tt.Click("增量更新 (3.4 MB)"); err != nil {
		t.Fatalf("click delta update button: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		st := a.snapshotUpdate()
		return !st.installing && st.awaitingPerm
	})
	if st := a.snapshotUpdate(); st.readyToRestart || st.statusErr {
		t.Fatalf("expected clean awaitingPerm state, got %+v", st)
	}
	tt.Frame()
	if !tt.HasText("继续安装") {
		t.Fatalf("expected '继续安装' button when awaiting permission, texts=%q", tt.Texts())
	}

	// 3. 模拟用户授权后切回前台 HandleResume -> 自动续装并进入 systemPending（而非桌面端 readyToRestart）
	stub.canInstall.Store(true)
	a.HandleResume()
	waitCondition(t, 2*time.Second, func() bool {
		st := a.snapshotUpdate()
		return installCalls.Load() == 2 && !st.installing && st.systemPending
	})
	if st := a.snapshotUpdate(); st.readyToRestart || st.awaitingPerm {
		t.Fatalf("expected systemPending without readyToRestart, got %+v", st)
	}

	// 4. 模拟原生广播回传用户取消 -> 解锁按钮供免重下重试
	a.handleAndroidInstallEvent(updater.AndroidInstallEvent{
		Status:  "cancelled",
		Message: "已取消安装更新",
	})
	if st := a.snapshotUpdate(); st.systemPending || st.statusErr {
		t.Fatalf("expected cancelled event to clear systemPending, got %+v", st)
	}

	// 5. 模拟部分国产 ROM 未发取消广播、用户直接返回前台 -> HandleResume 同样安全解锁
	a.handleAndroidInstallEvent(updater.AndroidInstallEvent{
		Status:  "pending_user_action",
		Message: "请在系统弹窗中确认安装更新",
	})
	if !a.snapshotUpdate().systemPending {
		t.Fatalf("expected systemPending after pending_user_action")
	}
	a.HandleResume()
	if a.snapshotUpdate().systemPending {
		t.Fatalf("expected HandleResume to unlock systemPending when returning from installer sheet")
	}
}
