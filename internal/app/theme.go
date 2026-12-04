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

// Palette 采用去边框分层表面层次与 Oklch 活力强调色：
// 深色以黑曜石多层灰拉开空间深度，浅色以微冷浅雾画布承托纯白阴影浮卡。
type Palette struct {
	Dark          bool
	Canvas        ui.Color // 主内容底色
	Sidebar       ui.Color // 侧边栏底色
	Card          ui.Color // 卡片底色
	CardHover     ui.Color // 卡片悬停色
	SurfaceRaised ui.Color // 分段轨道、键帽与柔和标签底色
	SegmentActive ui.Color // 弹簧分段滑块激活底色
	PlayerBar     ui.Color // 底部悬浮播放条底色
	Overlay       ui.Color // 弹窗遮罩
	Border        ui.Color // 极细发丝分割线
	Shadow        ui.Color // 浮卡柔和阴影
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
		accent := ui.Oklch(0.67, 0.2, 22)
		return Palette{
			Dark:          true,
			Canvas:        ui.Hex("#0F1014"),
			Sidebar:       ui.Hex("#15161B"),
			Card:          ui.Hex("#1B1C24"),
			CardHover:     ui.Hex("#242632"),
			SurfaceRaised: ui.Hex("#252734"),
			SegmentActive: ui.Hex("#343748"),
			PlayerBar:     ui.Hex("#14151B"),
			Overlay:       ui.RGBA(0, 0, 0, 0.64),
			Border:        ui.RGBA(255, 255, 255, 0.065),
			Shadow:        ui.RGBA(0, 0, 0, 0.42),
			Hover:         ui.RGBA(255, 255, 255, 0.075),
			Press:         ui.RGBA(255, 255, 255, 0.13),
			Text:          ui.Hex("#F5F5F8"),
			TextSecondary: ui.RGBA(235, 236, 245, 0.68),
			TextMuted:     ui.RGBA(225, 228, 240, 0.44),
			Accent:        accent,
			AccentSoft:    accent.Alpha(0.16),
			AccentHover:   ui.Oklch(0.72, 0.2, 22),
			BadgeBg:       ui.RGBA(255, 255, 255, 0.09),
			Danger:        ui.Hex("#FF5C6C"),
		}
	}
	accent := ui.Oklch(0.60, 0.21, 24)
	return Palette{
		Dark:          false,
		Canvas:        ui.Hex("#F4F5F8"),
		Sidebar:       ui.Hex("#ECEDF2"),
		Card:          ui.Hex("#FFFFFF"),
		CardHover:     ui.Hex("#F8F9FC"),
		SurfaceRaised: ui.Hex("#E7E9F0"),
		SegmentActive: ui.Hex("#FFFFFF"),
		PlayerBar:     ui.Hex("#FFFFFF"),
		Overlay:       ui.RGBA(15, 23, 42, 0.36),
		Border:        ui.RGBA(15, 23, 42, 0.07),
		Shadow:        ui.RGBA(15, 23, 42, 0.08),
		Hover:         ui.RGBA(15, 23, 42, 0.055),
		Press:         ui.RGBA(15, 23, 42, 0.095),
		Text:          ui.Hex("#18181F"),
		TextSecondary: ui.RGBA(42, 44, 54, 0.72),
		TextMuted:     ui.RGBA(42, 44, 54, 0.48),
		Accent:        accent,
		AccentSoft:    accent.Alpha(0.11),
		AccentHover:   ui.Oklch(0.64, 0.21, 24),
		BadgeBg:       ui.RGBA(15, 23, 42, 0.06),
		Danger:        ui.Hex("#D93F4C"),
	}
}

