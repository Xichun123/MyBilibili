package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/updater"
)

func newUpdateTestApp(t *testing.T, goos string, api *httptest.Server) *App {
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
	t.Cleanup(a.Close)
	a.updaterSvc = &updater.Service{
		Repo:           updater.DefaultGitHubRepo,
		APIBase:        api.URL,
		Client:         api.Client(),
		NativeEnabled:  func() bool { return false },
		CurrentVersion: func() string { return "0.0.2" },
		GOOS:           goos,
		GOARCH:         "arm64",
	}
	return a
}

// TestUpdateModalNonDismissibleBackdropAndIgnore 守卫更新弹窗点击遮罩不得误关的产品规则，以及忽略版本/手动检查重置逻辑。
func TestUpdateModalNonDismissibleBackdropAndIgnore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"tag_name":     "v0.0.3",
			"body":         "- 支持应用内自动检查更新",
			"html_url":     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
			"published_at": time.Date(2026, 12, 6, 8, 0, 0, 0, time.UTC),
			"assets": []map[string]any{
				{"name": "mybilibili-0.0.3-arm64.dmg", "browser_download_url": "https://dl.example/app.dmg", "size": 5242880},
				{"name": "mybilibili-0.0.3-android-arm64.apk", "browser_download_url": "https://dl.example/app.apk", "size": 24117248},
			},
		})
	}))
	defer srv.Close()

	runCheck := func(t *testing.T, a *App, tt *ui.Tester, silent bool) {
		t.Helper()
		a.CheckForUpdates(silent)
		waitCondition(t, 2*time.Second, func() bool { return !a.snapshotUpdate().checking })
		tt.Frame()
		tt.Frame()
	}

	t.Run("DesktopBackdropNonDismissibleAndIgnore", func(t *testing.T) {
		a := newUpdateTestApp(t, "darwin", srv)
		a.page.Set(PageDiscover)
		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()

		runCheck(t, a, tt, true)
		if !a.updateModalOpen.Peek() || !tt.HasText("发现新版本") {
			t.Fatalf("expected desktop update modal open on auto check")
		}

		// 点击弹窗外遮罩区域与按 Escape 均不得关闭更新弹窗（DialogBase + refusable 零闪烁拒关）
		tt.ClickAt(ui.Point{X: 12, Y: 12})
		tt.Frame()
		tt.ClickAt(ui.Point{X: 1208, Y: 808})
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !a.updateModalOpen.Peek() || !tt.HasText("发现新版本") {
			t.Fatalf("desktop update modal must not dismiss on backdrop click or Escape")
		}

		// 忽略此版本后自动检查静默跳过；手动检查清除忽略并重新弹窗
		if err := tt.Click("忽略此版本"); err != nil {
			t.Fatalf("click 忽略此版本: %v", err)
		}
		tt.Frame()
		if a.updateModalOpen.Peek() || a.store.IgnoredUpdateVersion() != "0.0.3" {
			t.Fatalf("expected modal closed and version 0.0.3 ignored")
		}

		runCheck(t, a, tt, true)
		if a.updateModalOpen.Peek() {
			t.Fatalf("silent auto check must skip ignored version")
		}

		runCheck(t, a, tt, false)
		if !a.updateModalOpen.Peek() || a.store.IgnoredUpdateVersion() != "" {
			t.Fatalf("manual check must clear ignored version and reopen modal")
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileBackdropNonDismissible", func(t *testing.T) {
		a := newUpdateTestApp(t, "android", srv)
		a.page.Set(PageDiscover)
		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()

		runCheck(t, a, tt, true)
		if !a.updateModalOpen.Peek() || a.hasMobileSheetOpen() {
			t.Fatalf("expected centered mobile update modal (not bottom sheet), open=%v sheet=%v", a.updateModalOpen.Peek(), a.hasMobileSheetOpen())
		}

		// 点击遮罩上下空白区域与按 Escape 均不得关闭更新弹窗
		tt.ClickAt(ui.Point{X: 8, Y: 8})
		tt.Frame()
		tt.ClickAt(ui.Point{X: 8, Y: 836})
		tt.Frame()
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !a.updateModalOpen.Peek() || !tt.HasText("发现新版本") {
			t.Fatalf("mobile update modal must not dismiss on backdrop tap or Escape")
		}
		if err := tt.Click("稍后再说"); err != nil {
			t.Fatalf("click 稍后再说: %v", err)
		}
		if a.updateModalOpen.Peek() {
			t.Fatalf("expected mobile update modal closed via 稍后再说")
		}
		assertCleanReactivity(t, tt)
	})
}

