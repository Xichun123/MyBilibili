package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
)

func switchChecked(t *testing.T, tt *ui.Tester, label string) bool {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleSwitch, label)
	if !ok {
		t.Fatalf("switch %q not found in accessibility tree", label)
	}
	return info.Checked
}

// TestMobileSwitchesPersistOnClick 守卫自定义 mobSwitch 点击持久化与高频信号更新稳定（规避 MyGo mobile.Switch 状态回滚缺陷）。
func TestMobileSwitchesPersistOnClick(t *testing.T) {
	newMobileApp := func(t *testing.T) (*App, string, *ui.Tester) {
		t.Helper()
		statePath := filepath.Join(t.TempDir(), "state.json")
		a, err := New(Options{
			StatePath:       statePath,
			CacheDir:        filepath.Join(t.TempDir(), "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		t.Cleanup(a.Close)
		a.page.Set(PageSettings)
		return a, statePath, ui.NewTester(a.View, 390, 844)
	}

	t.Run("WebDAVAutoSyncPersistsAcrossSaveAndReentry", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.webdavEndpoint.Set("https://dav.example.com/dav/")
		a.webdavUsername.Set("tester")
		a.webdavPassword.Set("secret")
		a.mobileSettingsSub.Set("webdav")
		tt.Frame()

		if switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected WebDAV auto-sync initially unchecked")
		}
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync: %v", err)
		}
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") {
			t.Fatalf("expected switch checked after click")
		}
		if err := tt.Click("保存配置"); err != nil {
			t.Fatalf("click 保存配置: %v", err)
		}
		if err := tt.Click("返回设置"); err != nil {
			t.Fatalf("click 返回设置: %v", err)
		}
		tt.Frame()
		if !tt.HasText("自动同步已开") {
			t.Fatalf("expected settings overview to show 自动同步已开, texts=%q", tt.Texts())
		}

		a.mobileSettingsSub.Set("webdav")
		tt.Frame()
		if !switchChecked(t, tt, "自动同步歌单与偏好") || !a.webdavAutoSync.Peek() {
			t.Fatalf("expected WebDAV auto-sync to remain checked after re-entry")
		}
		if reloaded, err := library.Open(statePath); err != nil || !reloaded.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=true persisted in state.json, err=%v", err)
		}

		// 再次点击关闭并持久化
		if err := tt.Click("自动同步歌单与偏好"); err != nil {
			t.Fatalf("click WebDAV auto-sync off: %v", err)
		}
		tt.Frame()
		if switchChecked(t, tt, "自动同步歌单与偏好") || a.webdavAutoSync.Peek() {
			t.Fatalf("expected WebDAV auto-sync turned off")
		}
		if reloaded, err := library.Open(statePath); err != nil || reloaded.WebDAVConfig().AutoSync {
			t.Fatalf("expected AutoSync=false persisted after toggling off, err=%v", err)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("AutoUpdateSwitchSurvivesSignalBumps", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.mobileSettingsSub.Set("update")
		tt.Frame()

		if !switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update initially checked")
		}
		if err := tt.Click("启动时自动检查更新"); err != nil {
			t.Fatalf("click auto-update switch: %v", err)
		}
		tt.Frame()
		// 高频刷新 updateVer 不得令开关回弹或丢失状态
		for range 5 {
			bumpSig(a.updateVer)
			tt.Frame()
		}
		if switchChecked(t, tt, "启动时自动检查更新") {
			t.Fatalf("expected auto-update switch to stay unchecked across updateVer bumps")
		}
		if reloaded, err := library.Open(statePath); err != nil || reloaded.AutoCheckUpdate() {
			t.Fatalf("expected AutoCheckUpdate=false persisted to disk, err=%v", err)
		}
		assertCleanReactivity(t, tt)
	})
}

