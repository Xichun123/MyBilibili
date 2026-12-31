package app

import (
	"math"
	"runtime"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/lyrics"
)

const (
	deskWidth  = 860
	deskHeight = 148
	deskTopPad = 8
	deskBarH   = 32
)

var deskSupported = runtime.GOOS == "darwin" || runtime.GOOS == "windows" || runtime.GOOS == "linux"

// deskLyrics 复刻 MySpotify 的桌面悬浮歌词独立窗口：
// 置顶透明无边框 Panel 窗，不抢焦点；未锁定时悬停显示播控与拖动栏；
// 锁定后通过原生 Window.SetInputRegion 仅保留顶部中央解锁热区，其余区域跨平台（macOS/Windows/Linux）原生穿透。
type deskLyrics struct {
	a           *App
	win         *mygo.Window
	shown       bool
	hover       *ui.Signal[bool]
	unlockHover *ui.Signal[bool]
}

func newDeskLyrics(a *App) *deskLyrics {
	d := &deskLyrics{
		a:           a,
		hover:       ui.NewSignal(false),
		unlockHover: ui.NewSignal(false),
	}
	if a.isHeadless || !deskSupported {
		return d
	}
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	initH := deskWindowHeight(a.deskCfg.Peek().FontSize)
	d.win = mygo.NewWindow(mygo.WindowOptions{
		Title:         "桌面歌词",
		Panel:         true,
		Hidden:        true,
		Frameless:     true,
		Transparent:   true,
		DisableShadow: true,
		DisableResize: true,
		StateKey:      "desk-lyrics",
		X:             wa.X + (wa.Width-deskWidth)/2,
		Y:             wa.Y + wa.Height - initH - 28,
		Width:         deskWidth,
		Height:        initH,
		Content:       ui.View(d.view),
	})
	d.win.OnClose(d.handleClose)
	d.setEnabled(a.deskCfg.Peek().Enabled)
	return d
}

func (d *deskLyrics) handleClose(e *mygo.CloseEvent) {
	if e == nil || e.Quitting {
		return
	}
	e.PreventDefault()
	d.a.SetDeskEnabled(false)
}

func (d *deskLyrics) Close() {
	if d == nil {
		return
	}
	if d.win != nil {
		d.win.Destroy()
		d.win = nil
	}
}

func (d *deskLyrics) setEnabled(on bool) {
	if d == nil {
		return
	}
	if d.win == nil {
		d.shown = on
		return
	}
	if on == d.shown {
		return
	}
	d.shown = on
	d.hover.Set(false)
	d.unlockHover.Set(false)
	if on {
		d.syncWindowHeight(d.a.deskCfg.Peek().FontSize)
		d.win.ShowInactive()
		d.syncInputRegion()
	} else {
		d.win.SetInputRegion(nil)
		d.win.Hide()
	}
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// deskWindowHeight 根据桌面歌词字号动态计算窗口高度（44pt 预留 >= 180px 余量），
// 避免大字号下双行歌词胶囊在固定高度窗口内纵向裁切。
func deskWindowHeight(fontSize float32) int {
	if fontSize < 18 {
		fontSize = 28
	}
	subSize := max(float32(13), fontSize*0.56)
	// 顶栏与内边距 58px + 胶囊内边距/行距/呼吸余量 26px + 主副双行 1.5x 字高
	h := int(math.Ceil(float64(deskTopPad+12+deskBarH+6+26) + float64(fontSize)*1.5 + float64(subSize)*1.5))
	if h < deskHeight {
		return deskHeight
	}
	return h
}

func (d *deskLyrics) syncWindowHeight(fontSize float32) {
	if d == nil || d.win == nil {
		return
	}
	wantH := deskWindowHeight(fontSize)
	b := d.win.Bounds()
	if b.Height == wantH {
		return
	}
	// 保持底边对齐，避免调大字号时歌词窗向下溢出屏幕工作区。
	newY := b.Y + (b.Height - wantH)
	wa := mygo.Screen.PrimaryDisplay().WorkArea
	if newY < wa.Y {
		newY = wa.Y
	}
	w := b.Width
	if w <= 0 {
		w = deskWidth
	}
	d.win.SetBounds(mygo.Rectangle{X: b.X, Y: newY, Width: w, Height: wantH})
	d.applyInputRegion(w)
}

// clampDeskLyricColor 将桌面歌词主色转换至 Oklch 并钳位亮度 L >= 0.84，
// 保证暗蓝/深红/暗黑专辑封面在白色桌面壁纸上的高不透明暗底胶囊内依然清晰可读。
func clampDeskLyricColor(c s.Color) s.Color {
	dec := func(v uint8) float64 {
		f := float64(v) / 255.0
		if f <= 0.04045 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	r, g, b := dec(c.R), dec(c.G), dec(c.B)
	l := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*b)
	m := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*b)
	sv := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*b)

	L := 0.2104542553*l + 0.7936177850*m - 0.0040720468*sv
	a := 1.9779984951*l - 2.4285922050*m + 0.4505937099*sv
	bv := 0.0259040371*l + 0.7827717662*m - 0.8086757660*sv
	C := math.Hypot(a, bv)
	H := math.Atan2(bv, a) * 180 / math.Pi
	if H < 0 {
		H += 360
	}
	if L < 0.84 {
		L = 0.84
	}
	return s.Oklch(float32(L), float32(C), float32(H))
}

