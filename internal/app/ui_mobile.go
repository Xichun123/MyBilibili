package app

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/player"
)

// mobilePalette 定义移动端专用的分层中性表面色板，彻底去边框化、以明度层次和柔和阴影区分层级。
type mobilePalette struct {
	Dark           bool
	Canvas         ui.Color // 页面底色
	Surface        ui.Color // 分组卡片与媒体卡片底色
	SurfaceRaised  ui.Color // 胶囊输入框、筛选芯片、分段槽与圆形按钮底色
	SegmentActive  ui.Color // 分段控件选中滑块底色
	NavBg          ui.Color // 底部导航栏底色
	MiniBg         ui.Color // 悬浮迷你播放条底色
	SheetBg        ui.Color // 底部抽屉底色
	Hairline       ui.Color // 极淡发丝分割线
	Text           ui.Color // 主文字
	TextSub        ui.Color // 次级文字
	TextMuted      ui.Color // 弱化提示文字
	Accent         ui.Color // 品牌强调色（克制使用）
	AccentSoft     ui.Color // 强调色柔和浅底
	ChipActiveBg   ui.Color // 高对比度选中筛选胶囊底色
	ChipActiveText ui.Color // 高对比度选中筛选胶囊文字色
	Danger         ui.Color // 警示色
	Overlay        ui.Color // 抽屉背板遮罩
}

func mobilePaletteFor(dark bool) mobilePalette {
	if dark {
		accent := ui.Hex("#F25568")
		return mobilePalette{
			Dark:           true,
			Canvas:         ui.Hex("#0E0E12"),
			Surface:        ui.Hex("#18181F"),
			SurfaceRaised:  ui.Hex("#22222C"),
			SegmentActive:  ui.Hex("#30303D"),
			NavBg:          ui.Hex("#111116"),
			MiniBg:         ui.Hex("#22222C"),
			SheetBg:        ui.Hex("#1A1A22"),
			Hairline:       ui.RGBA(255, 255, 255, 0.06),
			Text:           ui.Hex("#F5F5F7"),
			TextSub:        ui.Hex("#9A9AA8"),
			TextMuted:      ui.Hex("#686876"),
			Accent:         accent,
			AccentSoft:     accent.Alpha(0.15),
			ChipActiveBg:   ui.Hex("#F5F5F7"),
			ChipActiveText: ui.Hex("#0E0E12"),
			Danger:         ui.Hex("#FF6473"),
			Overlay:        ui.RGBA(0, 0, 0, 0.64),
		}
	}
	accent := ui.Hex("#E4435C")
	return mobilePalette{
		Dark:           false,
		Canvas:         ui.Hex("#F3F4F8"),
		Surface:        ui.Hex("#FFFFFF"),
		SurfaceRaised:  ui.Hex("#E8EAF0"),
		SegmentActive:  ui.Hex("#FFFFFF"),
		NavBg:          ui.Hex("#FFFFFF"),
		MiniBg:         ui.Hex("#FFFFFF"),
		SheetBg:        ui.Hex("#FFFFFF"),
		Hairline:       ui.RGBA(15, 23, 42, 0.06),
		Text:           ui.Hex("#141418"),
		TextSub:        ui.Hex("#626270"),
		TextMuted:      ui.Hex("#8E8E9C"),
		Accent:         accent,
		AccentSoft:     accent.Alpha(0.11),
		ChipActiveBg:   ui.Hex("#141418"),
		ChipActiveText: ui.Hex("#FFFFFF"),
		Danger:         ui.Hex("#D93848"),
		Overlay:        ui.RGBA(15, 23, 42, 0.42),
	}
}

func (a *App) isMobileLayout(c *ui.Context) bool {
	if runtime.GOOS == "android" || runtime.GOOS == "ios" {
		return true
	}
	w, _ := c.Size()
	return w > 0 && w < 720
}

func (a *App) syncMobileSystemBars() {
	if a.isHeadless || (runtime.GOOS != "android" && runtime.GOOS != "ios") {
		return
	}
	desired := mygo.BarStyleLight
	if !a.nowPlayingOpen && !a.darkMode && !a.hasMobileSheetOpen() {
		desired = mygo.BarStyleDark
	}
	if desired != a.lastBarStyle {
		a.lastBarStyle = desired
		mygo.SystemBars.SetStyle(desired)
	}
}

func (a *App) mobileActiveNavTab() int {
	switch a.page {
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
	a.mobileLibTab = tab
	switch tab {
	case 0:
		a.page = PageFavorites
	case 1:
		a.page = PageBiliFolders
	case 2:
		a.page = PagePlaylist
		if a.selectedPlaylist == "" {
			pls := a.store.Playlists()
			if len(pls) > 0 {
				a.selectedPlaylist = pls[0].ID
			}
		}
	case 3:
		a.page = PageDownloads
	case 4:
		a.page = PageHistory
	}
}

// ---------------------------------------------------------------------------
// 移动端专用精致基础组件
// ---------------------------------------------------------------------------

func mobCardStyle(el ui.Element, mp mobilePalette, radius float32) ui.Element {
	el.Radius(radius).Background(mp.Surface)
	if !mp.Dark {
		el.Shadow(0, 2, 10, 0, ui.RGBA(15, 23, 42, 0.06))
	}
	return el
}

func mobCircleIconBtn(c *ui.Context, icon *ui.SVG, iconSize, boxSize float32, fg, bg ui.Color, label string) ui.Element {
	b := ui.ButtonBase(c).Size(boxSize, boxSize).Radius(boxSize/2).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Tooltip(label).Cursor(ui.CursorPointer)
	scale := float32(1)
	drawBg := bg
	if b.Pressed() {
		scale = 0.90
		if bg.A > 0 {
			drawBg = bg.Alpha(min(float32(1), float32(bg.A)/255+0.12))
		} else {
			drawBg = fg.Alpha(0.14)
		}
	}
	s := b.AnimateTo("mob-press", scale, ui.Snappy)
	b.Background(drawBg).TextColor(fg).Scale(s, s)
	b.Children(func() {
		ui.Icon(c, icon).Size(iconSize, iconSize)
	})
	return b
}

func mobActionPill(c *ui.Context, icon *ui.SVG, text string, bg, fg ui.Color, height float32) ui.Element {
	b := ui.ButtonBase(c).Height(height).Padding(0, 14).Radius(height/2).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(text).Cursor(ui.CursorPointer)
	scale := float32(1)
	if b.Pressed() {
		scale = 0.94
	}
	s := b.AnimateTo("mob-pill-press", scale, ui.Snappy)
	b.Background(bg).TextColor(fg).Scale(s, s)
	b.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Size(13, 13).TextColor(fg)
			}
			ui.Text(c, text).FontSize(13).FontWeight(600).TextColor(fg).NoWrap()
		})
	})
	return b
}

func mobChip(c *ui.Context, text string, active bool, mp mobilePalette) ui.Element {
	bg := mp.SurfaceRaised
	fg := mp.TextSub
	weight := 500
	if active {
		bg = mp.ChipActiveBg
		fg = mp.ChipActiveText
		weight = 700
	}
	b := ui.ButtonBase(c).Height(32).Padding(0, 14).Radius(16).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(text).Cursor(ui.CursorPointer)
	scale := float32(1)
	if b.Pressed() {
		scale = 0.94
	}
	s := b.AnimateTo("mob-chip-press", scale, ui.Snappy)
	b.Background(bg).TextColor(fg).Scale(s, s)
	b.Children(func() {
		ui.Text(c, text).FontSize(12.5).FontWeight(weight).TextColor(fg).NoWrap()
	})
	return b
}

func (a *App) hasMobileSheetOpen() bool {
	return a.queueDrawerOpen || a.commentSheetOpen || a.loginModalOpen || a.lyricModalOpen || (a.addToPlModalOpen && a.addToPlTrack != nil) || a.mobileNewPlSheetOpen || a.renamePlModalOpen
}

func mobSegmentedControl(c *ui.Context, keyPrefix string, labels []string, activeIdx int, mp mobilePalette, onSelect func(int)) {
	n := len(labels)
	if n == 0 {
		return
	}
	if activeIdx < 0 {
		activeIdx = 0
	}
	if activeIdx >= n {
		activeIdx = n - 1
	}

	track := ui.Row(c.Key(keyPrefix+"-track")).FillWidth().Height(38).Padding(3).Radius(19).Background(mp.SurfaceRaised)
	at := track.AnimateTo("seg-at", float32(activeIdx), segPillSpring)
	track.Draw(func(p *ui.Painter, r ui.Rect) {
		innerW := r.W - 6
		if innerW <= 0 {
			return
		}
		segW := innerW / float32(n)
		// 非选中段之间的微弱分隔线，在滑动胶囊靠近时自动淡隐（对齐 mygo-music / Apple 分段控件细节）
		for k := 1; k < n; k++ {
			dist := min(abs32(at-float32(k-1)), abs32(at-float32(k)))
			alpha := min(float32(1), max(float32(0), dist*1.6-0.25))
			if alpha > 0.02 {
				sx := r.X + 3 + float32(k)*segW
				p.Fill(ui.Rect{X: sx - 0.5, Y: r.Y + 10, W: 1, H: r.H - 20}, mp.TextMuted.Alpha(0.22*alpha), 0.5)
			}
		}
		pillR := ui.Rect{X: r.X + 3 + at*segW, Y: r.Y + 3, W: segW, H: r.H - 6}
		if !mp.Dark {
			p.Shadow(pillR, 16, 0, 1, 3, 0, ui.RGBA(15, 23, 42, 0.10))
			p.Shadow(pillR, 16, 0, 3, 8, 0, ui.RGBA(15, 23, 42, 0.06))
		}
		p.Fill(pillR, mp.SegmentActive, 16)
	})
	track.Children(func() {
		for i, lbl := range labels {
			active := i == activeIdx
			seg := ui.ButtonBase(c.Key(fmt.Sprintf("%s-%d", keyPrefix, i))).
				Grow(1).Basis(0).FillHeight().Radius(16).
				AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).Label(lbl).Cursor(ui.CursorPointer)
			fg := mp.TextSub
			weight := 500
			if active {
				fg = mp.Text
				weight = 700
			}
			seg.Children(func() {
				ui.Text(c, lbl).FontSize(13).FontWeight(weight).TextColor(fg).NoWrap()
			})
			if seg.Clicked() && onSelect != nil {
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				onSelect(i)
			}
		}
	})
}

func mobHeroPlayButton(c *ui.Context, playing bool) ui.Element {
	label := "播放"
	if playing {
		label = "暂停"
	}
	const box float32 = 64
	const iconSize float32 = 28
	b := ui.ButtonBase(c).Size(box, box).Radius(box/2).
		Background(colorWhite).TextColor(colorInk).
		Shadow(0, 8, 24, 0, ui.RGBA(0, 0, 0, 0.36)).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).Label(label).Cursor(ui.CursorPointer)

	scale := float32(1)
	if b.Pressed() {
		scale = 0.91
	}
	ps := b.AnimateTo("hero-press", scale, ui.Snappy)
	b.Scale(ps, ps)

	to := float32(0)
	if playing {
		to = 1
	}
	v := b.AnimateTo("hero-playing", to, ui.Animation{Spring: ui.SpringOptions{Duration: 300 * time.Millisecond, Bounce: 0.25}})
	b.Children(func() {
		ui.Box(c).Size(iconSize, iconSize).Children(func() {
			for _, it := range []struct {
				svg   *ui.SVG
				shown float32
			}{{iconPlay, 1 - v}, {iconPause, v}} {
				if it.shown <= 0.01 {
					continue
				}
				sc := 0.50 + 0.50*it.shown
				ui.Icon(c, it.svg).Absolute().Top(0).Left(0).Size(iconSize, iconSize).Scale(sc, sc).Opacity(min(it.shown, 1))
			}
		})
	})
	return b
}

// mobScrubber 移动端专用触控进度条：常驻清晰白色拖动圆点，按住时顺滑放大，便于单手精准拖拽。
func mobScrubber(c *ui.Context, st *scrubState, pos, dur time.Duration, rate float64, playing bool, track, fill ui.Color, height float32, onSeek func(time.Duration)) ui.Element {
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

	knobTarget := float32(12)
	thickTarget := float32(4)
	if st.held {
		knobTarget = 16
		thickTarget = 5.5
	}
	knobD := s.AnimateTo("mob-knob", knobTarget, ui.Snappy)
	thick := s.AnimateTo("mob-thick", thickTarget, ui.Snappy)

	s.Draw(func(p *ui.Painter, r ui.Rect) {
		at := st.v
		if !st.active {
			at = pos.Seconds()
		}
		frac := float32(0)
		if durSec > 0 {
			frac = float32(min(1, max(0, at/durSec)))
		}
		pad := float32(8)
		usableW := max(float32(1), r.W-pad*2)
		startX := r.X + pad
		y := r.Y + (r.H-thick)/2
		head := startX + usableW*frac

		p.Fill(ui.Rect{X: startX, Y: y, W: usableW, H: thick}, track, thick/2)
		if head > startX {
			p.Fill(ui.Rect{X: startX, Y: y, W: max(thick, head-startX), H: thick}, fill, thick/2)
		}
		kr := ui.Rect{X: head - knobD/2, Y: r.Y + (r.H-knobD)/2, W: knobD, H: knobD}
		p.Shadow(kr, knobD/2, 0, 2, 6, 0, ui.RGBA(0, 0, 0, 0.36))
		p.Fill(kr, colorWhite, knobD/2)

		if playing && !st.active && durSec > 0 && usableW > 0 {
			spd := max(rate, 0.5)
			perPixel := durSec / float64(usableW*p.Scale()) / spd
			p.After(max(60*time.Millisecond, time.Duration(perPixel*float64(time.Second))))
		}
	})
	return s
}

func mobEmptyState(c *ui.Context, icon *ui.SVG, title, subtitle, ctaLabel, ctaKey string, onCTA func(), mp mobilePalette) {
	ui.Column(c).FillWidth().Padding(48, 24, 32, 24).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Box(c).Size(56, 56).Radius(28).Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, icon).Size(24, 24).TextColor(mp.TextSub)
		})
		ui.Text(c, title).FontSize(15.5).FontWeight(700).TextColor(mp.Text).TextAlign(ui.Center)
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(12.5).TextColor(mp.TextSub).TextAlign(ui.Center).MaxWidth(292)
		}
		if ctaLabel != "" && onCTA != nil {
			ui.Box(c).PaddingTop(6).Children(func() {
				if mobActionPill(c.Key(ctaKey), nil, ctaLabel, mp.Accent, colorWhite, 38).Clicked() {
					onCTA()
				}
			})
		}
	})
}

func mobSectionHeader(c *ui.Context, title string, mp mobilePalette) {
	ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(mp.TextSub).Padding(0, 4)
}

// ---------------------------------------------------------------------------
// 主壳层（主内容 + 悬浮圆角迷你播放条 + 极简无框底部导航）
// ---------------------------------------------------------------------------

