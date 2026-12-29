package app

import (
	"context"
	"image"
	"image/color"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/comments"
	"mybilibili/internal/room"
	"mybilibili/internal/roomproto"
	"mybilibili/internal/roomserver"
)

func TestRoomCreateJoinAndLeaveFlow(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	a := newTestApp(t)
	a.roomServerOverride = srv.URL
	a.roomNickInput.Set("桌面测试员")

	desk := ui.NewTester(a.View, 1280, 800)
	defer desk.Close()
	desk.Frame()

	if err := desk.Click("一起听歌"); err != nil {
		t.Fatalf("click 一起听歌: %v", err)
	}
	desk.Frame()
	if !a.roomModalOpen.Peek() || !desk.HasText("创建新房间") {
		t.Fatalf("expected desktop room modal open")
	}

	if err := desk.Click("创建并开始一起听"); err != nil {
		t.Fatalf("click 创建并开始一起听: %v", err)
	}
	waitCondition(t, 3*time.Second, func() bool {
		desk.Frame()
		return a.room.Snapshot().Status == room.StatusConnected
	})
	code := a.room.Snapshot().Code
	desk.Frame()
	if !desk.HasText(code) {
		t.Fatalf("expected active room code %s in modal, texts=%q", code, desk.Texts())
	}
	assertCleanReactivity(t, desk)

	// 退出房间后状态断开
	if err := desk.Click("退出房间"); err != nil {
		t.Fatalf("click 退出房间: %v", err)
	}
	desk.Frame()
	if a.room.Snapshot().Active() {
		t.Fatalf("expected room disconnected after leave")
	}

	// 房主主控模式创建
	code2, err := a.room.CreateRoom(context.Background(), srv.URL, "房主2", "", roomproto.ControlModeHost)
	if err != nil {
		t.Fatalf("CreateRoom host mode: %v", err)
	}
	if snap := a.room.Snapshot(); snap.Code != code2 || snap.ControlMode != roomproto.ControlModeHost {
		t.Fatalf("unexpected host-mode room snapshot: %+v", snap)
	}
	a.LeaveRoomAction()
}

func TestRoomJoinViaClipboardDeepLinkAndSearch(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	hostApp := newTestApp(t)
	guestApp := newTestApp(t)
	guestApp.roomServerOverride = srv.URL

	code, err := hostApp.room.CreateRoom(context.Background(), srv.URL, "房主", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}

	desk := ui.NewTester(guestApp.View, 1280, 800)
	defer desk.Close()
	desk.Frame()

	waitConnected := func(target string) {
		t.Helper()
		waitCondition(t, 3*time.Second, func() bool {
			desk.Frame()
			snap := guestApp.room.Snapshot()
			return snap.Status == room.StatusConnected && snap.Code == target
		})
	}

	// 1. 剪贴板识别横幅一键加入
	guestApp.roomClipCode.Set(code)
	guestApp.OpenRoomModal()
	desk.Frame()
	if err := desk.Click("一键加入"); err != nil {
		t.Fatalf("click 一键加入: %v", err)
	}
	waitConnected(code)
	guestApp.LeaveRoomAction()
	guestApp.CloseRoomModal()
	desk.Frame()

	// 2. Deep Link mybilibili://room/<CODE> 自动打开面板并加入房间
	if !guestApp.HandleDeepLink("mybilibili://room/" + code) {
		t.Fatalf("expected HandleDeepLink to accept room URL")
	}
	if !guestApp.roomModalOpen.Peek() {
		t.Fatalf("expected HandleDeepLink to open room modal")
	}
	waitConnected(code)
	guestApp.LeaveRoomAction()
	guestApp.CloseRoomModal()
	desk.Frame()

	// 3. 搜索框输入邀请链接直达进房；但普通 6 位英文词不误拦截
	guestApp.page.Set(PageDiscover)
	guestApp.RunSearch(roomproto.FormatInviteURL(code, "晴天"))
	waitConnected(code)
	if guestApp.page.Peek() != PageDiscover {
		t.Fatalf("invite link should not navigate to PageSearch, got %v", guestApp.page.Peek())
	}
	guestApp.LeaveRoomAction()
	guestApp.CloseRoomModal()

	guestApp.RunSearch("SUMMER")
	if guestApp.roomModalOpen.Peek() || guestApp.page.Peek() != PageSearch {
		t.Fatalf("plain 6-letter word should search normally, modal=%v page=%v", guestApp.roomModalOpen.Peek(), guestApp.page.Peek())
	}
	assertCleanReactivity(t, desk)
}

func makeTestAvatarBitmap() *ui.Bitmap {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	c := color.RGBA{R: 0xFB, G: 0x72, B: 0x99, A: 0xFF}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return ui.NewBitmap(img)
}