// deskUnlockRect 返回锁定穿透状态下顶部中央解锁热区（含四周 8px 退出缓冲环，确保离开解锁槽时在各平台稳定触发 OnHover(false)）。
func deskUnlockRect(winW int) mygo.Rectangle {
	if winW <= 0 {
		winW = deskWidth
	}
	const (
		slotW = 68
		slotH = deskTopPad + deskBarH + 8
	)
	return mygo.Rectangle{
		X:      max(0, (winW-slotW)/2),
		Y:      0,
		Width:  slotW,
		Height: slotH,
	}
}

// syncInputRegion 根据当前锁定状态刷新原生窗口输入区域，并在进入锁定时清空悬停态。
func (d *deskLyrics) syncInputRegion() {
	if d == nil || d.win == nil || !d.shown {
		return
	}
	if d.a.deskCfg.Peek().Locked {
		d.hover.Set(false)
		d.unlockHover.Set(false)
	}
	d.applyInputRegion(d.win.Bounds().Width)
}

func (d *deskLyrics) applyInputRegion(winW int) {
	if d == nil || d.win == nil || !d.shown {
		return
	}
	if d.a.deskCfg.Peek().Locked {
		d.win.SetInputRegion([]mygo.Rectangle{deskUnlockRect(winW)})
		return
	}
	d.win.SetInputRegion(nil)
}

type deskLines struct {
	main string
	sub  string
}

