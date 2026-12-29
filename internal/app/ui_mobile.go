package app

import (
	"fmt"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
	"mybilibili/internal/room"
)

var iconShare = strokeIcon(`<path d="M4 12v8a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2v-8"/><polyline points="16 6 12 2 8 6"/><line x1="12" x2="12" y1="2" y2="15"/>`)

// mobilePalette 定义移动端专用的分层中性表面色板，彻底去边框化、以明度层次和柔和阴影区分层级。
type mobilePalette struct {
	Dark           bool
	Canvas         style.Color // 页面底色
	Surface        style.Color // 分组卡片与媒体卡片底色
	SurfaceRaised  style.Color // 胶囊输入框、筛选芯片、分段槽与圆形按钮底色
	SegmentActive  style.Color // 分段控件选中滑块底色
	NavBg          style.Color // 底部导航栏底色
	MiniBg         style.Color // 悬浮迷你播放条底色
	SheetBg        style.Color // 底部抽屉底色
	Hairline       style.Color // 极淡发丝分割线
	Text           style.Color // 主文字
	TextSub        style.Color // 次级文字
	TextMuted      style.Color // 弱化提示文字
	Accent         style.Color // 品牌强调色（深色图标/文字高亮，浅色同实心按钮色）
	AccentSolid    style.Color // 实心强调按钮底色（搭配纯白文字满足 WCAG >= 4.5:1）
	AccentSoft     style.Color // 强调色柔和浅底
	ChipActiveBg   style.Color // 高对比度选中筛选胶囊底色
	ChipActiveText style.Color // 高对比度选中筛选胶囊文字色
	Danger         style.Color // 警示文字与图标色
	DangerSolid    style.Color // 实心警示按钮底色（搭配纯白文字满足 WCAG >= 4.5:1）
	Overlay        style.Color // 抽屉背板遮罩
}

type mobileTrackSheetContext struct {
	Track           bilibili.Track
	LocalPlaylistID string
	IsDetailPage    bool
	OnPlay          func()
}

type mobileConfirmContext struct {
	Title        string
	Message      string
	ConfirmLabel string
	Destructive  bool
	OnConfirm    func()
}

func mobilePaletteFor(dark bool) mobilePalette {
	if dark {
		accent := style.Hex("#F25568")
		return mobilePalette{
			Dark:           true,
			Canvas:         style.Hex("#0E0E12"),
			Surface:        style.Hex("#18181F"),
			SurfaceRaised:  style.Hex("#22222C"),
			SegmentActive:  style.Hex("#30303D"),
			NavBg:          style.Hex("#111116"),
			MiniBg:         style.Hex("#22222C"),
			SheetBg:        style.Hex("#1A1A22"),
			Hairline:       style.RGBA(255, 255, 255, 0.06),
			Text:           style.Hex("#F5F5F7"),
			TextSub:        style.Hex("#A4A4B2"),
			TextMuted:      style.Hex("#888898"),
			Accent:         accent,
			AccentSolid:    style.Hex("#D93650"),
			AccentSoft:     accent.Alpha(0.15),
			ChipActiveBg:   style.Hex("#F5F5F7"),
			ChipActiveText: style.Hex("#0E0E12"),
			Danger:         style.Hex("#FF6473"),
			DangerSolid:    style.Hex("#D42C42"),
			Overlay:        style.RGBA(0, 0, 0, 0.64),
		}
	}
	accent := style.Hex("#D93650")
	return mobilePalette{
		Dark:           false,
		Canvas:         style.Hex("#F3F4F8"),
		Surface:        style.Hex("#FFFFFF"),
		SurfaceRaised:  style.Hex("#E8EAF0"),
		SegmentActive:  style.Hex("#FFFFFF"),
		NavBg:          style.Hex("#FFFFFF"),
		MiniBg:         style.Hex("#FFFFFF"),
		SheetBg:        style.Hex("#FFFFFF"),
		Hairline:       style.RGBA(15, 23, 42, 0.06),
		Text:           style.Hex("#141418"),
		TextSub:        style.Hex("#5A5A68"),
		TextMuted:      style.Hex("#686876"),
		Accent:         accent,
		AccentSolid:    accent,
		AccentSoft:     accent.Alpha(0.11),
		ChipActiveBg:   style.Hex("#141418"),
		ChipActiveText: style.Hex("#FFFFFF"),
		Danger:         style.Hex("#D93848"),
		DangerSolid:    style.Hex("#D42C42"),
		Overlay:        style.RGBA(15, 23, 42, 0.42),
	}
}

func (a *App) mobilePalette() mobilePalette {
	return mobilePaletteFor(a.darkMode.Get())
}

// mobileSheetPalette 供可从深色全屏播放页触发的底抽屉使用，避免浅色主题下在播放页弹出刺眼白底抽屉。
func (a *App) mobileSheetPalette() mobilePalette {
	return mobilePaletteFor(a.darkMode.Get() || a.nowPlayingOpen.Get())
}

func (a *App) openMobileTrackActionSheet(tr bilibili.Track, localPlaylistID string, isDetailPage bool, onPlay func()) {
	a.mobileTrackRemoveArm.Set(false)
	a.mobileTrackSheetTarget.Set(&mobileTrackSheetContext{
		Track:           tr,
		LocalPlaylistID: localPlaylistID,
		IsDetailPage:    isDetailPage,
		OnPlay:          onPlay,
	})
	a.mobileTrackSheetOpen.Set(true)
}

func (a *App) closeMobileTrackActionSheet() {
	a.mobileTrackSheetOpen.Set(false)
	a.mobileTrackRemoveArm.Set(false)
}

func (a *App) openMobileConfirmSheet(title, msg, confirmLabel string, destructive bool, onConfirm func()) {
	a.mobileConfirmPending.Set(&mobileConfirmContext{
		Title:        title,
		Message:      msg,
		ConfirmLabel: confirmLabel,
		Destructive:  destructive,
		OnConfirm:    onConfirm,
	})
	a.mobileConfirmOpen.Set(true)
}

func (a *App) closeMobileConfirmSheet() {
	a.mobileConfirmOpen.Set(false)
	a.mobileConfirmPending.Set(nil)
}

func isMobileLayout(c *ui.Context) bool {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return true
	}
	w := c.Size().Get().Width
	return w > 0 && w < 720
}

func peekMobileLayout(c *ui.Context) bool {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return true
	}
	w := c.Size().Peek().Width
	return w > 0 && w < 720
}

func (a *App) syncMobileSystemBars() {
	if a.isHeadless || (runtime.GOOS != "android" && runtime.GOOS != "ios") {
		return
	}
	desired := mygo.BarStyleLight
	if !a.nowPlayingOpen.Get() && !a.darkMode.Get() && !a.hasMobileSheetOpen() {
		desired = mygo.BarStyleDark
	}
	if desired != a.lastBarStyle {
		a.lastBarStyle = desired
		mygo.SystemBars.SetStyle(desired)
	}
}

func (a *App) mobileActiveNavTab() int {
	switch a.page.Get() {
	case PageDiscover:
		return 0
	case PageSearch:
		return 1
	case PageSettings:
		return 3
	default:
		return 2
	}
}

func (a *App) selectMobileLibraryTab(tab int) {
	a.mobileLibTab.Set(tab)
	switch tab {
	case 0:
		a.page.Set(PageFavorites)
	case 1:
		a.page.Set(PageBiliFolders)
	case 2:
		a.page.Set(PagePlaylist)
		if a.selectedPlaylist.Peek() == "" {
			if pls := a.store.Playlists(); len(pls) > 0 {
				a.selectedPlaylist.Set(pls[0].ID)
			}
		}
	case 3:
		a.page.Set(PageDownloads)
	case 4:
		a.page.Set(PageHistory)
	}
}

func (a *App) hasMobileSheetOpen() bool {
	return a.queueDrawerOpen.Get() ||
		a.commentSheetOpen.Get() ||
		a.loginModalOpen.Get() ||
		a.roomModalOpen.Get() ||
		a.lyricModalOpen.Get() ||
		(a.addToPlModalOpen.Get() && a.addToPlTrack.Get() != nil) ||
		(a.dedupModalOpen.Get() && a.dedupPending.Get() != nil) ||
		(a.mobileTrackSheetOpen.Get() && a.mobileTrackSheetTarget.Get() != nil) ||
		(a.mobileConfirmOpen.Get() && a.mobileConfirmPending.Get() != nil) ||
		a.mobileLoopSheetOpen.Get() ||
		a.mobileNewPlSheetOpen.Get() ||
		a.renamePlModalOpen.Get() ||
		a.editTrackModalOpen.Get() ||
		a.importSwapModalOpen.Get()
}

// ---------------------------------------------------------------------------
// 移动端专用基础组件
// ---------------------------------------------------------------------------

func mobCardStyle(mp mobilePalette, radius float32) style.Attr {
	if mp.Dark {
		return style.Of(style.Radius(radius), style.Background(mp.Surface))
	}
	// 浅色卡片使用极细边框替代高频高斯 BoxShadow，避免移动端滚动/越界缩放时
	// 多卡片阴影批次激增与像素着色器开销导致掉帧。
	return style.Of(
		style.Radius(radius),
		style.Background(mp.Surface),
		style.BorderWidth(0.5),
		style.BorderColor(style.RGBA(15, 23, 42, 0.07)),
	)
}

func mobCircleIconBtn(icon *ui.SVG, iconSize, boxSize float32, fg, bg style.Color, label string) ui.Element {
	pressedBg := fg.Alpha(0.14)
	if bg.A > 0 {
		pressedBg = bg.Alpha(min(float32(1), float32(bg.A)/255+0.12))
	}
	slop := max(float32(0), (44-boxSize)/2)
	attrs := []style.Attr{
		style.Width(boxSize),
		style.Height(boxSize),
		style.Radius(boxSize / 2),
		style.Background(bg),
		style.TextColor(fg),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.90), style.Background(pressedBg)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	}
	if slop > 0 {
		attrs = append(attrs, style.HitSlop(slop))
	}
	b := ui.ButtonBase().Style(attrs...).FocusRing(false).Label(label).Tooltip(label)
	b.Children(func() {
		ui.Icon(icon).Style(style.Width(iconSize), style.Height(iconSize))
	})
	return b
}

func mobAccessibleSolidBg(bg, fg style.Color) style.Color {
	if fg == colorWhite && bg == style.Hex("#F25568") {
		return style.Hex("#D93650")
	}
	return bg
}

func mobActionPill(icon *ui.SVG, text string, bg, fg style.Color, height float32) ui.Element {
	bg = mobAccessibleSolidBg(bg, fg)
	attrs := []style.Attr{
		style.Height(height),
		style.Padding(0, 14),
		style.Radius(height / 2),
		style.Background(bg),
		style.TextColor(fg),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.94)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
	}
	if vSlop := max(float32(0), (44-height)/2); vSlop > 0 {
		attrs = append(attrs, style.HitSlop(vSlop, 2))
	}
	b := ui.ButtonBase().Style(attrs...).FocusRing(false).Label(text)
	b.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(5)).Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(style.Width(13), style.Height(13), style.TextColor(fg))
			}
			ui.Text(text).Style(style.FontSize(13), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true))
		})
	})
	return b
}

func mobCompactPill(icon *ui.SVG, text string, bg, fg style.Color) ui.Element {
	const height float32 = 24
	bg = mobAccessibleSolidBg(bg, fg)
	vSlop := max(float32(0), (44-height)/2)
	b := ui.ButtonBase().Style(
		style.Height(height),
		style.Padding(0, 8),
		style.Radius(height/2),
		style.HitSlop(vSlop, 4),
		style.Background(bg),
		style.TextColor(fg),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.NoShrink(true),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.94)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
	).FocusRing(false).Label(text)
	b.Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
			if icon != nil {
				ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(fg))
			}
			ui.Text(text).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true))
		})
	})
	return b
}

func mobChip(text string, active bool, mp mobilePalette) ui.Element {
	bg := mp.SurfaceRaised
	fg := mp.TextSub
	weight := style.Weight(500)
	if active {
		bg = mp.ChipActiveBg
		fg = mp.ChipActiveText
		weight = style.Weight(700)
	}
	b := ui.ButtonBase().Style(
		style.Height(32),
		style.Padding(0, 14),
		style.Radius(16),
		style.HitSlop(6, 2),
		style.NoShrink(true),
		style.Background(bg),
		style.TextColor(fg),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.94)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
	).FocusRing(false).Label(text)
	b.Children(func() {
		ui.Text(text).Style(style.FontSize(12.5), style.FontWeight(weight), style.TextColor(fg), style.NoWrap(true))
	})
	return b
}

func mobSegmentedControl(keyPrefix string, labels []string, activeIdx func() int, getMP func() mobilePalette, onSelect func(int)) {
	n := len(labels)
	if n == 0 {
		return
	}
	clampedIdx := func() int {
		idx := activeIdx()
		if idx < 0 {
			return 0
		}
		if idx >= n {
			return n - 1
		}
		return idx
	}

	at := ui.AnimateTo(func() float32 {
		return float32(clampedIdx())
	}, segPillSpring)

	var curMP mobilePalette
	track := ui.Row().Key(keyPrefix+"-track").Style(
		style.Width(style.Fill),
		style.Height(44),
		style.Padding(3),
		style.Radius(22),
		style.Background(func() style.Color { return getMP().SurfaceRaised }),
	)
	ui.Effect(func() {
		curMP = getMP()
		_ = at.Get()
		track.Repaint()
	})
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		innerW := r.W - 6
		if innerW <= 0 {
			return
		}
		segW := innerW / float32(n)
		pos := at.Peek()
		for k := 1; k < n; k++ {
			dist := min(abs32(pos-float32(k-1)), abs32(pos-float32(k)))
			alpha := min(float32(1), max(float32(0), dist*1.6-0.25))
			if alpha > 0.02 {
				sx := r.X + 3 + float32(k)*segW
				p.Fill(ui.Rect{X: sx - 0.5, Y: r.Y + 12, W: 1, H: r.H - 24}, curMP.TextMuted.Alpha(0.22*alpha), 0.5)
			}
		}
		pillR := ui.Rect{X: r.X + 3 + pos*segW, Y: r.Y + 3, W: segW, H: r.H - 6}
		if !curMP.Dark {
			p.Shadow(pillR, 19, 0, 1, 3, 0, style.RGBA(15, 23, 42, 0.10))
			p.Shadow(pillR, 19, 0, 3, 8, 0, style.RGBA(15, 23, 42, 0.06))
		}
		p.Fill(pillR, curMP.SegmentActive, 19)
	})
	track.Children(func() {
		for i, lbl := range labels {
			idx := i
			text := lbl
			seg := ui.ButtonBase().Key(fmt.Sprintf("%s-%d", keyPrefix, idx)).Style(
				style.Grow(1),
				style.Basis(0),
				style.Height(style.Fill),
				style.Radius(19),
				style.HitSlop(3, 0),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
			).FocusRing(false).Label(text)
			seg.Children(func() {
				ui.Text(text).Style(
					style.FontSize(13),
					style.FontWeight(func() style.Weight {
						if clampedIdx() == idx {
							return 700
						}
						return 500
					}),
					style.TextColor(func() style.Color {
						mp := getMP()
						if clampedIdx() == idx {
							return mp.Text
						}
						return mp.TextSub
					}),
					style.NoWrap(true),
				)
			})
			seg.OnClick(func() {
				if onSelect == nil {
					return
				}
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				onSelect(idx)
			})
		}
	})
}

func mobHeroPlayButton(playing func() bool) ui.Element {
	label := func() string {
		if playing() {
			return "暂停"
		}
		return "播放"
	}
	const box float32 = 64
	const iconSize float32 = 28
	b := ui.ButtonBase().Style(style.Width(box), style.Height(box), 
		style.Radius(box/2),
		style.Background(colorWhite),
		style.TextColor(colorInk),
		style.Shadow(style.BoxShadow{X: 0, Y: 8, Blur: 24, Spread: 0, Color: style.RGBA(0, 0, 0, 0.36)}),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Cursor(style.CursorPointer),
		style.Pressed(style.Scale(0.91)),
		ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
	).FocusRing(false).Label(label)
	b.Children(func() {
		ui.Icon(func() *ui.SVG {
			if playing() {
				return iconPause
			}
			return iconPlay
		}).ContentTransition(ui.ContentTransition{}).Style(style.Width(iconSize), style.Height(iconSize))
	})
	return b
}

// mobScrubber 移动端专用触控进度条：常驻清晰白色拖动圆点，按住时顺滑放大，便于单手精准拖拽。
func mobScrubber(
	getPos, getDur func() time.Duration,
	getRate func() float64,
	getPlaying func() bool,
	getTrack, getFill func() style.Color,
	height float32,
	onSeek func(time.Duration),
) ui.Element {
	valSig := ui.NewSignal(0.0)
	held := ui.NewSignal(false)

	knobD := ui.AnimateTo(func() float32 {
		if held.Get() {
			return 16
		}
		return 12
	}, ui.Snappy)
	thick := ui.AnimateTo(func() float32 {
		if held.Get() {
			return 5.5
		}
		return 4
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
		_ = knobD.Get()
		_ = thick.Get()
		sl.Repaint()
	})

	sl.Draw(func(p *ui.Painter, r ui.Rect) {
		at := valSig.Peek()
		frac := float32(0)
		if curDurSec > 0 {
			frac = float32(min(1, max(0, at/curDurSec)))
		}
		th := thick.Peek()
		kd := knobD.Peek()
		pad := float32(8)
		usableW := max(float32(1), r.W-pad*2)
		startX := r.X + pad
		y := r.Y + (r.H-th)/2
		head := startX + usableW*frac

		p.Fill(ui.Rect{X: startX, Y: y, W: usableW, H: th}, curTrack, th/2)
		if head > startX {
			p.Fill(ui.Rect{X: startX, Y: y, W: max(th, head-startX), H: th}, curFill, th/2)
		}
		kr := ui.Rect{X: head - kd/2, Y: r.Y + (r.H-kd)/2, W: kd, H: kd}
		p.Shadow(kr, kd/2, 0, 2, 6, 0, style.RGBA(0, 0, 0, 0.36))
		p.Fill(kr, colorWhite, kd/2)

		if curPlaying && !held.Peek() && curDurSec > 0 && usableW > 0 {
			spd := max(curRate, 0.5)
			perPixel := curDurSec / float64(usableW*p.Scale()) / spd
			p.RepaintAfter(max(60*time.Millisecond, time.Duration(perPixel*float64(time.Second))))
		}
	})
	return sl
}

func mobEmptyState(icon *ui.SVG, title, subtitle, ctaLabel, ctaKey string, onCTA func(), mp mobilePalette) {
	ui.Column().Style(style.Width(style.Fill), style.Padding(48, 24, 32, 24), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Box().Style(style.Width(56), style.Height(56), style.Radius(28), style.Background(mp.SurfaceRaised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(icon).Style(style.Width(24), style.Height(24), style.TextColor(mp.TextSub))
		})
		ui.Text(title).Style(style.FontSize(15.5), style.FontWeight(700), style.TextColor(mp.Text), style.TextAlign(style.Center))
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(12.5), style.TextColor(mp.TextSub), style.TextAlign(style.Center), style.MaxWidth(292))
		}
		if ctaLabel != "" && onCTA != nil {
			ui.Box().Style(style.Padding(6, 0, 0, 0)).Children(func() {
				btn := mobActionPill(nil, ctaLabel, mp.Accent, colorWhite, 38).OnClick(onCTA)
				if ctaKey != "" {
					btn.Key(ctaKey)
				}
			})
		}
	})
}

func mobSectionHeader(title string, mp mobilePalette) {
	ui.Text(title).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextSub), style.Padding(0, 4))
}

// ---------------------------------------------------------------------------
// 主壳层（主内容 + 悬浮圆角迷你播放条 + 极简无框底部导航）
// ---------------------------------------------------------------------------

func (a *App) renderMobileShell() {
	sheetDepth := ui.AnimateTo(func() float32 {
		if !a.hasMobileSheetOpen() {
			return 0
		}
		return a.mobSheetDepth.Get()
	}, ui.Animation{Spring: vaulSheetSpring})

	getDepth := func() float32 {
		if a.isHeadless {
			if !a.hasMobileSheetOpen() {
				return 0
			}
			return a.mobSheetDepth.Get()
		}
		return sheetDepth.Get()
	}

	outer := ui.Box().Key("mob-shell-outer").Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
		style.Background(func() style.Color {
			d := getDepth()
			if d > 0.005 {
				mp := a.mobilePalette()
				return mp.Canvas.Mix(style.Hex("#050508"), min(float32(1), d))
			}
			// 无抽屉展开时由根主题底色统一承接，避免全屏重复过绘。
			return style.Transparent
		}),
	)

	hasTrack := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return a.player.Snapshot().Track != nil
	})

	outer.Children(func() {
		shell := ui.Column().Key("mob-shell-root").Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Background(func() style.Color {
				if getDepth() > 0.005 {
					return a.mobilePalette().Canvas
				}
				return style.Transparent
			}),
			style.Dynamic(func() style.Attr {
				if getDepth() > 0.005 {
					return style.Overflow(style.Clip)
				}
				return style.Overflow(style.Visible)
			}),
			style.Radius(func() float32 {
				d := getDepth()
				if d > 0.005 {
					return 18 * d
				}
				return 0
			}),
			ui.LivePose(func() style.Transform {
				d := getDepth()
				if d <= 0.005 {
					return style.Transform{}
				}
				return style.Transform{
					Y:     6 * d,
					Scale: 1 - 0.045*d,
				}
			}),
		)
		shell.Children(func() {
			ui.Box().Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
				a.renderMobileMainContent()
				ui.Show(hasTrack.Get, func() {
					ui.Box().Style(
						style.Position(style.Absolute),
						style.Left(0),
						style.Right(0),
						style.Bottom(0),
						style.Height(78),
						style.Dynamic(func() style.Attr {
							canvas := a.mobilePalette().Canvas
							return ui.GradientFill(ui.LinearGradient{
								From:  canvas.Alpha(0),
								To:    canvas,
								Angle: 180,
							})
						}),
					).PassThrough(true)

					ui.Box().Style(style.Position(style.Absolute), style.Left(16), style.Right(16), style.Bottom(8)).Children(func() {
						a.renderMobileMiniPlayer()
					})
				})
			})
			a.renderMobileBottomNav()
		})
	})

	ui.Show(a.queueDrawerOpen.Get, func() {
		a.renderMobileQueueSheet(a.mobilePalette)
	})
	ui.Show(func() bool {
		return a.mobileTrackSheetOpen.Get() && a.mobileTrackSheetTarget.Get() != nil
	}, a.renderMobileTrackActionSheet)
	ui.Show(func() bool {
		return a.mobileConfirmOpen.Get() && a.mobileConfirmPending.Get() != nil
	}, a.renderMobileConfirmSheet)
}

func (a *App) renderMobileMainContent() {
	const topPad float32 = 12
	const padH float32 = 16

	hasTrack := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return a.player.Snapshot().Track != nil
	})

	scrollKey := ui.NewMemo(func() string {
		page := a.page.Get()
		libTab := a.mobileLibTab.Get()
		key := fmt.Sprintf("mob-scroll-%s-%d", page, libTab)
		switch page {
		case PagePlaylist:
			key += "-" + a.selectedPlaylist.Get()
		case PageVideoDetail:
			a.detailVer.Get()
			a.dataMu.RLock()
			if a.detail != nil {
				key += "-" + a.detail.BVID
			}
			a.dataMu.RUnlock()
		case PageBiliFolders:
			a.accountVer.Get()
			a.dataMu.RLock()
			key += fmt.Sprintf("-%d-%d", a.biliFolderTab, a.activeFolderID)
			a.dataMu.RUnlock()
		case PageSettings:
			key += "-" + a.mobileSettingsSub.Get()
		}
		return key
	})

	ui.DynamicOn(scrollKey.Get, func(key string) {
		page := a.page.Peek()

		renderScroll := func(blockOuterPress bool) {
			scroll := ui.ScrollView().Key(key).KeyboardDismiss().Style(style.Width(style.Fill), style.Height(style.Fill))
			if page == PageSearch {
				scroll = scroll.TrackScroll(a.scrollStateFor(key))
			}
			if blockOuterPress {
				// 防止触摸停顿超过 pressDelay 后落到外层 PullToRefresh 容器的 OnPointer，
				// 导致向上滚动或非顶部拖动被外层 DragAxis 截获。
				scroll.OnPress(func(bool) {})
			}
			scroll.Children(func() {
				ui.Column().Style(
					style.Width(style.Fill),
					style.Padding(func() style.Edges {
						bot := float32(24)
						if hasTrack.Get() {
							bot = 96
						}
						return style.Edges{Top: topPad, Right: padH, Bottom: bot, Left: padH}
					}),
					style.Gap(14),
				).Children(func() {
					switch page {
					case PageDiscover:
						a.renderMobileDiscoverPage(padH)
					case PageSearch:
						a.renderMobileSearchPage(a.scrollStateFor(key))
					case PageVideoDetail:
						a.renderMobileVideoDetailPage()
					case PageImport:
						a.renderMobileImportPage()
					case PageSettings:
						a.renderMobileSettingsPage()
					default:
						a.renderMobileLibraryPage()
					}
				})
			})
		}

		if page == PageDiscover {
			a.renderMobileDiscoverPullToRefresh(key, func() { renderScroll(true) })
			return
		}
		renderScroll(false)
	})
}

// renderMobileDiscoverPullToRefresh 为发现页提供基于外层 DragAxis 的顶部下拉刷新，
// 替代直接挂载在 ScrollView 上的框架 PullToRefresh（规避 MyGo Android 下 PullToRefresh
// 在底部越界时跳过 0.25x 阻尼导致整屏剧烈拉伸与回弹抖动的问题）。
func (a *App) renderMobileDiscoverPullToRefresh(key string, content func()) {
	const (
		pullTrigger float32 = 56
		pullMax     float32 = 96
	)
	pullAnim := ui.NewAnimated(float32(0), ui.Animation{Spring: vaulSheetSpring})
	pullVisible := ui.NewMemo(func() bool {
		return pullAnim.Get() > 2 || a.discoverRefreshing.Get()
	})
	pullReady := ui.NewMemo(func() bool {
		return pullAnim.Get() >= pullTrigger
	})
	var pressing bool
	var pressY, pulled float32

	ui.Watch(a.discoverRefreshing.Get, func(refreshing, _ bool) {
		if pressing {
			return
		}
		if refreshing {
			pullAnim.Set(pullTrigger)
		} else {
			pullAnim.Set(0)
		}
	})

	// 外层容器无需额外 Overflow(Clip)（主内容区已裁剪，避免多一层裁剪栈）。
	wrap := ui.Box().Key(key + "-ptr").DragAxis(style.Vertical).Style(
		style.Width(style.Fill),
		style.Height(style.Fill),
	)
	wrap.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressing = true
				pressY = ev.Y
				pulled = 0
			}
		case ui.PointerMove:
			if !pressing {
				return
			}
			dy := ev.Y - pressY
			if dy <= 0 {
				pulled = 0
				if !a.discoverRefreshing.Peek() {
					pullAnim.Jump(0)
				}
				return
			}
			pulled = ui.Rubberband(dy*0.55, 0, pullMax, 72)
			pullAnim.Jump(pulled)
		case ui.PointerRelease:
			if !pressing {
				return
			}
			pressing = false
			if pulled >= pullTrigger && !a.discoverRefreshing.Peek() {
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				a.discoverRefreshing.Set(true)
				pullAnim.Set(pullTrigger)
				go a.RefreshDiscover()
			} else if a.discoverRefreshing.Peek() {
				pullAnim.Set(pullTrigger)
			} else {
				pullAnim.Set(0)
			}
			pulled = 0
		case ui.PointerCancel:
			if !pressing {
				return
			}
			pressing = false
			pulled = 0
			if a.discoverRefreshing.Peek() {
				pullAnim.Set(pullTrigger)
			} else {
				pullAnim.Set(0)
			}
		}
	})

	wrap.Children(func() {
		content()
		ui.Show(pullVisible.Get, func() {
			ui.Row().Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Justify(style.Center),
				ui.LivePose(func() style.Transform {
					y := pullAnim.Get()
					if a.discoverRefreshing.Get() && y < pullTrigger {
						y = pullTrigger
					}
					return style.Transform{Y: y - 40}
				}),
			).PassThrough(true).Children(func() {
				ui.Dynamic(func() {
					mp := a.mobilePalette()
					refreshing := a.discoverRefreshing.Get()
					ready := pullReady.Get()
					ui.Box().Style(
						style.Width(36),
						style.Height(36),
						style.Radius(18),
						style.Background(mp.Surface),
						style.BorderWidth(0.5),
						style.BorderColor(mp.Hairline),
						style.Shadow(style.BoxShadow{X: 0, Y: 4, Blur: 12, Color: style.RGBA(0, 0, 0, 0.22)}),
						style.Align(style.Center),
						style.Justify(style.Center),
					).Children(func() {
						if refreshing {
							loading.Arc(loading.Options{Size: 16, Color: mp.Accent})
						} else {
							fg := mp.TextSub
							if ready {
								fg = mp.Accent
							}
							ui.Icon(iconRefresh).Style(style.Width(16), style.Height(16), style.TextColor(fg))
						}
					})
				})
			})
		})
	})
}

