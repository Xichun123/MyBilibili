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