func (d *deskLyrics) view() {
	c := ui.Current()
	d.a.registerUIContext(c)
	c.Root().Style(s.Background(s.Transparent))
	tick := ui.NewSignal(0)

	// 播放中按 120ms 驱动当前句刷新，即使主窗口隐藏也保持桌面歌词实时滚动。
	var cancelTick func()
	stopTick := func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	ui.OnCleanup(stopTick)
	var scheduleTick func()
	scheduleTick = func() {
		stopTick()
		cancelTick = c.After(120*time.Millisecond, func() {
			cancelTick = nil
			if !d.a.player.Snapshot().Playing {
				return
			}
			tick.Set(tick.Peek() + 1)
			scheduleTick()
		})
	}
	ui.Watch(func() bool {
		_ = d.a.playerVer.Get()
		return d.a.player.Snapshot().Playing
	}, func(playing, _ bool) {
		if playing {
			scheduleTick()
		} else {
			stopTick()
		}
	})

	linesMemo := ui.NewMemo(func() deskLines {
		_ = d.a.playerVer.Get()
		_ = d.a.lyricsVer.Get()
		_ = d.a.titleMetaVer.Get()
		_ = tick.Get()
		cfg := d.a.deskCfg.Get()
		snap := d.a.player.Snapshot()

		d.a.dataMu.RLock()
		doc := d.a.lyricDoc
		offset := d.a.lyricOffset
		d.a.dataMu.RUnlock()

		if snap.Track == nil {
			return deskLines{
				main: "MyBilibili",
				sub:  "开始听歌后，滚动歌词将悬浮显示在这里",
			}
		}
		meta := d.a.resolveTrackDisplayRaw(*snap.Track)
		if doc != nil && len(doc.Lines) > 0 {
			idx := lyrics.ActiveIndex(doc.Lines, snap.Position, offset)
			if idx < 0 {
				return deskLines{main: meta.Title, sub: meta.Artist}
			}
			cur := doc.Lines[idx]
			sub := ""
			if cfg.ShowTrans && cur.Trans != "" {
				sub = cur.Trans
			} else if idx+1 < len(doc.Lines) {
				sub = doc.Lines[idx+1].Text
			}
			return deskLines{main: cur.Text, sub: sub}
		}
		return deskLines{main: meta.Title, sub: meta.Artist}
	})

	accentColor := func() s.Color {
		_ = d.a.playerVer.Get()
		_ = d.a.coverVer.Get()
		snap := d.a.player.Snapshot()
		accent := paletteFor(true).Accent
		if snap.Track != nil {
			if _, covAccent := d.a.getCover(snap.Track.CoverURL); covAccent.A > 0 {
				accent = covAccent.Mix(colorWhite, 0.35)
			}
		}
		return clampDeskLyricColor(accent)
	}

	fontSize := func() float32 {
		sz := d.a.deskCfg.Get().FontSize
		if sz < 18 {
			return 28
		}
		return sz
	}

	ui.Watch(fontSize, func(sz, _ float32) {
		d.syncWindowHeight(sz)
	})
	ui.Watch(c.Size().Get, func(sz, _ ui.Size) {
		if d.a.deskCfg.Peek().Locked && sz.Width > 0 {
			d.applyInputRegion(int(math.Round(float64(sz.Width))))
		}
	})

	ui.Column().Style(
		s.Width(s.Fill),
		s.Height(s.Fill),
		s.Radius(14),
		s.Background(func() s.Color {
			if d.hover.Get() && !d.a.deskCfg.Get().Locked {
				return s.RGBA(18, 18, 22, 0.72)
			}
			return s.Transparent
		}),
		s.Padding(deskTopPad, 20, 12, 20),
		s.Align(s.Center),
		s.Gap(6),
	).OnHover(func(in bool) {
		d.hover.Set(in)
	}).Children(func() {
		// 顶部工具栏：未锁定且悬停显示完整控制条（可拖拽移动位置）；锁定时由原生 SetInputRegion 仅保留顶部中央解锁槽，悬停即浮现解锁键。
		ui.Row().Style(s.Width(s.Fill), s.Height(deskBarH), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Show(func() bool { return d.a.deskCfg.Get().Locked }, func() {
				ui.Box().Key("desk-unlock-slot").Style(
					s.Width(52),
					s.Height(deskBarH),
					s.Align(s.Center),
					s.Justify(s.Center),
				).OnHover(func(in bool) {
					d.unlockHover.Set(in)
				}).Children(func() {
					ui.Show(d.unlockHover, func() {
						btn := ui.ButtonBase().Key("desk-unlock").Style(s.Width(34), s.Height(30),
							s.Radius(15),
							s.HitSlop(4),
							s.Background(s.RGBA(20, 20, 24, 0.85)),
							s.BorderWidth(1),
							s.BorderColor(s.RGBA(255, 255, 255, 0.16)),
							s.Align(s.Center),
							s.Justify(s.Center),
							s.TextColor(colorWhite),
							s.Cursor(s.CursorPointer),
						).Label("解锁桌面歌词").Tooltip("点击解锁桌面歌词")
						btn.Children(func() { ui.Icon(iconUnlock).Style(s.Width(15), s.Height(15)) })
						btn.OnClick(func() {
							d.a.SetDeskLocked(false)
							d.hover.Set(true)
						})
					})
				})
			}, func() {
				ui.Show(d.hover, func() {
					ui.Row().Style(
						s.Height(deskBarH),
						s.Padding(0, 10),
						s.Radius(16),
						s.Background(s.RGBA(20, 20, 24, 0.82)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
						s.Align(s.Center),
						s.Gap(8),
					).DragWindow().Children(func() {
						iconButton(iconPrev, 14, colorWhite, "上一首").Key("desk-prev").OnClick(func() {
							d.a.player.Previous()
						})
						playButton(func() bool {
							_ = d.a.playerVer.Get()
							return d.a.player.Snapshot().Playing
						}, 15, func() s.Color { return colorWhite }).Key("desk-play").OnClick(func() {
							d.a.player.TogglePlayPause()
						})
						iconButton(iconNext, 14, colorWhite, "下一首").Key("desk-next").OnClick(func() {
							d.a.player.Next()
						})
						ui.Box().Style(s.Width(1), s.Height(14), s.Background(s.RGBA(255, 255, 255, 0.16)))
						iconButton(iconBack, 13, colorWhite.Alpha(0.85), "歌词提前 0.5 秒").Key("desk-back").OnClick(func() {
							d.a.AdjustLyricOffset(-0.5)
						})
						iconButton(iconForward, 13, colorWhite.Alpha(0.85), "歌词延后 0.5 秒").Key("desk-fwd").OnClick(func() {
							d.a.AdjustLyricOffset(0.5)
						})
						ui.Box().Style(s.Width(1), s.Height(14), s.Background(s.RGBA(255, 255, 255, 0.16)))
						iconButton(iconLock, 14, colorWhite, "锁定穿透").Key("desk-lock").OnClick(func() {
							d.a.SetDeskLocked(true)
						})
						iconButton(iconClose, 14, colorWhite.Alpha(0.85), "关闭桌面歌词").Key("desk-close").OnClick(func() {
							d.a.SetDeskEnabled(false)
						})
					})
				})
			})
		})

		// 主/副歌词行：高不透明深色底板 + Oklch 亮度钳位，确保浅色壁纸与深色封面下皆高对比可读。
		ui.DynamicOn(func() bool { return d.a.deskCfg.Get().Locked }, func(locked bool) {
			dragArea := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4))
			if !locked {
				dragArea.DragWindow()
			}
			dragArea.Children(func() {
				ui.Box().Style(s.Padding(4, 16), s.Radius(10), s.Background(s.RGBA(12, 13, 18, 0.78))).Children(func() {
					ui.Text(func() string { return linesMemo.Get().main }).Style(
						s.FontSize(fontSize),
						s.FontWeight(800),
						s.TextColor(accentColor),
						s.TextAlign(s.Center),
						s.SingleLine(true),
					)
				})
				ui.Show(func() bool { return linesMemo.Get().sub != "" }, func() {
					ui.Box().Style(s.Padding(2, 12), s.Radius(8), s.Background(s.RGBA(12, 13, 18, 0.78))).Children(func() {
						ui.Text(func() string { return linesMemo.Get().sub }).Style(
							s.FontSize(func() float32 { return max(13, fontSize()*0.56) }),
							s.FontWeight(600),
							s.TextColor(colorWhite.Alpha(0.9)),
							s.TextAlign(s.Center),
							s.SingleLine(true),
						)
					})
				})
			})
		})
	})
}

var (
	iconBack    = strokeIcon(`<path d="m15 18-6-6 6-6"/>`)
	iconForward = strokeIcon(`<path d="m9 18 6-6-6-6"/>`)
)