// ---------------------------------------------------------------------------
// 发现音乐（无框通栏封面卡片 + 一体化胶囊直达栏）
// ---------------------------------------------------------------------------

func (a *App) renderMobileDiscoverPage(padH float32) {
	c := ui.Current()

	// 顶部标题与操作栏
	ui.Dynamic(func() {
		a.discoverVer.Get()
		a.playlistCat.Get()
		a.roomVer.Get()
		mp := a.mobilePalette()
		tab := a.discoverTab.Get()
		st := a.discoverSnapshot(tab)
		tracks := st.tracks
		if tab == DiscoverTabPlaylists {
			tracks = nil
		}
		var rSnap room.Snapshot
		if a.room != nil {
			rSnap = a.room.Snapshot()
		}

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text("发现音乐").Style(style.FontSize(24), style.FontWeight(800), style.LetterSpacing(-0.4), style.TextColor(mp.Text), style.SingleLine(true))
				ui.Text(a.discoverSubtitle(tab, st)).Style(style.FontSize(12), style.TextColor(mp.TextSub), style.SingleLine(true))
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				if len(tracks) > 0 {
					mobActionPill(iconPlay, "播放全部", mp.AccentSolid, colorWhite, 34).Key("mob-disc-playall").OnClick(func() {
						a.player.PlayQueue(tracks, 0)
					})
				}
				if rSnap.Active() {
					lbl := fmt.Sprintf("%d人", len(rSnap.Members))
					if rSnap.Status == room.StatusReconnecting {
						lbl = "重连"
					}
					mobActionPill(iconListenTogether, lbl, mp.Accent.Alpha(0.18), mp.Accent, 34).Key("mob-disc-room").OnClick(func() {
						a.OpenRoomModal()
					})
				} else {
					mobCircleIconBtn(iconListenTogether, 16, 36, mp.TextSub, mp.SurfaceRaised, "打开一起听").Key("mob-disc-room").OnClick(func() {
						a.OpenRoomModal()
					})
				}
				mobCircleIconBtn(iconRefresh, 16, 36, mp.TextSub, mp.SurfaceRaised, "换一批 / 刷新").Key("mob-disc-refresh").OnClick(func() {
					go a.RefreshDiscover()
				})
			})
		})
	})

	// 单层无框圆角胶囊直达栏（不因列表刷新重建，保持输入焦点）
	ui.Row().Style(
		style.Width(style.Fill),
		style.Height(40),
		style.Padding(0, 6, 0, 14),
		style.Radius(20),
		style.Align(style.Center),
		style.Gap(8),
		style.Dynamic(func() style.Attr {
			mp := a.mobilePalette()
			if !mp.Dark {
				return style.Of(
					style.Background(mp.Surface),
					style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: style.RGBA(15, 23, 42, 0.05)}),
				)
			}
			return style.Background(mp.SurfaceRaised)
		}),
	).Children(func() {
		ui.Icon(iconSearch).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
		inp := ui.TextInputBase(a.directLinkInput).Placeholder("粘贴 BV 号、房间口令或搜歌名…").OnSubmit(func() {
			q := strings.TrimSpace(a.directLinkInput.Peek())
			if q != "" {
				c.Blur()
				a.directLinkInput.Set("")
				a.RunSearch(q)
			}
		})
		inp.Key("mob-direct-bv").FocusRing(false).Style(
			style.FontSize(13.5),
			style.TextColor(func() style.Color { return a.mobilePalette().Text }),
			style.Grow(1),
			style.MinWidth(0),
		)
		ui.Show(func() bool {
			return strings.TrimSpace(a.directLinkInput.Get()) != ""
		}, func() {
			ui.Dynamic(func() {
				mp := a.mobilePalette()
				mobActionPill(nil, "前往", mp.Accent, colorWhite, 28).Key("mob-direct-go").OnClick(func() {
					q := strings.TrimSpace(a.directLinkInput.Peek())
					if q != "" {
						c.Blur()
						a.directLinkInput.Set("")
						a.RunSearch(q)
					}
				})
			})
		})
	})

	// 发现分类分段切换（推荐 / 热歌 / 新歌 / 歌单 / 音乐区）
	mobSegmentedControl("mob-disc-tab", mobileDiscoverTabLabels, func() int {
		return int(a.discoverTab.Get())
	}, a.mobilePalette, func(idx int) {
		c.Blur()
		a.SelectDiscoverTab(DiscoverTab(idx))
	})

	// 「歌单」板块专属风格/场景分类胶囊（自动换行展示全部 7 个分类，免横滑一步直达）
	ui.Show(func() bool {
		return a.discoverTab.Get() == DiscoverTabPlaylists
	}, func() {
		cats := bilibili.PlaylistCategories()
		ui.Dynamic(func() {
			mp := a.mobilePalette()
			curCat := a.playlistCat.Get()
			ui.Row().Key("mob-pl-cats").Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
				for _, cat := range cats {
					cMeta := cat
					mobChip(cMeta.Label, curCat == cMeta.ID, mp).Key("mob-pl-cat-"+string(cMeta.ID)).OnClick(func() {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.SelectPlaylistCategory(cMeta.ID)
					})
				}
			})
		})
	})

	ui.Dynamic(func() {
		a.discoverVer.Get()
		tab := a.discoverTab.Get()
		st := a.discoverSnapshot(tab)
		if tab != DiscoverTabForYou || st.seedSummary == "" {
			return
		}
		mp := a.mobilePalette()
		ui.Text(st.seedSummary).Style(style.FontSize(12), style.TextColor(mp.TextSub), style.Padding(0, 4), style.SingleLine(true))
	})

	// 发现列表网格
	gridDims := ui.NewMemo(func() struct {
		cols   int
		coverH float32
	} {
		w := c.Size().Get().Width
		if w <= 0 {
			w = 360
		}
		cols := 2
		if w >= 620 {
			cols = 3
		}
		gap := float32(10)
		cardW := (w - padH*2 - gap*float32(cols-1)) / float32(cols)
		coverH := max(float32(94), min(float32(150), cardW*0.62))
		return struct {
			cols   int
			coverH float32
		}{cols: cols, coverH: coverH}
	})

	ui.Dynamic(func() {
		a.discoverVer.Get()
		mp := a.mobilePalette()
		dims := gridDims.Get()
		tab := a.discoverTab.Get()

		if tab == DiscoverTabPlaylists {
			pst := a.playlistSnapshot(a.playlistCat.Get())
			if pst.loading && len(pst.items) == 0 {
				mobEmptyState(iconRefresh, "正在筛选多 P 歌单", "马上为你呈现高口碑音乐歌单…", "", "", nil, mp)
				return
			}
			if pst.err != "" && len(pst.items) == 0 {
				mobEmptyState(iconRefresh, "加载失败", pst.err, "重试", "mob-disc-retry", func() {
					go a.RefreshDiscover()
				}, mp)
				return
			}
			if pst.loaded && len(pst.items) == 0 {
				mobEmptyState(iconPlaylist, "暂未筛到合适歌单", "试试换一批，或切换其他风格分类。", "换一批", "mob-pl-retry", func() {
					go a.RefreshDiscover()
				}, mp)
				return
			}
			ui.Box().Style(
				style.Width(style.Fill),
				style.Columns(style.Repeat(dims.cols, style.Fr(1))),
				style.Gap(10),
			).Children(func() {
				for _, item := range pst.items {
					coverH := dims.coverH
					a.renderMobilePlaylistCard(item, func() float32 { return coverH })
				}
			})
			return
		}

		st := a.discoverSnapshot(tab)
		tracks := st.tracks

		if st.loading && len(tracks) == 0 {
			mobEmptyState(iconRefresh, "正在挑选音乐", "马上为你呈现推荐曲目…", "", "", nil, mp)
			return
		}
		if st.emptyNoSeeds && len(tracks) == 0 {
			mobEmptyState(iconMusic, "还没有听歌记录", "多收藏或听几首歌，这里就会按你的口味推荐相似曲风。", "先去逛热歌榜", "mob-disc-goto-hot", func() {
				a.SelectDiscoverTab(DiscoverTabHot)
			}, mp)
			return
		}
		if st.err != "" && len(tracks) == 0 {
			mobEmptyState(iconRefresh, "加载失败", st.err, "重试", "mob-disc-retry", func() {
				go a.RefreshDiscover()
			}, mp)
			return
		}

		ui.Box().Style(
			style.Width(style.Fill),
			style.Columns(style.Repeat(dims.cols, style.Fr(1))),
			style.Gap(10),
		).Children(func() {
			for i, tr := range tracks {
				a.renderMobileTrackCard(mp, tr, tracks, i, dims.coverH)
			}
		})
	})
}

func (a *App) renderMobilePlaylistCard(item bilibili.PlaylistItem, getCoverH func() float32) {
	// 严格遵循移动端滚动性能红线：不给整卡或封面外层叠加 Overflow(Clip)+Radius，
	// 封面圆角直接透传至图片原生着色器，信息区单独绘制下圆角 Surface 底色。
	attrs := []style.Attr{
		style.Width(style.Fill),
		style.MinWidth(0),
		style.Cursor(style.CursorPointer),
	}
	if !a.isHeadless {
		attrs = append(attrs,
			style.Pressed(style.Scale(0.97)),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
		)
	}

	subText := item.Artist
	if item.Favorites >= 100 {
		if favText := formatCompactCount(item.Favorites); favText != "" {
			if subText != "" {
				subText = subText + " · " + favText + "收藏"
			} else {
				subText = favText + "收藏"
			}
		}
	}

	card := ui.Column().Key("mplcard-"+item.BVID).
		Style(attrs...).
		Role(ui.RoleButton).Label(item.Title)
	card.Children(func() {
		ui.Box().Key("mplcard-cov-"+item.BVID).Style(
			style.Width(style.Fill),
			style.Height(getCoverH),
		).Children(func() {
			a.renderFixedCover(
				item.CoverURL,
				26,
				func() style.Color { return a.mobilePalette().TextMuted },
				func() style.Color { return a.mobilePalette().SurfaceRaised },
				style.Radius(12, 12, 0, 0),
			)
			ui.Row().Style(
				style.Position(style.Absolute),
				style.Right(6),
				style.Bottom(6),
				style.Padding(2.5, 7),
				style.Radius(6),
				style.Background(func() style.Color { return a.mobilePalette().AccentSolid }),
				style.Align(style.Center),
				style.Gap(3),
			).Children(func() {
				ui.Icon(iconPlaylist).Style(style.Width(9.5), style.Height(9.5), style.TextColor(colorWhite))
				ui.Textf("%dP", item.PageCount).Style(style.FontSize(10.5), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(colorWhite), style.NoWrap(true))
			})
		})

		ui.Column().Style(
			style.Width(style.Fill),
			style.Grow(1),
			style.Padding(8, 10, 10, 10),
			style.Gap(4),
			style.Background(func() style.Color { return a.mobilePalette().Surface }),
			style.Radius(0, 0, 12, 12),
		).Children(func() {
			ui.Text(item.Title).Style(
				style.FontSize(13),
				style.FontWeight(600),
				style.LineHeight(1.35),
				style.TextColor(func() style.Color { return a.mobilePalette().Text }),
				style.MaxLines(2),
			)
			ui.Text(subText).Style(style.FontSize(11.5), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }), style.SingleLine(true))
		})
	})
	card.OnClick(func() {
		a.OpenVideoDetail(item.BVID)
	})
}

func (a *App) renderMobileTrackCard(mp mobilePalette, tr bilibili.Track, list []bilibili.Track, idx int, coverH float32) {
	cardState := ui.NewMemo(func() int {
		a.playerVer.Get()
		snap := a.player.Snapshot()
		if !isCurrentTrack(snap.Track, tr) {
			return 0
		}
		if snap.Playing {
			return 2
		}
		return 1
	})

	// 深/浅主题统一由下部信息区绘制 Surface 底色，封面区由图片直接绘制原生圆角，
	// 避免整卡底色与封面高斯阴影在滚动/越界拉伸时触发大量重复过绘与阴影拆分。
	attrs := []style.Attr{
		style.Width(style.Fill),
		style.MinWidth(0),
		style.Cursor(style.CursorPointer),
	}
	if !a.isHeadless {
		attrs = append(attrs,
			style.Pressed(style.Scale(0.97)),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
		)
	}

	card := ui.Column().Key(fmt.Sprintf("mcard-%d-%s", idx, tr.Key())).
		Style(attrs...).
		Role(ui.RoleButton).Label(func() string { return a.trackTitle(tr) })
	card.Children(func() {
		ui.Box().Key(fmt.Sprintf("mcard-cov-%d-%s", idx, tr.Key())).Style(
			style.Width(style.Fill),
			style.Height(coverH),
		).Children(func() {
			a.renderFixedCover(
				tr.CoverURL,
				26,
				func() style.Color { return mp.TextMuted },
				func() style.Color { return mp.SurfaceRaised },
				style.Radius(12, 12, 0, 0),
			)

			ui.DynamicOn(cardState.Get, func(st int) {
				if st == 0 {
					return
				}
				bg := style.RGBA(18, 20, 26, 0.80)
				ic := iconPause
				lbl := "已暂停"
				if st == 2 {
					bg = mp.AccentSolid
					ic = iconPlay
					lbl = "播放中"
				}
				ui.Row().Style(
					style.Position(style.Absolute),
					style.Left(6),
					style.Top(6),
					style.Padding(2, 7),
					style.Radius(999),
					style.Background(bg),
					style.Align(style.Center),
					style.Gap(3),
				).Children(func() {
					ui.Icon(ic).Style(style.Width(9), style.Height(9), style.TextColor(colorWhite))
					ui.Text(lbl).Style(style.FontSize(9.5), style.FontWeight(700), style.TextColor(colorWhite), style.NoWrap(true))
				})
			})

			badge := ""
			switch {
			case tr.Duration > 0 && tr.TotalPages > 1:
				badge = fmt.Sprintf("%dP · %s", tr.TotalPages, formatSeconds(tr.Duration))
			case tr.Duration > 0:
				badge = formatSeconds(tr.Duration)
			case tr.TotalPages > 1:
				badge = fmt.Sprintf("%dP", tr.TotalPages)
			}
			if badge != "" {
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Right(6),
					style.Bottom(6),
					style.Padding(2.5, 8),
					style.Radius(6),
					style.Background(style.RGBA(0, 0, 0, 0.66)),
				).Children(func() {
					ui.Text(badge).Style(style.FontSize(10), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(colorWhite), style.NoWrap(true))
				})
			}
		})

		ui.Column().Style(
			style.Width(style.Fill),
			style.Grow(1),
			style.Padding(8, 10, 10, 10),
			style.Gap(4),
			style.Background(mp.Surface),
			style.Radius(0, 0, 12, 12),
		).Children(func() {
			ui.Text(func() string { return a.trackTitle(tr) }).Style(
				style.FontSize(13),
				style.FontWeight(600),
				style.LineHeight(1.35),
				style.TextColor(func() style.Color {
					if cardState.Get() > 0 {
						return mp.Accent
					}
					return mp.Text
				}),
				style.MaxLines(2),
			)
			ui.Text(func() string { return a.trackArtist(tr) }).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true))
		})
	})
	card.OnClick(func() {
		a.player.PlayQueue(list, idx)
	})
}

// ---------------------------------------------------------------------------
// 搜索页（一体化搜索胶囊 + 出结果自动收起热词 + 宽标题单曲行）
// ---------------------------------------------------------------------------

func (a *App) renderMobilePlaylistSkeletonCard(idx int, getCoverH func() float32) {
	ui.Column().Key(fmt.Sprintf("mplskel-%d", idx)).Style(
		style.Width(style.Fill),
		style.MinWidth(0),
	).Children(func() {
		ui.Box().Style(
			style.Width(style.Fill),
			style.Height(getCoverH),
			style.Radius(12, 12, 0, 0),
			style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
		)
		ui.Column().Style(
			style.Width(style.Fill),
			style.Padding(10, 10, 12, 10),
			style.Gap(7),
			style.Background(func() style.Color { return a.mobilePalette().Surface }),
			style.Radius(0, 0, 12, 12),
		).Children(func() {
			ui.Box().Style(
				style.Width(style.Fill),
				style.Height(13),
				style.Radius(6),
				style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
			)
			ui.Box().Style(
				style.Width(92),
				style.Height(11),
				style.Radius(5),
				style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised.Alpha(0.72) }),
			)
		})
	})
}

func (a *App) renderMobileTrackSkeletonRow(idx int) {
	ui.Row().Key(fmt.Sprintf("mtrskel-%d", idx)).Style(
		style.Width(style.Fill),
		style.Padding(8, 6),
		style.Align(style.Center),
		style.Gap(10),
	).Children(func() {
		ui.Box().Style(
			style.Width(58),
			style.Height(42),
			style.Radius(8),
			style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
		)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(7)).Children(func() {
			ui.Box().Style(
				style.Width(170),
				style.Height(13),
				style.Radius(6),
				style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
			)
			ui.Box().Style(
				style.Width(108),
				style.Height(11),
				style.Radius(5),
				style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised.Alpha(0.72) }),
			)
		})
	})
}

func (a *App) renderMobileSearchPage(scrollState *ui.ScrollState) {
	c := ui.Current()
	const padH float32 = 16

	// 临近底部约两行时自动预取下一页，避免用户顶到底部边界再手动等待加载；
	// 仅在主动向下滚动（y > 0）时触发，不干扰初始渲染与无头单测。
	if scrollState != nil {
		ui.Effect(func() {
			y := scrollState.Y()
			maxY := scrollState.MaxY()
			if y <= 0 || maxY <= 0 || maxY-y > 460 {
				return
			}
			mode := a.searchMode.Peek()
			a.dataMu.RLock()
			var canLoad bool
			if mode == SearchModePlaylists {
				canLoad = len(a.searchPlaylists) > 0 && a.searchPlaylistHasMore && !a.searchPlaylistLoading && !a.searchPlaylistLoadingMore && a.searchPlaylistQuery != ""
			} else {
				canLoad = len(a.searchResults) > 0 && a.searchHasMore && !a.searchLoading && !a.searchLoadingMore && a.searchTracksQuery != ""
			}
			a.dataMu.RUnlock()
			if canLoad {
				a.postMain(func() {
					a.LoadMoreSearch()
				})
			}
		})
	}

	ui.Text("搜索").Style(
		style.FontSize(24),
		style.FontWeight(800),
		style.LetterSpacing(-0.4),
		style.TextColor(func() style.Color { return a.mobilePalette().Text }),
	)

	// 一体化无框圆角搜索胶囊
	ui.Row().Style(
		style.Width(style.Fill),
		style.Height(42),
		style.Padding(0, 6, 0, 14),
		style.Radius(21),
		style.Align(style.Center),
		style.Gap(8),
		style.Dynamic(func() style.Attr {
			mp := a.mobilePalette()
			if !mp.Dark {
				return style.Of(
					style.Background(mp.Surface),
					style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: style.RGBA(15, 23, 42, 0.05)}),
				)
			}
			return style.Background(mp.SurfaceRaised)
		}),
	).Children(func() {
		ui.Icon(iconSearch).Style(style.Width(16), style.Height(16), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
		inp := ui.TextInputBase(a.searchInput).Placeholder("搜歌名、歌手、歌单或粘贴 BV 号…").OnSubmit(func() {
			c.Blur()
			a.RunSearch(a.searchInput.Peek())
		})
		inp.Key("mob-search").FocusRing(false).Style(
			style.FontSize(14),
			style.TextColor(func() style.Color { return a.mobilePalette().Text }),
			style.Grow(1),
			style.MinWidth(0),
		)
		ui.Show(func() bool { return a.searchInput.Get() != "" }, func() {
			ui.Dynamic(func() {
				mp := a.mobilePalette()
				mobCircleIconBtn(iconClose, 12, 26, mp.Text, mp.TextMuted.Alpha(0.24), "清空搜索").Key("mob-search-clear").OnClick(func() {
					a.ClearSearch()
				})
			})
		})
		ui.Dynamic(func() {
			mp := a.mobilePalette()
			mobActionPill(nil, "搜索", mp.Accent, colorWhite, 30).Key("mob-search-go").OnClick(func() {
				c.Blur()
				a.RunSearch(a.searchInput.Peek())
			})
		})
	})

	// 单曲 / 歌单分段切换
	mobSegmentedControl("mob-search-mode", searchModeLabels, func() int {
		return int(a.searchMode.Get())
	}, a.mobilePalette, func(idx int) {
		c.Blur()
		a.SelectSearchMode(SearchMode(idx))
	})

	gridDims := ui.NewMemo(func() struct {
		cols   int
		coverH float32
	} {
		w := c.Size().Get().Width
		if w <= 0 {
			w = 360
		}
		cols := 2
		if w >= 620 {
			cols = 3
		}
		gap := float32(10)
		cardW := (w - padH*2 - gap*float32(cols-1)) / float32(cols)
		coverH := max(float32(94), min(float32(150), cardW*0.62))
		return struct {
			cols   int
			coverH float32
		}{cols: cols, coverH: coverH}
	})

	searchPlaylistItems := ui.NewMemoFunc(func() []bilibili.PlaylistItem {
		a.searchVer.Get()
		if a.searchMode.Get() != SearchModePlaylists {
			return nil
		}
		a.dataMu.RLock()
		res := append([]bilibili.PlaylistItem(nil), a.searchPlaylists...)
		a.dataMu.RUnlock()
		return res
	}, slices.Equal)

	searchTrackItems := indexedTracksMemo(func() []bilibili.Track {
		a.searchVer.Get()
		if a.searchMode.Get() != SearchModeTracks {
			return nil
		}
		a.dataMu.RLock()
		res := append([]bilibili.Track(nil), a.searchResults...)
		a.dataMu.RUnlock()
		return res
	})

	searchStatus := ui.NewMemo(func() string {
		a.searchVer.Get()
		mode := a.searchMode.Get()
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		if mode == SearchModePlaylists {
			if a.searchPlaylistLoading {
				return "loading_playlists"
			}
			if a.searchPlaylistErr != "" {
				return "err_playlists:" + a.searchPlaylistErr
			}
			if a.searchPlaylistLoaded && len(a.searchPlaylists) == 0 {
				return "empty_playlists_searched:" + a.searchPlaylistQuery
			}
			if len(a.searchPlaylists) == 0 {
				return "empty_playlists"
			}
			return "ready_playlists"
		}
		if a.searchLoading {
			return "loading"
		}
		if a.searchErr != "" {
			return "err:" + a.searchErr
		}
		if a.searchTracksLoaded && len(a.searchResults) == 0 {
			return "empty_searched:" + a.searchTracksQuery
		}
		if len(a.searchResults) == 0 {
			return "empty"
		}
		return "ready"
	})

	showRecentHistory := ui.NewMemo(func() bool {
		st := searchStatus.Get()
		return st == "empty" || st == "empty_playlists" ||
			strings.HasPrefix(st, "empty_searched:") || strings.HasPrefix(st, "empty_playlists_searched:") ||
			strings.HasPrefix(st, "err:") || strings.HasPrefix(st, "err_playlists:")
	})

	// 最近搜索仅在空态/出错态展示，通过 DynamicOnFunc 按实际历史列表去重，无关 libraryVer 变更 0 重建。
	type mobSearchHistKey struct {
		dark  bool
		items []string
	}
	ui.Show(showRecentHistory.Get, func() {
		ui.DynamicOnFunc(func() mobSearchHistKey {
			a.libraryVer.Get()
			return mobSearchHistKey{
				dark:  a.darkMode.Get(),
				items: a.store.SearchHistory(),
			}
		}, func(st mobSearchHistKey) {
			if len(st.items) == 0 {
				return
			}
			mp := mobilePaletteFor(st.dark)
			ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
					mobSectionHeader("最近搜索", mp)
					clrHist := ui.ButtonBase().Key("mob-shist-clear").Style(
						style.Height(26),
						style.Padding(0, 8),
						style.Radius(13),
						style.HitSlop(6, 4),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Cursor(style.CursorPointer),
					).FocusRing(false).Label("清空搜索历史")
					clrHist.Children(func() {
						ui.Text("清空").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(mp.TextMuted), style.NoWrap(true))
					})
					clrHist.OnClick(func() {
						_ = a.store.ClearSearchHistory()
						bumpSig(a.libraryVer)
					})
				})
				ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
					for i, kw := range st.items {
						q := kw
						mobChip(q, false, mp).Key(fmt.Sprintf("mob-shist-%d", i)).OnClick(func() {
							c.Blur()
							a.RunSearch(q)
						})
					}
				})
			})
		}, func(x, y mobSearchHistKey) bool {
			return x.dark == y.dark && slices.Equal(x.items, y.items)
		})
	})

	type loadMoreFooter struct {
		hasMore     bool
		loadingMore bool
		page        int
	}
	plFooter := ui.NewMemo(func() loadMoreFooter {
		a.searchVer.Get()
		a.dataMu.RLock()
		st := loadMoreFooter{
			hasMore:     a.searchPlaylistHasMore,
			loadingMore: a.searchPlaylistLoadingMore,
			page:        a.searchPlaylistPage,
		}
		a.dataMu.RUnlock()
		return st
	})
	trFooter := ui.NewMemo(func() loadMoreFooter {
		a.searchVer.Get()
		a.dataMu.RLock()
		st := loadMoreFooter{
			hasMore:     a.searchHasMore,
			loadingMore: a.searchLoadingMore,
			page:        a.searchPage,
		}
		a.dataMu.RUnlock()
		return st
	})

	// 结果区使用 DynamicOn(searchStatus) + ui.For 增量挂载：
	// 点击「加载更多」或新页到达时只增量追加新卡片/行并刷新底部按钮，绝不销毁重建已有几十张卡片。
	ui.DynamicOn(searchStatus.Get, func(st string) {
		switch {
		case st == "loading_playlists":
			ui.Dynamic(func() {
				mobEmptyState(iconPlaylist, "正在筛选多 P 歌单", "为你匹配高口碑分 P 歌单…", "", "", nil, a.mobilePalette())
			})
		case strings.HasPrefix(st, "err_playlists:"):
			msg := strings.TrimPrefix(st, "err_playlists:")
			ui.Dynamic(func() {
				mobEmptyState(iconPlaylist, "搜索出错", msg, "重试", "mob-search-pl-retry", func() {
					a.RunSearch(a.searchInput.Peek())
				}, a.mobilePalette())
			})
		case strings.HasPrefix(st, "empty_playlists_searched:"):
			kw := strings.TrimPrefix(st, "empty_playlists_searched:")
			ui.Dynamic(func() {
				mobEmptyState(iconPlaylist, "暂未找到相关歌单", fmt.Sprintf("未筛到与「%s」相关的多 P 歌单，可切到单曲查看全部视频", kw), "切到单曲", "mob-search-to-tracks", func() {
					a.SelectSearchMode(SearchModeTracks)
				}, a.mobilePalette())
			})
		case st == "empty_playlists":
			ui.Dynamic(func() {
				mobEmptyState(iconPlaylist, "单独搜索 B 站歌单", "输入歌手、曲风或场景，只看真实多 P 歌单", "", "", nil, a.mobilePalette())
			})
		case st == "ready_playlists":
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(0, 2)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("歌单结果 · %d 个", len(searchPlaylistItems.Get()))
				}).Style(style.FontSize(12.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }))
				clr := ui.ButtonBase().Key("mob-search-pl-reset").Style(
					style.Height(28),
					style.Padding(0, 8),
					style.Radius(14),
					style.HitSlop(6, 4),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				).FocusRing(false).Label("清除结果")
				clr.Children(func() {
					ui.Text("清除结果").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }), style.NoWrap(true))
				})
				clr.OnClick(func() {
					a.ClearSearch()
				})
			})
			ui.Box().Style(
				style.Width(style.Fill),
				style.Dynamic(func() style.Attr {
					return style.Columns(style.Repeat(gridDims.Get().cols, style.Fr(1)))
				}),
				style.Gap(10),
			).Children(func() {
				ui.For(searchPlaylistItems.Get, func(it bilibili.PlaylistItem) string {
					return it.BVID
				}, func(it bilibili.PlaylistItem) {
					a.renderMobilePlaylistCard(it, func() float32 { return gridDims.Get().coverH })
				})
			})
			ui.DynamicOn(plFooter.Get, func(ft loadMoreFooter) {
				if ft.hasMore {
					if ft.loadingMore {
						// 加载下一页时立刻展开 4 张轻量骨架卡片提供可继续下滑的缓冲空间，
						// 避免用户在底端继续下滑撞入 Android overscrollStretch 弹性锁死区；
						// 新页返回后原位平滑替换为真实歌单卡片。
						ui.Column().Style(style.Width(style.Fill), style.Gap(10), style.Padding(2, 0, 4, 0)).Children(func() {
							ui.Box().Style(
								style.Width(style.Fill),
								style.Dynamic(func() style.Attr {
									return style.Columns(style.Repeat(gridDims.Get().cols, style.Fr(1)))
								}),
								style.Gap(10),
							).Children(func() {
								for i := range 4 {
									a.renderMobilePlaylistSkeletonCard(i, func() float32 { return gridDims.Get().coverH })
								}
							})
							ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(4, 0)).Children(func() {
								ui.Text("正在筛选更多歌单…").Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
							})
						})
						return
					}
					ui.Dynamic(func() {
						mp := a.mobilePalette()
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(8, 0, 4, 0)).Children(func() {
							mobActionPill(nil, "加载更多歌单", mp.SurfaceRaised, mp.Text, 36).Key("mob-search-pl-more").OnClick(func() {
								a.LoadMoreSearch()
							})
						})
					})
				} else if ft.page > 1 {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(8, 0, 4, 0)).Children(func() {
						ui.Text("已加载全部相关歌单").Style(style.FontSize(12), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
					})
				}
			})
		case st == "loading":
			ui.Dynamic(func() {
				mobEmptyState(iconSearch, "正在搜索 B 站曲库", "为你匹配高清音频与原视频…", "", "", nil, a.mobilePalette())
			})
		case strings.HasPrefix(st, "err:"):
			msg := strings.TrimPrefix(st, "err:")
			ui.Dynamic(func() {
				mobEmptyState(iconSearch, "搜索出错", msg, "", "", nil, a.mobilePalette())
			})
		case strings.HasPrefix(st, "empty_searched:"):
			kw := strings.TrimPrefix(st, "empty_searched:")
			ui.Dynamic(func() {
				mobEmptyState(iconSearch, "未找到相关歌曲", fmt.Sprintf("没有找到与「%s」相关的视频，换个关键词试试", kw), "", "", nil, a.mobilePalette())
			})
		case st == "empty":
			ui.Dynamic(func() {
				mobEmptyState(iconSearch, "发现想听的音乐", "输入歌名、歌手，或粘贴 B 站视频链接", "", "", nil, a.mobilePalette())
			})
		default:
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(0, 2)).Children(func() {
				ui.Text(func() string {
					return fmt.Sprintf("搜索结果 · %d 首", len(searchTrackItems.Get()))
				}).Style(style.FontSize(12.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }))
				clr := ui.ButtonBase().Key("mob-search-reset").Style(
					style.Height(28),
					style.Padding(0, 8),
					style.Radius(14),
					style.HitSlop(6, 4),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				).FocusRing(false).Label("清除结果")
				clr.Children(func() {
					ui.Text("清除结果").Style(style.FontSize(12), style.FontWeight(500), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }), style.NoWrap(true))
				})
				clr.OnClick(func() {
					a.ClearSearch()
				})
			})

			getSearchTracks := func() []bilibili.Track {
				a.dataMu.RLock()
				res := append([]bilibili.Track(nil), a.searchResults...)
				a.dataMu.RUnlock()
				return res
			}
			ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
				ui.For(searchTrackItems.Get, func(it indexedTrack) string {
					return fmt.Sprintf("%d:%s", it.Index, it.Track.Key())
				}, func(it indexedTrack) {
					a.renderMobileTrackRow(getSearchTracks, it.Index, it.Track, "", false)
				})
			})
			ui.DynamicOn(trFooter.Get, func(ft loadMoreFooter) {
				if ft.hasMore {
					if ft.loadingMore {
						ui.Column().Style(style.Width(style.Fill), style.Gap(2), style.Padding(2, 0, 4, 0)).Children(func() {
							for i := range 4 {
								a.renderMobileTrackSkeletonRow(i)
							}
							ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(6, 0, 4, 0)).Children(func() {
								ui.Text("正在加载…").Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
							})
						})
						return
					}
					ui.Dynamic(func() {
						mp := a.mobilePalette()
						ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(8, 0, 4, 0)).Children(func() {
							mobActionPill(nil, "加载更多", mp.SurfaceRaised, mp.Text, 36).Key("mob-search-tr-more").OnClick(func() {
								a.LoadMoreSearch()
							})
						})
					})
				} else if ft.page > 1 {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(8, 0, 4, 0)).Children(func() {
						ui.Text("已显示全部结果").Style(style.FontSize(12), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }))
					})
				}
			})
		}
	})
}

