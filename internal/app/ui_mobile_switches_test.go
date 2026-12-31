package app

import (
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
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

func srgbLuminance(c style.Color) float64 {
	lin := func(v uint8) float64 {
		f := float64(v) / 255.0
		if f <= 0.03928 {
			return f / 12.92
		}
		return math.Pow((f+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}

func contrastRatio(a, b style.Color) float64 {
	l1, l2 := srgbLuminance(a), srgbLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

// TestMobileSwitchesPersistOnClick 守卫原生 ui.Switch 的 OnChange 持久化、WCAG >= 3:1 关闭态对比度与高频信号更新稳定。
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

	t.Run("PlaybackSwitchesPersistOnClick", func(t *testing.T) {
		a, statePath, tt := newMobileApp(t)
		a.mobileSettingsSub.Set("playback")
		tt.Frame()

		cases := []struct {
			label    string
			initVal  bool
			checkMem func() bool
			checkSt  func(*library.Store) bool
		}{
			{
				label:    "原视频（MV）叠加歌词",
				initVal:  a.mvLyricsVisible.Peek(),
				checkMem: func() bool { return a.mvLyricsVisible.Peek() },
				checkSt:  func(st *library.Store) bool { return st.MVLyricsVisible() },
			},
			{
				label:    "收藏单曲防重模式",
				initVal:  a.favoriteDedup.Peek(),
				checkMem: func() bool { return a.favoriteDedup.Peek() },
				checkSt:  func(st *library.Store) bool { return st.FavoriteDedupEnabled() },
			},
			{
				label:    "自动精简 B 站视频标题",
				initVal:  a.smartTitleClean.Peek(),
				checkMem: func() bool { return a.smartTitleClean.Peek() },
				checkSt:  func(st *library.Store) bool { return st.SmartTitleCleanEnabled() },
			},
		}

		for _, tc := range cases {
			if got := switchChecked(t, tt, tc.label); got != tc.initVal {
				t.Fatalf("switch %q initial checked=%v want %v", tc.label, got, tc.initVal)
			}
			if err := tt.Click(tc.label); err != nil {
				t.Fatalf("click switch %q: %v", tc.label, err)
			}
			tt.Frame()
			want := !tc.initVal
			for range 3 {
				bumpSig(a.libraryVer)
				tt.Frame()
			}
			if got := switchChecked(t, tt, tc.label); got != want || tc.checkMem() != want {
				t.Fatalf("switch %q after click: a11y=%v mem=%v want %v", tc.label, got, tc.checkMem(), want)
			}
			if reloaded, err := library.Open(statePath); err != nil || tc.checkSt(reloaded) != want {
				t.Fatalf("switch %q persisted=%v want %v (err=%v)", tc.label, reloaded != nil && tc.checkSt(reloaded), want, err)
			}
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("SwitchOffTrackContrastWCAG", func(t *testing.T) {
		for _, tc := range []struct {
			name  string
			dark  bool
			theme *ui.Theme
		}{
			{"light", false, lightSwitchTheme},
			{"dark", true, darkSwitchTheme},
		} {
			card := mobilePaletteFor(tc.dark).Surface
			off := tc.theme.Resolve(tc.theme.Border).Mix(tc.theme.Resolve(tc.theme.Text), 0.15).Over(card)
			if cr := contrastRatio(off, card); cr < 3.0 {
				t.Fatalf("%s switch off-track vs card contrast = %.2f:1, want >= 3.0:1", tc.name, cr)
			}
			if cr := contrastRatio(off, colorWhite); cr < 3.0 {
				t.Fatalf("%s switch off-track vs white knob contrast = %.2f:1, want >= 3.0:1", tc.name, cr)
			}
		}
	})
}

// TestMobileSegmentedBaseAndBottomNavA11y 验证 mobSegmentedControl 基于原生 ui.SegmentedBase 的无障碍角色、键盘导航与零重建预算。
func TestMobileSegmentedBaseAndBottomNavA11y(t *testing.T) {
	a := newTestApp(t)
	a.page.Set(PageDiscover)

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	// 1. 底部导航具备 RoleTabList 与 RoleTab
	if _, ok := tt.AccessByRole(ui.RoleTabList, ""); !ok {
		t.Fatalf("expected RoleTabList for mobile bottom navigation")
	}
	for _, lbl := range []string{"发现", "搜索", "曲库", "设置"} {
		if _, ok := tt.AccessByRole(ui.RoleTab, lbl); !ok {
			t.Fatalf("expected RoleTab %q in mobile bottom nav", lbl)
		}
	}

	// 2. 分段控件具备 RoleRadioGroup 与 RoleRadio (Segment)；无本地种子时默认选中「热歌」
	if _, ok := tt.AccessByRole(ui.RoleRadioGroup, ""); !ok {
		t.Fatalf("expected RoleRadioGroup for mobSegmentedControl")
	}
	hotRadio, ok := tt.AccessByRole(ui.RoleRadio, "热歌")
	if !ok || !hotRadio.Segment || !hotRadio.Checked {
		t.Fatalf("expected 热歌 to be checked RoleRadio segment, got ok=%v info=%+v", ok, hotRadio)
	}
	recRadio, ok := tt.AccessByRole(ui.RoleRadio, "推荐")
	if !ok || !recRadio.Segment || recRadio.Checked {
		t.Fatalf("expected 推荐 to be unchecked RoleRadio segment, got ok=%v info=%+v", ok, recRadio)
	}

	// 3. 点击与方向键漫游焦点切换均触发 OnChange
	if err := tt.Click("新歌"); err != nil {
		t.Fatalf("click 新歌 segment: %v", err)
	}
	tt.Frame()
	if got := a.discoverTab.Peek(); got != DiscoverTabNew {
		t.Fatalf("expected discoverTab=New after click, got %v", got)
	}
	if err := tt.Focus("新歌"); err != nil {
		t.Fatalf("focus 新歌 segment: %v", err)
	}
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if got := a.discoverTab.Peek(); got != DiscoverTabPlaylists {
		t.Fatalf("expected discoverTab=Playlists after KeyRight, got %v", got)
	}
	if plRadio, ok := tt.AccessByRole(ui.RoleRadio, "歌单"); !ok || !plRadio.Checked {
		t.Fatalf("expected 歌单 RoleRadio checked after KeyRight, got ok=%v checked=%v", ok, plRadio.Checked)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	if got := a.discoverTab.Peek(); got != DiscoverTabNew {
		t.Fatalf("expected discoverTab=New after KeyLeft, got %v", got)
	}
	assertCleanReactivity(t, tt)
}

// TestMobileScrubberPointerCancelResumesSync 验证 mobScrubber 在 PointerCancel 后复位 held，不误触发 seek 且恢复进度同步。
func TestMobileScrubberPointerCancelResumesSync(t *testing.T) {
	posSig := ui.NewSignal(10 * time.Second)
	var seekCount int
	var lastSeek time.Duration

	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(20)).Children(func() {
			mobScrubber(
				posSig.Get,
				func() time.Duration { return 100 * time.Second },
				func() float64 { return 1.0 },
				func() bool { return false },
				func() style.Color { return style.RGBA(255, 255, 255, 0.25) },
				func() style.Color { return colorWhite },
				44,
				func(d time.Duration) {
					seekCount++
					lastSeek = d
				},
			).Style(style.Width(style.Fill))
		})
	}, 360, 120)
	tt.Frame()

	sl, ok := tt.AccessByRole(ui.RoleSlider, "播放进度")
	if !ok {
		t.Fatalf("expected 播放进度 slider")
	}
	cy := sl.Bounds.Y + sl.Bounds.H/2

	// 1. 鼠标按下拖动后被取消：不触发 seekTo，且后续 posSig 变更恢复同步
	tt.Press(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.3, Y: cy}, 0)
	tt.MoveTo(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.6, Y: cy})
	tt.CancelPress()
	tt.Frame()
	if seekCount != 0 {
		t.Fatalf("expected CancelPress not to call onSeek, got count=%d last=%v", seekCount, lastSeek)
	}
	posSig.Set(42 * time.Second)
	tt.Frame()
	sl, _ = tt.AccessByRole(ui.RoleSlider, "播放进度")
	if math.Abs(sl.Now-42) > 0.5 {
		t.Fatalf("expected scrubber to resume syncing after CancelPress (now=42), got %.2f", sl.Now)
	}

	// 2. 触摸拖动后被系统取消（FingerCancel）：同样不触发 seekTo 且恢复同步
	tt.FingerDown(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.25, Y: cy})
	tt.FingerMove(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.75, Y: cy})
	tt.FingerCancel()
	tt.Frame()
	if seekCount != 0 {
		t.Fatalf("expected FingerCancel not to call onSeek, got count=%d last=%v", seekCount, lastSeek)
	}
	posSig.Set(68 * time.Second)
	tt.Frame()
	sl, _ = tt.AccessByRole(ui.RoleSlider, "播放进度")
	if math.Abs(sl.Now-68) > 0.5 {
		t.Fatalf("expected scrubber to resume syncing after FingerCancel (now=68), got %.2f", sl.Now)
	}

	// 3. 正常触摸拖动松手触发 seekTo
	tt.FingerDown(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.2, Y: cy})
	tt.FingerMove(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.8, Y: cy})
	tt.FingerUp(ui.Point{X: sl.Bounds.X + sl.Bounds.W*0.8, Y: cy})
	tt.Frame()
	if seekCount != 1 || lastSeek < 70*time.Second || lastSeek > 90*time.Second {
		t.Fatalf("expected normal touch drag to call onSeek once near 80s, got count=%d last=%v", seekCount, lastSeek)
	}
	assertCleanReactivity(t, tt)
}

