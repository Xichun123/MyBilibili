package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDeskLyricsBackgroundTransparent(t *testing.T) {
	tmp := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { a.Close() })

	// 浅色主题下根元素默认背景为纯白；桌面歌词必须显式透明，不能遮挡底层窗口文字。
	a.darkMode.Set(false)
	a.themePref.Set("light")

	d := &deskLyrics{
		a:     a,
		hover: ui.NewSignal(false),
	}
	tt := ui.NewTester(d.view, deskWidth, deskHeight)
	tt.Frame()

	// 未悬停时，窗口四周空白区域必须完全透明（alpha == 0）。
	img := tt.Image()
	for _, pt := range [][2]int{{4, 4}, {40, 74}, {deskWidth - 40, 74}, {deskWidth - 5, deskHeight - 5}} {
		px := img.RGBAAt(pt[0], pt[1])
		if px.A != 0 {
			t.Fatalf("non-hovered desktop lyrics pixel (%d,%d) must be fully transparent, got RGBA=%+v", pt[0], pt[1], px)
		}
	}

	// 未锁定悬停时，浮层出现半透明深色面板（不完全不透明，也非纯白）。
	d.hover.Set(true)
	tt.Frame()
	hoverPx := tt.Image().RGBAAt(40, 74)
	if hoverPx.A == 0 || hoverPx.A == 255 || hoverPx.R > 40 || hoverPx.G > 40 || hoverPx.B > 40 {
		t.Fatalf("hovered unlocked desktop lyrics should have translucent dark backdrop, got RGBA=%+v", hoverPx)
	}

	// 锁定后即便鼠标悬停，大背景仍须完全透明（仅中央显示解锁按钮）。
	a.SetDeskLocked(true)
	tt.Frame()
	lockedPx := tt.Image().RGBAAt(40, 74)
	if lockedPx.A != 0 {
		t.Fatalf("hovered locked desktop lyrics pixel (40,74) must stay fully transparent, got RGBA=%+v", lockedPx)
	}

	// 移出鼠标后保持完全透明。
	d.hover.Set(false)
	tt.Frame()
	if px := tt.Image().RGBAAt(40, 74); px.A != 0 {
		t.Fatalf("after mouse leaves desktop lyrics, pixel (40,74) must be fully transparent, got RGBA=%+v", px)
	}

	assertCleanReactivity(t, tt)
}
