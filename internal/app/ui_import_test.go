package app

import (
	"context"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/plimport"
)

type fakeImportBiliSearcher struct {
	fn func(ctx context.Context, keyword string, page int) ([]bilibili.SearchMatchVideo, bool, error)
}

func (f *fakeImportBiliSearcher) SearchMatchCandidates(ctx context.Context, keyword string, page int) ([]bilibili.SearchMatchVideo, bool, error) {
	return f.fn(ctx, keyword, page)
}

func newImportMockEnv(t *testing.T) (*App, func()) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v6/playlist/detail":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"playlist": {
					"id": 24381616,
					"name": "深夜循环精选",
					"creator": {"nickname": "测试听友"},
					"trackCount": 4,
					"tracks": [
						{"id": 186016, "name": "晴天", "dt": 269000, "ar": [{"name": "周杰伦"}], "al": {"name": "叶惠美"}},
						{"id": 108475, "name": "江南", "dt": 268000, "ar": [{"name": "林俊杰"}], "al": {"name": "第二天堂"}},
						{"id": 999001, "name": "冷门小众纯享曲", "dt": 210000, "ar": [{"name": "独立乐队"}], "al": {"name": "Demo"}},
						{"id": 186016, "name": "晴天 (重听)", "dt": 269000, "ar": [{"name": "周杰伦"}], "al": {"name": "叶惠美"}}
					],
					"trackIds": [{"id": 186016}, {"id": 108475}, {"id": 999001}, {"id": 186017}]
				}
			}`))
		case "/api/v3/song/detail":
			_, _ = w.Write([]byte(`{
				"code": 200,
				"songs": [
					{"id": 186017, "name": "晴天", "dt": 269000, "ar": [{"name": "周杰伦"}], "al": {"name": "叶惠美"}}
				]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))

	dir := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(dir, "state.json"),
		CacheDir:        filepath.Join(dir, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		srv.Close()
		t.Fatalf("app.New: %v", err)
	}

	parser := plimport.NewParserWithClient(srv.Client())
	// 通过非导出字段设置 mock 地址改由自定义 Transport 重定向 music.163.com 请求到 srv
	mockClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = "http"
			clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
			return srv.Client().Transport.RoundTrip(clone)
		}),
	}
	parser = plimport.NewParserWithClient(mockClient)
	searcher := &fakeImportBiliSearcher{
		fn: func(_ context.Context, keyword string, _ int) ([]bilibili.SearchMatchVideo, bool, error) {
			switch {
			case strings.Contains(keyword, "晴天"):
				return []bilibili.SearchMatchVideo{
					{
						Track:     bilibili.Track{BVID: "BV1qingtian", CID: 1001, Title: "周杰伦《晴天》官方MV 4K修复 高音质", Artist: "杰威尔音乐", Duration: 270},
						TypeID:    193,
						TypeName:  "MV",
						PlayCount: 800000,
					},
					{
						Track:     bilibili.Track{BVID: "BV1qtCover", CID: 1002, Title: "【女声翻唱】晴天 - 周杰伦 Cover", Artist: "翻唱UP", Duration: 268},
						TypeID:    31,
						TypeName:  "翻唱",
						PlayCount: 200000,
					},
				}, false, nil
			case strings.Contains(keyword, "江南"):
				return []bilibili.SearchMatchVideo{
					{
						Track:     bilibili.Track{BVID: "BV1jiangnanLive", CID: 2001, Title: "林俊杰《江南》演唱会 Live 现场版", Artist: "音乐现场", Duration: 300},
						TypeID:    29,
						TypeName:  "音乐现场",
						PlayCount: 300000,
					},
					{
						Track:     bilibili.Track{BVID: "BV1jiangnanMV", CID: 2002, Title: "林俊杰《江南》官方MV 高音质", Artist: "海蝶音乐", Duration: 268},
						TypeID:    193,
						TypeName:  "MV",
						PlayCount: 500000,
					},
				}, false, nil
			case strings.Contains(keyword, "手动重搜"):
				return []bilibili.SearchMatchVideo{
					{
						Track:     bilibili.Track{BVID: "BV1manual999", CID: 3001, Title: "冷门小众纯享曲 独立乐队 完整版", Artist: "独立音乐人", Duration: 212},
						TypeID:    130,
						TypeName:  "音乐综合",
						PlayCount: 15000,
					},
				}, false, nil
			default:
				return nil, false, nil
			}
		},
	}

	a.importParser = parser
	a.importMatcher = plimport.NewMatcher(searcher, &plimport.MatcherOptions{MinDelay: 0, Jitter: 0, RetryBackoff: 0})
	a.importSwapSearcher = searcher

	cleanup := func() {
		a.Close()
		srv.Close()
	}
	return a, cleanup
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func waitImportDone(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		a.dataMu.RLock()
		parsing := a.importParsing
		matching := a.importMatching
		hasSrc := a.importSource != nil
		st := summarizeImportRows(a.importItems)
		a.dataMu.RUnlock()
		if hasSrc && !parsing && !matching && st.Pending == 0 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for import matching to finish")
}