// ---------------------------------------------------------------------------
// 音乐库（单行横向滚动胶囊标签 + 统一空态 + 抽屉新建歌单）
// ---------------------------------------------------------------------------

func (a *App) renderMobileLibraryPage() {
	libTab := func() int {
		switch a.page.Get() {
		case PageFavorites:
			return 0
		case PageBiliFolders:
			return 1
		case PagePlaylist:
			return 2
		case PageDownloads:
			return 3
		case PageHistory:
			return 4
		default:
			return a.mobileLibTab.Get()
		}
	}

	// 顶栏（标题 + 账号头像 / 登录按钮）
	ui.Dynamic(func() {
		a.accountVer.Get()
		a.coverVer.Get()
		mp := a.mobilePalette()
		curTab := libTab()

		a.dataMu.RLock()
		user := a.user
		a.dataMu.RUnlock()

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
			ui.Text("音乐库").Style(style.FontSize(24), style.FontWeight(800), style.LetterSpacing(-0.4), style.TextColor(mp.Text))
			if user != nil {
				var avatarBmp *ui.Bitmap
				if user.Avatar != "" {
					avatarBmp, _ = a.getCover(user.Avatar)
				}
				ui.Row().Style(style.Height(32), style.Padding(0, 10, 0, 5), style.Radius(16), style.Background(mp.SurfaceRaised), style.Align(style.Center), style.Gap(6)).Children(func() {
					ui.Box().Style(style.Width(22), style.Height(22), style.Radius(11), style.Background(mp.Surface), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						if avatarBmp != nil {
							ui.Image(avatarBmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(11))
						} else {
							ui.Icon(iconUser).Style(style.Width(12), style.Height(12), style.TextColor(mp.Accent))
						}
					})
					ui.Text(user.Name).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.MaxWidth(120))
				})
			} else if curTab != 1 {
				mobActionPill(iconUser, "登录 B 站", mp.SurfaceRaised, mp.Text, 32).Key("mob-lib-login").OnClick(func() {
					a.OpenLoginModal()
				})
			}
		})
	})

	// 严格单行横向滚动胶囊导航
	tabs := []struct {
		idx   int
		label string
	}{
		{0, "我喜欢"},
		{1, "B站收藏"},
		{2, "歌单"},
		{3, "离线"},
		{4, "历史"},
	}
	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Padding(6, 0), style.Gap(8)).Key("mob-lib-tabs").Children(func() {
		ui.Dynamic(func() {
			mp := a.mobilePalette()
			curTab := libTab()
			for _, t := range tabs {
				tab := t
				mobChip(tab.label, curTab == tab.idx, mp).Key(fmt.Sprintf("mob-lib-tab-%d", tab.idx)).OnClick(func() {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					a.selectMobileLibraryTab(tab.idx)
				})
			}
		})
	})

	ui.Dynamic(func() {
		mp := a.mobilePalette()
		switch libTab() {
		case 0:
			a.libraryVer.Get()
			favs := a.store.Favorites()
			if len(favs) == 0 {
				mobEmptyState(iconHeart, "还没有喜欢的音乐", "在播放页点亮红心，即可将心仪歌曲收藏到这里", "", "", nil, mp)
				return
			}
			a.renderMobileCollectionHeader(mp, "我喜欢的音乐", fmt.Sprintf("共 %d 首", len(favs)), favs, "mob-fav-all")
			a.renderMobileTrackList(mp, favs, "")
		case 1:
			a.renderMobileBiliFolders()
		case 2:
			a.renderMobilePlaylists()
		case 3:
			a.renderMobileDownloads()
		case 4:
			a.libraryVer.Get()
			hist := a.store.History()
			if len(hist) == 0 {
				mobEmptyState(iconHistory, "暂无播放记录", "去发现页挑一首歌开始听吧", "", "", nil, mp)
				return
			}
			a.renderMobileCollectionHeader(mp, "最近播放", fmt.Sprintf("共 %d 首", len(hist)), hist, "mob-hist-all")
			a.renderMobileTrackList(mp, hist, "")
		}
	})
}

func (a *App) renderMobileCollectionHeader(mp mobilePalette, title, sub string, tracks []bilibili.Track, btnKey string) {
	ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(17), style.FontWeight(700), style.TextColor(mp.Text), style.SingleLine(true))
			ui.Text(sub).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.SingleLine(true))
		})
		if len(tracks) > 0 {
			btn := mobActionPill(iconPlay, "播放全部", mp.AccentSolid, colorWhite, 34).OnClick(func() {
				a.player.PlayQueue(tracks, 0)
			})
			if btnKey != "" {
				btn.Key(btnKey)
			}
		}
	})
}

func (a *App) renderMobileBiliFolders() {
	a.accountVer.Get()
	mp := a.mobilePalette()

	a.dataMu.RLock()
	user := a.user
	folders := append([]bilibili.Folder(nil), a.biliFolders...)
	collected := append([]bilibili.Folder(nil), a.biliCollected...)
	tab := a.biliFolderTab
	activeID := a.activeFolderID
	activeName := a.activeFolderName
	activeList := append([]bilibili.Track(nil), a.activeFolderList...)
	activeMore := a.activeFolderMore
	activeLoad := a.activeFolderLoad
	toView := append([]bilibili.Track(nil), a.toViewTracks...)
	a.dataMu.RUnlock()

	if user == nil {
		mobEmptyState(iconFolder, "同步你的 B 站收藏夹与合集", "支持扫码或 Cookie 登录，解锁收藏与高音质", "立即登录", "mob-fld-login", func() {
			a.OpenLoginModal()
		}, mp)
		return
	}

	subLabels := []string{
		fmt.Sprintf("收藏夹 (%d)", len(folders)),
		fmt.Sprintf("订阅合集 (%d)", len(collected)),
		fmt.Sprintf("稍后再看 (%d)", len(toView)),
	}
	mobSegmentedControl("mob-bf-tab", subLabels, func() int {
		a.accountVer.Get()
		a.dataMu.RLock()
		t := a.biliFolderTab
		a.dataMu.RUnlock()
		return t
	}, a.mobilePalette, func(idx int) {
		a.dataMu.Lock()
		a.biliFolderTab = idx
		a.activeFolderID = 0
		a.activeFolderName = ""
		a.activeFolderList = nil
		a.activeFolderMore = false
		a.dataMu.Unlock()
		bumpSig(a.accountVer)
		if idx == 0 && len(folders) > 0 {
			a.LoadBiliFolder(folders[0].ID, folders[0].Title, false, true)
		} else if idx == 1 && len(collected) > 0 {
			a.LoadBiliFolder(collected[0].ID, collected[0].Title, collected[0].IsSeason, true)
		}
	})

	if tab == 2 {
		if len(toView) == 0 {
			mobEmptyState(iconHistory, "稍后再看是空的", "在 B 站加入稍后再看的视频会出现在这里", "", "", nil, mp)
			return
		}
		a.renderMobileCollectionHeader(mp, "稍后再看", fmt.Sprintf("共 %d 首", len(toView)), toView, "mob-toview-all")
		a.renderMobileTrackList(mp, toView, "")
		return
	}

	list := folders
	if tab == 1 {
		list = collected
	}
	if len(list) == 0 {
		mobEmptyState(iconFolder, "该分类下暂无内容", "", "", "", nil, mp)
		return
	}

	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Padding(6, 0), style.Gap(8)).Key(fmt.Sprintf("mob-fld-strip-%d", tab)).Children(func() {
		for _, f := range list {
			folder := f
			lbl := fmt.Sprintf("%s (%d)", folder.Title, folder.MediaCount)
			mobChip(lbl, folder.ID == activeID, mp).Key(fmt.Sprintf("mob-fld-%d", folder.ID)).OnClick(func() {
				a.LoadBiliFolder(folder.ID, folder.Title, folder.IsSeason, true)
			})
		}
	})

	if activeName != "" {
		a.renderMobileCollectionHeader(mp, activeName, fmt.Sprintf("已加载 %d 首", len(activeList)), activeList, "mob-fld-play")
	}
	if activeLoad && len(activeList) == 0 {
		mobEmptyState(iconRefresh, "正在加载曲目列表…", "", "", "", nil, mp)
		return
	}
	a.renderMobileTrackList(mp, activeList, "")
	if activeMore {
		ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center), style.Padding(6, 0, 0, 0)).Children(func() {
			lbl := "加载下一页"
			if activeLoad {
				lbl = "正在加载…"
			}
			mobActionPill(nil, lbl, mp.SurfaceRaised, mp.Text, 36).Key("mob-fld-more").OnClick(func() {
				a.LoadBiliFolder(activeID, activeName, false, false)
			})
		})
	}
}

func (a *App) renderMobilePlaylists() {
	a.libraryVer.Get()
	selID := a.selectedPlaylist.Get()
	mp := a.mobilePalette()

	pls := a.store.Playlists()
	if len(pls) == 0 {
		ui.Column().Style(style.Width(style.Fill), style.Padding(44, 24, 32, 24), style.Align(style.Center), style.Gap(10)).Children(func() {
			ui.Box().Style(style.Width(56), style.Height(56), style.Radius(28), style.Background(mp.SurfaceRaised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(iconPlaylist).Style(style.Width(24), style.Height(24), style.TextColor(mp.TextSub))
			})
			ui.Text("还没有自建歌单").Style(style.FontSize(15.5), style.FontWeight(700), style.TextColor(mp.Text), style.TextAlign(style.Center))
			ui.Text("创建专属歌单，或从网易云 / QQ 音乐等平台直接导入").Style(style.FontSize(12.5), style.TextColor(mp.TextSub), style.TextAlign(style.Center), style.MaxWidth(292))
			ui.Row().Style(style.Padding(6, 0, 0, 0), style.Gap(10), style.Align(style.Center)).Children(func() {
				mobActionPill(iconImport, "导入歌单", mp.Accent, colorWhite, 38).Key("mob-pl-empty-import").OnClick(func() {
					a.OpenImportPage()
				})
				mobActionPill(iconPlus, "新建歌单", mp.SurfaceRaised, mp.Text, 38).Key("mob-pl-empty-new").OnClick(func() {
					a.mobileNewPlSheetOpen.Set(true)
				})
			})
		})
		return
	}

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Textf("自建歌单 (%d)", len(pls)).Style(style.FontSize(17), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(mp.Text))
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			mobActionPill(iconImport, "导入歌单", mp.AccentSoft, mp.Accent, 32).Key("mob-pl-import").OnClick(func() {
				a.OpenImportPage()
			})
			mobActionPill(iconPlus, "新建歌单", mp.SurfaceRaised, mp.Text, 32).Key("mob-pl-new").OnClick(func() {
				a.mobileNewPlSheetOpen.Set(true)
			})
		})
	})

	pl := pls[0]
	for _, p := range pls {
		if p.ID == selID {
			pl = p
			break
		}
	}

	ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Padding(6, 0), style.Gap(8)).Key("mob-pl-strip").Children(func() {
		for _, item := range pls {
			cur := item
			lbl := fmt.Sprintf("%s (%d)", cur.Name, len(cur.Tracks))
			mobChip(lbl, cur.ID == pl.ID, mp).Key("mob-pl-chip-" + cur.ID).OnClick(func() {
				a.selectedPlaylist.Set(cur.ID)
			})
		}
	})

	ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(pl.Name).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(mp.Text), style.SingleLine(true))
			ui.Textf("共 %d 首", len(pl.Tracks)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub))
		})
		ui.Row().Style(style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			if len(pl.Tracks) > 0 {
				mobActionPill(iconPlay, "播放全部", mp.AccentSolid, colorWhite, 34).Key("mob-pl-playall").OnClick(func() {
					a.player.PlayQueue(pl.Tracks, 0)
				})
			}
			mobCircleIconBtn(iconEdit, 15, 36, mp.Text, mp.SurfaceRaised, "重命名歌单").Key("mob-pl-rename").OnClick(func() {
				a.openRenamePlaylist(pl)
			})
			plCopy := pl
			mobCircleIconBtn(iconTrash, 15, 36, mp.Danger, mp.Danger.Alpha(0.12), "删除歌单").Key("mob-pl-delete").OnClick(func() {
				a.openMobileConfirmSheet(
					"删除歌单",
					fmt.Sprintf("确定永久删除歌单「%s」（共 %d 首）吗？此操作无法撤销。", plCopy.Name, len(plCopy.Tracks)),
					"确认删除",
					true,
					func() {
						_ = a.store.DeletePlaylist(plCopy.ID)
						if a.selectedPlaylist.Peek() == plCopy.ID {
							a.selectedPlaylist.Set("")
						}
						bumpSig(a.libraryVer)
						a.showToast("已删除歌单")
					},
				)
			})
		})
	})

	if len(pl.Tracks) == 0 {
		mobEmptyState(iconPlaylist, "歌单还是空的", "点击任意歌曲右侧 ⋯ 即可添加到此歌单", "", "", nil, mp)
		return
	}
	a.renderMobileTrackList(mp, pl.Tracks, pl.ID)
}

func (a *App) renderMobileDownloads() {
	a.cacheVer.Get()
	mp := a.mobilePalette()
	if a.cacheMgr == nil {
		return
	}
	pinned := a.cacheMgr.ListPinned()
	tracks := make([]bilibili.Track, 0, len(pinned))
	var totalBytes int64
	for _, it := range pinned {
		tracks = append(tracks, it.Track)
		totalBytes += it.SizeBytes
	}

	if len(pinned) == 0 {
		mobEmptyState(iconDownload, "还没有离线下载的歌曲", "在歌曲菜单或播放页选择离线下载，即可永久保存到本地离线播放", "", "", nil, mp)
		return
	}

	a.renderMobileCollectionHeader(
		mp,
		"离线下载",
		fmt.Sprintf("共 %d 首 · 占用 %s · 无网可播", len(pinned), formatBytes(totalBytes)),
		tracks,
		"mob-dl-all",
	)

	card := ui.Column().Style(
		style.Width(style.Fill),
		mobCardStyle(mp, 14),
	).Dividers(style.Rule{Width: 0.5, Color: mp.Hairline})
	card.Children(func() {
		for i, item := range pinned {
			idx := i
			it := item
			tr := it.Track
			isCurrent := ui.NewMemo(func() bool {
				a.playerVer.Get()
				return isCurrentTrack(a.player.Snapshot().Track, tr)
			})
			isPlaying := ui.NewMemo(func() bool {
				a.playerVer.Get()
				return a.player.Snapshot().Playing
			})
			getBmp := func() *ui.Bitmap {
				a.coverVer.Get()
				bmp, _ := a.getCover(tr.CoverURL)
				return bmp
			}

			row := ui.Row().Key(fmt.Sprintf("mob-dl-%d-%s", idx, tr.Key())).Style(
				style.Width(style.Fill),
				style.Padding(10, 12),
				style.Background(func() style.Color {
					if isCurrent.Get() {
						return mp.AccentSoft
					}
					return style.Transparent
				}),
				style.Align(style.Center),
				style.Gap(10),
				style.Cursor(style.CursorPointer),
			)
			row.Children(func() {
				ui.Box().Style(style.Width(54), style.Height(38)).Children(func() {
					renderFadeCoverWithPlaceholder(getBmp, 16, func() style.Color { return mp.TextMuted }, func() style.Color { return mp.SurfaceRaised }, style.Radius(8))
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
						ui.Show(isCurrent.Get, func() {
							ui.Box().Style(style.NoShrink(true)).Label(func() string {
								if isPlaying.Get() {
									return "正在播放"
								}
								return "当前已暂停"
							}).Children(func() {
								ui.Icon(iconEqualizer).Style(style.Width(12), style.Height(12), style.TextColor(func() style.Color {
									if isPlaying.Get() {
										return mp.Accent
									}
									return mp.Accent.Alpha(0.55)
								}))
							})
						})
						ui.Text(func() string { return a.trackTitle(tr) }).Style(
							style.FontSize(14),
							style.FontWeight(600),
							style.TextColor(func() style.Color {
								if isCurrent.Get() {
									return mp.Accent
								}
								return mp.Text
							}),
							style.SingleLine(true),
							style.Grow(1),
							style.MinWidth(0),
						)
					})
					ui.Text(func() string {
						meta := fmt.Sprintf("%s · %s · %s", a.trackArtist(tr), formatBytes(it.SizeBytes), formatSeconds(tr.Duration))
						if it.QualityLabel != "" {
							meta = fmt.Sprintf("%s · %s", it.QualityLabel, meta)
						}
						return meta
					}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.SingleLine(true))
				})
				mobCircleIconBtn(iconTrash, 15, 36, mp.TextSub, style.Transparent, "删除离线文件").Key(fmt.Sprintf("mob-dl-del-%d-%s", idx, tr.Key())).OnClick(func() {
					a.openMobileConfirmSheet(
						"删除离线文件",
						fmt.Sprintf("确定删除「%s」的本地离线音频（%s）吗？", a.resolveTrackDisplayRaw(tr).Title, formatBytes(it.SizeBytes)),
						"确认删除",
						true,
						func() {
							_ = a.cacheMgr.DeletePinned(tr.Key())
							bumpSig(a.cacheVer)
							a.showToast("已删除离线下载")
						},
					)
				})
			})
			row.OnClick(func() {
				a.player.PlayQueue(tracks, idx)
			})
			row.OnLongPress(func() {
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				a.openMobileTrackActionSheet(tr, "", false, func() {
					a.player.PlayQueue(tracks, idx)
				})
			})
		}
	})
}

// ---------------------------------------------------------------------------
// 视频详情页（多 P / 合集展开）
// ---------------------------------------------------------------------------

func (a *App) renderMobileVideoDetailPage() {
	ui.Dynamic(func() {
		a.detailVer.Get()
		mp := a.mobilePalette()

		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center)).Children(func() {
			mobActionPill(nil, "← 返回", mp.SurfaceRaised, mp.Text, 32).Key("mob-detail-back").OnClick(func() {
				if a.prevPage != "" && a.prevPage != PageVideoDetail {
					a.page.Set(a.prevPage)
				} else {
					a.page.Set(PageDiscover)
				}
			})
		})

		a.dataMu.RLock()
		d := a.detail
		loading := a.detailLoading
		errMsg := a.detailErr
		a.dataMu.RUnlock()

		if loading {
			mobEmptyState(iconRefresh, "正在解析分 P 与合集…", "", "", "", nil, mp)
			return
		}
		if errMsg != "" || d == nil {
			mobEmptyState(iconClose, "加载失败", errMsg, "", "", nil, mp)
			return
		}

		tracks := d.ToTracks()
		getBmp := func() *ui.Bitmap {
			a.coverVer.Get()
			bmp, _ := a.getCover(d.CoverURL)
			return bmp
		}

		ui.Column().Style(style.Width(style.Fill), style.Padding(14), style.Gap(14), mobCardStyle(mp, 16)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(12), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(112), style.Height(72)).Children(func() {
					renderFadeCoverWithPlaceholder(getBmp, 22, func() style.Color { return mp.TextMuted }, func() style.Color { return mp.SurfaceRaised }, style.Radius(10))
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(4)).Children(func() {
					ui.Text(d.Title).Selectable().Style(style.FontSize(15), style.FontWeight(700), style.TextColor(mp.Text), style.MaxLines(2))
					ui.Textf("%s · 共 %dP", d.Artist, len(tracks)).Selectable().Style(style.FontSize(12), style.TextColor(mp.TextSub), style.SingleLine(true))
				})
			})
			ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Gap(8)).Children(func() {
				mobActionPill(iconPlay, "播放全部", mp.Accent, colorWhite, 34).Key("mob-detail-play").OnClick(func() {
					a.player.PlayQueue(tracks, 0)
				})
				mobActionPill(nil, "看原视频", mp.SurfaceRaised, mp.Text, 34).Key("mob-detail-mv").OnClick(func() {
					a.player.PlayQueue(tracks, 0)
					a.nowPlayingOpen.Set(true)
					a.setVideoModeWithWindow(player.VideoCover)
				})
				mobActionPill(iconPlus, "存为歌单", mp.SurfaceRaised, mp.Text, 34).Key("mob-detail-savepl").OnClick(func() {
					pl, err := a.store.CreatePlaylist(d.Title, tracks)
					if err == nil {
						bumpSig(a.libraryVer)
						a.showToast("已保存为本地歌单：" + pl.Name)
					}
				})
				if videoURL := bilibiliVideoURL(d.BVID, 1); videoURL != "" {
					mobActionPill(iconCopy, "复制 B 站链接", mp.SurfaceRaised, mp.Text, 34).Key("mob-detail-copy-link").OnClick(func() {
						a.copyTextWithToast(videoURL, "已复制视频链接")
					})
					if nativeShareSupported {
						mobActionPill(iconShare, "分享…", mp.SurfaceRaised, mp.Text, 34).Key("mob-detail-share").OnClick(func() {
							shareText := d.Title
							if d.Artist != "" {
								shareText += " - " + d.Artist
							}
							a.ShareContent(d.Title, shareText, videoURL)
						})
					}
				}
			})
		})

		mobSectionHeader(fmt.Sprintf("分 P 曲目列表 (%d)", len(tracks)), mp)
		a.renderMobileTrackList(mp, tracks, "")

		if d.Season != nil && len(d.Season.Episodes) > 0 {
			mobSectionHeader(fmt.Sprintf("所属合集 · %s (%d)", d.Season.Title, len(d.Season.Episodes)), mp)
			seasonTracks := make([]bilibili.Track, 0, len(d.Season.Episodes))
			for _, ep := range d.Season.Episodes {
				seasonTracks = append(seasonTracks, bilibili.Track{
					BVID:       ep.BVID,
					AID:        ep.AID,
					CID:        ep.CID,
					Title:      ep.Title,
					Artist:     d.Artist,
					ArtistMID:  d.ArtistMID,
					CoverURL:   ep.CoverURL,
					Duration:   ep.Duration,
					Page:       1,
					TotalPages: 1,
					Source:     d.Season.Title,
				})
			}
			a.renderMobileTrackList(mp, seasonTracks, "")
		}
	})
}

