package comments

import (
	"context"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestFormatHelpers(t *testing.T) {
	got := FormatCommentText("听哭了[大哭][爱心]\n\n\n\n保留[未收录词]", SourceNetEase)
	want := "听哭了😭❤️\n\n保留[未收录词]"
	if got != want {
		t.Fatalf("FormatCommentText = %q, want %q", got, want)
	}
	if gotBili := FormatCommentText("已更新p2[tv_微笑][笑哭][doge]", SourceBilibili); gotBili != "已更新p2🙂😂🐶" {
		t.Fatalf("FormatCommentText bilibili = %q", gotBili)
	}

	if u := NormalizeAvatarURL("http://p3.music.126.net/abc/123.jpg"); u != "https://p3.music.126.net/abc/123.jpg?param=80y80" {
		t.Fatalf("NormalizeAvatarURL netease = %q", u)
	}
	if u := NormalizeAvatarURL("http://i0.hdslb.com/bfs/face/xyz.jpg"); u != "https://i0.hdslb.com/bfs/face/xyz.jpg@80w_80h_1c.jpg" {
		t.Fatalf("NormalizeAvatarURL bili = %q", u)
	}
	if FormatCount(0) != "" || FormatCount(999) != "999" || FormatCount(12345) != "1.2万" || FormatCount(10000) != "1万" {
		t.Fatalf("FormatCount unexpected outputs: %q %q %q %q", FormatCount(0), FormatCount(999), FormatCount(12345), FormatCount(10000))
	}

	ts := ExtractTimestamps("02:15 03:40 副歌太顶了，还有 02:15 重复和 1:02:03 超时", 300)
	if len(ts) != 2 || ts[0].Seconds != 135 || ts[0].Label != "02:15" || ts[1].Seconds != 220 || ts[1].Label != "03:40" {
		t.Fatalf("ExtractTimestamps = %+v", ts)
	}

	long := "第1行\n第2行\n第3行\n第4行\n第5行\n第6行"
	folded, trunc := FoldText(long, 5, 200)
	if !trunc || !strings.HasSuffix(folded, "…") || strings.Contains(folded, "第6行") {
		t.Fatalf("FoldText line fold = %q, trunc=%v", folded, trunc)
	}
}

func TestFetchNetEaseV2AndCache(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/api/v2/resource/comments" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if r.FormValue("threadId") != "R_SO_4_186016" {
			t.Fatalf("threadId = %q", r.FormValue("threadId"))
		}
		if r.FormValue("sortType") != "99" {
			t.Fatalf("recommend sortType = %q, want 99", r.FormValue("sortType"))
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"code": 200,
			"data": {
				"totalCount": 12345,
				"hasMore": true,
				"cursor": "1700000000000",
				"comments": [
					{
						"commentId": 1001,
						"user": {"userId": 1, "nickname": "云村听众", "avatarUrl": "http://p1.music.126.net/a.jpg"},
						"content": "好听[爱心]",
						"time": 1700000000000,
						"timeStr": "昨天 20:00",
						"likedCount": 888,
						"ipLocation": {"location": "浙江"},
						"showFloorComment": {"replyCount": 12},
						"beReplied": [{"beRepliedCommentId": 999, "content": "", "status": -5, "user": {"nickname": "原楼主"}}]
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	svc := NewService(nil)
	svc.neteaseBaseURL = srv.URL
	svc.neteaseEAPIBaseURL = srv.URL

	page, err := svc.FetchNetEase(context.Background(), "186016", SortRecommend, "", 1, 20)
	if err != nil {
		t.Fatalf("FetchNetEase error: %v", err)
	}
	if page.TotalCount != 12345 || !page.HasMore || page.NextCursor != "1700000000000" || len(page.Comments) != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}
	c := page.Comments[0]
	if c.Content != "好听❤️" || c.IPLocation != "浙江" || c.ReplyCount != 12 {
		t.Fatalf("unexpected comment: %+v", c)
	}
	if c.BeReplied == nil || !c.BeReplied.Deleted || c.BeReplied.Content != "原评论已删除" {
		t.Fatalf("deleted beReplied not handled safely: %+v", c.BeReplied)
	}
	if !strings.HasSuffix(c.AvatarURL, "?param=80y80") {
		t.Fatalf("avatar url missing thumbnail param: %q", c.AvatarURL)
	}

	// Second call hits in-memory TTL cache without hitting HTTP server again.
	page2, err := svc.FetchNetEase(context.Background(), "186016", SortRecommend, "", 1, 20)
	if err != nil || len(page2.Comments) != 1 {
		t.Fatalf("cached fetch failed: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 HTTP hit due to cache, got %d", hits.Load())
	}
}

func TestFetchNetEaseEAPIFallbackOnRiskControl(t *testing.T) {
	var eapiCalled atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/resource/comments":
			_, _ = w.Write([]byte(`{"code": -460, "message": "Cheating"}`))
		case "/eapi/v2/resource/comments":
			eapiCalled.Store(true)
			_ = r.ParseForm()
			encHex := r.FormValue("params")
			raw, err := hex.DecodeString(encHex)
			if err != nil || len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
				t.Fatalf("invalid eapi params hex: %v", err)
			}
			block, _ := aes.NewCipher([]byte(neteaseEAPIKey))
			dec := make([]byte, len(raw))
			for i := 0; i < len(raw); i += aes.BlockSize {
				block.Decrypt(dec[i:i+aes.BlockSize], raw[i:i+aes.BlockSize])
			}
			pad := int(dec[len(dec)-1])
			plain := string(dec[:len(dec)-pad])
			parts := strings.Split(plain, "-36cd479b6b5-")
			if len(parts) != 3 || parts[0] != "/api/v2/resource/comments" {
				t.Fatalf("unexpected eapi decrypted parts: %q", plain)
			}
			var payload map[string]any
			if err := json.Unmarshal([]byte(parts[1]), &payload); err != nil || payload["threadId"] != "R_SO_4_42" {
				t.Fatalf("unexpected eapi payload: %s", parts[1])
			}
			_, _ = w.Write([]byte(`{"code":200,"data":{"totalCount":1,"hasMore":false,"cursor":"","comments":[{"commentId":7,"user":{"nickname":"兜底用户"},"content":"通过eapi成功","time":1700000000000}]}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	svc := NewService(nil)
	svc.neteaseBaseURL = srv.URL
	svc.neteaseEAPIBaseURL = srv.URL

	page, err := svc.FetchNetEase(context.Background(), "42", SortHot, "", 1, 10)
	if err != nil {
		t.Fatalf("expected eapi fallback success, got err: %v", err)
	}
	if !eapiCalled.Load() || len(page.Comments) != 1 || page.Comments[0].Author != "兜底用户" {
		t.Fatalf("unexpected fallback result: eapi=%v page=%+v", eapiCalled.Load(), page)
	}
}

func TestFetchNetEaseFloor(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/resource/comment/floor/get" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		_ = r.ParseForm()
		if r.FormValue("parentCommentId") != "555" || r.FormValue("time") != "-1" {
			t.Fatalf("unexpected floor form: %v", r.Form)
		}
		_, _ = w.Write([]byte(`{
			"code": 200,
			"data": {
				"totalCount": 2,
				"hasMore": true,
				"time": 1700000005000,
				"comments": [
					{"commentId": 556, "user": {"nickname": "路人甲"}, "content": "同感[微笑]", "time": 1700000005000, "likedCount": 3, "ipLocation": {"location": "上海"}}
				]
			}
		}`))
	}))
	defer srv.Close()

	svc := NewService(nil)
	svc.neteaseBaseURL = srv.URL
	svc.neteaseEAPIBaseURL = srv.URL

	fp, err := svc.FetchNetEaseFloor(context.Background(), "186016", "555", "", 20)
	if err != nil {
		t.Fatalf("FetchNetEaseFloor error: %v", err)
	}
	if !fp.HasMore || fp.NextCursor != "1700000005000" || len(fp.Replies) != 1 || fp.Replies[0].Content != "同感🙂" {
		t.Fatalf("unexpected floor page: %+v", fp)
	}
}

func TestLiveCommentsDualSource(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live comment integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	bili := bilibili.NewClient()
	svc := NewService(bili)

	nePage, err := svc.FetchNetEase(ctx, "186016", SortHot, "", 1, 5)
	if err != nil || len(nePage.Comments) == 0 {
		t.Fatalf("live netease hot comments failed: err=%v page=%+v", err, nePage)
	}
	if nePage.Comments[0].ReplyCount > 0 {
		fp, err := svc.FetchNetEaseFloor(ctx, "186016", nePage.Comments[0].ID, "", 5)
		if err != nil || len(fp.Replies) == 0 {
			t.Fatalf("live netease floor failed: err=%v fp=%+v", err, fp)
		}
	}

	biliPage, aid, err := svc.FetchBilibili(ctx, bilibili.Track{BVID: "BV1GJ411x7h7", Duration: 212}, SortHot, "")
	if err != nil || aid <= 0 || len(biliPage.Comments) == 0 {
		t.Fatalf("live bilibili comments failed: err=%v aid=%d page=%+v", err, aid, biliPage)
	}
}