func (a *App) renderMobileShell(c *ui.Context, pal Palette, snap player.Snapshot) {
	mp := mobilePaletteFor(pal.Dark)

	sheetOpen := a.hasMobileSheetOpen()
	if !sheetOpen {
		a.mobSheetDrag = vaulDragState{}
	}
	depthTarget := float32(0)
	if sheetOpen {
		depthTarget = a.mobSheetDrag.open
		if depthTarget <= 0 && !a.mobSheetDrag.held {
			depthTarget = 1
		}
	}

	outer := ui.Box(c.Key("mob-shell-outer")).Fill()
	depth := outer.AnimateTo("vaul-bg-depth", depthTarget, ui.Animation{Spring: vaulSheetSpring})
	if a.isHeadless {
		depth = depthTarget
	}
	if depth > 0.005 {
		outer.Background(mp.Canvas.Mix(ui.Hex("#050508"), min(float32(1), depth)))
	} else {
		outer.Background(mp.Canvas)
	}

	outer.Children(func() {
		shell := ui.Column(c.Key("mob-shell-root")).Fill().Background(mp.Canvas)
		if depth > 0.005 {
			sc := 1 - 0.045*depth
			shell.Scale(sc, sc).Translate(0, 6*depth).Radius(18 * depth).Clip()
		}
		shell.Children(func() {
			ui.Box(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Clip().Children(func() {
				a.renderMobileMainContent(c, mp, snap)
				// 悬浮圆角迷你播放条：先铺一层柔和底色渐隐遮罩，避免下方 8dp 缝隙透出滚动卡片边缘
				if snap.Track != nil {
					ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height(78).PassThrough().LinearGradient(ui.LinearGradient{
						From:  mp.Canvas.Alpha(0),
						To:    mp.Canvas,
						Angle: 180,
					})
					ui.Box(c).Absolute().Left(10).Right(10).Bottom(8).Children(func() {
						a.renderMobileMiniPlayer(c, mp, snap)
					})
				}
			})
			a.renderMobileBottomNav(c, mp)
		})
	})

	if a.queueDrawerOpen {
		a.renderMobileQueueSheet(c, mp, snap)
	}
}

func (a *App) renderMobileMainContent(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	// MyGo 根容器已自动避让状态栏与安全区，此处仅保留干净的视觉内边距，避免双倍留白
	topPad := float32(10)
	padH := float32(14)
	botPad := float32(24)
	if snap.Track != nil {
		botPad = 84 // 为悬浮迷你播放条预留舒适滚动余量
	}

	scrollKey := fmt.Sprintf("mob-scroll-%s-%d", a.page, a.mobileLibTab)
	switch a.page {
	case PagePlaylist:
		scrollKey += "-" + a.selectedPlaylist
	case PageVideoDetail:
		a.dataMu.RLock()
		if a.detail != nil {
			scrollKey += "-" + a.detail.BVID
		}
		a.dataMu.RUnlock()
	case PageBiliFolders:
		a.dataMu.RLock()
		scrollKey += fmt.Sprintf("-%d-%d", a.biliFolderTab, a.activeFolderID)
		a.dataMu.RUnlock()
	case PageSettings:
		scrollKey += "-" + a.mobileSettingsSub
	}

	scroll := ui.Scroll(c.Key(scrollKey)).Fill()
	if a.page == PageDiscover && scroll.PullToRefresh(&a.discoverRefresh) {
		go func() {
			a.LoadDiscover()
			a.winMu.RLock()
			w := a.win
			a.winMu.RUnlock()
			if w != nil {
				w.Update(func() {
					a.discoverRefresh.Refreshing = false
				})
			} else {
				a.discoverRefresh.Refreshing = false
			}
		}()
	}

	scroll.Children(func() {
		ui.Column(c).FillWidth().Padding(topPad, padH, botPad, padH).Gap(14).Children(func() {
			switch a.page {
			case PageDiscover:
				a.renderMobileDiscoverPage(c, mp, snap, padH)
			case PageSearch:
				a.renderMobileSearchPage(c, mp, snap)
			case PageVideoDetail:
				a.renderMobileVideoDetailPage(c, mp, snap)
			case PageSettings:
				a.renderMobileSettingsPage(c, mp)
			default:
				a.renderMobileLibraryPage(c, mp, snap)
			}
		})
	})
}

// ---------------------------------------------------------------------------
// 发现音乐（无框通栏封面卡片 + 一体化胶囊直达栏）
// ---------------------------------------------------------------------------

func (a *App) renderMobileDiscoverPage(c *ui.Context, mp mobilePalette, snap player.Snapshot, padH float32) {
	a.dataMu.RLock()
	tracks := append([]bilibili.Track(nil), a.discoverTracks...)
	loading := a.discoverLoading
	errMsg := a.discoverErr
	user := a.user
	a.dataMu.RUnlock()

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, "发现音乐").FontSize(24).FontWeight(800).LetterSpacing(-0.4).TextColor(mp.Text)
			if user != nil {
				ui.Text(c, "已登录 · "+user.Name).FontSize(12).TextColor(mp.Accent).SingleLine()
			} else {
				ui.Text(c, "B 站音乐热门榜单与精选").FontSize(12).TextColor(mp.TextSub).SingleLine()
			}
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if len(tracks) > 0 {
				if mobActionPill(c.Key("mob-disc-play"), iconPlay, "播放全部", mp.Accent, colorWhite, 34).Clicked() {
					a.player.PlayQueue(tracks, 0)
				}
			}
			if mobCircleIconBtn(c.Key("mob-disc-refresh"), iconRefresh, 16, 34, mp.TextSub, mp.SurfaceRaised, "刷新推荐").Clicked() {
				go a.LoadDiscover()
			}
		})
	})

	// 单层无框圆角胶囊直达栏：告别双层边框套框
	bar := ui.Row(c).FillWidth().Height(40).Padding(0, 6, 0, 14).Radius(20).
		Background(mp.SurfaceRaised).AlignItems(ui.Center).Gap(8)
	if !mp.Dark {
		bar.Background(mp.Surface).Shadow(0, 2, 8, 0, ui.RGBA(15, 23, 42, 0.05))
	}
	bar.Children(func() {
		ui.Icon(c, iconSearch).Size(15, 15).TextColor(mp.TextMuted)
		inp := ui.TextInputBase(c.Key("mob-direct-bv"), &a.directLinkInput).
			Placeholder("搜歌名、UP主或粘贴 BV / b23.tv 链接…").FontSize(13.5).TextColor(mp.Text).
			Grow(1).MinWidth(0).FocusRing(false)
		if inp.Submitted() && strings.TrimSpace(a.directLinkInput) != "" {
			q := a.directLinkInput
			a.directLinkInput = ""
			a.RunSearch(q)
		}
		if strings.TrimSpace(a.directLinkInput) != "" {
			if mobActionPill(c.Key("mob-direct-go"), nil, "前往", mp.Accent, colorWhite, 28).Clicked() {
				q := a.directLinkInput
				a.directLinkInput = ""
				a.RunSearch(q)
			}
		}
	})

	if loading && len(tracks) == 0 {
		mobEmptyState(c, iconRefresh, "正在加载热门音乐", "马上为你呈现 B 站音乐区精选榜单…", "", "", nil, mp)
		return
	}
	if errMsg != "" && len(tracks) == 0 {
		mobEmptyState(c, iconRefresh, "加载失败", errMsg, "重试", "mob-disc-retry", func() {
			go a.LoadDiscover()
		}, mp)
		return
	}

	w, _ := c.Size()
	if w <= 0 {
		w = 360
	}
	cols := 2
	if w >= 620 {
		cols = 3
	}
	gap := float32(10)
	cardW := (w - padH*2 - gap*float32(cols-1)) / float32(cols)
	coverH := max(float32(94), min(float32(150), cardW*0.62)) // 16:10 黄金比例，保留 B 站横版封面构图

	ui.Grid(c).FillWidth().Columns(cols).Gap(gap).Children(func() {
		for i, tr := range tracks {
			a.renderMobileTrackCard(c, mp, snap, tr, tracks, i, coverH)
		}
	})
}

func (a *App) renderMobileTrackCard(c *ui.Context, mp mobilePalette, snap player.Snapshot, tr bilibili.Track, list []bilibili.Track, idx int, coverH float32) {
	isCurrent := isCurrentTrack(snap.Track, tr)
	bmp, _ := a.getCover(tr.CoverURL)

	card := ui.Column(c.Key(fmt.Sprintf("mcard-%d-%s", idx, tr.Key()))).
		FillWidth().MinWidth(0).Clip().Cursor(ui.CursorPointer).
		Role(ui.RoleButton).Label(tr.DisplayTitle())
	mobCardStyle(card, mp, 12)
	if !a.isHeadless {
		pose := ui.Pose{}
		if card.Pressed() {
			pose.Scale = 0.97
		}
		card.AnimatePose(pose, ui.Snappy)
	}
	card.Children(func() {
		// 顶部全宽通栏 16:10 封面，加载完成后柔和淡入，无多余内边距和外框
		cov := ui.Box(c.Key(fmt.Sprintf("mcard-cov-%d-%s", idx, tr.Key()))).FillWidth().Height(coverH).Background(mp.SurfaceRaised).Clip()
		cov.Children(func() {
			renderFadeCover(c, cov, bmp, 26, mp.TextMuted)

			// 正在播放状态：左上角小胶囊指示，告别报错感红框
			if isCurrent {
				ui.Row(c).Absolute().Left(6).Top(6).Padding(2, 7).Radius(999).
					Background(mp.Accent).AlignItems(ui.Center).Gap(3).Children(func() {
					ui.Icon(c, iconPlay).Size(9, 9).TextColor(colorWhite)
					ui.Text(c, "播放中").FontSize(9.5).FontWeight(700).TextColor(colorWhite).NoWrap()
				})
			}

			// 右下角紧凑半透明时长 / 分 P 角标（左右留白对称，容纳 H:MM:SS 长时长不贴边）
			badge := formatSeconds(tr.Duration)
			if tr.TotalPages > 1 {
				badge = fmt.Sprintf("%dP · %s", tr.TotalPages, badge)
			}
			ui.Box(c).Absolute().Right(6).Bottom(6).Padding(2.5, 8).Radius(6).Background(ui.RGBA(0, 0, 0, 0.66)).Children(func() {
				ui.Text(c, badge).FontSize(10).FontWeight(600).FontFeatures("tnum").TextColor(colorWhite).NoWrap()
			})
		})

		// 紧凑文字区：紧贴标题与 UP 主，消除单行标题下方的空洞留白
		titleColor := mp.Text
		if isCurrent {
			titleColor = mp.Accent
		}
		ui.Column(c).FillWidth().Padding(8, 10, 10, 10).Gap(4).Children(func() {
			ui.Text(c, tr.DisplayTitle()).FontSize(13).FontWeight(600).TextColor(titleColor).MaxLines(2)
			ui.Text(c, tr.Artist).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
		})
	})
	if card.Clicked() {
		a.player.PlayQueue(list, idx)
	}
}

// ---------------------------------------------------------------------------
// 搜索页（一体化搜索胶囊 + 出结果自动收起热词 + 宽标题单曲行）
// ---------------------------------------------------------------------------

func formatSearchCountLabel(loaded, total int) string {
	if total >= 1000 && total > loaded {
		return fmt.Sprintf("搜索结果 · 已加载 %d / 1000+", loaded)
	}
	if total > loaded {
		return fmt.Sprintf("搜索结果 · 已加载 %d / %d", loaded, total)
	}
	return fmt.Sprintf("搜索结果 · 共 %d 条", loaded)
}

func (a *App) renderMobileSearchPage(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	a.dataMu.RLock()
	results := append([]bilibili.Track(nil), a.searchResults...)
	activeKeyword := a.searchKeyword
	order := a.searchOrder
	total := a.searchTotal
	hasMore := a.searchHasMore
	loading := a.searchLoading
	loadingMore := a.searchLoadingMore
	errMsg := a.searchErr
	a.dataMu.RUnlock()

	ui.Text(c, "搜索").FontSize(24).FontWeight(800).LetterSpacing(-0.4).TextColor(mp.Text)

	// 一体化无框圆角搜索胶囊
	bar := ui.Row(c).FillWidth().Height(42).Padding(0, 6, 0, 14).Radius(21).
		Background(mp.SurfaceRaised).AlignItems(ui.Center).Gap(8)
	if !mp.Dark {
		bar.Background(mp.Surface).Shadow(0, 2, 8, 0, ui.RGBA(15, 23, 42, 0.05))
	}
	bar.Children(func() {
		ui.Icon(c, iconSearch).Size(16, 16).TextColor(mp.TextMuted)
		inp := ui.TextInputBase(c.Key("mob-search"), &a.searchInput).
			Placeholder("搜歌名、UP主、BV号或 b23.tv 链接…").FontSize(14).TextColor(mp.Text).
			Grow(1).MinWidth(0).FocusRing(false)
		if inp.Submitted() {
			a.RunSearch(a.searchInput)
		}
		if a.searchInput != "" {
			if mobCircleIconBtn(c.Key("mob-search-clr"), iconClose, 12, 26, mp.Text, mp.TextMuted.Alpha(0.24), "清空搜索").Clicked() {
				a.ClearSearchResults()
			}
		}
		if mobActionPill(c.Key("mob-search-go"), nil, "搜索", mp.Accent, colorWhite, 30).Label("执行搜索").Clicked() {
			a.RunSearch(a.searchInput)
		}
	})

	// 排序胶囊条（仅在已有关键词或结果时展示，短链解析 loading 期间不展示）
	if activeKeyword != "" || len(results) > 0 {
		ui.ScrollHorizontal(c.Key("mob-search-orders")).FillWidth().Gap(8).Children(func() {
			for _, opt := range searchOrderOptions {
				if mobChip(c.Key("mob-sord-"+string(opt.order)), opt.label, order == opt.order, mp).Clicked() {
					a.SetSearchOrder(opt.order)
				}
			}
		})
	}

	// 仅在未展示结果且存在本地搜索记录时显示「最近搜索」
	if len(results) == 0 && !loading {
		searchHist := a.store.SearchHistory()
		if len(searchHist) > 0 {
			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					mobSectionHeader(c, "最近搜索", mp)
					clrHist := ui.ButtonBase(c.Key("mob-shist-clear")).Height(26).Padding(0, 8).Radius(13).
						AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("清空搜索历史").Cursor(ui.CursorPointer)
					clrHist.Children(func() {
						ui.Text(c, "清空").FontSize(12).FontWeight(500).TextColor(mp.TextMuted).NoWrap()
					})
					if clrHist.Clicked() {
						_ = a.store.ClearSearchHistory()
					}
				})
				ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
					for i, kw := range searchHist {
						if mobChip(c.Key(fmt.Sprintf("mob-shist-%d-%s", i, kw)), kw, false, mp).Clicked() {
							a.RunSearch(kw)
						}
					}
				})
			})
		}
	}

	if loading {
		mobEmptyState(c, iconSearch, "正在搜索 B 站曲库", "为你匹配高清音频与原视频…", "", "", nil, mp)
		return
	}
	if errMsg != "" {
		mobEmptyState(c, iconSearch, "搜索出错", errMsg, "", "", nil, mp)
		return
	}
	if len(results) == 0 {
		mobEmptyState(c, iconSearch, "发现想听的音乐", "输入歌名、UP主，或粘贴 BV / b23.tv 链接", "", "", nil, mp)
		return
	}

	// 结果头部栏（显示已加载条数 + 轻量级清除按钮）
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(0, 2).Children(func() {
		ui.Text(c, formatSearchCountLabel(len(results), total)).FontSize(12.5).FontWeight(600).TextColor(mp.TextSub)
		clr := ui.ButtonBase(c.Key("mob-search-reset")).Height(28).Padding(0, 8).Radius(14).
			AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("清除结果").Cursor(ui.CursorPointer)
		clr.Children(func() {
			ui.Text(c, "清除结果").FontSize(12).FontWeight(500).TextColor(mp.TextSub).NoWrap()
		})
		if clr.Clicked() {
			a.ClearSearchResults()
		}
	})

	a.renderMobileTrackList(c, mp, snap, results, "")

	if hasMore {
		ui.Row(c).FillWidth().Justify(ui.Center).PaddingTop(8).Children(func() {
			lbl := "加载更多"
			if loadingMore {
				lbl = "正在加载…"
			}
			if mobActionPill(c.Key("mob-search-more"), nil, lbl, mp.SurfaceRaised, mp.Text, 38).Disabled(loadingMore).Clicked() {
				a.LoadMoreSearch()
			}
		})
	} else {
		ui.Row(c).FillWidth().Justify(ui.Center).PaddingTop(8).Children(func() {
			ui.Text(c, "已显示全部搜索结果").FontSize(11.5).TextColor(mp.TextMuted)
		})
	}
}

// ---------------------------------------------------------------------------
// 音乐库（单行横向滚动胶囊标签 + 统一空态 + 抽屉新建歌单）
// ---------------------------------------------------------------------------

