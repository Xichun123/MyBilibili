package app

import (
	"runtime"
	"sync"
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

var deskSupported = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// deskLyrics 复刻 MySpotify 的桌面悬浮歌词独立窗口：
// 置顶透明无边框 Panel 窗，不抢焦点；悬停显示播控与拖动栏；锁定后鼠标穿透，仅顶部中央解锁按钮响应点击。
type deskLyrics struct {
	a       *App
	win     *mygo.Window
	shown   bool
	hover   *ui.Signal[bool]
	passing bool
	closing bool

	stopMu sync.Mutex
	stopCh chan struct{}
}

func newDeskLyrics(a *App) *deskLyrics {
	d := &deskLyrics{
		a:     a,
		hover: ui.NewSignal(false),
	}
	if a.isHeadless || !deskSupported {
		return d
	}
	wa := mygo.Screen.PrimaryDisplay().WorkArea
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
		Y:             wa.Y + wa.Height - deskHeight - 28,
		Width:         deskWidth,
		Height:        deskHeight,
		Content:       ui.View(d.view),
	})
	d.win.OnClose(func(e *mygo.CloseEvent) {
		if d.closing {
			return
		}
		e.PreventDefault()
		a.SetDeskEnabled(false)
	})
	d.setEnabled(a.deskCfg.Peek().Enabled)
	return d
}

func (d *deskLyrics) SetClosing(closing bool) {
	if d == nil {
		return
	}
	d.closing = closing
}

func (d *deskLyrics) Close() {
	if d == nil {
		return
	}
	d.closing = true
	d.stopPolling()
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
	if on {
		d.win.ShowInactive()
		d.updatePointerState()
		d.startPolling()
	} else {
		d.stopPolling()
		d.win.Hide()
	}
}

func (d *deskLyrics) startPolling() {
	d.stopMu.Lock()
	if d.stopCh != nil {
		d.stopMu.Unlock()
		return
	}
	ch := make(chan struct{})
	d.stopCh = ch
	d.stopMu.Unlock()

	go func() {
		ticker := time.NewTicker(120 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ch:
				return
			case <-ticker.C:
				if d.win != nil && d.shown {
					d.win.Update(func() {
						d.updatePointerState()
					})
				}
			}
		}
	}()
}

func (d *deskLyrics) stopPolling() {
	d.stopMu.Lock()
	if d.stopCh != nil {
		close(d.stopCh)
		d.stopCh = nil
	}
	d.stopMu.Unlock()
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// updatePointerState 检测鼠标是否停留在桌面歌词窗或中央「解锁」按钮热区，动态切换点击穿透。
func (d *deskLyrics) updatePointerState() {
	if d.win == nil || !d.shown {
		return
	}
	pt := mygo.Screen.CursorScreenPoint()
	b := d.win.Bounds()
	x, y := float32(pt.X-b.X), float32(pt.Y-b.Y)
	inside := x >= 0 && y >= 0 && x < float32(b.Width) && y < float32(b.Height)
	d.hover.Set(inside)
	const unlockHalf = float32(deskBarH+16) / 2
	onUnlock := inside && abs32(x-float32(b.Width)/2) <= unlockHalf && abs32(y-deskTopPad-deskBarH/2) <= unlockHalf
	locked := d.a.deskCfg.Peek().Locked
	pass := locked && !onUnlock
	if pass != d.passing {
		d.passing = pass
		d.win.SetIgnoreMouseEvents(pass)
	}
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
		return accent
	}

	fontSize := func() float32 {
		sz := d.a.deskCfg.Get().FontSize
		if sz < 18 {
			return 28
		}
		return sz
	}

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
	).Children(func() {
		// 顶部工具栏：未锁定且悬停显示完整控制条（可拖拽移动位置）；锁定且悬停仅在中央显示解锁键。
		ui.Row().Style(s.Width(s.Fill), s.Height(deskBarH), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Show(d.hover, func() {
				ui.Show(func() bool { return d.a.deskCfg.Get().Locked }, func() {
					btn := ui.ButtonBase().Key("desk-unlock").Style(s.Width(34), s.Height(30), 
						s.Radius(15),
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
					})
				}, func() {
					ui.Row().Style(
						s.Height(deskBarH),
						s.Padding(0, 10),
						s.Radius(16),
						s.Background(s.RGBA(20, 20, 24, 0.82)),
						s.BorderWidth(1),
						s.BorderColor(s.RGBA(255, 255, 255, 0.14)),
						s.Align(s.Center),
						s.Gap(4),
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
						ui.Box().Style(s.Width(1), s.Height(14), s.Background(s.RGBA(255, 255, 255, 0.16)), s.Margin(0, 4, 0, 4))
						iconButton(iconBack, 13, colorWhite.Alpha(0.85), "歌词提前 0.5 秒").Key("desk-back").OnClick(func() {
							d.a.AdjustLyricOffset(-0.5)
						})
						iconButton(iconForward, 13, colorWhite.Alpha(0.85), "歌词延后 0.5 秒").Key("desk-fwd").OnClick(func() {
							d.a.AdjustLyricOffset(0.5)
						})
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

		// 主歌词行（粗体高亮 + 深色投影保证任意桌面壁纸上清晰可读）
		ui.DynamicOn(func() bool { return d.a.deskCfg.Get().Locked }, func(locked bool) {
			dragArea := ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(4))
			if !locked {
				dragArea.DragWindow()
			}
			dragArea.Children(func() {
				ui.Box().Style(s.Padding(4, 16), s.Radius(10), s.Background(s.RGBA(0, 0, 0, 0.42))).Children(func() {
					ui.Text(func() string { return linesMemo.Get().main }).Style(
						s.FontSize(fontSize),
						s.FontWeight(800),
						s.TextColor(accentColor),
						s.TextAlign(s.Center),
						s.SingleLine(true),
					)
				})
				ui.Show(func() bool { return linesMemo.Get().sub != "" }, func() {
					ui.Box().Style(s.Padding(2, 12), s.Radius(8), s.Background(s.RGBA(0, 0, 0, 0.34))).Children(func() {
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
