package app

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func waitUntilFrame(t *testing.T, tt *ui.Tester, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		tt.Frame()
		tt.Advance(40 * time.Millisecond)
		if cond() {
			tt.Frame()
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("timed out after %v waiting for condition; texts=%q", timeout, tt.Texts())
	}
}

func scrollAndClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for i := 0; i < 12; i++ {
		if err := tt.Click(label); err == nil {
			tt.Frame()
			return
		}
		tt.Scroll(195, 420, 0, -280)
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if err := tt.Click(label); err != nil {
		t.Fatalf("scrollAndClick %q failed: %v; texts=%q", label, err, tt.Texts())
	}
}

// TestMobileSearchAndShortLinkE2E 端到端验证移动端完整搜索链路：
// 切换搜索页 -> 搜 UP 主触发 WBI+all/v2 合并 -> 点击「加载更多」分页去重 ->
// 切换「最多播放」排序 -> 清空并保留历史 -> 粘贴 b23.tv 短链直达详情 ->
// 粘贴 av 号直达详情 -> 失效短链自动提取标题兜底搜索。
func TestMobileSearchAndShortLinkE2E(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []string
	)
	recordReq := func(r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Host+r.URL.Path+"?"+r.URL.RawQuery)
		mu.Unlock()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/x/frontend/finger/spi", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3TEST","b_4":"B4TEST"}}`))
	})
	mux.HandleFunc("/bapis/bilibili.api.ticket.v1.Ticket/GenWebTicket", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"ticket":"TKTEST","ttl":259200,"nav":{"img":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
	})
	mux.HandleFunc("/x/web-interface/nav", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":false,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
	})
	mux.HandleFunc("/x/web-interface/wbi/search/type", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		w.Header().Set("Content-Type", "application/json")
		kw := r.URL.Query().Get("keyword")
		page := r.URL.Query().Get("page")
		order := r.URL.Query().Get("order")
		switch {
		case kw == "晴天 现场":
			_, _ = w.Write([]byte(`{"code":0,"data":{"numResults":1,"numPages":1,"result":[
				{"bvid":"BV1FALLBACK1","aid":901,"title":"<em class=\"keyword\">晴天</em> 现场兜底结果","author":"现场君","mid":88,"pic":"//i0.hdslb.com/p.jpg","duration":"04:20"}
			]}}`))
		case order == "click":
			_, _ = w.Write([]byte(`{"code":0,"data":{"numResults":50,"numPages":2,"result":[
				{"bvid":"BV1CLICKTOP01","aid":301,"title":"播放量第一的泛式名场面","author":"泛式","mid":63231,"pic":"//i0.hdslb.com/c.jpg","duration":"05:10"}
			]}}`))
		case page == "2":
			// 故意包含 1 条与第 1 页重复的 BV1MAIN00001 验证前端/应用层去重，同时追加 2 条新结果并标记到最后一页。
			_, _ = w.Write([]byte(`{"code":0,"data":{"numResults":6,"numPages":2,"result":[
				{"bvid":"BV1MAIN00001","aid":101,"title":"第1页主结果重复项","author":"路人UP","mid":11,"pic":"//i0.hdslb.com/a.jpg","duration":"03:30"},
				{"bvid":"BV1PAGE20001","aid":201,"title":"第2页新增曲目甲","author":"音乐台","mid":21,"pic":"//i0.hdslb.com/p2a.jpg","duration":"04:00"},
				{"bvid":"BV1PAGE20002","aid":202,"title":"第2页新增曲目乙","author":"音乐台","mid":22,"pic":"//i0.hdslb.com/p2b.jpg","duration":"04:15"}
			]}}`))
		default:
			_, _ = w.Write([]byte(`{"code":0,"data":{"numResults":100,"numPages":2,"result":[
				{"bvid":"BV1MAIN00001","aid":101,"title":"<em class=\"keyword\">泛式</em> 常规视频第一条","author":"路人UP","mid":11,"pic":"//i0.hdslb.com/a.jpg","duration":"03:30"},
				{"bvid":"BV1MAIN00002","aid":102,"title":"<em class=\"keyword\">泛式</em> 常规视频第二条","author":"路人UP","mid":12,"pic":"//i0.hdslb.com/b.jpg","duration":"03:45"}
			]}}`))
		}
	})
	mux.HandleFunc("/x/web-interface/wbi/search/all/v2", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("keyword") == "泛式" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"result":[
				{"result_type":"bili_user","data":[{"mid":63231,"uname":"泛式","res":[
					{"bvid":"BV1UPPINNED1","aid":100,"title":"UP主置顶最新新番导视","pic":"//i0.hdslb.com/u.jpg","duration":"06:00"}
				]}]},
				{"result_type":"video","data":[
					{"bvid":"BV1MAIN00001","aid":101,"title":"重复项","author":"路人UP","mid":11,"pic":"//i0.hdslb.com/a.jpg","duration":"03:30"},
					{"bvid":"BV1ALLV2ONLY","aid":103,"title":"综合搜索额外召回视频","author":"补漏UP","mid":13,"pic":"//i0.hdslb.com/e.jpg","duration":"04:10"}
				]}
			]}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":0,"data":{"result":[]}}`))
	})
	mux.HandleFunc("/ShareTest1", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		http.Redirect(w, r, "https://www.bilibili.com/video/BV1SHORTLINK?vd_source=e2e", http.StatusFound)
	})
	mux.HandleFunc("/NotAVideo", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		http.Redirect(w, r, "https://www.bilibili.com/", http.StatusFound)
	})
	mux.HandleFunc("/x/web-interface/view", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("aid") == "170001" {
			_, _ = w.Write([]byte(`{"code":0,"data":{"bvid":"BV17x411w7KC","aid":170001}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":-404,"message":"not found"}`))
	})
	mux.HandleFunc("/x/web-interface/wbi/view", func(w http.ResponseWriter, r *http.Request) {
		recordReq(r)
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("bvid") {
		case "BV1SHORTLINK":
			_, _ = w.Write([]byte(`{"code":0,"data":{"bvid":"BV1SHORTLINK","aid":777,"cid":77701,"title":"短链直达测试视频","desc":"短链解析成功","pic":"//i0.hdslb.com/s.jpg","duration":245,"owner":{"mid":99,"name":"短链UP"},"pages":[{"cid":77701,"page":1,"part":"正片","duration":245}]}}`))
		case "BV17x411w7KC":
			_, _ = w.Write([]byte(`{"code":0,"data":{"bvid":"BV17x411w7KC","aid":170001,"cid":279786,"title":"av号直达经典视频","desc":"av号解析成功","pic":"//i0.hdslb.com/av.jpg","duration":210,"owner":{"mid":100,"name":"经典UP"},"pages":[{"cid":279786,"page":1,"part":"P1","duration":210}]}}`))
		default:
			_, _ = w.Write([]byte(`{"code":-404,"message":"not found"}`))
		}
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()
	srvURL, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse httptest url: %v", err)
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

	// 将测试环境所有 B 站 API 与短链流量重定向到本地 mock server，拒绝真实外网请求。
	a.bili.HTTPClient().Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Host, "hdslb.com") {
			return nil, errors.New("skip cover download in offline e2e")
		}
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = srvURL.Scheme
		cloned.URL.Host = srvURL.Host
		return srv.Client().Transport.RoundTrip(cloned)
	})

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	// 1. 点击底部导航「搜索」进入移动端搜索页
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click bottom tab 搜索: %v", err)
	}
	tt.Frame()
	if a.page != PageSearch {
		t.Fatalf("expected PageSearch after clicking 搜索 tab, got %v", a.page)
	}

	// 2. 输入「泛式」并点击搜索按钮，验证 WBI search/type + all/v2 并发合并（UP主置顶 + 主列表 + 综合补充）
	a.searchInput = "泛式"
	tt.Frame()
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索: %v", err)
	}
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && len(a.searchResults) == 4
	})
	a.dataMu.RLock()
	gotOrder := []string{
		a.searchResults[0].BVID,
		a.searchResults[1].BVID,
		a.searchResults[2].BVID,
		a.searchResults[3].BVID,
	}
	a.dataMu.RUnlock()
	wantOrder := []string{"BV1UPPINNED1", "BV1MAIN00001", "BV1MAIN00002", "BV1ALLV2ONLY"}
	for i := range wantOrder {
		if gotOrder[i] != wantOrder[i] {
			t.Fatalf("unexpected merged search order at %d: got %v want %v", i, gotOrder, wantOrder)
		}
	}
	for _, want := range []string{"搜索结果 · 已加载 4 / 100", "UP主置顶最新新番导视", "综合搜索额外召回视频", "最多播放", "最新发布"} {
		if !tt.HasText(want) {
			t.Fatalf("expected mobile search text %q, texts=%q", want, tt.Texts())
		}
	}

	// 3. 滚动到底部点击「加载更多」，验证第 2 页追加去重并切换到「已显示全部搜索结果」
	scrollAndClick(t, tt, "加载更多")
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoadingMore && len(a.searchResults) == 6 && !a.searchHasMore
	})
	if !tt.HasText("第2页新增曲目甲") || !tt.HasText("第2页新增曲目乙") || !tt.HasText("已显示全部搜索结果") {
		t.Fatalf("expected page 2 tracks and end marker, texts=%q", tt.Texts())
	}

	// 4. 滚回顶部点击「最多播放」排序，验证重拉第 1 页并按 order=click 更新列表
	tt.Scroll(195, 420, 0, 1200)
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("最多播放"); err != nil {
		t.Fatalf("click 最多播放: %v", err)
	}
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && len(a.searchResults) == 1 && a.searchResults[0].BVID == "BV1CLICKTOP01"
	})
	if !tt.HasText("播放量第一的泛式名场面") {
		t.Fatalf("expected click-sorted track visible, texts=%q", tt.Texts())
	}

	// 5. 点击「清除结果」确认恢复历史记录展示
	if err := tt.Click("清除结果"); err != nil {
		t.Fatalf("click 清除结果: %v", err)
	}
	tt.Frame()
	if !tt.HasText("最近搜索") || !tt.HasText("泛式") {
		t.Fatalf("expected search history visible after clear, texts=%q", tt.Texts())
	}

	// 6. 粘贴 B 站 App 分享的 b23.tv 短链文案并点搜索 -> 自动跳转视频详情页
	a.searchInput = "【短链测试】 https://b23.tv/ShareTest1"
	tt.Frame()
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 for b23.tv: %v", err)
	}
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return a.page == PageVideoDetail && !a.detailLoading && a.detail != nil && a.detail.BVID == "BV1SHORTLINK"
	})
	if !tt.HasText("短链直达测试视频") {
		t.Fatalf("expected short-link target video detail title, texts=%q", tt.Texts())
	}

	// 7. 切回搜索页粘贴 av170001 -> 自动解析并跳转视频详情页
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("return to 搜索 tab: %v", err)
	}
	tt.Frame()
	a.searchInput = "av170001"
	tt.Frame()
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 for av170001: %v", err)
	}
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return a.page == PageVideoDetail && !a.detailLoading && a.detail != nil && a.detail.BVID == "BV17x411w7KC"
	})
	if !tt.HasText("av号直达经典视频") {
		t.Fatalf("expected av-number target video detail title, texts=%q", tt.Texts())
	}

	// 8. 粘贴非视频 b23.tv 分享文案 -> 自动剥离链接并以标题兜底搜索
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("return to 搜索 tab for fallback: %v", err)
	}
	tt.Frame()
	a.searchInput = "【晴天 现场】 https://b23.tv/NotAVideo"
	tt.Frame()
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索 for fallback share text: %v", err)
	}
	waitUntilFrame(t, tt, 5*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return a.page == PageSearch && !a.searchLoading && len(a.searchResults) == 1 && a.searchResults[0].BVID == "BV1FALLBACK1"
	})
	if !tt.HasText("晴天 现场兜底结果") {
		t.Fatalf("expected fallback keyword search result, texts=%q", tt.Texts())
	}

	// 核对真实发出的关键请求轨迹
	mu.Lock()
	joined := strings.Join(requests, "\n")
	mu.Unlock()
	for _, want := range []string{
		"/x/web-interface/wbi/search/type?",
		"/x/web-interface/wbi/search/all/v2?",
		"order=click",
		"page=2",
		"/ShareTest1",
		"bvid=BV17x411w7KC",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("expected request log to contain %q, got:\n%s", want, joined)
		}
	}
}

