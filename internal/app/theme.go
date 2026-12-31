package app

import (
	"cmp"
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	colorWhite = style.Hex("#ffffff")
	colorInk   = style.Hex("#0b0b0d")

	lightPal = paletteFor(false)
	darkPal  = paletteFor(true)

	// 深色模式实心强调底色（白字主按钮、激活标签、开关 ON 态）：
	// 满足白字对比度 >= 4.5:1（默认 4.98:1 / 悬停加深 5.90:1），与文本/图标用亮强调色分层。
	darkSolidAccent        = style.Oklch(0.57, 0.21, 22)
	darkSolidAccentHover   = style.Oklch(0.53, 0.21, 22)
	darkSolidAccentPressed = style.Oklch(0.49, 0.21, 22)

	// 包级 LightDark 语义色彩 token：共 29 对（远低于 MyGo 224 对上限），绘制期随窗口主题自动解析，0 响应式绑定。
	tokCanvas           = style.LightDark(lightPal.Canvas, darkPal.Canvas)
	tokSidebar          = style.LightDark(lightPal.Sidebar, darkPal.Sidebar)
	tokCard             = style.LightDark(lightPal.Card, darkPal.Card)
	tokCardHover        = style.LightDark(lightPal.CardHover, darkPal.CardHover)
	tokSurfaceRaised    = style.LightDark(lightPal.SurfaceRaised, darkPal.SurfaceRaised)
	tokSegmentActive    = style.LightDark(lightPal.SegmentActive, darkPal.SegmentActive)
	tokPlayerBar        = style.LightDark(lightPal.PlayerBar, darkPal.PlayerBar)
	tokOverlay          = style.LightDark(lightPal.Overlay, darkPal.Overlay)
	tokBorder           = style.LightDark(lightPal.Border, darkPal.Border)
	tokShadow           = style.LightDark(lightPal.Shadow, darkPal.Shadow)
	tokHover            = style.LightDark(lightPal.Hover, darkPal.Hover)
	tokPress            = style.LightDark(lightPal.Press, darkPal.Press)
	tokText             = style.LightDark(lightPal.Text, darkPal.Text)
	tokTextSecondary    = style.LightDark(lightPal.TextSecondary, darkPal.TextSecondary)
	tokTextMuted        = style.LightDark(lightPal.TextMuted, darkPal.TextMuted)
	tokAccent           = style.LightDark(lightPal.Accent, darkPal.Accent)
	tokAccentSoft       = style.LightDark(lightPal.AccentSoft, darkPal.AccentSoft)
	tokAccentHover      = style.LightDark(lightPal.AccentHover, darkPal.AccentHover)
	tokBadgeBg          = style.LightDark(lightPal.BadgeBg, darkPal.BadgeBg)
	tokDanger           = style.LightDark(lightPal.Danger, darkPal.Danger)
	tokCardBorder       = style.LightDark(style.RGBA(15, 23, 42, 0.05), style.RGBA(255, 255, 255, 0.06))
	tokCardShadow       = style.LightDark(style.RGBA(15, 23, 42, 0.055), style.Transparent)
	tokDrawerScrim      = style.LightDark(style.RGBA(0, 0, 0, 0.22), style.RGBA(0, 0, 0, 0.44))
	tokTextSecHoverBg   = style.LightDark(lightPal.TextSecondary.Alpha(0.10), darkPal.TextSecondary.Alpha(0.10))
	tokTextSecPressBg   = style.LightDark(lightPal.TextSecondary.Alpha(0.16), darkPal.TextSecondary.Alpha(0.16))
	tokTextMutedHoverBg = style.LightDark(lightPal.TextMuted.Alpha(0.10), darkPal.TextMuted.Alpha(0.10))
	tokTextMutedPressBg = style.LightDark(lightPal.TextMuted.Alpha(0.16), darkPal.TextMuted.Alpha(0.16))
	tokAccentHoverBg    = style.LightDark(lightPal.Accent.Alpha(0.10), darkPal.Accent.Alpha(0.10))
	tokAccentPressBg    = style.LightDark(lightPal.Accent.Alpha(0.16), darkPal.Accent.Alpha(0.16))
	tokAccentDim        = style.LightDark(lightPal.Accent.Alpha(0.55), darkPal.Accent.Alpha(0.55))
	tokMultiPBorder     = style.LightDark(lightPal.Text.Alpha(0.48), darkPal.Text.Alpha(0.42))
	tokMultiPText       = style.LightDark(lightPal.Text.Alpha(0.72), darkPal.Text.Alpha(0.72))

	// 包级复用静态样式包（跨列表行、卡片、弹窗共享，主题切换零绑定重算）
	deskCard14 = style.Of(
		style.Radius(14),
		style.Background(tokCard),
		style.BorderWidth(0.5),
		style.BorderColor(tokCardBorder),
		style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 12, Spread: 0, Color: tokCardShadow}),
	)
	deskCard16 = style.Of(
		style.Radius(16),
		style.Background(tokCard),
		style.BorderWidth(0.5),
		style.BorderColor(tokCardBorder),
		style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 12, Spread: 0, Color: tokCardShadow}),
	)
	deskCard16Dark = style.Of(
		style.Radius(16),
		style.Background(darkPal.Card),
		style.BorderWidth(0.5),
		style.BorderColor(style.RGBA(255, 255, 255, 0.06)),
	)
	deskCard18 = style.Of(
		style.Radius(18),
		style.Background(tokCard),
		style.BorderWidth(0.5),
		style.BorderColor(tokCardBorder),
		style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 12, Spread: 0, Color: tokCardShadow}),
	)
	pageHeadingStyle    = style.Of(style.FontSize(26), style.FontWeight(800), style.LetterSpacing(-0.3), style.TextColor(tokText))
	pageSubheadingStyle = style.Of(style.FontSize(13), style.TextColor(tokTextMuted))

	trackRowBaseStyle = style.Of(
		style.Width(style.Fill),
		style.Padding(8, 12),
		style.Radius(10),
		style.Align(style.Center),
		style.Gap(12),
		style.Cursor(style.CursorPointer),
	)
	trackRowActiveStyle = style.Background(tokAccentSoft)
	trackRowIdleStyle   = style.Of(style.Background(style.Transparent), style.Hover(style.Background(tokHover)))
	trackCoverBoxStyle  = style.Of(
		style.Width(46),
		style.Height(34),
		style.Radius(6),
		style.Overflow(style.Clip),
		style.Background(tokSurfaceRaised),
	)
	trackSubStyle = style.Of(style.FontSize(12), style.TextColor(tokTextMuted), style.SingleLine(true))
	trackDurStyle = style.Of(
		style.FontSize(12),
		style.FontFeatures("tnum"),
		style.TextColor(tokTextMuted),
		style.Width(66),
		style.NoWrap(true),
		style.TextAlign(style.End),
	)
	trackMultiPStyle = style.Of(
		style.Padding(3, 8, 3, 8),
		style.Radius(6),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
		style.Background(style.Transparent),
		style.BorderColor(tokMultiPBorder),
		style.TextColor(tokMultiPText),
		style.Hover(style.BorderColor(tokMultiPText), style.TextColor(tokText)),
	)
	trackCardActiveBorderStyle = style.Of(
		style.BorderWidth(1.5),
		style.BorderColor(tokAccent),
		style.Hover(style.Background(tokCardHover)),
	)
	trackCardIdleBorderStyle = style.Hover(style.Background(tokCardHover))

	queueRowBaseStyle = style.Of(
		style.Width(style.Fill),
		style.Height(50),
		style.Padding(7, 8),
		style.Radius(9),
		style.Align(style.Center),
		style.Gap(10),
		style.Cursor(style.CursorPointer),
	)
	queueCoverBoxStyle = style.Of(
		style.Width(36),
		style.Height(36),
		style.Radius(7),
		style.Overflow(style.Clip),
		style.NoShrink(true),
		style.Background(tokSurfaceRaised),
	)
)