// ---------------------------------------------------------------------------
// 移动端曲目列表（16:10 缩略图 + 角标分 P + 超宽歌名空间）
// ---------------------------------------------------------------------------

func (a *App) renderMobileTrackList(_ mobilePalette, tracks []bilibili.Track, localPlaylistID string) {
	isDetailPage := a.page.Peek() == PageVideoDetail
	getTracks := func() []bilibili.Track { return tracks }
	ui.Column().Style(style.Width(style.Fill), style.Gap(2)).Children(func() {
		for i, item := range tracks {
			a.renderMobileTrackRow(getTracks, i, item, localPlaylistID, isDetailPage)
		}
	})
}

func (a *App) renderMobileTrackRow(getTracks func() []bilibili.Track, idx int, tr bilibili.Track, localPlaylistID string, isDetailPage bool) {
	hasMultiP := ui.NewMemo(func() bool {
		if isDetailPage {
			return false
		}
		p := a.trackTotalPages(tr)
		return p > 1 || (p == 0 && tr.Duration >= 10*60)
	})

	isCurrent := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return isCurrentTrack(a.player.Snapshot().Track, tr)
	})
	isPlaying := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return a.player.Snapshot().Playing
	})
	isLiked := ui.NewMemo(func() bool {
		a.libraryVer.Get()
		return a.store.IsFavoriteTrack(tr)
	})
	type trackDLBadge struct {
		busy   bool
		pct    int
		pinned bool
	}
	dlBadge := ui.NewMemo(func() trackDLBadge {
		a.cacheVer.Get()
		if pct, busy := a.downloadPct(tr.Key()); busy {
			return trackDLBadge{busy: true, pct: pct}
		}
		if a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key()) {
			return trackDLBadge{pinned: true}
		}
		return trackDLBadge{}
	})

	openSheet := func() {
		a.openMobileTrackActionSheet(tr, localPlaylistID, isDetailPage, func() {
			if list := getTracks(); idx >= 0 && idx < len(list) {
				a.player.PlayQueue(list, idx)
				return
			}
			a.player.PlayQueue([]bilibili.Track{tr}, 0)
		})
	}

	row := ui.Row().Key(fmt.Sprintf("mtr-%d-%s", idx, tr.Key())).Style(
		style.Width(style.Fill),
		style.Padding(8, 4, 8, 6),
		style.Radius(12),
		style.Background(func() style.Color {
			if isCurrent.Get() {
				return a.mobilePalette().AccentSoft
			}
			return style.Transparent
		}),
		style.Align(style.Center),
		style.Gap(10),
		style.Cursor(style.CursorPointer),
	)
	row.Children(func() {
		thumb := ui.ButtonBase().Key(fmt.Sprintf("mtr-th-%d-%s", idx, tr.Key())).Style(
			style.Width(58),
			style.Height(42),
			style.NoShrink(true),
			style.Cursor(style.CursorPointer),
		).FocusRing(false).Label(func() string {
			if hasMultiP.Get() {
				return "展开视频分 P"
			}
			return "播放 " + a.trackTitle(tr)
		})
		thumb.Children(func() {
			a.renderFixedCover(
				tr.CoverURL,
				16,
				func() style.Color { return a.mobilePalette().TextMuted },
				func() style.Color { return a.mobilePalette().SurfaceRaised },
				style.Radius(8),
			)
			ui.Show(hasMultiP.Get, func() {
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Right(3),
					style.Bottom(3),
					style.Padding(1, 4),
					style.Radius(4),
					style.Background(style.RGBA(0, 0, 0, 0.72)),
				).PassThrough(true).Children(func() {
					ui.Text(func() string {
						if p := a.trackTotalPages(tr); p > 1 {
							return fmt.Sprintf("%dP", p)
						}
						return "分P"
					}).Style(style.FontSize(9.5), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(colorWhite), style.NoWrap(true))
				})
			})
		})
		thumb.OnClick(func() {
			p := a.peekTrackTotalPages(tr)
			if !isDetailPage && (p > 1 || (p == 0 && tr.Duration >= 10*60)) {
				a.OpenVideoDetail(tr.BVID)
			} else if list := getTracks(); idx >= 0 && idx < len(list) {
				a.player.PlayQueue(list, idx)
			}
		})

		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
				ui.Show(isCurrent.Get, func() {
					ui.Box().Style(style.NoShrink(true)).Label(func() string {
						if isPlaying.Get() {
							return "正在播放"
						}
						return "当前已暂停"
					}).Children(func() {
						ui.Icon(iconEqualizer).Style(style.Width(12), style.Height(12), style.TextColor(func() style.Color {
							accent := a.mobilePalette().Accent
							if isPlaying.Get() {
								return accent
							}
							return accent.Alpha(0.55)
						}))
					})
				})
				ui.Text(func() string { return a.trackTitle(tr) }).Style(
					style.FontSize(14),
					style.FontWeight(600),
					style.TextColor(func() style.Color {
						mp := a.mobilePalette()
						if isCurrent.Get() {
							return mp.Accent
						}
						return mp.Text
					}),
					style.SingleLine(true),
					style.Grow(1),
					style.MinWidth(0),
				)
			})
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(5)).Children(func() {
				ui.Show(isLiked.Get, func() {
					ui.Box().Style(style.NoShrink(true)).PassThrough(true).Children(func() {
						ui.Icon(iconHeartFill).Style(style.Width(11), style.Height(11), style.TextColor(func() style.Color {
							return a.mobilePalette().Accent
						}))
					})
				})
				ui.DynamicOn(dlBadge.Get, func(dl trackDLBadge) {
					if dl.busy {
						ui.Box().Style(
							style.Padding(1, 5),
							style.Radius(4),
							style.Background(func() style.Color { return a.mobilePalette().AccentSoft }),
							style.NoShrink(true),
						).PassThrough(true).Children(func() {
							ui.Textf("%d%%", dl.pct).Style(
								style.FontSize(10.5),
								style.FontWeight(700),
								style.FontFeatures("tnum"),
								style.TextColor(func() style.Color { return a.mobilePalette().Accent }),
								style.NoWrap(true),
							)
						})
					} else if dl.pinned {
						ui.Box().Style(style.NoShrink(true)).PassThrough(true).Children(func() {
							ui.Icon(iconCheckCircle).Style(style.Width(11.5), style.Height(11.5), style.TextColor(func() style.Color {
								return a.mobilePalette().Accent
							}))
						})
					}
				})
				ui.Text(func() string {
					sub := a.trackSubtitle(tr)
					if tr.Duration > 0 {
						sub = fmt.Sprintf("%s · %s", sub, formatSeconds(tr.Duration))
					}
					return sub
				}).Style(
					style.FontSize(12),
					style.FontFeatures("tnum"),
					style.TextColor(func() style.Color { return a.mobilePalette().TextSub }),
					style.SingleLine(true),
					style.Grow(1),
					style.MinWidth(0),
				)
			})
		})

		moreBtn := ui.ButtonBase().Key(fmt.Sprintf("mtr-more-%d-%s", idx, tr.Key())).Style(
			style.Width(44),
			style.Height(44),
			style.Radius(22),
			style.NoShrink(true),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Cursor(style.CursorPointer),
			style.Dynamic(func() style.Attr {
				return style.Pressed(style.Scale(0.90), style.Background(a.mobilePalette().SurfaceRaised))
			}),
			ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
		).FocusRing(false).Label("更多操作").Tooltip("更多操作")
		moreBtn.Children(func() {
			ui.Icon(iconMore).Style(style.Width(18), style.Height(18), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }))
		})
		moreBtn.OnClick(openSheet)
	})
	row.OnClick(func() {
		if list := getTracks(); idx >= 0 && idx < len(list) {
			a.player.PlayQueue(list, idx)
		}
	})
	row.OnLongPress(func() {
		if runtime.GOOS == "android" || runtime.GOOS == "ios" {
			mygo.Haptics.Selection()
		}
		openSheet()
	})
}

// ---------------------------------------------------------------------------
// 移动端专属二级原生设置页（一级概览 + 五大二级子页）
// ---------------------------------------------------------------------------

func mobSettingsFooter(text string, mp mobilePalette) {
	ui.Text(text).Style(style.FontSize(12), style.LineHeight(1.6), style.TextColor(mp.TextMuted), style.Padding(0, 12))
}

func mobIndentedDivider(leftInset float32, mp mobilePalette) {
	ui.Box().Style(style.Width(style.Fill), style.Padding(0, 0, 0, leftInset)).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(mp.Hairline))
	})
}

func (a *App) renderMobileSettingsPage() {
	ui.DynamicOn(a.mobileSettingsSub.Get, func(sub string) {
		if sub != "" {
			a.renderMobileSettingsSubPage()
			return
		}
		a.renderMobileSettingsOverview()
	})
}

func (a *App) renderMobileSettingsOverview() {
	ui.Dynamic(func() {
		a.accountVer.Get()
		a.coverVer.Get()
		a.libraryVer.Get()
		a.cacheVer.Get()
		a.webdavVer.Get()
		a.updateVer.Get()
		mp := a.mobilePalette()
		themePref := a.themePref.Get()
		autoSync := a.webdavAutoSync.Get()

		a.dataMu.RLock()
		user := a.user
		a.dataMu.RUnlock()

		ui.Text("设置").Style(style.FontSize(24), style.FontWeight(800), style.LetterSpacing(-0.4), style.TextColor(mp.Text))

		// 1. B 站账号置顶卡片
		ui.Row().Style(
			style.Width(style.Fill),
			style.Padding(14, 16),
			style.Justify(style.SpaceBetween),
			style.Align(style.Center),
			style.Gap(12),
			mobCardStyle(mp, 16),
		).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(12)).Children(func() {
				var avatarBmp *ui.Bitmap
				if user != nil && user.Avatar != "" {
					avatarBmp, _ = a.getCover(user.Avatar)
				}
				avatarEdge := style.RGBA(255, 255, 255, 0.10)
				if !mp.Dark {
					avatarEdge = style.RGBA(15, 23, 42, 0.08)
				}
				ui.Box().Key("mob-set-avatar").Style(style.Width(52), style.Height(52),
					style.Radius(26),
					style.Background(mp.SurfaceRaised),
					style.BorderWidth(1),
					style.BorderColor(avatarEdge),
					style.Align(style.Center),
					style.Justify(style.Center),
				).Children(func() {
					if avatarBmp != nil {
						ui.Image(avatarBmp).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(26))
					} else {
						col := mp.TextSub
						if user != nil {
							col = mp.Accent
						}
						ui.Icon(iconUser).Style(style.Width(24), style.Height(24), style.TextColor(col))
					}
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
					if user != nil {
						ui.Text(user.Name).Style(style.FontSize(16), style.FontWeight(700), style.TextColor(mp.Text), style.SingleLine(true))
						sub := "已启用收藏夹同步与高音质"
						if user.VIPLabel != "" {
							sub = user.VIPLabel + " · 收藏夹同步与高音质"
						}
						ui.Text(sub).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true))
					} else {
						ui.Text("B 站账号 · 游客模式").Style(style.FontSize(15.5), style.FontWeight(700), style.TextColor(mp.Text), style.SingleLine(true))
						ui.Text("登录后同步收藏夹并解锁高音质").Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true))
					}
				})
			})
			if user != nil {
				b := ui.ButtonBase().Key("mob-set-logout").Style(
					style.Height(30),
					style.Padding(0, 12),
					style.Radius(15),
					style.HitSlop(4),
					style.Background(mp.SurfaceRaised),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				).FocusRing(false).Label("退出登录")
				b.Children(func() {
					ui.Text("退出登录").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.Danger), style.NoWrap(true))
				})
				b.OnClick(func() {
					a.Logout()
				})
			} else {
				mobActionPill(nil, "登录 B 站", mp.Accent, colorWhite, 32).Key("mob-set-login").OnClick(func() {
					a.OpenLoginModal()
				})
			}
		})

		// 2. 分组一级设置菜单
		themeSummary := "深色主题"
		switch themePref {
		case "light":
			themeSummary = "浅色主题"
		case "system":
			themeSummary = "跟随系统"
		}

		qualSummary := "自动最高"
		switch a.store.AudioQualityPref() {
		case bilibili.AudioQuality192K:
			qualSummary = "192K 高品质"
		case bilibili.AudioQuality132K:
			qualSummary = "132K 标准"
		case bilibili.AudioQuality64K:
			qualSummary = "64K 流畅"
		}

		cacheSummary := formatBytes(a.store.CacheMaxMB() * 1024 * 1024)
		if a.cacheMgr != nil {
			st := a.cacheMgr.Stats()
			cacheSummary = fmt.Sprintf("%s / %s", formatBytes(st.TempBytes), formatBytes(st.MaxBytes))
		}

		wdCfg := a.store.WebDAVConfig()
		wdSummary := "未配置"
		if wdCfg.Configured() {
			if autoSync {
				wdSummary = "自动同步已开"
			} else {
				wdSummary = "已配置"
			}
		}

		type settingsNavItem struct {
			id      string
			icon    *ui.SVG
			tint    style.Color
			title   string
			summary string
		}

		renderNavGroup := func(header string, items []settingsNavItem) {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				if header != "" {
					ui.Text(header).Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
				}
				ui.Column().Style(style.Width(style.Fill), style.Overflow(style.Clip), mobCardStyle(mp, 16)).Children(func() {
					for idx, item := range items {
						it := item
						if idx > 0 {
							mobIndentedDivider(58, mp)
						}
						row := ui.Row().Key("mob-set-nav-"+it.id).Style(
							style.Width(style.Fill),
							style.Height(54),
							style.Padding(0, 14, 0, 14),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
							style.Gap(12),
							style.Cursor(style.CursorPointer),
							style.Pressed(style.Background(mp.SurfaceRaised)),
						).Role(ui.RoleButton).Label(it.title)
						row.Children(func() {
							ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(12)).Children(func() {
								ui.Box().Style(style.Width(30), style.Height(30), style.Radius(8), style.Background(it.tint.Alpha(0.15)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
									ui.Icon(it.icon).Style(style.Width(16), style.Height(16), style.TextColor(it.tint))
								})
								ui.Text(it.title).Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true))
							})
							ui.Row().Style(style.Align(style.Center), style.Gap(4)).Children(func() {
								ui.Text(it.summary).Style(style.FontSize(12.5), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.NoWrap(true))
								ui.Icon(iconChevronRight).Style(style.Width(15), style.Height(15), style.TextColor(mp.TextMuted))
							})
						})
						row.OnClick(func() {
							if runtime.GOOS == "android" || runtime.GOOS == "ios" {
								mygo.Haptics.Selection()
							}
							a.mobileSettingsSub.Set(it.id)
						})
					}
				})
			})
		}

		renderNavGroup("个性化与播放", []settingsNavItem{
			{"appearance", iconSunMoon, style.Hex("#8B5CF6"), "外观主题", themeSummary},
			{"playback", iconMusic, mp.Accent, "播放与音质", qualSummary},
		})

		updSummary := nonEmptyStr(a.updaterSvc.Current(), "检查更新")
		if st := a.snapshotUpdate(); st.readyToRestart {
			updSummary = "待重启"
		} else if st.info != nil && st.info.HasUpdate && st.info.LatestVersion != st.ignoredVersion {
			updSummary = "新版本 " + st.info.LatestVersion
		}

		roomSummary := "未加入"
		a.roomVer.Get()
		if a.room != nil && a.room.Snapshot().Active() {
			rs := a.room.Snapshot()
			roomSummary = fmt.Sprintf("%s · %d人", rs.Code, len(rs.Members))
		}

		renderNavGroup("存储与同步", []settingsNavItem{
			{"room", iconListenTogether, style.Hex("#EC4899"), "一起听房间", roomSummary},
			{"cache", iconDownload, style.Hex("#3B82F6"), "离线缓存", cacheSummary},
			{"webdav", iconCloud, style.Hex("#10B981"), "WebDAV 多端同步", wdSummary},
			{"update", iconRefresh, style.Hex("#F59E0B"), "软件更新", updSummary},
		})
	})
}

func (a *App) renderMobileSettingsSubPage() {
	c := ui.Current()
	sub := a.mobileSettingsSub.Peek()
	titles := map[string]string{
		"appearance": "外观主题",
		"playback":   "播放与音质",
		"room":       "一起听房间",
		"cache":      "离线缓存",
		"webdav":     "WebDAV 多端同步",
		"update":     "软件更新",
	}
	title := titles[sub]
	if title == "" {
		return
	}

	ui.Dynamic(func() {
		mp := a.mobilePalette()
		ui.Row().Style(style.Width(style.Fill), style.Height(42), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
			mobCircleIconBtn(iconChevronLeft, 20, 34, mp.Text, mp.SurfaceRaised, "返回设置").Key("mob-set-back").OnClick(func() {
				c.Blur()
				a.mobileSettingsSub.Set("")
			})
			ui.Text(title).Style(style.FontSize(17), style.FontWeight(700), style.LetterSpacing(-0.2), style.TextColor(mp.Text), style.SingleLine(true))
			if sub == "webdav" || sub == "room" {
				saveBtn := ui.ButtonBase().Key("mob-" + sub + "-save").Style(
					style.Height(32),
					style.Padding(0, 10),
					style.Radius(16),
					style.HitSlop(4),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				).FocusRing(false).Label("保存配置")
				saveBtn.Children(func() {
					ui.Text("保存").Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(mp.Accent), style.NoWrap(true))
				})
				saveBtn.OnClick(func() {
					c.Blur()
					if sub == "room" {
						a.SaveRoomSettings()
					} else {
						a.SaveWebDAVSettings()
					}
				})
			} else {
				ui.Box().Style(style.Width(34), style.Height(34))
			}
		})
	})

	switch sub {
	case "appearance":
		a.renderMobileAppearanceSubPage()
	case "playback":
		a.renderMobilePlaybackSubPage()
	case "room":
		a.renderMobileRoomSubPage()
	case "cache":
		a.renderMobileCacheSubPage()
	case "webdav":
		a.renderMobileWebDAVSubPage()
	case "update":
		a.renderMobileUpdateSubPage()
	}
}

// 二级子页 1：外观主题（三列实时迷你界面预览卡）
func (a *App) renderMobileAppearanceSubPage() {
	renderMiniPhone := func(dark bool) {
		canvas := style.Hex("#F3F4F8")
		cardBg := style.Hex("#FFFFFF")
		barBg := style.Hex("#FFFFFF")
		titleLine := style.Hex("#1E1E28").Alpha(0.75)
		subLine := style.Hex("#646478").Alpha(0.35)
		accent := style.Hex("#E4435C")
		if dark {
			canvas = style.Hex("#0E0E12")
			cardBg = style.Hex("#1C1C26")
			barBg = style.Hex("#252532")
			titleLine = style.RGBA(255, 255, 255, 0.72)
			subLine = style.RGBA(255, 255, 255, 0.22)
			accent = style.Hex("#F25568")
		}
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(canvas), style.Padding(8, 7, 7, 7), style.Justify(style.SpaceBetween)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(28), style.Height(4.5), style.Radius(2.5), style.Background(titleLine))
					ui.Box().Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(accent))
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					for range 2 {
						ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(3)).Children(func() {
							ui.Box().Style(style.Width(style.Fill), style.Height(24), style.Radius(5), style.Background(cardBg))
							ui.Box().Style(style.Width(style.Fill), style.Height(3.5), style.Radius(2), style.Background(subLine))
						})
					}
				})
				ui.Row().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
					for range 2 {
						ui.Box().Style(style.Grow(1), style.Basis(0), style.Height(20), style.Radius(5), style.Background(cardBg))
					}
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Padding(4, 5), style.Radius(6), style.Background(barBg), style.Gap(3)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween)).Children(func() {
					ui.Box().Style(style.Width(22), style.Height(3.5), style.Radius(2), style.Background(titleLine))
					ui.Box().Style(style.Width(5), style.Height(5), style.Radius(2.5), style.Background(accent))
				})
				ui.Box().Style(style.Width(style.Fill), style.Height(2), style.Radius(1), style.Background(accent.Alpha(0.75)))
			})
		})
	}

	opts := []struct {
		id    string
		title string
		label string
	}{
		{"dark", "深色", "深色主题"},
		{"light", "浅色", "浅色主题"},
		{"system", "自动", "跟随系统"},
	}

	ui.Dynamic(func() {
		mp := a.mobilePalette()
		curPref := a.themePref.Get()

		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("显示外观").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Row().Style(style.Width(style.Fill), style.Padding(16, 14, 16, 14), style.Gap(12), mobCardStyle(mp, 16)).Children(func() {
				for _, item := range opts {
					opt := item
					active := curPref == opt.id
					col := ui.Column().Key("mob-theme-card-"+opt.id).Style(
						style.Grow(1),
						style.Basis(0),
						style.Align(style.Center),
						style.Gap(9),
						style.Cursor(style.CursorPointer),
					).Role(ui.RoleButton).Label(opt.label).Checked(active)
					col.Children(func() {
						borderW := float32(1)
						borderC := mp.Hairline
						if active {
							borderW = 2
							borderC = mp.Accent
						}
						ui.Box().Style(
							style.Width(style.Fill),
							style.Height(120),
							style.Radius(12),
							style.Overflow(style.Clip),
							style.BorderWidth(borderW),
							style.BorderColor(borderC),
						).Children(func() {
							switch opt.id {
							case "dark":
								renderMiniPhone(true)
							case "light":
								renderMiniPhone(false)
							default:
								ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
									ui.Box().Style(style.Grow(1), style.Basis(0), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
										renderMiniPhone(true)
									})
									ui.Box().Style(style.Grow(1), style.Basis(0), style.Height(style.Fill), style.Overflow(style.Clip)).Children(func() {
										renderMiniPhone(false)
									})
								})
							}
						})

						fg := mp.TextSub
						w := style.Weight(500)
						if active {
							fg = mp.Text
							w = 700
						}
						ui.Text(opt.title).Style(style.FontSize(13.5), style.FontWeight(w), style.TextColor(fg), style.NoWrap(true))

						if active {
							ui.Box().Style(style.Width(20), style.Height(20), style.Radius(10), style.Background(mp.Accent), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
								ui.Icon(iconCheck).Style(style.Width(12), style.Height(12), style.TextColor(colorWhite))
							})
						} else {
							ui.Box().Style(style.Width(20), style.Height(20), style.Radius(10), style.BorderWidth(1.5), style.BorderColor(mp.TextMuted.Alpha(0.45)))
						}
					})
					col.OnClick(func() {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.applyThemePref(opt.id)
					})
				}
			})
			mobSettingsFooter("浅色与深色模式会自动适配系统状态栏图标颜色；全屏播放页始终保持深色封面氛围。", mp)
		})
	})
}

// 二级子页 2：播放与音质
func (a *App) renderMobilePlaybackSubPage() {
	qualOpts := []struct {
		id    int
		label string
		badge string
		desc  string
	}{
		{bilibili.AudioQualityAuto, "自动最高", "Hi-Res", "优先无损 FLAC，按账号权限自动匹配最高音质"},
		{bilibili.AudioQuality192K, "192K 高品质", "", "高码率音频，音质与流量均衡推荐"},
		{bilibili.AudioQuality132K, "132K 标准", "", "日常听歌标准音质，起播加载更快"},
		{bilibili.AudioQuality64K, "64K 流畅", "", "弱网或移动网络下极省流量"},
	}

	ui.Dynamic(func() {
		a.libraryVer.Get()
		mp := a.mobilePalette()
		curQualPref := a.store.AudioQualityPref()

		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("默认偏好音质").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Column().Style(style.Width(style.Fill), style.Overflow(style.Clip), mobCardStyle(mp, 16)).Children(func() {
				for idx, item := range qualOpts {
					opt := item
					if idx > 0 {
						mobIndentedDivider(16, mp)
					}
					active := curQualPref == opt.id
					row := ui.Row().Key(fmt.Sprintf("mob-set-qual-%d", opt.id)).Style(
						style.Width(style.Fill),
						style.Padding(12, 16),
						style.Justify(style.SpaceBetween),
						style.Align(style.Center),
						style.Gap(12),
						style.Cursor(style.CursorPointer),
						style.Pressed(style.Background(mp.SurfaceRaised)),
					).Role(ui.RoleButton).Label(opt.label).Checked(active)
					row.Children(func() {
						ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
							ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
								ui.Text(opt.label).Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text), style.NoWrap(true))
								if opt.badge != "" {
									ui.Box().Style(style.Padding(1.5, 6), style.Radius(5), style.Background(mp.AccentSoft)).Children(func() {
										ui.Text(opt.badge).Style(style.FontSize(10), style.FontWeight(700), style.TextColor(mp.Accent), style.NoWrap(true))
									})
								}
							})
							ui.Text(opt.desc).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.MaxLines(2))
						})
						if active {
							ui.Icon(iconCheck).Style(style.Width(18), style.Height(18), style.TextColor(mp.Accent))
						} else {
							ui.Box().Style(style.Width(18), style.Height(18))
						}
					})
					row.OnClick(func() {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.SetAudioQualityPref(opt.id)
					})
				}
			})
			mobSettingsFooter("听歌时可在全屏播放页随时切换当前单曲音质。", mp)
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.Text("原视频与歌词").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(13, 16),
				style.Justify(style.SpaceBetween),
				style.Align(style.Center),
				style.Gap(12),
				mobCardStyle(mp, 16),
			).Children(func() {
				ui.Text("原视频（MV）叠加歌词").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text), style.Grow(1))
				mobSwitch(a.mvLyricsVisible, "原视频（MV）叠加歌词", func() {
					a.SetMVLyricsVisible(!a.mvLyricsVisible.Peek())
				}).Key("mob-set-mv-lrc")
			})
			mobSettingsFooter("部分 B 站 MV 画面自带内嵌字幕，默认关闭以避免重叠；横屏看视频时也可随时开关。", mp)
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.Text("收藏防重").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(13, 16),
				style.Justify(style.SpaceBetween),
				style.Align(style.Center),
				style.Gap(12),
				mobCardStyle(mp, 16),
			).Children(func() {
				ui.Text("收藏单曲防重模式").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text), style.Grow(1))
				mobSwitch(a.favoriteDedup, "收藏单曲防重模式", func() {
					a.SetFavoriteDedupEnabled(!a.favoriteDedup.Peek())
				}).Key("mob-set-fav-dedup")
			})
			mobSettingsFooter("点红心或加入歌单时，自动检测不同 BV 号的同名歌曲并弹窗确认，避免重复收藏。", mp)
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.Text("标题显示").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Row().Style(
				style.Width(style.Fill),
				style.Padding(13, 16),
				style.Justify(style.SpaceBetween),
				style.Align(style.Center),
				style.Gap(12),
				mobCardStyle(mp, 16),
			).Children(func() {
				ui.Text("自动精简 B 站视频标题").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Text), style.Grow(1))
				mobSwitch(a.smartTitleClean, "自动精简 B 站视频标题", func() {
					a.SetSmartTitleCleanEnabled(!a.smartTitleClean.Peek())
				}).Key("mob-set-smart-title")
			})
			mobSettingsFooter("自动去除画质标签与冗长文案，在列表、播放条、通知栏与车机中直接显示歌名与歌手；导入歌单与手动编辑的歌名始终保留，播放页可随时查看原视频标题。", mp)
		})
	})
}