func (a *App) renderMobileLibraryPage(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	switch a.page {
	case PageFavorites:
		a.mobileLibTab = 0
	case PageBiliFolders:
		a.mobileLibTab = 1
	case PagePlaylist:
		a.mobileLibTab = 2
	case PageDownloads:
		a.mobileLibTab = 3
	case PageHistory:
		a.mobileLibTab = 4
	}

	a.dataMu.RLock()
	user := a.user
	a.dataMu.RUnlock()

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "音乐库").FontSize(24).FontWeight(800).LetterSpacing(-0.4).TextColor(mp.Text)
		if user != nil {
			var avatarBmp *ui.Bitmap
			if user.Avatar != "" {
				avatarBmp, _ = a.getCover(user.Avatar)
			}
			ui.Row(c).Height(32).Padding(0, 10, 0, 5).Radius(16).Background(mp.SurfaceRaised).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Box(c).Size(22, 22).Radius(11).Clip().Background(mp.Surface).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					if avatarBmp != nil {
						ui.Image(c, avatarBmp).Fill().Fit(ui.Cover)
					} else {
						ui.Icon(c, iconUser).Size(12, 12).TextColor(mp.Accent)
					}
				})
				ui.Text(c, user.Name).FontSize(12).FontWeight(600).TextColor(mp.Text).SingleLine().MaxWidth(120)
			})
		} else if a.mobileLibTab != 1 {
			// B站收藏空态下已有居中主按钮，避免同一屏出现两个登录按钮
			if mobActionPill(c.Key("mob-lib-login"), iconUser, "登录 B 站", mp.SurfaceRaised, mp.Text, 32).Clicked() {
				a.OpenLoginModal()
			}
		}
	})

	// 严格单行横向滚动胶囊导航（绝不折行落单）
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
	ui.ScrollHorizontal(c.Key("mob-lib-tabs")).FillWidth().Gap(8).Children(func() {
		for _, t := range tabs {
			if mobChip(c.Key(fmt.Sprintf("mob-lib-tab-%d", t.idx)), t.label, a.mobileLibTab == t.idx, mp).Clicked() {
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				a.selectMobileLibraryTab(t.idx)
			}
		}
	})

	switch a.mobileLibTab {
	case 0:
		favs := a.store.Favorites()
		if len(favs) == 0 {
			mobEmptyState(c, iconHeart, "还没有喜欢的音乐", "在播放页点亮红心，即可将心仪歌曲收藏到这里", "", "", nil, mp)
			return
		}
		a.renderMobileCollectionHeader(c, mp, "我喜欢的音乐", fmt.Sprintf("共 %d 首", len(favs)), favs, "mob-fav-all")
		a.renderMobileTrackList(c, mp, snap, favs, "")

	case 1:
		a.renderMobileBiliFolders(c, mp, snap)

	case 2:
		a.renderMobilePlaylists(c, mp, snap)

	case 3:
		a.renderMobileDownloads(c, mp, snap)

	case 4:
		hist := a.store.History()
		if len(hist) == 0 {
			mobEmptyState(c, iconHistory, "暂无播放记录", "去发现页挑一首歌开始听吧", "", "", nil, mp)
			return
		}
		a.renderMobileCollectionHeader(c, mp, "最近播放", fmt.Sprintf("共 %d 首", len(hist)), hist, "mob-hist-all")
		a.renderMobileTrackList(c, mp, snap, hist, "")
	}
}

func (a *App) renderMobileCollectionHeader(c *ui.Context, mp mobilePalette, title, sub string, tracks []bilibili.Track, btnKey string) {
	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(17).FontWeight(700).TextColor(mp.Text).SingleLine()
			ui.Text(c, sub).FontSize(12).TextColor(mp.TextSub).SingleLine()
		})
		if len(tracks) > 0 {
			if mobActionPill(c.Key(btnKey), iconPlay, "播放全部", mp.Accent, colorWhite, 34).Clicked() {
				a.player.PlayQueue(tracks, 0)
			}
		}
	})
}

func (a *App) renderMobileBiliFolders(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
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
		mobEmptyState(c, iconFolder, "同步你的 B 站收藏夹与合集", "支持扫码或 Cookie 登录，解锁收藏与高音质", "立即登录", "mob-fld-login", func() {
			a.OpenLoginModal()
		}, mp)
		return
	}

	subLabels := []string{
		fmt.Sprintf("收藏夹 (%d)", len(folders)),
		fmt.Sprintf("订阅合集 (%d)", len(collected)),
		fmt.Sprintf("稍后再看 (%d)", len(toView)),
	}
	mobSegmentedControl(c, "mob-bf-tab", subLabels, tab, mp, func(idx int) {
		a.dataMu.Lock()
		a.biliFolderTab = idx
		a.activeFolderID = 0
		a.activeFolderName = ""
		a.activeFolderList = nil
		a.activeFolderMore = false
		a.dataMu.Unlock()
		if idx == 0 && len(folders) > 0 {
			a.LoadBiliFolder(folders[0].ID, folders[0].Title, false, true)
		} else if idx == 1 && len(collected) > 0 {
			a.LoadBiliFolder(collected[0].ID, collected[0].Title, collected[0].IsSeason, true)
		}
	})

	if tab == 2 {
		if len(toView) == 0 {
			mobEmptyState(c, iconHistory, "稍后再看是空的", "在 B 站加入稍后再看的视频会出现在这里", "", "", nil, mp)
			return
		}
		a.renderMobileCollectionHeader(c, mp, "稍后再看", fmt.Sprintf("共 %d 首", len(toView)), toView, "mob-toview-all")
		a.renderMobileTrackList(c, mp, snap, toView, "")
		return
	}

	list := folders
	if tab == 1 {
		list = collected
	}
	if len(list) == 0 {
		mobEmptyState(c, iconFolder, "该分类下暂无内容", "", "", "", nil, mp)
		return
	}

	ui.ScrollHorizontal(c.Key(fmt.Sprintf("mob-fld-strip-%d", tab))).FillWidth().Gap(8).Children(func() {
		for _, f := range list {
			lbl := fmt.Sprintf("%s (%d)", f.Title, f.MediaCount)
			if mobChip(c.Key(fmt.Sprintf("mob-fld-%d", f.ID)), lbl, f.ID == activeID, mp).Clicked() {
				a.LoadBiliFolder(f.ID, f.Title, f.IsSeason, true)
			}
		}
	})

	if activeName != "" {
		a.renderMobileCollectionHeader(c, mp, activeName, fmt.Sprintf("已加载 %d 首", len(activeList)), activeList, "mob-fld-play")
	}
	if activeLoad && len(activeList) == 0 {
		mobEmptyState(c, iconRefresh, "正在加载曲目列表…", "", "", "", nil, mp)
		return
	}
	a.renderMobileTrackList(c, mp, snap, activeList, "")
	if activeMore {
		ui.Row(c).FillWidth().Justify(ui.Center).PaddingTop(6).Children(func() {
			lbl := "加载下一页"
			if activeLoad {
				lbl = "正在加载…"
			}
			if mobActionPill(c.Key("mob-fld-more"), nil, lbl, mp.SurfaceRaised, mp.Text, 36).Clicked() {
				a.LoadBiliFolder(activeID, activeName, false, false)
			}
		})
	}
}

func (a *App) renderMobilePlaylists(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	pls := a.store.Playlists()
	if len(pls) == 0 {
		mobEmptyState(c, iconPlaylist, "还没有自建歌单", "创建专属歌单，或通过 WebDAV 同步桌面端", "新建歌单", "mob-pl-empty-new", func() {
			a.mobileNewPlSheetOpen = true
		}, mp)
		return
	}

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
		ui.Text(c, fmt.Sprintf("自建歌单 (%d)", len(pls))).FontSize(17).FontWeight(700).TextColor(mp.Text)
		if mobActionPill(c.Key("mob-pl-open-new"), iconPlus, "新建歌单", mp.SurfaceRaised, mp.Text, 32).Clicked() {
			a.mobileNewPlSheetOpen = true
		}
	})

	if a.selectedPlaylist == "" {
		a.selectedPlaylist = pls[0].ID
	}

	ui.ScrollHorizontal(c.Key("mob-pl-strip")).FillWidth().Gap(8).Children(func() {
		for _, pl := range pls {
			lbl := fmt.Sprintf("%s (%d)", pl.Name, len(pl.Tracks))
			if mobChip(c.Key("mob-pl-chip-"+pl.ID), lbl, pl.ID == a.selectedPlaylist, mp).Clicked() {
				a.selectedPlaylist = pl.ID
			}
		}
	})

	pl := pls[0]
	found := false
	for _, p := range pls {
		if p.ID == a.selectedPlaylist {
			pl = p
			found = true
			break
		}
	}
	if !found {
		a.selectedPlaylist = pl.ID
	}

	ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, pl.Name).FontSize(16).FontWeight(700).TextColor(mp.Text).SingleLine()
			ui.Text(c, fmt.Sprintf("共 %d 首", len(pl.Tracks))).FontSize(12).TextColor(mp.TextSub)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if len(pl.Tracks) > 0 {
				if mobActionPill(c.Key("mob-pl-play"), iconPlay, "播放全部", mp.Accent, colorWhite, 34).Clicked() {
					a.player.PlayQueue(pl.Tracks, 0)
				}
			}
			if mobCircleIconBtn(c.Key("mob-pl-rename"), iconEdit, 15, 34, mp.Text, mp.SurfaceRaised, "重命名歌单").Clicked() {
				a.openRenamePlaylist(pl)
			}
			if mobCircleIconBtn(c.Key("mob-pl-del"), iconTrash, 15, 34, mp.Danger, mp.SurfaceRaised, "删除歌单").Clicked() {
				_ = a.store.DeletePlaylist(pl.ID)
				a.selectedPlaylist = ""
				a.showToast("已删除歌单")
			}
		})
	})

	if len(pl.Tracks) == 0 {
		mobEmptyState(c, iconPlaylist, "歌单还是空的", "点击任意歌曲右侧 + 号即可添加到此歌单", "", "", nil, mp)
		return
	}
	a.renderMobileTrackList(c, mp, snap, pl.Tracks, pl.ID)
}

func (a *App) renderMobileDownloads(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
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
		mobEmptyState(c, iconDownload, "还没有离线下载的歌曲", "在歌曲列表或播放页点击下载图标，即可永久保存到本地离线播放", "", "", nil, mp)
		return
	}

	a.renderMobileCollectionHeader(
		c, mp,
		"离线下载",
		fmt.Sprintf("共 %d 首 · 占用 %s · 无网可播", len(pinned), formatBytes(totalBytes)),
		tracks,
		"mob-dl-all",
	)

	card := ui.Column(c).FillWidth().Clip().Dividers(0.5, mp.Hairline)
	mobCardStyle(card, mp, 14)
	card.Children(func() {
		for i, it := range pinned {
			tr := it.Track
			isCurrent := isCurrentTrack(snap.Track, tr)
			titleColor := mp.Text
			rowBg := ui.Color{}
			if isCurrent {
				rowBg = mp.AccentSoft
				titleColor = mp.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)
			row := ui.Row(c.Key(fmt.Sprintf("mob-dl-%d-%s", i, tr.Key()))).FillWidth().Padding(10, 12).
				Background(rowBg).AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer)
			row.Children(func() {
				ui.Box(c).Width(54).Height(38).Radius(8).Clip().Background(mp.SurfaceRaised).Children(func() {
					if bmp != nil {
						ui.Image(c, bmp).Fill().Fit(ui.Cover)
					}
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						if isCurrent {
							icColor := mp.Accent
							lbl := "正在播放"
							if !snap.Playing {
								icColor = mp.Accent.Alpha(0.55)
								lbl = "当前已暂停"
							}
							ui.Box(c).Shrink(0).Label(lbl).Children(func() {
								ui.Icon(c, iconEqualizer).Size(12, 12).TextColor(icColor)
							})
						}
						ui.Text(c, tr.DisplayTitle()).FontSize(14).FontWeight(600).TextColor(titleColor).SingleLine().Grow(1).MinWidth(0)
					})
					meta := fmt.Sprintf("%s · %s · %s", tr.Artist, formatBytes(it.SizeBytes), formatSeconds(tr.Duration))
					if it.QualityLabel != "" {
						meta = fmt.Sprintf("%s · %s", it.QualityLabel, meta)
					}
					ui.Text(c, meta).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
				})
				if mobCircleIconBtn(c.Key(fmt.Sprintf("mob-dl-rm-%d", i)), iconTrash, 15, 32, mp.TextMuted, ui.Color{}, "删除离线文件").Clicked() {
					_ = a.cacheMgr.DeletePinned(tr.Key())
					a.showToast("已删除离线下载")
				}
			})
			if row.Clicked() {
				a.player.PlayQueue(tracks, i)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 视频详情页（多 P / 合集展开）
// ---------------------------------------------------------------------------

func (a *App) renderMobileVideoDetailPage(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
		if mobActionPill(c.Key("mob-det-back"), nil, "← 返回", mp.SurfaceRaised, mp.Text, 32).Clicked() {
			if a.prevPage != "" && a.prevPage != PageVideoDetail {
				a.page = a.prevPage
			} else {
				a.page = PageDiscover
			}
		}
	})

	a.dataMu.RLock()
	d := a.detail
	loading := a.detailLoading
	errMsg := a.detailErr
	a.dataMu.RUnlock()

	if loading {
		mobEmptyState(c, iconRefresh, "正在解析分 P 与合集…", "", "", "", nil, mp)
		return
	}
	if errMsg != "" || d == nil {
		mobEmptyState(c, iconClose, "加载失败", errMsg, "", "", nil, mp)
		return
	}

	tracks := d.ToTracks()
	bmp, _ := a.getCover(d.CoverURL)

	hero := ui.Column(c).FillWidth().Padding(14).Gap(14)
	mobCardStyle(hero, mp, 16)
	hero.Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Width(112).Height(72).Radius(10).Clip().Background(mp.SurfaceRaised).Children(func() {
				if bmp != nil {
					ui.Image(c, bmp).Fill().Fit(ui.Cover)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Text(c, d.Title).FontSize(15).FontWeight(700).TextColor(mp.Text).MaxLines(2)
				ui.Text(c, fmt.Sprintf("%s · 共 %dP", d.Artist, len(tracks))).FontSize(12).TextColor(mp.TextSub).SingleLine()
			})
		})
		ui.Row(c).FillWidth().Wrap().Gap(8).Children(func() {
			if mobActionPill(c.Key("mob-det-play"), iconPlay, "播放全部", mp.Accent, colorWhite, 34).Clicked() {
				a.player.PlayQueue(tracks, 0)
			}
			if mobActionPill(c.Key("mob-det-mv"), nil, "看原视频", mp.SurfaceRaised, mp.Text, 34).Clicked() {
				a.player.PlayQueue(tracks, 0)
				a.nowPlayingOpen = true
				a.setVideoModeWithWindow(player.VideoCover)
			}
			if mobActionPill(c.Key("mob-det-save"), iconPlus, "存为歌单", mp.SurfaceRaised, mp.Text, 34).Clicked() {
				pl, err := a.store.CreatePlaylist(d.Title, tracks)
				if err == nil {
					a.showToast("已保存为本地歌单：" + pl.Name)
				}
			}
		})
	})

	mobSectionHeader(c, fmt.Sprintf("分 P 曲目列表 (%d)", len(tracks)), mp)
	a.renderMobileTrackList(c, mp, snap, tracks, "")

	if d.Season != nil && len(d.Season.Episodes) > 0 {
		mobSectionHeader(c, fmt.Sprintf("所属合集 · %s (%d)", d.Season.Title, len(d.Season.Episodes)), mp)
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
		a.renderMobileTrackList(c, mp, snap, seasonTracks, "")
	}
}

// ---------------------------------------------------------------------------
// 精致移动端曲目列表（16:10 缩略图 + 角标分 P + 超宽歌名空间）
// ---------------------------------------------------------------------------