func TestRoomAvatarUpdateDoesNotRebuildControls(t *testing.T) {
	const avatarURL = "https://i0.hdslb.com/bfs/face/room-avatar-regression.jpg"

	for _, tc := range []struct {
		name   string
		width  float32
		height float32
	}{
		{name: "Desktop", width: 1280, height: 800},
		{name: "Mobile", width: 390, height: 844},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
			srv := httptest.NewServer(hub)
			defer srv.Close()
			defer hub.Close()

			hostApp := newTestApp(t)
			hostApp.roomServerOverride = srv.URL
			guestApp := newTestApp(t)
			guestApp.roomServerOverride = srv.URL

			code, err := hostApp.room.CreateRoom(context.Background(), srv.URL, "Ω房主", avatarURL, roomproto.ControlModeFree)
			if err != nil {
				t.Fatalf("CreateRoom: %v", err)
			}
			if _, err := guestApp.room.JoinRoom(context.Background(), srv.URL, code, "Ψ听众", ""); err != nil {
				t.Fatalf("JoinRoom: %v", err)
			}

			tt := ui.NewTester(hostApp.View, tc.width, tc.height)
			defer tt.Close()

			waitCondition(t, 3*time.Second, func() bool {
				return len(hostApp.room.Snapshot().Members) == 2
			})

			hostApp.OpenRoomModal()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			if !tt.HasText(code) {
				t.Fatalf("expected active room code %s visible, texts=%q", code, tt.Texts())
			}
			if !tt.HasExactText("Ω") || !tt.HasExactText("Ψ") {
				t.Fatalf("expected fallback avatar initials visible before bitmap load, texts=%q", tt.Texts())
			}

			leaveRect, ok := tt.Find("退出房间")
			if !ok {
				t.Fatalf("expected 退出房间 button visible, texts=%q", tt.Texts())
			}
			leavePt := ui.Point{X: leaveRect.X + leaveRect.W/2, Y: leaveRect.Y + leaveRect.H/2}

			// 1. 与当前房间成员无关的 avatarVer 递增不应重建任何节点。
			beforeUnrelated := tt.Stats()
			beforeUnrelatedRemakes := len(tt.Remakes())
			bumpSig(hostApp.avatarVer)
			tt.Frame()
			if made := tt.Stats().Made - beforeUnrelated.Made; made != 0 {
				t.Fatalf("unrelated avatarVer bump rebuilt %d node(s), remakes=%+v", made, tt.Remakes()[beforeUnrelatedRemakes:])
			}
			if remakes := tt.Remakes()[beforeUnrelatedRemakes:]; len(remakes) != 0 {
				t.Fatalf("unrelated avatarVer bump triggered remakes: %+v", remakes)
			}

			// 2. 模拟用户按下「退出房间」的瞬间异步头像下载完成并递增 avatarVer：
			// 仅更新该成员头像节点，不得重建 room-leave-btn 导致松手时点击被吞。
			tt.Press(leavePt, 0)
			tt.Frame()

			beforeLoad := tt.Stats()
			beforeLoadRemakes := len(tt.Remakes())
			normURL := comments.NormalizeAvatarURL(avatarURL)
			hostApp.avatarMu.Lock()
			hostApp.avatars[normURL] = makeTestAvatarBitmap()
			hostApp.avatarOrder = append(hostApp.avatarOrder, normURL)
			hostApp.avatarMu.Unlock()
			bumpSig(hostApp.avatarVer)
			tt.Frame()

			if tt.HasExactText("Ω") {
				t.Fatalf("expected host fallback avatar initial Ω replaced by bitmap image")
			}
			if !tt.HasExactText("Ψ") {
				t.Fatalf("expected avatar-less guest fallback initial Ψ to remain intact")
			}
			loadRemakes := tt.Remakes()[beforeLoadRemakes:]
			if len(loadRemakes) != 1 {
				t.Fatalf("expected exactly 1 local avatar remake on bitmap load, got %d: %+v", len(loadRemakes), loadRemakes)
			}
			if made := tt.Stats().Made - beforeLoad.Made; made > 2 {
				t.Fatalf("expected only local avatar node created (<=2), got Made=%d, remakes=%+v", made, loadRemakes)
			}

			// 3. 已加载头像后再次递增 avatarVer（如其他头像完成）仍不应重建任何节点。
			beforeRepeat := tt.Stats()
			bumpSig(hostApp.avatarVer)
			tt.Frame()
			if made := tt.Stats().Made - beforeRepeat.Made; made != 0 {
				t.Fatalf("subsequent avatarVer bump rebuilt %d node(s) while avatar bitmap unchanged", made)
			}

			// 4. 松开指针完成点击：「退出房间」仍必须生效，证明按钮未在 avatarVer 更新时被销毁重建。
			tt.Release(leavePt)
			tt.Frame()
			if hostApp.room.Snapshot().Active() {
				t.Fatalf("expected 退出房间 click to survive mid-press avatarVer update and leave room")
			}
			assertCleanReactivity(t, tt)
		})
	}
}