// Palette 采用去边框分层表面层次与 Oklch 活力强调色：
// 深色以黑曜石多层灰拉开空间深度，浅色以微冷浅雾画布承托纯白阴影浮卡。
type Palette struct {
	Dark          bool
	Canvas        style.Color // 主内容底色
	Sidebar       style.Color // 侧边栏底色
	Card          style.Color // 卡片底色
	CardHover     style.Color // 卡片悬停色
	SurfaceRaised style.Color // 分段轨道、键帽与柔和标签底色
	SegmentActive style.Color // 弹簧分段滑块激活底色
	PlayerBar     style.Color // 底部悬浮播放条底色
	Overlay       style.Color // 弹窗遮罩
	Border        style.Color // 极细发丝分割线
	Shadow        style.Color // 浮卡柔和阴影
	Hover         style.Color // 图标按钮悬停圆底
	Press         style.Color // 按下态
	Text          style.Color // 主文字
	TextSecondary style.Color // 次级文字
	TextMuted     style.Color // 弱化文字
	Accent        style.Color // 强调色
	AccentSoft    style.Color // 强调色浅底
	AccentHover   style.Color // 强调色悬停
	BadgeBg       style.Color // 徽标底色
	Danger        style.Color // 警示色
}

func paletteFor(dark bool) Palette {
	if dark {
		accent := style.Oklch(0.71, 0.18, 22)
		return Palette{
			Dark:          true,
			Canvas:        style.Hex("#0F1014"),
			Sidebar:       style.Hex("#15161B"),
			Card:          style.Hex("#1B1C24"),
			CardHover:     style.Hex("#242632"),
			SurfaceRaised: style.Hex("#252734"),
			SegmentActive: style.Hex("#343748"),
			PlayerBar:     style.Hex("#14151B"),
			Overlay:       style.RGBA(0, 0, 0, 0.64),
			Border:        style.RGBA(255, 255, 255, 0.065),
			Shadow:        style.RGBA(0, 0, 0, 0.42),
			Hover:         style.RGBA(255, 255, 255, 0.075),
			Press:         style.RGBA(255, 255, 255, 0.13),
			Text:          style.Hex("#F5F5F8"),
			TextSecondary: style.RGBA(235, 236, 245, 0.74),
			TextMuted:     style.RGBA(225, 228, 240, 0.56),
			Accent:        accent,
			AccentSoft:    accent.Alpha(0.16),
			AccentHover:   style.Oklch(0.75, 0.17, 22),
			BadgeBg:       style.RGBA(255, 255, 255, 0.09),
			Danger:        style.Hex("#FF5C6C"),
		}
	}
	accent := style.Oklch(0.53, 0.20, 24)
	return Palette{
		Dark:          false,
		Canvas:        style.Hex("#F4F5F8"),
		Sidebar:       style.Hex("#ECEDF2"),
		Card:          style.Hex("#FFFFFF"),
		CardHover:     style.Hex("#F8F9FC"),
		SurfaceRaised: style.Hex("#E7E9F0"),
		SegmentActive: style.Hex("#FFFFFF"),
		PlayerBar:     style.Hex("#FFFFFF"),
		Overlay:       style.RGBA(15, 23, 42, 0.36),
		Border:        style.RGBA(15, 23, 42, 0.07),
		Shadow:        style.RGBA(15, 23, 42, 0.08),
		Hover:         style.RGBA(15, 23, 42, 0.055),
		Press:         style.RGBA(15, 23, 42, 0.095),
		Text:          style.Hex("#18181F"),
		TextSecondary: style.RGBA(42, 44, 54, 0.78),
		TextMuted:     style.RGBA(42, 44, 54, 0.68),
		Accent:        accent,
		AccentSoft:    accent.Alpha(0.11),
		AccentHover:   style.Oklch(0.49, 0.20, 24),
		BadgeBg:       style.RGBA(15, 23, 42, 0.06),
		Danger:        style.Hex("#C82333"),
	}
}