// 二级子页 3：离线缓存
func (a *App) renderMobileCacheSubPage() {
	capValues := []int64{512, 1024, 2048, 5120}
	capLabels := []string{"512 MB", "1 GB", "2 GB", "5 GB"}
	tempColor := style.Hex("#3B82F6")
	pinnedColor := style.Hex("#10B981")

	ui.Dynamic(func() {
		a.cacheVer.Get()
		a.libraryVer.Get()
		mp := a.mobilePalette()

		var tempBytes, maxBytes, pinnedBytes int64
		var pinnedCount int
		maxBytes = a.store.CacheMaxMB() * 1024 * 1024
		if a.cacheMgr != nil {
			st := a.cacheMgr.Stats()
			tempBytes = st.TempBytes
			maxBytes = st.MaxBytes
			pinnedBytes = st.PinnedBytes
			pinnedCount = st.PinnedCount
		}

		ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
			ui.Text("存储占用").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			ui.Column().Style(style.Width(style.Fill), style.Padding(16), style.Gap(14), mobCardStyle(mp, 16)).Children(func() {
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.End)).Children(func() {
					ui.Text("已用缓存空间").Style(style.FontSize(13), style.FontWeight(500), style.TextColor(mp.TextSub))
					ui.Row().Style(style.Align(style.End), style.Gap(4)).Children(func() {
						ui.Text(formatBytes(tempBytes+pinnedBytes)).Style(style.FontSize(19), style.FontWeight(800), style.FontFeatures("tnum"), style.TextColor(mp.Text))
						ui.Text("/ "+formatBytes(maxBytes)).Style(style.FontSize(12.5), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.Padding(0, 0, 2, 0))
					})
				})

				bar := ui.Box().Style(style.Width(style.Fill), style.Height(10), style.Radius(5), style.Background(mp.SurfaceRaised), style.Overflow(style.Clip))
				bar.Draw(func(p *ui.Painter, r ui.Rect) {
					if r.W <= 0 || maxBytes <= 0 {
						return
					}
					denom := float64(max(maxBytes, tempBytes+pinnedBytes))
					x := r.X
					if tempBytes > 0 {
						w := min(r.W, max(float32(8), float32(float64(tempBytes)/denom)*r.W))
						p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, tempColor, r.H/2)
						x += w + 2
					}
					if pinnedBytes > 0 && x < r.X+r.W {
						avail := r.X + r.W - x
						w := min(avail, max(float32(8), float32(float64(pinnedBytes)/denom)*r.W))
						p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, pinnedColor, r.H/2)
					}
				})

				ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(mp.Hairline))

				ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(tempColor))
							ui.Text("临时流式缓存").Style(style.FontSize(13.5), style.TextColor(mp.Text))
						})
						ui.Text(formatBytes(tempBytes)).Style(style.FontSize(13.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(mp.TextSub))
					})
					ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(pinnedColor))
							ui.Text("固定离线下载").Style(style.FontSize(13.5), style.TextColor(mp.Text))
						})
						ui.Textf("%d 首 · %s", pinnedCount, formatBytes(pinnedBytes)).
							Style(style.FontSize(13.5), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(mp.TextSub))
					})
				})
			})
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
			ui.Text("临时缓存上限").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(mp.TextMuted), style.Padding(2, 12, 0, 12))
			mobSegmentedControl("mob-cache-cap", capLabels, func() int {
				a.libraryVer.Get()
				curMaxMB := a.store.CacheMaxMB()
				for i, mb := range capValues {
					if mb == curMaxMB {
						return i
					}
				}
				return 1
			}, a.mobilePalette, func(i int) {
				a.SetCacheMaxMB(capValues[i])
			})
			mobSettingsFooter("超出上限时自动按最近最少播放顺序淘汰临时缓存，不影响手动下载的离线歌曲。", mp)
		})

		ui.Box().Style(style.Width(style.Fill), style.Padding(8, 0, 0, 0)).Children(func() {
			disabled := tempBytes == 0
			fg := mp.Danger
			if disabled {
				fg = mp.TextMuted.Alpha(0.55)
			}
			attrs := []style.Attr{
				style.Width(style.Fill),
				style.Height(50),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Cursor(style.CursorPointer),
				mobCardStyle(mp, 16),
			}
			if !disabled {
				attrs = append(attrs, style.Pressed(style.Background(mp.SurfaceRaised)))
			}
			btn := ui.ButtonBase().Key("mob-cache-clear").Style(attrs...).FocusRing(false).Label("清空临时缓存").Disabled(disabled)
			btn.Children(func() {
				ui.Text("清空临时缓存").Style(style.FontSize(15), style.FontWeight(600), style.TextColor(fg))
			})
			btn.OnClick(func() {
				a.ClearTempCache()
			})
		})
	})
}

// 二级子页 4：WebDAV 多端同步
func (a *App) renderMobileWebDAVSubPage() {
	// 1. 自动同步独立开关卡
	ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Row().Style(
			style.Width(style.Fill),
			style.Padding(13, 16),
			style.Justify(style.SpaceBetween),
			style.Align(style.Center),
			style.Gap(12),
			style.Dynamic(func() style.Attr { return mobCardStyle(a.mobilePalette(), 16) }),
		).Children(func() {
			ui.Text("自动同步歌单与偏好").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(func() style.Color { return a.mobilePalette().Text }), style.Grow(1))
			mobSwitch(a.webdavAutoSync, "自动同步歌单与偏好", func() {
				a.ToggleWebDAVAutoSync()
			}).Key("mob-wd-auto")
		})
		ui.Text("支持坚果云、Alist、Nextcloud、NAS；仅同步歌单、收藏、自定义歌名与歌词偏移，不上传 B 站登录态。").Style(
			style.FontSize(12),
			style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }),
			style.Padding(0, 12),
		)
	})

	// 2. 服务器配置（独立于同步状态刷新，避免输入时失焦）
	ui.Column().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
		ui.Text("服务器配置").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(func() style.Color { return a.mobilePalette().TextMuted }), style.Padding(2, 12, 0, 12))
		ui.Column().Style(
			style.Width(style.Fill),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr { return mobCardStyle(a.mobilePalette(), 16) }),
		).Children(func() {
			fields := []struct {
				key         string
				label       string
				placeholder string
				sig         *ui.Signal[string]
				password    bool
			}{
				{"mob-wd-ep", "服务器", "https://dav.jianguoyun.com/dav/", a.webdavEndpoint, false},
				{"mob-wd-user", "用户名", "账号或邮箱", a.webdavUsername, false},
				{"mob-wd-pass", "密码", "应用专用密码", a.webdavPassword, true},
				{"mob-wd-dir", "目录", "/MyBilibili", a.webdavRemoteDir, false},
			}
			for idx, item := range fields {
				f := item
				if idx > 0 {
					ui.Box().Style(style.Width(style.Fill), style.Padding(0, 0, 0, 16)).Children(func() {
						ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(func() style.Color { return a.mobilePalette().Hairline }))
					})
				}
				ui.Row().Style(style.Width(style.Fill), style.Height(48), style.Padding(0, 16), style.Align(style.Center), style.Gap(10)).Children(func() {
					ui.Text(f.label).Style(style.Width(60), style.FontSize(14), style.FontWeight(500), style.TextColor(func() style.Color { return a.mobilePalette().Text }), style.NoWrap(true))
					inp := ui.TextInputBase(f.sig).Placeholder(f.placeholder)
					if f.password {
						inp.Password(true)
					}
					inp.Key(f.key).FocusRing(false).Style(
						style.FontSize(13.5),
						style.TextColor(func() style.Color { return a.mobilePalette().Text }),
						style.Grow(1),
						style.MinWidth(0),
					)
				})
			}
		})

		ui.Dynamic(func() {
			a.webdavVer.Get()
			mp := a.mobilePalette()
			savedCfg := a.store.WebDAVConfig()
			a.dataMu.RLock()
			wdStatus := a.webdavStatus
			wdStatusErr := a.webdavStatusErr
			a.dataMu.RUnlock()

			if !savedCfg.LastSyncAt.IsZero() || wdStatus != "" {
				ui.Column().Style(style.Width(style.Fill), style.Padding(0, 12), style.Gap(2)).Children(func() {
					if !savedCfg.LastSyncAt.IsZero() {
						ui.Text("上次同步："+savedCfg.LastSyncAt.Local().Format("2006-01-02 15:04")).
							Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted))
					}
					if wdStatus != "" {
						col := style.Hex("#10B981")
						if wdStatusErr {
							col = mp.Danger
						}
						ui.Text(wdStatus).Style(style.FontSize(12), style.TextColor(col))
					}
				})
			}
		})
	})

	// 3. 同步操作区
	ui.Dynamic(func() {
		a.webdavVer.Get()
		mp := a.mobilePalette()
		a.dataMu.RLock()
		wdBusy := a.webdavBusy
		a.dataMu.RUnlock()

		ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(8, 0, 0, 0)).Children(func() {
			syncLbl := "立即双向同步"
			if wdBusy {
				syncLbl = "正在同步…"
			}
			mobActionPill(nil, syncLbl, mp.Accent, colorWhite, 46).Key("mob-wd-sync").Style(style.Width(style.Fill)).Disabled(wdBusy).OnClick(func() {
				a.RunWebDAVSync("sync", false)
			})

			ui.Column().Style(style.Width(style.Fill), style.Overflow(style.Clip), mobCardStyle(mp, 16)).Children(func() {
				testAttrs := []style.Attr{
					style.Width(style.Fill),
					style.Height(48),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if !wdBusy {
					testAttrs = append(testAttrs, style.Pressed(style.Background(mp.SurfaceRaised)))
				}
				testBtn := ui.ButtonBase().Key("mob-wd-test").Style(testAttrs...).FocusRing(false).Label("测试连接").Disabled(wdBusy)
				testBtn.Children(func() {
					ui.Text("测试服务器连接").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(style.Hex("#3B82F6")))
				})
				testBtn.OnClick(func() {
					a.TestWebDAVConnection()
				})

				mobIndentedDivider(16, mp)

				pullAttrs := []style.Attr{
					style.Width(style.Fill),
					style.Height(48),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
				}
				if !wdBusy {
					pullAttrs = append(pullAttrs, style.Pressed(style.Background(mp.SurfaceRaised)))
				}
				pullBtn := ui.ButtonBase().Key("mob-wd-pull").Style(pullAttrs...).FocusRing(false).Label("从云端恢复").Disabled(wdBusy)
				pullBtn.Children(func() {
					ui.Text("从云端覆盖恢复").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Danger))
				})
				pullBtn.OnClick(func() {
					a.RunWebDAVSync("pull", false)
				})
			})
		})
	})
}

// mobSwitch 封装 mobile.Switch：MyGo 的 mobile.Switch 仅在 OnClick 中翻转信号而不会触发 OnChange，
// 统一改由 OnClick 触发轻触反馈与业务切换回调，确保状态更新与持久化可靠生效。
func mobSwitch(on *ui.Signal[bool], label string, onToggle func()) ui.Element {
	return mobile.Switch(on, label).OnClick(func() {
		mygo.Haptics.Light()
		if onToggle != nil {
			onToggle()
		}
	})
}

// ---------------------------------------------------------------------------
// 悬浮圆角迷你播放条 + 极简无框底部导航栏
// ---------------------------------------------------------------------------

func (a *App) renderMobileMiniPlayer() {
	getSnap := func() player.Snapshot {
		a.playerVer.Get()
		return a.player.Snapshot()
	}

	card := ui.Box().Key("mob-mini-card").Style(
		style.Width(style.Fill),
		style.Height(60),
		style.Radius(14),
		style.Dynamic(func() style.Attr {
			mp := a.mobilePalette()
			a.coverVer.Get()
			snap := getSnap()
			cardBg := mp.MiniBg
			if mp.Dark && snap.Track != nil {
				_, coverAccent := a.getCover(snap.Track.CoverURL)
				cardBg = coverAccent.Mix(style.Hex("#1E1E26"), 0.78)
			}
			if mp.Dark {
				return style.Of(
					style.Background(cardBg),
					style.BorderWidth(0.5),
					style.BorderColor(style.RGBA(255, 255, 255, 0.08)),
					style.Shadow(style.BoxShadow{X: 0, Y: 3, Blur: 8, Spread: 0, Color: style.RGBA(0, 0, 0, 0.28)}),
				)
			}
			return style.Of(
				style.Background(cardBg),
				style.BorderWidth(0.5),
				style.BorderColor(style.RGBA(15, 23, 42, 0.07)),
				style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 8, Spread: 0, Color: style.RGBA(15, 23, 42, 0.09)}),
			)
		}),
	)

	card.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(0, 8, 2, 10), style.Align(style.Center), style.Gap(10)).Children(func() {
			info := ui.Row().Key("mob-mini-open").Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Height(style.Fill),
				style.Align(style.Center),
				style.Gap(10),
				style.Cursor(style.CursorPointer),
			).Role(ui.RoleButton).Label("展开正在播放")
			info.Children(func() {
				ui.Box().Key("mob-mini-cov").Style(style.Width(42), style.Height(42)).Children(func() {
					renderFadeCoverWithPlaceholder(func() *ui.Bitmap {
						a.coverVer.Get()
						snap := getSnap()
						if snap.Track == nil {
							return nil
						}
						bmp, _ := a.getCover(snap.Track.CoverURL)
						return bmp
					}, 18, func() style.Color { return a.mobilePalette().Accent }, func() style.Color { return a.mobilePalette().SurfaceRaised }, style.Radius(9))
				})
				ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(func() string {
						if tr := getSnap().Track; tr != nil {
							return a.trackTitle(*tr)
						}
						return ""
					}).Style(
						style.FontSize(13.5),
						style.FontWeight(700),
						style.TextColor(func() style.Color { return a.mobilePalette().Text }),
						style.SingleLine(true),
					)
					ui.Text(func() string {
						a.roomVer.Get()
						snap := getSnap()
						if snap.Track == nil {
							return ""
						}
						if snap.StatusText != "" {
							return snap.StatusText
						}
						artist := a.trackArtist(*snap.Track)
						sub := artist
						if snap.AudioQuality != "" {
							sub = fmt.Sprintf("%s · %s", artist, snap.AudioQuality)
						}
						if a.room != nil && a.room.Snapshot().Active() {
							rs := a.room.Snapshot()
							sub = fmt.Sprintf("一起听 %d人 · %s", len(rs.Members), sub)
						}
						return sub
					}).Style(
						style.FontSize(11.5),
						style.TextColor(func() style.Color { return a.mobilePalette().TextSub }),
						style.SingleLine(true),
					)
				})
			})
			// 支持轻点/向上轻扫展开全屏播放页，左右轻扫快速切歌
			var pressX, pressY float32
			var pressing, swiped bool
			info.OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button == 0 {
						pressing = true
						swiped = false
						pressX = ev.X
						pressY = ev.Y
					}
				case ui.PointerMove:
					if !pressing {
						return
					}
					dx := ev.X - pressX
					dy := ev.Y - pressY
					if dy < -36 && abs32(dy) > abs32(dx) {
						pressing = false
						swiped = true
						a.nowPlayingOpen.Set(true)
						return
					}
					if abs32(dx) > 48 && abs32(dx) > abs32(dy)*1.2 {
						pressing = false
						swiped = true
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						if dx < 0 {
							a.player.Next()
						} else {
							a.player.Previous()
						}
					}
				case ui.PointerRelease, ui.PointerCancel:
					pressing = false
				}
			})
			info.OnClick(func() {
				if swiped {
					swiped = false
					return
				}
				a.nowPlayingOpen.Set(true)
			})

			isLiked := ui.NewMemo(func() bool {
				a.libraryVer.Get()
				tr := getSnap().Track
				return tr != nil && a.store.IsFavoriteTrack(*tr)
			})

			// 右侧双键区：[♡ 喜欢] + [▶/❚❚ 播放/暂停]（38×38 + HitSlop(3) + Gap(6) => 中心距 44px，零热区碰撞）
			ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
				likeBtn := ui.ButtonBase().Key("mob-mini-like").Style(
					style.Width(38),
					style.Height(38),
					style.Radius(19),
					style.HitSlop(3),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Background(style.Transparent),
					style.Dynamic(func() style.Attr {
						mp := a.mobilePalette()
						fg := mp.TextSub
						if isLiked.Get() {
							fg = mp.Accent
						}
						return style.Of(
							style.TextColor(fg),
							style.Pressed(style.Background(fg.Alpha(0.14)), style.Scale(0.86)),
						)
					}),
					ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
				).FocusRing(false).Label(func() string {
					if isLiked.Get() {
						return "取消喜欢"
					}
					return "喜欢"
				}).Tooltip(func() string {
					if isLiked.Get() {
						return "取消喜欢"
					}
					return "喜欢"
				})
				likeBtn.Children(func() {
					ui.Icon(func() *ui.SVG {
						if isLiked.Get() {
							return iconHeartFill
						}
						return iconHeart
					}).ContentTransition(ui.ContentTransition{}).Style(style.Width(20), style.Height(20))
				})
				likeBtn.OnClick(func() {
					if tr := a.player.Snapshot().Track; tr != nil {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.RequestToggleFavorite(*tr)
					}
				})

				playBtn := ui.ButtonBase().Key("mob-mini-play").Style(
					style.Width(38),
					style.Height(38),
					style.Radius(19),
					style.HitSlop(3),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.Cursor(style.CursorPointer),
					style.Background(style.Transparent),
					style.Dynamic(func() style.Attr {
						fg := a.mobilePalette().Text
						return style.Of(
							style.TextColor(fg),
							style.Pressed(style.Background(fg.Alpha(0.14)), style.Scale(0.90)),
						)
					}),
					ui.Animate(&ui.Transition{Animation: ui.Snappy, Colors: true, Pose: true}),
				).FocusRing(false).Label(func() string {
					if getSnap().Playing {
						return "暂停"
					}
					return "播放"
				}).Tooltip(func() string {
					if getSnap().Playing {
						return "暂停"
					}
					return "播放"
				})
				playBtn.Children(func() {
					ui.Icon(func() *ui.SVG {
						if getSnap().Playing {
							return iconPause
						}
						return iconPlay
					}).ContentTransition(ui.ContentTransition{}).Style(style.Width(20), style.Height(20))
				})
				playBtn.OnClick(func() {
					a.player.TogglePlayPause()
				})
			})
		})

		// 底部内嵌全宽细圆角进度条（仅在播放进度变化时重绘，不触发卡片重建）
		var curRatio float32
		var curTrackBg, curAccent style.Color
		bar := ui.Box().Style(
			style.Position(style.Absolute),
			style.Left(12),
			style.Right(12),
			style.Bottom(3),
			style.Height(2.5),
			style.Radius(1.5),
		).PassThrough(true)
		ui.Effect(func() {
			a.playTick.Get()
			snap := getSnap()
			mp := a.mobilePalette()
			curAccent = mp.Accent
			if mp.Dark {
				curTrackBg = style.RGBA(255, 255, 255, 0.16)
			} else {
				curTrackBg = style.RGBA(15, 23, 42, 0.10)
			}
			r := float32(0)
			if snap.Duration > 0 {
				r = min(float32(1), max(float32(0), float32(snap.Position.Seconds()/snap.Duration.Seconds())))
			}
			curRatio = r
			bar.Repaint()
		})
		bar.Draw(func(p *ui.Painter, r ui.Rect) {
			if r.W <= 0 || r.H <= 0 {
				return
			}
			p.Fill(r, curTrackBg, r.H/2)
			if curRatio > 0 {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: max(r.H, r.W*curRatio), H: r.H}, curAccent, r.H/2)
			}
		})
	})
}

func (a *App) renderMobileBottomNav() {
	c := ui.Current()
	items := []struct {
		idx   int
		label string
		icon  *ui.SVG
		page  PageID
	}{
		{0, "发现", iconHome, PageDiscover},
		{1, "搜索", iconSearch, PageSearch},
		{2, "曲库", iconPlaylist, PageFavorites},
		{3, "设置", iconSettings, PageSettings},
	}

	at := ui.AnimateTo(func() float32 {
		return float32(a.mobileActiveNavTab())
	}, navPillSpring)

	// 向下延展覆满手势导航栏底区，消除底栏与系统条之间的断层
	ui.Column().Style(
		style.Width(style.Fill),
		style.NoShrink(true),
		style.Background(func() style.Color { return a.mobilePalette().NavBg }),
		style.Padding(func() style.Edges {
			return style.Edges{Bottom: c.SafeArea().Get().Bottom}
		}),
		style.Margin(func() style.Edges {
			return style.Edges{Bottom: -c.SafeArea().Get().Bottom}
		}),
	).Children(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(0.5), style.Background(func() style.Color { return a.mobilePalette().Hairline }))
		navRow := ui.Row().Key("mob-nav-row").Style(style.Width(style.Fill), style.Padding(6, 8, 8, 8), style.Align(style.Center))
		var curAccentSoft style.Color
		ui.Effect(func() {
			curAccentSoft = a.mobilePalette().AccentSoft
			_ = at.Get()
			navRow.Repaint()
		})
		navRow.Draw(func(p *ui.Painter, r ui.Rect) {
			innerW := r.W - 16
			if innerW <= 0 {
				return
			}
			cellW := innerW / float32(len(items))
			cx := r.X + 8 + (at.Peek()+0.5)*cellW
			p.Fill(ui.Rect{X: cx - 24, Y: r.Y + 9, W: 48, H: 28}, curAccentSoft, 14)
		})
		navRow.Children(func() {
			for _, item := range items {
				it := item
				isActive := func() bool { return a.mobileActiveNavTab() == it.idx }
				btn := ui.Column().Key(fmt.Sprintf("mob-nav-%d", it.idx)).Style(
					style.Grow(1),
					style.MinWidth(0),
					style.Height(50),
					style.Padding(3, 0, 0, 0),
					style.Align(style.Center),
					style.Justify(style.Start),
					style.Gap(3),
					style.Cursor(style.CursorPointer),
				).Role(ui.RoleTab).Label(it.label).Checked(isActive)
				btn.Children(func() {
					ui.Box().Style(style.Width(48), style.Height(28), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						ui.Icon(it.icon).Style(style.Width(19), style.Height(19), style.TextColor(func() style.Color {
							mp := a.mobilePalette()
							if isActive() {
								return mp.Accent
							}
							return mp.TextMuted
						}))
					})
					ui.Text(it.label).Style(
						style.FontSize(11),
						style.FontWeight(func() style.Weight {
							if isActive() {
								return 700
							}
							return 500
						}),
						style.TextColor(func() style.Color {
							mp := a.mobilePalette()
							if isActive() {
								return mp.Accent
							}
							return mp.TextMuted
						}),
						style.NoWrap(true),
					)
				})
				btn.OnClick(func() {
					c.Blur()
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					a.mobileSettingsSub.Set("")
					if it.idx == 2 {
						a.selectMobileLibraryTab(a.mobileLibTab.Peek())
					} else {
						a.page.Set(it.page)
					}
				})
			}
		})
	})
}

// ---------------------------------------------------------------------------
// 全屏沉浸式播放页（封面氛围光晕 + 顶栏「歌曲 | MV」胶囊 + 纯白圆形主播放按钮）
// ---------------------------------------------------------------------------

func (a *App) mobileNowPlayingTopBg(snap player.Snapshot) style.Color {
	coverAccent := style.Hex("#3A2540")
	if snap.Track != nil {
		_, coverAccent = a.getCover(snap.Track.CoverURL)
	}
	topBg, _ := backdropGradientColors(coverAccent)
	return topBg
}

func (a *App) renderMobileNowPlaying(getVideo func() player.VideoInstance) {
	isFS := ui.NewMemo(func() bool {
		a.playerVer.Get()
		return a.player.Snapshot().VideoMode == player.VideoFullScreen
	})
	ui.DynamicOn(isFS.Get, func(fs bool) {
		if fs {
			a.renderMobileVideoFullScreen(getVideo)
			return
		}
		a.renderMobileNowPlayingCard(getVideo)
	})
}