// TestMobileSearchLiveE2E 在 MYBILI_LIVE=1 下直连真实 B 站验证移动端 UI 交互全流程。
func TestMobileSearchLiveE2E(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live mobile search E2E")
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

	tt := ui.NewTester(a.View, 390, 844)
	tt.Frame()

	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("click 搜索 tab: %v", err)
	}
	a.searchInput = "泛式"
	tt.Frame()
	if err := tt.Click("执行搜索"); err != nil {
		t.Fatalf("click 执行搜索: %v", err)
	}
	waitUntilFrame(t, tt, 18*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && len(a.searchResults) > 0
	})

	a.dataMu.RLock()
	p1Count := len(a.searchResults)
	hasMore := a.searchHasMore
	a.dataMu.RUnlock()
	if p1Count < 25 || !hasMore {
		t.Fatalf("expected >=25 tracks and hasMore=true on page 1, got count=%d hasMore=%v", p1Count, hasMore)
	}

	// 加载第 2 页并验证无重复 BVID
	a.LoadMoreSearch()
	waitUntilFrame(t, tt, 18*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoadingMore && len(a.searchResults) > p1Count
	})
	a.dataMu.RLock()
	p2Count := len(a.searchResults)
	seen := make(map[string]struct{}, p2Count)
	for _, tr := range a.searchResults {
		if _, dup := seen[tr.BVID]; dup {
			a.dataMu.RUnlock()
			t.Fatalf("duplicate BVID found after LoadMoreSearch: %s", tr.BVID)
		}
		seen[tr.BVID] = struct{}{}
	}
	a.dataMu.RUnlock()
	t.Logf("Live mobile E2E pagination OK: p1=%d -> p2=%d unique videos", p1Count, p2Count)

	// 切换「最多播放」排序
	if err := tt.Click("最多播放"); err != nil {
		t.Fatalf("click 最多播放: %v", err)
	}
	waitUntilFrame(t, tt, 18*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return !a.searchLoading && a.searchOrder == bilibili.SearchOrderClick && len(a.searchResults) > 0
	})

	// 实测 av170001 自动直达详情页
	a.RunSearch("av170001")
	waitUntilFrame(t, tt, 18*time.Second, func() bool {
		a.dataMu.RLock()
		defer a.dataMu.RUnlock()
		return a.page == PageVideoDetail && !a.detailLoading && a.detail != nil && a.detail.BVID == "BV17x411w7KC"
	})
	t.Logf("Live mobile E2E av170001 resolved to %s (%s)", a.detail.BVID, a.detail.Title)
	_ = fmt.Sprintf("verified %d tracks", p2Count)
}