func buildUITheme(dark bool) *ui.Theme {
	pal := paletteFor(dark)
	var t *ui.Theme
	if dark {
		t = ui.DarkTheme()
		t.Background = pal.Canvas
		t.Surface = style.Hex("#1F202A")
		t.SurfaceHover = style.Hex("#282A37")
		t.SurfacePressed = style.Hex("#313444")
		t.Border = style.RGBA(255, 255, 255, 0.085)
		t.Text = pal.Text
		t.TextMuted = pal.TextMuted
		t.Accent = darkSolidAccent
		t.AccentHover = darkSolidAccentHover
		t.AccentPressed = darkSolidAccentPressed
		t.AccentText = colorWhite
		t.Danger = pal.Danger
		t.Selection = pal.Accent.Alpha(0.32)
		t.Focus = pal.Accent.Alpha(0.60)
	} else {
		t = ui.LightTheme()
		t.Background = pal.Canvas
		t.Surface = pal.Card
		t.SurfaceHover = style.Hex("#F1F2F6")
		t.SurfacePressed = style.Hex("#E6E8EF")
		t.Border = style.RGBA(15, 23, 42, 0.09)
		t.Text = pal.Text
		t.TextMuted = pal.TextMuted
		t.Accent = pal.Accent
		t.AccentHover = pal.AccentHover
		t.AccentPressed = style.Oklch(0.44, 0.20, 24)
		t.AccentText = colorWhite
		t.Danger = pal.Danger
		t.Selection = pal.Accent.Alpha(0.24)
		t.Focus = pal.Accent.Alpha(0.55)
	}
	t.MenuHighlight = t.SurfaceHover
	t.MenuHighlightText = t.Text
	t.Radius = 9
	return t
}

