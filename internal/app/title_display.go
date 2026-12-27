package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
)

type trackDisplaySource int

const (
	trackMetaSourceOriginal trackDisplaySource = iota
	trackMetaSourceCleaned
	trackMetaSourceNetEase
	trackMetaSourceImport
	trackMetaSourceManual
)

func (s trackDisplaySource) Label() string {
	switch s {
	case trackMetaSourceManual:
		return "手动编辑"
	case trackMetaSourceImport:
		return "歌单导入"
	case trackMetaSourceNetEase:
		return "网易云匹配"
	case trackMetaSourceCleaned:
		return "自动精简"
	default:
		return "B 站原标题"
	}
}

// TrackDisplayMeta 是单曲面向听歌界面、悬浮歌词与系统媒体控制的统一解析结果。
// 原始 B 站标题始终原样保留在 OriginalTitle 中，方便悬停与详情溯源。
type TrackDisplayMeta struct {
	Title          string
	Artist         string
	Subtitle       string
	OriginalTitle  string
	OriginalArtist string
	Source         trackDisplaySource
	IsSimplified   bool
	HasOverride    bool // 是否存在 manual / import 持久化覆盖（用于显示“恢复默认”按钮）
}

// resolveTrackDisplayRaw 按四级优先级无副作用解析单曲展示元数据（线程安全，可供播放器与后台调用）：
// 1. 用户手动编辑（最高优先级，跨端同步）
// 2. 跨平台歌单导入保留的原平台歌名/歌手（默认直接生效，不退回 B 站长标题）
// 3. 网易云绑定歌曲名/歌手（自动精简开启时生效）
// 4. 本地智能精简 B 站标题（自动精简开启时生效），低置信或关闭开关时回退 B 站原标题
func (a *App) resolveTrackDisplayRaw(tr bilibili.Track) TrackDisplayMeta {
	origTitle := strings.TrimSpace(tr.DisplayTitle())
	origArtist := strings.TrimSpace(tr.Artist)
	origSub := strings.TrimSpace(tr.Subtitle())
	origFull := origTitle
	if tr.TotalPages > 1 && strings.TrimSpace(tr.PartTitle) != "" && strings.TrimSpace(tr.Title) != "" &&
		strings.TrimSpace(tr.PartTitle) != strings.TrimSpace(tr.Title) {
		origFull = fmt.Sprintf("%s（%s）", strings.TrimSpace(tr.PartTitle), strings.TrimSpace(tr.Title))
	}

	title := origTitle
	artist := origArtist
	src := trackMetaSourceOriginal
	hasOverride := false

	smartOn := true
	var extraNoise []string
	var ov library.TrackMetaOverride
	var hasOv bool
	var nb library.NetEaseBinding
	var hasNB bool

	if a != nil && a.store != nil {
		smartOn = a.store.SmartTitleCleanEnabled()
		ov, hasOv = a.store.TrackMetaOverrideForTrack(tr)
		if !hasOv && smartOn {
			nb, hasNB = a.store.NetEaseBindingForTrack(tr)
		}
		if !hasOv && !hasNB && smartOn {
			extraNoise = a.store.CustomNoiseWords()
		}
	}

	switch {
	case hasOv && ov.Source == "manual":
		hasOverride = true
		if t := strings.TrimSpace(ov.Title); t != "" {
			title = t
		}
		if ar := strings.TrimSpace(ov.Artist); ar != "" {
			artist = ar
		}
		src = trackMetaSourceManual
	case hasOv:
		hasOverride = true
		if t := strings.TrimSpace(ov.Title); t != "" {
			title = t
		}
		if ar := strings.TrimSpace(ov.Artist); ar != "" {
			artist = ar
		}
		src = trackMetaSourceImport
	case smartOn && hasNB && strings.TrimSpace(nb.Title) != "":
		title = strings.TrimSpace(nb.Title)
		if ar := strings.TrimSpace(nb.Artist); ar != "" {
			artist = ar
		}
		src = trackMetaSourceNetEase
	case smartOn:
		parsed := lyrics.ParseTrackDisplayTitle(tr, extraNoise)
		if parsed.Title != "" && (parsed.Changed || parsed.Artist != "") {
			title = parsed.Title
			if parsed.Artist != "" {
				artist = parsed.Artist
			}
			src = trackMetaSourceCleaned
		}
	}

	if title == "" {
		title = origTitle
	}
	if artist == "" {
		artist = origArtist
	}

	subtitle := formatResolvedSubtitle(tr, artist, origArtist, origSub)
	simplified := title != origTitle || (artist != "" && origArtist != "" && !sameLooseName(artist, origArtist))

	return TrackDisplayMeta{
		Title:          title,
		Artist:         artist,
		Subtitle:       subtitle,
		OriginalTitle:  origFull,
		OriginalArtist: origArtist,
		Source:         src,
		IsSimplified:   simplified,
		HasOverride:    hasOverride,
	}
}

