package app

import (
	"context"
	"fmt"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/player"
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

	a.roomServerOverride = srv.URL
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

	// 切到设置页验证一起听设置卡片存在且不再提供自定义房间服务器
	a.CloseRoomModal()
	a.page.Set(PageSettings)
	desk.Frame()
	assertCleanReactivity(t, desk)
	if !desk.HasText("一起听房间") || !desk.HasText("保存设置") {
		t.Fatalf("expected desktop room settings card controls")
	}
	if desk.HasText("房间服务器") {
		t.Fatalf("desktop room settings should not expose custom room server input")
	}

	// 2. 移动端发现页顶栏入口、抽屉与二级设置页验证
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.page.Set(PageDiscover)
	mob.Frame()
	assertCleanReactivity(t, mob)
	if !mob.HasText("1人") {
		t.Fatalf("expected mobile discover header to show active room pill, texts=%q", mob.Texts())
	}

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
	if mob.HasText("房间服务器地址") {
		t.Fatalf("mobile room settings subpage should not expose custom room server input")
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

func TestRoomDeepLinkSearchAndLobbyUX(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	dir := t.TempDir()
	hostApp, err := New(Options{StatePath: filepath.Join(dir, "h.json"), CacheDir: filepath.Join(dir, "hc"), Headless: true, SkipAutoRefresh: true})
	if err != nil {
		t.Fatalf("New host: %v", err)
	}
	defer hostApp.Close()
	guestApp, err := New(Options{StatePath: filepath.Join(dir, "g.json"), CacheDir: filepath.Join(dir, "gc"), Headless: true, SkipAutoRefresh: true})
	if err != nil {
		t.Fatalf("New guest: %v", err)
	}
	defer guestApp.Close()
	guestApp.roomServerOverride = srv.URL

	code, err := hostApp.room.CreateRoom(context.Background(), srv.URL, "房主", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}

	waitConnected := func(tt *ui.Tester, target string) {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			snap := guestApp.room.Snapshot()
			if snap.Status == room.StatusConnected && snap.Code == target {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("expected guest connected to %s, got %+v err=%q", target, guestApp.room.Snapshot(), guestApp.roomErrMsg.Peek())
	}

	desk := ui.NewTester(guestApp.View, 1280, 800)
	defer desk.Close()
	desk.Frame()

	// 1. 剪贴板识别横幅一键加入 + 昵称折叠切换
	guestApp.roomClipCode.Set(code)
	guestApp.OpenRoomModal()
	desk.Frame()
	assertCleanReactivity(t, desk)
	if !desk.HasText("检测到剪贴板房间") || !desk.HasText("粘贴并加入") || !desk.HasText("修改昵称") {
		t.Fatalf("expected clipboard banner, paste-and-join, and compact nickname row, texts=%q", desk.Texts())
	}
	if err := desk.Click("修改昵称"); err != nil {
		t.Fatalf("click 修改昵称: %v", err)
	}
	desk.Frame()
	if !desk.HasText("完成") {
		t.Fatalf("expected inline nickname editor to expand")
	}
	if err := desk.Click("完成"); err != nil {
		t.Fatalf("click 完成: %v", err)
	}
	desk.Frame()
	if err := desk.Click("一键加入"); err != nil {
		t.Fatalf("click 一键加入: %v", err)
	}
	waitConnected(desk, code)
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
	waitConnected(desk, code)
	guestApp.LeaveRoomAction()
	guestApp.CloseRoomModal()
	desk.Frame()

	// 3. 搜索框输入官网邀请链接直达进房，但普通 6 位英文词不误拦截
	guestApp.page.Set(PageDiscover)
	guestApp.RunSearch(roomproto.FormatInviteURL(code, "晴天"))
	waitConnected(desk, code)
	if guestApp.page.Peek() != PageDiscover {
		t.Fatalf("invite link should not navigate to PageSearch, got %v", guestApp.page.Peek())
	}
	guestApp.LeaveRoomAction()
	guestApp.CloseRoomModal()

	guestApp.RunSearch("SUMMER")
	if guestApp.roomModalOpen.Peek() || guestApp.page.Peek() != PageSearch {
		t.Fatalf("plain 6-letter word should search normally, modal=%v page=%v", guestApp.roomModalOpen.Peek(), guestApp.page.Peek())
	}

	// 4. 移动端无播放状态也可从发现页顶栏一键打开「一起听」
	mob := ui.NewTester(guestApp.View, 390, 844)
	defer mob.Close()
	guestApp.page.Set(PageDiscover)
	mob.Frame()
	assertCleanReactivity(t, mob)
	if err := mob.Click("打开一起听"); err != nil {
		t.Fatalf("click mobile discover room button: %v", err)
	}
	mob.Frame()
	assertCleanReactivity(t, mob)
	if !guestApp.roomModalOpen.Peek() || !mob.HasText("粘贴并加入") {
		t.Fatalf("expected mobile room lobby to open from discover header")
	}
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

	a.roomServerOverride = srv.URL
	a.roomNickInput.Set("小明")

	// 01: Desktop Lobby (Dark) with clipboard quick-join banner + compact nickname row
	desk := ui.NewTester(a.View, 1280, 800)
	defer desk.Close()
	a.roomClipCode.Set("A7K9P2")
	a.OpenRoomModal()
	savePNG(desk, "01-desk-room-lobby-dark")

	// 02: Desktop Settings (Light) verifying no custom room server input
	a.CloseRoomModal()
	a.applyThemePref("light")
	a.page.Set(PageSettings)
	desk.Advance(400 * time.Millisecond)
	desk.Scroll(ui.Point{X: 640, Y: 400}, 0, 1400)
	desk.Frame()
	savePNG(desk, "02-desk-room-settings-light")

	// Create room + join 2nd member
	a.applyThemePref("dark")
	a.page.Set(PageDiscover)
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

	// 03: Desktop Active Room (Dark)
	a.OpenRoomModal()
	desk.Advance(400 * time.Millisecond)
	savePNG(desk, "03-desk-room-active-dark")

	// 04: Mobile Discover with active room pill in top-right header
	a.CloseRoomModal()
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.page.Set(PageDiscover)
	mob.Advance(400 * time.Millisecond)
	savePNG(mob, "04-mob-discover-room-active")

	// 05: Mobile Active Room (Dark)
	a.OpenRoomModal()
	mob.Advance(600 * time.Millisecond)
	savePNG(mob, "05-mob-room-active-dark")

	// 06: Mobile Room Settings Subpage (Light) without server URL field
	a.CloseRoomModal()
	a.applyThemePref("light")
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("room")
	a.toastMsg.Set("")
	mob.Advance(700 * time.Millisecond)
	savePNG(mob, "06-mob-room-settings-light")

	// 07: Mobile Lobby (Dark) with clipboard quick-join banner + compact nickname row
	a.LeaveRoomAction()
	a.applyThemePref("dark")
	a.toastMsg.Set("")
	a.roomClipCode.Set("A7K9P2")
	a.OpenRoomModal()
	mob.Advance(600 * time.Millisecond)
	savePNG(mob, "07-mob-room-lobby-dark")
}

// TestMobileNowPlayingSecondaryBarNoOverlap 回归验证移动端播放页次级信息条：
// 当同时显示音质胶囊（192K 高品质）、多分 P 胶囊（130P 分集）、一起听人数胶囊（2人）与评论/下载/加歌单按钮时，
// 各控件在常规与窄屏下均不得互相重叠或溢出视口，且三枚胶囊高度保持一致。
func TestMobileNowPlayingSecondaryBarNoOverlap(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	bili, hlsSrv, track := newFakeBiliAndHLS(t)
	track.Title = "007. 梁静茹-没有如果"
	track.Artist = "无损音乐合集"
	track.PartTitle = "【梁静茹 无损音质全集】 130首珍藏版"
	track.TotalPages = 130

	newApp := func(sub string) *App {
		dir := filepath.Join(t.TempDir(), sub)
		a, err := New(Options{
			StatePath:       filepath.Join(dir, "state.json"),
			CacheDir:        filepath.Join(dir, "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("New app(%s): %v", sub, err)
		}
		t.Cleanup(a.Close)
		return a
	}

	a := newApp("host")
	b := newApp("guest")

	audioInst := &testFakeAudioInst{playing: true, pos: 9 * time.Second, dur: 267 * time.Second}
	a.player.Close()
	a.bili = bili
	a.hls = hlsSrv
	ctrl := player.NewController(bili, hlsSrv, &testFakeAudioBackend{inst: audioInst}, &testFakeVideoOpener{inst: &testFakeVideoInst{}}, player.NewDesktopSystemMedia(false))
	ctrl.SetCallbacks(a.onPlayerChanged, nil)
	a.player = ctrl
	a.trayPlayer = ctrl

	ctrl.PlayQueue([]bilibili.Track{track}, 0)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		snap := ctrl.Snapshot()
		if !snap.Loading && snap.AudioQuality != "" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := ctrl.Snapshot().AudioQuality; got == "" {
		t.Fatalf("expected non-empty AudioQuality after PlayQueue, snap=%+v", ctrl.Snapshot())
	}

	code, err := a.room.CreateRoom(context.Background(), srv.URL, "小明", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, err := b.room.JoinRoom(context.Background(), srv.URL, code, "小红", ""); err != nil {
		t.Fatalf("JoinRoom: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(a.room.Snapshot().Members) == 2 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if got := len(a.room.Snapshot().Members); got != 2 {
		t.Fatalf("expected 2 room members, got %d", got)
	}

	a.nowPlayingOpen.Set(true)
	bumpSig(a.playerVer)
	bumpSig(a.roomVer)

	rectsOverlap := func(x, y ui.Rect) bool {
		const eps float32 = 0.5
		return x.X < y.X+y.W-eps && x.X+x.W > y.X+eps && x.Y < y.Y+y.H-eps && x.Y+x.H > y.Y+eps
	}

	labels := []string{"切换音质", "130P 分集", "2人", "查看评论", "离线下载", "添加到歌单"}

	for _, w := range []float32{320, 360, 365, 390} {
		t.Run(fmt.Sprintf("width_%d", int(w)), func(t *testing.T) {
			tt := ui.NewTester(a.View, w, 820)
			defer tt.Close()
			tt.Frame()
			tt.Advance(400 * time.Millisecond)
			assertCleanReactivity(t, tt)

			saveVisualSnapshot(t, tt, fmt.Sprintf("mob-np-secondary-%d.png", int(w)))

			found := make(map[string]ui.Rect, len(labels))
			for _, n := range tt.Access().Nodes {
				for _, lbl := range labels {
					if n.Label == lbl {
						found[lbl] = ui.Rect{
							X: float32(n.Bounds.X),
							Y: float32(n.Bounds.Y),
							W: float32(n.Bounds.W),
							H: float32(n.Bounds.H),
						}
					}
				}
			}

			for _, lbl := range labels {
				r, ok := found[lbl]
				if !ok {
					t.Fatalf("width=%v: missing control %q, texts=%q", w, lbl, tt.Texts())
				}
				if r.W <= 0 || r.H <= 0 {
					t.Fatalf("width=%v: control %q has invalid bounds %+v", w, lbl, r)
				}
				if r.X < -0.5 || r.X+r.W > w+0.5 {
					t.Fatalf("width=%v: control %q overflows viewport [0, %v]: %+v", w, lbl, w, r)
				}
				t.Logf("width=%d %s: x=%.1f y=%.1f w=%.1f h=%.1f (right=%.1f)", int(w), lbl, r.X, r.Y, r.W, r.H, r.X+r.W)
			}

			// 所有控件两两不可重叠
			for i := 0; i < len(labels); i++ {
				for j := i + 1; j < len(labels); j++ {
					ri, rj := found[labels[i]], found[labels[j]]
					if rectsOverlap(ri, rj) {
						t.Fatalf("width=%v: controls %q (%+v) and %q (%+v) overlap!", w, labels[i], ri, labels[j], rj)
					}
				}
			}

			// 三枚胶囊高度对齐（24px）
			for _, pill := range []string{"切换音质", "130P 分集", "2人"} {
				r := found[pill]
				if r.H < 23 || r.H > 25 {
					t.Fatalf("width=%v: pill %q expected height ~24, got %.1f (%+v)", w, pill, r.H, r)
				}
			}
		})
	}
}

// TestToastHighContrastAndNoOverflow 验证长文本提示窗（如一起听切歌通知）在窄屏深/浅色下均完整展示不截断、不溢出视口。
func TestToastHighContrastAndNoOverflow(t *testing.T) {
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
	t.Cleanup(a.Close)

	longMsg := "皮蛋solo粥8711 切换播放《Pink Pony Club》"

	for _, tc := range []struct {
		name  string
		theme string
		w     float32
	}{
		{"dark_360", "dark", 360},
		{"light_360", "light", 360},
		{"dark_390", "dark", 390},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a.applyThemePref(tc.theme)
			a.page.Set(PageDiscover)
			a.nowPlayingOpen.Set(false)

			tt := ui.NewTester(a.View, tc.w, 800)
			defer tt.Close()
			tt.Frame()

			a.onRoomNotice(longMsg, false)
			tt.Frame()
			tt.Advance(250 * time.Millisecond)
			assertCleanReactivity(t, tt)

			if !tt.HasText(longMsg) {
				t.Fatalf("expected toast text %q, texts=%q", longMsg, tt.Texts())
			}
			for _, n := range tt.Access().Nodes {
				if n.Label == longMsg {
					if n.Bounds.X < 15 || n.Bounds.X+n.Bounds.W > float64(tc.w)-15 {
						t.Fatalf("toast text overflows viewport [16, %v-16]: %+v", tc.w, n.Bounds)
					}
					t.Logf("%s toast text bounds: x=%.1f y=%.1f w=%.1f h=%.1f", tc.name, n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H)
				}
			}
			saveVisualSnapshot(t, tt, "mob-toast-"+tc.name+".png")
		})
	}
}
