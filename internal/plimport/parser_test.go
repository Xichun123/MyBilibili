package plimport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDetectInput(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		wantKind InputKind
		wantPlat Platform
	}{
		{"empty", "   \n ", InputEmpty, PlatformUnknown},
		{"netease_share_text", "分享周杰伦创建的歌单「深夜听歌」https://163cn.tv/abc123 (@网易云音乐)", InputURL, PlatformNetEase},
		{"netease_hash_url", "https://music.163.com/#/playlist?id=24381616", InputURL, PlatformNetEase},
		{"qq_short_share", "分享歌单《华语精选》https://c6.y.qq.com/base/fcgi-bin/u?__=xyz123 来自QQ音乐", InputURL, PlatformQQ},
		{"qq_ryqq", "https://y.qq.com/n/ryqq/playlist/7217720898", InputURL, PlatformQQ},
		{"kugou_code", "酷狗码：40725013", InputKugouCode, PlatformKugou},
		{"kugou_url", "https://m.kugou.com/songlist/gcid_3z123z456z001/", InputURL, PlatformKugou},
		{"kuwo_url", "https://www.kuwo.cn/playlist_detail/2267788529", InputURL, PlatformKuwo},
		{"qishui_short", "汽水音乐歌单 https://qishui.douyin.com/s/iFooBar/", InputURL, PlatformQishui},
		{"spotify_url", "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", InputURL, PlatformSpotify},
		{"apple_url", "https://music.apple.com/cn/playlist/test/pl.b8afd0ec852542f785a5f7a4a9a80d6a", InputURL, PlatformApple},
		{"ambiguous_numeric", "7217720898", InputAmbiguousNumeric, PlatformUnknown},
		{"plain_text", "晴天 - 周杰伦\n稻香 - 周杰伦", InputText, PlatformText},
		{"m3u_text", "#EXTM3U\n#EXTINF:269,周杰伦 - 晴天\n/music/qingtian.mp3", InputText, PlatformText},
		{"csv_text", "\uFEFFTrack Name,Artist Name(s),Duration (ms)\n晴天,周杰伦,269000", InputText, PlatformText},
		{"unknown_url", "https://example.com/some-page", InputURL, PlatformUnknown},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := DetectInput(tc.input)
			if got.Kind != tc.wantKind || got.Platform != tc.wantPlat {
				t.Fatalf("DetectInput(%q) = (kind=%v, plat=%v), want (kind=%v, plat=%v)", tc.input, got.Kind, got.Platform, tc.wantKind, tc.wantPlat)
			}
		})
	}

	if !IsExternalPlaylistURL("分享歌单 https://163cn.tv/abc123") {
		t.Fatalf("expected IsExternalPlaylistURL true for NetEase share")
	}
	if !IsExternalPlaylistURL("酷狗码：40725013") {
		t.Fatalf("expected IsExternalPlaylistURL true for Kugou code")
	}
	if IsExternalPlaylistURL("周杰伦 晴天") {
		t.Fatalf("expected IsExternalPlaylistURL false for plain keyword")
	}
}