func formatResolvedSubtitle(tr bilibili.Track, artist, origArtist, origSub string) string {
	artist = strings.TrimSpace(artist)
	origArtist = strings.TrimSpace(origArtist)
	if artist != "" && origArtist != "" && !sameLooseName(artist, origArtist) {
		return artist + " · " + origArtist
	}
	if artist != "" && origArtist == "" {
		return artist
	}
	return origSub
}

func sameLooseName(a, b string) bool {
	na := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(a), " ", ""))
	nb := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(b), " ", ""))
	return na != "" && na == nb
}

// trackDisplay 响应式读取单曲展示元数据；仅订阅专用信号 titleMetaVer，
// 避免在播放进度、音量、主题或无关曲库更新时唤醒列表行。
func (a *App) trackDisplay(tr bilibili.Track) TrackDisplayMeta {
	a.titleMetaVer.Get()
	return a.resolveTrackDisplayRaw(tr)
}

func (a *App) trackTitle(tr bilibili.Track) string {
	return a.trackDisplay(tr).Title
}

func (a *App) trackSubtitle(tr bilibili.Track) string {
	return a.trackDisplay(tr).Subtitle
}

func (a *App) trackArtist(tr bilibili.Track) string {
	return a.trackDisplay(tr).Artist
}

func (a *App) trackTooltip(tr bilibili.Track) string {
	m := a.trackDisplay(tr)
	if m.OriginalTitle == "" {
		return ""
	}
	if m.IsSimplified {
		if m.OriginalArtist != "" {
			return fmt.Sprintf("原视频：%s · UP：%s", m.OriginalTitle, m.OriginalArtist)
		}
		return "原视频：" + m.OriginalTitle
	}
	if len([]rune(m.OriginalTitle)) > 20 {
		return m.OriginalTitle
	}
	return ""
}

// SetSmartTitleCleanEnabled 切换并持久化「自动精简 B 站视频标题」开关，立即刷新全端界面、托盘与系统媒体控制。
func (a *App) SetSmartTitleCleanEnabled(on bool) {
	a.smartTitleClean.Set(on)
	if a.store != nil {
		_ = a.store.SetSmartTitleCleanEnabled(on)
	}
	bumpSig(a.titleMetaVer)
	if a.player != nil {
		a.player.RefreshSystemMedia()
	}
	a.syncTray()
}

// OpenEditTrackMeta 打开单曲「编辑歌名与歌手」弹窗（桌面）或底部抽屉（移动），预填当前展示名并展示完整 B 站原视频标题。
func (a *App) OpenEditTrackMeta(tr bilibili.Track) {
	if tr.Key() == "" {
		return
	}
	cp := tr
	meta := a.resolveTrackDisplayRaw(cp)
	a.editTrackTarget.Set(&cp)
	a.editTrackTitleInput.Set(meta.Title)
	a.editTrackArtistInput.Set(meta.Artist)
	a.editTrackModalOpen.Set(true)
}

// CloseEditTrackMeta 关闭单曲编辑弹窗。
func (a *App) CloseEditTrackMeta() {
	a.editTrackModalOpen.Set(false)
}