func (a *App) renderMobileTrackList(c *ui.Context, mp mobilePalette, snap player.Snapshot, tracks []bilibili.Track, localPlaylistID string) {
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		for i, tr := range tracks {
			isCurrent := isCurrentTrack(snap.Track, tr)
			bg := ui.Color{}
			titleColor := mp.Text
			if isCurrent {
				bg = mp.AccentSoft
				titleColor = mp.Accent
			}
			bmp, _ := a.getCover(tr.CoverURL)
			hasMultiP := a.page != PageVideoDetail && (tr.TotalPages > 1 || (tr.TotalPages == 0 && tr.Duration >= 10*60))

			row := ui.Row(c.Key(fmt.Sprintf("mtr-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 6).Radius(12).
				Background(bg).AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer)
			thumbClicked := false
			row.Children(func() {
				// 16:10 封面缩略图：整块封面都是独立点击热区（多 P 视频点封面直接进分 P 详情，单 P 视频点封面直接播放）
				thumbLabel := "播放 " + tr.DisplayTitle()
				if hasMultiP {
					thumbLabel = "展开视频分 P"
				}
				thumb := ui.ButtonBase(c.Key(fmt.Sprintf("mtr-th-%d-%s", i, tr.Key()))).
					Width(58).Height(42).Radius(8).Clip().Background(mp.SurfaceRaised).
					FocusRing(false).Label(thumbLabel).Cursor(ui.CursorPointer)
				thumb.Children(func() {
					renderFadeCover(c, thumb, bmp, 16, mp.TextMuted)
					if hasMultiP {
						pLbl := "分P"
						if tr.TotalPages > 1 {
							pLbl = fmt.Sprintf("%dP", tr.TotalPages)
						}
						ui.Box(c).Absolute().Right(3).Bottom(3).Padding(1, 4).Radius(4).Background(ui.RGBA(0, 0, 0, 0.72)).PassThrough().Children(func() {
							ui.Text(c, pLbl).FontSize(9).FontWeight(700).FontFeatures("tnum").TextColor(colorWhite).NoWrap()
						})
					}
				})
				if thumb.Clicked() {
					thumbClicked = true
					if hasMultiP {
						a.OpenVideoDetail(tr.BVID)
					} else {
						a.player.PlayQueue(tracks, i)
					}
				}

				ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(5).Children(func() {
						if isCurrent {
							icColor := mp.Accent
							lbl := "正在播放"
							if !snap.Playing {
								icColor = mp.Accent.Alpha(0.55)
								lbl = "当前已暂停"
							}
							ui.Box(c).Shrink(0).Label(lbl).Children(func() {
								ui.Icon(c, iconEqualizer).Size(12, 12).TextColor(icColor)
							})
						}
						ui.Text(c, tr.DisplayTitle()).FontSize(14).FontWeight(600).TextColor(titleColor).SingleLine().Grow(1).MinWidth(0)
					})
					sub := tr.Subtitle()
					if tr.Duration > 0 {
						sub = fmt.Sprintf("%s · %s", sub, formatSeconds(tr.Duration))
					}
					ui.Text(c, sub).FontSize(12).TextColor(mp.TextSub).SingleLine()
				})

				ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
					if pct, busy := a.downloadPct(tr.Key()); busy {
						ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(11).FontWeight(700).FontFeatures("tnum").TextColor(mp.Accent).Padding(0, 6).NoWrap()
					} else if a.cacheMgr != nil && a.cacheMgr.IsPinned(tr.Key()) {
						ui.Box(c).Size(32, 32).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
							ui.Icon(c, iconCheck).Size(15, 15).TextColor(mp.Accent)
						})
					} else {
						if mobCircleIconBtn(c.Key(fmt.Sprintf("mtr-dl-%d", i)), iconDownload, 16, 32, mp.TextMuted, ui.Color{}, "离线下载").Clicked() {
							a.DownloadTrack(tr)
						}
					}

					if mobCircleIconBtn(c.Key(fmt.Sprintf("mtr-addpl-%d", i)), iconPlus, 16, 32, mp.TextMuted, ui.Color{}, "添加到歌单").Clicked() {
						tCopy := tr
						a.addToPlTrack = &tCopy
						a.addToPlModalOpen = true
					}
					if localPlaylistID != "" {
						if mobCircleIconBtn(c.Key(fmt.Sprintf("mtr-del-%d", i)), iconTrash, 15, 32, mp.TextMuted, ui.Color{}, "移除").Clicked() {
							_ = a.store.RemoveTrackFromPlaylist(localPlaylistID, tr.Key())
						}
					}
				})
			})
			if !thumbClicked && row.Clicked() {
				a.player.PlayQueue(tracks, i)
			}
		}
	})
}

// ---------------------------------------------------------------------------
// 移动端专属二级原生设置页（Apple Inset Grouped 风格：一级概览 + 四大精修二级子页）
// ---------------------------------------------------------------------------

func mobSettingsFooter(c *ui.Context, text string, mp mobilePalette) {
	ui.Text(c, text).FontSize(12).TextColor(mp.TextMuted).Padding(0, 12)
}

func mobIndentedDivider(c *ui.Context, leftInset float32, mp mobilePalette) {
	ui.Box(c).FillWidth().PaddingLeft(leftInset).Children(func() {
		ui.Box(c).FillWidth().Height(0.5).Background(mp.Hairline)
	})
}

func (a *App) renderMobileSettingsPage(c *ui.Context, mp mobilePalette) {
	if a.mobileSettingsSub != "" {
		a.renderMobileSettingsSubPage(c, mp)
		return
	}

	a.dataMu.RLock()
	user := a.user
	a.dataMu.RUnlock()

	ui.Text(c, "设置").FontSize(24).FontWeight(800).LetterSpacing(-0.4).TextColor(mp.Text)

	// 1. B 站账号置顶卡片（52×52 圆形头像微描边 + 昵称与会员状态 + 精致登录/退出胶囊）
	accountCard := ui.Row(c).FillWidth().Padding(14, 16).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12)
	mobCardStyle(accountCard, mp, 16)
	accountCard.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
			var avatarBmp *ui.Bitmap
			if user != nil && user.Avatar != "" {
				avatarBmp, _ = a.getCover(user.Avatar)
			}
			avatarEdge := ui.RGBA(255, 255, 255, 0.10)
			if !mp.Dark {
				avatarEdge = ui.RGBA(15, 23, 42, 0.08)
			}
			avatarBox := ui.Box(c.Key("mob-set-avatar")).Size(52, 52).Radius(26).Clip().
				Background(mp.SurfaceRaised).Border(1, avatarEdge).
				AlignItems(ui.Center).Justify(ui.Center)
			avatarBox.Children(func() {
				if avatarBmp != nil {
					ui.Image(c, avatarBmp).Fill().Fit(ui.Cover)
				} else {
					col := mp.TextSub
					if user != nil {
						col = mp.Accent
					}
					ui.Icon(c, iconUser).Size(24, 24).TextColor(col)
				}
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
				if user != nil {
					ui.Text(c, user.Name).FontSize(16).FontWeight(700).TextColor(mp.Text).SingleLine()
					sub := "已启用收藏夹同步与高音质"
					if user.VIPLabel != "" {
						sub = user.VIPLabel + " · 收藏夹同步与高音质"
					}
					ui.Text(c, sub).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
				} else {
					ui.Text(c, "B 站账号 · 游客模式").FontSize(15.5).FontWeight(700).TextColor(mp.Text).SingleLine()
					ui.Text(c, "登录后同步收藏夹并解锁高音质").FontSize(11.5).TextColor(mp.TextSub).SingleLine()
				}
			})
		})
		if user != nil {
			b := ui.ButtonBase(c.Key("mob-set-logout")).Height(30).Padding(0, 12).Radius(15).
				Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).Label("退出登录").Cursor(ui.CursorPointer)
			b.Children(func() {
				ui.Text(c, "退出登录").FontSize(12).FontWeight(600).TextColor(mp.Danger).NoWrap()
			})
			if b.Clicked() {
				a.Logout()
			}
		} else {
			if mobActionPill(c.Key("mob-set-login"), nil, "登录 B 站", mp.Accent, colorWhite, 32).Clicked() {
				a.OpenLoginModal()
			}
		}
	})

	// 2. 分组清爽一级设置菜单（文字左对齐内缩分割线 + 两组轻盈分层）
	themeSummary := "深色主题"
	switch a.themePref {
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
		if a.webdavAutoSync {
			wdSummary = "自动同步已开"
		} else {
			wdSummary = "已配置"
		}
	}

	type settingsNavItem struct {
		id      string
		icon    *ui.SVG
		tint    ui.Color
		title   string
		summary string
	}

	renderNavGroup := func(header string, items []settingsNavItem) {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			if header != "" {
				ui.Text(c, header).FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
			}
			card := ui.Column(c).FillWidth().Clip()
			mobCardStyle(card, mp, 16)
			card.Children(func() {
				for idx, it := range items {
					if idx > 0 {
						mobIndentedDivider(c, 58, mp)
					}
					row := ui.Row(c.Key("mob-set-nav-"+it.id)).FillWidth().Height(54).Padding(0, 14, 0, 14).
						Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).
						Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(it.title)
					if row.Pressed() {
						row.Background(mp.SurfaceRaised)
					}
					row.Children(func() {
						ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(12).Children(func() {
							ui.Box(c).Size(30, 30).Radius(8).Background(it.tint.Alpha(0.15)).
								AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Icon(c, it.icon).Size(16, 16).TextColor(it.tint)
							})
							ui.Text(c, it.title).FontSize(14.5).FontWeight(600).TextColor(mp.Text).SingleLine()
						})
						ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
							ui.Text(c, it.summary).FontSize(12.5).FontFeatures("tnum").TextColor(mp.TextSub).NoWrap()
							ui.Icon(c, iconChevronRight).Size(15, 15).TextColor(mp.TextMuted)
						})
					})
					if row.Clicked() {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.mobileSettingsSub = it.id
					}
				}
			})
		})
	}

	renderNavGroup("个性化与播放", []settingsNavItem{
		{"appearance", iconSunMoon, ui.Hex("#8B5CF6"), "外观主题", themeSummary},
		{"playback", iconMusic, mp.Accent, "播放与音质", qualSummary},
	})

	updSummary := nonEmptyStr(a.updaterSvc.Current(), "检查更新")
	if st := a.snapshotUpdate(); st.readyToRestart {
		updSummary = "待重启"
	} else if st.info != nil && st.info.HasUpdate && st.info.LatestVersion != st.ignoredVersion {
		updSummary = "新版本 " + st.info.LatestVersion
	}

	renderNavGroup("存储与同步", []settingsNavItem{
		{"cache", iconDownload, ui.Hex("#3B82F6"), "离线缓存", cacheSummary},
		{"webdav", iconCloud, ui.Hex("#10B981"), "WebDAV 多端同步", wdSummary},
		{"update", iconRefresh, ui.Hex("#F59E0B"), "软件更新", updSummary},
	})

	ui.Row(c).FillWidth().Justify(ui.Center).Padding(16, 0, 4, 0).Children(func() {
		ui.Text(c, "MyBilibili · 原生 B 站听歌客户端").FontSize(11.5).TextColor(mp.TextMuted.Alpha(0.72))
	})
}

func (a *App) renderMobileSettingsSubPage(c *ui.Context, mp mobilePalette) {
	titles := map[string]string{
		"appearance": "外观主题",
		"playback":   "播放与音质",
		"cache":      "离线缓存",
		"webdav":     "WebDAV 多端同步",
		"update":     "软件更新",
	}
	title := titles[a.mobileSettingsSub]
	if title == "" {
		a.mobileSettingsSub = ""
		return
	}

	// 统一 iOS 居中导航栏（左返回 | 居中 17sp 标题 | 右侧对称占位或保存按钮）
	ui.Row(c).FillWidth().Height(42).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		if mobCircleIconBtn(c.Key("mob-set-sub-back"), iconChevronLeft, 20, 34, mp.Text, mp.SurfaceRaised, "返回设置").Clicked() {
			a.mobileSettingsSub = ""
		}
		ui.Text(c, title).FontSize(17).FontWeight(700).LetterSpacing(-0.2).TextColor(mp.Text).SingleLine()
		if a.mobileSettingsSub == "webdav" {
			saveBtn := ui.ButtonBase(c.Key("mob-wd-save")).Height(32).Padding(0, 10).Radius(16).
				AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("保存配置").Cursor(ui.CursorPointer)
			saveBtn.Children(func() {
				ui.Text(c, "保存").FontSize(14.5).FontWeight(700).TextColor(mp.Accent).NoWrap()
			})
			if saveBtn.Clicked() {
				a.SaveWebDAVSettings()
			}
		} else {
			ui.Box(c).Size(34, 34)
		}
	})

	switch a.mobileSettingsSub {
	case "appearance":
		a.renderMobileAppearanceSubPage(c, mp)
	case "playback":
		a.renderMobilePlaybackSubPage(c, mp)
	case "cache":
		a.renderMobileCacheSubPage(c, mp)
	case "webdav":
		a.renderMobileWebDAVSubPage(c, mp)
	case "update":
		a.renderMobileUpdateSubPage(c, mp)
	}
}

// 二级子页 1：外观主题（iOS「显示与亮度」三列实时迷你界面预览卡）
func (a *App) renderMobileAppearanceSubPage(c *ui.Context, mp mobilePalette) {
	renderMiniPhone := func(dark bool) {
		canvas := ui.Hex("#F3F4F8")
		cardBg := ui.Hex("#FFFFFF")
		barBg := ui.Hex("#FFFFFF")
		titleLine := ui.Hex("#1E1E28").Alpha(0.75)
		subLine := ui.Hex("#646478").Alpha(0.35)
		accent := ui.Hex("#E4435C")
		if dark {
			canvas = ui.Hex("#0E0E12")
			cardBg = ui.Hex("#1C1C26")
			barBg = ui.Hex("#252532")
			titleLine = ui.RGBA(255, 255, 255, 0.72)
			subLine = ui.RGBA(255, 255, 255, 0.22)
			accent = ui.Hex("#F25568")
		}
		ui.Column(c).Fill().Background(canvas).Padding(8, 7, 7, 7).Justify(ui.SpaceBetween).Children(func() {
			ui.Column(c).FillWidth().Gap(6).Children(func() {
				// 顶部状态与标题微缩条
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Width(28).Height(4.5).Radius(2.5).Background(titleLine)
					ui.Box(c).Size(7, 7).Radius(3.5).Background(accent)
				})
				// 迷你两列封面卡
				ui.Row(c).FillWidth().Gap(5).Children(func() {
					for range 2 {
						ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
							ui.Box(c).FillWidth().Height(24).Radius(5).Background(cardBg)
							ui.Box(c).FillWidth().Height(3.5).Radius(2).Background(subLine)
						})
					}
				})
				// 第二排迷你封面卡
				ui.Row(c).FillWidth().Gap(5).Children(func() {
					for range 2 {
						ui.Box(c).Grow(1).Basis(0).Height(20).Radius(5).Background(cardBg)
					}
				})
			})
			// 底部迷你播放胶囊 + 玫瑰进度线
			ui.Column(c).FillWidth().Padding(4, 5).Radius(6).Background(barBg).Gap(3).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Box(c).Width(22).Height(3.5).Radius(2).Background(titleLine)
					ui.Box(c).Size(5, 5).Radius(2.5).Background(accent)
				})
				ui.Box(c).FillWidth().Height(2).Radius(1).Background(accent.Alpha(0.75))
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

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "显示外观").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Row(c).FillWidth().Padding(16, 14, 16, 14).Gap(12)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			for _, opt := range opts {
				active := a.themePref == opt.id
				col := ui.Column(c.Key("mob-theme-card-"+opt.id)).Grow(1).Basis(0).AlignItems(ui.Center).Gap(9).
					Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(opt.label).Checked(active)
				col.Children(func() {
					preview := ui.Box(c).FillWidth().Height(120).Radius(12).Clip()
					if active {
						preview.Border(2, mp.Accent)
					} else {
						preview.Border(1, mp.Hairline)
					}
					preview.Children(func() {
						switch opt.id {
						case "dark":
							renderMiniPhone(true)
						case "light":
							renderMiniPhone(false)
						default:
							// 跟随系统：左深右浅对半无缝切分预览
							ui.Row(c).Fill().Children(func() {
								ui.Box(c).Grow(1).Basis(0).FillHeight().Clip().Children(func() {
									renderMiniPhone(true)
								})
								ui.Box(c).Grow(1).Basis(0).FillHeight().Clip().Children(func() {
									renderMiniPhone(false)
								})
							})
						}
					})

					fg := mp.TextSub
					w := 500
					if active {
						fg = mp.Text
						w = 700
					}
					ui.Text(c, opt.title).FontSize(13.5).FontWeight(w).TextColor(fg).NoWrap()

					// iOS 圆形单选勾
					radio := ui.Box(c).Size(20, 20).Radius(10).AlignItems(ui.Center).Justify(ui.Center)
					if active {
						radio.Background(mp.Accent).Children(func() {
							ui.Icon(c, iconCheck).Size(12, 12).TextColor(colorWhite)
						})
					} else {
						radio.Border(1.5, mp.TextMuted.Alpha(0.45))
					}
				})
				if col.Clicked() {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					a.applyThemePref(opt.id)
				}
			}
		})
		mobSettingsFooter(c, "浅色与深色模式会自动适配系统状态栏图标颜色；全屏播放页始终保持深色封面氛围。", mp)
	})
}