func TestParseTextCSVAndM3U(t *testing.T) {
	t.Run("PlainTextAndSwap", func(t *testing.T) {
		raw := "1. 晴天 - 周杰伦\n2、七里香  周杰伦  七里香\n(3) 夜曲\t周杰伦\t十一月的萧邦\n"
		pl, err := ParseTextPlaylist(raw, ParseOptions{DefaultName: "测试清单"})
		if err != nil {
			t.Fatalf("ParseTextPlaylist: %v", err)
		}
		if pl.Name != "测试清单" || len(pl.Tracks) != 3 {
			t.Fatalf("unexpected playlist: %+v", pl)
		}
		if pl.Tracks[0].Title != "晴天" || pl.Tracks[0].Artist != "周杰伦" {
			t.Fatalf("track 0 = %+v", pl.Tracks[0])
		}
		if pl.Tracks[1].Title != "七里香" || pl.Tracks[1].Artist != "周杰伦" || pl.Tracks[1].Album != "七里香" {
			t.Fatalf("track 1 = %+v", pl.Tracks[1])
		}

		swapped, err := ParseTextPlaylist("周杰伦 - 晴天", ParseOptions{SwapArtistTitle: true})
		if err != nil || len(swapped.Tracks) != 1 || swapped.Tracks[0].Title != "晴天" || swapped.Tracks[0].Artist != "周杰伦" {
			t.Fatalf("swap failed: %+v err=%v", swapped, err)
		}

		fullWidth, err := ParseTextPlaylist("Faded － Alan Walker", ParseOptions{})
		if err != nil || len(fullWidth.Tracks) != 1 || fullWidth.Tracks[0].Title != "Faded" || fullWidth.Tracks[0].Artist != "Alan Walker" {
			t.Fatalf("full-width hyphen parse failed: %+v err=%v", fullWidth, err)
		}
	})

	t.Run("CSVWithBOM", func(t *testing.T) {
		raw := "\uFEFFTrack Name,Artist Name(s),Album Name,Duration (ms)\n" +
			"\"珊瑚海\",\"周杰伦;梁心颐\",\"十一月的萧邦\",254000\n" +
			"\"稻香\",\"周杰伦\",\"魔杰座\",223400\n"
		pl, err := ParseTextPlaylist(raw, ParseOptions{})
		if err != nil {
			t.Fatalf("ParseTextPlaylist CSV: %v", err)
		}
		if len(pl.Tracks) != 2 {
			t.Fatalf("expected 2 tracks, got %d", len(pl.Tracks))
		}
		if pl.Tracks[0].Title != "珊瑚海" || pl.Tracks[0].Artist != "周杰伦 / 梁心颐" || pl.Tracks[0].DurationSec != 254 {
			t.Fatalf("track 0 = %+v", pl.Tracks[0])
		}
	})

	t.Run("M3U8", func(t *testing.T) {
		raw := "#EXTM3U\n#EXTINF:269,周杰伦 - 晴天\n/music/01.flac\n#EXTINF:215,林俊杰 - 江南\n/music/02.mp3\n"
		pl, err := ParseTextPlaylist(raw, ParseOptions{})
		if err != nil {
			t.Fatalf("ParseTextPlaylist M3U8: %v", err)
		}
		if len(pl.Tracks) != 2 {
			t.Fatalf("expected 2 tracks, got %d", len(pl.Tracks))
		}
		if pl.Tracks[0].Title != "晴天" || pl.Tracks[0].Artist != "周杰伦" || pl.Tracks[0].DurationSec != 269 {
			t.Fatalf("m3u track 0 = %+v", pl.Tracks[0])
		}
	})
}