func buildUITheme(dark bool) *ui.Theme {
	var t *ui.Theme
	if dark {
		t = ui.DarkTheme()
		t.Background = ui.Hex("#0F1014")
		t.Surface = ui.Hex("#1F202A")
		t.SurfaceHover = ui.Hex("#282A37")
		t.SurfacePressed = ui.Hex("#313444")
		t.Border = ui.RGBA(255, 255, 255, 0.085)
		t.Accent = ui.Oklch(0.67, 0.2, 22)
		t.AccentHover = ui.Oklch(0.72, 0.2, 22)
		t.AccentPressed = ui.Oklch(0.59, 0.2, 22)
		t.AccentText = colorWhite
	} else {
		t = ui.LightTheme()
		t.Background = ui.Hex("#F4F5F8")
		t.Surface = ui.Hex("#FFFFFF")
		t.SurfaceHover = ui.Hex("#F1F2F6")
		t.SurfacePressed = ui.Hex("#E6E8EF")
		t.Border = ui.RGBA(15, 23, 42, 0.09)
		t.Accent = ui.Oklch(0.60, 0.21, 24)
		t.AccentHover = ui.Oklch(0.64, 0.21, 24)
		t.AccentPressed = ui.Oklch(0.54, 0.21, 24)
		t.AccentText = colorWhite
	}
	t.Radius = 9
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

// deskCardStyle 为桌面端浮卡统一施加去边框分层质感：
// 浅色下用纯白配柔和弥散阴影，深色下用分层灰面配极微高光发丝边。
func deskCardStyle(el ui.Element, pal Palette, radius float32) {
	el.Radius(radius).Background(pal.Card)
	if pal.Dark {
		el.Border(0.5, ui.RGBA(255, 255, 255, 0.06))
	} else {
		el.Border(0.5, ui.RGBA(15, 23, 42, 0.05)).Shadow(0, 2, 12, 0, ui.RGBA(15, 23, 42, 0.055))
	}
}

// deskSpringSegmented 桌面端弹簧滑动分段控件（Motion Primitives / Apple 分段胶囊质感）。
// glass=true 用于全屏深色播放页顶栏的毛玻璃分段切换；a11yLabels 可选覆盖各段无障碍标签。
func deskSpringSegmented(c *ui.Context, keyPrefix string, labels []string, activeIdx int, pal Palette, glass bool, onSelect func(int), a11yLabels ...string) ui.Element {
	n := len(labels)
	if n == 0 {
		return ui.Box(c)
	}
	if activeIdx < 0 {
		activeIdx = 0
	}
	if activeIdx >= n {
		activeIdx = n - 1
	}

	trackBg := pal.SurfaceRaised
	pillBg := pal.SegmentActive
	divBase := pal.TextMuted
	divAlpha := float32(0.24)
	if glass {
		trackBg = colorWhite.Alpha(0.11)
		pillBg = colorWhite.Alpha(0.24)
		divBase = colorWhite
		divAlpha = 0.16
	}

	track := ui.Row(c.Key(keyPrefix+"-track")).Height(34).Padding(3).Radius(10).Background(trackBg).AlignItems(ui.Center)
	at := track.AnimateTo("desk-seg-at", float32(activeIdx), segPillSpring)
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		innerW := r.W - 6
		if innerW <= 0 {
			return
		}
		segW := innerW / float32(n)
		for k := 1; k < n; k++ {
			dist := min(abs32(at-float32(k-1)), abs32(at-float32(k)))
			alpha := min(float32(1), max(float32(0), dist*1.6-0.25))
			if alpha > 0.02 {
				sx := r.X + 3 + float32(k)*segW
				p.Fill(ui.Rect{X: sx - 0.5, Y: r.Y + 9, W: 1, H: r.H - 18}, divBase.Alpha(divAlpha*alpha), 0.5)
			}
		}
		pillR := ui.Rect{X: r.X + 3 + at*segW, Y: r.Y + 3, W: segW, H: r.H - 6}
		if !glass && !pal.Dark {
			p.Shadow(pillR, 7.5, 0, 1, 3, 0, ui.RGBA(15, 23, 42, 0.10))
			p.Shadow(pillR, 7.5, 0, 2, 6, 0, ui.RGBA(15, 23, 42, 0.05))
		}
		p.Fill(pillR, pillBg, 7.5)
	})
	track.Children(func() {
		for i, lbl := range labels {
			active := i == activeIdx
			aria := lbl
			if i < len(a11yLabels) && a11yLabels[i] != "" {
				aria = a11yLabels[i]
			}
			seg := ui.ButtonBase(c.Key(fmt.Sprintf("%s-%d", keyPrefix, i))).
				Grow(1).Basis(0).FillHeight().Padding(0, 12).Radius(7.5).
				AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).Label(aria).Checked(active).Cursor(ui.CursorPointer)
			fg := pal.TextSecondary
			weight := 500
			if glass {
				fg = colorWhite.Alpha(0.72)
			}
			if active {
				if glass {
					fg = colorWhite
				} else {
					fg = pal.Text
				}
				weight = 700
			} else if seg.Hovered() {
				if glass {
					fg = colorWhite.Alpha(0.92)
				} else {
					fg = pal.Text
				}
			}
			seg.Children(func() {
				ui.Text(c, lbl).FontSize(12.5).FontWeight(weight).TextColor(fg).NoWrap()
			})
			if seg.Clicked() && onSelect != nil {
				onSelect(i)
			}
		}
	})
	return track
}

// deskSwitch 桌面端 macOS 风格弹簧拨动开关，带平滑圆点位移动画与无障碍状态标签。
func deskSwitch(c *ui.Context, checked bool, label string, pal Palette) bool {
	b := ui.ButtonBase(c).Size(42, 24).Radius(12).Shrink(0).
		FocusRing(false).Label(label).Tooltip(label).Checked(checked).Cursor(ui.CursorPointer)

	target := float32(0)
	trackCol := pal.Text.Alpha(0.18)
	if !pal.Dark {
		trackCol = ui.RGBA(15, 23, 42, 0.16)
	}
	if checked {
		target = 1
		trackCol = pal.Accent
		if b.Hovered() {
			trackCol = pal.AccentHover
		}
	} else if b.Hovered() {
		if pal.Dark {
			trackCol = pal.Text.Alpha(0.24)
		} else {
			trackCol = ui.RGBA(15, 23, 42, 0.22)
		}
	}
	pos := b.AnimateTo("sw-pos", target, segPillSpring)
	bg := b.AnimateColor("sw-bg", trackCol, ui.Animation{Duration: 150 * time.Millisecond})

	b.Draw(func(p *ui.Painter, r ui.Rect) {
		p.Fill(r, bg, r.H/2)
		const pad float32 = 2.5
		knobD := r.H - pad*2
		travel := r.W - pad*2 - knobD
		kx := r.X + pad + travel*pos
		ky := r.Y + pad
		knob := ui.Rect{X: kx, Y: ky, W: knobD, H: knobD}
		p.Shadow(knob, knobD/2, 0, 1, 3, 0, ui.RGBA(0, 0, 0, 0.22))
		p.Fill(knob, colorWhite, knobD/2)
	})
	return b.Clicked()
}