// 二级子页 2：播放与音质（Apple Music 勾选音质列表 + 独立 MV 歌词开关卡）
func (a *App) renderMobilePlaybackSubPage(c *ui.Context, mp mobilePalette) {
	curQualPref := a.store.AudioQualityPref()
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

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "默认偏好音质").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Column(c).FillWidth().Clip()
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			for idx, opt := range qualOpts {
				if idx > 0 {
					mobIndentedDivider(c, 16, mp)
				}
				active := curQualPref == opt.id
				row := ui.Row(c.Key(fmt.Sprintf("mob-set-qual-%d", opt.id))).FillWidth().Padding(12, 16).
					Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).
					Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(opt.label).Checked(active)
				if row.Pressed() {
					row.Background(mp.SurfaceRaised)
				}
				row.Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
							ui.Text(c, opt.label).FontSize(14.5).FontWeight(600).TextColor(mp.Text).NoWrap()
							if opt.badge != "" {
								ui.Box(c).Padding(1.5, 6).Radius(5).Background(mp.AccentSoft).Children(func() {
									ui.Text(c, opt.badge).FontSize(10).FontWeight(700).TextColor(mp.Accent).NoWrap()
								})
							}
						})
						ui.Text(c, opt.desc).FontSize(11.5).TextColor(mp.TextSub).MaxLines(2)
					})
					if active {
						ui.Icon(c, iconCheck).Size(18, 18).TextColor(mp.Accent)
					} else {
						ui.Box(c).Size(18, 18)
					}
				})
				if row.Clicked() {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					a.SetAudioQualityPref(opt.id)
				}
			}
		})
		mobSettingsFooter(c, "听歌时可在全屏播放页随时切换当前单曲音质。", mp)
	})

	ui.Column(c).FillWidth().Gap(8).PaddingTop(4).Children(func() {
		ui.Text(c, "原视频与歌词").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Row(c).FillWidth().Padding(13, 16).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			ui.Text(c, "原视频（MV）叠加歌词").FontSize(14.5).FontWeight(600).TextColor(mp.Text).Grow(1)
			mvOn := a.mvLyricsVisible
			if mobile.Switch(c.Key("mob-set-mv-lrc"), &mvOn).Changed() {
				a.SetMVLyricsVisible(mvOn)
			}
		})
		mobSettingsFooter(c, "部分 B 站 MV 画面自带内嵌字幕，默认关闭以避免重叠；横屏看视频时也可随时开关。", mp)
	})
}

// 二级子页 3：离线缓存（iOS 存储空间可视化条 + 弹簧上限分段 + 独立危险清空行）
func (a *App) renderMobileCacheSubPage(c *ui.Context, mp mobilePalette) {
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
	tempColor := ui.Hex("#3B82F6")
	pinnedColor := ui.Hex("#10B981")

	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "存储占用").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		card := ui.Column(c).FillWidth().Padding(16).Gap(14)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.End).Children(func() {
				ui.Text(c, "已用缓存空间").FontSize(13).FontWeight(500).TextColor(mp.TextSub)
				ui.Row(c).AlignItems(ui.End).Gap(4).Children(func() {
					ui.Text(c, formatBytes(tempBytes+pinnedBytes)).FontSize(19).FontWeight(800).FontFeatures("tnum").TextColor(mp.Text)
					ui.Text(c, "/ "+formatBytes(maxBytes)).FontSize(12.5).FontFeatures("tnum").TextColor(mp.TextMuted).PaddingBottom(2)
				})
			})

			// 分段可视化空间占用条（蓝：临时流式缓存，绿：固定离线下载）
			bar := ui.Box(c).FillWidth().Height(10).Radius(5).Background(mp.SurfaceRaised).Clip()
			bar.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W <= 0 || maxBytes <= 0 {
					return
				}
				denom := float64(max(maxBytes, tempBytes+pinnedBytes))
				x := r.X
				if tempBytes > 0 {
					w := max(float32(8), float32(float64(tempBytes)/denom)*r.W)
					w = min(w, r.W)
					p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, tempColor, r.H/2)
					x += w + 2
				}
				if pinnedBytes > 0 && x < r.X+r.W {
					avail := r.X + r.W - x
					w := max(float32(8), float32(float64(pinnedBytes)/denom)*r.W)
					w = min(w, avail)
					p.Fill(ui.Rect{X: x, Y: r.Y, W: w, H: r.H}, pinnedColor, r.H/2)
				}
			})

			ui.Box(c).FillWidth().Height(0.5).Background(mp.Hairline)

			ui.Column(c).FillWidth().Gap(10).Children(func() {
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Size(8, 8).Radius(4).Background(tempColor)
						ui.Text(c, "临时流式缓存").FontSize(13.5).TextColor(mp.Text)
					})
					ui.Text(c, formatBytes(tempBytes)).FontSize(13.5).FontWeight(600).FontFeatures("tnum").TextColor(mp.TextSub)
				})
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Box(c).Size(8, 8).Radius(4).Background(pinnedColor)
						ui.Text(c, "固定离线下载").FontSize(13.5).TextColor(mp.Text)
					})
					ui.Text(c, fmt.Sprintf("%d 首 · %s", pinnedCount, formatBytes(pinnedBytes))).
						FontSize(13.5).FontWeight(600).FontFeatures("tnum").TextColor(mp.TextSub)
				})
			})
		})
	})

	// 临时缓存上限（复用全应用统一的弹簧滑动分段控件）
	capValues := []int64{512, 1024, 2048, 5120}
	capLabels := []string{"512 MB", "1 GB", "2 GB", "5 GB"}
	curMaxMB := a.store.CacheMaxMB()
	capIdx := 1
	for i, mb := range capValues {
		if mb == curMaxMB {
			capIdx = i
			break
		}
	}
	ui.Column(c).FillWidth().Gap(8).PaddingTop(4).Children(func() {
		ui.Text(c, "临时缓存上限").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		mobSegmentedControl(c, "mob-cache-cap", capLabels, capIdx, mp, func(i int) {
			a.SetCacheMaxMB(capValues[i])
		})
		mobSettingsFooter(c, "超出上限时自动按最近最少播放顺序淘汰临时缓存，不影响手动下载的离线歌曲。", mp)
	})

	// 独立危险操作行（iOS 风格居中红字卡）
	ui.Box(c).FillWidth().PaddingTop(8).Children(func() {
		disabled := tempBytes == 0
		btn := ui.ButtonBase(c.Key("mob-cache-clear")).FillWidth().Height(50).
			AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).Label("清空临时缓存").Disabled(disabled).Cursor(ui.CursorPointer)
		mobCardStyle(btn, mp, 16)
		if btn.Pressed() && !disabled {
			btn.Background(mp.SurfaceRaised)
		}
		fg := mp.Danger
		if disabled {
			fg = mp.TextMuted.Alpha(0.55)
		}
		btn.Children(func() {
			ui.Text(c, "清空临时缓存").FontSize(15).FontWeight(600).TextColor(fg)
		})
		if btn.Clicked() {
			a.ClearTempCache()
		}
	})
}

// 二级子页 4：WebDAV 多端同步（iOS 账号分组行内表单 + 主次操作拆分）
func (a *App) renderMobileWebDAVSubPage(c *ui.Context, mp mobilePalette) {
	a.dataMu.RLock()
	wdBusy := a.webdavBusy
	wdStatus := a.webdavStatus
	wdStatusErr := a.webdavStatusErr
	a.dataMu.RUnlock()

	savedCfg := a.store.WebDAVConfig()

	// 1. 自动同步独立开关卡
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		card := ui.Row(c).FillWidth().Padding(13, 16).Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12)
		mobCardStyle(card, mp, 16)
		card.Children(func() {
			ui.Text(c, "自动同步歌单与偏好").FontSize(14.5).FontWeight(600).TextColor(mp.Text).Grow(1)
			autoOn := a.webdavAutoSync
			if mobile.Switch(c.Key("mob-wd-auto"), &autoOn).Changed() {
				a.ToggleWebDAVAutoSync()
			}
		})
		mobSettingsFooter(c, "支持坚果云、Alist、Nextcloud、NAS；仅同步歌单、收藏与设置，不上传 B 站登录态。", mp)
	})

	// 2. 服务器配置（iOS 行内分组表单：左固定标签 + 右透明无框输入，告别厚重桌面表单）
	ui.Column(c).FillWidth().Gap(8).PaddingTop(4).Children(func() {
		ui.Text(c, "服务器配置").FontSize(12).FontWeight(600).TextColor(mp.TextMuted).Padding(2, 12, 0, 12)
		formCard := ui.Column(c).FillWidth().Clip()
		mobCardStyle(formCard, mp, 16)
		formCard.Children(func() {
			fields := []struct {
				key         string
				label       string
				placeholder string
				val         *string
				password    bool
			}{
				{"mob-wd-ep", "服务器", "https://dav.jianguoyun.com/dav/", &a.webdavEndpoint, false},
				{"mob-wd-user", "用户名", "账号或邮箱", &a.webdavUsername, false},
				{"mob-wd-pass", "密码", "应用专用密码", &a.webdavPassword, true},
				{"mob-wd-dir", "目录", "/MyBilibili", &a.webdavRemoteDir, false},
			}
			for idx, f := range fields {
				if idx > 0 {
					mobIndentedDivider(c, 16, mp)
				}
				ui.Row(c).FillWidth().Height(48).Padding(0, 16).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Text(c, f.label).Width(60).FontSize(14).FontWeight(500).TextColor(mp.Text).NoWrap()
					inp := ui.TextInputBase(c.Key(f.key), f.val).
						Placeholder(f.placeholder).FontSize(13.5).TextColor(mp.Text).
						Grow(1).MinWidth(0).FocusRing(false)
					if f.password {
						inp.Password()
					}
				})
			}
		})

		if !savedCfg.LastSyncAt.IsZero() || wdStatus != "" {
			ui.Column(c).FillWidth().Padding(0, 12).Gap(2).Children(func() {
				if !savedCfg.LastSyncAt.IsZero() {
					ui.Text(c, "上次同步："+savedCfg.LastSyncAt.Local().Format("2006-01-02 15:04")).
						FontSize(12).FontFeatures("tnum").TextColor(mp.TextMuted)
				}
				if wdStatus != "" {
					col := ui.Hex("#10B981")
					if wdStatusErr {
						col = mp.Danger
					}
					ui.Text(c, wdStatus).FontSize(12).TextColor(col)
				}
			})
		}
	})

	// 3. 分清主次的同步操作区：全宽主按钮 + 独立次操作列表卡
	ui.Column(c).FillWidth().Gap(12).PaddingTop(8).Children(func() {
		syncLbl := "立即双向同步"
		if wdBusy {
			syncLbl = "正在同步…"
		}
		if mobActionPill(c.Key("mob-wd-sync"), nil, syncLbl, mp.Accent, colorWhite, 46).FillWidth().Disabled(wdBusy).Clicked() {
			a.RunWebDAVSync("sync", false)
		}

		secCard := ui.Column(c).FillWidth().Clip()
		mobCardStyle(secCard, mp, 16)
		secCard.Children(func() {
			testBtn := ui.ButtonBase(c.Key("mob-wd-test")).FillWidth().Height(48).
				AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).Label("测试连接").Disabled(wdBusy).Cursor(ui.CursorPointer)
			if testBtn.Pressed() && !wdBusy {
				testBtn.Background(mp.SurfaceRaised)
			}
			testBtn.Children(func() {
				ui.Text(c, "测试服务器连接").FontSize(14.5).FontWeight(600).TextColor(ui.Hex("#3B82F6"))
			})
			if testBtn.Clicked() {
				a.TestWebDAVConnection()
			}

			mobIndentedDivider(c, 16, mp)

			pullBtn := ui.ButtonBase(c.Key("mob-wd-pull")).FillWidth().Height(48).
				AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).Label("从云端恢复").Disabled(wdBusy).Cursor(ui.CursorPointer)
			if pullBtn.Pressed() && !wdBusy {
				pullBtn.Background(mp.SurfaceRaised)
			}
			pullBtn.Children(func() {
				ui.Text(c, "从云端覆盖恢复").FontSize(14.5).FontWeight(600).TextColor(mp.Danger)
			})
			if pullBtn.Clicked() {
				a.RunWebDAVSync("pull", false)
			}
		})
	})
}

// ---------------------------------------------------------------------------
// 悬浮圆角迷你播放条 + 极简无框底部导航栏
// ---------------------------------------------------------------------------

func (a *App) renderMobileMiniPlayer(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	if snap.Track == nil {
		return
	}
	bmp, coverAccent := a.getCover(snap.Track.CoverURL)
	ratio := float32(0)
	if snap.Duration > 0 {
		ratio = float32(snap.Position.Seconds() / snap.Duration.Seconds())
		if ratio < 0 {
			ratio = 0
		}
		if ratio > 1 {
			ratio = 1
		}
	}

	// 深色模式融入微弱封面氛围色，浅色模式保持纯净悬浮白卡
	cardBg := mp.MiniBg
	if mp.Dark {
		cardBg = coverAccent.Mix(ui.Hex("#1E1E26"), 0.78)
	}

	card := ui.Box(c).FillWidth().Height(60).Radius(14).Clip().Background(cardBg).
		Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.28))
	if mp.Dark {
		card.Border(0.5, ui.RGBA(255, 255, 255, 0.08))
	} else {
		card.Shadow(0, 4, 16, 0, ui.RGBA(15, 23, 42, 0.10))
	}

	card.Children(func() {
		ui.Row(c).Fill().Padding(0, 8, 2, 10).AlignItems(ui.Center).Gap(10).Children(func() {
			info := ui.Row(c.Key("mob-mini-open")).Grow(1).MinWidth(0).FillHeight().
				AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer).
				Role(ui.RoleButton).Label("展开正在播放")
			info.Children(func() {
				miniCov := ui.Box(c.Key("mob-mini-cov-"+snap.Track.Key())).Size(42, 42).Radius(9).Clip().Background(mp.SurfaceRaised)
				miniCov.Children(func() {
					renderFadeCover(c, miniCov, bmp, 18, mp.Accent)
				})
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, snap.Track.DisplayTitle()).FontSize(13.5).FontWeight(700).TextColor(mp.Text).SingleLine()
					sub := snap.Track.Artist
					if snap.StatusText != "" {
						sub = snap.StatusText
					} else if snap.AudioQuality != "" {
						sub = fmt.Sprintf("%s · %s", snap.Track.Artist, snap.AudioQuality)
					}
					ui.Text(c, sub).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
				})
			})
			// 支持轻点或向上轻扫展开全屏播放页（OuterTune / Spotify 经典手势）
			miniPull := ui.Local(info, "mini-pull", func() float32 { return 0 })
			if _, dy, held := info.Dragged(); held {
				*miniPull += dy
				if *miniPull < -40 {
					*miniPull = 0
					a.nowPlayingOpen = true
				}
			} else if _, vy, ended := info.DragEnded(); ended {
				if *miniPull < -24 || vy < -420 {
					a.nowPlayingOpen = true
				}
				*miniPull = 0
			} else {
				*miniPull = 0
			}
			if info.Clicked() {
				a.nowPlayingOpen = true
			}

			ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
				if playButton(c.Key("mob-mini-play"), snap.Playing, 20, mp.Text).Clicked() {
					a.player.TogglePlayPause()
				}
				if mobCircleIconBtn(c.Key("mob-mini-next"), iconNext, 18, 34, mp.Text, ui.Color{}, "下一首").Clicked() {
					a.player.Next()
				}
				if mobCircleIconBtn(c.Key("mob-mini-q"), iconQueue, 17, 34, mp.TextSub, ui.Color{}, "待播队列").Clicked() {
					a.queueDrawerOpen = !a.queueDrawerOpen
				}
			})
		})

		// 底部内嵌全宽细圆角进度条（清晰可见的未播底轨 + 强调色已播进度）
		trackBg := ui.RGBA(255, 255, 255, 0.16)
		if !mp.Dark {
			trackBg = ui.RGBA(15, 23, 42, 0.10)
		}
		ui.Box(c).Absolute().Left(12).Right(12).Bottom(3).Height(2.5).Radius(1.5).Background(trackBg).Clip().Children(func() {
			if ratio > 0 {
				winW, _ := c.Size()
				if winW <= 0 {
					winW = 360
				}
				trackW := max(float32(100), winW-44)
				ui.Box(c).Height(2.5).Width(trackW * ratio).Radius(1.5).Background(mp.Accent)
			}
		})
	})
}

