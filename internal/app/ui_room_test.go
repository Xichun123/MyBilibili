package app

import (
	"context"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/room"
	"mybilibili/internal/roomproto"
	"mybilibili/internal/roomserver"
)

func TestDesktopAndMobileRoomModalAndLiveFlow(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	dir := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(dir, "state.json"),
		CacheDir:        filepath.Join(dir, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("New app: %v", err)
	}
	defer a.Close()

	a.roomServerURL.Set(srv.URL)
	a.roomNickInput.Set("桌面测试员")

	// 1. 桌面端渲染、打开一起听弹窗并创建房间
	desk := ui.NewTester(a.View, 1280, 800)
	defer desk.Close()
	desk.Frame()
	assertCleanReactivity(t, desk)

	if err := desk.Click("一起听歌"); err != nil {
		t.Fatalf("click 一起听歌: %v", err)
	}
	desk.Frame()
	assertCleanReactivity(t, desk)

	if !a.roomModalOpen.Peek() || !desk.HasText("创建新房间") {
		t.Fatalf("expected desktop room modal to open, open=%v texts=%q", a.roomModalOpen.Peek(), desk.Texts())
	}

	// 创建房间并等待连上本地测试 roomserver
	if err := desk.Click("创建并开始一起听"); err != nil {
		t.Fatalf("click 创建并开始一起听: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		desk.Frame()
		if a.room.Snapshot().Status == room.StatusConnected {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if a.room.Snapshot().Status != room.StatusConnected {
		t.Fatalf("expected room connected, got status=%v err=%q", a.room.Snapshot().Status, a.roomErrMsg.Peek())
	}
	code := a.room.Snapshot().Code
	desk.Frame()
	assertCleanReactivity(t, desk)

	if !desk.HasText(code) {
		t.Fatalf("expected active room code %s in modal, texts=%q", code, desk.Texts())
	}
	if !strings.Contains(roomproto.FormatInviteText(code, "晴天"), code) {
		t.Fatalf("invite text missing code")
	}

	// 切到设置页验证一起听设置卡片存在且纯净
	a.CloseRoomModal()
	a.page.Set(PageSettings)
	desk.Frame()
	assertCleanReactivity(t, desk)
	if !desk.HasText("一起听房间") || !desk.HasText("保存设置") {
		t.Fatalf("expected desktop room settings card controls")
	}

	// 2. 移动端抽屉与二级设置页验证
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("")
	mob.Frame()
	assertCleanReactivity(t, mob)
	if err := mob.Click("一起听房间"); err != nil {
		t.Fatalf("click 一起听房间: %v", err)
	}
	mob.Frame()
	assertCleanReactivity(t, mob)
	if !mob.HasText("打开一起听面板") {
		t.Fatalf("expected mobile room subpage controls, texts=%q", mob.Texts())
	}

	// 从移动端二级页打开一起听抽屉并退出房间
	if err := mob.Click("打开一起听面板"); err != nil {
		t.Fatalf("click 打开一起听面板: %v", err)
	}
	mob.Frame()
	assertCleanReactivity(t, mob)
	if !mob.HasText(code) {
		t.Fatalf("expected mobile room sheet to show active room code %s, texts=%q", code, mob.Texts())
	}
	if err := mob.Click("退出房间"); err != nil {
		t.Fatalf("click 退出房间: %v", err)
	}
	mob.Frame()
	if a.room.Snapshot().Active() {
		t.Fatalf("expected room to be disconnected after leave")
	}

	// 验证第二个房间以房主主控模式创建
	code2, err := a.room.CreateRoom(context.Background(), srv.URL, "房主2", "", roomproto.ControlModeHost)
	if err != nil {
		t.Fatalf("CreateRoom 2: %v", err)
	}
	if a.room.Snapshot().Code != code2 || a.room.Snapshot().ControlMode != roomproto.ControlModeHost {
		t.Fatalf("unexpected second room snapshot: %+v", a.room.Snapshot())
	}
	a.LeaveRoomAction()
}

func TestRoomVisualSnapshots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MYBILI_ROOM_SHOTS_DIR"))
	if outDir == "" {
		t.Skip("set MYBILI_ROOM_SHOTS_DIR to render visual audit screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	savePNG := func(tt *ui.Tester, name string) {
		t.Helper()
		tt.Frame()
		img := tt.Image()
		f, err := os.Create(filepath.Join(outDir, name+".png"))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 16})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	dir := t.TempDir()
	a, err := New(Options{StatePath: filepath.Join(dir, "s1.json"), CacheDir: filepath.Join(dir, "c1"), Headless: true, SkipAutoRefresh: true})
	if err != nil {
		t.Fatalf("New a: %v", err)
	}
	defer a.Close()
	b, err := New(Options{StatePath: filepath.Join(dir, "s2.json"), CacheDir: filepath.Join(dir, "c2"), Headless: true, SkipAutoRefresh: true})
	if err != nil {
		t.Fatalf("New b: %v", err)
	}
	defer b.Close()

	a.roomServerURL.Set(srv.URL)
	a.roomNickInput.Set("小明")

	// Desktop Lobby (Dark)
	desk := ui.NewTester(a.View, 1280, 800)
	defer desk.Close()
	a.OpenRoomModal()
	savePNG(desk, "01-desk-room-lobby-dark")

	// Create room + join 2nd member
	code, err := a.room.CreateRoom(context.Background(), srv.URL, "小明", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, err := b.room.JoinRoom(context.Background(), srv.URL, code, "小红", ""); err != nil {
		t.Fatalf("JoinRoom: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.room.Snapshot().Members) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Desktop Active Room (Dark + Light)
	savePNG(desk, "02-desk-room-active-dark")
	a.applyThemePref("light")
	desk.Advance(400 * time.Millisecond)
	savePNG(desk, "03-desk-room-active-light")

	// Mobile Active Room (Dark) + Mobile Room Settings Subpage (Light) + Mobile Lobby (Dark)
	a.applyThemePref("dark")
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.OpenRoomModal()
	mob.Advance(600 * time.Millisecond)
	savePNG(mob, "04-mob-room-active-dark")

	a.CloseRoomModal()
	a.applyThemePref("light")
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("room")
	a.toastMsg.Set("")
	mob.Advance(700 * time.Millisecond)
	savePNG(mob, "05-mob-room-settings-light")

	a.LeaveRoomAction()
	a.applyThemePref("dark")
	a.toastMsg.Set("")
	a.OpenRoomModal()
	mob.Advance(600 * time.Millisecond)
	savePNG(mob, "06-mob-room-lobby-dark")
}
