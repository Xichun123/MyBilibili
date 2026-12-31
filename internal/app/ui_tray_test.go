package app

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// TestTrayFlyoutOptionsNonActivating 守卫 macOS 托盘浮层不激活主窗口的 AppKit 配置约定。
func TestTrayFlyoutOptionsNonActivating(t *testing.T) {
	opts := trayFlyoutOptions(nil, nil)
	if opts.Popover {
		t.Fatalf("Popover must be false so clicking the macOS menu bar icon never activates the app or raises the main window")
	}
	if opts.Vibrancy != mygo.VibrancyPopover {
		t.Fatalf("Vibrancy = %q, want %q", opts.Vibrancy, mygo.VibrancyPopover)
	}
	if !opts.Shadow || !opts.Focusable || !opts.FitContent {
		t.Fatalf("expected Shadow/Focusable/FitContent all enabled, got %+v", opts)
	}
	if opts.Placement != mygo.PlacementBottom || opts.Gap <= 0 {
		t.Fatalf("Placement=%q Gap=%d, want bottom with positive gap", opts.Placement, opts.Gap)
	}
}

// TestTrayPopoverVibrancyAndSystemThemeNoCycle 守卫 vibrancy 与跟随系统主题切换时 SetThemes 不产生信号循环。
func TestTrayPopoverVibrancyAndSystemThemeNoCycle(t *testing.T) {
	cases := []struct {
		name     string
		pref     string
		vibrancy bool
	}{
		{name: "VibrancyFollowsSystem", pref: "dark", vibrancy: true},
		{name: "SystemThemeWithoutVibrancy", pref: "system", vibrancy: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestApp(t)
			a.themePref.Set(tc.pref)
			a.darkMode.Set(tc.pref != "light")

			tt := ui.NewTester(func() {
				a.renderTrayPopover(func(trayOpenTarget) {}, func() {})
			}, trayPanelWidth, trayPanelMaxHeight)
			if tc.vibrancy {
				tt.SetVibrancy(true)
			}
			tt.Frame()
			tt.SetDark(true)
			tt.Frame()
			tt.SetDark(false)
			tt.Frame()

			if !tt.HasText("尚未播放") {
				t.Fatalf("expected tray popover to render cleanly, texts=%q", tt.Texts())
			}
			assertCleanReactivity(t, tt)
		})
	}
}

func TestTrayVolumeSliderHandlesPointerCancel(t *testing.T) {
	a := newTestApp(t)
	tt := ui.NewTester(func() {
		a.renderTrayPopover(func(trayOpenTarget) {}, func() {})
	}, trayPanelWidth, trayPanelMaxHeight)
	defer tt.Close()
	tt.Frame()

	r, ok := tt.Find("音量")
	if !ok {
		t.Fatalf("tray volume slider not found")
	}
	tt.Press(ui.Point{X: r.X + r.W*0.5, Y: r.Y + r.H/2}, 0)
	tt.CancelPress()
	tt.Frame()
	assertCleanReactivity(t, tt)
}