func (a *App) renderMobileBottomNav(c *ui.Context, mp mobilePalette) {
	_, _, safeBottom, _ := c.SafeArea()
	activeTab := a.mobileActiveNavTab()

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

	// 向下延展覆满 Android 手势导航栏底区，消除底栏与系统条之间的断层
	ui.Column(c).FillWidth().Shrink(0).Background(mp.NavBg).Padding(0, 0, safeBottom, 0).Margin(0, 0, -safeBottom, 0).Children(func() {
		ui.Box(c).FillWidth().Height(0.5).Background(mp.Hairline)
		navRow := ui.Row(c.Key("mob-nav-row")).FillWidth().Padding(6, 8, 8, 8).AlignItems(ui.Center)
		at := navRow.AnimateTo("nav-at", float32(activeTab), navPillSpring)
		// 单一激活胶囊随 Tab 切换以弹簧弹性丝滑横移
		navRow.Draw(func(p *ui.Painter, r ui.Rect) {
			innerW := r.W - 16
			if innerW <= 0 {
				return
			}
			cellW := innerW / float32(len(items))
			cx := r.X + 8 + (at+0.5)*cellW
			p.Fill(ui.Rect{X: cx - 24, Y: r.Y + 9, W: 48, H: 28}, mp.AccentSoft, 14)
		})
		navRow.Children(func() {
			for _, it := range items {
				active := activeTab == it.idx
				fg := mp.TextMuted
				weight := 500
				if active {
					fg = mp.Accent
					weight = 700
				}
				btn := ui.Column(c.Key(fmt.Sprintf("mob-nav-%d", it.idx))).Grow(1).MinWidth(0).Height(50).
					PaddingTop(3).AlignItems(ui.Center).Justify(ui.Start).Gap(3).Cursor(ui.CursorPointer).
					Role(ui.RoleTab).Label(it.label).Checked(active)
				btn.Children(func() {
					ui.Box(c).Width(48).Height(28).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
						ui.Icon(c, it.icon).Size(19, 19).TextColor(fg)
					})
					ui.Text(c, it.label).FontSize(10.5).FontWeight(weight).TextColor(fg).NoWrap()
				})
				if btn.Clicked() {
					if runtime.GOOS == "android" || runtime.GOOS == "ios" {
						mygo.Haptics.Selection()
					}
					a.mobileSettingsSub = ""
					if it.idx == 2 {
						a.selectMobileLibraryTab(a.mobileLibTab)
					} else {
						a.page = it.page
					}
				}
			}
		})
	})
}

// ---------------------------------------------------------------------------
// 全屏沉浸式播放页（封面氛围光晕 + 顶栏「歌曲 | MV」胶囊 + 纯白圆形主播放按钮）
// ---------------------------------------------------------------------------

func (a *App) mobileNowPlayingTopBg(snap player.Snapshot) ui.Color {
	coverAccent := ui.Hex("#3A2540")
	if snap.Track != nil {
		_, _, coverAccent = a.getCoverFull(snap.Track.CoverURL)
	}
	topBg, _ := backdropGradientColors(coverAccent)
	return topBg
}

func (a *App) renderMobileNowPlaying(c *ui.Context, pal Palette, snap player.Snapshot, vp player.VideoInstance) {
	if snap.VideoMode == player.VideoFullScreen {
		a.renderMobileVideoFullScreen(c, pal, snap, vp)
		return
	}

	var (
		coverBmp    *ui.Bitmap
		blurBmp     *ui.Bitmap
		coverAccent = ui.Hex("#3A2540")
	)
	if snap.Track != nil {
		coverBmp, blurBmp, coverAccent = a.getCoverFull(snap.Track.CoverURL)
	}
	npPal := paletteFor(true)
	npMobPal := mobilePaletteFor(true)
	topBg, footBg := backdropGradientColors(coverAccent)
	textMain := colorWhite
	textSub := ui.RGBA(238, 240, 248, 0.76)
	textMuted := ui.RGBA(224, 230, 244, 0.52)

	safeTop, safeRight, safeBottom, safeLeft := c.SafeArea()
	winW, winH := c.Size()
	if winW <= 0 {
		winW = 360
	}
	if winH <= 0 {
		winH = 780
	}
	padH := float32(22)
	mvOn := snap.VideoMode != player.VideoOff

	sheetOpen := a.hasMobileSheetOpen()
	if !sheetOpen {
		a.mobSheetDrag = vaulDragState{}
	}
	sheetDepthTarget := float32(0)
	if sheetOpen {
		sheetDepthTarget = a.mobSheetDrag.open
		if sheetDepthTarget <= 0 && !a.mobSheetDrag.held {
			sheetDepthTarget = 1
		}
	}

	// 用 Absolute 四向负偏移真正铺满物理屏幕（从顶部状态栏 0px 到底部手势条底边），彻底杜绝底部截断带
	outer := ui.Box(c.Key("mob-np-outer")).Absolute().Top(-safeTop).Left(-safeLeft).Right(-safeRight).Bottom(-safeBottom).Background(ui.Hex("#050508"))
	sheetDepth := outer.AnimateTo("np-vaul-depth", sheetDepthTarget, ui.Animation{Spring: vaulSheetSpring})
	if a.isHeadless {
		sheetDepth = sheetDepthTarget
	}

	outer.Children(func() {
		npRoot := ui.Box(c.Key("mob-np-root")).Fill().Clip().LinearGradient(ui.LinearGradient{
			From:  topBg,
			To:    footBg,
			Angle: 180,
			Oklab: true,
		})

		// 辅助捕获下拉收起手势（作用于顶部栏与封面舞台，不干扰歌词滚动与进度条拖拽）
		dragActive := false
		dragEnded := false
		var endVy float32
		trackNPDrag := func(el ui.Element) {
			if a.queueDrawerOpen || a.commentSheetOpen || a.isHeadless {
				return
			}
			if _, dy, held := el.Dragged(); held {
				dragActive = true
				a.mobNPDrag.held = true
				a.mobNPDrag.pull += dy
			}
			if _, vy, ended := el.DragEnded(); ended {
				dragEnded = true
				endVy = vy
			}
		}

		npRoot.Children(func() {
			// 背景氛围层与前景控件同为 Absolute 兄弟节点，严格保证柔焦封面与暗角在最底层、前景控件纯白高亮
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).PassThrough().Children(func() {
				if blurBmp != nil {
					ui.Image(c, blurBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover).Opacity(0.26).PassThrough()
				}
				ui.Box(c).Absolute().Left(0).Right(0).Bottom(0).Height((winH + safeTop + safeBottom) * 0.56).PassThrough().LinearGradient(ui.LinearGradient{
					From:  footBg.Alpha(0),
					To:    footBg.Alpha(0.78),
					Angle: 180,
				})
			})

			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Padding(safeTop+4, padH+safeRight, safeBottom+18, padH+safeLeft).Gap(14).Children(func() {
				// 顶部可下拉收起区域：极简半透明抓手条 + 对称顶栏
				headerZone := ui.Column(c.Key("mob-np-header-drag")).FillWidth().Gap(6)
				headerZone.Children(func() {
					ui.Box(c).Width(36).Height(4).Radius(2).Background(colorWhite.Alpha(0.26)).AlignSelf(ui.Center)

					ui.Row(c).FillWidth().Height(42).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
						if mobCircleIconBtn(c.Key("mob-np-back"), iconDown, 20, 38, textMain, colorWhite.Alpha(0.10), "收起播放页").Clicked() {
							if snap.VideoMode != player.VideoOff {
								a.setVideoModeWithWindow(player.VideoOff)
							}
							a.nowPlayingOpen = false
							a.mobNPDrag = vaulDragState{}
						}

						// 居中「歌曲 | MV」弹簧滑动毛玻璃胶囊切换器
						if snap.Track != nil {
							mvTarget := float32(0)
							if mvOn {
								mvTarget = 1
							}
							segRow := ui.Row(c.Key("mob-np-mode-seg")).Width(122).Height(34).Padding(3).Radius(17).Background(colorWhite.Alpha(0.12))
							mvAt := segRow.AnimateTo("np-mv-at", mvTarget, segPillSpring)
							segRow.Draw(func(p *ui.Painter, r ui.Rect) {
								segW := (r.W - 6) / 2
								if segW <= 0 {
									return
								}
								p.Fill(ui.Rect{X: r.X + 3 + mvAt*segW, Y: r.Y + 3, W: segW, H: r.H - 6}, colorWhite.Alpha(0.24), 14)
							})
							segRow.Children(func() {
								songBtn := ui.ButtonBase(c.Key("mob-np-mode-song")).Grow(1).Basis(0).FillHeight().Radius(14).
									AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("切回纯音频").Cursor(ui.CursorPointer)
								songBtn.Children(func() {
									fg := textSub
									w := 500
									if !mvOn {
										fg = textMain
										w = 700
									}
									ui.Text(c, "歌曲").FontSize(12.5).FontWeight(w).TextColor(fg).NoWrap()
								})
								if songBtn.Clicked() && mvOn {
									if runtime.GOOS == "android" || runtime.GOOS == "ios" {
										mygo.Haptics.Selection()
									}
									a.setVideoModeWithWindow(player.VideoOff)
								}

								mvBtn := ui.ButtonBase(c.Key("mob-np-mv")).Grow(1).Basis(0).FillHeight().Radius(14).
									AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).Label("切换原视频画面").Cursor(ui.CursorPointer)
								mvBtn.Children(func() {
									fg := textSub
									w := 500
									if mvOn {
										fg = textMain
										w = 700
									}
									ui.Text(c, "MV").FontSize(12.5).FontWeight(w).TextColor(fg).NoWrap()
								})
								if mvBtn.Clicked() {
									if runtime.GOOS == "android" || runtime.GOOS == "ios" {
										mygo.Haptics.Selection()
									}
									if mvOn {
										a.setVideoModeWithWindow(player.VideoOff)
									} else {
										a.mobileNPLyrics = false
										a.setVideoModeWithWindow(player.VideoCover)
									}
								}
							})
						}

						if mobCircleIconBtn(c.Key("mob-np-queue"), iconQueue, 18, 38, textMain, colorWhite.Alpha(0.10), "待播队列").Clicked() {
							a.queueDrawerOpen = !a.queueDrawerOpen
						}
					})
				})
				trackNPDrag(headerZone)

				// 中央视觉舞台：封面 / 16:9 原视频 OR 全屏滚动歌词
				if a.mobileNPLyrics && !mvOn {
					ui.Column(c).Grow(1).Basis(0).MinHeight(0).FillWidth().Gap(10).Children(func() {
						if snap.Track != nil {
							a.dataMu.RLock()
							off := a.lyricOffset
							a.dataMu.RUnlock()
							ui.ScrollHorizontal(c.Key("mob-lrc-tools")).FillWidth().Gap(8).Children(func() {
								if mobActionPill(c.Key("mob-lrc-m"), nil, "-0.5s", colorWhite.Alpha(0.12), textSub, 28).Clicked() {
									a.AdjustLyricOffset(-0.5)
								}
								ui.Box(c).Height(28).Padding(0, 8).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									ui.Text(c, fmt.Sprintf("%+.1fs", off)).FontSize(11.5).FontFeatures("tnum").TextColor(textMuted).NoWrap()
								})
								if mobActionPill(c.Key("mob-lrc-p"), nil, "+0.5s", colorWhite.Alpha(0.12), textSub, 28).Clicked() {
									a.AdjustLyricOffset(0.5)
								}
								if mobActionPill(c.Key("mob-lrc-bili"), nil, "B站字幕", colorWhite.Alpha(0.12), textSub, 28).Clicked() {
									a.SwitchToBilibiliSubtitle()
								}
								if mobActionPill(c.Key("mob-lrc-search"), nil, "手搜歌词", colorWhite.Alpha(0.12), textSub, 28).Clicked() {
									a.OpenLyricSearchModal(*snap.Track)
								}
							})
						}
						a.renderLyricsPanel(c, npPal, snap, textMain, textSub, textMuted)
					})
				} else {
					stageZone := ui.Column(c.Key("mob-np-stage-drag")).Grow(1).Basis(0).MinHeight(0).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(16)
					stageZone.Children(func() {
						availW := max(float32(240), winW-padH*2)
						if mvOn {
							// 宽幅 16:9 原视频舞台（顶栏「歌曲 | MV」已负责切换，角落仅保留深底全屏按钮）
							vidW := max(float32(260), winW-24)
							vidH := vidW * 9 / 16
							ui.Box(c).Width(vidW).Height(vidH).Radius(14).Clip().Background(ui.Hex("#050608")).
								Shadow(0, 16, 40, 0, ui.RGBA(0, 0, 0, 0.56)).Children(func() {
								if vp != nil {
									vp.Render(c.Key("mob-cover-video"))
								}
								if vp == nil || !snap.VideoReady {
									if coverBmp != nil {
										ui.Image(c, coverBmp).Absolute().Top(0).Left(0).Right(0).Bottom(0).Fit(ui.Cover)
									}
									ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.48)).
										AlignItems(ui.Center).Justify(ui.Center).Children(func() {
										ui.Text(c, "正在同步原视频画面…").FontSize(13).TextColor(textMain)
									})
								} else if snap.Buffering {
									ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45)).
										AlignItems(ui.Center).Justify(ui.Center).Children(func() {
										ui.Text(c, "正在缓冲原视频…").FontSize(13).TextColor(textMain)
									})
								}
								ui.Box(c).Absolute().Right(10).Bottom(10).Children(func() {
									fsBtn := mobCircleIconBtn(c.Key("mob-mv-full"), iconFullScreen, 16, 36, textMain, ui.RGBA(18, 18, 24, 0.74), "横屏全屏看原视频").
										Border(0.5, ui.RGBA(255, 255, 255, 0.24))
									if fsBtn.Clicked() {
										a.setVideoModeWithWindow(player.VideoFullScreen)
									}
								})
							})
						} else {
							artSide := min(availW, float32(312))
							if artSide < 200 {
								artSide = 200
							}
							covKey := "mob-np-cover"
							if snap.Track != nil {
								covKey += "-" + snap.Track.Key()
							}
							coverCard := ui.Box(c.Key(covKey)).Size(artSide, artSide).Radius(20).Clip().Background(ui.Hex("#16161E")).
								Shadow(0, 22, 48, 0, ui.RGBA(0, 0, 0, 0.58)).Cursor(ui.CursorPointer)
							coverCard.Children(func() {
								renderFadeCover(c, coverCard, coverBmp, 56, npMobPal.Accent)
							})
							trackNPDrag(coverCard)
							if coverCard.Clicked() {
								a.mobileNPLyrics = true
							}
						}

						// 仅当真正有同步歌词时才渲染简洁的一行实时歌词
						a.renderMobileMiniLyricPreview(c, snap, textMain, textMuted)
					})
					trackNPDrag(stageZone)
				}

				// 曲目信息 + 音质 / 分 P 标签 + 喜欢 / 下载 / 加歌单
				if snap.Track != nil {
					ui.Column(c).FillWidth().Gap(8).Children(func() {
						ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Text(c, snap.Track.DisplayTitle()).FontSize(19.5).FontWeight(800).LetterSpacing(-0.2).TextColor(textMain).MaxLines(2)
								ui.Text(c, snap.Track.Subtitle()).FontSize(13.5).TextColor(textSub).SingleLine()
							})
							liked := a.store.IsFavorite(snap.Track.Key())
							hIcon := iconHeart
							hColor := textSub
							if liked {
								hIcon = iconHeartFill
								hColor = npMobPal.Accent
							}
							if mobCircleIconBtn(c.Key("mob-np-fav"), hIcon, 21, 38, hColor, ui.Color{}, "喜欢").Clicked() {
								_, _ = a.store.ToggleFavorite(*snap.Track)
							}
						})

						// 次级信息条：音质胶囊 + 分 P 入口 + 状态提示 + 下载 / 加歌单
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(6).Children(func() {
								if snap.AudioQuality != "" {
									a.renderAudioQualityButton(c, npPal, snap, true)
								}
								if snap.Track.TotalPages > 1 {
									if mobActionPill(c.Key("mob-np-detail"), nil, fmt.Sprintf("%dP 分集", snap.Track.TotalPages), colorWhite.Alpha(0.12), textSub, 24).Clicked() {
										a.nowPlayingOpen = false
										a.mobNPDrag = vaulDragState{}
										a.OpenVideoDetail(snap.Track.BVID)
									}
								}
								if snap.StatusText != "" {
									ui.Text(c, snap.StatusText).FontSize(11.5).TextColor(npMobPal.Accent).SingleLine()
								}
							})
							ui.Row(c).AlignItems(ui.Center).Gap(2).Children(func() {
								if mobCircleIconBtn(c.Key("mob-np-cmt"), iconComment, 18, 34, textSub, ui.Color{}, "查看评论").Clicked() {
									a.commentSheetOpen = true
									a.commentMobileFloorID = ""
									a.EnsureCommentsLoaded(*snap.Track)
								}
								if pct, busy := a.downloadPct(snap.Track.Key()); busy {
									ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(11).FontWeight(700).FontFeatures("tnum").TextColor(npMobPal.Accent).Padding(0, 6).NoWrap()
								} else if a.cacheMgr != nil && a.cacheMgr.IsPinned(snap.Track.Key()) {
									if mobCircleIconBtn(c.Key("mob-np-dl-ok"), iconCheck, 18, 34, npMobPal.Accent, ui.Color{}, "已离线下载").Clicked() {
										a.showToast("已离线下载，无网也可播放")
									}
								} else {
									if mobCircleIconBtn(c.Key("mob-np-dl"), iconDownload, 18, 34, textSub, ui.Color{}, "离线下载").Clicked() {
										a.DownloadTrack(*snap.Track)
									}
								}
								if mobCircleIconBtn(c.Key("mob-np-addpl"), iconPlus, 18, 34, textSub, ui.Color{}, "添加到歌单").Clicked() {
									tCopy := *snap.Track
									a.addToPlTrack = &tCopy
									a.addToPlModalOpen = true
								}
							})
						})
					})
				}

				// 触屏进度条（常驻清晰白色拖动圆点）
				ui.Column(c).FillWidth().Gap(2).Children(func() {
					mobScrubber(
						c.Key("mob-np-scrub"),
						&a.npScrub,
						snap.Position,
						snap.Duration,
						snap.Speed,
						snap.Playing,
						colorWhite.Alpha(0.20),
						colorWhite.Alpha(0.95),
						26,
						func(target time.Duration) {
							if snap.Track != nil {
								a.player.Seek(target)
							}
						},
					).FillWidth()
					ui.Row(c).FillWidth().Padding(0, 6).Justify(ui.SpaceBetween).Children(func() {
						ui.Text(c, formatDuration(snap.Position)).FontSize(11.5).FontFeatures("tnum").TextColor(textMuted).NoWrap()
						ui.Text(c, formatDuration(snap.Duration)).FontSize(11.5).FontFeatures("tnum").TextColor(textMuted).NoWrap()
					})
				})

				// 旗舰主播控栏：中央 64×64 纯白圆形播放主按钮作为强视觉锚点
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(4, 4, 0, 4).Children(func() {
					loopIcon := iconRepeat
					loopColor := textSub
					if snap.LoopMode == player.LoopOne {
						loopIcon = iconRepeat1
						loopColor = npMobPal.Accent
					} else if snap.LoopMode == player.LoopShuffle {
						loopIcon = iconShuffle
						loopColor = npMobPal.Accent
					}
					if mobCircleIconBtn(c.Key("mob-np-mode"), loopIcon, 20, 40, loopColor, ui.Color{}, snap.LoopMode.Label()).Clicked() {
						a.player.CycleLoopMode()
					}
					if mobCircleIconBtn(c.Key("mob-np-prev"), iconPrev, 26, 46, textMain, ui.Color{}, "上一首").Clicked() {
						a.player.Previous()
					}
					if mobHeroPlayButton(c.Key("mob-np-play"), snap.Playing).Clicked() {
						a.player.TogglePlayPause()
					}
					if mobCircleIconBtn(c.Key("mob-np-next"), iconNext, 26, 46, textMain, ui.Color{}, "下一首").Clicked() {
						a.player.Next()
					}
					lrcColor := textSub
					if a.mobileNPLyrics {
						lrcColor = npMobPal.Accent
					}
					if mobCircleIconBtn(c.Key("mob-np-lrc-btn"), iconLyrics, 20, 40, lrcColor, ui.Color{}, "切换歌词").Clicked() {
						if snap.VideoMode != player.VideoOff {
							a.setVideoModeWithWindow(player.VideoOff)
						}
						a.mobileNPLyrics = !a.mobileNPLyrics
					}
				})
			})
		})

		// 结算全屏播放页下拉收起位移、圆角与速度弹簧回弹（零帧延迟直接作用到 npRoot）
		var npShift float32
		switch {
		case dragActive:
			targetY := rubberband(a.mobNPDrag.pull, 0, winH, 160)
			npShift = npRoot.Jump("np-drag-y", targetY)
		case dragEnded:
			a.mobNPDrag.held = false
			if a.mobNPDrag.pull > 110 || (a.mobNPDrag.pull > 24 && endVy > 620) {
				if runtime.GOOS == "android" || runtime.GOOS == "ios" {
					mygo.Haptics.Selection()
				}
				if snap.VideoMode != player.VideoOff {
					a.setVideoModeWithWindow(player.VideoOff)
				}
				a.nowPlayingOpen = false
				a.mobNPDrag = vaulDragState{}
			} else {
				a.mobNPDrag.pull = 0
				sp := vaulSheetSpring
				sp.Velocity = endVy
				npShift = npRoot.AnimateTo("np-drag-y", 0, ui.Animation{Spring: sp})
			}
		default:
			if a.mobNPDrag.held {
				a.mobNPDrag.held = false
				a.mobNPDrag.pull = 0
			}
			npShift = npRoot.AnimateTo("np-drag-y", 0, ui.Animation{Spring: vaulSheetSpring})
		}

		if sheetDepth > 0.005 {
			sc := 1 - 0.045*sheetDepth
			npRoot.Scale(sc, sc).Translate(0, 6*sheetDepth+npShift).Radius(max(18*sheetDepth, min(float32(28), max(float32(0), npShift)*0.18)))
		} else if abs32(npShift) > 0.5 {
			npRoot.Translate(0, npShift).Radius(min(float32(28), max(float32(0), npShift)*0.18))
		}
	})

	if a.queueDrawerOpen {
		a.renderMobileQueueSheet(c, npMobPal, snap)
	}
}

