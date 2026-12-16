package app

import (
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/player"
)

// fakeTrayPlayer 按真实播放器的语义维护一份快照，并记录浮层发出的每个播控调用。
type fakeTrayPlayer struct {
	mu       sync.Mutex
	snap     player.Snapshot
	calls    []string
	seeks    []time.Duration
	plays    []int
	quals    []int
	onChange func()
}

func (f *fakeTrayPlayer) notify() {
	if f.onChange != nil {
		f.onChange()
	}
}

func (f *fakeTrayPlayer) record(name string) { f.calls = append(f.calls, name) }

func (f *fakeTrayPlayer) Snapshot() player.Snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := f.snap
	s.Queue = slices.Clone(f.snap.Queue)
	s.AvailableQualities = slices.Clone(f.snap.AvailableQualities)
	if f.snap.Track != nil {
		tr := *f.snap.Track
		s.Track = &tr
	}
	return s
}

func (f *fakeTrayPlayer) set(fn func(s *player.Snapshot)) {
	f.mu.Lock()
	fn(&f.snap)
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) jump(idx int) {
	if idx < 0 || idx >= len(f.snap.Queue) {
		return
	}
	f.snap.QueueIndex = idx
	tr := f.snap.Queue[idx]
	f.snap.Track = &tr
	f.snap.Position = 0
}

func (f *fakeTrayPlayer) TogglePlayPause() {
	f.mu.Lock()
	f.record("toggle")
	if f.snap.Track != nil {
		f.snap.Playing = !f.snap.Playing
	}
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) Previous() {
	f.mu.Lock()
	f.record("prev")
	if n := len(f.snap.Queue); n > 0 {
		f.jump((f.snap.QueueIndex - 1 + n) % n)
	}
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) Next() {
	f.mu.Lock()
	f.record("next")
	if n := len(f.snap.Queue); n > 0 {
		f.jump((f.snap.QueueIndex + 1) % n)
	}
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) Seek(d time.Duration) {
	f.mu.Lock()
	f.record("seek")
	f.seeks = append(f.seeks, d)
	f.snap.Position = d
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) SetVolume(v float64) {
	f.mu.Lock()
	f.record("volume")
	f.snap.Volume = v
	if v > 0 {
		f.snap.Muted = false
	}
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) ToggleMute() {
	f.mu.Lock()
	f.record("mute")
	f.snap.Muted = !f.snap.Muted
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) CycleLoopMode() {
	f.mu.Lock()
	f.record("loop")
	f.snap.LoopMode = (f.snap.LoopMode + 1) % 3
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) SetLoopMode(mode player.LoopMode) {
	f.mu.Lock()
	f.record("setLoop")
	f.snap.LoopMode = mode
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) PlayAt(i int) {
	f.mu.Lock()
	f.record("playAt")
	f.plays = append(f.plays, i)
	f.jump(i)
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) EnsureStreamOptions() {
	f.mu.Lock()
	f.record("ensureOptions")
	f.mu.Unlock()
}

func (f *fakeTrayPlayer) SelectAudioQuality(id int) {
	f.mu.Lock()
	f.record("quality")
	f.quals = append(f.quals, id)
	for _, o := range f.snap.AvailableQualities {
		if o.ID == id {
			f.snap.AudioQualityID, f.snap.AudioQuality = id, o.Label
		}
	}
	f.mu.Unlock()
	f.notify()
}

func (f *fakeTrayPlayer) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if c == name {
			n++
		}
	}
	return n
}

type trayHarness struct {
	a       *App
	fp      *fakeTrayPlayer
	tt      *ui.Tester
	targets []trayOpenTarget
	quits   int
}

func newTrayHarness(t *testing.T) *trayHarness {
	t.Helper()
	tmp := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { a.Close() })
	h := &trayHarness{a: a, fp: &fakeTrayPlayer{
		snap:     player.Snapshot{QueueIndex: -1, Volume: 0.6, Speed: 1},
		onChange: func() { bumpSig(a.playerVer) },
	}}
	a.trayPlayer = h.fp
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	h.tt = ui.NewTester(func() {
		a.renderTrayPopover(
			func(target trayOpenTarget) { h.targets = append(h.targets, target) },
			func() { h.quits++ })
	}, trayPanelWidth, trayPanelMaxHeight)
	return h
}