var (
	npDarkScrollbarStyle = ui.ScrollbarStyle{
		Thumb:  colorWhite.Alpha(0.24),
		Hover:  colorWhite.Alpha(0.42),
		Active: colorWhite.Alpha(0.56),
	}

	npDarkUITheme    = buildNPDarkTheme()
	lightSwitchTheme = buildSwitchTheme(false)
	darkSwitchTheme  = buildSwitchTheme(true)
)

func buildNPDarkTheme() *ui.Theme {
	t := buildUITheme(true)
	t.ScrollbarStyle = npDarkScrollbarStyle
	return t
}

// npDarkTheme 返回深色沉浸播放页与评论面板共用的局部主题（含浅色半透明滚动条与嵌套弹层深色配色）。
func npDarkTheme() *ui.Theme {
	return npDarkUITheme
}

// buildSwitchTheme 为原生 ui.Switch 提供满足 WCAG >= 3:1 非文本对比度的关闭态轨道 Border 令牌：
// ui.Switch 内部用 Border.Mix(Text, 0.15) 绘制关闭态轨道，局部覆写 Border 为 #9EA2AE（浅色，
// 混合后对白卡/白钮约 3.31:1）与 #60626E（深色，混合后对暗卡约 3.89:1、对白钮约 4.39:1）。
func buildSwitchTheme(dark bool) *ui.Theme {
	t := buildUITheme(dark)
	if dark {
		t.Border = style.Hex("#60626E")
	} else {
		t.Border = style.Hex("#9EA2AE")
	}
	return t
}

// appSwitch 封装原生 ui.Switch，保留 RoleSwitch 无障碍语义、Space 键切换与 OnChange 用户编辑回调，
// 并通过局部 ui.Themed 保障浅/深色卡片上关闭态轨道的 WCAG >= 3:1 对比度。
func (a *App) appSwitch(on *ui.Signal[bool], label string, onChange func()) ui.Element {
	var sw ui.Element
	ui.Themed(func() *ui.Theme {
		if a.darkMode.Get() {
			return darkSwitchTheme
		}
		return lightSwitchTheme
	}).Style(style.Background(style.Transparent), style.NoShrink(true)).Children(func() {
		sw = ui.Switch(on, "").Label(label).Tooltip(label).Style(style.Cursor(style.CursorPointer))
		if onChange != nil {
			sw.OnChange(onChange)
		}
	})
	return sw
}