func (a *App) renderMobileNowPlayingCard(getVideo func() player.VideoInstance) {
	c := ui.Current()
	npMobPal := mobilePaletteFor(true)
	textMain := colorWhite
	textSub := style.RGBA(238, 240, 248, 0.76)
	textMuted := style.RGBA(224, 230, 244, 0.52)
	const padH float32 = 22

	getSnap := func() player.Snapshot {
		a.playerVer.Get()
		return a.player.Snapshot()
	}

	backdrop := ui.NewMemo(func() struct {
		cover *ui.Bitmap
		blur  *ui.Bitmap
		top   style.Color
		foot  style.Color
	} {
		a.coverVer.Get()
		snap := getSnap()
		var cov, blur *ui.Bitmap
		accent := style.Hex("#3A2540")
		if snap.Track != nil {
			cov, blur, accent = a.getCoverFull(snap.Track.CoverURL)
		}
		top, foot := backdropGradientColors(accent)
		return struct {
			cover *ui.Bitmap
			blur  *ui.Bitmap
			top   style.Color
			foot  style.Color
		}{cover: cov, blur: blur, top: top, foot: foot}
	})

	sheetDepth := ui.AnimateTo(func() float32 {
		if !a.hasMobileSheetOpen() {
			return 0
		}
		return a.mobSheetDepth.Get()
	}, ui.Animation{Spring: vaulSheetSpring})
	getSheetDepth := func() float32 {
		if a.isHeadless {
			if !a.hasMobileSheetOpen() {
				return 0
			}
			return a.mobSheetDepth.Get()
		}
		return sheetDepth.Get()
	}

	// 下拉收起手势弹簧位移
	npShift := ui.NewAnimated(float32(0), ui.Animation{Spring: vaulSheetSpring})
	attachNPDrag := func(el ui.Element) {
		var pressY, lastY, velY, pull float32
		var lastT time.Time
		var pressing, dragged bool
		el.OnPointer(func(ev ui.PointerEvent) {
			if a.queueDrawerOpen.Peek() || a.commentSheetOpen.Peek() || a.isHeadless {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					pressing = true
					dragged = false
					pressY = ev.Y
					lastY = ev.Y
					lastT = time.Now()
					velY = 0
					pull = 0
				}
			case ui.PointerMove:
				if !pressing {
					return
				}
				now := time.Now()
				dt := float32(now.Sub(lastT).Seconds())
				if dt > 0.001 {
					velY = (ev.Y - lastY) / dt
				}
				lastY = ev.Y
				lastT = now
				pull = ev.Y - pressY
				if !dragged && abs32(pull) > 6 {
					dragged = true
				}
				if dragged {
					winH := c.Size().Peek().Height
					if winH <= 0 {
						winH = 780
					}
					npShift.Jump(ui.Rubberband(pull, 0, winH, 160))
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !pressing {
					return
				}
				pressing = false
				if !dragged {
					return
				}
				dragged = false
				if pull > 110 || (pull > 24 && velY > 620) {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					if a.player.Snapshot().VideoMode != player.VideoOff {
						a.setVideoModeWithWindow(player.VideoOff)
					}
					a.nowPlayingOpen.Set(false)
					return
				}
				npShift.Set(0)
			}
		})
	}

	outer := ui.Box().Key("mob-np-outer").Style(
		style.Position(style.Absolute),
		style.Top(func() style.Length { return style.Px(-c.SafeArea().Get().Top) }),
		style.Left(func() style.Length { return style.Px(-c.SafeArea().Get().Left) }),
		style.Right(func() style.Length { return style.Px(-c.SafeArea().Get().Right) }),
		style.Bottom(func() style.Length { return style.Px(-c.SafeArea().Get().Bottom) }),
		style.Background(style.Hex("#050508")),
	)

	outer.Children(func() {
		npRoot := ui.Box().Key("mob-np-root").Style(
			style.Width(style.Fill),
			style.Height(style.Fill),
			style.Overflow(style.Clip),
			style.Dynamic(func() style.Attr {
				bg := backdrop.Get()
				return ui.GradientFill(ui.LinearGradient{
					From:  bg.top,
					To:    bg.foot,
					Angle: 180,
					Oklab: true,
				})
			}),
			style.Radius(func() float32 {
				d := getSheetDepth()
				sh := npShift.Get()
				r := max(18*d, min(float32(28), max(float32(0), sh)*0.18))
				if r <= 0.25 {
					return 0
				}
				return r
			}),
			ui.LivePose(func() style.Transform {
				d := getSheetDepth()
				sh := npShift.Get()
				if d > 0.005 {
					return style.Transform{
						Y:     6*d + sh,
						Scale: 1 - 0.045*d,
					}
				}
				if abs32(sh) > 0.5 {
					return style.Transform{Y: sh}
				}
				return style.Transform{}
			}),
		)

		npRoot.Children(func() {
			// 背景柔焦封面与暗角层
			ui.Box().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0)).PassThrough(true).Children(func() {
				ui.Show(func() bool { return backdrop.Get().blur != nil }, func() {
					ui.Image(func() ui.ImageSource { return backdrop.Get().blur }).Fit(ui.Cover).Style(
						style.Position(style.Absolute),
						style.Top(0),
						style.Left(0),
						style.Right(0),
						style.Bottom(0),
						style.Opacity(0.26),
					).PassThrough(true)
				})
				ui.Box().Style(
					style.Position(style.Absolute),
					style.Left(0),
					style.Right(0),
					style.Bottom(0),
					style.Height(func() style.Length {
						sa := c.SafeArea().Get()
						winH := c.Size().Get().Height
						if winH <= 0 {
							winH = 780
						}
						return style.Px((winH + sa.Top + sa.Bottom) * 0.56)
					}),
					style.Dynamic(func() style.Attr {
						foot := backdrop.Get().foot
						return ui.GradientFill(ui.LinearGradient{
							From:  foot.Alpha(0),
							To:    foot.Alpha(0.78),
							Angle: 180,
						})
					}),
				).PassThrough(true)
			})

			ui.Column().Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Padding(func() style.Edges {
					sa := c.SafeArea().Get()
					return style.Edges{
						Top:    sa.Top + 4,
						Right:  padH + sa.Right,
						Bottom: sa.Bottom + 18,
						Left:   padH + sa.Left,
					}
				}),
				style.Gap(14),
			).Children(func() {
				// 顶部可下拉收起区域：抓手条 + 对称顶栏
				headerZone := ui.Column().Key("mob-np-header-drag").Style(style.Width(style.Fill), style.Gap(6))
				attachNPDrag(headerZone)
				headerZone.Children(func() {
					ui.Box().Style(style.Width(36), style.Height(4), style.Radius(2), style.Background(colorWhite.Alpha(0.26)), style.AlignSelf(style.Center))

					ui.Row().Style(style.Width(style.Fill), style.Height(44), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
						mobCircleIconBtn(iconDown, 20, 38, textMain, colorWhite.Alpha(0.10), "收起播放页").Key("mob-np-close").OnClick(func() {
							if a.player.Snapshot().VideoMode != player.VideoOff {
								a.setVideoModeWithWindow(player.VideoOff)
							}
							a.nowPlayingOpen.Set(false)
						})

						// 居中「歌曲 | MV」弹簧滑动毛玻璃胶囊切换器
						ui.Show(func() bool { return getSnap().Track != nil }, func() {
							isMV := func() bool { return getSnap().VideoMode != player.VideoOff }
							mvAt := ui.AnimateTo(func() float32 {
								if isMV() {
									return 1
								}
								return 0
							}, segPillSpring)
							segRow := ui.Row().Key("mob-np-mode-seg").Style(style.Width(128), style.Height(38), style.Padding(3), style.Radius(19), style.Background(colorWhite.Alpha(0.12)))
							ui.Effect(func() {
								_ = mvAt.Get()
								segRow.Repaint()
							})
							segRow.Draw(func(p *ui.Painter, r ui.Rect) {
								segW := (r.W - 6) / 2
								if segW <= 0 {
									return
								}
								p.Fill(ui.Rect{X: r.X + 3 + mvAt.Peek()*segW, Y: r.Y + 3, W: segW, H: r.H - 6}, colorWhite.Alpha(0.24), 16)
							})
							segRow.Children(func() {
								songBtn := ui.ButtonBase().Key("mob-np-mode-song").Style(
									style.Grow(1),
									style.Basis(0),
									style.Height(style.Fill),
									style.Radius(16),
									style.HitSlop(6, 0),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Cursor(style.CursorPointer),
								).FocusRing(false).Label("切回纯音频")
								songBtn.Children(func() {
									ui.Text("歌曲").Style(
										style.FontSize(12.5),
										style.FontWeight(func() style.Weight {
											if !isMV() {
												return 700
											}
											return 500
										}),
										style.TextColor(func() style.Color {
											if !isMV() {
												return textMain
											}
											return textSub
										}),
										style.NoWrap(true),
									)
								})
								songBtn.OnClick(func() {
									if a.player.Snapshot().VideoMode != player.VideoOff {
										if runtime.GOOS == "android" || runtime.GOOS == "ios" {
											mygo.Haptics.Selection()
										}
										a.setVideoModeWithWindow(player.VideoOff)
									}
								})

								mvBtn := ui.ButtonBase().Key("mob-np-mv").Style(
									style.Grow(1),
									style.Basis(0),
									style.Height(style.Fill),
									style.Radius(16),
									style.HitSlop(6, 0),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Cursor(style.CursorPointer),
								).FocusRing(false).Label("切换原视频画面")
								mvBtn.Children(func() {
									ui.Text("MV").Style(
										style.FontSize(12.5),
										style.FontWeight(func() style.Weight {
											if isMV() {
												return 700
											}
											return 500
										}),
										style.TextColor(func() style.Color {
											if isMV() {
												return textMain
											}
											return textSub
										}),
										style.NoWrap(true),
									)
								})
								mvBtn.OnClick(func() {
									if runtime.GOOS == "android" || runtime.GOOS == "ios" {
										mygo.Haptics.Selection()
									}
									if a.player.Snapshot().VideoMode != player.VideoOff {
										a.setVideoModeWithWindow(player.VideoOff)
									} else {
										a.mobileNPLyrics.Set(false)
										a.setVideoModeWithWindow(player.VideoCover)
									}
								})
							})
						})

						mobCircleIconBtn(iconQueue, 18, 38, textMain, colorWhite.Alpha(0.10), "待播队列").Key("mob-np-queue").OnClick(func() {
							a.queueDrawerOpen.Set(!a.queueDrawerOpen.Peek())
						})
					})
				})

				// 中央视觉舞台：封面 / 16:9 原视频 OR 全屏滚动歌词
				stageMode := ui.NewMemo(func() int {
					snap := getSnap()
					if snap.VideoMode != player.VideoOff {
						return 2 // MV
					}
					if a.mobileNPLyrics.Get() {
						return 1 // Lyrics
					}
					return 0 // Cover
				})

				ui.DynamicOn(stageMode.Get, func(mode int) {
					switch mode {
					case 1:
						ui.Column().Style(style.Grow(1), style.Basis(0), style.MinHeight(0), style.Width(style.Fill), style.Gap(8)).Children(func() {
							ui.Show(func() bool { return getSnap().Track != nil }, func() {
								lrcToolBtn := func(key, text string, bg, fg style.Color, padH float32, onClick func()) {
									btn := ui.ButtonBase().Key(key).FocusRing(false).Label(text).Style(
										style.Height(30),
										style.Padding(0, padH),
										style.Radius(15),
										style.HitSlop(7, 2),
										style.NoShrink(true),
										style.Background(bg),
										style.Align(style.Center),
										style.Justify(style.Center),
										style.Cursor(style.CursorPointer),
										style.Pressed(style.Scale(0.94)),
										ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
									)
									btn.Children(func() {
										ui.Text(text).Style(style.FontSize(12), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(fg), style.NoWrap(true))
									})
									btn.OnClick(onClick)
								}

								// 紧凑不裁剪工具栏：360px/390px 下 5 项单行完整呈现（左侧时间偏移步进 + 右侧字幕/手搜），超窄屏自动换行
								ui.Row().Key("mob-lrc-tools").Style(
									style.Width(style.Fill),
									style.Padding(7, 0),
									style.Justify(style.SpaceBetween),
									style.Align(style.Center),
									style.Wrap(true),
									style.GapX(6),
									style.GapY(10),
								).Children(func() {
									ui.Row().Style(
										style.Height(30),
										style.Radius(15),
										style.Background(colorWhite.Alpha(0.10)),
										style.Align(style.Center),
										style.Gap(2),
										style.NoShrink(true),
									).Children(func() {
										lrcToolBtn("mob-lrc-minus", "-0.5s", style.Transparent, textSub, 8, func() {
											a.AdjustLyricOffset(-0.5)
										})
										ui.Box().Style(style.Height(30), style.Padding(0, 2), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
											ui.Text(func() string {
												a.lyricsVer.Get()
												a.dataMu.RLock()
												off := a.lyricOffset
												a.dataMu.RUnlock()
												return fmt.Sprintf("%+.1fs", off)
											}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true))
										})
										lrcToolBtn("mob-lrc-plus", "+0.5s", style.Transparent, textSub, 8, func() {
											a.AdjustLyricOffset(0.5)
										})
									})
									ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
										lrcToolBtn("mob-lrc-sub", "B站字幕", colorWhite.Alpha(0.12), textSub, 10, func() {
											a.SwitchToBilibiliSubtitle()
										})
										lrcToolBtn("mob-lrc-search", "手搜歌词", colorWhite.Alpha(0.16), textMain, 10, func() {
											if tr := a.player.Snapshot().Track; tr != nil {
												a.OpenLyricSearchModal(*tr)
											}
										})
									})
								})
							})
							a.renderLyricsPanel(textMain, textSub, textMuted)
						})

					case 2:
						stageZone := ui.Column().Key("mob-np-stage-mv").Style(
							style.Grow(1),
							style.Basis(0),
							style.MinHeight(0),
							style.Width(style.Fill),
							style.Justify(style.Center),
							style.Align(style.Center),
							style.Gap(16),
						)
						attachNPDrag(stageZone)
						stageZone.Children(func() {
							mvW := func() float32 {
								w := c.Size().Get().Width
								if w <= 0 {
									w = 360
								}
								sa := c.SafeArea().Get()
								return max(float32(240), w-padH*2-sa.Left-sa.Right)
							}
							ui.Box().Style(
								style.Width(style.Fill),
								style.Height(func() style.Length {
									return style.Px(mvW() * 9 / 16)
								}),
								style.Radius(14),
								style.Overflow(style.Clip),
								style.Background(style.Hex("#050608")),
								style.Shadow(style.BoxShadow{X: 0, Y: 16, Blur: 40, Spread: 0, Color: style.RGBA(0, 0, 0, 0.56)}),
							).Children(func() {
								ui.DynamicOn(getVideo, func(vp player.VideoInstance) {
									if vp != nil {
										vp.Render().Key("mob-cover-video")
									}
								})
								ui.Dynamic(func() {
									snap := getSnap()
									vp := getVideo()
									if vp == nil || !snap.VideoReady {
										if cov := backdrop.Get().cover; cov != nil {
											ui.Image(cov).Fit(ui.Cover).Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0))
										}
										ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(style.RGBA(0, 0, 0, 0.48)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
											ui.Text("正在同步原视频画面…").Style(style.FontSize(13), style.TextColor(textMain))
										})
									} else if snap.Buffering {
										ui.Column().Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Bottom(0), style.Background(style.RGBA(0, 0, 0, 0.45)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
											ui.Text("正在缓冲原视频…").Style(style.FontSize(13), style.TextColor(textMain))
										})
									}
								})
								ui.Box().Style(style.Position(style.Absolute), style.Right(10), style.Bottom(10)).Children(func() {
									mobCircleIconBtn(iconFullScreen, 16, 36, textMain, style.RGBA(18, 18, 24, 0.74), "横屏全屏看原视频").
										Key("mob-mv-fs").
										Style(style.BorderWidth(0.5), style.BorderColor(style.RGBA(255, 255, 255, 0.24))).
										OnClick(func() {
											a.setVideoModeWithWindow(player.VideoFullScreen)
										})
								})
							})
							a.renderMobileMiniLyricPreview(textMain, textMuted)
						})

					default:
						stageZone := ui.Column().Key("mob-np-stage-cover").Style(
							style.Grow(1),
							style.Basis(0),
							style.MinHeight(0),
							style.Width(style.Fill),
							style.Justify(style.Center),
							style.Align(style.Center),
							style.Gap(16),
						)
						attachNPDrag(stageZone)
						stageZone.Children(func() {
							artSide := func() style.Length {
								sz := c.Size().Get()
								w := sz.Width
								if w <= 0 {
									w = 360
								}
								h := sz.Height
								if h <= 0 {
									h = 780
								}
								sa := c.SafeArea().Get()
								byW := min(max(float32(160), w-padH*2-sa.Left-sa.Right), float32(312))
								byH := max(float32(160), h-410)
								return style.Px(min(byW, byH))
							}
							coverCard := ui.Box().Key("mob-np-cover").Style(
								style.Width(artSide),
								style.Height(artSide),
								style.Radius(20),
								style.Overflow(style.Clip),
								style.Background(style.Hex("#16161E")),
								style.Shadow(style.BoxShadow{X: 0, Y: 22, Blur: 48, Spread: 0, Color: style.RGBA(0, 0, 0, 0.58)}),
								style.Cursor(style.CursorPointer),
							)
							coverCard.Children(func() {
								renderFadeCover(func() *ui.Bitmap { return backdrop.Get().cover }, 56, func() style.Color { return npMobPal.Accent })
							})
							attachNPDrag(coverCard)
							coverCard.OnClick(func() {
								a.mobileNPLyrics.Set(true)
							})
							a.renderMobileMiniLyricPreview(textMain, textMuted)
						})
					}
				})

				// 曲目信息 + 音质 / 分 P 标签 + 喜欢 / 评论 / 下载 / 加歌单
				ui.Show(func() bool { return getSnap().Track != nil }, func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
						ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
							ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
								ui.Text(func() string {
									if tr := getSnap().Track; tr != nil {
										return a.trackTitle(*tr)
									}
									return ""
								}).Selectable().Style(style.FontSize(19.5), style.FontWeight(800), style.LineHeight(1.35), style.LetterSpacing(-0.2), style.TextColor(textMain), style.MaxLines(2))
								ui.Text(func() string {
									if tr := getSnap().Track; tr != nil {
										return a.trackSubtitle(*tr)
									}
									return ""
								}).Selectable().Style(style.FontSize(13.5), style.TextColor(textSub), style.SingleLine(true))
							})
							ui.Row().Style(style.Align(style.Center), style.Gap(8), style.NoShrink(true)).Children(func() {
								mobCircleIconBtn(iconEdit, 18, 36, textSub, style.Transparent, "编辑歌名与歌手").Key("mob-np-edit-meta").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.OpenEditTrackMeta(*tr)
									}
								})
								ui.Dynamic(func() {
									a.libraryVer.Get()
									tr := getSnap().Track
									if tr == nil {
										return
									}
									liked := a.store.IsFavoriteTrack(*tr)
									hIcon := iconHeart
									hColor := textSub
									if liked {
										hIcon = iconHeartFill
										hColor = npMobPal.Accent
									}
									tCopy := *tr
									mobCircleIconBtn(hIcon, 21, 38, hColor, style.Transparent, "喜欢").Key("mob-np-like").OnClick(func() {
										a.RequestToggleFavorite(tCopy)
									})
								})
							})
						})

						// 次级信息条：优先单行紧凑排布，窄屏或信息较长时自动折行防重叠
						ui.Row().Style(
							style.Width(style.Fill),
							style.Justify(style.SpaceBetween),
							style.Align(style.Center),
							style.Wrap(true),
							style.GapX(6),
							style.GapY(6),
						).Children(func() {
							ui.Row().Style(
								style.MaxWidth(style.Fill),
								style.Align(style.Center),
								style.Wrap(true),
								style.GapX(6),
								style.GapY(4),
							).Children(func() {
								ui.Show(func() bool { return getSnap().AudioQuality != "" }, func() {
									a.renderAudioQualityButton(true)
								})
								ui.Dynamic(func() {
									snap := getSnap()
									if snap.Track != nil && snap.Track.TotalPages > 1 {
										bvid := snap.Track.BVID
										mobCompactPill(nil, fmt.Sprintf("%dP 分集", snap.Track.TotalPages), colorWhite.Alpha(0.12), textSub).Key("mob-np-pages").OnClick(func() {
											a.nowPlayingOpen.Set(false)
											a.OpenVideoDetail(bvid)
										})
									}
									if snap.StatusText != "" {
										ui.Text(snap.StatusText).Style(style.FontSize(11.5), style.TextColor(npMobPal.Accent), style.SingleLine(true))
									}
								})
							})
							ui.Row().Style(
								style.Grow(1),
								style.Justify(style.End),
								style.Align(style.Center),
								style.Gap(10),
							).Children(func() {
								a.renderMobileRoomButton(textSub, npMobPal.Accent)
								mobCircleIconBtn(iconComment, 18, 36, textSub, style.Transparent, "查看评论").Key("mob-np-cmt").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.commentSheetOpen.Set(true)
										a.commentMobileFloorID.Set("")
										a.EnsureCommentsLoaded(*tr)
									}
								})
								ui.Dynamic(func() {
									a.cacheVer.Get()
									tr := getSnap().Track
									if tr == nil {
										return
									}
									tCopy := *tr
									if pct, busy := a.downloadPct(tCopy.Key()); busy {
										ui.Textf("%d%%", pct).Style(style.FontSize(11), style.FontWeight(700), style.FontFeatures("tnum"), style.TextColor(npMobPal.Accent), style.Padding(0, 6), style.NoWrap(true))
									} else if a.cacheMgr != nil && a.cacheMgr.IsPinned(tCopy.Key()) {
										mobCircleIconBtn(iconCheck, 18, 36, npMobPal.Accent, style.Transparent, "已离线下载").Key("mob-np-dl-done").OnClick(func() {
											a.showToast("已离线下载，无网也可播放")
										})
									} else {
										mobCircleIconBtn(iconDownload, 18, 36, textSub, style.Transparent, "离线下载").Key("mob-np-dl").OnClick(func() {
											a.DownloadTrack(tCopy)
										})
									}
								})
								mobCircleIconBtn(iconPlus, 18, 36, textSub, style.Transparent, "添加到歌单").Key("mob-np-addpl").OnClick(func() {
									if tr := a.player.Snapshot().Track; tr != nil {
										a.openAddToPlaylistModal(*tr)
									}
								})
							})
						})
					})
				})

				// 触屏进度条（44px 有效触控高，轨道视觉居中）
				ui.Column().Style(style.Width(style.Fill), style.Gap(0)).Children(func() {
					mobScrubber(
						func() time.Duration {
							a.playTick.Get()
							a.playerVer.Get()
							return a.player.Snapshot().Position
						},
						func() time.Duration { return getSnap().Duration },
						func() float64 { return getSnap().Speed },
						func() bool { return getSnap().Playing },
						func() style.Color { return colorWhite.Alpha(0.20) },
						func() style.Color { return colorWhite.Alpha(0.95) },
						44,
						func(target time.Duration) {
							if a.player.Snapshot().Track != nil {
								a.player.Seek(target)
							}
						},
					).Key("mob-np-scrubber").Style(style.Width(style.Fill))
					ui.Row().Style(style.Width(style.Fill), style.Padding(0, 6), style.Margin(-6, 0, 0, 0), style.Justify(style.SpaceBetween)).Children(func() {
						ui.Text(func() string {
							a.playTick.Get()
							a.playerVer.Get()
							return formatDuration(a.player.Snapshot().Position)
						}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true))
						ui.Text(func() string {
							return formatDuration(getSnap().Duration)
						}).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(textMuted), style.NoWrap(true))
					})
				})

				// 旗舰主播控栏
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Padding(4, 4, 0, 4)).Children(func() {
					ui.Dynamic(func() {
						mode := getSnap().LoopMode
						loopIcon := loopModeIcon(mode)
						loopColor := textSub
						if mode != player.LoopList {
							loopColor = npMobPal.Accent
						}
						mobCircleIconBtn(loopIcon, 20, 40, loopColor, style.Transparent, "播放模式："+mode.Label()).Key("mob-np-loop").OnClick(func() {
							a.mobileLoopSheetOpen.Set(true)
						})
					})
					mobCircleIconBtn(iconPrev, 26, 46, textMain, style.Transparent, "上一首").Key("mob-np-prev").OnClick(func() {
						a.player.Previous()
					})
					mobHeroPlayButton(func() bool { return getSnap().Playing }).Key("mob-np-play").OnClick(func() {
						a.player.TogglePlayPause()
					})
					mobCircleIconBtn(iconNext, 26, 46, textMain, style.Transparent, "下一首").Key("mob-np-next").OnClick(func() {
						a.player.Next()
					})
					ui.Dynamic(func() {
						lrcColor := textSub
						if a.mobileNPLyrics.Get() {
							lrcColor = npMobPal.Accent
						}
						mobCircleIconBtn(iconLyrics, 20, 40, lrcColor, style.Transparent, "切换歌词").Key("mob-np-lrc").OnClick(func() {
							if a.player.Snapshot().VideoMode != player.VideoOff {
								a.setVideoModeWithWindow(player.VideoOff)
							}
							a.mobileNPLyrics.Set(!a.mobileNPLyrics.Peek())
						})
					})
				})
			})
		})
	})

	ui.Show(a.queueDrawerOpen.Get, func() {
		a.renderMobileQueueSheet(func() mobilePalette { return npMobPal })
	})
	ui.Show(func() bool {
		return a.mobileTrackSheetOpen.Get() && a.mobileTrackSheetTarget.Get() != nil
	}, a.renderMobileTrackActionSheet)
	ui.Show(func() bool {
		return a.mobileConfirmOpen.Get() && a.mobileConfirmPending.Get() != nil
	}, a.renderMobileConfirmSheet)
}

func (a *App) renderMobileMiniLyricPreview(textMain, textMuted style.Color) {
	activeLine := ui.NewMemo(func() struct {
		text  string
		trans string
	} {
		a.lyricsVer.Get()
		a.playTick.Get()
		a.playerVer.Get()
		snap := a.player.Snapshot()

		a.dataMu.RLock()
		doc := a.lyricDoc
		offset := a.lyricOffset
		a.dataMu.RUnlock()

		if doc == nil || len(doc.Lines) == 0 {
			return struct{ text, trans string }{}
		}
		line := doc.Lines[0].Text
		trans := ""
		if idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset); idx >= 0 {
			line = doc.Lines[idx].Text
			trans = doc.Lines[idx].Trans
		}
		if strings.TrimSpace(line) == "" {
			return struct{ text, trans string }{}
		}
		return struct{ text, trans string }{text: line, trans: trans}
	})

	ui.Show(func() bool { return activeLine.Get().text != "" }, func() {
		preview := ui.Column().Key("mob-np-lrc-preview").Style(
			style.Width(style.Fill),
			style.MinHeight(44),
			style.Padding(4, 10),
			style.Radius(10),
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Gap(2),
			style.Cursor(style.CursorPointer),
		)
		preview.Children(func() {
			ui.Text(func() string { return activeLine.Get().text }).Style(
				style.FontSize(13.5),
				style.FontWeight(600),
				style.TextColor(textMain.Alpha(0.86)),
				style.TextAlign(style.Center),
				style.SingleLine(true),
			)
			ui.Show(func() bool { return activeLine.Get().trans != "" }, func() {
				ui.Text(func() string { return activeLine.Get().trans }).Style(
					style.FontSize(11.5),
					style.TextColor(textMuted),
					style.TextAlign(style.Center),
					style.SingleLine(true),
				)
			})
		})
		preview.OnClick(func() {
			if a.player.Snapshot().VideoMode == player.VideoOff {
				a.mobileNPLyrics.Set(true)
			}
		})
	})
}

