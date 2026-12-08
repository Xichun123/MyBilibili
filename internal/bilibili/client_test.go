package bilibili

import (
	"context"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestSignWBIWithKey(t *testing.T) {
	imgKey := "7cd084941338484aae1ad9425b84077c"
	subKey := "4932caff0ff746eab6f01bf08b70ac45"
	mixin := deriveMixinKey(imgKey, subKey)
	if mixin != "ea1db124af3c7062474693fa704f4ff8" {
		t.Fatalf("unexpected mixin key: got %q", mixin)
	}

	now := time.Unix(1702204169, 0)
	signed, err := SignWBIWithKey(map[string]string{
		"foo": "114",
		"bar": "514",
		"baz": "1919 810!'()*",
	}, imgKey, subKey, now)
	if err != nil {
		t.Fatalf("SignWBIWithKey error: %v", err)
	}
	if strings.Contains(signed, "+") {
		t.Fatalf("WBI query must encode spaces as %%20, never '+': %s", signed)
	}
	if !strings.Contains(signed, "baz=1919%20810") {
		t.Fatalf("expected filtered & percent-encoded baz, got %s", signed)
	}
	if !strings.Contains(signed, "&w_rid=") {
		t.Fatalf("missing w_rid in %s", signed)
	}
}

func TestCleanSearchTitleAndExtractBVID(t *testing.T) {
	got := CleanSearchTitle(`<em class="keyword">晴天</em> - 周杰伦 &amp; Live`)
	if got != "晴天 - 周杰伦 & Live" {
		t.Fatalf("CleanSearchTitle got %q", got)
	}
	if bv := ExtractBVID("https://www.bilibili.com/video/BV1GJ411x7h7/?p=2"); bv != "BV1GJ411x7h7" {
		t.Fatalf("ExtractBVID got %q", bv)
	}
}

func TestParseCookieSession(t *testing.T) {
	full := ParseCookieSession("Cookie: buvid3=ABC; SESSDATA=tok%2C123; bili_jct=csrf99; DedeUserID=42; DedeUserID__ckMd5=md5val")
	if full.SESSDATA != "tok%2C123" || full.BiliJCT != "csrf99" || full.DedeUserID != "42" || full.DedeUserIDCkMd5 != "md5val" || full.Buvid3 != "ABC" {
		t.Fatalf("unexpected parsed cookie session: %+v", full)
	}
	raw := ParseCookieSession("  raw_sessdata_token  ")
	if raw.SESSDATA != "raw_sessdata_token" {
		t.Fatalf("expected raw SESSDATA fallback, got %+v", raw)
	}
	if empty := ParseCookieSession("   "); empty.SESSDATA != "" {
		t.Fatalf("expected empty session for blank input, got %+v", empty)
	}
}

func TestParsePlayURLHEAACFallback(t *testing.T) {
	raw := []byte(`{
		"code": 0,
		"data": {
			"dash": {
				"duration": 180,
				"audio": [
					{"id": 30280, "codecs": "mp4a.40.5", "bandwidth": 192000, "baseUrl": "https://upos-sz-mirrorcos.bilivideo.com/heaac.m4s"}
				]
			}
		}
	}`)
	prev := allowHEAACFallback
	defer func() { allowHEAACFallback = prev }()

	allowHEAACFallback = false
	if _, err := parsePlayURLPayload("BV1TEST", 1, raw); err != ErrNoAudio {
		t.Fatalf("expected ErrNoAudio when HE-AAC fallback disabled, got %v", err)
	}

	allowHEAACFallback = true
	st, err := parsePlayURLPayload("BV1TEST", 1, raw)
	if err != nil || st.BestAudio == nil || st.BestAudio.Codec != "mp4a.40.5" {
		t.Fatalf("expected HE-AAC fallback stream when enabled, got st=%+v err=%v", st, err)
	}
}

func TestParsePlayURLPayload(t *testing.T) {
	raw := []byte(`{
		"code": 0,
		"data": {
			"dash": {
				"duration": 215,
				"flac": {
					"display": true,
					"audio": {
						"id": 30251,
						"baseUrl": "https://xy1.mcdn.bilivideo.cn:4483/flac.m4s?deadline=1893456000",
						"backupUrl": ["https://upos-sz-mirrorcos.bilivideo.com/flac.m4s?deadline=1893456000"],
						"bandwidth": 1200000,
						"mimeType": "audio/mp4",
						"codecs": "fLaC",
						"SegmentBase": {"Initialization": "0-900", "indexRange": "901-1800"}
					}
				},
				"audio": [
					{
						"id": 30232,
						"baseUrl": "https://upos-sz-mirrorhw.bilivideo.com/heaac.m4s",
						"bandwidth": 132000,
						"mimeType": "audio/mp4",
						"codecs": "mp4a.40.5"
					},
					{
						"id": 30280,
						"baseUrl": "https://xy2.mcdn.bilivideo.cn/aac.m4s?deadline=1893456000",
						"backupUrl": ["https://upos-sz-mirrorcos.bilivideo.com/aac.m4s?deadline=1893456000"],
						"bandwidth": 192000,
						"mimeType": "audio/mp4",
						"codecs": "mp4a.40.2",
						"SegmentBase": {"Initialization": "0-800", "indexRange": "801-1600"}
					}
				],
				"video": [
					{
						"id": 80,
						"codecid": 13,
						"codecs": "av01.0.08M.08",
						"baseUrl": "https://upos-sz-mirrorcos.bilivideo.com/av1.m4s",
						"width": 1920,
						"height": 1080,
						"bandwidth": 1500000
					},
					{
						"id": 80,
						"codecid": 7,
						"codecs": "avc1.640032",
						"baseUrl": "https://xy1.mcdn.bilivideo.cn/avc.m4s",
						"backupUrl": ["https://upos-sz-mirrorcos.bilivideo.com/avc.m4s"],
						"width": 1920,
						"height": 1080,
						"bandwidth": 1800000
					}
				]
			}
		}
	}`)

	set, err := parsePlayURLPayload("BV1xx411c7mD", 12345, raw)
	if err != nil {
		t.Fatalf("parsePlayURLPayload error: %v", err)
	}
	if len(set.Audio) != 2 {
		t.Fatalf("expected 2 supported audio streams (HE-AAC filtered), got %d", len(set.Audio))
	}
	if set.BestAudio == nil || !set.BestAudio.IsFLAC {
		t.Fatalf("expected Hi-Res FLAC as BestAudio, got %+v", set.BestAudio)
	}
	if !strings.Contains(set.BestAudio.URLs[0], "upos-sz-mirrorcos") {
		t.Fatalf("expected mirror CDN ranked before mcdn, got %v", set.BestAudio.URLs)
	}
	if set.Deadline.Unix() != 1893456000 {
		t.Fatalf("expected deadline 1893456000, got %d", set.Deadline.Unix())
	}
	if set.BestVideo == nil || set.BestVideo.CodecID != 7 {
		t.Fatalf("expected AVC (codecid=7) preferred over AV1, got %+v", set.BestVideo)
	}
	if !strings.Contains(set.BestVideo.URLs[0], "upos-sz-mirrorcos") {
		t.Fatalf("expected mirror CDN ranked first for video, got %v", set.BestVideo.URLs)
	}
}

func TestLiveBilibiliEndpoints(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live bilibili API verification")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	c := NewClient()
	if err := c.EnsureGuestIdentity(ctx); err != nil {
		t.Fatalf("EnsureGuestIdentity: %v", err)
	}
	sess := c.Session()
	if sess.Buvid3 == "" {
		t.Fatalf("expected buvid3 to be populated")
	}

	tracks, err := c.SearchVideos(ctx, "夜曲 周杰伦", 1)
	if err != nil {
		t.Fatalf("SearchVideos: %v", err)
	}
	if len(tracks) == 0 {
		t.Fatalf("SearchVideos returned 0 results")
	}
	t.Logf("Search returned %d tracks, first: %s (%s)", len(tracks), tracks[0].Title, tracks[0].BVID)

	detail, err := c.VideoDetail(ctx, tracks[0].BVID)
	if err != nil {
		t.Fatalf("VideoDetail: %v", err)
	}
	if detail.CID == 0 {
		t.Fatalf("VideoDetail returned empty CID")
	}

	streams, err := c.PlayURL(ctx, detail.BVID, detail.CID)
	if err != nil {
		t.Fatalf("PlayURL: %v", err)
	}
	if streams.BestAudio == nil || len(streams.BestAudio.URLs) == 0 {
		t.Fatalf("PlayURL returned no audio stream")
	}
	t.Logf("PlayURL got audio=%s (%s), video=%v, deadline=%s",
		streams.BestAudio.QualityLabel, streams.BestAudio.Codec, streams.BestVideo != nil, streams.Deadline.Format(time.RFC3339))

	// 实测用防盗链 Header + Range 拉取真实 m4s 前 4KB，验证 206 Partial Content。
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, streams.BestAudio.URLs[0], nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Referer", DefaultReferer)
	req.Header.Set("Range", "bytes=0-4095")
	resp, err := c.HTTPClient().Do(req)
	if err != nil {
		t.Fatalf("Range GET m4s failed: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent && resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 206/200 for audio m4s, got %d", resp.StatusCode)
	}
	t.Logf("Real audio m4s Range GET succeeded: HTTP %d, Content-Range=%s", resp.StatusCode, resp.Header.Get("Content-Range"))
}

func TestStreamSetSelectAudioAndOptions(t *testing.T) {
	ss := &StreamSet{
		Audio: []AudioStream{
			{ID: AudioQualityHiRes, QualityLabel: "Hi-Res 无损", Bandwidth: 960000, IsFLAC: true},
			{ID: AudioQuality192K, QualityLabel: "192K 高品质", Bandwidth: 192000},
			{ID: AudioQuality192K, QualityLabel: "192K 高品质", Bandwidth: 180000}, // 重复档位应去重
			{ID: AudioQuality132K, QualityLabel: "132K 标准", Bandwidth: 132000},
			{ID: AudioQuality64K, QualityLabel: "64K 流畅", Bandwidth: 64000},
		},
	}

	opts := ss.AudioOptions()
	if len(opts) != 4 {
		t.Fatalf("expected 4 deduplicated options, got %d", len(opts))
	}
	if sel := ss.SelectAudio(AudioQualityAuto); sel == nil || sel.ID != AudioQualityHiRes {
		t.Fatalf("auto should select Hi-Res, got %+v", sel)
	}
	if sel := ss.SelectAudio(AudioQuality132K); sel == nil || sel.ID != AudioQuality132K {
		t.Fatalf("132K pref should select 132K, got %+v", sel)
	}
	if sel := ss.SelectAudio(AudioQuality64K); sel == nil || sel.ID != AudioQuality64K {
		t.Fatalf("64K pref should select 64K, got %+v", sel)
	}

	// 无 Hi-Res 音轨时，偏好 Hi-Res 应自动回退到 192K。
	noHiRes := &StreamSet{
		Audio: []AudioStream{
			{ID: AudioQuality192K, QualityLabel: "192K 高品质", Bandwidth: 192000},
			{ID: AudioQuality64K, QualityLabel: "64K 流畅", Bandwidth: 64000},
		},
	}
	if sel := noHiRes.SelectAudio(AudioQualityHiRes); sel == nil || sel.ID != AudioQuality192K {
		t.Fatalf("Hi-Res fallback should select 192K, got %+v", sel)
	}
	// 无 132K 音轨时，偏好 132K 应回退到不高于 132K 的 64K。
	if sel := noHiRes.SelectAudio(AudioQuality132K); sel == nil || sel.ID != AudioQuality64K {
		t.Fatalf("132K fallback should select 64K, got %+v", sel)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestPlayURLRecoversFromStaleCID404(t *testing.T) {
	c := NewClient()
	c.mu.Lock()
	c.session.Buvid3 = "test-buvid3"
	c.session.Buvid4 = "test-buvid4"
	c.session.BNut = "1700000000"
	c.session.BiliTicket = "test-ticket"
	c.session.TicketExpireAt = time.Now().Add(24 * time.Hour)
	c.wbiImgKey = "7cd084941338484aae1ad9425b84077c"
	c.wbiSubKey = "4932caff0ff746eab6f01bf08b70ac45"
	c.wbiFetchedAt = time.Now()
	c.mu.Unlock()

	var playCalls []string
	var viewCalls int
	c.httpClient.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mk := func(body string) *http.Response {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(body)),
			}
		}
		switch req.URL.Path {
		case "/x/player/wbi/playurl":
			cid := req.URL.Query().Get("cid")
			playCalls = append(playCalls, cid)
			if cid == "885940816" {
				return mk(`{"code":-404,"message":"啥都木有"}`), nil
			}
			return mk(`{"code":0,"data":{"dash":{"duration":273,"audio":[{"id":30280,"codecs":"mp4a.40.2","bandwidth":192000,"baseUrl":"https://upos-sz-mirrorcos.bilivideo.com/ok.m4s"}]}}}`), nil
		case "/x/web-interface/wbi/view", "/x/web-interface/view":
			viewCalls++
			return mk(`{"code":0,"data":{"bvid":"BV1gK4y157Dx","aid":885940816,"cid":276120855,"title":"流星雨","duration":273,"pages":[{"cid":276120855,"page":1,"part":"P1","duration":273}]}}`), nil
		default:
			t.Fatalf("unexpected request: %s", req.URL.String())
			return nil, nil
		}
	})

	ss, err := c.PlayURL(context.Background(), "BV1gK4y157Dx", 885940816)
	if err != nil {
		t.Fatalf("PlayURL should recover from stale CID -404, got err=%v", err)
	}
	if ss.CID != 276120855 || ss.BestAudio == nil {
		t.Fatalf("unexpected StreamSet: %+v", ss)
	}
	if viewCalls != 1 || len(playCalls) != 2 || playCalls[0] != "885940816" || playCalls[1] != "276120855" {
		t.Fatalf("unexpected call sequence: viewCalls=%d playCalls=%v", viewCalls, playCalls)
	}
}