func trayTestQueue() []bilibili.Track {
	return []bilibili.Track{
		{BVID: "BV1aa411c7m1", CID: 11, Title: "晴天（Live 版）", Artist: "周杰伦官方频道", Duration: 269},
		{BVID: "BV1aa411c7m2", CID: 12, Title: "夜曲", Artist: "周杰伦官方频道", Duration: 226},
		{BVID: "BV1aa411c7m3", CID: 13, Title: "稻香", Artist: "音乐现场", Duration: 223},
	}
}

func (h *trayHarness) startPlaying(queue []bilibili.Track, idx int) {
	h.fp.set(func(s *player.Snapshot) {
		s.Queue = queue
		s.QueueIndex = idx
		tr := queue[idx]
		s.Track = &tr
		s.Playing = true
		s.Position = 75 * time.Second
		s.Duration = time.Duration(tr.Duration) * time.Second
		s.AudioQuality = "192K"
		s.AudioQualityID = bilibili.AudioQuality192K
		s.PreferredAudioID = 0
	})
	h.tt.Frame()
}

func (h *trayHarness) click(t *testing.T, label string) {
	t.Helper()
	if err := h.tt.Click(label); err != nil {
		t.Fatalf("click %q: %v (texts=%q)", label, err, h.tt.Texts())
	}
}

func (h *trayHarness) lastTarget(t *testing.T) trayOpenTarget {
	t.Helper()
	if len(h.targets) == 0 {
		t.Fatalf("expected an open-main callback")
	}
	return h.targets[len(h.targets)-1]
}