// SaveEditTrackMeta 保存单曲自定义展示歌名与歌手（均留空时等同恢复默认），不改写原始 B 站标题。
func (a *App) SaveEditTrackMeta() {
	trPtr := a.editTrackTarget.Peek()
	if trPtr == nil {
		a.CloseEditTrackMeta()
		return
	}
	tr := *trPtr
	title := strings.TrimSpace(a.editTrackTitleInput.Peek())
	artist := strings.TrimSpace(a.editTrackArtistInput.Peek())

	var err error
	if title == "" && artist == "" {
		err = a.store.SetTrackMetaOverride(tr, library.TrackMetaOverride{})
		if err == nil {
			a.showToast("已恢复默认标题")
		}
	} else {
		err = a.store.SetTrackMetaOverride(tr, library.TrackMetaOverride{
			Title:  title,
			Artist: artist,
			Source: "manual",
		})
		if err == nil {
			a.showToast("已更新歌名与歌手")
		}
	}
	if err != nil {
		a.showToast("保存失败：" + err.Error())
		return
	}
	bumpSig(a.titleMetaVer)
	if a.player != nil {
		a.player.RefreshSystemMedia()
	}
	a.syncTray()
	a.CloseEditTrackMeta()
}

// ResetEditTrackMeta 清除当前单曲的手动编辑或导入覆盖，恢复自动识别/B 站原标题。
func (a *App) ResetEditTrackMeta() {
	trPtr := a.editTrackTarget.Peek()
	if trPtr == nil {
		a.CloseEditTrackMeta()
		return
	}
	if err := a.store.SetTrackMetaOverride(*trPtr, library.TrackMetaOverride{}); err != nil {
		a.showToast("恢复失败：" + err.Error())
		return
	}
	bumpSig(a.titleMetaVer)
	if a.player != nil {
		a.player.RefreshSystemMedia()
	}
	a.syncTray()
	a.CloseEditTrackMeta()
	a.showToast("已恢复自动识别标题")
}

// matchedSongSuggestion 为编辑弹窗提供一键填入的网易云/歌词匹配曲名建议。
// 对自动匹配得到的歌词文档会做歌名相似度复核，避免偶发错配引导用户改错歌名。
func (a *App) matchedSongSuggestion(tr bilibili.Track) (title, artist, source string, ok bool) {
	curMeta := a.resolveTrackDisplayRaw(tr)
	if a.store != nil {
		if nb, found := a.store.NetEaseBindingForTrack(tr); found && strings.TrimSpace(nb.Title) != "" {
			t := strings.TrimSpace(nb.Title)
			ar := strings.TrimSpace(nb.Artist)
			if t == curMeta.Title && (ar == "" || ar == curMeta.Artist) {
				return "", "", "", false
			}
			return t, ar, "网易云音乐", true
		}
	}
	a.dataMu.RLock()
	doc := a.lyricDoc
	lrcKey := a.lyricTrackKey
	a.dataMu.RUnlock()
	if doc != nil && strings.TrimSpace(doc.Title) != "" && (lrcKey == tr.Key() || (tr.TotalPages <= 1 && tr.BVID != "" && strings.HasPrefix(lrcKey, tr.BVID))) {
		if doc.Source == "网易云音乐" || doc.Source == "LRCLIB" {
			t := strings.TrimSpace(doc.Title)
			ar := strings.TrimSpace(doc.Artist)
			if t == curMeta.Title && (ar == "" || ar == curMeta.Artist) {
				return "", "", "", false
			}
			if !lyrics.TitlesPlausiblyMatch(t, curMeta.Title) && !lyrics.TitlesPlausiblyMatch(t, tr.DisplayTitle()) {
				return "", "", "", false
			}
			return t, ar, doc.Source, true
		}
	}
	return "", "", "", false
}

