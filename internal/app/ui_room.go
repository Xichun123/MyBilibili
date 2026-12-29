package app

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/library"
	"mybilibili/internal/room"
	"mybilibili/internal/roomproto"
)

func (a *App) onRoomChanged() {
	a.postBump(a.roomVer)
}

func (a *App) onRoomNotice(msg string, isErr bool) {
	if strings.TrimSpace(msg) != "" {
		if isErr {
			a.showToastWithKind(msg, toastKindError)
			return
		}
		a.showToastWithKind(msg, toastKindRoom)
	}
}

func (a *App) effectiveRoomProfile() (nickname, avatar string) {
	nick := strings.TrimSpace(a.roomNickInput.Peek())
	if nick == "" && a.store != nil {
		nick = strings.TrimSpace(a.store.RoomConfig().Nickname)
	}
	a.dataMu.RLock()
	if a.user != nil {
		if nick == "" {
			nick = strings.TrimSpace(a.user.Name)
		}
		avatar = strings.TrimSpace(a.user.Avatar)
	}
	a.dataMu.RUnlock()
	return roomproto.SanitizeNickname(nick), roomproto.SanitizeAvatarURL(avatar)
}

func (a *App) effectiveRoomServerURL() string {
	if raw := strings.TrimSpace(a.roomServerOverride); raw != "" {
		return raw
	}
	return roomproto.DefaultServerURL
}

func (a *App) detectClipboardRoomCode() string {
	if a.isHeadless {
		return ""
	}
	clip := strings.TrimSpace(mygo.Clipboard.ReadText())
	if clip == "" {
		return ""
	}
	code := ""
	if roomproto.IsExplicitRoomInvite(clip) {
		code = roomproto.ParseRoomCode(clip)
	} else if len(clip) == roomproto.CodeLength && roomproto.IsValidRoomCode(clip) {
		code = clip
	}
	if code == "" || strings.EqualFold(code, a.lastCopiedRoomCode) {
		return ""
	}
	return code
}

// OpenRoomModal 打开「一起听」房间面板（桌面端居中弹窗 / 移动端底部抽屉）。
func (a *App) OpenRoomModal() {
	a.roomErrMsg.Set("")
	a.roomEditNick.Set(false)
	if strings.TrimSpace(a.roomNickInput.Peek()) == "" {
		nick := ""
		if a.store != nil {
			nick = strings.TrimSpace(a.store.RoomConfig().Nickname)
		}
		if nick == "" {
			a.dataMu.RLock()
			if a.user != nil {
				nick = strings.TrimSpace(a.user.Name)
			}
			a.dataMu.RUnlock()
		}
		if nick != "" {
			a.roomNickInput.Set(nick)
		}
	}
	if a.room == nil || !a.room.Snapshot().Active() {
		if detected := a.detectClipboardRoomCode(); detected != "" {
			a.roomClipCode.Set(detected)
		} else if !a.isHeadless {
			a.roomClipCode.Set("")
		}
	} else {
		a.roomClipCode.Set("")
	}
	a.roomModalOpen.Set(true)
}

// CloseRoomModal 关闭「一起听」房间面板。
func (a *App) CloseRoomModal() {
	a.roomEditNick.Set(false)
	a.roomModalOpen.Set(false)
}

// HandleDeepLink 处理外部唤醒链接（如 mybilibili://room/XXXXXX 或官网邀请链接）。
func (a *App) HandleDeepLink(rawURL string) bool {
	raw := strings.TrimSpace(rawURL)
	if raw == "" {
		return false
	}
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "mybilibili://") && !roomproto.IsExplicitRoomInvite(raw) {
		return false
	}
	code := roomproto.ParseRoomCode(raw)
	if code == "" {
		return false
	}
	a.JoinRoomByCode(code, true)
	return true
}

// SaveRoomSettings 保存默认昵称，在房内时同步更新成员名片。
func (a *App) SaveRoomSettings() {
	nick := strings.TrimSpace(a.roomNickInput.Peek())
	if a.store != nil {
		_ = a.store.SaveRoomConfig(library.RoomConfig{
			Nickname: nick,
		})
	}
	effNick, effAvatar := a.effectiveRoomProfile()
	if a.room != nil {
		a.room.UpdateProfile(effNick, effAvatar)
	}
	a.roomEditNick.Set(false)
	bumpSig(a.roomVer)
	a.showToast("已保存一起听设置")
}

// CreateRoomAction 创建一起听房间并带入当前播放队列。
func (a *App) CreateRoomAction() {
	if a.room == nil || a.roomBusy.Peek() {
		return
	}
	nick, avatar := a.effectiveRoomProfile()
	srvURL := a.effectiveRoomServerURL()
	if _, _, err := roomproto.NormalizeServerURL(srvURL); err != nil {
		a.roomErrMsg.Set(err.Error())
		return
	}
	if a.store != nil {
		_ = a.store.SaveRoomConfig(library.RoomConfig{
			Nickname: strings.TrimSpace(a.roomNickInput.Peek()),
		})
	}
	mode := roomproto.ControlModeFree
	if a.roomCreateMode.Peek() == 1 {
		mode = roomproto.ControlModeHost
	}

	a.roomErrMsg.Set("")
	a.roomClipCode.Set("")
	a.roomEditNick.Set(false)
	a.roomBusy.Set(true)
	go func() {
		code, err := a.room.CreateRoom(context.Background(), srvURL, nick, avatar, mode)
		a.postMain(func() {
			a.roomBusy.Set(false)
			if err != nil {
				a.roomErrMsg.Set(err.Error())
				return
			}
			a.roomErrMsg.Set("")
			a.showToast("已创建一起听房间：" + code)
		})
	}()
}

