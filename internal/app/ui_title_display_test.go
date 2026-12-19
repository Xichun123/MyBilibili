package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/plimport"
)

func TestSmartTitleDisplayToggleImportAndEditDesktopAndMobile(t *testing.T) {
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
	t.Cleanup(a.Close)

	// 1. 模拟跨平台歌单导入保存：原平台（QQ音乐）歌名/歌手应自动落库覆盖 B 站长标题展示
	importedBiliTrack := bilibili.Track{
		BVID:     "BV1IMP99901",
		CID:      50001,
		Title:    "【4K60FPS/Hi-Res无损】戴上耳机感受宇宙级温柔！周杰伦《晴天》官方MV高清修复版",
		Artist:   "怀旧搬运君",
		Duration: 269,
		Page:     1,
	}
	a.dataMu.Lock()
	a.importSource = &plimport.SourcePlaylist{
		Platform: plimport.PlatformQQ,
		Name:     "青春单曲循环",
	}
	a.importItems = []importRowState{
		{
			Checked: true,
			Result: plimport.MatchResult{
				Source: plimport.SourceTrack{
					Title:  "晴天",
					Artist: "周杰伦",
				},
				Selected: &importedBiliTrack,
			},
		},
	}
	a.dataMu.Unlock()
	a.importTargetMode.Set(0)
	a.importPlaylistName.Set("青春单曲循环")
	a.SaveImportedPlaylist()

	if ov, ok := a.store.TrackMetaOverrideForTrack(importedBiliTrack); !ok || ov.Title != "晴天" || ov.Artist != "周杰伦" || ov.Source != "import" {
		t.Fatalf("expected SaveImportedPlaylist to save import track meta override, got %+v ok=%v", ov, ok)
	}

	// 2. 构造日常 B 站曲目（含超长营销标题、日文引号、以及非歌曲白噪音），加入「我喜欢的音乐」并起播
	longLiveTrack := bilibili.Track{
		BVID:     "BV1LONG0002",
		CID:      50002,
		Title:    "【4K60帧/Hi-Res无损】听了十年的青春回忆！全网最清晰《十年》陈奕迅 2003红馆演唱会现场Live",
		Artist:   "港乐档案馆",
		Duration: 205,
		Page:     1,
	}
	jpTrack := bilibili.Track{
		BVID:     "BV1JP000003",
		CID:      50003,
		Title:    "【中日双语】米津玄师「Lemon」官方MV (Hi-Res无损)",
		Artist:   "日音搬运",
		Duration: 256,
		Page:     1,
	}
	whiteNoiseTrack := bilibili.Track{
		BVID:     "BV1WN000004",
		CID:      50004,
		Title:    "【自习室白噪音】下雨天咖啡馆学习专注2小时",
		Artist:   "专注空间",
		Duration: 7200,
		Page:     1,
	}
	for _, tr := range []bilibili.Track{importedBiliTrack, longLiveTrack, jpTrack, whiteNoiseTrack} {
		_, _ = a.store.ToggleFavorite(tr)
	}

	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{longLiveTrack, importedBiliTrack, jpTrack, whiteNoiseTrack}, 0)
	bumpSig(a.playerVer)
	a.page.Set(PageFavorites)

	// 校验系统媒体解析输出：默认开启精简后直接给锁屏/车机干净歌名+歌手
	metaLive := a.resolveTrackDisplayRaw(longLiveTrack)
	if metaLive.Title != "十年 (Live)" || metaLive.Artist != "陈奕迅" || !metaLive.IsSimplified {
		t.Fatalf("unexpected resolved live track meta: %+v", metaLive)
	}

	// 3. 桌面端渲染与默认精简校验
	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	tt.Frame()

	for _, want := range []string{"晴天", "周杰伦 · 怀旧搬运君", "十年 (Live)", "陈奕迅 · 港乐档案馆", "Lemon", "米津玄师 · 日音搬运", "【自习室白噪音】下雨天咖啡馆学习专注2小时"} {
		if !tt.HasText(want) {
			t.Fatalf("desktop favorites missing %q; texts=%q", want, tt.Texts())
		}
	}

	// 4. 在桌面端设置页关闭「自动精简 B 站视频标题」：日常 B 站曲目切回原标题，导入曲目仍保持原平台歌名
	a.page.Set(PageSettings)
	tt.Frame()
	if !tt.HasText("自动精简 B 站视频标题") {
		t.Fatalf("desktop settings missing smart title toggle")
	}
	if err := tt.Click("自动精简 B 站视频标题"); err != nil {
		t.Fatalf("click set-smart-title off: %v", err)
	}
	tt.Frame()
	if a.smartTitleClean.Peek() || a.store.SmartTitleCleanEnabled() {
		t.Fatalf("expected smartTitleClean to persist false after toggle")
	}

	a.page.Set(PageFavorites)
	tt.Frame()
	if !tt.HasText(longLiveTrack.Title) {
		t.Fatalf("expected raw Bilibili title when smart clean is OFF, texts=%q", tt.Texts())
	}
	if !tt.HasText("晴天") {
		t.Fatalf("imported playlist track should retain clean source title even when auto-clean is OFF, texts=%q", tt.Texts())
	}

	// 重新开启自动精简
	a.SetSmartTitleCleanEnabled(true)
	tt.Frame()
	if !tt.HasText("十年 (Live)") {
		t.Fatalf("expected smart cleaned title after turning switch back ON, texts=%q", tt.Texts())
	}

	// 5. 桌面端右键菜单 -> 「编辑歌名 / 歌手…」-> 弹窗显示完整原题并支持保存与恢复默认
	tt.SetSystemMenus(true)
	tt.Frame()
	if err := tt.RightClick("十年 (Live)"); err != nil {
		t.Fatalf("RightClick cleaned favorite row: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Menu(), "编辑歌名 / 歌手…") {
		t.Fatalf("context menu missing 编辑歌名 / 歌手…; got=%v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("编辑歌名 / 歌手…"); err != nil {
		t.Fatalf("ChooseMenuItem 编辑歌名 / 歌手…: %v", err)
	}
	tt.Frame()
	if !a.editTrackModalOpen.Peek() {
		t.Fatalf("expected desktop edit track modal to open")
	}
	if !tt.HasText("编辑歌名与歌手") || !tt.HasText(longLiveTrack.Title) {
		t.Fatalf("edit modal should display full original Bilibili title; texts=%q", tt.Texts())
	}

	a.editTrackTitleInput.Set("十年（红馆珍藏版）")
	a.editTrackArtistInput.Set("陈奕迅")
	tt.Frame()
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click editmeta save: %v", err)
	}
	tt.Frame()
	if a.editTrackModalOpen.Peek() {
		t.Fatalf("expected edit modal to close after save")
	}
	if !tt.HasText("十年（红馆珍藏版）") {
		t.Fatalf("expected updated manual title in list and player bar; texts=%q", tt.Texts())
	}

	// 重新打开弹窗并点击「恢复默认」
	a.OpenEditTrackMeta(longLiveTrack)
	tt.Frame()
	if !tt.HasText("手动编辑") || !tt.HasText("恢复默认") {
		t.Fatalf("expected 手动编辑 badge and 恢复默认 button; texts=%q", tt.Texts())
	}
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatalf("click 恢复默认: %v", err)
	}
	tt.Frame()
	if !tt.HasText("十年 (Live)") {
		t.Fatalf("expected reset to restore smart cleaned title; texts=%q", tt.Texts())
	}

	// 6. 桌面端全屏播放页显示干净歌名、原视频溯源提示与编辑按钮；并验证网易云绑定即时刷新展示
	a.nowPlayingOpen.Set(true)
	tt.Frame()
	if !tt.HasText("十年 (Live)") || !tt.HasText("原视频："+longLiveTrack.Title) {
		t.Fatalf("desktop Now Playing missing clean title or original video caption; texts=%q", tt.Texts())
	}
	a.dataMu.Lock()
	a.lyricTrackKey = longLiveTrack.Key()
	a.dataMu.Unlock()
	a.ApplyLyricCandidate(lyrics.Candidate{
		ID:     "64634",
		Source: "网易云音乐",
		Title:  "十年",
		Artist: "陈奕迅",
	})
	tt.Frame()
	if got := a.resolveTrackDisplayRaw(longLiveTrack); got.Title != "十年" || got.Source != trackMetaSourceNetEase {
		t.Fatalf("expected NetEase binding to immediately refine display title, got %+v", got)
	}

	// 验证自动匹配到错误歌词（如《斑马，斑马》错配《董小姐》）时，绝不弹出错误的「采用网易云歌名」建议按钮
	zebraTrack := bilibili.Track{
		BVID:     "BV1ZEBRA001",
		CID:      50099,
		Title:    "《斑马，斑马》- 宋冬野 总有一首歌让你感动 2018澳大利亚专场演唱会",
		Artist:   "民谣现场",
		Duration: 310,
		Page:     1,
	}
	a.dataMu.Lock()
	a.lyricTrackKey = zebraTrack.Key()
	a.lyricDoc = &lyrics.Document{Source: "网易云音乐", Title: "董小姐", Artist: "宋冬野"}
	a.dataMu.Unlock()
	if title, _, _, ok := a.matchedSongSuggestion(zebraTrack); ok {
		t.Fatalf("mismatched auto lyric doc must not be suggested as track title, got %q", title)
	}

	assertCleanReactivity(t, tt)

	// 7. 移动端（390×844）校验：全屏播放页原题溯源、底部编辑抽屉与移动端设置开关
	a.nowPlayingOpen.Set(true)
	mt := ui.NewTester(a.View, 390, 844)
	mt.Frame()
	mt.Advance(150 * time.Millisecond)
	mt.Frame()

	if !mt.HasText("十年") || !mt.HasText("原视频："+longLiveTrack.Title) {
		t.Fatalf("mobile Now Playing missing clean title or original video caption; texts=%q", mt.Texts())
	}
	if err := mt.Click("编辑歌名与歌手"); err != nil {
		t.Fatalf("click mob-np-edit-meta: %v", err)
	}
	mt.Frame()
	if !a.editTrackModalOpen.Peek() || !mt.HasText("曲目信息与编辑") || !mt.HasText(longLiveTrack.Title) {
		t.Fatalf("mobile edit sheet should open with full original title; texts=%q", mt.Texts())
	}
	a.CloseEditTrackMeta()
	a.nowPlayingOpen.Set(false)
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("playback")
	mt.Frame()
	if !mt.HasText("自动精简 B 站视频标题") {
		t.Fatalf("mobile playback settings missing smart title toggle; texts=%q", mt.Texts())
	}
	if err := mt.Click("自动精简 B 站视频标题"); err != nil {
		t.Fatalf("click mob-set-smart-title: %v", err)
	}
	mt.Frame()
	if a.smartTitleClean.Peek() {
		t.Fatalf("expected mobile switch click to turn smartTitleClean off")
	}
}

