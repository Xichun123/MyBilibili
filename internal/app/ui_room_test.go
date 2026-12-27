package app

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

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