// JoinRoomByCode 使用已提取的 6 位房间号直接加入房间；openModal 为 true 时同步展开「一起听」面板。
func (a *App) JoinRoomByCode(rawCode string, openModal bool) {
	code := roomproto.ParseRoomCode(rawCode)
	if code == "" {
		if openModal {
			a.OpenRoomModal()
		}
		a.roomErrMsg.Set("请输入有效的 6 位房间号、邀请链接或口令")
		return
	}
	if openModal {
		a.roomModalOpen.Set(true)
	}
	a.roomErrMsg.Set("")
	a.roomClipCode.Set("")
	a.roomEditNick.Set(false)
	if a.room == nil {
		return
	}
	cur := a.room.Snapshot()
	if cur.Active() && strings.EqualFold(cur.Code, code) {
		a.showToast("你已在房间 " + cur.Code + " 中")
		return
	}
	if a.roomBusy.Peek() {
		return
	}
	if cur.Active() {
		a.room.LeaveRoom()
	}

	nick, avatar := a.effectiveRoomProfile()
	srvURL := a.effectiveRoomServerURL()
	if _, _, err := roomproto.NormalizeServerURL(srvURL); err != nil {
		a.roomErrMsg.Set(err.Error())
		return
	}
	if a.store != nil {
		_ = a.store.SaveRoomConfig(library.RoomConfig{
			Nickname: strings.TrimSpace(a.roomNickInput.Peek()),
		})
	}

	a.roomCodeInput.Set(code)
	a.roomBusy.Set(true)
	go func() {
		joined, err := a.room.JoinRoom(context.Background(), srvURL, code, nick, avatar)
		a.postMain(func() {
			a.roomBusy.Set(false)
			if err != nil {
				a.roomErrMsg.Set(err.Error())
				return
			}
			a.roomCodeInput.Set("")
			a.roomClipCode.Set("")
			a.roomErrMsg.Set("")
			a.showToast("已加入一起听房间：" + joined)
		})
	}()
}

// JoinRoomAction 通过 6 位房间号、邀请链接或口令加入房间。
func (a *App) JoinRoomAction() {
	if a.room == nil || a.roomBusy.Peek() {
		return
	}
	a.JoinRoomByCode(a.roomCodeInput.Peek(), false)
}

// PasteAndJoinRoomAction 从剪贴板识别房间号/邀请链接并一键加入。
func (a *App) PasteAndJoinRoomAction() {
	clip := strings.TrimSpace(mygo.Clipboard.ReadText())
	if clip == "" {
		a.showToast("剪贴板为空")
		return
	}
	if code := roomproto.ParseRoomCode(clip); code != "" {
		a.JoinRoomByCode(code, false)
		return
	}
	a.roomCodeInput.Set(clip)
	a.roomErrMsg.Set("未识别到有效的 6 位房间号或邀请链接")
}

// CopyRoomCodeAction 复制当前房间号到剪贴板。
func (a *App) CopyRoomCodeAction() {
	if a.room == nil {
		return
	}
	code := a.room.Snapshot().Code
	if code == "" {
		return
	}
	a.lastCopiedRoomCode = code
	a.roomClipCode.Set("")
	mygo.Clipboard.WriteText(code)
	a.showToast("已复制房间号：" + code)
}

// CopyRoomInviteAction 复制包含官网直达链接与房间号的中文邀请口令到剪贴板。
func (a *App) CopyRoomInviteAction() {
	if a.room == nil {
		return
	}
	code := a.room.Snapshot().Code
	if code == "" {
		return
	}
	title := ""
	if tr := a.player.Snapshot().Track; tr != nil {
		title = a.resolveTrackDisplayRaw(*tr).Title
	}
	a.lastCopiedRoomCode = code
	a.roomClipCode.Set("")
	mygo.Clipboard.WriteText(roomproto.FormatInviteText(code, title))
	a.showToast("已复制邀请链接与口令，发给好友点击或粘贴即可加入")
}

// ShareRoomInviteAction 调用系统原生分享面板发送「一起听」邀请链接与房间号。
func (a *App) ShareRoomInviteAction() {
	if a.room == nil {
		return
	}
	code := a.room.Snapshot().Code
	if code == "" {
		return
	}
	title := ""
	if tr := a.player.Snapshot().Track; tr != nil {
		title = a.resolveTrackDisplayRaw(*tr).Title
	}
	a.lastCopiedRoomCode = code
	a.roomClipCode.Set("")
	shareText := fmt.Sprintf("来 MyBilibili 一起听歌吧（房间号：%s）", code)
	if title != "" {
		shareText = fmt.Sprintf("来 MyBilibili 一起听《%s》吧（房间号：%s）", title, code)
	}
	a.ShareContent("MyBilibili 一起听邀请", shareText, roomproto.FormatInviteURL(code, title))
}

// LeaveRoomAction 退出当前一起听房间。
func (a *App) LeaveRoomAction() {
	if a.room == nil {
		return
	}
	a.room.LeaveRoom()
	a.roomErrMsg.Set("")
	a.showToast("已退出一起听房间")
}

func roomQueueSubtitle(trSubtitle, addedBy string) string {
	if strings.TrimSpace(addedBy) == "" {
		return trSubtitle
	}
	if strings.TrimSpace(trSubtitle) == "" {
		return "点歌：" + addedBy
	}
	return trSubtitle + " · 点歌：" + addedBy
}

func memberInitial(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "听"
	}
	r, _ := utf8.DecodeRuneInString(name)
	return strings.ToUpper(string(r))
}

func memberBadgeColor(id string) s.Color {
	colors := []s.Color{
		s.Hex("#FB7299"),
		s.Hex("#3B82F6"),
		s.Hex("#10B981"),
		s.Hex("#8B5CF6"),
		s.Hex("#F59E0B"),
		s.Hex("#06B6D4"),
	}
	var sum int
	for i := 0; i < len(id); i++ {
		sum += int(id[i])
	}
	return colors[sum%len(colors)]
}