// roundButton 复刻 MySpotify 的无边框圆形图标按钮：悬停时浮现柔和圆形底色，按下时轻弹缩放。
func roundButton(size float32, color style.Color, label string) ui.Element {
	box := size + 16
	return ui.ButtonBase().Style(style.Width(box), style.Height(box),
		style.Radius(box/2),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(style.Transparent),
		style.TextColor(color),
		style.Hover(style.Background(color.Alpha(0.10))),
		style.Pressed(style.Background(color.Alpha(0.16)), style.Scale(0.90)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
}

func iconButton(icon *ui.SVG, size float32, color style.Color, label string) ui.Element {
	b := roundButton(size, color, label)
	b.Children(func() { ui.Icon(icon).Style(style.Width(size), style.Height(size)) })
	return b
}

// iconButtonToken 创建基于 LightDark 静态色彩 token 的圆形图标按钮，主题切换零响应式绑定。
func iconButtonToken(icon *ui.SVG, size float32, fg, hoverBg, pressBg style.Color, label string) ui.Element {
	box := size + 16
	b := ui.ButtonBase().Style(
		style.Width(box),
		style.Height(box),
		style.Radius(box/2),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(style.Transparent),
		style.TextColor(fg),
		style.Hover(style.Background(hoverBg)),
		style.Pressed(style.Background(pressBg), style.Scale(0.90)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() { ui.Icon(icon).Style(style.Width(size), style.Height(size)) })
	return b
}

func iconButtonMuted(icon *ui.SVG, size float32, label string) ui.Element {
	return iconButtonToken(icon, size, tokTextMuted, tokTextMutedHoverBg, tokTextMutedPressBg, label)
}

func iconButtonSecondary(icon *ui.SVG, size float32, label string) ui.Element {
	return iconButtonToken(icon, size, tokTextSecondary, tokTextSecHoverBg, tokTextSecPressBg, label)
}

func iconButtonAccent(icon *ui.SVG, size float32, label string) ui.Element {
	return iconButtonToken(icon, size, tokAccent, tokAccentHoverBg, tokAccentPressBg, label)
}

// loadingNotice 渲染官方 plugins/loading 动效指示器与提示文案（自动尊重 ReduceMotion 且无布局重算）。
func loadingNotice(msg string, textColor, accent style.Color) {
	ui.Row().Style(style.Align(style.Center), style.Gap(10)).Children(func() {
		loading.Arc(loading.Options{Size: 16, Color: accent})
		ui.Text(msg).Style(style.FontSize(13.5), style.TextColor(textColor))
	})
}

// iconButtonDyn 创建响应式图标按钮，图标、颜色与无障碍标签自动随信号更新。
func iconButtonDyn(icon func() *ui.SVG, size float32, color func() style.Color, label func() string) ui.Element {
	box := size + 16
	b := ui.ButtonBase().Style(style.Width(box), style.Height(box),
		style.Radius(box/2),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(style.Transparent),
		style.Dynamic(func() style.Attr {
			c := color()
			return style.Of(
				style.TextColor(c),
				style.Hover(style.Background(c.Alpha(0.10))),
				style.Pressed(style.Background(c.Alpha(0.16)), style.Scale(0.90)),
			)
		}),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() { ui.Icon(icon).Style(style.Width(size), style.Height(size)) })
	return b
}

// playButton 复刻 MySpotify 的播放/暂停图标按钮，切换时带弹簧缩放形变动画。
func playButton(playing func() bool, size float32, color func() style.Color) ui.Element {
	label := func() string {
		if playing() {
			return "暂停"
		}
		return "播放"
	}
	box := size + 16
	b := ui.ButtonBase().Style(style.Width(box), style.Height(box),
		style.Radius(box/2),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Background(style.Transparent),
		style.Dynamic(func() style.Attr {
			c := color()
			return style.Of(
				style.TextColor(c),
				style.Hover(style.Background(c.Alpha(0.10))),
				style.Pressed(style.Background(c.Alpha(0.16)), style.Scale(0.90)),
			)
		}),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Icon(func() *ui.SVG {
			if playing() {
				return iconPause
			}
			return iconPlay
		}).ContentTransition(ui.ContentTransition{}).Style(style.Width(size), style.Height(size))
	})
	return b
}

// opaqueColor 剥离基础色（含 LightDark 双态 token）自身携带的透明度，
// 避免后续调用 Color.Alpha 发生乘法衰减导致文字或边框低于 WCAG 对比度。
func opaqueColor(c style.Color) style.Color {
	if l, d, ok := c.Pair(); ok {
		if l.A > 0 {
			l.A = 255
		}
		if d.A > 0 {
			d.A = 255
		}
		return style.LightDark(l, d)
	}
	if c.A > 0 && !c.Themed() {
		c.A = 255
	}
	return c
}

// pillBadge 复刻 MySpotify 的紧凑胶囊徽标按钮（MV、倍速、桌面歌词等开关）。
func pillBadge(text, label string, on bool, color, ink style.Color, onClick func()) ui.Element {
	base := opaqueColor(color)
	b := ui.ButtonBase().Style(
		style.Padding(3, 8, 3, 8),
		style.Radius(6),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.BorderWidth(1),
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 120 * time.Millisecond}, Colors: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	if on {
		b.Style(
			style.BorderColor(base.Alpha(0.95)),
			style.Background(base.Alpha(0.95)),
			style.TextColor(ink),
		)
	} else {
		b.Style(
			style.BorderColor(base.Alpha(0.52)),
			style.Background(style.Transparent),
			style.TextColor(base.Alpha(0.75)),
			style.Hover(style.BorderColor(base.Alpha(0.80)), style.TextColor(base)),
		)
	}
	b.Children(func() {
		ui.Text(text).Style(
			style.FontSize(11),
			style.FontWeight(700),
			style.FontFeatures("tnum"),
			style.LetterSpacing(0.3),
			style.NoWrap(true),
		)
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b
}

// scrubber 复刻 MySpotify 自绘进度条：平时 4px 细线，悬停丝滑加粗至 6px 并浮现带阴影圆点。
func scrubber(
	getPos, getDur func() time.Duration,
	getRate func() float64,
	getPlaying func() bool,
	getTrack, getFill func() style.Color,
	height float32,
	onSeek func(time.Duration),
) ui.Element {
	valSig := ui.NewSignal(0.0)
	held := ui.NewSignal(false)
	hovered := ui.NewSignal(false)

	thick := ui.AnimateTo(func() float32 {
		if hovered.Get() || held.Get() {
			return 6
		}
		return 4
	}, ui.Snappy)
	knob := ui.AnimateTo(func() float32 {
		if hovered.Get() || held.Get() {
			return 1
		}
		return 0
	}, ui.Snappy)

	seekTo := func(sec float64) {
		durSec := getDur().Seconds()
		if onSeek != nil && durSec > 0 {
			onSeek(time.Duration(min(sec, max(0, durSec-0.5)) * float64(time.Second)))
		}
	}

	sl := ui.SliderBase(valSig, 0.0, func() float64 {
		return max(getDur().Seconds(), 1)
	}).Style(
		style.Height(height),
		style.Cursor(style.CursorPointer),
	).FocusRing(false).Label("播放进度")

	sl.OnHover(func(in bool) { hovered.Set(in) })
	sl.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				held.Set(true)
			}
		case ui.PointerRelease:
			if held.Peek() {
				held.Set(false)
				seekTo(valSig.Peek())
			}
		case ui.PointerCancel:
			held.Set(false)
		}
	})
	sl.OnChange(func() {
		if !held.Peek() {
			seekTo(valSig.Peek())
		}
	})

	ui.Watch(func() float64 {
		if held.Get() {
			return -1
		}
		return getPos().Seconds()
	}, func(sec, _ float64) {
		if sec >= 0 {
			valSig.Set(sec)
		}
	})

	// 记录最新样式快照供 Draw 无追踪读取
	var curDurSec float64
	var curTrack, curFill style.Color
	var curPlaying bool
	var curRate float64

	ui.Effect(func() {
		_ = valSig.Get()
		_ = held.Get()
		curDurSec = getDur().Seconds()
		curPlaying = getPlaying()
		curRate = getRate()
		curTrack = getTrack()
		curFill = getFill()
		_ = thick.Get()
		_ = knob.Get()
		sl.Repaint()
	})

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		at := valSig.Peek()
		frac := float32(0)
		if curDurSec > 0 {
			frac = float32(min(1, max(0, at/curDurSec)))
		}
		th := thick.Peek()
		kn := knob.Peek()
		y := r.Y + (r.H-th)/2
		head := r.X + r.W*frac
		p.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: th}, curTrack, th/2)
		if head > r.X {
			p.Fill(ui.Rect{X: r.X, Y: y, W: max(th, head-r.X), H: th}, curFill, th/2)
		}
		if kn > 0.01 {
			k := 12 * kn
			p.Shadow(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, k/2, 0, 1, 3, 0, style.RGBA(0, 0, 0, 0.32))
			p.Fill(ui.Rect{X: head - k/2, Y: r.Y + (r.H-k)/2, W: k, H: k}, curFill, k/2)
		}
		if curPlaying && !held.Peek() && curDurSec > 0 && r.W > 0 {
			spd := max(curRate, 0.5)
			perPixel := curDurSec / float64(r.W*p.Scale()) / spd
			p.RepaintAfter(max(50*time.Millisecond, time.Duration(perPixel*float64(time.Second))))
		}
	})
	return sl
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