func (a *App) renderMobileMiniLyricPreview(c *ui.Context, snap player.Snapshot, textMain, textMuted ui.Color) {
	a.dataMu.RLock()
	doc := a.lyricDoc
	offset := a.lyricOffset
	a.dataMu.RUnlock()

	if doc == nil || len(doc.Lines) == 0 {
		return
	}
	line := doc.Lines[0].Text
	trans := ""
	if idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset); idx >= 0 {
		line = doc.Lines[idx].Text
		trans = doc.Lines[idx].Trans
	}
	if strings.TrimSpace(line) == "" {
		return
	}

	preview := ui.Column(c.Key("mob-np-lrc-preview")).FillWidth().Padding(4, 10).Radius(10).
		AlignItems(ui.Center).Gap(2).Cursor(ui.CursorPointer)
	preview.Children(func() {
		ui.Text(c, line).FontSize(13.5).FontWeight(600).TextColor(textMain.Alpha(0.86)).TextAlign(ui.Center).SingleLine()
		if trans != "" {
			ui.Text(c, trans).FontSize(11.5).TextColor(textMuted).TextAlign(ui.Center).SingleLine()
		}
	})
	if preview.Clicked() && snap.VideoMode == player.VideoOff {
		a.mobileNPLyrics = true
	}
}

func (a *App) renderMobileVideoFullScreen(c *ui.Context, pal Palette, snap player.Snapshot, vp player.VideoInstance) {
	textMain := colorWhite
	textSub := ui.RGBA(235, 238, 245, 0.80)

	controlsVisible := !snap.Playing || time.Since(a.mvLastPointerMove) < 3500*time.Millisecond
	if snap.Playing && controlsVisible {
		c.After(300 * time.Millisecond)
	}

	safeTop, safeRight, safeBottom, safeLeft := c.SafeArea()
	padL := max(float32(18), safeLeft+12)
	padR := max(float32(18), safeRight+12)
	padT := max(float32(12), safeTop+8)
	padB := max(float32(14), safeBottom+8)

	toggleControls := func() {
		if controlsVisible && snap.Playing {
			a.mvLastPointerMove = time.Time{}
		} else {
			a.mvLastPointerMove = time.Now()
		}
	}

	// 四向负偏移铺满物理屏（覆盖 iPhone 横屏灵动岛与底部手势条），播控栏通过 safeArea 内缩避让。
	stage := ui.Box(c.Key("mob-video-stage")).Absolute().Top(-safeTop).Left(-safeLeft).Right(-safeRight).Bottom(-safeBottom).Background(ui.Hex("#050608"))
	if stage.Clicked() {
		toggleControls()
	}

	stage.Children(func() {
		if vp != nil {
			vp.Render(c.Key("stage-video"))
		}

		// 透明点击承接层位于 NativeView 之上、播控栏之下，确保 iOS AVPlayerLayer 区域点击也能稳定切换播控显示。
		tapLayer := ui.Box(c.Key("mob-video-tap")).Absolute().Top(0).Left(0).Right(0).Bottom(0)
		if tapLayer.Clicked() {
			toggleControls()
		}

		if vp == nil || !snap.VideoReady {
			ui.Column(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.Hex("#050608")).
				AlignItems(ui.Center).Justify(ui.Center).PassThrough().Children(func() {
				ui.Text(c, "正在加载原视频画面…").FontSize(14).TextColor(textMain)
			})
		}

		if a.mvLyricsVisible {
			a.dataMu.RLock()
			doc := a.lyricDoc
			offset := a.lyricOffset
			a.dataMu.RUnlock()
			if doc != nil && len(doc.Lines) > 0 {
				if idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset); idx >= 0 {
					ln := doc.Lines[idx]
					lrcL := max(float32(24), padL)
					lrcR := max(float32(24), padR)
					lrcBot := padB + 6
					if controlsVisible {
						lrcBot = 92 + padB
					}
					ui.Row(c).Absolute().Left(lrcL).Right(lrcR).Bottom(lrcBot).Justify(ui.Center).PassThrough().Children(func() {
						ui.Column(c).Padding(6, 16).Radius(12).Background(ui.RGBA(0, 0, 0, 0.56)).AlignItems(ui.Center).Gap(2).Children(func() {
							ui.Text(c, ln.Text).FontSize(17).FontWeight(700).TextColor(textMain).TextAlign(ui.Center)
							if ln.Trans != "" {
								ui.Text(c, ln.Trans).FontSize(12.5).TextColor(textSub).TextAlign(ui.Center)
							}
						})
					})
				}
			}
		}

		if controlsVisible {
			ui.Row(c).Absolute().Top(0).Left(0).Right(0).Padding(padT, padR, 12, padL).
				Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(10).LinearGradient(ui.LinearGradient{
				From:  ui.RGBA(0, 0, 0, 0.78),
				To:    ui.RGBA(0, 0, 0, 0),
				Angle: 180,
			}).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
					if mobCircleIconBtn(c.Key("mob-fs-exit"), iconExitFull, 19, 36, textMain, colorWhite.Alpha(0.14), "退出全屏").Clicked() {
						a.setVideoModeWithWindow(player.VideoCover)
					}
					if snap.Track != nil {
						ui.Text(c, snap.Track.DisplayTitle()).FontSize(14.5).FontWeight(700).TextColor(textMain).SingleLine().Grow(1)
					}
				})
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					lrcBg := colorWhite.Alpha(0.16)
					lrcFg := textMain
					if a.mvLyricsVisible {
						lrcBg = colorWhite
						lrcFg = colorInk
					}
					if mobActionPill(c.Key("mob-fs-lrc"), nil, "歌词", lrcBg, lrcFg, 28).Clicked() {
						a.SetMVLyricsVisible(!a.mvLyricsVisible)
					}
					if mobActionPill(c.Key("mob-fs-audio"), nil, "纯音频", colorWhite.Alpha(0.16), textMain, 28).Clicked() {
						a.setVideoModeWithWindow(player.VideoOff)
					}
				})
			})

			ui.Column(c).Absolute().Left(0).Right(0).Bottom(0).Padding(14, padR, padB, padL).Gap(6).LinearGradient(ui.LinearGradient{
				From:  ui.RGBA(0, 0, 0, 0),
				To:    ui.RGBA(0, 0, 0, 0.84),
				Angle: 180,
			}).Children(func() {
				mobScrubber(
					c.Key("mob-fs-scrub"),
					&a.npScrub,
					snap.Position,
					snap.Duration,
					snap.Speed,
					snap.Playing,
					colorWhite.Alpha(0.24),
					colorWhite.Alpha(0.95),
					24,
					func(target time.Duration) {
						if snap.Track != nil {
							a.player.Seek(target)
						}
					},
				).FillWidth()
				ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
					ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
						if mobCircleIconBtn(c.Key("mob-fs-prev"), iconPrev, 20, 38, textMain, ui.Color{}, "上一首").Clicked() {
							a.player.Previous()
						}
						if playButton(c.Key("mob-fs-play"), snap.Playing, 24, textMain).Clicked() {
							a.player.TogglePlayPause()
						}
						if mobCircleIconBtn(c.Key("mob-fs-next"), iconNext, 20, 38, textMain, ui.Color{}, "下一首").Clicked() {
							a.player.Next()
						}
					})
					ui.Text(c, fmt.Sprintf("%s / %s", formatDuration(snap.Position), formatDuration(snap.Duration))).
						FontSize(12).FontFeatures("tnum").TextColor(textSub).NoWrap()
				})
			})
		}
	})
}

// ---------------------------------------------------------------------------
// Vaul 风格原生跟手拖拽底部抽屉（弹簧滑入 + 越界橡皮筋 + 速度甩动关闭 + 背景微缩景深）
// ---------------------------------------------------------------------------

func (a *App) renderMobileBottomSheet(c *ui.Context, key, title, closeLabel string, maxHeightFrac float32, mp mobilePalette, onClose func(), body func()) {
	_, _, safeBottom, _ := c.SafeArea()
	_, winH := c.Size()
	if winH <= 0 {
		winH = 844
	}
	sheetMaxH := winH * maxHeightFrac

	// 渲染在全屏 Overlay 层中，确保半透明遮罩通顶盖满状态栏与底部导航条
	ui.Overlay(c, func() {
		backdrop := ui.Box(c.Key(key+"-bg")).Absolute().Top(0).Left(0).Right(0).Bottom(0)
		var sheet ui.Element
		var headerGrab ui.Element

		backdrop.Children(func() {
			ui.Column(c).Fill().Justify(ui.End).Children(func() {
				sheet = ui.Column(c.Key(key+"-panel")).FillWidth().MaxHeight(sheetMaxH).
					Padding(10, 18, max(float32(34), safeBottom+22), 18).
					Radius(24, 24, 0, 0).Background(mp.SheetBg).
					Shadow(0, -8, 30, 0, ui.RGBA(0, 0, 0, 0.30)).Gap(14)
				sheet.Clicked() // 拦截面板内点击，避免误触背板关闭
				sheet.Children(func() {
					// 顶部抓手与标题区：无论抽屉内容是否可滚动，按住此处上下拖拽都可 1:1 跟手拉动
					headerGrab = ui.Column(c.Key(key+"-grab")).FillWidth().Gap(10)
					headerGrab.Children(func() {
						ui.Box(c).Width(36).Height(4).Radius(2).Background(mp.TextMuted.Alpha(0.38)).AlignSelf(ui.Center)
						ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
							ui.Text(c, title).FontSize(17).FontWeight(700).TextColor(mp.Text)
							if mobCircleIconBtn(c.Key(key+"-close"), iconClose, 16, 32, mp.TextSub, mp.SurfaceRaised, closeLabel).Clicked() {
								a.mobSheetDrag = vaulDragState{}
								onClose()
							}
						})
					})

					body()
				})
			})
		})

		// 首帧入场滑升弹簧（无头测试立即落位，真机丝滑弹升）
		var shift float32
		scrimFrac := float32(1)
		if !a.isHeadless {
			entered := ui.Local(sheet, "vaul-entered", func() bool { return false })
			if !*entered {
				*entered = true
				shift = sheet.Jump("vaul-y", sheetMaxH)
				scrimFrac = backdrop.Jump("vaul-scrim", 0)
				c.Invalidate()
			} else {
				_, dy1, held1 := headerGrab.Dragged()
				_, dy2, held2 := sheet.Dragged()
				_, vy1, ended1 := headerGrab.DragEnded()
				_, vy2, ended2 := sheet.DragEnded()

				held := held1 || held2
				ended := ended1 || ended2
				dy := dy1
				if held2 && !held1 {
					dy = dy2
				}
				vy := vy1
				if ended2 && !ended1 {
					vy = vy2
				}

				switch {
				case held:
					a.mobSheetDrag.held = true
					a.mobSheetDrag.pull += dy
					targetY := rubberband(a.mobSheetDrag.pull, 0, sheetMaxH, 140)
					shift = sheet.Jump("vaul-y", targetY)
				case ended:
					a.mobSheetDrag.held = false
					if a.mobSheetDrag.pull > 96 || (a.mobSheetDrag.pull > 24 && vy > 520) {
						if runtime.GOOS == "android" || runtime.GOOS == "ios" {
							mygo.Haptics.Selection()
						}
						a.mobSheetDrag = vaulDragState{}
						onClose()
						return
					}
					a.mobSheetDrag.pull = 0
					sp := vaulSheetSpring
					sp.Velocity = vy
					shift = sheet.AnimateTo("vaul-y", 0, ui.Animation{Spring: sp})
				default:
					if a.mobSheetDrag.held {
						a.mobSheetDrag.held = false
						a.mobSheetDrag.pull = 0
					}
					shift = sheet.AnimateTo("vaul-y", 0, ui.Animation{Spring: vaulSheetSpring})
				}
				scrimFrac = backdrop.AnimateTo("vaul-scrim", 1, ui.Animation{Spring: vaulSheetSpring})
			}
		}

		// 拖拽越靠近底部，背景遮罩越清透、底层页面微缩景深也随之线性回弹
		dragOpen := float32(1)
		if shift > 0 {
			dragOpen = max(float32(0), 1-shift/max(float32(220), sheetMaxH))
		}
		a.mobSheetDrag.open = dragOpen * scrimFrac

		overlayAlpha := float32(mp.Overlay.A) / 255 * a.mobSheetDrag.open
		backdrop.Background(mp.Overlay.Alpha(overlayAlpha))
		if abs32(shift) > 0.25 {
			sheet.Translate(0, shift)
		}

		if backdrop.Clicked() {
			a.mobSheetDrag = vaulDragState{}
			onClose()
		}
	})
}