// renderDesktopRoomButton 渲染桌面端底部播控栏或全屏播放页顶栏的「一起听」入口。
func (a *App) renderDesktopRoomButton(darkOverlay bool) {
	keyPrefix := "bar-room"
	if darkOverlay {
		keyPrefix = "np-room"
	}
	ui.Dynamic(func() {
		a.roomVer.Get()
		var rSnap room.Snapshot
		if a.room != nil {
			rSnap = a.room.Snapshot()
		}
		if !rSnap.Active() {
			if darkOverlay {
				iconButton(iconListenTogether, 16, colorWhite.Alpha(0.76), "一起听歌").Key(keyPrefix).OnClick(func() {
					a.OpenRoomModal()
				})
				return
			}
			iconButtonDyn(
				func() *ui.SVG { return iconListenTogether },
				16,
				func() s.Color {
					if a.roomModalOpen.Get() {
						return a.palette().Accent
					}
					return a.palette().TextSecondary
				},
				func() string { return "一起听歌" },
			).Key(keyPrefix).OnClick(func() {
				a.OpenRoomModal()
			})
			return
		}

		label := fmt.Sprintf("一起听 · %d人", len(rSnap.Members))
		if rSnap.Status == room.StatusReconnecting {
			label = "重连中…"
		}
		if darkOverlay {
			glassPill(label, "查看或管理一起听房间", true, func() {
				a.OpenRoomModal()
			}).Key(keyPrefix)
			return
		}
		pal := a.palette()
		btn := ui.ButtonBase().Key(keyPrefix).Role(ui.RoleButton).Label("一起听房间：" + rSnap.Code).Tooltip("查看或管理一起听房间").Style(
			s.Height(26),
			s.Padding(0, 9),
			s.Radius(13),
			s.HitSlop(4, 2),
			s.Align(s.Center),
			s.Gap(5),
			s.Cursor(s.CursorPointer),
			s.Background(pal.Accent.Alpha(0.16)),
			s.Hover(s.Background(pal.Accent.Alpha(0.24))),
		).FocusRing(false)
		btn.Children(func() {
			ui.Icon(iconListenTogether).Style(s.Width(13), s.Height(13), s.TextColor(pal.Accent))
			ui.Text(label).Style(
				s.FontSize(11.5),
				s.FontWeight(600),
				s.FontFeatures("tnum"),
				s.TextColor(pal.Accent),
				s.NoWrap(true),
			)
		})
		btn.OnClick(func() {
			a.OpenRoomModal()
		})
	})
}

// renderMobileRoomButton 渲染移动端全屏播放页辅助操作行的「一起听」入口。
func (a *App) renderMobileRoomButton(textSub, accent s.Color) {
	ui.Dynamic(func() {
		a.roomVer.Get()
		var rSnap room.Snapshot
		if a.room != nil {
			rSnap = a.room.Snapshot()
		}
		if !rSnap.Active() {
			mobCircleIconBtn(iconListenTogether, 18, 32, textSub, s.Transparent, "一起听歌").Key("mob-np-room").OnClick(func() {
				a.OpenRoomModal()
			})
			return
		}
		lbl := fmt.Sprintf("%d人", len(rSnap.Members))
		if rSnap.Status == room.StatusReconnecting {
			lbl = "重连"
		}
		mobCompactPill(iconListenTogether, lbl, accent.Alpha(0.22), colorWhite).Key("mob-np-room").OnClick(func() {
			a.OpenRoomModal()
		})
	})
}

// renderDesktopRoomModal 桌面端「一起听」居中弹窗（支持建房、口令进房、模式切换与成员管理）。
func (a *App) renderDesktopRoomModal() {
	c := ui.Current()
	ui.DialogBase(a.roomModalOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(tokOverlay))

		cardAttrs := []s.Attr{
			s.Width(func() float32 {
				winW := c.Size().Get().Width
				if winW > 0 && winW-32 < 448 {
					return max(float32(300), winW-32)
				}
				return 448
			}),
			s.Padding(20),
			s.Gap(14),
			deskCard16,
			s.Shadow(s.BoxShadow{X: 0, Y: 20, Blur: 56, Spread: -8, Color: s.RGBA(0, 0, 0, 0.34)}),
		}
		if !a.isHeadless {
			cardAttrs = append(cardAttrs,
				s.Enter(s.Y(14), s.Scale(0.96), s.Opacity(0.45)),
				s.Exit(s.Y(10), s.Scale(0.96), s.Opacity(0)),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Spring: vaulSheetSpring}, Pose: true, Opacity: true}),
			)
		}
		panel.Key("desk-room-card").Style(cardAttrs...)

		// 标题栏
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Icon(iconListenTogether).Style(s.Width(18), s.Height(18), s.TextColor(tokAccent))
				ui.Text("一起听").Style(s.FontSize(16), s.FontWeight(700), s.TextColor(tokText))
				ui.Dynamic(func() {
					a.roomVer.Get()
					if a.room == nil {
						return
					}
					rSnap := a.room.Snapshot()
					if !rSnap.Active() {
						return
					}
					bg := s.Hex("#10B981").Alpha(0.16)
					fg := s.Hex("#10B981")
					lbl := "已连接"
					if rSnap.Status == room.StatusReconnecting {
						bg = s.Hex("#F59E0B").Alpha(0.18)
						fg = s.Hex("#F59E0B")
						lbl = fmt.Sprintf("重连中 (%d)", rSnap.ReconnectAttempt)
					}
					ui.Box().Style(s.Padding(2, 8), s.Radius(10), s.Background(bg)).Children(func() {
						ui.Text(lbl).Style(s.FontSize(11), s.FontWeight(600), s.TextColor(fg), s.NoWrap(true))
					})
				})
			})
			iconButtonDyn(
				func() *ui.SVG { return iconClose },
				15,
				func() s.Color { return a.palette().TextSecondary },
				func() string { return "关闭" },
			).Key("room-close").Style(s.Margin(0, -6, 0, 0)).OnClick(func() {
				a.CloseRoomModal()
			})
		})

		isActive := ui.NewMemo(func() bool {
			a.roomVer.Get()
			return a.room != nil && a.room.Snapshot().Active()
		})

		ui.DynamicOn(isActive.Get, func(active bool) {
			if !active {
				a.renderDesktopRoomLobbyBody()
				return
			}
			a.renderDesktopRoomActiveBody()
		})
	})
}