func TestTrayPopoverIdleAndPlayingControls(t *testing.T) {
	h := newTrayHarness(t)
	a, fp, tt := h.a, h.fp, h.tt
	tt.Frame()

	// 空闲态：占位文案、无红心与音质胶囊，播控禁用不发调用；点头区只打开主窗口
	if !tt.HasText("尚未播放") || !tt.HasText("00:00") {
		t.Fatalf("expected idle header and zero time, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("喜欢"); ok {
		t.Fatalf("heart button must be hidden while idle")
	}
	if _, ok := tt.Find("切换音质"); ok {
		t.Fatalf("quality chip must be hidden while idle")
	}
	_ = tt.Click("播放")
	_ = tt.Click("下一首")
	if fp.count("toggle") != 0 || fp.count("next") != 0 {
		t.Fatalf("disabled transport buttons must not reach the player while idle, calls=%v", fp.calls)
	}
	h.click(t, "打开 MyBilibili")
	if got := h.lastTarget(t); got != trayOpenMain {
		t.Fatalf("idle header should open main window only, got %v", got)
	}

	// 播放态
	h.startPlaying(trayTestQueue(), 0)
	if !tt.HasText("晴天（Live 版）") || !tt.HasText("周杰伦官方频道") || !tt.HasText("01:15") || !tt.HasText("04:29") {
		t.Fatalf("expected now-playing title, artist and times, texts=%q", tt.Texts())
	}

	h.click(t, "暂停")
	if fp.count("toggle") != 1 || fp.Snapshot().Playing {
		t.Fatalf("pause should toggle the player once, calls=%v", fp.calls)
	}
	h.click(t, "播放")
	if fp.count("toggle") != 2 || !fp.Snapshot().Playing {
		t.Fatalf("play should toggle the player back, calls=%v", fp.calls)
	}
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if fp.count("toggle") != 3 {
		t.Fatalf("Space should toggle play/pause inside the popover, calls=%v", fp.calls)
	}

	h.click(t, "下一首")
	if fp.count("next") != 1 || !tt.HasText("夜曲") {
		t.Fatalf("next should switch to the second track, texts=%q", tt.Texts())
	}
	h.click(t, "上一首")
	if fp.count("prev") != 1 || !tt.HasText("晴天（Live 版）") {
		t.Fatalf("previous should switch back, texts=%q", tt.Texts())
	}

	// 红心喜欢写入曲库并切换图标与标签
	key := fp.Snapshot().Track.Key()
	h.click(t, "喜欢")
	if !a.store.IsFavorite(key) {
		t.Fatalf("heart should add the current track to favorites")
	}
	h.click(t, "取消喜欢")
	if a.store.IsFavorite(key) {
		t.Fatalf("heart should remove the current track from favorites")
	}

	// 循环模式：列表循环 → 单曲循环 → 随机播放
	h.click(t, "播放模式：列表循环")
	if fp.Snapshot().LoopMode != player.LoopOne {
		t.Fatalf("expected single-track loop after one click")
	}
	h.click(t, "播放模式：单曲循环")
	if fp.Snapshot().LoopMode != player.LoopShuffle {
		t.Fatalf("expected shuffle after two clicks")
	}
	if _, ok := tt.Find("播放模式：随机播放"); !ok {
		t.Fatalf("loop button label should follow the mode")
	}

	// 静音
	h.click(t, "静音")
	if !fp.Snapshot().Muted || !tt.HasText("0%") {
		t.Fatalf("mute should silence the player and show 0%%, texts=%q", tt.Texts())
	}
	h.click(t, "取消静音")
	if fp.Snapshot().Muted || !tt.HasText("60%") {
		t.Fatalf("unmute should restore 60%%, texts=%q", tt.Texts())
	}

	// 音量条：点在轨道约 1/4 处，音量随之下调并保存
	if r, ok := tt.Find("音量"); ok {
		tt.ClickAt(ui.Point{X: r.X + 7 + (r.W-14)*0.25, Y: r.Y + r.H/2})
		v := fp.Snapshot().Volume
		if v < 0.2 || v > 0.3 || fp.count("volume") == 0 {
			t.Fatalf("volume slider click at 25%% should set ~0.25, got %.3f", v)
		}
		if sv := a.store.Volume(); sv < 0.2 || sv > 0.3 {
			t.Fatalf("volume should persist to store, got %.3f", sv)
		}
	} else {
		t.Fatalf("volume slider not found")
	}

	// 进度条：点在中点附近应跳转到约一半时长
	if r, ok := tt.Find("播放进度"); ok {
		tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
		if fp.count("seek") == 0 {
			t.Fatalf("clicking the scrubber should seek")
		}
		if d := fp.seeks[len(fp.seeks)-1]; d < 120*time.Second || d > 150*time.Second {
			t.Fatalf("expected seek near the middle of 4:29, got %v", d)
		}
	} else {
		t.Fatalf("scrubber not found")
	}

	// 桌面歌词与锁定（锁定在桌面歌词关闭时禁用）
	if deskSupported {
		h.click(t, "锁定桌面歌词")
		if a.deskCfg.Peek().Locked {
			t.Fatalf("lock chip must be disabled while desktop lyrics are off")
		}
		h.click(t, "桌面歌词")
		if !a.deskCfg.Peek().Enabled || !a.store.DeskSettings().Enabled {
			t.Fatalf("desk chip should enable and persist desktop lyrics")
		}
		h.click(t, "锁定桌面歌词")
		if !a.deskCfg.Peek().Locked {
			t.Fatalf("lock chip should lock desktop lyrics once they are on")
		}
		h.click(t, "解锁桌面歌词")
		if a.deskCfg.Peek().Locked {
			t.Fatalf("lock chip should unlock desktop lyrics")
		}
		h.click(t, "桌面歌词")
		if a.deskCfg.Peek().Enabled {
			t.Fatalf("desk chip should turn desktop lyrics off")
		}
	}

	// 头区 / MV / 打开主窗口 / 退出
	h.click(t, "打开正在播放")
	if got := h.lastTarget(t); got != trayOpenNowPlaying {
		t.Fatalf("header should open the now playing page, got %v", got)
	}
	h.click(t, "在主窗口看 MV")
	if got := h.lastTarget(t); got != trayOpenMV {
		t.Fatalf("MV button should open the theater video, got %v", got)
	}
	assertCleanReactivity(t, tt)
	h.click(t, "打开主窗口")
	if got := h.lastTarget(t); got != trayOpenMain {
		t.Fatalf("footer button should open the main window, got %v", got)
	}
	h.click(t, "退出 MyBilibili")
	if h.quits != 1 {
		t.Fatalf("quit button should call onQuit once, got %d", h.quits)
	}
}

func TestTrayPopoverInlinePanels(t *testing.T) {
	h := newTrayHarness(t)
	a, fp, tt := h.a, h.fp, h.tt
	a.darkMode.Set(false)
	a.themePref.Set("light")

	queue := trayTestQueue()
	for i := range 7 {
		queue = append(queue, bilibili.Track{BVID: "BV1bb411c7m" + string(rune('a'+i)), CID: int64(100 + i), Title: "队列歌曲 " + string(rune('A'+i)), Artist: "测试 UP 主", Duration: 200 + i})
	}
	h.startPlaying(queue, 0)

	// 尚无可选档位时展开音质会请求在线档位
	h.click(t, "切换音质")
	if a.traySubPanel.Peek() != traySubQuality || !tt.HasText("暂无可切换的其他音质") || fp.count("ensureOptions") != 1 {
		t.Fatalf("expected quality panel with empty hint and option fetch, sub=%d calls=%v", a.traySubPanel.Peek(), fp.calls)
	}
	fp.set(func(s *player.Snapshot) {
		s.AvailableQualities = []player.AudioQualityOption{
			{ID: bilibili.AudioQualityHiRes, Label: "Hi-Res 无损", IsFLAC: true},
			{ID: bilibili.AudioQuality192K, Label: "192K 高品质", Bandwidth: 192000},
			{ID: bilibili.AudioQuality132K, Label: "132K 标准", Bandwidth: 132000},
			{ID: bilibili.AudioQuality64K, Label: "64K 流畅", Bandwidth: 64000},
		}
	})
	tt.Frame()
	if !tt.HasText("选择音质") || !tt.HasText("Hi-Res 无损") || !tt.HasText("FLAC") || !tt.HasText("192 kbps") || !tt.HasText("64 kbps") {
		t.Fatalf("expected quality options listed inline, texts=%q", tt.Texts())
	}

	// 与待播队列互斥展开
	h.click(t, "待播队列")
	if a.traySubPanel.Peek() != traySubQueue || tt.HasText("Hi-Res 无损") {
		t.Fatalf("queue panel should replace the quality panel, sub=%d texts=%q", a.traySubPanel.Peek(), tt.Texts())
	}
	if !tt.HasText("接下来播放") || !tt.HasText("共 9 首") || !tt.HasText("夜曲") {
		t.Fatalf("expected upcoming list with 9 tracks, texts=%q", tt.Texts())
	}
	// 列表限高可滚，整张卡片不超过浮层上限
	if r, ok := tt.Find("退出 MyBilibili"); !ok || r.Y+r.H+10 > trayPanelMaxHeight {
		t.Fatalf("popover with expanded queue must fit within %dpx, quit rect=%+v ok=%v", trayPanelMaxHeight, r, ok)
	}

	h.click(t, "稻香")
	if len(fp.plays) != 1 || fp.plays[0] != 2 || fp.Snapshot().Track.Title != "稻香" {
		t.Fatalf("clicking an upcoming track should PlayAt(2), plays=%v", fp.plays)
	}
	if !tt.HasText("共 7 首") || tt.HasText("夜曲") {
		t.Fatalf("upcoming list should start after the new current track, texts=%q", tt.Texts())
	}

	// 再次点击收起；切到音质并选择 Hi-Res
	h.click(t, "待播队列")
	if a.traySubPanel.Peek() != traySubNone || tt.HasText("接下来播放") {
		t.Fatalf("clicking the queue chip again should collapse it")
	}
	h.click(t, "切换音质")
	h.click(t, "Hi-Res 无损")
	if len(fp.quals) != 1 || fp.quals[0] != bilibili.AudioQualityHiRes {
		t.Fatalf("selecting Hi-Res should switch quality, quals=%v", fp.quals)
	}
	if a.traySubPanel.Peek() != traySubNone || !tt.HasText("Hi-Res 无损") {
		t.Fatalf("quality panel should collapse and the chip show the new quality, sub=%d texts=%q", a.traySubPanel.Peek(), tt.Texts())
	}
	// 选择当前档位只收起，不重复切流
	h.click(t, "切换音质")
	h.click(t, "Hi-Res 无损")
	if len(fp.quals) != 1 || a.traySubPanel.Peek() != traySubNone {
		t.Fatalf("choosing the active quality should only collapse, quals=%v", fp.quals)
	}

	// 浮层关闭后折叠态归零
	h.click(t, "待播队列")
	a.resetTrayPanelState()
	tt.Frame()
	if a.traySubPanel.Peek() != traySubNone || tt.HasText("接下来播放") {
		t.Fatalf("closing the popover should reset the inline panel")
	}

	// 队列到末尾时给出提示
	h.click(t, "待播队列")
	fp.set(func(s *player.Snapshot) { s.QueueIndex = len(s.Queue) - 1 })
	tt.Frame()
	if !tt.HasText("已经是最后一首了") || !tt.HasText("共 0 首") {
		t.Fatalf("expected last-track hint, texts=%q", tt.Texts())
	}
}

func menuItemByID(t *testing.T, items []*mygo.MenuItem, id string) *mygo.MenuItem {
	t.Helper()
	for _, it := range items {
		if it.ID == id {
			return it
		}
	}
	return nil
}

func TestTrayContextMenuItems(t *testing.T) {
	h := newTrayHarness(t)
	a := h.a
	visible := true
	var shows, hides, quits int
	tc := &trayController{a: a, opts: TrayOptions{
		MainVisible: func() bool { return visible },
		ShowMain:    func() { shows++; visible = true },
		HideMain:    func() { hides++; visible = false },
		Quit:        func() { quits++ },
	}}

	labels := func(items []*mygo.MenuItem) []string {
		var out []string
		for _, it := range items {
			if it.Type == mygo.MenuItemSeparator {
				out = append(out, "—")
			} else {
				out = append(out, it.Label)
			}
		}
		return out
	}
	click := func(it *mygo.MenuItem) { it.Click(it, nil) }

	// 主窗口显示 / 隐藏
	items := tc.menuItems()
	want := []string{"隐藏主窗口", "—", "立即同步曲库", "检查更新", "—", "退出 MyBilibili"}
	if deskSupported {
		want = []string{"隐藏主窗口", "—", "桌面悬浮歌词", "锁定桌面歌词", "立即同步曲库", "检查更新", "—", "退出 MyBilibili"}
	}
	if got := labels(items); !slices.Equal(got, want) {
		t.Fatalf("menu labels = %q, want %q", got, want)
	}
	click(menuItemByID(t, items, "tray-main"))
	if hides != 1 || visible {
		t.Fatalf("hide item should hide the main window")
	}
	items = tc.menuItems()
	main := menuItemByID(t, items, "tray-main")
	if main.Label != "显示主窗口" {
		t.Fatalf("expected show label while hidden, got %q", main.Label)
	}
	click(main)
	if shows != 1 || !visible {
		t.Fatalf("show item should show the main window")
	}

	// 桌面歌词勾选与锁定（未开启时锁定禁用）
	if deskSupported {
		desk := menuItemByID(t, items, "tray-desk")
		lock := menuItemByID(t, items, "tray-desk-lock")
		if desk.Type != mygo.MenuItemCheckbox || desk.Checked || lock.Type != mygo.MenuItemCheckbox || lock.Checked || !lock.Disabled {
			t.Fatalf("desk off: want unchecked desk and disabled unchecked lock, got desk=%+v lock=%+v", *desk, *lock)
		}
		click(desk)
		if !a.deskCfg.Peek().Enabled {
			t.Fatalf("desk item should enable desktop lyrics")
		}
		items = tc.menuItems()
		desk, lock = menuItemByID(t, items, "tray-desk"), menuItemByID(t, items, "tray-desk-lock")
		if !desk.Checked || lock.Disabled || lock.Checked {
			t.Fatalf("desk on: want checked desk and enabled lock, got desk=%v lock disabled=%v checked=%v", desk.Checked, lock.Disabled, lock.Checked)
		}
		click(lock)
		if !a.deskCfg.Peek().Locked || !menuItemByID(t, tc.menuItems(), "tray-desk-lock").Checked {
			t.Fatalf("lock item should lock desktop lyrics and show checked")
		}
		click(menuItemByID(t, tc.menuItems(), "tray-desk"))
		if a.deskCfg.Peek().Enabled || !menuItemByID(t, tc.menuItems(), "tray-desk-lock").Disabled {
			t.Fatalf("turning desktop lyrics off should disable the lock item")
		}
	}

	// WebDAV 未配置：禁用并提示；已配置：可用；同步中：禁用并显示进行中
	syncItem := menuItemByID(t, tc.menuItems(), "tray-sync")
	if !syncItem.Disabled || syncItem.Subtitle == "" {
		t.Fatalf("sync item should be disabled with a hint while WebDAV is not configured, got %+v", *syncItem)
	}
	a.webdavEndpoint.Set("http://127.0.0.1:1/dav")
	syncItem = menuItemByID(t, tc.menuItems(), "tray-sync")
	if syncItem.Disabled || syncItem.Subtitle != "" || syncItem.Label != "立即同步曲库" {
		t.Fatalf("sync item should be enabled once WebDAV is configured, got %+v", *syncItem)
	}
	click(syncItem)
	a.dataMu.RLock()
	started := a.webdavBusy || a.webdavStatus != ""
	a.dataMu.RUnlock()
	if !started {
		t.Fatalf("sync item should start a WebDAV sync")
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		a.dataMu.RLock()
		busy := a.webdavBusy
		a.dataMu.RUnlock()
		if !busy || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	a.dataMu.Lock()
	a.webdavBusy = true
	a.dataMu.Unlock()
	syncItem = menuItemByID(t, tc.menuItems(), "tray-sync")
	if !syncItem.Disabled || syncItem.Label != "正在同步曲库…" {
		t.Fatalf("sync item should show progress while syncing, got %+v", *syncItem)
	}
	a.dataMu.Lock()
	a.webdavBusy = false
	a.dataMu.Unlock()

	// 退出
	click(menuItemByID(t, tc.menuItems(), "tray-quit"))
	if quits != 1 {
		t.Fatalf("quit item should quit once, got %d", quits)
	}

	// Linux 常驻菜单顶部提供「打开迷你播控」
	tc.persistentMenu = true
	if got := labels(tc.menuItems()); len(got) < 2 || got[0] != "打开迷你播控" || got[1] != "—" {
		t.Fatalf("persistent menu should start with the open-panel item, got %q", got)
	}

	// 不支持桌面歌词的系统不显示相关勾选项
	saved := deskSupported
	deskSupported = false
	t.Cleanup(func() { deskSupported = saved })
	if menuItemByID(t, tc.menuItems(), "tray-desk") != nil || menuItemByID(t, tc.menuItems(), "tray-desk-lock") != nil {
		t.Fatalf("desk items must be hidden where desktop lyrics are unsupported")
	}
}

func TestTrayToolTipAndHeadlessAttach(t *testing.T) {
	if got := trayToolTip(player.Snapshot{}); got != "MyBilibili" {
		t.Fatalf("idle tooltip = %q", got)
	}
	tr := bilibili.Track{Title: "晴天", Artist: "周杰伦"}
	if got := trayToolTip(player.Snapshot{Track: &tr, Playing: true}); got != "MyBilibili — 晴天 · 周杰伦" {
		t.Fatalf("playing tooltip = %q", got)
	}
	if got := trayToolTip(player.Snapshot{Track: &tr}); got != "MyBilibili — 晴天 · 周杰伦（已暂停）" {
		t.Fatalf("paused tooltip = %q", got)
	}

	h := newTrayHarness(t)
	if err := h.a.AttachTray(TrayOptions{}); err != nil || h.a.tray != nil {
		t.Fatalf("headless AttachTray should be a no-op, err=%v tray=%v", err, h.a.tray)
	}
	// 无托盘时刷新与关闭都安全
	var nilTray *trayController
	nilTray.Destroy()
	nilTray.ClosePanel()
	nilTray.sync()
}

func TestTrayFlyoutOptionsNonActivating(t *testing.T) {
	opts := trayFlyoutOptions(nil, nil)
	if opts.Popover {
		t.Fatalf("Popover must be false so clicking the macOS menu bar icon never activates the app or raises the main window")
	}
	if opts.Vibrancy != mygo.VibrancyPopover {
		t.Fatalf("Vibrancy = %q, want %q", opts.Vibrancy, mygo.VibrancyPopover)
	}
	if opts.CornerRadius != 12 {
		t.Fatalf("CornerRadius = %d, want 12", opts.CornerRadius)
	}
	if !opts.Shadow || !opts.Focusable || !opts.FitContent {
		t.Fatalf("expected Shadow/Focusable/FitContent all enabled, got %+v", opts)
	}
	if opts.Placement != mygo.PlacementBottom || opts.Gap <= 0 {
		t.Fatalf("Placement=%q Gap=%d, want bottom with positive gap", opts.Placement, opts.Gap)
	}
}


func TestTrayQuickChipsFitWithinCard(t *testing.T) {
	// 卡片内边距：外框左右各 14px + quickCard 左右各 10px = 24px。
	const cardInnerLeft = float32(24)
	const cardInnerRight = float32(trayPanelWidth - 24)

	cases := []struct {
		name      string
		quality   string
		queueSize int
	}{
		{name: "192K_100", quality: "192K 高品质", queueSize: 100},
		{name: "HiRes_999", quality: "Hi-Res 无损", queueSize: 999},
		{name: "Dolby_100", quality: "杜比全景声", queueSize: 100},
		{name: "OfflineHiRes_1000", quality: "离线 · Hi-Res 无损", queueSize: 1000},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTrayHarness(t)
			h.a.darkMode.Set(false)
			h.a.themePref.Set("light")

			queue := make([]bilibili.Track, tc.queueSize)
			for i := range queue {
				queue[i] = bilibili.Track{
					BVID:     "BV1aa411c7m1",
					CID:      int64(i + 1),
					Title:    "011. 张靓颖 - 如果爱下去",
					Artist:   "发狂的音乐细胞 · 华语女声 | 温暖治愈",
					Duration: 242,
				}
			}
			h.fp.set(func(s *player.Snapshot) {
				s.Queue = queue
				s.QueueIndex = 0
				tr := queue[0]
				s.Track = &tr
				s.Playing = true
				s.Position = 114 * time.Second
				s.Duration = 242 * time.Second
				s.Volume = 0.8
				s.AudioQuality = tc.quality
				s.AudioQualityID = bilibili.AudioQuality192K
			})
			h.tt.Frame()

			qualR, ok := h.tt.Find("切换音质")
			if !ok {
				t.Fatalf("quality chip not found")
			}
			queueR, ok := h.tt.Find("待播队列")
			if !ok {
				t.Fatalf("queue chip not found")
			}

			if deskSupported {
				deskR, ok := h.tt.Find("桌面歌词")
				if !ok {
					t.Fatalf("desk chip not found")
				}
				lockR, ok := h.tt.Find("锁定桌面歌词")
				if !ok {
					t.Fatalf("lock chip not found")
				}
				if deskR.X < cardInnerLeft-0.5 {
					t.Fatalf("desk chip overflows left edge: desk=%+v minX=%.1f", deskR, cardInnerLeft)
				}
				if deskR.X+deskR.W > lockR.X+0.5 {
					t.Fatalf("desk chip overlaps lock chip: desk=%+v lock=%+v", deskR, lockR)
				}
				if lockR.X+lockR.W > qualR.X+0.5 {
					t.Fatalf("lock chip overlaps quality chip: lock=%+v quality=%+v", lockR, qualR)
				}
				if diff := deskR.Y - queueR.Y; diff < -1 || diff > 1 {
					t.Fatalf("chips misaligned vertically: desk=%+v queue=%+v", deskR, queueR)
				}
			}
			if qualR.W < 40 {
				t.Fatalf("quality chip collapsed too narrow: %+v", qualR)
			}
			if qualR.X+qualR.W > queueR.X+0.5 {
				t.Fatalf("quality chip overlaps queue chip: quality=%+v queue=%+v", qualR, queueR)
			}
			if queueR.X+queueR.W > cardInnerRight+0.5 {
				t.Fatalf("queue chip overflows right edge of quick card: queue=%+v maxX=%.1f", queueR, cardInnerRight)
			}
			assertCleanReactivity(t, h.tt)
		})
	}
}

