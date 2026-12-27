package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/lyrics"
	"mybilibili/internal/plimport"
)

func TestSmartTitleOverridePriorityAndEdit(t *testing.T) {
	a := newTestApp(t)

	// 1. 跨平台导入保存的曲目自动写入 source="import" 覆盖记录
	importedTrack := bilibili.Track{
		BVID:     "BV1IMP99901",
		CID:      50001,
		Title:    "【4K60FPS/Hi-Res无损】戴上耳机感受宇宙级温柔！周杰伦《晴天》官方MV高清修复版",
		Artist:   "怀旧搬运君",
		Duration: 269,
		Page:     1,
	}
	a.dataMu.Lock()
	a.importSource = &plimport.SourcePlaylist{Platform: plimport.PlatformQQ, Name: "青春单曲循环"}
	a.importItems = []importRowState{{
		Checked: true,
		Result: plimport.MatchResult{
			Source:   plimport.SourceTrack{Title: "晴天", Artist: "周杰伦"},
			Selected: &importedTrack,
		},
	}}
	a.dataMu.Unlock()
	a.importTargetMode.Set(0)
	a.importPlaylistName.Set("青春单曲循环")
	a.SaveImportedPlaylist()

	if ov, ok := a.store.TrackMetaOverrideForTrack(importedTrack); !ok || ov.Title != "晴天" || ov.Artist != "周杰伦" || ov.Source != "import" {
		t.Fatalf("expected import track meta override persisted, got %+v ok=%v", ov, ok)
	}

	// 2. 日常 B 站营销长标题与白噪音对比：默认开启自动精简时只精简音乐标题，保留白噪音原标题
	longLiveTrack := bilibili.Track{
		BVID:     "BV1LONG0002",
		CID:      50002,
		Title:    "【4K60帧/Hi-Res无损】听了十年的青春回忆！全网最清晰《十年》陈奕迅 2003红馆演唱会现场Live",
		Artist:   "港乐档案馆",
		Duration: 205,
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
	for _, tr := range []bilibili.Track{importedTrack, longLiveTrack, whiteNoiseTrack} {
		_, _ = a.store.ToggleFavorite(tr)
	}
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{longLiveTrack, importedTrack, whiteNoiseTrack}, 0)
	bumpSig(a.playerVer)
	a.page.Set(PageFavorites)

	if meta := a.resolveTrackDisplayRaw(longLiveTrack); meta.Title != "十年 (Live)" || meta.Artist != "陈奕迅" || !meta.IsSimplified {
		t.Fatalf("unexpected resolved live track meta: %+v", meta)
	}

	tt := ui.NewTester(a.View, 1280, 860)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	tt.Frame()
	for _, want := range []string{"晴天", "周杰伦 · 怀旧搬运君", "十年 (Live)", "陈奕迅 · 港乐档案馆", whiteNoiseTrack.Title} {
		if !tt.HasText(want) {
			t.Fatalf("favorites missing %q; texts=%q", want, tt.Texts())
		}
	}

	// 3. 关闭自动精简后，日常 B 站曲目恢复原标题，但跨平台导入曲目仍保留干净原歌名
	a.SetSmartTitleCleanEnabled(false)
	tt.Frame()
	if !tt.HasText(longLiveTrack.Title) || !tt.HasText("晴天") {
		t.Fatalf("expected raw Bilibili title and preserved import title when smart clean OFF, texts=%q", tt.Texts())
	}
	a.SetSmartTitleCleanEnabled(true)
	tt.Frame()

	// 4. 手动编辑优先级高于自动精简；恢复默认退回自动精简
	tt.SetSystemMenus(true)
	if err := tt.RightClick("十年 (Live)"); err != nil {
		t.Fatalf("RightClick favorite row: %v", err)
	}
	if !slices.Contains(tt.Menu(), "编辑歌名 / 歌手…") {
		t.Fatalf("context menu missing 编辑歌名 / 歌手…; got=%v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("编辑歌名 / 歌手…"); err != nil {
		t.Fatalf("ChooseMenuItem 编辑歌名 / 歌手…: %v", err)
	}
	tt.Frame()
	if !a.editTrackModalOpen.Peek() || !tt.HasText(longLiveTrack.Title) {
		t.Fatalf("expected edit modal open with full original Bilibili title")
	}

	a.editTrackTitleInput.Set("十年（红馆珍藏版）")
	a.editTrackArtistInput.Set("陈奕迅")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click editmeta save: %v", err)
	}
	tt.Frame()
	if a.editTrackModalOpen.Peek() || !tt.HasText("十年（红馆珍藏版）") {
		t.Fatalf("expected manual title applied and modal closed")
	}

	a.OpenEditTrackMeta(longLiveTrack)
	tt.Frame()
	if err := tt.Click("恢复默认"); err != nil {
		t.Fatalf("click 恢复默认: %v", err)
	}
	tt.Frame()
	if !tt.HasText("十年 (Live)") {
		t.Fatalf("expected reset to restore smart cleaned title")
	}

	// 5. 网易云绑定即时精炼显示名；但自动匹配错词绝不给出误导性改名建议
	a.dataMu.Lock()
	a.lyricTrackKey = longLiveTrack.Key()
	a.dataMu.Unlock()
	a.ApplyLyricCandidate(lyrics.Candidate{ID: "64634", Source: "网易云音乐", Title: "十年", Artist: "陈奕迅"})
	if got := a.resolveTrackDisplayRaw(longLiveTrack); got.Title != "十年" || got.Source != trackMetaSourceNetEase {
		t.Fatalf("expected NetEase binding to refine display title, got %+v", got)
	}

	zebraTrack := bilibili.Track{
		BVID:   "BV1ZEBRA001",
		CID:    50099,
		Title:  "《斑马，斑马》- 宋冬野 2018澳大利亚专场演唱会",
		Artist: "民谣现场",
	}
	a.dataMu.Lock()
	a.lyricTrackKey = zebraTrack.Key()
	a.lyricDoc = &lyrics.Document{Source: "网易云音乐", Title: "董小姐", Artist: "宋冬野"}
	a.dataMu.Unlock()
	if title, _, _, ok := a.matchedSongSuggestion(zebraTrack); ok {
		t.Fatalf("mismatched auto lyric doc must not be suggested as track title, got %q", title)
	}

	assertCleanReactivity(t, tt)
}
