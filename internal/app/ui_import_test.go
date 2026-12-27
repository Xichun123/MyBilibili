package app

import (
	"context"
	"net/http"
	"net/http/httptest"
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

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newImportMockEnv(t *testing.T) *App {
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
			_, _ = w.Write([]byte(`{"code":200,"songs":[{"id":186017,"name":"晴天","dt":269000,"ar":[{"name":"周杰伦"}],"al":{"name":"叶惠美"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	a := newTestApp(t)
	mockClient := &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			clone := req.Clone(req.Context())
			clone.URL.Scheme = "http"
			clone.URL.Host = strings.TrimPrefix(srv.URL, "http://")
			return srv.Client().Transport.RoundTrip(clone)
		}),
	}
	searcher := &fakeImportBiliSearcher{
		fn: func(_ context.Context, keyword string, _ int) ([]bilibili.SearchMatchVideo, bool, error) {
			switch {
			case strings.Contains(keyword, "晴天"):
				return []bilibili.SearchMatchVideo{
					{Track: bilibili.Track{BVID: "BV1qingtian", CID: 1001, Title: "周杰伦《晴天》官方MV 4K修复 高音质", Artist: "杰威尔音乐", Duration: 270}, TypeID: 193, TypeName: "MV", PlayCount: 800000},
				}, false, nil
			case strings.Contains(keyword, "江南"):
				return []bilibili.SearchMatchVideo{
					{Track: bilibili.Track{BVID: "BV1jiangnanLive", CID: 2001, Title: "林俊杰《江南》演唱会 Live 现场版", Artist: "音乐现场", Duration: 300}, TypeID: 29, TypeName: "音乐现场", PlayCount: 300000},
					{Track: bilibili.Track{BVID: "BV1jiangnanMV", CID: 2002, Title: "林俊杰《江南》官方MV 高音质", Artist: "海蝶音乐", Duration: 268}, TypeID: 193, TypeName: "MV", PlayCount: 500000},
				}, false, nil
			case strings.Contains(keyword, "手动重搜"):
				return []bilibili.SearchMatchVideo{
					{Track: bilibili.Track{BVID: "BV1manual999", CID: 3001, Title: "冷门小众纯享曲 独立乐队 完整版", Artist: "独立音乐人", Duration: 212}, TypeID: 130, TypeName: "音乐综合", PlayCount: 15000},
				}, false, nil
			default:
				return nil, false, nil
			}
		},
	}

	a.importParser = plimport.NewParserWithClient(mockClient)
	a.importMatcher = plimport.NewMatcher(searcher, &plimport.MatcherOptions{MinDelay: 0, Jitter: 0, RetryBackoff: 0})
	a.importSwapSearcher = searcher
	return a
}

func waitImportDone(t *testing.T, a *App, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		a.dataMu.RLock()
		done := a.importSource != nil && !a.importParsing && !a.importMatching && summarizeImportRows(a.importItems).Pending == 0
		a.dataMu.RUnlock()
		if done {
			tt.Frame()
			tt.Frame()
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for import matching to finish")
}

func TestPlaylistImportMatchSwapAndSaveFlow(t *testing.T) {
	a := newImportMockEnv(t)
	desk := ui.NewTester(a.View, 1280, 860)
	defer desk.Close()
	desk.Frame()

	if err := desk.Click("导入歌单"); err != nil {
		t.Fatalf("click sidebar 导入歌单: %v", err)
	}
	desk.Frame()

	// 粘贴网易云分享链接 -> 解析与自动匹配（含已匹配、未匹配、重复项自动取消勾选）
	a.importInput.Set("分享测试的歌单「深夜循环精选」https://music.163.com/#/playlist?id=24381616")
	desk.Frame()
	if err := desk.Click("解析并匹配 B 站曲目"); err != nil {
		t.Fatalf("click 解析并匹配: %v", err)
	}
	waitImportDone(t, a, desk)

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

	// 筛选未匹配 -> 手动换源搜索并选用
	if err := desk.Click("未匹配 (1)"); err != nil {
		t.Fatalf("click 未匹配: %v", err)
	}
	if err := desk.Click("手动搜 冷门小众纯享曲"); err != nil {
		t.Fatalf("click 手动搜: %v", err)
	}
	desk.Frame()
	a.importSwapSearchInput.Set("手动重搜")
	if err := desk.Click("搜索 B 站"); err != nil {
		t.Fatalf("click 搜索 B 站: %v", err)
	}
	waitCondition(t, 2*time.Second, func() bool {
		desk.Frame()
		return desk.HasText("独立音乐人")
	})
	if err := desk.Click("选用"); err != nil {
		t.Fatalf("click 选用: %v", err)
	}
	desk.Frame()
	if a.importSwapModalOpen.Peek() {
		t.Fatalf("expected swap modal closed after pick")
	}

	// 保存新歌单：按顺序写入 3 首（跳过重复项）并自动持久化网易云 SongID 绑定
	if err := desk.Click("保存已选 (3 首)"); err != nil {
		t.Fatalf("click 保存已选: %v", err)
	}
	desk.Frame()
	pls := a.store.Playlists()
	if a.page.Peek() != PagePlaylist || len(pls) != 1 || pls[0].Name != "深夜循环精选" || len(pls[0].Tracks) != 3 {
		t.Fatalf("unexpected saved playlist: page=%v pls=%+v", a.page.Peek(), pls)
	}
	if pls[0].Tracks[0].BVID != "BV1qingtian" || pls[0].Tracks[1].BVID != "BV1jiangnanMV" || pls[0].Tracks[2].BVID != "BV1manual999" {
		t.Fatalf("unexpected saved track order: %+v", pls[0].Tracks)
	}
	if b, ok := a.store.NetEaseBinding(pls[0].Tracks[0].Key()); !ok || b.SongID != "186016" {
		t.Fatalf("expected automatic NetEase binding persisted, got %+v ok=%v", b, ok)
	}

	// 搜索框粘贴外部歌单链接应自动路由至导入页
	a.RunSearch("分享歌单 https://music.163.com/#/playlist?id=24381616")
	waitImportDone(t, a, desk)
	if a.page.Peek() != PageImport {
		t.Fatalf("expected RunSearch external playlist URL to jump to PageImport")
	}
	assertCleanReactivity(t, desk)
}