// deskChip 桌面端轻盈圆角胶囊标签（用于搜索历史、收藏夹筛选等）。
func deskChip(c *ui.Context, text string, active bool, pal Palette) ui.Element {
	bg := pal.SurfaceRaised
	fg := pal.TextSecondary
	weight := 500
	if active {
		bg = pal.Accent
		fg = colorWhite
		weight = 600
	}
	b := ui.ButtonBase(c).Height(30).Padding(0, 13).Radius(15).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(text).Checked(active).Cursor(ui.CursorPointer)
	if !active && b.Hovered() {
		bg = pal.Hover
		fg = pal.Text
	}
	scale := float32(1)
	if b.Pressed() {
		scale = 0.95
	}
	s := b.AnimateTo("desk-chip-press", scale, ui.Snappy)
	b.Background(b.AnimateColor("desk-chip-bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).Scale(s, s)
	b.Children(func() {
		ui.Text(c, text).FontSize(12.5).FontWeight(weight).TextColor(fg).NoWrap()
	})
	return b
}

// glassPill 用于全屏深色播放页的无边框毛玻璃胶囊按钮，与顶栏音质标和弹簧分段器视觉完全统一。
func glassPill(c *ui.Context, text, label string, on bool) bool {
	b := ui.ButtonBase(c).Padding(5, 11).Radius(999).AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	bg := colorWhite.Alpha(0.11)
	fg := colorWhite.Alpha(0.86)
	switch {
	case on:
		bg = colorWhite.Alpha(0.94)
		fg = colorInk
	case b.Hovered():
		bg = colorWhite.Alpha(0.20)
		fg = colorWhite
	}
	scale := float32(1)
	if b.Pressed() {
		scale = 0.94
	}
	sc := b.AnimateTo("gp-scale", scale, ui.Snappy)
	b.Background(b.AnimateColor("gp-bg", bg, ui.Animation{Duration: 120 * time.Millisecond})).Scale(sc, sc)
	b.Children(func() {
		ui.Text(c, text).FontSize(11.5).FontWeight(600).TextColor(fg).NoWrap()
	})
	return b.Clicked()
}

// deskHeroPlayButton 全屏播放页居中白色圆形主播放/暂停按钮，带弹簧形变与按压回弹。
func deskHeroPlayButton(c *ui.Context, playing bool) ui.Element {
	label := "播放"
	if playing {
		label = "暂停"
	}
	const box float32 = 52
	const iconSize float32 = 24
	b := ui.ButtonBase(c).Size(box, box).Radius(box/2).
		Background(colorWhite).TextColor(colorInk).
		Shadow(0, 8, 22, 0, ui.RGBA(0, 0, 0, 0.34)).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)

	scale := float32(1)
	if b.Pressed() {
		scale = 0.91
	} else if b.Hovered() {
		scale = 1.05
	}
	ps := b.AnimateTo("dhero-press", scale, ui.Snappy)
	b.Scale(ps, ps)

	to := float32(0)
	if playing {
		to = 1
	}
	v := b.AnimateTo("dhero-playing", to, ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.25}})
	b.Children(func() {
		ui.Box(c).Size(iconSize, iconSize).Children(func() {
			for _, it := range []struct {
				svg   *ui.SVG
				shown float32
			}{{iconPlay, 1 - v}, {iconPause, v}} {
				if it.shown <= 0.01 {
					continue
				}
				sc := 0.45 + 0.55*it.shown
				ui.Icon(c, it.svg).Absolute().Top(0).Left(0).Size(iconSize, iconSize).TextColor(colorInk).Scale(sc, sc).Opacity(min(it.shown, 1))
			}
		})
	})
	return b
}

// deskKeycap 渲染带立体层次的键盘键帽徽标（用于设置页快捷键速查卡）。
func deskKeycap(c *ui.Context, key string, pal Palette) {
	bg := pal.SurfaceRaised
	edge := pal.Border
	if !pal.Dark {
		bg = ui.Hex("#F3F4F8")
		edge = ui.RGBA(15, 23, 42, 0.14)
	}
	ui.Box(c).MinWidth(26).Height(24).Padding(0, 8).Radius(6).
		Background(bg).Border(1, edge).Shadow(0, 1, 0, 0, edge).
		AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Text(c, key).FontSize(11.5).FontWeight(700).TextColor(pal.Text).NoWrap()
	})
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