func (a *App) renderDesktopRoomLobbyBody() {
	ui.Text("与好友跨端同步播控与队列，MV 各自独立。").Style(
		s.FontSize(12.5),
		s.TextColor(tokTextMuted),
	)

	// 剪贴板识别到房间号时的一键直达横幅
	ui.Show(func() bool { return a.roomClipCode.Get() != "" }, func() {
		ui.Row().Key("room-clip-banner").Style(
			s.Width(s.Fill),
			s.Padding(10, 12),
			s.Radius(12),
			s.Background(func() s.Color { return a.palette().Accent.Alpha(0.11) }),
			s.BorderWidth(1),
			s.BorderColor(func() s.Color { return a.palette().Accent.Alpha(0.28) }),
			s.Justify(s.SpaceBetween),
			s.Align(s.Center),
			s.Gap(10),
		).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Grow(1), s.MinWidth(0)).Children(func() {
				ui.Icon(iconListenTogether).Style(s.Width(16), s.Height(16), s.TextColor(tokAccent), s.NoShrink(true))
				ui.Column().Style(s.Gap(1), s.MinWidth(0)).Children(func() {
					ui.Text("检测到剪贴板房间").Style(s.FontSize(11), s.TextColor(tokTextMuted), s.NoWrap(true))
					ui.Text(func() string { return a.roomClipCode.Get() }).Key("room-clip-code").Selectable().Style(
						s.FontSize(15),
						s.FontWeight(800),
						s.LetterSpacing(1.5),
						s.FontFeatures("tnum"),
						s.TextColor(tokAccent),
						s.NoWrap(true),
					)
				})
			})
			ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.PrimaryButton("一键加入").Key("room-clip-join").Disabled(a.roomBusy.Get).OnClick(func() {
					a.JoinRoomByCode(a.roomClipCode.Peek(), false)
				})
				iconButtonDyn(
					func() *ui.SVG { return iconClose },
					14,
					func() s.Color { return a.palette().TextMuted },
					func() string { return "忽略剪贴板房间" },
				).Key("room-clip-dismiss").OnClick(func() {
					a.roomClipCode.Set("")
				})
			})
		})
	})

	// 加入房间卡片（次级操作按钮，避免与创建主按钮形成多主 CTA 竞争）
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Gap(10),
		s.Radius(12),
		s.Background(func() s.Color { return a.palette().Canvas }),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			ui.Text("加入已有房间").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(tokText))
			ui.Text("支持房号、链接或口令").Style(s.FontSize(11.5), s.TextColor(tokTextMuted))
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			codeInp := ui.TextInput(a.roomCodeInput).Placeholder("输入 6 位房间号或链接").OnSubmit(func() {
				a.JoinRoomAction()
			})
			codeInp.Key("room-code-input").Label("房间号或邀请口令").Style(s.Grow(1))
			ui.Button("粘贴并加入").Key("room-paste-btn").Disabled(a.roomBusy.Get).OnClick(func() {
				a.PasteAndJoinRoomAction()
			})
			ui.Button(func() string {
				if a.roomBusy.Get() {
					return "连接中…"
				}
				return "加入"
			}).Key("room-join-btn").Disabled(a.roomBusy.Get).OnClick(func() {
				a.JoinRoomAction()
			})
		})
	})

	// 创建房间卡片（直接放置分段器在 Canvas 子卡上，消除多余外框套娃）
	ui.Column().Style(
		s.Width(s.Fill),
		s.Padding(12, 14),
		s.Gap(10),
		s.Radius(12),
		s.Background(func() s.Color { return a.palette().Canvas }),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text("创建新房间").Style(s.FontSize(13), s.FontWeight(700), s.TextColor(tokText))
			deskSpringSegmented(
				"room-create-mode",
				[]string{"自由共控", "房主主控"},
				a.roomCreateMode.Get,
				a.palette,
				false,
				func(i int) { a.roomCreateMode.Set(i) },
				"全员均可切歌、暂停、拖进度与点歌",
				"仅房主可播控，听众可点歌加入共享队列",
			).Style(s.Width(176))
		})
		ui.Text(func() string {
			if a.roomCreateMode.Get() == 1 {
				return "仅房主可播控，其他成员可自由点歌加入队列。"
			}
			return "房内所有成员均可自由点歌、切歌、暂停与调整进度。"
		}).Style(s.FontSize(12), s.TextColor(tokTextMuted))
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
			hasClip := ui.NewMemo(func() bool { return a.roomClipCode.Get() != "" })
			ui.DynamicOn(hasClip.Get, func(clipShown bool) {
				lbl := func() string {
					if a.roomBusy.Get() {
						return "正在创建…"
					}
					return "创建并开始一起听"
				}
				if clipShown {
					ui.Button(lbl).Key("room-create-btn").Disabled(a.roomBusy.Get).OnClick(func() {
						a.CreateRoomAction()
					})
					return
				}
				ui.PrimaryButton(lbl).Key("room-create-btn").Disabled(a.roomBusy.Get).OnClick(func() {
					a.CreateRoomAction()
				})
			})
		})
	})

	// 底部轻量化昵称栏（默认折叠，按需展开编辑）
	ui.DynamicOn(a.roomEditNick.Get, func(editing bool) {
		if !editing {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Padding(2, 2, 0, 2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
					ui.Text("当前昵称").Style(s.FontSize(12), s.TextColor(tokTextMuted), s.NoWrap(true))
					ui.Text(func() string {
						a.roomNickInput.Get()
						a.roomVer.Get()
						a.accountVer.Get()
						nick, _ := a.effectiveRoomProfile()
						return nick
					}).Key("room-nick-preview").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(tokTextSecondary), s.SingleLine(true))
				})
				ui.Button("修改昵称").Key("room-edit-nick-btn").OnClick(func() {
					a.roomEditNick.Set(true)
				})
			})
			return
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text("我的昵称").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(tokTextSecondary), s.Width(60), s.NoWrap(true))
			nickInp := ui.TextInput(a.roomNickInput).Placeholder("留空默认使用 B 站昵称").OnSubmit(func() {
				a.SaveRoomSettings()
			})
			nickInp.Key("room-nick-input").Label("我的昵称").Style(s.Grow(1))
			ui.Button("完成").Key("room-save-nick-btn").OnClick(func() {
				a.SaveRoomSettings()
			})
		})
	})

	// 错误提示
	ui.Show(func() bool { return a.roomErrMsg.Get() != "" }, func() {
		ui.Text(func() string { return a.roomErrMsg.Get() }).Style(
			s.FontSize(12),
			s.TextColor(tokDanger),
		)
	})
}

