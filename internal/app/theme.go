package app

import (
	"cmp"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

var (
	colorWhite = ui.Hex("#ffffff")
	colorInk   = ui.Hex("#0b0b0d")
)

// Palette 完全对齐 MySpotify 的中性灰视觉层次与 Oklch 活力强调色。
type Palette struct {
	Dark          bool
	Canvas        ui.Color // 主内容底色
	Sidebar       ui.Color // 侧边栏底色
	Card          ui.Color // 卡片底色
	CardHover     ui.Color // 卡片悬停色
	PlayerBar     ui.Color // 底部悬浮播放条底色
	Overlay       ui.Color // 弹窗遮罩
	Border        ui.Color // 极细发丝分割线
	Hover         ui.Color // 图标按钮悬停圆底
	Press         ui.Color // 按下态
	Text          ui.Color // 主文字
	TextSecondary ui.Color // 次级文字
	TextMuted     ui.Color // 弱化文字
	Accent        ui.Color // 强调色
	AccentSoft    ui.Color // 强调色浅底
	AccentHover   ui.Color // 强调色悬停
	BadgeBg       ui.Color // 徽标底色
	Danger        ui.Color // 警示色
}

func paletteFor(dark bool) Palette {
	if dark {
		accent := ui.Oklch(0.66, 0.2, 22)
		return Palette{
			Dark:          true,
			Canvas:        ui.Hex("#141416"),
			Sidebar:       ui.Hex("#1c1c1f"),
			Card:          ui.Hex("#1e1e22"),
			CardHover:     ui.Hex("#27272c"),
			PlayerBar:     ui.Hex("#18181b").Alpha(0.95),
			Overlay:       ui.RGBA(0, 0, 0, 0.72),
			Border:        ui.RGBA(255, 255, 255, 0.07),
			Hover:         ui.RGBA(255, 255, 255, 0.08),
			Press:         ui.RGBA(255, 255, 255, 0.14),
			Text:          ui.Hex("#f5f5f7"),
			TextSecondary: ui.RGBA(235, 235, 245, 0.62),
			TextMuted:     ui.RGBA(235, 235, 245, 0.42),
			Accent:        accent,
			AccentSoft:    accent.Alpha(0.16),
			AccentHover:   ui.Oklch(0.71, 0.2, 22),
			BadgeBg:       ui.RGBA(255, 255, 255, 0.09),
			Danger:        ui.Hex("#ff5c6c"),
		}
	}
	accent := ui.Oklch(0.6, 0.21, 24)
	return Palette{
		Dark:          false,
		Canvas:        ui.Hex("#ffffff"),
		Sidebar:       ui.Hex("#f4f4f6"),
		Card:          ui.Hex("#f7f7f9"),
		CardHover:     ui.Hex("#ededf2"),
		PlayerBar:     ui.Hex("#ffffff").Alpha(0.95),
		Overlay:       ui.RGBA(0, 0, 0, 0.42),
		Border:        ui.RGBA(0, 0, 0, 0.07),
		Hover:         ui.RGBA(0, 0, 0, 0.05),
		Press:         ui.RGBA(0, 0, 0, 0.09),
		Text:          ui.Hex("#1d1d1f"),
		TextSecondary: ui.RGBA(60, 60, 67, 0.68),
		TextMuted:     ui.RGBA(60, 60, 67, 0.44),
		Accent:        accent,
		AccentSoft:    accent.Alpha(0.12),
		AccentHover:   ui.Oklch(0.64, 0.21, 24),
		BadgeBg:       ui.RGBA(0, 0, 0, 0.06),
		Danger:        ui.Hex("#d93f4c"),
	}
}

func buildUITheme(dark bool) *ui.Theme {
	var t *ui.Theme
	if dark {
		t = ui.DarkTheme()
		t.Background = ui.Hex("#141416")
		t.Surface = ui.Hex("#202024")
		t.SurfaceHover = ui.Hex("#2a2a30")
		t.SurfacePressed = ui.Hex("#32323a")
		t.Border = ui.RGBA(255, 255, 255, 0.09)
		t.Accent = ui.Oklch(0.66, 0.2, 22)
		t.AccentHover = ui.Oklch(0.71, 0.2, 22)
		t.AccentPressed = ui.Oklch(0.58, 0.2, 22)
		t.AccentText = colorWhite
	} else {
		t = ui.LightTheme()
		t.Background = ui.Hex("#ffffff")
		t.Surface = ui.Hex("#f5f5f7")
		t.SurfaceHover = ui.Hex("#ebebef")
		t.SurfacePressed = ui.Hex("#e2e2e8")
		t.Border = ui.RGBA(0, 0, 0, 0.08)
		t.Accent = ui.Oklch(0.6, 0.21, 24)
		t.AccentHover = ui.Oklch(0.64, 0.21, 24)
		t.AccentPressed = ui.Oklch(0.54, 0.21, 24)
		t.AccentText = colorWhite
	}
	t.Radius = 8
	return t
}

// roundButton 复刻 MySpotify 的无边框圆形图标按钮：悬停时浮现柔和圆形底色，按下时轻弹缩放。
func roundButton(c *ui.Context, size float32, color ui.Color, label string) ui.Element {
	box := size + 16
	b := ui.ButtonBase(c).Size(box, box).Radius(box / 2).AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	bg := ui.Color{}
	if b.Pressed() {
		bg = color.Alpha(0.16)
	} else if b.Hovered() {
		bg = color.Alpha(0.10)
	}
	scale := float32(1)
	if b.Pressed() {
		scale = 0.90
	}
	s := b.AnimateTo("press", scale, ui.Snappy)
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).TextColor(color).Scale(s, s)
	return b
}