func TestDesktopAndMobilePlaylistImportFlow(t *testing.T) {
	a, cleanup := newImportMockEnv(t)
	defer cleanup()

	// 1. 桌面端完整流程：侧边栏进入 -> 歧义数字识别 -> 网易云解析与匹配 -> 筛选 -> 手动换源 -> 保存新歌单 + 网易云绑定
	desk := ui.NewTester(a.View, 1280, 860)
	defer desk.Close()
	desk.Frame()
	assertCleanReactivity(t, desk)

	if err := desk.Click("导入歌单"); err != nil {
		t.Fatalf("click sidebar 导入歌单: %v", err)
	}
	desk.Frame()
	assertCleanReactivity(t, desk)
	if a.page.Peek() != PageImport || !desk.HasText("导入外部歌单") {
		t.Fatalf("expected PageImport open, page=%v", a.page.Peek())
	}

	// 纯数字歧义渐进显露来源平台选择
	a.importInput.Set("7217720898")
	desk.Frame()
	if !desk.HasText("选择数字 ID 来源：") || !desk.HasText("酷狗码") {
		t.Fatalf("expected ambiguous numeric platform selector, texts=%q", desk.Texts())
	}

	// 粘贴网易云分享文案并触发解析与自动匹配
	a.importInput.Set("分享测试的歌单「深夜循环精选」https://music.163.com/#/playlist?id=24381616")
	desk.Frame()
	if !desk.HasText("已识别：网易云音乐歌单链接") {
		t.Fatalf("expected NetEase detection badge, texts=%q", desk.Texts())
	}
	if err := desk.Click("解析并匹配 B 站曲目"); err != nil {
		t.Fatalf("click 解析并匹配: %v", err)
	}
	waitImportDone(t, a, desk)
	assertCleanReactivity(t, desk)

	a.dataMu.RLock()
	items := append([]importRowState(nil), a.importItems...)
	a.dataMu.RUnlock()
	if len(items) != 4 {
		t.Fatalf("expected 4 parsed items, got %d", len(items))
	}
	if items[0].Result.Status != plimport.MatchMatched || !items[0].Checked {
		t.Fatalf("item 0 expected matched & checked, got %+v", items[0])
	}
	if items[2].Result.Status != plimport.MatchUnmatched || items[2].Checked {
		t.Fatalf("item 2 expected unmatched & unchecked, got %+v", items[2])
	}
	if items[3].Result.DuplicateOf != 0 || items[3].Checked {
		t.Fatalf("item 3 expected duplicate of 0 & auto-unchecked, got dup=%d checked=%v", items[3].Result.DuplicateOf, items[3].Checked)
	}

	// 筛选未匹配并打开换源弹窗手动重搜选用
	if err := desk.Click("未匹配 (1)"); err != nil {
		t.Fatalf("click filter 未匹配: %v", err)
	}
	desk.Frame()
	if err := desk.Click("手动搜 冷门小众纯享曲"); err != nil {
		t.Fatalf("click 手动搜: %v", err)
	}
	desk.Frame()
	if !a.importSwapModalOpen.Peek() {
		t.Fatalf("expected desktop import swap modal open")
	}

	a.importSwapSearchInput.Set("手动重搜")
	if err := desk.Click("搜索 B 站"); err != nil {
		t.Fatalf("click 搜索 B 站: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		desk.Frame()
		if desk.HasText("独立音乐人") {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !desk.HasText("独立音乐人") {
		t.Fatalf("expected manual swap search result")
	}
	if err := desk.Click("选用"); err != nil {
		t.Fatalf("click 选用: %v", err)
	}
	desk.Frame()
	if a.importSwapModalOpen.Peek() {
		t.Fatalf("expected swap modal closed after pick")
	}

	// 保存为新建歌单：应保存 3 首（跳过第 4 首重复项），并自动绑定网易云 SongID
	if err := desk.Click("保存已选 (3 首)"); err != nil {
		t.Fatalf("click 保存已选: %v", err)
	}
	desk.Frame()
	assertCleanReactivity(t, desk)
	if a.page.Peek() != PagePlaylist {
		t.Fatalf("expected navigated to PagePlaylist, got %v", a.page.Peek())
	}
	pls := a.store.Playlists()
	if len(pls) != 1 || pls[0].Name != "深夜循环精选" || len(pls[0].Tracks) != 3 {
		t.Fatalf("unexpected saved playlist: %+v", pls)
	}
	if pls[0].Tracks[0].BVID != "BV1qingtian" || pls[0].Tracks[1].BVID != "BV1jiangnanMV" || pls[0].Tracks[2].BVID != "BV1manual999" {
		t.Fatalf("unexpected saved track order: %+v", pls[0].Tracks)
	}
	if b, ok := a.store.NetEaseBinding(pls[0].Tracks[0].Key()); !ok || b.SongID != "186016" {
		t.Fatalf("expected automatic NetEase binding for imported NetEase track, got %+v ok=%v", b, ok)
	}

	// 验证搜索框粘贴外部歌单链接自动跳转导入页
	a.RunSearch("分享歌单 https://music.163.com/#/playlist?id=24381616")
	waitImportDone(t, a, desk)
	if a.page.Peek() != PageImport {
		t.Fatalf("expected RunSearch external playlist URL to jump to PageImport")
	}

	// 验证 Escape 先关换源弹窗，再从导入页返回
	a.OpenImportSwapModal(0)
	desk.Frame()
	desk.Key(0, ui.KeyEscape)
	desk.Frame()
	if a.importSwapModalOpen.Peek() {
		t.Fatalf("expected Escape to close import swap modal")
	}
	desk.Key(0, ui.KeyEscape)
	desk.Frame()
	if a.page.Peek() == PageImport {
		t.Fatalf("expected Escape to leave PageImport")
	}

	// 2. 移动端完整流程（390x844）：曲库 -> 歌单 -> 导入歌单 -> 纯文本解析 -> 换源抽屉 -> 保存
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.page.Set(PagePlaylist)
	a.mobileLibTab.Set(2)
	mob.Frame()
	assertCleanReactivity(t, mob)

	if err := mob.Click("导入歌单"); err != nil {
		t.Fatalf("mobile click 导入歌单: %v", err)
	}
	mob.Frame()
	assertCleanReactivity(t, mob)
	if a.page.Peek() != PageImport {
		t.Fatalf("expected mobile PageImport")
	}

	a.ResetImportSource()
	a.importInput.Set("晴天 - 周杰伦\n江南 - 林俊杰")
	mob.Frame()
	if err := mob.Click("解析并匹配"); err != nil {
		t.Fatalf("mobile click 解析并匹配: %v", err)
	}
	waitImportDone(t, a, mob)
	assertCleanReactivity(t, mob)

	// 打开移动端换源底部抽屉并切换候选项
	if err := mob.Click("换源"); err != nil {
		t.Fatalf("mobile click 换源: %v", err)
	}
	mob.Frame()
	if !a.importSwapModalOpen.Peek() {
		t.Fatalf("expected mobile import swap sheet open")
	}
	if err := mob.Click("选用"); err != nil {
		t.Fatalf("mobile swap pick: %v", err)
	}
	mob.Frame()
	if a.importSwapModalOpen.Peek() {
		t.Fatalf("expected mobile swap sheet closed")
	}

	// 保存到已有歌单（自动跳过与「深夜循环精选」重复的曲目）
	a.importTargetMode.Set(1)
	a.importTargetPlID.Set(pls[0].ID)
	mob.Frame()
	if err := mob.Click("保存已选 (2)"); err != nil {
		t.Fatalf("mobile click 保存已选: %v", err)
	}
	mob.Frame()
	if a.page.Peek() != PagePlaylist {
		t.Fatalf("expected mobile navigated back to PagePlaylist")
	}
}

func TestExportPlaylistImportScreenshots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("MYBILI_IMPORT_SHOTS_DIR"))
	if outDir == "" {
		t.Skip("set MYBILI_IMPORT_SHOTS_DIR to export multi-viewport import screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}

	saveShot := func(name string, tt *ui.Tester) {
		for range 8 {
			tt.Advance(40 * time.Millisecond)
			tt.Frame()
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		defer f.Close()
		if err := png.Encode(f, tt.Image()); err != nil {
			t.Fatalf("encode %s: %v", name, err)
		}
	}

	a, cleanup := newImportMockEnv(t)
	defer cleanup()
	_, _ = a.store.CreatePlaylist("我的常用歌单", nil)

	// 准备输入态截图（宽矮桌面 1440x720 深色）
	deskWide := ui.NewTester(a.View, 1440, 720)
	defer deskWide.Close()
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.OpenImportPage()
	a.importInput.Set("7217720898")
	saveShot("01-desk-1440x720-input-dark.png", deskWide)

	// 解析并构造覆盖全部状态的工作区（已匹配、待确认、未匹配、重复）
	a.importInput.Set("分享测试的歌单「深夜循环精选」https://music.163.com/#/playlist?id=24381616")
	a.ParseImportInput("")
	waitImportDone(t, a, deskWide)
	// 让第 2 首显示「待确认」状态以便视觉同时检视全部 4 种状态徽章
	a.dataMu.Lock()
	if len(a.importItems) >= 2 {
		a.importItems[1].Result.Status = plimport.MatchReview
		a.importItems[1].Result.ConfidenceReason = "现场版 · 时长差 32s"
	}
	a.dataMu.Unlock()
	bumpSig(a.importVer)

	saveShot("02-desk-1440x720-workspace-dark.png", deskWide)

	a.darkMode.Set(false)
	a.themePref.Set("light")
	saveShot("03-desk-1440x720-workspace-light.png", deskWide)

	// 常规桌面 1280x860 深色 + 换源弹窗
	deskStd := ui.NewTester(a.View, 1280, 860)
	defer deskStd.Close()
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.OpenImportSwapModal(0)
	saveShot("04-desk-1280x860-swap-modal-dark.png", deskStd)
	a.CloseImportSwapModal()

	// 窄窗桌面 768x800 浅色
	deskNarrow := ui.NewTester(a.View, 768, 800)
	defer deskNarrow.Close()
	a.darkMode.Set(false)
	a.themePref.Set("light")
	saveShot("05-desk-768x800-workspace-light.png", deskNarrow)

	// 移动端 390x844 深色（工作区）+ 浅色（换源抽屉）+ 深色（输入态）
	mob := ui.NewTester(a.View, 390, 844)
	defer mob.Close()
	a.darkMode.Set(true)
	a.themePref.Set("dark")
	saveShot("07-mob-390x844-workspace-dark.png", mob)

	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.OpenImportSwapModal(0)
	saveShot("08-mob-390x844-swap-light.png", mob)
	a.CloseImportSwapModal()

	a.darkMode.Set(true)
	a.themePref.Set("dark")
	a.ResetImportSource()
	a.importInput.Set("晴天 - 周杰伦\n江南 - 林俊杰\n海阔天空 - Beyond")
	saveShot("06-mob-390x844-input-dark.png", mob)
}