func (a *App) renderMobileVideoFullScreen(getVideo func() player.VideoInstance) {
	c := ui.Current()
	textMain := colorWhite
	textSub := style.RGBA(235, 238, 245, 0.80)

	getSnap := func() player.Snapshot {
		a.playerVer.Get()
		return a.player.Snapshot()
	}

	moveSeq := ui.NewSignal(0)
	idleHidden := ui.NewSignal(false)

	type hideKey struct {
		playing bool
		seq     int
	}
	ui.Watch(func() hideKey {
		return hideKey{
			playing: getSnap().Playing,
			seq:     moveSeq.Get(),
		}
	}, func(k, _ hideKey) {
		if !k.playing {
			idleHidden.Set(false)
			return
		}
		if a.isHeadless {
			return
		}
		cancel := c.After(3500*time.Millisecond, func() {
			idleHidden.Set(true)
		})
		ui.OnCleanup(cancel)
	})

	controlsVisible := ui.NewMemo(func() bool {
		return !getSnap().Playing || !idleHidden.Get()
	})

	stage := ui.Box().Key("mob-video-stage").Style(
		style.Position(style.Absolute),
		style.Top(func() style.Length { return style.Px(-c.SafeArea().Get().Top) }),
		style.Left(func() style.Length { return style.Px(-c.SafeArea().Get().Left) }),
		style.Right(func() style.Length { return style.Px(-c.SafeArea().Get().Right) }),
		style.Bottom(func() style.Length { return style.Px(-c.SafeArea().Get().Bottom) }),
		style.Background(style.Hex("#050608")),
	)
	stage.OnClick(func() {
		if controlsVisible.Peek() && a.player.Snapshot().Playing {
			idleHidden.Set(true)
		} else {
			idleHidden.Set(false)
			bumpSig(moveSeq)
		}
	})

	padL := func() float32 { return max(float32(18), c.SafeArea().Get().Left+12) }
	padR := func() float32 { return max(float32(18), c.SafeArea().Get().Right+12) }
	padT := func() float32 { return max(float32(12), c.SafeArea().Get().Top+8) }
	padB := func() float32 { return max(float32(14), c.SafeArea().Get().Bottom+8) }

	stage.Children(func() {
		ui.DynamicOn(getVideo, func(vp player.VideoInstance) {
			if vp != nil {
				vp.Render().Key("stage-video")
			}
		})

		ui.Show(func() bool {
			return getVideo() == nil || !getSnap().VideoReady
		}, func() {
			ui.Column().Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Background(style.Hex("#050608")),
				style.Align(style.Center),
				style.Justify(style.Center),
			).PassThrough(true).Children(func() {
				ui.Text("正在加载原视频画面…").Style(style.FontSize(14), style.TextColor(textMain))
			})
		})

		// MV 叠加歌词
		activeMVLine := ui.NewMemo(func() struct {
			text  string
			trans string
		} {
			if !a.mvLyricsVisible.Get() {
				return struct{ text, trans string }{}
			}
			a.lyricsVer.Get()
			a.playTick.Get()
			snap := getSnap()
			a.dataMu.RLock()
			doc := a.lyricDoc
			offset := a.lyricOffset
			a.dataMu.RUnlock()
			if doc == nil || len(doc.Lines) == 0 {
				return struct{ text, trans string }{}
			}
			if idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset); idx >= 0 {
				ln := doc.Lines[idx]
				return struct{ text, trans string }{text: ln.Text, trans: ln.Trans}
			}
			return struct{ text, trans string }{}
		})

		ui.Show(func() bool { return activeMVLine.Get().text != "" }, func() {
			ui.Row().Style(
				style.Position(style.Absolute),
				style.Left(24),
				style.Right(24),
				style.Bottom(func() style.Length {
					if controlsVisible.Get() {
						return style.Px(104 + padB())
					}
					return style.Px(max(float32(20), c.SafeArea().Get().Bottom+12))
				}),
				style.Justify(style.Center),
			).PassThrough(true).Children(func() {
				ui.Column().Style(style.Padding(6, 16), style.Radius(12), style.Background(style.RGBA(0, 0, 0, 0.56)), style.Align(style.Center), style.Gap(2)).Children(func() {
					ui.Text(func() string { return activeMVLine.Get().text }).Style(style.FontSize(17), style.FontWeight(700), style.TextColor(textMain), style.TextAlign(style.Center))
					ui.Show(func() bool { return activeMVLine.Get().trans != "" }, func() {
						ui.Text(func() string { return activeMVLine.Get().trans }).Style(style.FontSize(12.5), style.TextColor(textSub), style.TextAlign(style.Center))
					})
				})
			})
		})

		// 控制栏（顶栏 + 底栏）
		ui.Show(controlsVisible.Get, func() {
			ui.Row().Style(
				style.Position(style.Absolute),
				style.Top(0),
				style.Left(0),
				style.Right(0),
				style.Padding(func() style.Edges {
					return style.Edges{Top: padT(), Right: padR(), Bottom: 12, Left: padL()}
				}),
				style.Justify(style.SpaceBetween),
				style.Align(style.Center),
				style.Gap(10),
				ui.GradientFill(ui.LinearGradient{
					From:  style.RGBA(0, 0, 0, 0.78),
					To:    style.RGBA(0, 0, 0, 0),
					Angle: 180,
				}),
			).Children(func() {
				ui.Row().Style(style.Gap(10), style.Align(style.Center), style.Grow(1), style.MinWidth(0)).Children(func() {
					mobCircleIconBtn(iconExitFull, 19, 36, textMain, colorWhite.Alpha(0.14), "退出全屏").Key("mob-fs-exit").OnClick(func() {
						a.setVideoModeWithWindow(player.VideoCover)
					})
					ui.Text(func() string {
						if tr := getSnap().Track; tr != nil {
							return a.trackTitle(*tr)
						}
						return ""
					}).Style(style.FontSize(14.5), style.FontWeight(700), style.TextColor(textMain), style.SingleLine(true), style.Grow(1))
				})
				ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
					ui.Dynamic(func() {
						lrcBg := colorWhite.Alpha(0.16)
						lrcFg := textMain
						if a.mvLyricsVisible.Get() {
							lrcBg = colorWhite
							lrcFg = colorInk
						}
						mobActionPill(nil, "歌词", lrcBg, lrcFg, 28).Key("mob-fs-lrc").OnClick(func() {
							a.SetMVLyricsVisible(!a.mvLyricsVisible.Peek())
						})
					})
					mobActionPill(nil, "纯音频", colorWhite.Alpha(0.16), textMain, 28).Key("mob-fs-audio").OnClick(func() {
						a.setVideoModeWithWindow(player.VideoOff)
					})
				})
			})

			ui.Column().Style(
				style.Position(style.Absolute),
				style.Left(0),
				style.Right(0),
				style.Bottom(0),
				style.Padding(func() style.Edges {
					return style.Edges{Top: 14, Right: padR(), Bottom: padB(), Left: padL()}
				}),
				style.Gap(8),
				ui.GradientFill(ui.LinearGradient{
					From:  style.RGBA(0, 0, 0, 0),
					To:    style.RGBA(0, 0, 0, 0.84),
					Angle: 180,
				}),
			).Children(func() {
				mobScrubber(
					func() time.Duration {
						a.playTick.Get()
						a.playerVer.Get()
						return a.player.Snapshot().Position
					},
					func() time.Duration { return getSnap().Duration },
					func() float64 { return getSnap().Speed },
					func() bool { return getSnap().Playing },
					func() style.Color { return colorWhite.Alpha(0.24) },
					func() style.Color { return colorWhite.Alpha(0.95) },
					44,
					func(target time.Duration) {
						if a.player.Snapshot().Track != nil {
							a.player.Seek(target)
						}
					},
				).Key("mob-fs-scrubber").Style(style.Width(style.Fill))
				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
					ui.Row().Style(style.Gap(14), style.Align(style.Center)).Children(func() {
						mobCircleIconBtn(iconPrev, 20, 38, textMain, style.Transparent, "上一首").Key("mob-fs-prev").OnClick(func() {
							a.player.Previous()
						})
						playButton(func() bool { return getSnap().Playing }, 24, func() style.Color { return textMain }).Key("mob-fs-play").OnClick(func() {
							a.player.TogglePlayPause()
						})
						mobCircleIconBtn(iconNext, 20, 38, textMain, style.Transparent, "下一首").Key("mob-fs-next").OnClick(func() {
							a.player.Next()
						})
					})
					ui.Text(func() string {
						a.playTick.Get()
						snap := getSnap()
						return fmt.Sprintf("%s / %s", formatDuration(snap.Position), formatDuration(snap.Duration))
					}).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(textSub), style.NoWrap(true))
				})
			})
		})
	})
}

// ---------------------------------------------------------------------------
// Vaul 风格原生跟手拖拽底部抽屉（弹簧滑入 + 越界橡皮筋 + 速度甩动关闭 + 背景微缩景深）
// ---------------------------------------------------------------------------

func (a *App) renderMobileBottomSheet(
	key string,
	getTitle func() string,
	closeLabel string,
	maxHeightFrac float32,
	getMP func() mobilePalette,
	onClose func(),
	body func(),
) {
	a.renderMobileBottomSheetWithHeader(
		key,
		maxHeightFrac,
		getMP,
		onClose,
		func(dismiss func()) {
			ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(10)).Children(func() {
				ui.Text(getTitle).Style(
					style.FontSize(17),
					style.FontWeight(700),
					style.TextColor(func() style.Color { return getMP().Text }),
					style.SingleLine(true),
					style.Grow(1),
					style.MinWidth(0),
				)
				ui.Dynamic(func() {
					mp := getMP()
					mobCircleIconBtn(iconClose, 16, 34, mp.TextSub, mp.SurfaceRaised, closeLabel).Key(key + "-close").Style(style.NoShrink(true)).OnClick(func() {
						dismiss()
					})
				})
			})
		},
		body,
	)
}

func (a *App) renderMobileBottomSheetWithHeader(
	key string,
	maxHeightFrac float32,
	getMP func() mobilePalette,
	onClose func(),
	header func(dismiss func()),
	body func(),
) {
	c := ui.Current()
	sheetMaxH := func() float32 {
		h := c.Size().Get().Height
		if h <= 0 {
			h = 844
		}
		sa := c.SafeArea().Get()
		avail := max(float32(220), h-sa.Top-sa.Bottom-24)
		return min(h*maxHeightFrac, avail)
	}
	peekMaxH := func() float32 {
		h := c.Size().Peek().Height
		if h <= 0 {
			h = 844
		}
		sa := c.SafeArea().Peek()
		avail := max(float32(220), h-sa.Top-sa.Bottom-24)
		return min(h*maxHeightFrac, avail)
	}

	initH := float32(0)
	if !a.isHeadless {
		initH = peekMaxH()
	}
	shift := ui.NewAnimated(float32(0), ui.Animation{Spring: vaulSheetSpring})

	// 将抽屉展开进度实时同步给底层页面 Vaul 微缩景深，卸载时清零
	ui.Watch(func() float32 {
		sh := shift.Get()
		if sh <= 0 {
			return 1
		}
		return max(float32(0), 1-sh/max(float32(220), sheetMaxH()))
	}, func(d, _ float32) {
		a.mobSheetDepth.Set(d)
	})
	ui.OnCleanup(func() {
		a.mobSheetDepth.Set(0)
	})

	dismiss := func() {
		c.Blur()
		onClose()
	}

	attachDrag := func(el ui.Element) {
		var pressY, lastY, velY, pull float32
		var lastT time.Time
		var pressing, dragged bool
		el.OnPointer(func(ev ui.PointerEvent) {
			if a.isHeadless {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				if ev.Button == 0 {
					pressing = true
					dragged = false
					pressY = ev.Y
					lastY = ev.Y
					lastT = time.Now()
					velY = 0
					pull = 0
				}
			case ui.PointerMove:
				if !pressing {
					return
				}
				now := time.Now()
				dt := float32(now.Sub(lastT).Seconds())
				if dt > 0.001 {
					velY = (ev.Y - lastY) / dt
				}
				lastY = ev.Y
				lastT = now
				pull = ev.Y - pressY
				if !dragged && abs32(pull) > 6 {
					dragged = true
				}
				if dragged {
					shift.Jump(ui.Rubberband(pull, 0, peekMaxH(), 140))
				}
			case ui.PointerRelease, ui.PointerCancel:
				if !pressing {
					return
				}
				pressing = false
				if !dragged {
					return
				}
				dragged = false
				if pull > 96 || (pull > 24 && velY > 520) {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					dismiss()
					return
				}
				shift.Set(0)
			}
		})
	}

	ui.Overlay(func() {
		backdropAttrs := []style.Attr{
			style.Position(style.Absolute),
			style.Top(0),
			style.Left(0),
			style.Right(0),
			style.Bottom(0),
			style.Background(func() style.Color {
				mp := getMP()
				sh := shift.Get()
				open := float32(1)
				if sh > 0 {
					open = max(float32(0), 1-sh/max(float32(220), sheetMaxH()))
				}
				// Color.Alpha 对原有透明度做乘法，直接传 open 即可避免重复衰减。
				return mp.Overlay.Alpha(open)
			}),
		}
		if !a.isHeadless {
			backdropAttrs = append(backdropAttrs,
				style.Enter(style.Opacity(0)),
				style.Exit(style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Opacity: true}),
			)
		}
		backdrop := ui.Box().Key(key + "-bg").Style(backdropAttrs...)
		backdrop.OnClick(func() {
			dismiss()
		})

		backdrop.Children(func() {
			// 外层容器负责软键盘避让：当 SafeArea.Bottom 含软键盘高度 (>80) 时整体将抽屉抬升至键盘上方，
			// 避免内部 Padding.Bottom 吃光 MaxHeight 导致 0.42 高度表单抽屉被压扁。
			ui.Column().Style(
				style.Width(style.Fill),
				style.Height(style.Fill),
				style.Justify(style.End),
				style.Padding(func() style.Edges {
					sa := c.SafeArea().Get()
					if sa.Bottom > 80 {
						return style.Edges{Top: sa.Top + 12, Bottom: sa.Bottom}
					}
					return style.Edges{Top: sa.Top + 12}
				}),
			).Children(func() {
				sheetAttrs := []style.Attr{
					style.Width(style.Fill),
					style.MaxHeight(func() style.Length { return style.Px(sheetMaxH()) }),
					style.Padding(func() style.Edges {
						sb := c.SafeArea().Get().Bottom
						bot := max(float32(28), sb+18)
						if sb > 80 {
							bot = 16
						}
						return style.Edges{Top: 10, Right: 18, Bottom: bot, Left: 18}
					}),
					style.Background(func() style.Color { return getMP().SheetBg }),
					style.Shadow(style.BoxShadow{X: 0, Y: -8, Blur: 30, Spread: 0, Color: style.RGBA(0, 0, 0, 0.30)}),
					style.Gap(14),
					style.Radius(24, 24, 0, 0),
					ui.LivePose(func() style.Transform {
						sh := shift.Get()
						if abs32(sh) <= 0.25 {
							return style.Transform{}
						}
						return style.Transform{Y: sh}
					}),
				}
				if !a.isHeadless && initH > 0 {
					sheetAttrs = append(sheetAttrs,
						style.Enter(style.Y(initH)),
						style.Exit(style.Y(initH)),
						ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true}),
					)
				}
				sheet := ui.Column().Key(key + "-panel").Style(sheetAttrs...)
				// 拦截面板内点击，避免误触背板关闭
				sheet.OnClick(func() {})
				attachDrag(sheet)
				sheet.Children(func() {
					headerGrab := ui.Column().Key(key+"-grab").Style(style.Width(style.Fill), style.Gap(10))
					attachDrag(headerGrab)
					headerGrab.Children(func() {
						ui.Box().Style(
							style.Width(40),
							style.Height(4.5),
							style.Radius(2.5),
							style.Background(func() style.Color { return getMP().TextSub.Alpha(0.55) }),
							style.AlignSelf(style.Center),
						)
						header(dismiss)
					})

					body()
				})
			})
		})
	})
}

func (a *App) renderMobileQueueSheet(getMP func() mobilePalette) {
	c := ui.Current()
	getListH := func() float32 {
		h := c.Size().Get().Height
		if h <= 0 {
			h = 844
		}
		sa := c.SafeArea().Get()
		avail := max(float32(160), h-sa.Top-sa.Bottom-150)
		return min(float32(430), min(avail, max(float32(220), h*0.50)))
	}

	a.renderMobileBottomSheet(
		"mob-q",
		func() string {
			a.playerVer.Get()
			a.roomVer.Get()
			cnt := len(a.player.Snapshot().Queue)
			if a.room != nil && a.room.Snapshot().Active() {
				return fmt.Sprintf("共享队列 (%d)", cnt)
			}
			return fmt.Sprintf("待播队列 (%d)", cnt)
		},
		"关闭队列",
		0.72,
		getMP,
		func() { a.queueDrawerOpen.Set(false) },
		func() {
			ui.Dynamic(func() {
				a.playerVer.Get()
				a.roomVer.Get()
				mp := getMP()
				snap := a.player.Snapshot()
				var rSnap room.Snapshot
				if a.room != nil {
					rSnap = a.room.Snapshot()
				}
				if len(snap.Queue) == 0 {
					mobEmptyState(iconQueue, "队列还是空的", "点选任意歌曲即可开始播放", "", "", nil, mp)
					return
				}
				ui.ScrollView().Key("mob-q-scroll").Style(
					style.Height(func() style.Length { return style.Px(getListH()) }),
					style.Width(style.Fill),
				).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
						for i, item := range snap.Queue {
							idx := i
							tr := item
							active := idx == snap.QueueIndex
							bg := style.Transparent
							titleColor := mp.Text
							if active {
								bg = mp.AccentSoft
								titleColor = mp.Accent
							}
							getBmp := func() *ui.Bitmap {
								a.coverVer.Get()
								bmp, _ := a.getCover(tr.CoverURL)
								return bmp
							}
							row := ui.Row().Key(fmt.Sprintf("mob-q-%d-%s", idx, tr.Key())).Style(
								style.Width(style.Fill),
								style.Padding(8, 8),
								style.Radius(12),
								style.Background(bg),
								style.Align(style.Center),
								style.Gap(10),
								style.Cursor(style.CursorPointer),
							)
							row.Children(func() {
								ui.Box().Key(fmt.Sprintf("mob-q-cov-%d-%s", idx, tr.Key())).Style(
									style.Width(44),
									style.Height(34),
								).Children(func() {
									renderFadeCoverWithPlaceholder(getBmp, 14, func() style.Color { return mp.TextMuted }, func() style.Color { return mp.SurfaceRaised }, style.Radius(7))
								})
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text(func() string { return a.trackTitle(tr) }).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(titleColor), style.SingleLine(true))
									addedBy := ""
									if rSnap.Active() {
										addedBy = rSnap.AddedByAt(idx)
									}
									ui.Text(func() string { return roomQueueSubtitle(a.trackSubtitle(tr), addedBy) }).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true))
								})
								mobCircleIconBtn(iconClose, 14, 30, mp.TextMuted, style.Transparent, "移除").Key(fmt.Sprintf("mob-q-rm-%d", idx)).OnClick(func() {
									a.player.RemoveFromQueue(idx)
								})
							})
							row.OnClick(func() {
								a.player.PlayAt(idx)
							})
						}
					})
				})
			})
		},
	)
}

func (a *App) renderMobileLoginSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-login",
		func() string { return "登录 B 站账号" },
		"关闭登录",
		0.78,
		a.mobilePalette,
		func() { a.CloseLoginModal() },
		func() {
			ui.Text("登录后可同步个人收藏夹、订阅合集、稍后再看并解锁高音质").Style(
				style.FontSize(12.5),
				style.TextColor(func() style.Color { return a.mobilePalette().TextSub }),
			)

			mobSegmentedControl("mob-login-tab", []string{"扫码登录", "粘贴 Cookie"}, a.loginTab.Get, a.mobilePalette, func(idx int) {
				c.Blur()
				a.loginTab.Set(idx)
			})

			ui.DynamicOn(a.loginTab.Get, func(tab int) {
				if tab == 0 {
					ui.Dynamic(func() {
						a.accountVer.Get()
						mp := a.mobilePalette()
						a.dataMu.RLock()
						qr := a.loginQRBmp
						qrURL := a.loginQRURL
						qrStatus := a.loginStatus
						a.dataMu.RUnlock()

						ui.Column().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(14), style.Padding(6, 0)).Children(func() {
							ui.Box().Style(style.Width(196), style.Height(196), 
								style.Radius(16),
								style.Background(colorWhite),
								style.Padding(12),
								style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 20, Spread: 0, Color: style.RGBA(0, 0, 0, 0.14)}),
							).Children(func() {
								if qr != nil {
									ui.Image(qr).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
								} else {
									ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
										ui.Text("正在加载二维码…").Style(style.FontSize(13), style.TextColor(style.Hex("#444444")))
									})
								}
							})

							if qrStatus != "" {
								ui.Text(qrStatus).Style(style.FontSize(12.5), style.TextColor(mp.TextSub), style.TextAlign(style.Center))
							}

							ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
								if qrURL != "" && !a.isHeadless {
									mobActionPill(nil, "复制扫码链接", mp.SurfaceRaised, mp.Text, 40).Key("mob-login-copy").Style(style.Grow(1)).OnClick(func() {
										mygo.Clipboard.WriteText(qrURL)
										a.showToast("已复制登录链接，可发给另一台设备打开")
									})
								}
								mobActionPill(iconRefresh, "刷新二维码", mp.SurfaceRaised, mp.Text, 40).Key("mob-login-refresh").Style(style.Grow(1)).OnClick(func() {
									a.OpenLoginModal()
								})
							})
						})
					})
					return
				}

				ui.Column().Style(style.Width(style.Fill), style.Gap(12), style.Padding(4, 0)).Children(func() {
					ui.Text("在手机浏览器登录 bilibili.com 后，复制 SESSDATA 或完整 Cookie 粘贴到下方：").
						Style(style.FontSize(12.5), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }))

					ui.Row().Style(
						style.Width(style.Fill),
						style.Height(48),
						style.Padding(0, 14),
						style.Radius(12),
						style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
						style.Align(style.Center),
					).Children(func() {
						inp := ui.TextInputBase(a.cookieInput).Placeholder("粘贴 SESSDATA 或完整 Cookie").OnSubmit(func() {
							c.Blur()
							a.dataMu.RLock()
							busy := a.cookieBusy
							a.dataMu.RUnlock()
							if !busy {
								a.LoginWithCookie(a.cookieInput.Peek())
							}
						})
						inp.Key("mob-cookie-input").FocusRing(false).Style(
							style.FontSize(13.5),
							style.TextColor(func() style.Color { return a.mobilePalette().Text }),
							style.Grow(1),
							style.MinWidth(0),
						)
					})

					ui.Dynamic(func() {
						a.accountVer.Get()
						mp := a.mobilePalette()
						a.dataMu.RLock()
						cookieStatus := a.cookieStatus
						cookieBusy := a.cookieBusy
						a.dataMu.RUnlock()

						if cookieStatus != "" {
							ui.Text(cookieStatus).Style(style.FontSize(12.5), style.TextColor(mp.Accent), style.TextAlign(style.Center))
						}

						lbl := "验证并登录"
						if cookieBusy {
							lbl = "校验中…"
						}
						mobActionPill(nil, lbl, mp.Accent, colorWhite, 44).Key("mob-cookie-submit").Style(style.Width(style.Fill)).Disabled(cookieBusy).OnClick(func() {
							c.Blur()
							a.LoginWithCookie(a.cookieInput.Peek())
						})
					})
				})
			})
		},
	)
}

func (a *App) renderMobileAddToPlaylistSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-addpl",
		func() string { return "添加到歌单" },
		"关闭",
		0.56,
		a.mobileSheetPalette,
		func() { a.addToPlModalOpen.Set(false) },
		func() {
			ui.Dynamic(func() {
				a.libraryVer.Get()
				tr := a.addToPlTrack.Get()
				if tr == nil {
					return
				}
				track := *tr
				mp := a.mobileSheetPalette()
				pls := a.store.Playlists()
				dedupOn := a.favoriteDedup.Get()
				noise := a.store.CustomNoiseWords()

				ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
					ui.Text(func() string { return a.trackTitle(track) }).Style(style.FontSize(13), style.TextColor(mp.TextSub), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
					mobCompactPill(iconEdit, "编辑歌名", mp.SurfaceRaised, mp.Text).Key("mob-addpl-edit-meta").OnClick(func() {
						a.addToPlModalOpen.Set(false)
						a.OpenEditTrackMeta(track)
					})
				})
				if videoURL := bilibiliVideoURL(track.BVID, track.Page); videoURL != "" {
					ui.Row().Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(8)).Children(func() {
						mobCompactPill(iconCopy, "复制 B 站链接", mp.SurfaceRaised, mp.Text).Key("mob-addpl-copy-link").OnClick(func() {
							a.copyTextWithToast(videoURL, "已复制视频链接")
						})
						if nativeShareSupported {
							mobCompactPill(iconShare, "分享…", mp.AccentSoft, mp.Accent).Key("mob-addpl-share").OnClick(func() {
								meta := a.resolveTrackDisplayRaw(track)
								shareText := meta.Title
								if meta.Artist != "" {
									shareText += " - " + meta.Artist
								}
								a.ShareContent(meta.Title, shareText, videoURL)
							})
						}
					})
				}
				if len(pls) == 0 {
					mobEmptyState(iconPlaylist, "还没有自建歌单", "先新建一个歌单再添加歌曲吧", "新建歌单", "mob-addpl-new", func() {
						a.addToPlModalOpen.Set(false)
						a.mobileNewPlSheetOpen.Set(true)
					}, mp)
					return
				}

				ui.ScrollView().Key("mob-addpl-scroll").Style(
					style.Height(func() style.Length {
						h := c.Size().Get().Height
						if h <= 0 {
							h = 844
						}
						sa := c.SafeArea().Get()
						avail := max(float32(120), h-sa.Top-sa.Bottom-200)
						return style.Px(min(float32(300), min(avail, h*0.36)))
					}),
					style.Width(style.Fill),
				).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						for _, item := range pls {
							pl := item
							dup := library.FindDuplicateInTracks(track, pl.Tracks, noise, dedupOn)
							btn := ui.Row().Key("mob-pick-pl-"+pl.ID).Style(
								style.Width(style.Fill),
								style.MinHeight(46),
								style.Padding(12, 14),
								style.Radius(12),
								style.Background(mp.SurfaceRaised),
								style.Align(style.Center),
								style.Justify(style.SpaceBetween),
								style.Gap(10),
								style.Cursor(style.CursorPointer),
							)
							btn.Children(func() {
								ui.Text(pl.Name).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
								ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
									if dup.Kind == library.DuplicateSameVideo {
										ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(mp.Surface)).Children(func() {
											ui.Text("已在歌单").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(mp.TextMuted), style.NoWrap(true))
										})
									} else if dup.Kind == library.DuplicateSameSong {
										ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(mp.AccentSoft)).Children(func() {
											ui.Text("已有同名").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(mp.Accent), style.NoWrap(true))
										})
									}
									ui.Textf("%d 首", len(pl.Tracks)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextSub), style.NoWrap(true))
								})
							})
							btn.OnClick(func() {
								a.RequestAddTrackToPlaylist(pl.ID, pl.Name, track)
							})
						}
					})
				})
			})
		},
	)
}

func (a *App) renderMobileNewPlaylistSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-newpl",
		func() string { return "新建本地歌单" },
		"关闭",
		0.42,
		a.mobileSheetPalette,
		func() { a.mobileNewPlSheetOpen.Set(false) },
		func() {
			ui.Row().Style(
				style.Width(style.Fill),
				style.Height(46),
				style.Padding(0, 14),
				style.Radius(12),
				style.Background(func() style.Color { return a.mobileSheetPalette().SurfaceRaised }),
				style.Align(style.Center),
			).Children(func() {
				inp := ui.TextInputBase(a.newPlaylistName).Placeholder("输入歌单名称…").OnSubmit(func() {
					if strings.TrimSpace(a.newPlaylistName.Peek()) != "" {
						c.Blur()
						a.createPlaylistFromInput()
						a.mobileNewPlSheetOpen.Set(false)
					}
				})
				inp.Key("mob-new-pl-inp").FocusRing(false).Style(
					style.FontSize(14),
					style.TextColor(func() style.Color { return a.mobileSheetPalette().Text }),
					style.Grow(1),
					style.MinWidth(0),
				)
			})
			ui.Dynamic(func() {
				mp := a.mobileSheetPalette()
				mobActionPill(nil, "创建歌单", mp.AccentSolid, colorWhite, 44).Key("mob-new-pl-submit").Style(style.Width(style.Fill)).OnClick(func() {
					if strings.TrimSpace(a.newPlaylistName.Peek()) != "" {
						c.Blur()
						a.createPlaylistFromInput()
						a.mobileNewPlSheetOpen.Set(false)
					}
				})
			})
		},
	)
}