// renderDesktopEditTrackMetaModal 桌面端单曲「编辑歌名与歌手」弹窗（基于原生 DialogBase Overlay）。
func (a *App) renderDesktopEditTrackMetaModal() {
	c := ui.Current()

	ui.DialogBase(a.editTrackModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Background(tokOverlay))

		cardAttrs := []style.Attr{
			style.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-28 < 436 {
					return max(float32(300), winW-28)
				}
				return 436
			}),
			style.Padding(20),
			style.Gap(14),
			deskCard16,
			style.Shadow(style.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: style.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				style.Enter(style.Y(14), style.Scale(0.96), style.Opacity(0.45)),
				style.Exit(style.Y(10), style.Scale(0.96), style.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-editmeta-card").Style(cardAttrs...)

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Row().Style(style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text("编辑歌名与歌手").Style(style.FontSize(16), style.FontWeight(700), style.TextColor(func() style.Color { return a.palette().Text }))
				ui.Dynamic(func() {
					a.titleMetaVer.Get()
					trPtr := a.editTrackTarget.Get()
					if trPtr == nil {
						return
					}
					pal := a.palette()
					meta := a.resolveTrackDisplayRaw(*trPtr)
					ui.Box().Style(style.Padding(2, 8), style.Radius(6), style.Background(pal.AccentSoft)).Children(func() {
						ui.Text(meta.Source.Label()).Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.Accent), style.NoWrap(true))
					})
				})
			})
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() style.Color { return a.palette().TextSecondary },
				func() string { return "关闭" },
			).Key("editmeta-close").Style(style.Margin(0, -6, 0, 0)).OnClick(func() {
				a.CloseEditTrackMeta()
			})
		})

		// 完整 B 站原视频信息卡片（永不丢失原始标题溯源）
		ui.Dynamic(func() {
			a.titleMetaVer.Get()
			trPtr := a.editTrackTarget.Get()
			if trPtr == nil {
				return
			}
			tr := *trPtr
			pal := a.palette()
			meta := a.resolveTrackDisplayRaw(tr)
			ui.Column().Style(
				style.Width(style.Fill),
				style.Padding(10, 12),
				style.Radius(10),
				style.Background(pal.Canvas),
				style.Gap(4),
			).Children(func() {
				ui.Text("B 站原视频标题").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(pal.TextMuted))
				ui.Text(meta.OriginalTitle).Selectable().Style(style.FontSize(12.5), style.TextColor(pal.TextSecondary), style.MaxLines(3))
				sub := ""
				if meta.OriginalArtist != "" {
					sub = "UP 主：" + meta.OriginalArtist
				}
				if tr.BVID != "" {
					if sub != "" {
						sub += " · "
					}
					sub += tr.BVID
				}
				if sub != "" {
					ui.Text(sub).Selectable().Style(style.FontSize(11), style.TextColor(pal.TextMuted), style.SingleLine(true))
				}
			})

			// 若已有网易云/歌词高置信匹配且不同于当前输入框，提供一键填入快捷按钮
			if sTitle, sArtist, sSrc, ok := a.matchedSongSuggestion(tr); ok {
				label := fmt.Sprintf("采用%s歌名：%s", sSrc, sTitle)
				if sArtist != "" {
					label += " - " + sArtist
				}
				chip := ui.ButtonBase().Key("editmeta-apply-match").FocusRing(false).Label(label).Style(
					style.Width(style.Fill),
					style.Padding(8, 12),
					style.Radius(8),
					style.Overflow(style.Clip),
					style.Background(pal.AccentSoft),
					style.Hover(style.Background(pal.Accent.Alpha(0.22))),
					style.Cursor(style.CursorPointer),
					style.Align(style.Center),
					style.Justify(style.Center),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 110 * time.Millisecond}, Colors: true}),
				)
				chip.Children(func() {
					ui.Text(label).Style(
						style.Width(style.Fill),
						style.MinWidth(0),
						style.FontSize(12),
						style.FontWeight(600),
						style.TextColor(pal.Accent),
						style.TextAlign(style.Center),
						style.MaxLines(2),
					)
				})
				chip.OnClick(func() {
					a.editTrackTitleInput.Set(sTitle)
					if sArtist != "" {
						a.editTrackArtistInput.Set(sArtist)
					}
				})
			}
		})

		ui.Column().Style(style.Width(style.Fill), style.Gap(10)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("展示歌名").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(func() style.Color { return a.palette().TextSecondary }))
				inp := ui.TextInput(a.editTrackTitleInput).Placeholder("输入想显示的歌名（留空则恢复默认）").OnSubmit(func() {
					a.SaveEditTrackMeta()
				})
				inp.Key("editmeta-title-input").Label("展示歌名").AutoFocus().Style(style.Width(style.Fill))
				inp.SetTextSelection(0, math.MaxInt)
				a.editTrackTitleInputEl = inp
				ui.OnCleanup(func() {
					if a.editTrackTitleInputEl == inp {
						a.editTrackTitleInputEl = nil
					}
				})
			})
			ui.Column().Style(style.Width(style.Fill), style.Gap(4)).Children(func() {
				ui.Text("展示歌手").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(func() style.Color { return a.palette().TextSecondary }))
				artInp := ui.TextInput(a.editTrackArtistInput).Placeholder("输入歌手名（留空则沿用 UP 主）").OnSubmit(func() {
					a.SaveEditTrackMeta()
				})
				artInp.Key("editmeta-artist-input").Label("展示歌手").Style(style.Width(style.Fill))
			})
		})

		ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(8)).Children(func() {
			ui.Dynamic(func() {
				a.titleMetaVer.Get()
				trPtr := a.editTrackTarget.Get()
				if trPtr == nil {
					ui.Box()
					return
				}
				if a.resolveTrackDisplayRaw(*trPtr).HasOverride {
					ui.Button("恢复默认").Key("editmeta-reset").OnClick(func() {
						a.ResetEditTrackMeta()
					})
				} else {
					ui.Text("仅改展示，不改 B 站原稿件").Style(style.FontSize(11.5), style.TextColor(a.palette().TextMuted))
				}
			})
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Button("取消").Key("editmeta-cancel").OnClick(func() {
					a.CloseEditTrackMeta()
				})
				ui.PrimaryButton("保存").Key("editmeta-save").OnClick(func() {
					a.SaveEditTrackMeta()
				})
			})
		})
	})
}