func TestDesktopNativeSelfInstallAndRestart(t *testing.T) {
	a := newTestApp(t)
	var relaunched atomic.Bool
	a.relaunchFn = func() { relaunched.Store(true) }

	info := &updater.ReleaseInfo{
		CurrentVersion: "0.0.2",
		LatestVersion:  "0.0.3",
		HasUpdate:      true,
		CanSelfInstall: true,
		ReleaseNotes:   "- 原地增量自动更新",
	}
	info.SetInstallFunc(func(_ context.Context, progress func(downloaded, total int64)) error {
		if progress != nil {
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
	waitCondition(t, 2*time.Second, func() bool { return a.snapshotUpdate().readyToRestart })
	tt.Frame()
	if err := tt.Click("立即重启应用"); err != nil {
		t.Fatalf("click 立即重启应用: %v", err)
	}
	if !relaunched.Load() {
		t.Fatalf("expected relaunchFn invoked")
	}
}

type stubAndroidInstaller struct {
	canInstall atomic.Bool
}

func (s *stubAndroidInstaller) SourceAPKPath() string              { return "" }
func (s *stubAndroidInstaller) CanRequestPackageInstalls() bool    { return s.canInstall.Load() }
func (s *stubAndroidInstaller) OpenInstallPermissionSettings() error { return nil }
func (s *stubAndroidInstaller) InstallAPK(string) error            { return nil }
func (s *stubAndroidInstaller) OnInstallEvent(func(updater.AndroidInstallEvent)) io.Closer {
	return io.NopCloser(bytes.NewReader(nil))
}

func TestMobileAndroidDeltaUpdateWorkflow(t *testing.T) {
	a := newTestApp(t)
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

	if desc := updateModeDescription(info, true); !strings.Contains(desc, "增量更新") || !strings.Contains(desc, "省") {
		t.Fatalf("expected delta savings description, got %q", desc)
	}
	a.updateModalOpen.Set(true)
	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	// 1. 首次安装缺未知来源权限 -> awaitingPerm 并显示「继续安装」
	if err := tt.Click("增量更新 (3.4 MB)"); err != nil {
		t.Fatalf("click delta update: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		st := a.snapshotUpdate()
		return !st.installing && st.awaitingPerm
	})
	tt.Frame()
	if !tt.HasText("继续安装") {
		t.Fatalf("expected '继续安装' button when awaiting permission, texts=%q", tt.Texts())
	}

	// 2. 授权返回前台 HandleResume -> 自动续装进入 systemPending
	stub.canInstall.Store(true)
	a.HandleResume()
	waitCondition(t, 2*time.Second, func() bool {
		st := a.snapshotUpdate()
		return installCalls.Load() == 2 && !st.installing && st.systemPending
	})
	if st := a.snapshotUpdate(); st.readyToRestart || st.awaitingPerm {
		t.Fatalf("expected systemPending without readyToRestart/awaitingPerm, got %+v", st)
	}

	// 3. 原生取消广播与国产 ROM 无广播切回前台均须安全解锁 systemPending
	a.handleAndroidInstallEvent(updater.AndroidInstallEvent{Status: "cancelled", Message: "已取消安装更新"})
	if st := a.snapshotUpdate(); st.systemPending || st.statusErr {
		t.Fatalf("expected cancelled event to clear systemPending, got %+v", st)
	}
	a.handleAndroidInstallEvent(updater.AndroidInstallEvent{Status: "pending_user_action", Message: "请在系统弹窗中确认安装更新"})
	a.HandleResume()
	if a.snapshotUpdate().systemPending {
		t.Fatalf("expected HandleResume to unlock systemPending on domestic ROMs without cancel broadcast")
	}
}

func TestMobileUpdateModalNarrow360AndLandscapeBounds(t *testing.T) {
	a := newTestApp(t)
	info := &updater.ReleaseInfo{
		CurrentVersion: "0.1.14",
		LatestVersion:  "0.1.15",
		HasUpdate:      true,
		CanSelfInstall: true,
		ReleaseNotes:   "- 优化移动端界面体验\n- 修复若干窄屏裁切问题\n- 提升列表流畅度",
	}
	a.dataMu.Lock()
	a.updateInfo = info
	a.dataMu.Unlock()
	a.updateModalOpen.Set(true)

	tt := ui.NewTester(a.View, 360, 780)
	tt.Frame()

	for _, lbl := range []string{"稍后再说", "忽略此版本", "发布页"} {
		btn, ok := tt.AccessByRole(ui.RoleButton, lbl)
		if !ok {
			t.Fatalf("360px update modal missing button %q", lbl)
		}
		if btn.Bounds.X < 0 || btn.Bounds.X+btn.Bounds.W > 360 || btn.Bounds.W < btn.UnclippedBounds.W-0.5 {
			t.Fatalf("360px update modal button %q clipped: bounds=%+v unclipped=%+v", lbl, btn.Bounds, btn.UnclippedBounds)
		}
		if lbl == "忽略此版本" && btn.Bounds.W < 76 {
			t.Fatalf("360px 忽略此版本 button too narrow to render 5 chars without clip: w=%.1f", btn.Bounds.W)
		}
	}

	// 横屏短视口（< 720 保持移动态）下更新弹窗不得越出安全区边界
	tt.Resize(680, 360)
	tt.SetInsets(24, 0, 20, 0)
	tt.Frame()
	dlg, ok := tt.AccessByRole(ui.RoleDialog, "")
	if !ok {
		for _, item := range tt.AccessAll() {
			if item.Role == ui.RoleDialog {
				dlg = item
				ok = true
				break
			}
		}
	}
	if !ok {
		t.Fatalf("expected RoleDialog for mobile update modal in landscape")
	}
	if dlg.Bounds.H > 360-24-20-30 {
		t.Fatalf("landscape mobile update modal exceeded safe viewport max height: bounds=%+v", dlg.Bounds)
	}
	assertCleanReactivity(t, tt)
}

func TestNotifyUpdateRolledBackQueuesAndShowsToast(t *testing.T) {
	a := newTestApp(t)
	// 在首帧挂载前调用（模拟 main.go WhenReady 启动回滚检测）
	a.NotifyUpdateRolledBack("0.1.22")

	tt := ui.NewTester(a.View, 1220, 820)
	defer tt.Close()
	tt.Frame()

	want := "新版本 0.1.22 启动异常，已自动回滚至当前稳定版本"
	if !tt.HasText(want) {
		t.Fatalf("expected rollback toast %q on first frame, texts=%q", want, tt.Texts())
	}

	// 超时自动消失
	tt.Advance(4500 * time.Millisecond)
	if tt.HasText(want) {
		t.Fatalf("expected rollback toast auto-dismissed after timeout, texts=%q", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}