func TestTitleDisplayVisualShots(t *testing.T) {
	shotDir := strings.TrimSpace(os.Getenv("MYBILI_TITLE_SHOTS_DIR"))
	if shotDir == "" {
		t.Skip("set MYBILI_TITLE_SHOTS_DIR to render visual audit screenshots")
	}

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
	t.Cleanup(a.Close)

	tracks := []bilibili.Track{
		{
			BVID:     "BV1VIS00001",
			CID:      60001,
			Title:    "【4K60FPS/Hi-Res无损】戴上耳机感受宇宙级温柔！周杰伦《晴天》官方MV高清修复版",
			Artist:   "怀旧搬运君",
			Duration: 269,
			Page:     1,
		},
		{
			BVID:     "BV1VIS00002",
			CID:      60002,
			Title:    "【4K60帧/Hi-Res无损】听了十年的青春回忆！全网最清晰《十年》陈奕迅 2003红馆演唱会现场Live",
			Artist:   "港乐档案馆",
			Duration: 205,
			Page:     1,
		},
		{
			BVID:     "BV1VIS00003",
			CID:      60003,
			Title:    "【中日双语】米津玄师「Lemon」官方MV (Hi-Res无损)",
			Artist:   "日音搬运",
			Duration: 256,
			Page:     1,
		},
		{
			BVID:     "BV1VIS00004",
			CID:      60004,
			Title:    "【高音质】林俊杰 - 江南 (翻唱版 建议佩戴耳机)",
			Artist:   "翻唱翻弹社",
			Duration: 268,
			Page:     1,
		},
		{
			BVID:     "BV1VIS00005",
			CID:      60005,
			Title:    "【自习室白噪音】下雨天咖啡馆学习专注2小时",
			Artist:   "专注空间",
			Duration: 7200,
			Page:     1,
		},
	}
	// 第一首模拟跨平台导入保存，第二首挂网易云匹配便于展示一键填入建议
	_ = a.store.SetTrackMetaOverrides(map[string]library.TrackMetaOverride{
		tracks[0].Key(): {Title: "晴天", Artist: "周杰伦", Source: "import"},
	}, false)
	_ = a.store.SetNetEaseBinding(tracks[1].Key(), library.NetEaseBinding{
		SongID: "64634",
		Title:  "十年",
		Artist: "陈奕迅",
	})
	for _, tr := range tracks {
		_, _ = a.store.ToggleFavorite(tr)
	}
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue(tracks, 1)
	bumpSig(a.playerVer)
	bumpSig(a.titleMetaVer)

	// 1. 宽矮桌面深色 1440×720：曲目列表 + 底部播放条（精简歌名与歌手）
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.page.Set(PageFavorites)
	t1 := ui.NewTester(a.View, 1440, 720)
	t1.Frame()
	t1.Advance(150 * time.Millisecond)
	t1.Frame()
	saveTestPNG(t, t1, filepath.Join(shotDir, "01-desk-wide-short-1440x720-dark-list.png"))

	// 2. 桌面浅色 1280×860：设置页（展示「自动精简 B 站视频标题」开关）
	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.page.Set(PageSettings)
	t2 := ui.NewTester(a.View, 1280, 860)
	t2.Frame()
	// 向下滚动一点让播放与体验区（含新开关）完整落入视口中央
	t2.Scroll(ui.Point{X: 700, Y: 400}, 0, -420)
	t2.Frame()
	saveTestPNG(t, t2, filepath.Join(shotDir, "02-desk-1280x860-light-settings.png"))

	// 3. 桌面深色 1280×860：全屏正在播放页（精简标题 + 原视频溯源行 + 编辑图标）
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.nowPlayingOpen.Set(true)
	t3 := ui.NewTester(a.View, 1280, 860)
	t3.Frame()
	t3.Advance(150 * time.Millisecond)
	t3.Frame()
	saveTestPNG(t, t3, filepath.Join(shotDir, "03-desk-1280x860-dark-nowplaying.png"))

	// 4. 桌面深色 1280×860：编辑歌名与歌手弹窗（完整原视频标题 + 来源徽标 + 一键填入建议）
	a.OpenEditTrackMeta(tracks[1])
	t3.Frame()
	t3.Advance(150 * time.Millisecond)
	t3.Frame()
	saveTestPNG(t, t3, filepath.Join(shotDir, "04-desk-1280x860-dark-edit-modal.png"))

	// 5. 桌面窄窗浅色 768×800：编辑弹窗（导入曲目带「恢复默认」按钮）
	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.nowPlayingOpen.Set(false)
	a.page.Set(PageFavorites)
	a.OpenEditTrackMeta(tracks[0])
	t5 := ui.NewTester(a.View, 768, 800)
	t5.Frame()
	t5.Advance(150 * time.Millisecond)
	t5.Frame()
	saveTestPNG(t, t5, filepath.Join(shotDir, "05-desk-narrow-768x800-light-edit-modal.png"))
	a.CloseEditTrackMeta()

	// 6. 移动端深色 390×844：我喜欢的音乐列表 + 迷你播放条
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.page.Set(PageFavorites)
	t6 := ui.NewTester(a.View, 390, 844)
	t6.Frame()
	t6.Advance(150 * time.Millisecond)
	t6.Frame()
	saveTestPNG(t, t6, filepath.Join(shotDir, "06-mobile-390x844-dark-list.png"))

	// 7. 移动端深色 390×844：全屏播放页（精简标题 + 原视频行 + 编辑按钮）
	a.nowPlayingOpen.Set(true)
	t6.Frame()
	t6.Advance(150 * time.Millisecond)
	t6.Frame()
	saveTestPNG(t, t6, filepath.Join(shotDir, "07-mobile-390x844-dark-nowplaying.png"))

	// 8. 移动端浅色 390×844：曲目信息与编辑底部抽屉
	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.nowPlayingOpen.Set(false)
	a.OpenEditTrackMeta(tracks[0])
	t8 := ui.NewTester(a.View, 390, 844)
	t8.Frame()
	t8.Advance(150 * time.Millisecond)
	t8.Frame()
	saveTestPNG(t, t8, filepath.Join(shotDir, "08-mobile-390x844-light-edit-sheet.png"))
	a.CloseEditTrackMeta()

	// 9. 移动端浅色 390×844：播放与音质二级设置页（自动精简开关）
	a.page.Set(PageSettings)
	a.mobileSettingsSub.Set("playback")
	t9 := ui.NewTester(a.View, 390, 844)
	t9.Frame()
	t9.Scroll(ui.Point{X: 195, Y: 450}, 0, 600)
	t9.Frame()
	saveTestPNG(t, t9, filepath.Join(shotDir, "09-mobile-390x844-light-settings.png"))
}