func iconButton(c *ui.Context, icon *ui.SVG, size float32, color ui.Color, label string) ui.Element {
	b := roundButton(c, size, color, label)
	b.Children(func() { ui.Icon(c, icon).Size(size, size) })
	return b
}

// playButton 复刻 MySpotify 的播放/暂停图标按钮，切换时带弹簧缩放形变动画。
func playButton(c *ui.Context, playing bool, size float32, color ui.Color) ui.Element {
	label := "播放"
	if playing {
		label = "暂停"
	}
	b := roundButton(c, size, color, label)
	to := float32(0)
	if playing {
		to = 1
	}
	v := b.AnimateTo("playing", to, ui.Animation{Spring: ui.SpringOptions{Duration: 320 * time.Millisecond, Bounce: 0.28}})
	b.Children(func() {
		ui.Box(c).Size(size, size).Children(func() {
			for _, it := range []struct {
				svg   *ui.SVG
				shown float32
			}{{iconPlay, 1 - v}, {iconPause, v}} {
				if it.shown <= 0.01 {
					continue
				}
				sc := 0.45 + 0.55*it.shown
				ui.Icon(c, it.svg).Absolute().Top(0).Left(0).Size(size, size).Scale(sc, sc).Opacity(min(it.shown, 1))
			}
		})
	})
	return b
}

// pillBadge 复刻 MySpotify 的紧凑胶囊徽标按钮（MV、倍速、桌面歌词等开关）。
func pillBadge(c *ui.Context, text, label string, on bool, color, ink ui.Color) bool {
	b := ui.ButtonBase(c).Padding(3, 8, 3, 8).Radius(6).AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	edge, bg, fg := color.Alpha(0.38), ui.Color{}, color.Alpha(0.75)
	switch {
	case on:
		edge, bg, fg = color.Alpha(0.95), color.Alpha(0.95), ink
	case b.Hovered():
		edge, fg = color.Alpha(0.75), color
	}
	b.Border(1, edge).Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).TextColor(fg)
	b.Children(func() {
		ui.Text(c, text).FontSize(11).FontWeight(700).LetterSpacing(0.3).NoWrap()
	})
	return b.Clicked()
}

// scrubState 保存自绘进度条的拖动与交互状态。
type scrubState struct {
	v      float64
	held   bool
	active bool
}

// scrubber 复刻 MySpotify 自绘进度条：平时 4px 细线，悬停丝滑加粗至 6px 并浮现带阴影圆点，播放时按像素精度调度刷新。
func scrubber(c *ui.Context, st *scrubState, pos, dur time.Duration, rate float64, playing bool, track, fill ui.Color, height float32, onSeek func(time.Duration)) ui.Element {
	durSec := dur.Seconds()
	if !st.active && !st.held {
		st.v = pos.Seconds()
	}
	s := ui.SliderBase(c, &st.v, 0, max(durSec, 1)).Height(height).FocusRing(false).Label("播放进度").Cursor(ui.CursorPointer)
	s.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			st.held = ev.Button == 0
		case ui.InputPointerUp:
			st.held = false
		}
		return false
	})
	switch {
	case st.held:
		st.active = true
	case st.active:
		st.active = false
		if onSeek != nil && durSec > 0 {
			onSeek(time.Duration(min(st.v, max(0, durSec-0.5)) * float64(time.Second)))
		}
	case s.Changed():
		if onSeek != nil && durSec > 0 {
			onSeek(time.Duration(min(st.v, max(0, durSec-0.5)) * float64(time.Second)))
		}
	}

	hot := s.Hovered() || st.held
	thickTarget := float32(4)
	if hot {
		thickTarget = 6
	}
	thick := s.AnimateTo("thick", thickTarget, ui.Snappy)
	knobTarget := float32(0)
	if hot {
		knobTarget = 1
	}
	knob := s.AnimateTo("knob", knobTarget, ui.Snappy)

	s.Draw(func(p *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pos.Seconds()
		}
		frac := float32(0)
		if durSec > 0 {
			frac = float32(min(1, max(0, at/durSec)))
		}
		y := r.Y + (r.H-thick)/2
		head := r.X + r.W*frac
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: thick}, track, thick/2)
		if head > r.X {
			p.Fill(ui.Rect{X: r.X, Y: y, W: max(thick, head-r.X), H: thick}, fill, thick/2)
		}
		if knob > 0.01 {
			k := 12 * knob
			p.Shadow(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, k/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.32))
			p.Fill(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, fill, k/2)
		}
		if playing && !st.active && durSec > 0 && r.W > 0 {
			spd := max(rate, 0.5)
			perPixel := durSec / float64(r.W*p.Scale()) / spd
			p.After(max(50*time.Millisecond, time.Duration(perPixel*float64(time.Second))))
		}
	})
	return s
}

func volumeIcon(v float64, muted bool) *ui.SVG {
	if muted || v <= 0.001 {
		return iconMute
	}
	if v < 0.45 {
		return iconVolumeLow
	}
	return iconVolume
}

func handleVolumeScroll(ev ui.InputEvent, cur float64, apply func(float64)) bool {
	if ev.Kind != ui.InputScroll {
		return false
	}
	v := cur - float64(ev.DY)/400
	if !ev.Precise {
		v = math.Round((cur-0.05*float64(cmp.Compare(ev.DY, 0)))*100) / 100
	}
	apply(min(1, max(0, v)))
	return true
}

func formatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	s := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

func formatSeconds(sec int) string {
	if sec <= 0 {
		return "--:--"
	}
	return formatDuration(time.Duration(sec) * time.Second)
}

func formatBytes(b int64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.2f GB", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.0f KB", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%d B", b)
	}
}