func (a *App) renderDesktopRoomActiveBody() {
	ui.Dynamic(func() {
		a.roomVer.Get()
		pal := a.palette()
		if a.room == nil {
			return
		}
		rSnap := a.room.Snapshot()

		// 房间号与邀请操作横幅
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(14, 16),
			s.Radius(12),
			s.Background(pal.SurfaceRaised),
			s.Gap(10),
		).Children(func() {
			ui.Column().Style(s.Gap(2)).Children(func() {
				ui.Text("房间号").Style(s.FontSize(11.5), s.TextColor(pal.TextMuted))
				ui.Text(rSnap.Code).Key("room-active-code").Selectable().Style(
					s.FontSize(22),
					s.FontWeight(800),
					s.LetterSpacing(2.5),
					s.FontFeatures("tnum"),
					s.TextColor(pal.Accent),
					s.NoWrap(true),
				)
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center), s.Wrap(true)).Children(func() {
				ui.Button("复制房间号").Key("room-copy-code").OnClick(func() {
					a.CopyRoomCodeAction()
				})
				ui.PrimaryButton("复制邀请口令").Key("room-copy-invite").OnClick(func() {
					a.CopyRoomInviteAction()
				})
				if nativeShareSupported {
					ui.Button("系统分享").Key("room-share-invite").OnClick(func() {
						a.ShareRoomInviteAction()
					})
				}
			})
		})

		// 权限模式区
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text("播控模式").Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text))
				desc := "全员均可点歌与播控"
				if rSnap.ControlMode == roomproto.ControlModeHost {
					if rSnap.IsHost {
						desc = "仅你可播控，其他成员可点歌加入队列"
					} else {
						desc = "房主控播中，你仍可自由点歌加入队列"
					}
				}
				ui.Text(desc).Style(s.FontSize(11.5), s.TextColor(pal.TextMuted))
			})
			if rSnap.IsHost {
				deskSpringSegmented(
					"room-live-mode",
					[]string{"自由共控", "房主主控"},
					func() int {
						a.roomVer.Get()
						if a.room != nil && a.room.Snapshot().ControlMode == roomproto.ControlModeHost {
							return 1
						}
						return 0
					},
					a.palette,
					false,
					func(i int) {
						if i == 1 {
							a.room.SetControlMode(roomproto.ControlModeHost)
						} else {
							a.room.SetControlMode(roomproto.ControlModeFree)
						}
					},
					"全员均可播控与点歌",
					"仅房主播控，听众可点歌",
				).Style(s.Width(176))
			} else {
				ui.Box().Style(s.Padding(4, 10), s.Radius(10), s.Background(pal.SurfaceRaised)).Children(func() {
					ui.Text(rSnap.ControlMode.Label()).Style(s.FontSize(12), s.FontWeight(600), s.TextColor(pal.TextSecondary), s.NoWrap(true))
				})
			}
		})

		// 成员列表
		ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
			ui.Text(fmt.Sprintf("在线成员 (%d/%d)", len(rSnap.Members), rSnap.MaxMembers)).Style(
				s.FontSize(12.5),
				s.FontWeight(600),
				s.TextColor(pal.TextSecondary),
			)
			ui.ScrollView().Key("desk-room-members").Style(
				s.Width(s.Fill),
				s.MaxHeight(196),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					for _, mem := range rSnap.Members {
						m := mem
						isMe := m.ID == rSnap.MemberID
						ui.Row().Key("room-mem-"+m.ID).Style(
							s.Width(s.Fill),
							s.Padding(8, 10),
							s.Radius(10),
							s.Background(pal.SurfaceRaised),
							s.Justify(s.SpaceBetween),
							s.Align(s.Center),
							s.Gap(10),
						).Children(func() {
							ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
								a.renderRoomAvatar(m, 30)
								ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(6)).Children(func() {
									name := m.Nickname
									if isMe {
										name += " (我)"
									}
									ui.Text(name).Style(s.FontSize(13), s.FontWeight(600), s.TextColor(pal.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
									if m.IsHost {
										ui.Row().Style(s.Padding(2, 6), s.Radius(6), s.Background(s.Hex("#F59E0B").Alpha(0.18)), s.Align(s.Center), s.Gap(3), s.NoShrink(true)).Children(func() {
											ui.Icon(iconCrown).Style(s.Width(11), s.Height(11), s.TextColor(s.Hex("#F59E0B")))
											ui.Text("房主").Style(s.FontSize(10.5), s.FontWeight(700), s.TextColor(s.Hex("#F59E0B")), s.NoWrap(true))
										})
									}
								})
							})
							if rSnap.IsHost && !isMe {
								ui.Button("设为房主").Key("room-transfer-"+m.ID).Style(s.NoShrink(true)).OnClick(func() {
									a.room.TransferHost(m.ID)
								})
							}
						})
					}
				})
			})
		})

		// 底部操作栏
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
			if rSnap.Status == room.StatusReconnecting {
				ui.Button("立即重连").Key("room-retry-btn").OnClick(func() {
					a.room.ReconnectNow()
				})
			} else {
				ui.Box()
			}
			leaveBtn := ui.ButtonBase().Key("room-leave-btn").Role(ui.RoleButton).Label("退出房间").Style(
				s.Height(32),
				s.Padding(0, 12),
				s.Radius(8),
				s.Background(pal.Danger.Alpha(0.14)),
				s.Hover(s.Background(pal.Danger.Alpha(0.22))),
				s.Align(s.Center),
				s.Gap(5),
				s.Cursor(s.CursorPointer),
			).FocusRing(false)
			leaveBtn.Children(func() {
				ui.Icon(iconLogOut).Style(s.Width(14), s.Height(14), s.TextColor(pal.Danger))
				ui.Text("退出房间").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(pal.Danger), s.NoWrap(true))
			})
			leaveBtn.OnClick(func() {
				a.LeaveRoomAction()
			})
		})
	})
}

func (a *App) renderRoomAvatar(m roomproto.Member, size float32) {
	renderFallback := func() {
		ui.Box().Style(
			s.Width(size),
			s.Height(size),
			s.Radius(size/2),
			s.Background(memberBadgeColor(m.ID)),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.NoShrink(true),
		).Children(func() {
			ui.Text(memberInitial(m.Nickname)).Style(
				s.FontSize(size*0.44),
				s.FontWeight(700),
				s.TextColor(colorWhite),
				s.NoWrap(true),
			)
		})
	}
	avatarURL := strings.TrimSpace(m.AvatarURL)
	if avatarURL == "" {
		renderFallback()
		return
	}
	ui.DynamicOn(func() *ui.Bitmap {
		a.avatarVer.Get()
		return a.getCommentAvatar(avatarURL)
	}, func(bmp *ui.Bitmap) {
		if bmp != nil {
			ui.Image(bmp).Fit(ui.Cover).Style(
				s.Width(size),
				s.Height(size),
				s.Radius(size/2),
				s.NoShrink(true),
			)
			return
		}
		renderFallback()
	})
}