func TestTrayPopoverVibrancyAndSystemThemeNoCycle(t *testing.T) {
	cases := []struct {
		name     string
		pref     string
		vibrancy bool
	}{
		{name: "VibrancyFollowsSystem", pref: "dark", vibrancy: true},
		{name: "SystemThemeWithoutVibrancy", pref: "system", vibrancy: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			a, err := New(Options{
				StatePath:       filepath.Join(tmp, "state.json"),
				CacheDir:        filepath.Join(tmp, "cache"),
				Headless:        true,
				SkipAutoRefresh: true,
			})
			if err != nil {
				t.Fatalf("app.New: %v", err)
			}
			t.Cleanup(func() { a.Close() })
			a.trayPlayer = &fakeTrayPlayer{
				snap:     player.Snapshot{QueueIndex: -1, Volume: 0.6, Speed: 1},
				onChange: func() { bumpSig(a.playerVer) },
			}
			a.themePref.Set(tc.pref)
			a.darkMode.Set(tc.pref != "light")

			tt := ui.NewTester(func() {
				a.renderTrayPopover(func(trayOpenTarget) {}, func() {})
			}, trayPanelWidth, trayPanelMaxHeight)
			if tc.vibrancy {
				tt.SetVibrancy(true)
			}
			tt.Frame()
			tt.SetDark(true)
			tt.Frame()
			tt.SetDark(false)
			tt.Frame()

			if !tt.HasText("尚未播放") {
				t.Fatalf("expected tray popover to render cleanly, texts=%q", tt.Texts())
			}
			assertCleanReactivity(t, tt)
		})
	}
}