// renderMobileEditTrackMetaSheet 移动端单曲「编辑歌名与歌手」底部抽屉。
func (a *App) renderMobileEditTrackMetaSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-editmeta",
		func() string { return "曲目信息与编辑" },
		"关闭",
		0.66,
		a.mobilePalette,
		func() { a.CloseEditTrackMeta() },
		func() {
			ui.ScrollView().Key("mob-editmeta-scroll").KeyboardDismiss().Style(
				style.Width(style.Fill),
				style.MaxHeight(func() style.Length {
					h := c.Size().Get().Height
					if h <= 0 {
						h = 844
					}
					return style.Px(max(float32(180), h*0.66-116))
				}),
			).Children(func() {
				form := ui.Column().Key("mob-editmeta-form").Style(style.Width(style.Fill), style.Gap(12))
				form.OnShortcut(0, ui.KeyEscape, func() {
					c.Blur()
					a.CloseEditTrackMeta()
				})
				form.OnShortcut(0, ui.KeyBack, func() {
					c.Blur()
					a.CloseEditTrackMeta()
				})
				form.Children(func() {
					ui.Dynamic(func() {
						a.titleMetaVer.Get()
						trPtr := a.editTrackTarget.Get()
						if trPtr == nil {
							return
						}
						tr := *trPtr
						mp := a.mobilePalette()
						meta := a.resolveTrackDisplayRaw(tr)

						ui.Column().Style(
							style.Width(style.Fill),
							style.Padding(12, 14),
							style.Radius(12),
							style.Background(mp.SurfaceRaised),
							style.Gap(5),
						).Children(func() {
							ui.Row().Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center)).Children(func() {
								ui.Text("B 站原视频标题").Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(mp.TextMuted))
								ui.Box().Style(style.Padding(2, 7), style.Radius(6), style.Background(mp.AccentSoft)).Children(func() {
									ui.Text(meta.Source.Label()).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(mp.Accent), style.NoWrap(true))
								})
							})
							ui.Text(meta.OriginalTitle).Selectable().Style(style.FontSize(13), style.TextColor(mp.Text), style.MaxLines(3))
							sub := ""
							if meta.OriginalArtist != "" {
								sub = "UP 主：" + meta.OriginalArtist
							}
							if tr.BVID != "" {
								if sub != "" {
									sub += " · "
								}
								sub += tr.BVID
							}
							if sub != "" {
								ui.Text(sub).Selectable().Style(style.FontSize(11.5), style.TextColor(mp.TextMuted), style.SingleLine(true))
							}
						})

						if sTitle, sArtist, sSrc, ok := a.matchedSongSuggestion(tr); ok {
							label := fmt.Sprintf("采用%s歌名：%s", sSrc, sTitle)
							if sArtist != "" {
								label += " - " + sArtist
							}
							chip := ui.ButtonBase().Key("mob-editmeta-apply-match").FocusRing(false).Label(label).Style(
								style.Width(style.Fill),
								style.Padding(9, 12),
								style.Radius(12),
								style.Overflow(style.Clip),
								style.Background(mp.AccentSoft),
								style.Pressed(style.Background(mp.Accent.Alpha(0.22))),
								style.Cursor(style.CursorPointer),
								style.Align(style.Center),
								style.Justify(style.Center),
							)
							chip.Children(func() {
								ui.Text(label).Style(
									style.Width(style.Fill),
									style.MinWidth(0),
									style.FontSize(12.5),
									style.FontWeight(600),
									style.TextColor(mp.Accent),
									style.TextAlign(style.Center),
									style.MaxLines(2),
								)
							})
							chip.OnClick(func() {
								a.editTrackTitleInput.Set(sTitle)
								if sArtist != "" {
									a.editTrackArtistInput.Set(sArtist)
								}
							})
						}
					})

					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						ui.Text("展示歌名").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }), style.Padding(0, 4))
						ui.Row().Style(
							style.Width(style.Fill),
							style.Height(44),
							style.Padding(0, 14),
							style.Radius(12),
							style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
							style.Align(style.Center),
						).Children(func() {
							inp := ui.TextInputBase(a.editTrackTitleInput).Placeholder("输入想显示的歌名…").OnSubmit(func() {
								c.Blur()
								a.SaveEditTrackMeta()
							})
							inp.Key("mob-editmeta-title-inp").Label("展示歌名").FocusRing(false).Style(
								style.FontSize(14),
								style.TextColor(func() style.Color { return a.mobilePalette().Text }),
								style.Grow(1),
								style.MinWidth(0),
							)
							a.editTrackTitleInputEl = inp
							ui.OnCleanup(func() {
								if a.editTrackTitleInputEl == inp {
									a.editTrackTitleInputEl = nil
								}
							})
						})
					})

					ui.Column().Style(style.Width(style.Fill), style.Gap(5)).Children(func() {
						ui.Text("展示歌手").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(func() style.Color { return a.mobilePalette().TextSub }), style.Padding(0, 4))
						ui.Row().Style(
							style.Width(style.Fill),
							style.Height(44),
							style.Padding(0, 14),
							style.Radius(12),
							style.Background(func() style.Color { return a.mobilePalette().SurfaceRaised }),
							style.Align(style.Center),
						).Children(func() {
							artInp := ui.TextInputBase(a.editTrackArtistInput).Placeholder("输入歌手名（留空则沿用 UP 主）").OnSubmit(func() {
								c.Blur()
								a.SaveEditTrackMeta()
							})
							artInp.Key("mob-editmeta-artist-inp").Label("展示歌手").FocusRing(false).Style(
								style.FontSize(14),
								style.TextColor(func() style.Color { return a.mobilePalette().Text }),
								style.Grow(1),
								style.MinWidth(0),
							)
						})
					})

					ui.Dynamic(func() {
						a.titleMetaVer.Get()
						mp := a.mobilePalette()
						trPtr := a.editTrackTarget.Get()
						hasOv := trPtr != nil && a.resolveTrackDisplayRaw(*trPtr).HasOverride
						ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Padding(4, 0, 0, 0)).Children(func() {
							if hasOv {
								mobActionPill(nil, "恢复默认", mp.SurfaceRaised, mp.Text, 44).Key("mob-editmeta-reset").Style(style.Grow(1)).OnClick(func() {
									c.Blur()
									a.ResetEditTrackMeta()
								})
							}
							mobActionPill(nil, "保存修改", mp.Accent, colorWhite, 44).Key("mob-editmeta-save").Style(style.Grow(1)).OnClick(func() {
								c.Blur()
								a.SaveEditTrackMeta()
							})
						})
					})
				})
			})
		},
	)
}
