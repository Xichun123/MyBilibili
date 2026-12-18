package bilibili

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestPlaylistTitleFilteringAndRanking(t *testing.T) {
	t.Run("RejectsSingleLoopAndNonMultiP", func(t *testing.T) {
		bad := []string{
			"循环歌单|【拼好歌】|“世界上梗最多的歌出现了”",
			"【循环歌单】⚡雪地里传来了跑操声⚡",
			"不分P 精选百首宝藏歌单",
			"无分P 1小时循环 纯音乐",
			"单曲循环 一小时 治愈",
			"",
		}
		for _, title := range bad {
			if !isRejectedPlaylistTitle(title) {
				t.Fatalf("expected title %q to be rejected", title)
			}
		}
		good := []string{
			"【神仙打架】华语乐坛神仙打架150首歌曲（分P）",
			"【时长8小时】适合看书听的轻音乐，专心写作业",
			"【卷王必备歌单】动力满满！适合疲惫/迷茫/困倦",
		}
		for _, title := range good {
			if isRejectedPlaylistTitle(title) {
				t.Fatalf("expected title %q to be accepted", title)
			}
		}
	})

	t.Run("CategoryRelevanceAndStrictFilter", func(t *testing.T) {
		raw := `{
			"code": 0,
			"data": {
				"result": [
					{"bvid": "BV1loop1", "title": "循环歌单 | 英文热歌", "author": "A", "favorites": 999999, "play": 1000000, "duration": "62:10"},
					{"bvid": "BV1cross", "title": "【神仙打架】华语乐坛150首（分P）", "author": "B", "favorites": 146020, "play": 46767118, "duration": "667:37"},
					{"bvid": "BV1en001", "title": "2010-2020年<em class=\"keyword\">欧美</em>流行神曲TOP100", "author": "C", "favorites": 8074, "play": 500000, "duration": "400:00"},
					{"bvid": "BV1en002", "title": "世界上最好听的50首经典英文歌曲合集", "author": "D", "favorites": 101105, "play": 9000000, "duration": "180:00"},
					{"bvid": "BV1en003", "title": "欧美超经典DJ舞曲200首", "author": "E", "favorites": 2204, "play": 200000, "duration": "500:00"},
					{"bvid": "BV1en004", "title": "50首刻进青春的欧美老歌", "author": "F", "favorites": 500, "play": 30000, "duration": "210:00"},
					{"bvid": "BV1en1p", "title": "欧美经典英文歌曲串烧", "author": "G", "favorites": 50000, "play": 999999, "duration": "65:00"}
				]
			}
		}`
		var resp playlistSearchResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		cands := parsePlaylistSearchCandidates(&resp, PlaylistCatWestern)
		// 循环歌单应已在候选阶段剔除
		for _, c := range cands {
			if c.BVID == "BV1loop1" {
				t.Fatalf("expected loop playlist filtered out before pagelist check")
			}
		}
		pageCounts := map[string]int{
			"BV1cross": 150,
			"BV1en001": 100,
			"BV1en002": 50,
			"BV1en003": 169,
			"BV1en004": 50,
			"BV1en1p":  1, // 单 P 串烧必须被过滤
		}
		items := filterAndRankPlaylists(cands, pageCounts, "欧美")
		if len(items) != 4 {
			t.Fatalf("expected 4 strict relevant multi-P western playlists (excluding cross-category BV1cross and 1P BV1en1p), got %d: %+v", len(items), items)
		}
		// 应按收藏量倒序，高口碑 10万收藏的 BV1en002 排第一
		if items[0].BVID != "BV1en002" || items[0].PageCount != 50 || items[0].Favorites != 101105 {
			t.Fatalf("expected BV1en002 ranked first, got %+v", items[0])
		}
		if items[1].BVID != "BV1en001" || items[1].Title != "2010-2020年欧美流行神曲TOP100" {
			t.Fatalf("expected cleaned title on items[1], got %+v", items[1])
		}
	})

	t.Run("StudyCategoryMatchesStudyKeywords", func(t *testing.T) {
		if !matchesPlaylistCategory(PlaylistCatStudy, "【超长歌单】9小时补作业必备专属音乐合集") {
			t.Fatalf("expected homework playlist to match study")
		}
		if !matchesPlaylistCategory(PlaylistCatStudy, "【时长8小时】适合看书听的轻音乐，专心写作业") {
			t.Fatalf("expected reading light music to match study")
		}
		if matchesPlaylistCategory(PlaylistCatStudy, "【车载U盘】分P版，盘点100首华语经典老歌合集") {
			t.Fatalf("did not expect car USB playlist to match study")
		}
	})
}