func (a *App) mobileRoomPalette() mobilePalette {
	return mobilePaletteFor(a.darkMode.Get() || a.nowPlayingOpen.Get())
}

// renderMobileRoomSheet 移动端 Vaul 跟手底部抽屉（一起听创建/加入与房内管理）。
func (a *App) renderMobileRoomSheet() {
	c := ui.Current()
	a.renderMobileBottomSheet(
		"mob-room",
		func() string {
			a.roomVer.Get()
			if a.room != nil && a.room.Snapshot().Active() {
				rSnap := a.room.Snapshot()
				return fmt.Sprintf("一起听 · %d/%d人", len(rSnap.Members), rSnap.MaxMembers)
			}
			return "一起听"
		},
		"关闭",
		0.82,
		a.mobileRoomPalette,
		func() { a.CloseRoomModal() },
		func() {
			ui.ScrollView().Key("mob-room-body-scroll").KeyboardDismiss().Style(
				s.Width(s.Fill),
				s.MaxHeight(func() s.Length {
					h := c.Size().Get().Height
					if h <= 0 {
						h = 844
					}
					return s.Px(max(float32(180), h*0.82-116))
				}),
			).Children(func() {
				isActive := ui.NewMemo(func() bool {
					a.roomVer.Get()
					return a.room != nil && a.room.Snapshot().Active()
				})
				ui.DynamicOn(isActive.Get, func(active bool) {
					if !active {
						a.renderMobileRoomLobbyBody()
						return
					}
					a.renderMobileRoomActiveBody()
				})
			})
		},
	)
}

func (a *App) renderMobileRoomLobbyBody() {
	c := ui.Current()
	ui.Dynamic(func() {
		mp := a.mobileRoomPalette()
		busy := a.roomBusy.Get()
		errMsg := a.roomErrMsg.Get()
		clipCode := a.roomClipCode.Get()
		editingNick := a.roomEditNick.Get()
		joinLbl := "加入房间"
		createLbl := "创建并开始一起听"
		if busy {
			joinLbl = "连接中…"
			createLbl = "正在创建…"
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			ui.Text("同步播控与队列，MV 各自独立。").Style(s.FontSize(12.5), s.TextColor(mp.TextSub))

			// 剪贴板识别到房间号时的一键直达横幅
			if clipCode != "" {
				ui.Row().Key("mob-room-clip-banner").Style(
					s.Width(s.Fill),
					s.Padding(10, 12),
					s.Radius(14),
					s.Background(mp.Accent.Alpha(0.14)),
					s.BorderWidth(1),
					s.BorderColor(mp.Accent.Alpha(0.32)),
					s.Justify(s.SpaceBetween),
					s.Align(s.Center),
					s.Gap(8),
				).Children(func() {
					ui.Column().Style(s.Gap(1), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text("检测到剪贴板房间").Style(s.FontSize(11), s.TextColor(mp.TextSub))
						ui.Text(clipCode).Key("mob-room-clip-code").Selectable().Style(
							s.FontSize(16),
							s.FontWeight(800),
							s.LetterSpacing(1.6),
							s.FontFeatures("tnum"),
							s.TextColor(mp.Accent),
						)
					})
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						mobActionPill(nil, "一键加入", mp.Accent, colorWhite, 32).Key("mob-room-clip-join").OnClick(func() {
							a.JoinRoomByCode(clipCode, false)
						})
						mobCircleIconBtn(iconClose, 13, 28, mp.TextSub, mp.Surface, "忽略剪贴板房间").Key("mob-room-clip-dismiss").OnClick(func() {
							a.roomClipCode.Set("")
						})
					})
				})
			}

			// 加入房间
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(14), s.Background(mp.Canvas), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					ui.Text("加入已有房间").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(mp.Text))
					ui.Text("房号 / 链接 / 口令").Style(s.FontSize(11.5), s.TextColor(mp.TextMuted))
				})
				ui.Row().Style(
					s.Width(s.Fill),
					s.Height(42),
					s.Padding(0, 12),
					s.Radius(12),
					s.Background(mp.Surface),
					s.BorderWidth(1),
					s.BorderColor(mp.TextMuted.Alpha(0.28)),
					s.Align(s.Center),
				).Children(func() {
					codeInp := ui.TextInputBase(a.roomCodeInput).Placeholder("输入 6 位房间号、链接或口令").OnSubmit(func() {
						c.Blur()
						a.JoinRoomAction()
					})
					codeInp.Key("mob-room-code").FocusRing(false).Style(
						s.FontSize(14),
						s.TextColor(mp.Text),
						s.Grow(1),
						s.MinWidth(0),
					)
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					mobActionPill(iconClipboard, "粘贴并加入", mp.SurfaceRaised, mp.Text, 36).Key("mob-room-paste").Style(s.Grow(1)).OnClick(func() {
						c.Blur()
						a.PasteAndJoinRoomAction()
					})
					mobActionPill(nil, joinLbl, mp.AccentSoft, mp.Accent, 36).Key("mob-room-join").Style(s.Grow(1)).OnClick(func() {
						c.Blur()
						a.JoinRoomAction()
					})
				})
			})

			// 创建房间（Canvas 子卡直接承托分段器，移除外层套娃）
			ui.Column().Style(s.Width(s.Fill), s.Padding(12, 14), s.Radius(14), s.Background(mp.Canvas), s.Gap(10)).Children(func() {
				ui.Text("创建新房间").Style(s.FontSize(13.5), s.FontWeight(700), s.TextColor(mp.Text))
				mobSegmentedControl(
					"mob-room-create-mode",
					[]string{"自由共控", "房主主控"},
					a.roomCreateMode.Get,
					a.mobileRoomPalette,
					func(i int) { a.roomCreateMode.Set(i) },
				)
				createBg, createFg := mp.Accent, colorWhite
				if clipCode != "" {
					createBg, createFg = mp.SurfaceRaised, mp.Text
				}
				mobActionPill(iconListenTogether, createLbl, createBg, createFg, 40).Key("mob-room-create").Style(s.Width(s.Fill)).OnClick(func() {
					c.Blur()
					a.CreateRoomAction()
				})
			})

			// 底部轻量化昵称栏（默认折叠，按需修改）
			if !editingNick {
				ui.Row().Style(
					s.Width(s.Fill),
					s.Padding(8, 12),
					s.Radius(12),
					s.Background(mp.SurfaceRaised),
					s.Justify(s.SpaceBetween),
					s.Align(s.Center),
					s.Gap(8),
				).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1), s.MinWidth(0)).Children(func() {
						ui.Text("当前昵称").Style(s.FontSize(12), s.TextColor(mp.TextMuted), s.NoWrap(true))
						ui.Text(func() string {
							a.roomNickInput.Get()
							a.roomVer.Get()
							a.accountVer.Get()
							nick, _ := a.effectiveRoomProfile()
							return nick
						}).Key("mob-room-nick-preview").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(mp.Text), s.SingleLine(true))
					})
					mobActionPill(nil, "修改昵称", mp.Surface, mp.TextSub, 28).Key("mob-room-edit-nick").OnClick(func() {
						a.roomEditNick.Set(true)
					})
				})
			} else {
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(12), s.Background(mp.SurfaceRaised), s.Gap(8)).Children(func() {
					ui.Text("房内昵称").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(mp.TextMuted))
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
						ui.Row().Style(
							s.Grow(1),
							s.MinWidth(0),
							s.Height(38),
							s.Padding(0, 12),
							s.Radius(10),
							s.Background(mp.Surface),
							s.BorderWidth(1),
							s.BorderColor(mp.TextMuted.Alpha(0.28)),
							s.Align(s.Center),
						).Children(func() {
							nickInp := ui.TextInputBase(a.roomNickInput).Placeholder("留空默认使用 B 站昵称").OnSubmit(func() {
								c.Blur()
								a.SaveRoomSettings()
							})
							nickInp.Key("mob-room-nick").FocusRing(false).Style(
								s.FontSize(13.5),
								s.TextColor(mp.Text),
								s.Grow(1),
								s.MinWidth(0),
							)
						})
						mobActionPill(nil, "完成", mp.Accent, colorWhite, 38).Key("mob-room-save-nick").OnClick(func() {
							c.Blur()
							a.SaveRoomSettings()
						})
					})
				})
			}

			if errMsg != "" {
				ui.Text(errMsg).Style(s.FontSize(12), s.TextColor(mp.Danger))
			}
		})
	})
}