// renderMobileRenamePlaylistSheet 移动端歌单重命名底部抽屉：预填原名，回车或主色按钮保存，支持拖拽与遮罩关闭。
func (a *App) renderMobileRenamePlaylistSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-renamepl",
		func() string { return "重命名歌单" },
		"关闭",
		0.42,
		a.mobilePalette,
		func() { a.closeRenamePlaylist() },
		func() {
			form := ui.Column().Key("mob-renamepl-form").Style(style.Width(style.Fill), style.Gap(14))
			form.OnShortcut(0, ui.KeyEscape, func() {
				c.Blur()
				a.closeRenamePlaylist()
			})
			form.OnShortcut(0, ui.KeyBack, func() {
				c.Blur()
				a.closeRenamePlaylist()
			})
			form.Children(func() {
				ui.Text(func() string {
					a.libraryVer.Get()
					pl, ok := a.playlistByID(a.renamePlID.Get())
					if !ok {
						return ""
					}
					return fmt.Sprintf("当前名称：%s · 共 %d 首", pl.Name, len(pl.Tracks))
				}).Style(
					style.FontSize(13),
					style.TextColor(func() style.Color { return a.mobilePalette().TextSub }),
					style.SingleLine(true),
				)
				ui.Row().Style(
					style.Width(style.Fill),
					style.Height(46),
					style.Padding(0, 14),
					style.Radius(12),
					style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
					style.Align(style.Center),
				).Children(func() {
					inp := ui.TextInputBase(a.renamePlInput).Placeholder("输入新的歌单名称…").OnSubmit(func() {
						c.Blur()
						a.submitRenamePlaylist()
					})
					inp.Key("mob-renamepl-inp").Label("新的歌单名称").AutoFocus().FocusRing(false).Style(
						style.FontSize(14),
						style.TextColor(func() style.Color { return a.mobilePalette().Text }),
						style.Grow(1),
						style.MinWidth(0),
					)
					inp.SetTextSelection(0, math.MaxInt)
					a.renamePlInputEl = inp
					ui.OnCleanup(func() {
						if a.renamePlInputEl == inp {
							a.renamePlInputEl = nil
						}
					})
				})
				ui.Dynamic(func() {
					mp := a.mobilePalette()
					mobActionPill(nil, "保存名称", mp.Accent, colorWhite, 44).Key("mob-renamepl-save").Style(style.Width(style.Fill)).OnClick(func() {
						c.Blur()
						a.submitRenamePlaylist()
					})
				})
			})
		},
	)
}

func (a *App) renderMobileLyricSearchSheet() {
	c := ui.Current()
	getMP := a.mobileSheetPalette
	getListH := func() float32 {
		h := c.Size().Get().Height
		if h <= 0 {
			h = 844
		}
		sa := c.SafeArea().Get()
		avail := max(float32(120), h-sa.Top-sa.Bottom-200)
		return min(float32(360), min(avail, max(float32(150), h*0.46)))
	}

	a.renderMobileBottomSheet(
		"mob-lrc",
		func() string {
			if a.lyricModalNetEaseOnly.Get() {
				return "搜索并绑定网易云歌曲"
			}
			return "搜索并更换歌词"
		},
		"关闭搜词",
		0.86,
		getMP,
		func() {
			a.lyricModalOpen.Set(false)
			a.lyricModalNetEaseOnly.Set(false)
		},
		func() {
			ui.Row().Style(
				style.Width(style.Fill),
				style.Height(42),
				style.Padding(0, 6, 0, 14),
				style.Radius(21),
				style.Background(func() style.Color { return getMP().SurfaceRaised }),
				style.Align(style.Center),
				style.Gap(8),
			).Children(func() {
				ui.Icon(iconSearch).Style(style.Width(15), style.Height(15), style.TextColor(func() style.Color { return getMP().TextMuted }))
				inp := ui.TextInputBase(a.lyricSearchInput).Placeholder("输入歌名或歌手名…").OnSubmit(func() {
					c.Blur()
					a.SearchLyricCandidates(a.lyricSearchInput.Peek())
				})
				inp.Key("mob-lrc-input").FocusRing(false).Style(
					style.FontSize(14),
					style.TextColor(func() style.Color { return getMP().Text }),
					style.Grow(1),
					style.MinWidth(0),
				)
				ui.Show(func() bool { return a.lyricSearchInput.Get() != "" }, func() {
					mp := getMP()
					mobCircleIconBtn(iconClose, 12, 26, mp.Text, mp.TextMuted.Alpha(0.24), "清空").Key("mob-lrc-clear").OnClick(func() {
						a.lyricSearchInput.Set("")
					})
				})
				ui.Dynamic(func() {
					mp := getMP()
					mobActionPill(nil, "搜索", mp.Accent, colorWhite, 30).Key("mob-lrc-search-btn").OnClick(func() {
						c.Blur()
						a.SearchLyricCandidates(a.lyricSearchInput.Peek())
					})
				})
			})

			ui.Dynamic(func() {
				a.lyricsVer.Get()
				mp := getMP()
				listH := getListH()

				a.dataMu.RLock()
				searching := a.lyricSearching
				cands := append([]lyrics.Candidate(nil), a.lyricCandidates...)
				a.dataMu.RUnlock()

				if searching {
					ui.Column().Style(style.Width(style.Fill), style.Height(listH), style.Align(style.Center), style.Justify(style.Center), style.Gap(8)).Children(func() {
						ui.Text("正在检索网易云音乐与 LRCLIB…").Style(style.FontSize(13), style.TextColor(mp.TextSub))
					})
					return
				}
				if len(cands) == 0 {
					ui.Column().Style(style.Width(style.Fill), style.Height(min(listH, 160)), style.Align(style.Center), style.Justify(style.Center), style.Gap(6)).Children(func() {
						ui.Text("未找到相关歌词").Style(style.FontSize(14), style.FontWeight(600), style.TextColor(mp.Text))
						ui.Text("试试输入更简短的歌名或「歌名 歌手」后点搜索").Style(style.FontSize(12), style.TextColor(mp.TextSub), style.TextAlign(style.Center))
					})
					return
				}

				ui.ScrollView().Key("mob-lrc-cand-scroll").KeyboardDismiss().Style(style.Height(listH), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
						for i, item := range cands {
							cand := item
							row := ui.Row().Key(fmt.Sprintf("mob-lrc-cand-%d", i)).Style(
								style.Width(style.Fill),
								style.Padding(10, 12),
								style.Radius(12),
								style.Background(mp.SurfaceRaised),
								style.Align(style.Center),
								style.Justify(style.SpaceBetween),
								style.Gap(10),
								style.Cursor(style.CursorPointer),
							).Role(ui.RoleButton).Label(cand.Title + " " + cand.Artist)
							row.Children(func() {
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
									ui.Text(cand.Title).Style(style.FontSize(14), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true))
									sub := fmt.Sprintf("%s · %s", cand.Artist, cand.Source)
									if cand.Source == "LRCLIB" && strings.TrimSpace(cand.Synced) != "" {
										sub += " · 同步"
									}
									ui.Text(sub).Style(style.FontSize(11.5), style.TextColor(mp.TextSub), style.SingleLine(true))
								})
								if cand.Duration > 0 {
									ui.Text(formatSeconds(cand.Duration)).Style(style.FontSize(12), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.NoWrap(true))
								}
							})
							row.OnClick(func() {
								a.ApplyLyricCandidate(cand)
							})
						}
					})
				})
			})
		},
	)
}

// renderMobileLoopModeSheet 移动端播放模式三选一底部抽屉。
func (a *App) renderMobileLoopModeSheet() {
	mp := mobilePaletteFor(true)
	a.renderMobileBottomSheet(
		"mob-loop",
		func() string { return "选择播放模式" },
		"关闭",
		0.46,
		func() mobilePalette { return mp },
		func() { a.mobileLoopSheetOpen.Set(false) },
		func() {
			ui.Dynamic(func() {
				a.playerVer.Get()
				curMode := a.player.Snapshot().LoopMode
				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					for _, item := range allLoopModeOptions {
						opt := item
						active := curMode == opt.mode
						rowBg := mp.SurfaceRaised
						fg := mp.Text
						if active {
							rowBg = mp.AccentSoft
							fg = mp.Accent
						}
						row := ui.Row().Key(fmt.Sprintf("mob-loop-opt-%d", int(opt.mode))).
							Role(ui.RoleButton).Label(opt.name).Checked(active).
							Style(
								style.Width(style.Fill),
								style.Padding(12, 14),
								style.Radius(14),
								style.Background(rowBg),
								style.Align(style.Center),
								style.Justify(style.SpaceBetween),
								style.Gap(12),
								style.Cursor(style.CursorPointer),
							)
						row.Children(func() {
							ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(12)).Children(func() {
								ui.Box().Style(style.Width(34), style.Height(34), style.Radius(10), style.Background(colorWhite.Alpha(0.08)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
									ui.Icon(opt.icon).Style(style.Width(17), style.Height(17), style.TextColor(fg))
								})
								ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
									ui.Text(opt.name).Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(fg), style.NoWrap(true))
									ui.Text(opt.desc).Style(style.FontSize(12), style.TextColor(mp.TextSub), style.SingleLine(true))
								})
							})
							if active {
								ui.Icon(iconCheck).Style(style.Width(18), style.Height(18), style.TextColor(mp.Accent), style.NoShrink(true))
							}
						})
						row.OnClick(func() {
							if runtime.GOOS == "android" || runtime.GOOS == "ios" {
								mygo.Haptics.Selection()
							}
							a.SetLoopMode(opt.mode)
						})
					}
				})
			})
		},
	)
}

// renderMobileDedupSheet 移动端跨 BV 号同名收藏防重确认底部抽屉。
func (a *App) renderMobileDedupSheet() {
	a.renderMobileBottomSheet(
		"mob-dedup",
		func() string { return "检测到同名收藏" },
		"关闭",
		0.56,
		a.mobileSheetPalette,
		func() { a.CancelDedupCollect() },
		func() {
			ui.Dynamic(func() {
				mp := a.mobileSheetPalette()
				p := a.dedupPending.Get()
				if p == nil {
					return
				}
				destName := "「我喜欢的音乐」"
				if p.PlaylistName != "" {
					destName = "歌单「" + p.PlaylistName + "」"
				}
				ui.Text(destName+"已有不同视频源的同名歌曲，是否继续？").Style(
					style.FontSize(13),
					style.LineHeight(1.65),
					style.TextColor(mp.TextSub),
				)

				renderCard := func(tag string, tr bilibili.Track, highlight bool) {
					tagBg := mp.Surface
					tagFg := mp.TextMuted
					if highlight {
						tagBg = mp.AccentSoft
						tagFg = mp.Accent
					}
					meta := tr.Subtitle()
					if tr.Duration > 0 {
						if meta != "" {
							meta += " · "
						}
						meta += formatSeconds(tr.Duration)
					}
					if tr.BVID != "" {
						if meta != "" {
							meta += " · "
						}
						meta += tr.BVID
					}
					ui.Column().Style(style.Width(style.Fill), style.Padding(11, 13), style.Radius(12), style.Background(mp.SurfaceRaised), style.Gap(4)).Children(func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(6)).Children(func() {
							ui.Box().Style(style.Padding(1.5, 6), style.Radius(5), style.Background(tagBg)).Children(func() {
								ui.Text(tag).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(tagFg), style.NoWrap(true))
							})
							ui.Text(tr.DisplayTitle()).Style(style.FontSize(13.5), style.FontWeight(600), style.TextColor(mp.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						})
						if meta != "" {
							ui.Text(meta).Style(style.FontSize(11.5), style.FontFeatures("tnum"), style.TextColor(mp.TextMuted), style.SingleLine(true))
						}
					})
				}

				ui.Column().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
					renderCard("已有收藏", p.Existing, true)
					renderCard("本次收藏", p.Target, false)
				})

				ui.Row().Style(style.Width(style.Fill), style.Gap(8), style.Padding(4, 0, 0, 0)).Children(func() {
					mobActionPill(nil, "仍然收藏", mp.SurfaceRaised, mp.Text, 44).Key("mob-dedup-confirm").Style(style.Grow(1)).OnClick(func() {
						a.ConfirmDedupCollect()
					})
					mobActionPill(nil, "取消", mp.AccentSolid, colorWhite, 44).Key("mob-dedup-cancel").Style(style.Grow(1)).OnClick(func() {
						a.CancelDedupCollect()
					})
				})
			})
		},
	)
}

// renderMobileTrackActionSheet 移动端统一单曲操作底部抽屉（方案 A：迷你头部 + 高频三格 + 分组操作列表 + 歌单内联移除确认）。
func (a *App) renderMobileTrackActionSheet() {
	c := ui.Current()
	dismissSheet := func() {
		c.Blur()
		a.closeMobileTrackActionSheet()
	}
	ui.Shortcut(0, ui.KeyEscape, dismissSheet)
	ui.Shortcut(0, ui.KeyBack, dismissSheet)

	a.renderMobileBottomSheetWithHeader(
		"mob-tr-sheet",
		0.80,
		a.mobileSheetPalette,
		func() { a.closeMobileTrackActionSheet() },
		func(dismiss func()) {
			ui.Dynamic(func() {
				ctx := a.mobileTrackSheetTarget.Get()
				if ctx == nil {
					return
				}
				tr := ctx.Track
				mp := a.mobileSheetPalette()
				getBmp := func() *ui.Bitmap {
					a.coverVer.Get()
					bmp, _ := a.getCover(tr.CoverURL)
					return bmp
				}

				ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(12)).Children(func() {
					ui.Box().Style(style.Width(48), style.Height(48), style.NoShrink(true)).Children(func() {
						renderFadeCoverWithPlaceholder(getBmp, 18, func() style.Color { return mp.TextMuted }, func() style.Color { return mp.SurfaceRaised }, style.Radius(10))
					})
					ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(3)).Children(func() {
						ui.Text(func() string { return a.trackTitle(tr) }).Style(
							style.FontSize(15),
							style.FontWeight(700),
							style.TextColor(mp.Text),
							style.SingleLine(true),
						)
						ui.Text(func() string {
							sub := a.trackSubtitle(tr)
							if tr.Duration > 0 {
								sub = fmt.Sprintf("%s · %s", sub, formatSeconds(tr.Duration))
							}
							return sub
						}).Style(
							style.FontSize(12),
							style.FontFeatures("tnum"),
							style.TextColor(mp.TextSub),
							style.SingleLine(true),
						)
					})
					mobCircleIconBtn(iconClose, 16, 34, mp.TextSub, mp.SurfaceRaised, "关闭").Key("mob-tr-sheet-close").Style(style.NoShrink(true)).OnClick(func() {
						dismiss()
					})
				})
			})
		},
		func() {
			getBodyMaxH := func() float32 {
				h := c.Size().Get().Height
				if h <= 0 {
					h = 844
				}
				sa := c.SafeArea().Get()
				return max(float32(180), min(h*0.62, h-sa.Top-sa.Bottom-160))
			}

			ui.ScrollView().Key("mob-tr-sheet-scroll").Style(
				style.Width(style.Fill),
				style.MaxHeight(func() style.Length { return style.Px(getBodyMaxH()) }),
			).Children(func() {
				ui.Dynamic(func() {
					a.libraryVer.Get()
					a.cacheVer.Get()
					ctx := a.mobileTrackSheetTarget.Get()
					if ctx == nil {
						return
					}
					tr := ctx.Track
					mp := a.mobileSheetPalette()
					liked := a.store.IsFavoriteTrack(tr)
					dlPct, dlBusy := a.downloadPct(tr.Key())
					pinned := a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key())
					pages := a.trackTotalPages(tr)
					showParts := !ctx.IsDetailPage && tr.BVID != "" && (pages > 1 || (pages == 0 && tr.Duration >= 10*60))
					videoURL := bilibiliVideoURL(tr.BVID, tr.Page)
					removeArmed := a.mobileTrackRemoveArm.Get()

					ui.Column().Style(style.Width(style.Fill), style.Gap(12)).Children(func() {
						// 顶部 3 枚高频瓷砖（每枚高 >= 58px，易单手拇指点按）
						renderTile := func(key string, icon *ui.SVG, label string, fg, bg style.Color, disabled bool, onClick func()) {
							attrs := []style.Attr{
								style.Grow(1),
								style.Basis(0),
								style.MinWidth(0),
								style.MinHeight(60),
								style.Padding(10, 6),
								style.Radius(14),
								style.Background(bg),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Gap(6),
								style.Cursor(style.CursorPointer),
							}
							if !disabled {
								attrs = append(attrs,
									style.Pressed(style.Scale(0.95)),
									ui.Animate(&ui.Transition{Animation: ui.Snappy, Pose: true}),
								)
							}
							tile := ui.Column().Key(key).Role(ui.RoleButton).Label(label).Disabled(disabled).Style(attrs...)
							tile.Children(func() {
								ui.Icon(icon).Style(style.Width(19), style.Height(19), style.TextColor(fg))
								ui.Text(label).Style(style.FontSize(12), style.FontWeight(600), style.FontFeatures("tnum"), style.TextColor(fg), style.SingleLine(true))
							})
							if !disabled && onClick != nil {
								tile.OnClick(onClick)
							}
						}

						ui.Row().Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
							renderTile("mob-tr-next", iconNextAdd, "下一首播放", mp.Text, mp.SurfaceRaised, false, func() {
								a.player.EnqueueNext(tr)
								a.closeMobileTrackActionSheet()
								a.showToast("已加入下一首播放")
							})

							likeIcon, likeLbl, likeFg, likeBg := iconHeart, "喜欢", mp.Text, mp.SurfaceRaised
							if liked {
								likeIcon, likeLbl, likeFg, likeBg = iconHeartFill, "取消喜欢", mp.Accent, mp.AccentSoft
							}
							renderTile("mob-tr-like", likeIcon, likeLbl, likeFg, likeBg, false, func() {
								if runtime.GOOS == "android" || runtime.GOOS == "ios" {
									mygo.Haptics.Selection()
								}
								a.closeMobileTrackActionSheet()
								a.RequestToggleFavorite(tr)
							})

							switch {
							case dlBusy:
								renderTile("mob-tr-dl", iconDownload, fmt.Sprintf("下载中 %d%%", dlPct), mp.Accent, mp.AccentSoft, true, nil)
							case pinned:
								renderTile("mob-tr-dl", iconCheckCircle, "删除离线文件", mp.Accent, mp.AccentSoft, false, func() {
									a.closeMobileTrackActionSheet()
									a.openMobileConfirmSheet(
										"删除离线文件",
										fmt.Sprintf("确定删除「%s」的本地离线音频吗？", a.resolveTrackDisplayRaw(tr).Title),
										"确认删除",
										true,
										func() {
											if a.cacheMgr != nil {
												_ = a.cacheMgr.DeletePinned(tr.Key())
											}
											bumpSig(a.cacheVer)
											a.showToast("已删除离线文件")
										},
									)
								})
							default:
								renderTile("mob-tr-dl", iconDownload, "离线下载", mp.Text, mp.SurfaceRaised, false, func() {
									a.closeMobileTrackActionSheet()
									a.DownloadTrack(tr)
								})
							}
						})

						// 分组操作列表（每行 >= 48px 触控高）
						type actionRow struct {
							key     string
							icon    *ui.SVG
							label   string
							display string
							onClick func()
						}
						rows := []actionRow{
							{
								key:   "mob-tr-addpl",
								icon:  iconPlus,
								label: "添加到歌单…",
								onClick: func() {
									a.closeMobileTrackActionSheet()
									a.openAddToPlaylistModal(tr)
								},
							},
							{
								key:   "mob-tr-mv",
								icon:  iconVideo,
								label: "看原视频 / MV",
								onClick: func() {
									a.closeMobileTrackActionSheet()
									if ctx.OnPlay != nil {
										ctx.OnPlay()
									} else {
										a.player.PlayQueue([]bilibili.Track{tr}, 0)
									}
									a.nowPlayingOpen.Set(true)
									a.setVideoModeWithWindow(player.VideoCover)
								},
							},
							{
								key:   "mob-tr-edit",
								icon:  iconEdit,
								label: "编辑歌名与歌手",
								onClick: func() {
									a.closeMobileTrackActionSheet()
									a.OpenEditTrackMeta(tr)
								},
							},
						}
						if showParts {
							disp := "查看全部分集"
							if pages > 1 {
								disp = fmt.Sprintf("查看全部分集 (%dP)", pages)
							}
							rows = append(rows, actionRow{
								key:     "mob-tr-parts",
								icon:    iconPlaylist,
								label:   "查看全部分集",
								display: disp,
								onClick: func() {
									a.closeMobileTrackActionSheet()
									a.nowPlayingOpen.Set(false)
									a.OpenVideoDetail(tr.BVID)
								},
							})
						}
						if videoURL != "" {
							if nativeShareSupported {
								rows = append(rows, actionRow{
									key:   "mob-tr-share",
									icon:  iconShare,
									label: "分享…",
									onClick: func() {
										a.closeMobileTrackActionSheet()
										meta := a.resolveTrackDisplayRaw(tr)
										shareText := meta.Title
										if meta.Artist != "" {
											shareText += " - " + meta.Artist
										}
										a.ShareContent(meta.Title, shareText, videoURL)
									},
								})
							}
							rows = append(rows, actionRow{
								key:   "mob-tr-copy",
								icon:  iconCopy,
								label: "复制 B 站链接",
								onClick: func() {
									a.copyTextWithToast(videoURL, "已复制视频链接")
									a.closeMobileTrackActionSheet()
								},
							})
						}

						ui.Column().Style(
							style.Width(style.Fill),
							style.Radius(16),
							style.Background(mp.SurfaceRaised),
							style.Overflow(style.Clip),
						).Children(func() {
							for i, item := range rows {
								it := item
								if i > 0 {
									mobIndentedDivider(46, mp)
								}
								disp := it.display
								if disp == "" {
									disp = it.label
								}
								r := ui.Row().Key(it.key).Role(ui.RoleButton).Label(it.label).Style(
									style.Width(style.Fill),
									style.MinHeight(48),
									style.Padding(12, 14),
									style.Align(style.Center),
									style.Justify(style.SpaceBetween),
									style.Gap(12),
									style.Cursor(style.CursorPointer),
									style.Pressed(style.Background(mp.Text.Alpha(0.08))),
								)
								r.Children(func() {
									ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(12)).Children(func() {
										ui.Icon(it.icon).Style(style.Width(18), style.Height(18), style.TextColor(mp.TextSub), style.NoShrink(true))
										ui.Text(disp).Style(style.FontSize(14.5), style.FontWeight(500), style.FontFeatures("tnum"), style.TextColor(mp.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
									})
									ui.Icon(iconChevronRight).Style(style.Width(15), style.Height(15), style.TextColor(mp.TextMuted), style.NoShrink(true))
								})
								r.OnClick(it.onClick)
							}
						})

						// 自建歌单内：底部红色移除行，点击进入抽屉内联二次确认步骤
						if ctx.LocalPlaylistID != "" {
							plID := ctx.LocalPlaylistID
							if !removeArmed {
								rmRow := ui.Row().Key("mob-tr-rm").Role(ui.RoleButton).Label("从当前歌单移除").Style(
									style.Width(style.Fill),
									style.MinHeight(48),
									style.Padding(12, 14),
									style.Radius(14),
									style.Background(mp.Danger.Alpha(0.12)),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Gap(8),
									style.Cursor(style.CursorPointer),
									style.Pressed(style.Opacity(0.82)),
								)
								rmRow.Children(func() {
									ui.Icon(iconTrash).Style(style.Width(17), style.Height(17), style.TextColor(mp.Danger))
									ui.Text("从当前歌单移除").Style(style.FontSize(14.5), style.FontWeight(600), style.TextColor(mp.Danger), style.NoWrap(true))
								})
								rmRow.OnClick(func() {
									if runtime.GOOS == "android" || runtime.GOOS == "ios" {
										mygo.Haptics.Selection()
									}
									a.mobileTrackRemoveArm.Set(true)
								})
							} else {
								ui.Column().Key("mob-tr-rm-confirm-box").Style(
									style.Width(style.Fill),
									style.Padding(14),
									style.Radius(14),
									style.Background(mp.Danger.Alpha(0.12)),
									style.Gap(10),
								).Children(func() {
									ui.Text("确定将这首歌从当前歌单移除吗？").Style(
										style.FontSize(13.5),
										style.FontWeight(600),
										style.LineHeight(1.5),
										style.TextColor(mp.Text),
									)
									ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
										mobActionPill(nil, "取消", mp.SurfaceRaised, mp.Text, 44).Key("mob-tr-rm-cancel").Style(style.Grow(1), style.Basis(0)).OnClick(func() {
											a.mobileTrackRemoveArm.Set(false)
										})
										mobActionPill(iconTrash, "确认移除", mp.DangerSolid, colorWhite, 44).Key("mob-tr-rm-confirm").Style(style.Grow(1), style.Basis(0)).OnClick(func() {
											if err := a.store.RemoveTrackFromPlaylist(plID, tr.Key()); err == nil {
												bumpSig(a.libraryVer)
												a.showToast("已从歌单移除")
											}
											a.closeMobileTrackActionSheet()
										})
									})
								})
							}
						}
					})
				})
			})
		},
	)
}

// renderMobileConfirmSheet 移动端通用高危操作二次确认底部抽屉（删歌单、删离线文件等）。
func (a *App) renderMobileConfirmSheet() {
	c := ui.Current()
	dismissSheet := func() {
		c.Blur()
		a.closeMobileConfirmSheet()
	}
	ui.Shortcut(0, ui.KeyEscape, dismissSheet)
	ui.Shortcut(0, ui.KeyBack, dismissSheet)

	a.renderMobileBottomSheet(
		"mob-confirm",
		func() string {
			if p := a.mobileConfirmPending.Get(); p != nil {
				return p.Title
			}
			return "确认操作"
		},
		"关闭",
		0.45,
		a.mobileSheetPalette,
		func() { a.closeMobileConfirmSheet() },
		func() {
			ui.Dynamic(func() {
				p := a.mobileConfirmPending.Get()
				if p == nil {
					return
				}
				mp := a.mobileSheetPalette()
				confirmBg := mp.AccentSolid
				if p.Destructive {
					confirmBg = mp.DangerSolid
				}
				confirmLbl := nonEmptyStr(p.ConfirmLabel, "确认")

				ui.Column().Style(style.Width(style.Fill), style.Gap(16)).Children(func() {
					if p.Message != "" {
						ui.Text(p.Message).Style(
							style.FontSize(13.5),
							style.LineHeight(1.65),
							style.TextColor(mp.TextSub),
						)
					}
					ui.Row().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
						mobActionPill(nil, "取消", mp.SurfaceRaised, mp.Text, 44).Key("mob-confirm-cancel").Style(style.Grow(1), style.Basis(0)).OnClick(func() {
							a.closeMobileConfirmSheet()
						})
						mobActionPill(nil, confirmLbl, confirmBg, colorWhite, 44).Key("mob-confirm-ok").Style(style.Grow(1), style.Basis(0)).OnClick(func() {
							onConfirm := p.OnConfirm
							a.closeMobileConfirmSheet()
							if onConfirm != nil {
								onConfirm()
							}
						})
					})
				})
			})
		},
	)
}