func TestParsersMockHTTP(t *testing.T) {
	ctx := context.Background()

	t.Run("NetEaseChunkedTrackIDs", func(t *testing.T) {
		var songDetailCalls int
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v6/playlist/detail":
				_ = r.ParseForm()
				if r.FormValue("id") == "999999" {
					_, _ = w.Write([]byte(`{"code":403,"message":"private"}`))
					return
				}
				_, _ = w.Write([]byte(`{
					"code": 200,
					"playlist": {
						"id": 12345,
						"name": "深夜歌单",
						"coverImgUrl": "http://p1.music.126.net/cover.jpg",
						"trackCount": 3,
						"creator": {"nickname": "小西"},
						"tracks": [
							{"id": 101, "name": "晴天", "dt": 269000, "ar": [{"name": "周杰伦"}], "al": {"name": "叶惠美"}}
						],
						"trackIds": [{"id": 101}, {"id": 102}, {"id": 103}]
					}
				}`))
			case "/api/v3/song/detail":
				songDetailCalls++
				_, _ = w.Write([]byte(`{
					"code": 200,
					"songs": [
						{"id": 103, "name": "夜曲", "dt": 226000, "ar": [{"name": "周杰伦"}], "al": {"name": "十一月的萧邦"}},
						{"id": 102, "name": "稻香", "dt": 223000, "ar": [{"name": "周杰伦"}], "al": {"name": "魔杰座"}}
					]
				}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.neteaseBaseURL = srv.URL

		pl, err := p.Parse(ctx, "https://music.163.com/#/playlist?id=12345", ParseOptions{})
		if err != nil {
			t.Fatalf("parse NetEase: %v", err)
		}
		if pl.Platform != PlatformNetEase || pl.Name != "深夜歌单" || len(pl.Tracks) != 3 {
			t.Fatalf("unexpected NetEase pl: %+v", pl)
		}
		if songDetailCalls != 1 {
			t.Fatalf("expected 1 batch song/detail call, got %d", songDetailCalls)
		}
		// 严格按 trackIds 顺序 [101, 102, 103] 重排
		if pl.Tracks[0].ID != "101" || pl.Tracks[1].ID != "102" || pl.Tracks[2].ID != "103" {
			t.Fatalf("expected trackIds order 101,102,103, got %s,%s,%s", pl.Tracks[0].ID, pl.Tracks[1].ID, pl.Tracks[2].ID)
		}
		if !strings.HasPrefix(pl.CoverURL, "https://") {
			t.Fatalf("expected https cover, got %q", pl.CoverURL)
		}

		// 私密歌单 403 提示
		if _, err := p.Parse(ctx, "999999", ParseOptions{PlatformHint: PlatformNetEase}); err == nil || !strings.Contains(err.Error(), "私密") {
			t.Fatalf("expected private error, got %v", err)
		}
	})

	t.Run("QQPrimaryAndMusicuFallback", func(t *testing.T) {
		failUCC := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Referer") != "https://y.qq.com/" {
				http.Error(w, "missing referer", http.StatusForbidden)
				return
			}
			switch r.URL.Path {
			case "/qzone/fcg-bin/fcg_ucc_getcdinfo_byids_cp.fcg":
				if failUCC {
					_, _ = w.Write([]byte(`{"code":1}`))
					return
				}
				_, _ = w.Write([]byte(`callback({"code":0,"subcode":0,"cdlist":[{"dissname":"QQ精选","logo":"http://qpic.cn/a.jpg","nickname":"测试员","songnum":2,"songlist":[{"id":1,"mid":"m1","name":"江南","interval":268,"singer":[{"name":"林俊杰"}],"album":{"name":"第二天堂"}},{"id":2,"mid":"m2","name":"曹操","interval":242,"singer":[{"name":"林俊杰"}],"album":{"name":"曹操"}}]}]})`))
			case "/v8/fcg-bin/fcg_v8_playlist_cp.fcg":
				_, _ = w.Write([]byte(`{"code":1}`))
			case "/cgi-bin/musicu.fcg":
				var req struct {
					Req0 struct {
						Param struct {
							SongBegin int `json:"song_begin"`
						} `json:"param"`
					} `json:"req_0"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				if req.Req0.Param.SongBegin == 0 {
					songs := make([]map[string]any, 30)
					for i := 0; i < 30; i++ {
						songs[i] = map[string]any{
							"id":       i + 1,
							"mid":      fmt.Sprintf("m%d", i+1),
							"name":     fmt.Sprintf("歌曲%d", i+1),
							"interval": 200,
							"singer":   []map[string]string{{"name": "歌手A"}},
						}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{
						"code": 0,
						"req_0": map[string]any{
							"code": 0,
							"data": map[string]any{
								"dirinfo":  map[string]any{"title": "分页歌单", "songnum": 31},
								"songlist": songs,
							},
						},
					})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"code": 0,
					"req_0": map[string]any{
						"code": 0,
						"data": map[string]any{
							"dirinfo": map[string]any{"title": "分页歌单", "songnum": 31},
							"songlist": []map[string]any{
								{"id": 31, "mid": "m31", "name": "歌曲31", "interval": 210, "singer": []map[string]string{{"name": "歌手A"}}},
							},
						},
					},
				})
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.qqCBaseURL = srv.URL
		p.qqUBaseURL = srv.URL

		pl, err := p.Parse(ctx, "https://y.qq.com/n/ryqq/playlist/7217720898", ParseOptions{})
		if err != nil || len(pl.Tracks) != 2 || pl.Name != "QQ精选" {
			t.Fatalf("QQ UCC failed: pl=%+v err=%v", pl, err)
		}

		failUCC = true
		pl2, err := p.Parse(ctx, "7217720898", ParseOptions{PlatformHint: PlatformQQ})
		if err != nil || len(pl2.Tracks) != 31 || pl2.Name != "分页歌单" {
			t.Fatalf("QQ musicu pagination fallback failed: len=%d pl=%+v err=%v", len(pl2.Tracks), pl2, err)
		}
	})

	t.Run("QishuiCursorPagination", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var req struct {
				Cursor string `json:"cursor"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Cursor == "0" {
				_, _ = w.Write([]byte(`{
					"status_code": 0,
					"playlist": {"title": "汽水热歌", "count_tracks": 2, "owner": {"nickname": "汽水用户"}},
					"has_more": true,
					"next_cursor": 200,
					"media_resources": [
						{"type":"track","entity":{"track":{"id":"q1","name":"起风了","duration":325000,"artists":[{"name":"买辣椒也用券"}]}}}
					]
				}`))
				return
			}
			_, _ = w.Write([]byte(`{
				"status_code": 0,
				"has_more": false,
				"next_cursor": "0",
				"media_resources": [
					{"type":"track","entity":{"track_wrapper":{"track":{"id":"q2","name":"海阔天空","duration":326000,"artists":[{"name":"Beyond"}]}}}}
				]
			}`))
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.qishuiAPIBases = []string{srv.URL}
		pl, err := p.Parse(ctx, "https://music.douyin.com/qishui/share/playlist?playlist_id=7203983736064622592", ParseOptions{})
		if err != nil || len(pl.Tracks) != 2 || pl.Tracks[1].Title != "海阔天空" {
			t.Fatalf("Qishui failed: pl=%+v err=%v", pl, err)
		}
	})

	t.Run("KugouCodeAndSignature", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/command/":
				_, _ = w.Write([]byte(`{"status":1,"data":{"info":{"type":4,"name":"酷狗测试单","count":1,"global_collection_id":"collection_3_100_1_0"}}}`))
			case "/v2/get_other_list_file":
				q := r.URL.Query()
				gotSig := q.Get("signature")
				params := make(map[string]string)
				for k, vs := range q {
					if k != "signature" && len(vs) > 0 {
						params[k] = vs[0]
					}
				}
				if gotSig != signKugouH5(params) {
					http.Error(w, "bad sig", http.StatusForbidden)
					return
				}
				_, _ = w.Write([]byte(`{"status":1,"data":{"count":1,"info":[{"hash":"h1","name":"陈奕迅 - 十年","timelen":205000,"singerinfo":[{"name":"陈奕迅"}],"albuminfo":{"name":"黑白灰"}}]}}`))
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.kugouCmdURL = srv.URL + "/command/"
		p.kugouCDNBaseURL = srv.URL
		pl, err := p.Parse(ctx, "酷狗码：40725013", ParseOptions{})
		if err != nil || len(pl.Tracks) != 1 || pl.Tracks[0].Title != "十年" || pl.Tracks[0].Artist != "陈奕迅" {
			t.Fatalf("Kugou failed: pl=%+v err=%v", pl, err)
		}
		if col := decodeKugouGCIDToCollection("gcid_3z2uz1z0ab", 100); col != "collection_3_100_1_0" {
			t.Fatalf("decodeKugouGCIDToCollection = %q", col)
		}
	})

	t.Run("KuwoHTMLPagination", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/newh5/playlist/content":
				var sb strings.Builder
				sb.WriteString(`<div class="titleCenter">酷我热单</div><ul id="messDivId">`)
				for i := 1; i <= 30; i++ {
					fmt.Fprintf(&sb, `<li class="singBox" mid="%d"><span class="singTexUp2">歌%d</span><span class="singName">歌手%d-歌%d</span></li>`, i, i, i, i)
				}
				sb.WriteString(`</ul>`)
				_, _ = w.Write([]byte(sb.String()))
			case "/newh5/playlist/playlistByPage":
				if r.URL.Query().Get("pn") == "1" {
					_, _ = w.Write([]byte(`<li class="singBox" mid="31"><span class="singTexUp2">尾曲</span><span class="singName">陈奕迅-尾曲</span></li>`))
					return
				}
				_, _ = w.Write([]byte(""))
			case "/pl.svc":
				_, _ = w.Write([]byte(`{"title":"酷我热单","pic":"http://img.kuwo.cn/a.jpg","uname":"达人","total":31}`))
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.kuwoWebBaseURL = srv.URL
		p.kuwoNPLBaseURL = srv.URL
		pl, err := p.Parse(ctx, "https://www.kuwo.cn/playlist_detail/2267788529", ParseOptions{})
		if err != nil || len(pl.Tracks) != 31 || pl.Tracks[30].Title != "尾曲" || pl.Tracks[30].Artist != "陈奕迅" {
			t.Fatalf("Kuwo failed: len=%d pl=%+v err=%v", len(pl.Tracks), pl, err)
		}
	})

	t.Run("SpotifyPathfinderAndEmbedFallback", func(t *testing.T) {
		failPartner := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/embed/playlist/"):
				_, _ = w.Write([]byte(`<html><script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"settings":{"session":{"accessToken":"anon_tok"}},"data":{"entity":{"name":"Embed List","subtitle":"Owner","trackList":[{"uri":"spotify:track:t1","title":"Blinding Lights","subtitle":"The Weeknd","duration":200000}]}}}}}}</script></html>`))
			case r.URL.Path == "/pathfinder/v1/query":
				if failPartner {
					http.Error(w, "rotated", http.StatusBadRequest)
					return
				}
				_, _ = w.Write([]byte(`{"data":{"playlistV2":{"name":"Full Spotify","ownerV2":{"data":{"name":"DJ"}},"content":{"totalCount":2,"items":[{"itemV2":{"data":{"__typename":"Track","uri":"spotify:track:t1","name":"Blinding Lights","artists":{"items":[{"profile":{"name":"The Weeknd"}}]},"albumOfTrack":{"name":"After Hours"},"trackDuration":{"totalMilliseconds":200000}}}},{"itemV2":{"data":{"__typename":"Track","uri":"spotify:track:t2","name":"Starboy","artists":{"items":[{"profile":{"name":"The Weeknd"}}]},"albumOfTrack":{"name":"Starboy"},"trackDuration":{"totalMilliseconds":230000}}}}]}}}}`))
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.spotifyEmbedBase = srv.URL
		p.spotifyPartnerURL = srv.URL + "/pathfinder/v1/query"

		pl, err := p.Parse(ctx, "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", ParseOptions{})
		if err != nil || len(pl.Tracks) != 2 || pl.Name != "Full Spotify" {
			t.Fatalf("Spotify Pathfinder failed: pl=%+v err=%v", pl, err)
		}

		failPartner = true
		plFallback, err := p.Parse(ctx, "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", ParseOptions{})
		if err != nil || len(plFallback.Tracks) != 1 || plFallback.Name != "Embed List" {
			t.Fatalf("Spotify embed fallback failed: pl=%+v err=%v", plFallback, err)
		}
	})

	t.Run("AppleAMPAndHTMLFallback", func(t *testing.T) {
		hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"ES256"}`))
		pay := base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"AMPWebPlay","exp":9999999999}`))
		fakeJWT := hdr + "." + pay + "." + base64.RawURLEncoding.EncodeToString([]byte("sig12345678901234567890"))

		failAMP := false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/us/404":
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`<script src="/assets/index~abc123.js"></script>`))
			case r.URL.Path == "/assets/index~abc123.js":
				_, _ = w.Write([]byte(`const tok="` + fakeJWT + `";`))
			case strings.HasPrefix(r.URL.Path, "/v1/catalog/"):
				if failAMP {
					http.Error(w, "denied", http.StatusForbidden)
					return
				}
				_, _ = w.Write([]byte(`{"data":[{"attributes":{"name":"Apple Hits","curatorName":"Apple Music","trackCount":1},"relationships":{"tracks":{"data":[{"id":"s1","type":"songs","attributes":{"name":"Cruel Summer","artistName":"Taylor Swift","albumName":"Lover","durationInMillis":178000}}]}}}]}`))
			default:
				_, _ = w.Write([]byte(`<html><script type="application/json" id="serialized-server-data">{"data":[{"data":{"sections":[{"itemKind":"containerDetailHeaderLockup","items":[{"title":"HTML Apple"}]},{"itemKind":"trackLockup","items":[{"id":"s2","title":"Style","artistName":"Taylor Swift","duration":231000}]}]}}]}</script></html>`))
			}
		}))
		defer srv.Close()

		p := NewParserWithClient(srv.Client())
		p.appleWebBase = srv.URL
		p.appleAMPBase = srv.URL

		pl, err := p.Parse(ctx, "https://music.apple.com/cn/playlist/hits/pl.test123", ParseOptions{})
		if err != nil || len(pl.Tracks) != 1 || pl.Name != "Apple Hits" || pl.Tracks[0].Title != "Cruel Summer" {
			t.Fatalf("Apple AMP failed: pl=%+v err=%v", pl, err)
		}

		failAMP = true
		pl2, err := p.Parse(ctx, "https://music.apple.com/cn/playlist/hits/pl.test123", ParseOptions{})
		if err != nil || len(pl2.Tracks) != 1 || pl2.Name != "HTML Apple" || pl2.Tracks[0].Title != "Style" {
			t.Fatalf("Apple HTML fallback failed: pl=%+v err=%v", pl2, err)
		}
	})
}