func handleVolumeScroll(ev ui.ScrollEvent, cur float64, apply func(float64)) bool {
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

// deskSpringSegmented 桌面端弹簧滑动分段控件（基于原生 ui.SegmentedBase，提供 RoleRadioGroup/RoleRadio、
// 方向键与 Home/End 漫游焦点、OnChange 用户事件，同时保留弹簧滑块胶囊与深色毛玻璃质感）。
// glass=true 用于全屏深色播放页顶栏的毛玻璃分段切换；a11yLabels 可选覆盖各段无障碍标签。
func deskSpringSegmented(
	keyPrefix string,
	labels []string,
	activeIdx func() int,
	getPal func() Palette,
	glass bool,
	onSelect func(int),
	a11yLabels ...string,
) ui.Element {
	n := len(labels)
	if n == 0 {
		return ui.Box()
	}
	clampIdx := func() int {
		idx := activeIdx()
		if idx < 0 {
			return 0
		}
		if idx >= n {
			return n - 1
		}
		return idx
	}

	selectedSig := ui.NewSignal(0)
	ui.Watch(clampIdx, func(idx, _ int) {
		if selectedSig.Peek() != idx {
			selectedSig.Set(idx)
		}
	})

	at := ui.AnimateTo(func() float32 { return float32(selectedSig.Get()) }, segPillSpring)

	var curPal Palette
	seg := ui.SegmentedBase(selectedSig)
	// 使用等列宽 Grid（repeat(n, 1fr)）代替 Flex Row，保证自适应宽度下各分段也严格等宽，
	// 避免字数不等时按钮实际边界与按 innerW/n 绘制的选中胶囊及分隔线错位。
	track := seg.Group.Key(keyPrefix+"-track").Style(
		style.Columns(style.Repeat(n, style.Fr(1))),
		style.Height(34),
		style.Padding(3),
		style.Radius(10),
		style.Align(style.Center),
		style.Background(func() style.Color {
			if glass {
				return colorWhite.Alpha(0.11)
			}
			return getPal().SurfaceRaised
		}),
	)
	if onSelect != nil {
		track.OnChange(func() {
			onSelect(selectedSig.Peek())
		})
	}

	ui.Effect(func() {
		curPal = getPal()
		_ = at.Get()
		track.Repaint()
	})

	track.Draw(func(p *ui.Painter, r ui.Rect) {
		innerW := r.W - 6
		if innerW <= 0 {
			return
		}
		pal := curPal
		pillBg := pal.SegmentActive
		divBase := pal.TextMuted
		divAlpha := float32(0.24)
		if glass {
			pillBg = colorWhite.Alpha(0.24)
			divBase = colorWhite
			divAlpha = 0.16
		}
		pos := at.Peek()
		segW := innerW / float32(n)
		for k := 1; k < n; k++ {
			dist := min(abs32(pos-float32(k-1)), abs32(pos-float32(k)))
			alpha := min(float32(1), max(float32(0), dist*1.6-0.25))
			if alpha > 0.02 {
				sx := r.X + 3 + float32(k)*segW
				p.Fill(ui.Rect{X: sx - 0.5, Y: r.Y + 9, W: 1, H: r.H - 18}, divBase.Alpha(divAlpha*alpha), 0.5)
			}
		}
		pillR := ui.Rect{X: r.X + 3 + pos*segW, Y: r.Y + 3, W: segW, H: r.H - 6}
		if !glass && !pal.Dark {
			p.Shadow(pillR, 7.5, 0, 1, 3, 0, style.RGBA(15, 23, 42, 0.10))
			p.Shadow(pillR, 7.5, 0, 2, 6, 0, style.RGBA(15, 23, 42, 0.05))
		}
		p.Fill(pillR, pillBg, 7.5)
	})

	var segStyle style.Attr
	if glass {
		segStyle = style.Of(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Padding(0, 12),
			style.Radius(7.5),
			style.Justify(style.Center),
			style.Cursor(style.CursorPointer),
			style.TextColor(colorWhite.Alpha(0.72)),
			style.FontWeight(500),
			style.Hover(style.TextColor(colorWhite.Alpha(0.92))),
			style.Checked(style.TextColor(colorWhite), style.FontWeight(700)),
		)
	} else {
		segStyle = style.Of(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Padding(0, 12),
			style.Radius(7.5),
			style.Justify(style.Center),
			style.Cursor(style.CursorPointer),
			style.TextColor(tokTextSecondary),
			style.FontWeight(500),
			style.Hover(style.TextColor(tokText)),
			style.Checked(style.TextColor(tokText), style.FontWeight(700)),
		)
	}

	track.Children(func() {
		for i, lbl := range labels {
			idx := i
			aria := lbl
			if i < len(a11yLabels) && a11yLabels[i] != "" {
				aria = a11yLabels[i]
			}
			item := seg.Segment().Key(fmt.Sprintf("%s-%d", keyPrefix, idx)).
				Style(segStyle).FocusRing(false).Label(aria)
			item.Children(func() {
				ui.Text(lbl).Style(style.FontSize(12.5), style.NoWrap(true))
			})
		}
	})
	return track
}

// deskChip 桌面端轻盈圆角胶囊标签（用于搜索历史、收藏夹筛选等）。
func deskChip(text string, active bool, pal Palette) ui.Element {
	b := ui.ButtonBase().Style(
		style.Height(30),
		style.Padding(0, 13),
		style.Radius(15),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.95)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(text).Checked(active)
	if active {
		bg := pal.Accent
		hoverBg := pal.AccentHover
		if pal.Dark {
			bg = darkSolidAccent
			hoverBg = darkSolidAccentHover
		}
		b.Style(
			style.Background(bg),
			style.TextColor(colorWhite),
			style.FontWeight(600),
			style.Hover(style.Background(hoverBg)),
		)
	} else {
		b.Style(
			style.Background(pal.SurfaceRaised),
			style.TextColor(pal.TextSecondary),
			style.FontWeight(500),
			style.Hover(style.Background(pal.Hover), style.TextColor(pal.Text)),
		)
	}
	b.Children(func() {
		ui.Text(text).Style(style.FontSize(12.5), style.NoWrap(true))
	})
	return b
}

// glassPill 用于全屏深色播放页的无边框毛玻璃胶囊按钮，与顶栏音质标和弹簧分段器视觉完全统一。
func glassPill(text, label string, on bool, onClick func()) ui.Element {
	b := ui.ButtonBase().Style(
		style.Padding(5, 11),
		style.Radius(999),
		style.HitSlop(4),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.94)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	if on {
		b.Style(style.Background(colorWhite.Alpha(0.94)), style.TextColor(colorInk))
	} else {
		b.Style(
			style.Background(colorWhite.Alpha(0.11)),
			style.TextColor(colorWhite.Alpha(0.86)),
			style.Hover(style.Background(colorWhite.Alpha(0.20)), style.TextColor(colorWhite)),
		)
	}
	b.Children(func() {
		ui.Text(text).Style(style.FontSize(11.5), style.FontWeight(600), style.FontFeatures("tnum"), style.NoWrap(true))
	})
	if onClick != nil {
		b.OnClick(onClick)
	}
	return b
}

// deskHeroPlayButton 全屏播放页居中白色圆形主播放/暂停按钮，带弹簧形变与按压回弹。
func deskHeroPlayButton(playing func() bool) ui.Element {
	label := func() string {
		if playing() {
			return "暂停"
		}
		return "播放"
	}
	const box float32 = 52
	const iconSize float32 = 24
	b := ui.ButtonBase().Style(style.Width(box), style.Height(box), 
		style.Radius(box/2),
		style.Background(colorWhite),
		style.TextColor(colorInk),
		style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 22, Spread: 0, Color: style.RGBA(0, 0, 0, 0.34)}),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Scale(1.05)),
		style.Pressed(style.Scale(0.91)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
	).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Icon(func() *ui.SVG {
			if playing() {
				return iconPause
			}
			return iconPlay
		}).ContentTransition(ui.ContentTransition{}).Style(style.Width(iconSize), style.Height(iconSize), style.TextColor(colorInk))
	})
	return b
}

// deskKeycap 渲染带立体层次的键盘键帽徽标（用于设置页快捷键速查卡）。
func deskKeycap(key string, pal Palette) {
	bg := pal.SurfaceRaised
	edge := pal.Border
	if !pal.Dark {
		bg = style.Hex("#F3F4F8")
		edge = style.RGBA(15, 23, 42, 0.14)
	}
	ui.Box().Style(
		style.MinWidth(26),
		style.Height(24),
		style.Padding(0, 8),
		style.Radius(6),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(edge),
		style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: edge}),
		style.Align(style.Center),
		style.Justify(style.Center),
	).Children(func() {
		ui.Text(key).Style(
			style.FontSize(11.5),
			style.FontWeight(700),
			style.TextColor(pal.Text),
			style.NoWrap(true),
			style.TextBoxTrim(style.TrimBoth),
			style.TextBoxEdge(style.EdgeCap, style.EdgeAlphabetic),
		)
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