// TestMobileBottomSheetScrollPullAndTouchBlur 验证 DragAxis(Vertical) 抽屉内列表滚动、顶部下拉手势交接与 beta.18 原生触控点外失焦。
func TestMobileBottomSheetScrollPullAndTouchBlur(t *testing.T) {
	t.Run("TextInputNativeTouchBlurOnSubmitButtonTap", func(t *testing.T) {
		a := newTestApp(t)
		a.page.Set(PageFavorites)
		a.mobileNewPlSheetOpen.Set(true)

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()

		if err := tt.Focus("输入歌单名称…"); err != nil {
			t.Fatalf("focus new playlist input: %v", err)
		}
		tt.Type("雨夜歌单")
		tt.Frame()
		if !tt.Focused("输入歌单名称…") {
			t.Fatalf("expected new playlist input focused while typing")
		}

		// 手指轻点提交按钮：beta.18 在 OnClick 前自动失焦并正常创建歌单（无需手动 c.Blur()）
		submitRect, ok := tt.Find("创建歌单")
		if !ok {
			t.Fatalf("expected 创建歌单 button")
		}
		pt := submitRect.Center()
		tt.FingerDown(pt)
		tt.FingerUp(pt)
		tt.Frame()

		if a.mobileNewPlSheetOpen.Peek() {
			t.Fatalf("expected new playlist sheet closed after tap submit")
		}
		if pls := a.store.Playlists(); len(pls) != 1 || pls[0].Name != "雨夜歌单" {
			t.Fatalf("expected playlist 雨夜歌单 created, got %+v", pls)
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("InnerScrollViewAndTopPullToDismiss", func(t *testing.T) {
		a := newTestApp(t)
		a.isHeadless = false // 启用完整拖拽手势路径验证 DragAxis(Vertical) 交接
		tr := bilibili.Track{BVID: "BV1MOB00099", CID: 9001, Title: "海阔天空", Artist: "Beyond", Duration: 326, Page: 1, TotalPages: 3}
		pl, err := a.store.CreatePlaylist("粤语经典", []bilibili.Track{tr})
		if err != nil {
			t.Fatalf("CreatePlaylist: %v", err)
		}
		a.openMobileTrackActionSheet(tr, pl.ID, false, nil)

		tt := ui.NewTester(a.View, 360, 560)
		tt.Frame()
		tt.Advance(400 * time.Millisecond)

		copyRow, ok := tt.AccessByRole(ui.RoleButton, "复制 B 站链接")
		if !ok {
			t.Fatalf("expected 复制 B 站链接 row in track action sheet")
		}
		// 1. 向上轻扫内部 ScrollView 应正常滚动而不误关抽屉
		cx := copyRow.Bounds.X + copyRow.Bounds.W/2
		startY := copyRow.Bounds.Y + copyRow.Bounds.H/2
		origCopyY := copyRow.Bounds.Y
		tt.FingerDown(ui.Point{X: cx, Y: startY})
		tt.FingerMove(ui.Point{X: cx, Y: startY - 30})
		tt.FingerMove(ui.Point{X: cx, Y: startY - 90})
		tt.FingerUp(ui.Point{X: cx, Y: startY - 90})
		tt.Advance(400 * time.Millisecond)
		if !a.hasMobileSheetOpen() {
			t.Fatalf("upward scroll inside sheet ScrollView must not dismiss sheet")
		}
		if movedRow, ok := tt.AccessByRole(ui.RoleButton, "复制 B 站链接"); !ok || movedRow.Bounds.Y >= origCopyY-10 {
			t.Fatalf("expected inner ScrollView to scroll content up (origY=%.1f, now=%.1f, ok=%v)", origCopyY, movedRow.Bounds.Y, ok)
		}

		// 滚回顶部（dy < 0 回到 scrollY == 0）后，自内容区向下拖拽经 dragAlong 交接给 sheet 的 DragAxis(Vertical) 关闭抽屉
		tt.Scroll(ui.Point{X: cx, Y: startY}, 0, -400)
		tt.Frame()
		topRow, ok := tt.AccessByRole(ui.RoleButton, "添加到歌单…")
		if !ok {
			t.Fatalf("expected 添加到歌单… visible after scrolling back to top")
		}
		pullX := topRow.Bounds.X + topRow.Bounds.W/2
		pullY := topRow.Bounds.Y + topRow.Bounds.H/2
		tt.FingerDown(ui.Point{X: pullX, Y: pullY})
		for step := 1; step <= 8; step++ {
			tt.Advance(16 * time.Millisecond)
			tt.FingerMove(ui.Point{X: pullX, Y: pullY + float32(step*22)})
		}
		tt.FingerUp(ui.Point{X: pullX, Y: pullY + 180})
		tt.Frame()
		if a.hasMobileSheetOpen() {
			t.Fatalf("expected top-of-list pull-down to dismiss sheet via DragAxis(Vertical) dragAlong handoff")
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