func TestSearchPlaylistsCoreExtractionAndFiltering(t *testing.T) {
	t.Run("ExtractCoreStripsGenericIntentWords", func(t *testing.T) {
		cases := []struct {
			in         string
			wantCore   string
			wantTokens []string
		}{
			{"王力宏", "王力宏", []string{"王力宏"}},
			{"王力宏 歌单", "王力宏", []string{"王力宏"}},
			{"王力宏的歌单", "王力宏", []string{"王力宏"}},
			{"王力宏 合集 分P", "王力宏", []string{"王力宏"}},
			{"周杰伦 演唱会 合集", "周杰伦 演唱会", []string{"周杰伦", "演唱会"}},
			{"歌单", "歌单", nil},
		}
		for _, tc := range cases {
			core, toks := extractPlaylistSearchCore(tc.in)
			if core != tc.wantCore {
				t.Fatalf("extractPlaylistSearchCore(%q) core=%q want %q", tc.in, core, tc.wantCore)
			}
			if len(toks) != len(tc.wantTokens) {
				t.Fatalf("extractPlaylistSearchCore(%q) tokens=%v want %v", tc.in, toks, tc.wantTokens)
			}
			for i := range toks {
				if toks[i] != tc.wantTokens[i] {
					t.Fatalf("extractPlaylistSearchCore(%q) tokens[%d]=%q want %q", tc.in, i, toks[i], tc.wantTokens[i])
				}
			}
		}
	})

	t.Run("DropsUnrelatedAndSinglePartAndDemotesAccompaniment", func(t *testing.T) {
		raw := `{
			"code": 0,
			"data": {
				"result": [
					{"bvid": "BV1unrelated", "title": "【神仙打架】华语乐坛150首（分P）", "author": "典藏音乐", "favorites": 146124, "play": 46767118, "duration": "667:37"},
					{"bvid": "BV1short1p", "title": "王力宏《爱错》Hi-Res", "author": "JLRS", "favorites": 304385, "play": 5000000, "duration": "4:01"},
					{"bvid": "BV1long1p", "title": "【王力宏】精选歌单合集30分钟", "author": "精选音乐", "favorites": 4339, "play": 200000, "duration": "36:20"},
					{"bvid": "BV1ktv", "title": "王力宏伴奏 KTV字幕伴奏全收录", "author": "Magic成", "favorites": 3205, "play": 500000, "duration": "391:40"},
					{"bvid": "BV1good1", "title": "【Hi-Res无损】2025年<em class=\"keyword\">王力宏</em>100首精选歌曲合集 值得单曲循环的歌单", "author": "皓晨音乐", "favorites": 10707, "play": 900000, "duration": "401:38"},
					{"bvid": "BV1good2", "title": "王力宏MV和专辑歌曲全整理合集", "author": "Win7", "favorites": 15234, "play": 1800000, "duration": "844:53"},
					{"bvid": "BV1good3", "title": "【王力宏】经典专辑分P合集", "author": "听歌站", "favorites": 587, "play": 50000, "duration": "42:10"}
				]
			}
		}`
		var resp playlistSearchResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		_, toks := extractPlaylistSearchCore("王力宏的歌单")
		cands := parseUserSearchPlaylistCandidates(&resp, toks, false)
		for _, c := range cands {
			if c.BVID == "BV1unrelated" || c.BVID == "BV1short1p" {
				t.Fatalf("unexpected candidate kept before pagelist check: %+v", c)
			}
		}
		pageCounts := map[string]int{
			"BV1long1p": 1,
			"BV1ktv":    93,
			"BV1good1":  97,
			"BV1good2":  197,
			"BV1good3":  10,
		}
		items := filterAndRankSearchPlaylists(cands, pageCounts)
		if len(items) != 4 {
			t.Fatalf("expected 4 multi-P Leehom playlists, got %d: %+v", len(items), items)
		}
		// 正常人声歌单按收藏倒序排在前面，KTV 伴奏排最后
		wantOrder := []string{"BV1good2", "BV1good1", "BV1good3", "BV1ktv"}
		for i, want := range wantOrder {
			if items[i].BVID != want {
				t.Fatalf("items[%d]=%s, want %s (all=%+v)", i, items[i].BVID, want, items)
			}
		}
	})
}

func TestLiveSearchPlaylists(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live Bilibili playlist search tests")
	}
	client := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_ = client.EnsureGuestIdentity(ctx)

	for _, kw := range []string{"王力宏", "草东没有派对"} {
		items, hasMore, err := client.SearchPlaylistsPage(ctx, kw, 1)
		if err != nil {
			t.Fatalf("SearchPlaylistsPage(%q, 1): %v", kw, err)
		}
		if len(items) < 2 {
			t.Fatalf("SearchPlaylistsPage(%q, 1): expected >=2 real multi-P playlists, got %d", kw, len(items))
		}
		for _, it := range items {
			if it.PageCount < minSearchPlaylistPages {
				t.Fatalf("SearchPlaylistsPage(%q, 1): item %s has PageCount=%d < %d", kw, it.BVID, it.PageCount, minSearchPlaylistPages)
			}
		}
		t.Logf("LIVE SearchPlaylistsPage(%q, 1): count=%d hasMore=%v top=%q (%dP, fav=%d)", kw, len(items), hasMore, items[0].Title, items[0].PageCount, items[0].Favorites)
		if kw == "王力宏" && hasMore {
			p2, more2, err := client.SearchPlaylistsPage(ctx, kw, 2)
			if err != nil {
				t.Fatalf("SearchPlaylistsPage(%q, 2): %v", kw, err)
			}
			t.Logf("LIVE SearchPlaylistsPage(%q, 2): count=%d hasMore=%v", kw, len(p2), more2)
		}
	}
}

func TestLiveMusicPlaylists(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live Bilibili multi-P playlist tests")
	}
	client := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	_ = client.EnsureGuestIdentity(ctx)

	for _, cat := range []PlaylistCategory{PlaylistCatFeatured, PlaylistCatStudy, PlaylistCatJapanese} {
		items, err := client.MusicPlaylists(ctx, cat, 1)
		if err != nil {
			t.Fatalf("MusicPlaylists(%s): %v", cat, err)
		}
		if len(items) < 3 {
			t.Fatalf("MusicPlaylists(%s): expected >=3 items, got %d", cat, len(items))
		}
		for _, it := range items {
			if it.PageCount < minMultiPlaylistPages {
				t.Fatalf("MusicPlaylists(%s): item %s has PageCount=%d < %d", cat, it.BVID, it.PageCount, minMultiPlaylistPages)
			}
		}
		t.Logf("LIVE playlist[%s]: count=%d top=%q (%dP, fav=%d)", cat, len(items), items[0].Title, items[0].PageCount, items[0].Favorites)
	}
}