// TestMobileTrackRowSchemeAAndConfirmDeletes 验证移动端曲目行方案 A、统一底部操作抽屉、内联移除确认与删歌单确认流程。
func TestMobileTrackRowSchemeAAndConfirmDeletes(t *testing.T) {
	a := newTestApp(t)
	tracks := []bilibili.Track{
		{BVID: "BV1MOB00001", CID: 1001, Title: "晴天", Artist: "周杰伦", Duration: 269, Page: 1, TotalPages: 3},
		{BVID: "BV1MOB00002", CID: 1002, Title: "夜曲", Artist: "周杰伦", Duration: 226, Page: 1, TotalPages: 1},
	}
	pl, err := a.store.CreatePlaylist("通勤听歌", tracks)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	a.mobileLibTab.Set(2)
	a.selectedPlaylist.Set(pl.ID)
	a.page.Set(PagePlaylist)

	tt := ui.NewTester(a.View, 360, 780)
	tt.Frame()

	// 1. 曲目行右侧收口为单枚 44x44「更多操作」按钮
	moreInfo, ok := tt.AccessByRole(ui.RoleButton, "更多操作")
	if !ok {
		t.Fatalf("expected 更多操作 button on mobile track row")
	}
	if moreInfo.Bounds.W < 44 || moreInfo.Bounds.H < 44 {
		t.Fatalf("expected 更多操作 touch target >= 44x44, got %.1fx%.1f", moreInfo.Bounds.W, moreInfo.Bounds.H)
	}
	if err := tt.Click("更多操作"); err != nil {
		t.Fatalf("click 更多操作: %v", err)
	}
	tt.Frame()

	if !a.hasMobileSheetOpen() {
		t.Fatalf("expected hasMobileSheetOpen() true when track action sheet is open")
	}
	for _, want := range []string{"下一首播放", "喜欢", "离线下载", "添加到歌单…", "看原视频 / MV", "编辑歌名与歌手", "查看全部分集", "复制 B 站链接", "从当前歌单移除"} {
		if _, found := tt.AccessByRole(ui.RoleButton, want); !found {
			t.Fatalf("track action sheet missing button %q", want)
		}
	}

	// 2. 歌单内移除曲目须经过抽屉内联二次确认
	if err := tt.Click("从当前歌单移除"); err != nil {
		t.Fatalf("click 从当前歌单移除: %v", err)
	}
	tt.Frame()
	if latest, _ := a.playlistByID(pl.ID); len(latest.Tracks) != 2 {
		t.Fatalf("track must not be deleted before inline confirmation, len=%d", len(latest.Tracks))
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click inline cancel: %v", err)
	}
	tt.Frame()
	if latest, _ := a.playlistByID(pl.ID); len(latest.Tracks) != 2 {
		t.Fatalf("cancel must keep track intact, len=%d", len(latest.Tracks))
	}
	if err := tt.Click("从当前歌单移除"); err != nil {
		t.Fatalf("click 从当前歌单移除 (2nd): %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认移除"); err != nil {
		t.Fatalf("click 确认移除: %v", err)
	}
	tt.Frame()
	if latest, _ := a.playlistByID(pl.ID); len(latest.Tracks) != 1 || a.hasMobileSheetOpen() {
		t.Fatalf("expected track removed and sheet closed, len=%d open=%v", len(latest.Tracks), a.hasMobileSheetOpen())
	}

	// 3. 删除整张歌单须弹出确认抽屉，支持返回键取消与确认删除
	if err := tt.Click("删除歌单"); err != nil {
		t.Fatalf("click 删除歌单: %v", err)
	}
	tt.Frame()
	if len(a.store.Playlists()) != 1 || !a.hasMobileSheetOpen() {
		t.Fatalf("playlist must not be deleted before confirm sheet")
	}
	tt.Key(0, ui.KeyBack)
	tt.Frame()
	if a.hasMobileSheetOpen() || len(a.store.Playlists()) != 1 {
		t.Fatalf("KeyBack should dismiss confirm sheet without deleting playlist")
	}
	if err := tt.Click("删除歌单"); err != nil {
		t.Fatalf("click 删除歌单 (2nd): %v", err)
	}
	tt.Frame()
	if err := tt.Click("确认删除"); err != nil {
		t.Fatalf("click 确认删除: %v", err)
	}
	tt.Frame()
	if len(a.store.Playlists()) != 0 {
		t.Fatalf("expected playlist deleted after confirm, got %d", len(a.store.Playlists()))
	}
	assertCleanReactivity(t, tt)
}

// TestMobileMiniPlayerQuickLikeAndSwipe 验证迷你播放条红心快捷喜欢、零重叠布局与左右滑动切歌。
func TestMobileMiniPlayerQuickLikeAndSwipe(t *testing.T) {
	a := newTestApp(t)
	tracks := makeSyntheticTracks(3)
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue(tracks, 0)
	bumpSig(a.playerVer)
	a.page.Set(PageDiscover)

	tt := ui.NewTester(a.View, 360, 780)
	tt.Frame()

	likeBtn, ok := tt.AccessByRole(ui.RoleButton, "喜欢")
	if !ok {
		t.Fatalf("expected quick-like button 喜欢 in mini player bar")
	}
	playBtn, ok := tt.AccessByRole(ui.RoleButton, "播放")
	if !ok {
		playBtn, ok = tt.AccessByRole(ui.RoleButton, "暂停")
	}
	if !ok {
		t.Fatalf("expected play/pause button in mini player bar")
	}
	if likeBtn.Bounds.X+likeBtn.Bounds.W > playBtn.Bounds.X {
		t.Fatalf("like button must sit to the left of play button without overlap: like=%+v play=%+v", likeBtn.Bounds, playBtn.Bounds)
	}
	centerDist := (playBtn.Bounds.X + playBtn.Bounds.W/2) - (likeBtn.Bounds.X + likeBtn.Bounds.W/2)
	if centerDist < 43.5 {
		t.Fatalf("expected center-to-center distance >= 44px, got %.1f", centerDist)
	}

	// 点击红心切换喜欢状态并即时响应
	if err := tt.Click("喜欢"); err != nil {
		t.Fatalf("click mini like: %v", err)
	}
	tt.Frame()
	if !a.store.IsFavoriteTrack(tracks[0]) {
		t.Fatalf("expected track 0 added to favorites")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "取消喜欢"); !ok {
		t.Fatalf("expected mini like button label updated to 取消喜欢")
	}

	// 信息区左滑切下一首、右滑切上一首，且不误触展开播放页
	infoBtn, ok := tt.AccessByRole(ui.RoleButton, "展开正在播放")
	if !ok {
		t.Fatalf("expected 展开正在播放 region in mini player")
	}
	cy := infoBtn.Bounds.Y + infoBtn.Bounds.H/2
	tt.Drag(ui.Point{X: infoBtn.Bounds.X + infoBtn.Bounds.W - 10, Y: cy}, ui.Point{X: infoBtn.Bounds.X + 10, Y: cy})
	tt.Frame()
	if got := a.player.Snapshot().QueueIndex; got != 1 {
		t.Fatalf("left swipe should advance to next track (idx 1), got %d", got)
	}
	if a.nowPlayingOpen.Peek() {
		t.Fatalf("horizontal swipe must not open now playing")
	}
	tt.Drag(ui.Point{X: infoBtn.Bounds.X + 10, Y: cy}, ui.Point{X: infoBtn.Bounds.X + infoBtn.Bounds.W - 10, Y: cy})
	tt.Frame()
	if got := a.player.Snapshot().QueueIndex; got != 0 {
		t.Fatalf("right swipe should go to previous track (idx 0), got %d", got)
	}
	assertCleanReactivity(t, tt)
}

// TestMobileLyricsToolbarNoClipAndKeyboardSheetSafeArea 验证 360px 歌词工具栏零裁切、44px 进度条、暗色抽屉连贯性与软键盘 SafeArea 不塌缩。
func TestMobileLyricsToolbarNoClipAndKeyboardSheetSafeArea(t *testing.T) {
	a := newTestApp(t)
	tracks := makeSyntheticTracks(2)
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue(tracks, 0)
	bumpSig(a.playerVer)
	a.darkMode.Set(false)
	a.nowPlayingOpen.Set(true)
	a.mobileNPLyrics.Set(true)

	tt := ui.NewTester(a.View, 360, 780)
	tt.Frame()

	// 浅色主题在深色播放页中调用 mobileSheetPalette 必须保持深色主题连贯
	if !a.mobileSheetPalette().Dark {
		t.Fatalf("expected mobileSheetPalette dark while nowPlayingOpen is true in light mode")
	}

	// 360px 与 390px 下全部 5 个歌词工具均须在视口内完整呈现，手搜歌词绝不被右裁
	for _, w := range []float32{360, 390} {
		tt.Resize(w, 780)
		tt.Frame()
		for _, lbl := range []string{"-0.5s", "+0.5s", "B站字幕", "手搜歌词"} {
			info, ok := tt.AccessByRole(ui.RoleButton, lbl)
			if !ok {
				t.Fatalf("width %.0f: missing lyrics tool button %q", w, lbl)
			}
			if info.Bounds.X < 0 || info.Bounds.X+info.Bounds.W > w || info.Bounds.W < info.UnclippedBounds.W-0.5 {
				t.Fatalf("width %.0f: lyrics tool button %q clipped: bounds=%+v unclipped=%+v", w, lbl, info.Bounds, info.UnclippedBounds)
			}
		}
	}

	// 进度条触控容器高度 >= 44px
	scrubber, ok := tt.AccessByRole(ui.RoleSlider, "播放进度")
	if !ok {
		t.Fatalf("expected 播放进度 slider in mobile now playing")
	}
	if scrubber.Bounds.H < 44 {
		t.Fatalf("expected scrubber height >= 44px, got %.1f", scrubber.Bounds.H)
	}

	// 软键盘弹出（SafeArea.Bottom=320）时 0.42 高度的新建歌单抽屉不得被 Padding 压扁
	a.nowPlayingOpen.Set(false)
	a.mobileNewPlSheetOpen.Set(true)
	tt.Resize(390, 844)
	tt.SetInsets(44, 0, 320, 0)
	tt.Frame()

	submitBtn, ok := tt.AccessByRole(ui.RoleButton, "创建歌单")
	if !ok {
		t.Fatalf("expected 创建歌单 button visible with soft keyboard open")
	}
	if submitBtn.Bounds.H < 40 || submitBtn.Bounds.Y+submitBtn.Bounds.H > 844-320+1 {
		t.Fatalf("new playlist submit button crushed or obscured by keyboard: bounds=%+v", submitBtn.Bounds)
	}
	assertCleanReactivity(t, tt)
}