func (a *App) renderMobileRoomActiveBody() {
	ui.Dynamic(func() {
		a.roomVer.Get()
		mp := a.mobileRoomPalette()
		if a.room == nil {
			return
		}
		rSnap := a.room.Snapshot()

		ui.Column().Style(s.Width(s.Fill), s.Gap(12)).Children(func() {
			// 房间号卡片
			ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), s.Radius(14), s.Background(mp.SurfaceRaised), s.Gap(10)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center)).Children(func() {
					ui.Column().Style(s.Gap(2)).Children(func() {
						ui.Text("房间号").Style(s.FontSize(11.5), s.TextColor(mp.TextMuted))
						ui.Text(rSnap.Code).Key("mob-room-active-code").Selectable().Style(
							s.FontSize(22),
							s.FontWeight(800),
							s.LetterSpacing(2.5),
							s.FontFeatures("tnum"),
							s.TextColor(mp.Accent),
						)
					})
					statusLbl := "已连接"
					statusColor := s.Hex("#10B981")
					if rSnap.Status == room.StatusReconnecting {
						statusLbl = "重连中…"
						statusColor = s.Hex("#F59E0B")
					}
					ui.Box().Style(s.Padding(4, 10), s.Radius(12), s.Background(statusColor.Alpha(0.16))).Children(func() {
						ui.Text(statusLbl).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(statusColor), s.NoWrap(true))
					})
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
					mobActionPill(iconCopy, "复制房间号", mp.Surface, mp.Text, 34).Key("mob-room-copy-code").Style(s.Grow(1)).OnClick(func() {
						a.CopyRoomCodeAction()
					})
					mobActionPill(nil, "复制邀请口令", mp.Accent, colorWhite, 34).Key("mob-room-copy-invite").Style(s.Grow(1)).OnClick(func() {
						a.CopyRoomInviteAction()
					})
				})
				if nativeShareSupported {
					mobActionPill(iconShare, "系统分享", mp.Surface, mp.Text, 34).Key("mob-room-share-invite").Style(s.Width(s.Fill)).OnClick(func() {
						a.ShareRoomInviteAction()
					})
				}
			})

			// 播控模式
			if rSnap.IsHost {
				ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
					ui.Text("播控模式").Style(s.FontSize(12), s.FontWeight(600), s.TextColor(mp.TextMuted))
					mobSegmentedControl(
						"mob-room-live-mode",
						[]string{"自由共控", "房主主控"},
						func() int {
							a.roomVer.Get()
							if a.room != nil && a.room.Snapshot().ControlMode == roomproto.ControlModeHost {
								return 1
							}
							return 0
						},
						a.mobileRoomPalette,
						func(i int) {
							if runtime.GOOS == "android" || runtime.GOOS == "ios" {
								mygo.Haptics.Selection()
							}
							if i == 1 {
								a.room.SetControlMode(roomproto.ControlModeHost)
							} else {
								a.room.SetControlMode(roomproto.ControlModeFree)
							}
						},
					)
				})
			} else {
				hint := "自由共控：所有人可点歌和播控"
				if rSnap.ControlMode == roomproto.ControlModeHost {
					hint = "房主主控：仅房主播控，你仍可自由点歌"
				}
				ui.Box().Style(s.Width(s.Fill), s.Padding(10, 12), s.Radius(12), s.Background(mp.SurfaceRaised)).Children(func() {
					ui.Text(hint).Style(s.FontSize(12.5), s.TextColor(mp.TextSub))
				})
			}

			// 成员列表（外层抽屉已包裹统一 ScrollView，避免嵌套滚动冲突）
			ui.Column().Key("mob-room-members").Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				for _, mem := range rSnap.Members {
					m := mem
					isMe := m.ID == rSnap.MemberID
					ui.Row().Key("mob-room-mem-"+m.ID).Style(
						s.Width(s.Fill),
						s.Padding(8, 10),
						s.Radius(12),
						s.Background(mp.SurfaceRaised),
						s.Justify(s.SpaceBetween),
						s.Align(s.Center),
						s.Gap(8),
					).Children(func() {
						ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(10)).Children(func() {
							a.renderRoomAvatar(m, 30)
							name := m.Nickname
							if isMe {
								name += " (我)"
							}
							ui.Text(name).Style(s.FontSize(13.5), s.FontWeight(600), s.TextColor(mp.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
							if m.IsHost {
								ui.Box().Style(s.Padding(2, 6), s.Radius(6), s.Background(s.Hex("#F59E0B").Alpha(0.18)), s.NoShrink(true)).Children(func() {
									ui.Text("房主").Style(s.FontSize(10.5), s.FontWeight(700), s.TextColor(s.Hex("#F59E0B")), s.NoWrap(true))
								})
							}
						})
						if rSnap.IsHost && !isMe {
							mobActionPill(nil, "设为房主", mp.Surface, mp.Text, 28).Key("mob-room-transfer-"+m.ID).Style(s.NoShrink(true)).OnClick(func() {
								a.room.TransferHost(m.ID)
							})
						}
					})
				}
			})

			// 退出/重连按钮
			ui.Row().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				if rSnap.Status == room.StatusReconnecting {
					mobActionPill(iconRefresh, "立即重连", mp.SurfaceRaised, mp.Text, 38).Key("mob-room-retry").Style(s.Grow(1)).OnClick(func() {
						a.room.ReconnectNow()
					})
				}
				mobActionPill(iconLogOut, "退出房间", mp.Danger.Alpha(0.16), mp.Danger, 38).Key("mob-room-leave").Style(s.Grow(1)).OnClick(func() {
					a.LeaveRoomAction()
				})
			})
		})
	})
}