func TestSearchOrderResetHistoryGuardStaleShortLinkAndMemoryWarning(t *testing.T) {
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

	// 1. HandleMemoryWarning: foreground keeps recent covers (<=12), background clears non-current covers.
	a.coverMu.Lock()
	for i := 0; i < 20; i++ {
		u := fmt.Sprintf("https://i0.hdslb.com/cover_%02d.jpg", i)
		a.covers[u] = &cachedCover{}
		a.coverOrder = append(a.coverOrder, u)
	}
	a.coverMu.Unlock()

	a.HandleMemoryWarning()
	a.coverMu.RLock()
	fgCount := len(a.covers)
	a.coverMu.RUnlock()
	if fgCount == 0 || fgCount > 13 {
		t.Fatalf("foreground HandleMemoryWarning should keep recent subset (1..13), got %d", fgCount)
	}

	a.HandleSuspend()
	a.HandleMemoryWarning()
	a.coverMu.RLock()
	bgCount := len(a.covers)
	a.coverMu.RUnlock()
	if bgCount != 0 {
		t.Fatalf("background HandleMemoryWarning with no playing track should clear all covers, got %d", bgCount)
	}
	a.HandleResume()

	// 2. Configure single mock transport for both cover semaphore check and search/short-link tests.
	shortUnblock := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/frontend/finger/spi":
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"B3","b_4":"B4"}}`))
		case "/bapis/bilibili.api.ticket.v1.Ticket/GenWebTicket":
			_, _ = w.Write([]byte(`{"code":0,"data":{"ticket":"TK","ttl":259200,"nav":{"img":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/web-interface/wbi/search/type":
			_, _ = w.Write([]byte(`{"code":0,"data":{"numResults":1,"numPages":1,"result":[{"bvid":"BV1SORT00001","title":"排序测试","author":"UP","duration":"03:00"}]}}`))
		case "/StaleLink":
			<-shortUnblock
			http.Redirect(w, r, "https://www.bilibili.com/video/BV1STALE0001", http.StatusFound)
		default:
			_, _ = w.Write([]byte(`{"code":0,"data":{"result":[]}}`))
		}
	}))
	defer srv.Close()
	srvURL, _ := url.Parse(srv.URL)

	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		coverDone   atomic.Int32
	)
	blockCover := make(chan struct{})
	a.bili.HTTPClient().Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Host, "hdslb.com") {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			<-blockCover
			inFlight.Add(-1)
			coverDone.Add(1)
			return nil, errors.New("canceled cover fetch")
		}
		cloned := req.Clone(req.Context())
		cloned.URL.Scheme = srvURL.Scheme
		cloned.URL.Host = srvURL.Host
		return srv.Client().Transport.RoundTrip(cloned)
	})

	// ensureCover must cap concurrent fetches (<= 4).
	for i := 0; i < 12; i++ {
		a.ensureCover(fmt.Sprintf("https://i0.hdslb.com/c%d.jpg", i), "")
	}
	waitCap := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitCap) && inFlight.Load() < 4 {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(40 * time.Millisecond)
	close(blockCover)
	waitCovers := time.Now().Add(2 * time.Second)
	for time.Now().Before(waitCovers) && coverDone.Load() < 12 {
		time.Sleep(5 * time.Millisecond)
	}
	if peak := maxInFlight.Load(); peak > 4 {
		t.Fatalf("ensureCover concurrency exceeded cap 4: peak=%d", peak)
	}

	// 3. SetSearchOrder must not re-record search history, ClearSearchResults resets searchOrder,
	//    and stale short-link completion must not hijack state after ClearSearchResults.

	var libChanges atomic.Int32
	a.store.SetOnLibraryChange(func() {
		libChanges.Add(1)
	})

	a.RunSearch("周杰伦")
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.dataMu.RLock()
		done := !a.searchLoading
		a.dataMu.RUnlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	changesAfterSearch := libChanges.Load()
	a.SetSearchOrder(bilibili.SearchOrderClick)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.dataMu.RLock()
		done := !a.searchLoading
		a.dataMu.RUnlock()
		if done {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if libChanges.Load() != changesAfterSearch {
		t.Fatalf("SetSearchOrder should not trigger RecordSearchHistory/libChange: before=%d after=%d", changesAfterSearch, libChanges.Load())
	}

	a.ClearSearchResults()
	a.dataMu.RLock()
	resetOrder := a.searchOrder
	a.dataMu.RUnlock()
	if resetOrder != bilibili.SearchOrderDefault {
		t.Fatalf("ClearSearchResults should reset searchOrder to default, got %q", resetOrder)
	}

	// Short-link resolving: sort bar must be hidden while loading, and stale completion after ClearSearchResults must be ignored.
	tt := ui.NewTester(a.View, 390, 844)
	a.RunSearch("https://b23.tv/StaleLink")
	tt.Frame()
	if tt.HasText("最多播放") {
		t.Fatalf("sort bar should be hidden during short-link resolution loading; texts=%q", tt.Texts())
	}

	// Unblock short-link so goroutine queues runOnUI(OpenVideoDetail), then clear BEFORE draining UI actions.
	close(shortUnblock)
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		a.dataMu.RLock()
		queued := len(a.pendingUIActions) > 0
		a.dataMu.RUnlock()
		if queued {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	a.ClearSearchResults()
	a.drainPendingUIActions()
	if a.page == PageVideoDetail {
		t.Fatalf("stale short-link UI action hijacked page to PageVideoDetail after ClearSearchResults")
	}
}