func (a *App) renderMobileQueueSheet(c *ui.Context, mp mobilePalette, snap player.Snapshot) {
	_, winH := c.Size()
	if winH <= 0 {
		winH = 844
	}
	listH := min(float32(430), max(float32(240), winH*0.50))

	a.renderMobileBottomSheet(
		c,
		"mob-q",
		fmt.Sprintf("待播队列 (%d)", len(snap.Queue)),
		"关闭队列",
		0.72,
		mp,
		func() { a.queueDrawerOpen = false },
		func() {
			if len(snap.Queue) == 0 {
				mobEmptyState(c, iconQueue, "队列还是空的", "点选任意歌曲即可开始播放", "", "", nil, mp)
				return
			}
			// 显式高度避免在自适应底部抽屉内塌缩为 0
			ui.Scroll(c.Key("mob-q-scroll")).Height(listH).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(4).Children(func() {
					for i, tr := range snap.Queue {
						active := i == snap.QueueIndex
						bg := ui.Color{}
						titleColor := mp.Text
						if active {
							bg = mp.AccentSoft
							titleColor = mp.Accent
						}
						bmp, _ := a.getCover(tr.CoverURL)
						row := ui.Row(c.Key(fmt.Sprintf("mob-q-%d-%s", i, tr.Key()))).FillWidth().Padding(8, 8).Radius(12).
							Background(bg).AlignItems(ui.Center).Gap(10).Cursor(ui.CursorPointer)
						row.Children(func() {
							qCov := ui.Box(c.Key(fmt.Sprintf("mob-q-cov-%d-%s", i, tr.Key()))).Width(44).Height(34).Radius(7).Clip().Background(mp.SurfaceRaised)
							qCov.Children(func() {
								renderFadeCover(c, qCov, bmp, 14, mp.TextMuted)
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Text(c, tr.DisplayTitle()).FontSize(13.5).FontWeight(600).TextColor(titleColor).SingleLine()
								ui.Text(c, tr.Subtitle()).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
							})
							if mobCircleIconBtn(c.Key(fmt.Sprintf("mob-q-rm-%d", i)), iconClose, 14, 30, mp.TextMuted, ui.Color{}, "移除").Clicked() {
								a.player.RemoveFromQueue(i)
							}
						})
						if row.Clicked() {
							a.player.PlayAt(i)
						}
					}
				})
			})
		},
	)
}

func (a *App) renderMobileLoginSheet(c *ui.Context) {
	mp := mobilePaletteFor(a.darkMode)
	a.dataMu.RLock()
	qr := a.loginQRBmp
	qrURL := a.loginQRURL
	qrStatus := a.loginStatus
	cookieStatus := a.cookieStatus
	cookieBusy := a.cookieBusy
	a.dataMu.RUnlock()

	a.renderMobileBottomSheet(
		c,
		"mob-login",
		"登录 B 站账号",
		"关闭登录",
		0.78,
		mp,
		func() { a.CloseLoginModal() },
		func() {
			ui.Text(c, "登录后可同步个人收藏夹、订阅合集、稍后再看并解锁高音质").FontSize(12.5).TextColor(mp.TextSub)

			mobSegmentedControl(c, "mob-login-tab", []string{"扫码登录", "粘贴 Cookie"}, a.loginTab, mp, func(idx int) {
				a.loginTab = idx
			})

			if a.loginTab == 0 {
				ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(14).Padding(6, 0).Children(func() {
					ui.Box(c).Size(196, 196).Radius(16).Background(colorWhite).Padding(12).
						Shadow(0, 6, 20, 0, ui.RGBA(0, 0, 0, 0.14)).Children(func() {
						if qr != nil {
							ui.Image(c, qr).Fill().Fit(ui.Contain)
						} else {
							ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
								ui.Text(c, "正在加载二维码…").FontSize(13).TextColor(ui.Hex("#444444"))
							})
						}
					})

					if qrStatus != "" {
						ui.Text(c, qrStatus).FontSize(12.5).TextColor(mp.TextSub).TextAlign(ui.Center)
					}

					ui.Row(c).FillWidth().Gap(10).Children(func() {
						if qrURL != "" && !a.isHeadless {
							b := mobActionPill(c.Key("mob-qr-copy"), nil, "复制扫码链接", mp.SurfaceRaised, mp.Text, 40).Grow(1)
							if b.Clicked() {
								mygo.Clipboard.WriteText(qrURL)
								a.showToast("已复制登录链接，可发给另一台设备打开")
							}
						}
						r := mobActionPill(c.Key("mob-qr-refresh"), iconRefresh, "刷新二维码", mp.SurfaceRaised, mp.Text, 40).Grow(1)
						if r.Clicked() {
							a.OpenLoginModal()
						}
					})
				})
			} else {
				ui.Column(c).FillWidth().Gap(12).Padding(4, 0).Children(func() {
					ui.Text(c, "在手机浏览器登录 bilibili.com 后，复制 SESSDATA 或完整 Cookie 粘贴到下方：").
						FontSize(12.5).TextColor(mp.TextSub)

					ui.Row(c).FillWidth().Height(48).Padding(0, 14).Radius(12).Background(mp.SurfaceRaised).AlignItems(ui.Center).Children(func() {
						inp := ui.TextInputBase(c.Key("mob-cookie-input"), &a.cookieInput).
							Placeholder("粘贴 SESSDATA 或完整 Cookie").FontSize(13.5).TextColor(mp.Text).
							Grow(1).MinWidth(0).FocusRing(false)
						if inp.Submitted() && !cookieBusy {
							a.LoginWithCookie(a.cookieInput)
						}
					})

					if cookieStatus != "" {
						ui.Text(c, cookieStatus).FontSize(12.5).TextColor(mp.Accent).TextAlign(ui.Center)
					}

					lbl := "验证并登录"
					if cookieBusy {
						lbl = "校验中…"
					}
					if mobActionPill(c.Key("mob-cookie-submit"), nil, lbl, mp.Accent, colorWhite, 44).FillWidth().Disabled(cookieBusy).Clicked() {
						a.LoginWithCookie(a.cookieInput)
					}
				})
			}
		},
	)
}

func (a *App) renderMobileAddToPlaylistSheet(c *ui.Context, track bilibili.Track) {
	mp := mobilePaletteFor(a.darkMode)
	pls := a.store.Playlists()
	a.renderMobileBottomSheet(
		c,
		"mob-addpl",
		"添加到歌单",
		"关闭",
		0.56,
		mp,
		func() { a.addToPlModalOpen = false },
		func() {
			ui.Text(c, track.DisplayTitle()).FontSize(13).TextColor(mp.TextSub).SingleLine()
			if len(pls) == 0 {
				mobEmptyState(c, iconPlaylist, "还没有自建歌单", "先新建一个歌单再添加歌曲吧", "新建歌单", "mob-addpl-new", func() {
					a.addToPlModalOpen = false
					a.mobileNewPlSheetOpen = true
				}, mp)
				return
			}
			_, winH := c.Size()
			if winH <= 0 {
				winH = 844
			}
			ui.Scroll(c.Key("mob-addpl-scroll")).Height(min(float32(300), winH*0.36)).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for _, pl := range pls {
						btn := ui.Row(c.Key("mob-pick-pl-"+pl.ID)).FillWidth().Padding(12, 14).Radius(12).
							Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Cursor(ui.CursorPointer)
						btn.Children(func() {
							ui.Text(c, pl.Name).FontSize(14).FontWeight(600).TextColor(mp.Text).SingleLine().Grow(1)
							ui.Text(c, fmt.Sprintf("%d 首", len(pl.Tracks))).FontSize(12).TextColor(mp.TextSub).NoWrap()
						})
						if btn.Clicked() {
							_ = a.store.AddTrackToPlaylist(pl.ID, track)
							a.addToPlModalOpen = false
							a.showToast("已添加到歌单：" + pl.Name)
						}
					}
				})
			})
		},
	)
}

func (a *App) renderMobileNewPlaylistSheet(c *ui.Context) {
	mp := mobilePaletteFor(a.darkMode)
	a.renderMobileBottomSheet(
		c,
		"mob-newpl",
		"新建本地歌单",
		"关闭",
		0.42,
		mp,
		func() { a.mobileNewPlSheetOpen = false },
		func() {
			ui.Row(c).FillWidth().Height(46).Padding(0, 14).Radius(12).Background(mp.SurfaceRaised).AlignItems(ui.Center).Children(func() {
				inp := ui.TextInputBase(c.Key("mob-new-pl-inp"), &a.newPlaylistName).
					Placeholder("输入歌单名称…").FontSize(14).TextColor(mp.Text).
					Grow(1).MinWidth(0).FocusRing(false)
				if inp.Submitted() && strings.TrimSpace(a.newPlaylistName) != "" {
					a.createPlaylistFromInput()
					a.mobileNewPlSheetOpen = false
				}
			})
			if mobActionPill(c.Key("mob-new-pl-ok"), nil, "创建歌单", mp.Accent, colorWhite, 44).FillWidth().Clicked() {
				if strings.TrimSpace(a.newPlaylistName) != "" {
					a.createPlaylistFromInput()
					a.mobileNewPlSheetOpen = false
				}
			}
		},
	)
}

// renderMobileRenamePlaylistSheet 移动端歌单重命名底部抽屉：预填原名，回车或主色按钮保存，支持拖拽与遮罩关闭。
func (a *App) renderMobileRenamePlaylistSheet(c *ui.Context, pl library.Playlist) {
	mp := mobilePaletteFor(a.darkMode)
	a.renderMobileBottomSheet(
		c,
		"mob-renamepl",
		"重命名歌单",
		"关闭",
		0.42,
		mp,
		func() { a.closeRenamePlaylist() },
		func() {
			form := ui.Column(c.Key("mob-renamepl-form")).FillWidth().Gap(14)
			// 输入框聚焦时窗口级快捷键会让位给文本输入，这里在表单上单独接住 Esc / 返回键关闭
			if form.Shortcut(0, ui.KeyEscape) || form.Shortcut(0, ui.KeyBack) {
				a.closeRenamePlaylist()
			}
			form.Children(func() {
				ui.Text(c, fmt.Sprintf("当前名称：%s · 共 %d 首", pl.Name, len(pl.Tracks))).FontSize(13).TextColor(mp.TextSub).SingleLine()
				ui.Row(c).FillWidth().Height(46).Padding(0, 14).Radius(12).Background(mp.SurfaceRaised).AlignItems(ui.Center).Children(func() {
					inp := ui.TextInputBase(c.Key("mob-renamepl-inp"), &a.renamePlInput).
						Placeholder("输入新的歌单名称…").Label("新的歌单名称").FontSize(14).TextColor(mp.Text).
						Grow(1).MinWidth(0).FocusRing(false).Bind(&a.renamePlFocus)
					if a.renamePlFocusPending {
						a.renamePlFocusPending = false
						a.renamePlFocus.SelectAll(c)
					}
					if inp.Submitted() {
						a.submitRenamePlaylist()
					}
				})
				if mobActionPill(c.Key("mob-renamepl-ok"), nil, "保存名称", mp.Accent, colorWhite, 44).FillWidth().Clicked() {
					a.submitRenamePlaylist()
				}
			})
		},
	)
}

func (a *App) renderMobileLyricSearchSheet(c *ui.Context) {
	mp := mobilePaletteFor(a.darkMode || a.nowPlayingOpen)
	a.dataMu.RLock()
	searching := a.lyricSearching
	cands := append([]lyrics.Candidate(nil), a.lyricCandidates...)
	a.dataMu.RUnlock()

	_, winH := c.Size()
	if winH <= 0 {
		winH = 844
	}
	// 无论软键盘弹起还是收起，都给候选结果列表分配明确的可见高度，彻底杜绝塌缩为 0px
	listH := min(float32(360), max(float32(150), winH*0.46))

	sheetTitle := "搜索并更换歌词"
	if a.lyricModalNetEaseOnly {
		sheetTitle = "搜索并绑定网易云歌曲"
	}
	a.renderMobileBottomSheet(
		c,
		"mob-lrc",
		sheetTitle,
		"关闭搜词",
		0.86,
		mp,
		func() {
			a.lyricModalOpen = false
			a.lyricModalNetEaseOnly = false
		},
		func() {
			ui.Row(c).FillWidth().Height(42).Padding(0, 6, 0, 14).Radius(21).
				Background(mp.SurfaceRaised).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Icon(c, iconSearch).Size(15, 15).TextColor(mp.TextMuted)
				inp := ui.TextInputBase(c.Key("mob-lrc-input"), &a.lyricSearchInput).
					Placeholder("输入歌名或歌手名…").FontSize(14).TextColor(mp.Text).
					Grow(1).MinWidth(0).FocusRing(false)
				if inp.Submitted() {
					a.SearchLyricCandidates(a.lyricSearchInput)
				}
				if a.lyricSearchInput != "" {
					if mobCircleIconBtn(c.Key("mob-lrc-clr"), iconClose, 12, 26, mp.Text, mp.TextMuted.Alpha(0.24), "清空").Clicked() {
						a.lyricSearchInput = ""
					}
				}
				if mobActionPill(c.Key("mob-lrc-go"), nil, "搜索", mp.Accent, colorWhite, 30).Clicked() {
					a.SearchLyricCandidates(a.lyricSearchInput)
				}
			})

			if searching {
				ui.Column(c).FillWidth().Height(listH).AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "正在检索网易云音乐与 LRCLIB…").FontSize(13).TextColor(mp.TextSub)
				})
				return
			}
			if len(cands) == 0 {
				ui.Column(c).FillWidth().Height(min(listH, 160)).AlignItems(ui.Center).Justify(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "未找到相关歌词").FontSize(14).FontWeight(600).TextColor(mp.Text)
					ui.Text(c, "试试输入更简短的歌名或「歌名 歌手」后点搜索").FontSize(12).TextColor(mp.TextSub).TextAlign(ui.Center)
				})
				return
			}

			ui.Scroll(c.Key("mob-lrc-cand-scroll")).Height(listH).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					for i, cand := range cands {
						row := ui.Row(c.Key(fmt.Sprintf("mob-lrc-cand-%d", i))).FillWidth().Padding(10, 12).Radius(12).
							Background(mp.SurfaceRaised).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).
							Cursor(ui.CursorPointer).Role(ui.RoleButton).Label(cand.Title + " " + cand.Artist)
						row.Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
								ui.Text(c, cand.Title).FontSize(14).FontWeight(600).TextColor(mp.Text).SingleLine()
								sub := fmt.Sprintf("%s · %s", cand.Artist, cand.Source)
								if cand.Source == "LRCLIB" && strings.TrimSpace(cand.Synced) != "" {
									sub += " · 同步"
								}
								ui.Text(c, sub).FontSize(11.5).TextColor(mp.TextSub).SingleLine()
							})
							if cand.Duration > 0 {
								ui.Text(c, formatSeconds(cand.Duration)).FontSize(12).FontFeatures("tnum").TextColor(mp.TextMuted).NoWrap()
							}
						})
						if row.Clicked() {
							a.ApplyLyricCandidate(cand)
						}
					}
				})
			})
		},
	)
}