// renderRoomSettingsCard 渲染桌面端设置页「一起听」分组卡片。
func (a *App) renderRoomSettingsCard() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Text("一起听房间").Style(
			s.FontSize(12.5),
			s.FontWeight(700),
			s.TextColor(func() s.Color { return a.palette().TextMuted }),
			s.Padding(0, 0, 0, 4),
		)
		ui.Column().Style(
			s.Width(s.Fill),
			s.Padding(16, 20),
			s.Gap(12),
			deskCard16,
		).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Align(s.Center), s.Gap(12)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text("跨端同步听歌与原视频 MV").Style(s.FontSize(14), s.FontWeight(600), s.TextColor(func() s.Color { return a.palette().Text }))
					ui.Text(func() string {
						a.roomVer.Get()
						if a.room != nil && a.room.Snapshot().Active() {
							rSnap := a.room.Snapshot()
							return fmt.Sprintf("当前正在房间 %s（%d 人在线 · %s）", rSnap.Code, len(rSnap.Members), rSnap.ControlMode.Label())
						}
						return "创建房间或粘贴好友口令即可同步听歌"
					}).Style(s.FontSize(12), s.TextColor(func() s.Color { return a.palette().TextMuted }))
				})
				ui.Button("打开一起听").Key("set-room-open").OnClick(func() {
					a.OpenRoomModal()
				})
			})

			ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(func() s.Color { return a.palette().Border }))

			ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.Center)).Children(func() {
				ui.Text("默认昵称").Style(s.FontSize(12.5), s.FontWeight(500), s.TextColor(func() s.Color { return a.palette().TextSecondary }), s.Width(74), s.NoWrap(true))
				nInp := ui.TextInput(a.roomNickInput).Placeholder("留空默认使用已登录的 B 站昵称").OnSubmit(func() {
					a.SaveRoomSettings()
				})
				nInp.Key("set-room-nick").Style(s.Grow(1))
				ui.Button("保存设置").Key("set-room-save").OnClick(func() {
					a.SaveRoomSettings()
				})
			})
		})
	})
}

// renderMobileRoomSubPage 渲染移动端设置二级页「一起听房间」。
func (a *App) renderMobileRoomSubPage() {
	c := ui.Current()
	ui.Dynamic(func() {
		a.roomVer.Get()
		mp := a.mobilePalette()
		var rSnap room.Snapshot
		if a.room != nil {
			rSnap = a.room.Snapshot()
		}

		ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
			// 当前状态卡片 + 快捷入口
			ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), mobCardStyle(mp, 16), s.Gap(10)).Children(func() {
				statusTitle := "当前未加入房间"
				statusSub := "点击下方按钮创建房间，或直接粘贴好友的邀请链接加入"
				if rSnap.Active() {
					statusTitle = fmt.Sprintf("正在房间 %s 中", rSnap.Code)
					statusSub = fmt.Sprintf("%d 人在线 · %s · %s", len(rSnap.Members), rSnap.ControlMode.Label(), rSnap.Status.Label())
				}
				ui.Text(statusTitle).Style(s.FontSize(15), s.FontWeight(700), s.TextColor(mp.Text))
				ui.Text(statusSub).Style(s.FontSize(12), s.TextColor(mp.TextSub))
				mobActionPill(iconListenTogether, "打开一起听面板", mp.Accent, colorWhite, 38).Key("mob-set-room-open").Style(s.Width(s.Fill)).OnClick(func() {
					a.OpenRoomModal()
				})
			})

			// 默认昵称
			ui.Column().Style(s.Width(s.Fill), s.Padding(14, 16), mobCardStyle(mp, 16), s.Gap(8)).Children(func() {
				ui.Text("默认昵称").Style(s.FontSize(12.5), s.FontWeight(600), s.TextColor(mp.TextSub))
				nInp := ui.TextInput(a.roomNickInput).Placeholder("留空默认使用 B 站昵称").OnSubmit(func() {
					c.Blur()
					a.SaveRoomSettings()
				})
				nInp.Key("mob-set-room-nick").Style(s.Width(s.Fill))
				ui.Text("留空默认使用已登录的 B 站昵称").Style(s.FontSize(11.5), s.TextColor(mp.TextMuted))
			})
		})
	})
}
