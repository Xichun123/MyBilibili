package bilibili

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestDiscoverParsers(t *testing.T) {
	t.Run("ComprehensiveRankStringIDsAndRelatedArchive", func(t *testing.T) {
		raw := `{
			"code": 0,
			"data": {
				"list": [
					{
						"music_title": "流星雨",
						"author": "F4",
						"cover": "//i0.hdslb.com/bfs/music.jpg",
						"bvid": "BV1JJ411x7xd",
						"aid": "80417407",
						"cid": "276120855",
						"related_archive": {
							"bvid": "BV1gK4y157Dx",
							"aid": "885940816",
							"cid": "885940816",
							"cover": "http://i1.hdslb.com/bfs/video.jpg",
							"title": "【4K修复】流星雨",
							"uid": 524270715,
							"username": "时光集市",
							"duration": 273
						}
					},
					{
						"music_title": "无外层CID且关联稿件CID误填为AID",
						"author": "歌手C",
						"cover": "https://i0.hdslb.com/bfs/c.jpg",
						"bvid": "BV1outer0001",
						"aid": "111",
						"cid": "0",
						"related_archive": {
							"bvid": "BV1real00001",
							"aid": "999999",
							"cid": "999999",
							"duration": 210
						}
					},
					{
						"music_title": "无关联稿件但有主BV",
						"author": "歌手B",
						"cover": "https://i0.hdslb.com/bfs/b.jpg",
						"bvid": "BV1xx411c7mD",
						"aid": 12345,
						"cid": 67890
					}
				]
			}
		}`
		var resp comprehensiveRankResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		tracks := parseComprehensiveRankItems(resp.Data.List)
		if len(tracks) != 3 {
			t.Fatalf("got %d tracks, want 3", len(tracks))
		}
		if tracks[0].BVID != "BV1gK4y157Dx" || tracks[0].AID != 885940816 || tracks[0].CID != 276120855 || tracks[0].Duration != 273 {
			t.Fatalf("unexpected track[0]: %+v", tracks[0])
		}
		if tracks[0].Title != "流星雨" || tracks[0].Artist != "F4" || tracks[0].CoverURL != "https://i0.hdslb.com/bfs/music.jpg" {
			t.Fatalf("unexpected track[0] metadata: %+v", tracks[0])
		}
		if tracks[1].BVID != "BV1real00001" || tracks[1].AID != 999999 || tracks[1].CID != 0 {
			t.Fatalf("expected bogus ra.cid==ra.aid with empty outer cid to leave CID=0, got %+v", tracks[1])
		}
		if tracks[2].BVID != "BV1xx411c7mD" || tracks[2].AID != 12345 || tracks[2].CID != 67890 {
			t.Fatalf("unexpected track[2]: %+v", tracks[2])
		}
	})

	t.Run("ToplistPrefersMVAndFallsBackToCreation", func(t *testing.T) {
		items := []toplistMusicItem{
			{
				MusicTitle:       "Call your name",
				Singer:           "澤野弘之,mpi,CASG",
				MVBVID:           "BV15m4y1U7uH",
				MVAID:            697560948,
				MVCover:          "https://i0.hdslb.com/bfs/mv.jpg",
				CreationBVID:     "BV16jsV6KE1L",
				CreationAID:      117615414550472,
				CreationFirstCID: 43606018942,
				CreationDuration: 250,
			},
			{
				MusicTitle:       "海阔天空",
				Singer:           "Beyond",
				MVCover:          "http://i0.hdslb.com/bfs/cover.jpg",
				CreationBVID:     "BV1dL411Z7uG",
				CreationAID:      440332677,
				CreationFirstCID: 1032825891,
				CreationDuration: 242,
			},
		}
		tracks := parseToplistItems(items)
		if len(tracks) != 2 {
			t.Fatalf("got %d tracks, want 2", len(tracks))
		}
		if tracks[0].BVID != "BV15m4y1U7uH" || tracks[0].CID != 0 || tracks[0].Source != "全站音乐榜" {
			t.Fatalf("unexpected track[0]: %+v", tracks[0])
		}
		if tracks[1].BVID != "BV1dL411Z7uG" || tracks[1].CID != 1032825891 || tracks[1].Duration != 242 || tracks[1].CoverURL != "https://i0.hdslb.com/bfs/cover.jpg" {
			t.Fatalf("unexpected track[1]: %+v", tracks[1])
		}
	})

	t.Run("NewMusicFiltersEmptyBVID", func(t *testing.T) {
		raw := `{
			"code": 0,
			"data": {
				"list": [
					{"music_title": "KILLA", "author": "YOASOBI", "bvid": "BV1HW1QzmE6r", "aid": "117704065352969", "cid": "0", "cover": "https://i0.hdslb.com/a.jpg"},
					{"music_title": "无视频纯条目", "author": "X", "bvid": "", "aid": "0", "cid": "0"}
				]
			}
		}`
		var resp newMusicResp
		if err := json.Unmarshal([]byte(raw), &resp); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		tracks := parseNewMusicItems(resp.Data.List)
		if len(tracks) != 1 || tracks[0].BVID != "BV1HW1QzmE6r" || tracks[0].AID != 117704065352969 {
			t.Fatalf("unexpected new music tracks: %+v", tracks)
		}
	})

	t.Run("RegionFeedDropsShortClips", func(t *testing.T) {
		items := []regionFeedArchive{
			{BVID: "BV1short1", Title: "15秒整活", Duration: 15},
			{BVID: "BV1song01", Title: "完整翻唱", Duration: 210},
			{BVID: "BV1song01", Title: "重复项", Duration: 210},
		}
		tracks := parseRegionFeedArchives(items)
		if len(tracks) != 1 || tracks[0].BVID != "BV1song01" {
			t.Fatalf("expected only full song, got %+v", tracks)
		}
	})

	t.Run("ZoneRankingFiltersNonMusicTIDs", func(t *testing.T) {
		items := []zoneRankingItem{
			{BVID: "BV1funny", TID: 138, Title: "搞笑说唱", Duration: 112},
			{BVID: "BV1daily", TID: 21, Title: "日常短视频", Duration: 29},
			{BVID: "BV1mv001", TID: 193, Title: "官方MV", Duration: 220},
			{BVID: "BV1vocal", TID: 30, Title: "VOCALOID原创", Duration: 185},
		}
		tracks := parseZoneRankingItems(items)
		if len(tracks) != 2 || tracks[0].BVID != "BV1mv001" || tracks[1].BVID != "BV1vocal" {
			t.Fatalf("expected only pure music TIDs, got %+v", tracks)
		}
	})

	t.Run("RelatedPrioritizesMusicTIDsAndDropsShorts", func(t *testing.T) {
		items := []zoneRankingItem{
			{BVID: "BV1vlog1", TID: 21, Title: "普通Vlog", Duration: 300},
			{BVID: "BV1short", TID: 193, Title: "20秒片段", Duration: 20},
			{BVID: "BV1mv002", TID: 193, Title: "晴天MV", Duration: 317},
			{BVID: "BV1cov03", TID: 31, Title: "翻唱版", Duration: 240},
		}
		tracks := parseRelatedItems(items)
		if len(tracks) != 3 {
			t.Fatalf("expected 3 tracks, got %d: %+v", len(tracks), tracks)
		}
		if tracks[0].BVID != "BV1mv002" || tracks[1].BVID != "BV1cov03" || tracks[2].BVID != "BV1vlog1" {
			t.Fatalf("expected music TIDs ranked first, got %+v", tracks)
		}
	})
}

func TestLiveDiscoverSources(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live Bilibili discover API tests")
	}
	client := NewClient()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = client.EnsureGuestIdentity(ctx)

	hot1, err := client.MusicHotRank(ctx, 1)
	if err != nil || len(hot1) < 10 {
		t.Fatalf("MusicHotRank(1): err=%v len=%d", err, len(hot1))
	}
	if streams, pErr := client.PlayURL(ctx, hot1[0].BVID, hot1[0].CID); pErr != nil || streams == nil || streams.BestAudio == nil {
		t.Fatalf("PlayURL on MusicHotRank[0] (%s cid=%d) failed: err=%v", hot1[0].BVID, hot1[0].CID, pErr)
	}
	hot2, err := client.MusicHotRank(ctx, 2)
	if err != nil || len(hot2) < 10 {
		t.Fatalf("MusicHotRank(2): err=%v len=%d", err, len(hot2))
	}
	if hot1[0].BVID == hot2[0].BVID {
		t.Fatalf("expected MusicHotRank page 2 to differ from page 1, both start with %s", hot1[0].BVID)
	}

	newSongs, err := client.MusicNewReleases(ctx)
	if err != nil || len(newSongs) < 5 {
		t.Fatalf("MusicNewReleases: err=%v len=%d", err, len(newSongs))
	}

	zone1, err := client.MusicZoneFeed(ctx, 1)
	if err != nil || len(zone1) < 5 {
		t.Fatalf("MusicZoneFeed(1): err=%v len=%d", err, len(zone1))
	}
	zone2, err := client.MusicZoneFeed(ctx, 2)
	if err != nil || len(zone2) < 5 {
		t.Fatalf("MusicZoneFeed(2): err=%v len=%d", err, len(zone2))
	}
	if zone1[0].BVID == zone2[0].BVID {
		t.Fatalf("expected MusicZoneFeed batch 2 to differ from batch 1, both start with %s", zone1[0].BVID)
	}

	rel, err := client.RelatedTracks(ctx, hot1[0].BVID)
	if err != nil || len(rel) < 5 {
		t.Fatalf("RelatedTracks(%s): err=%v len=%d", hot1[0].BVID, err, len(rel))
	}
	t.Logf("LIVE OK: hot1=%d (%s) hot2=%d (%s) new=%d (%s) zone1=%d zone2=%d related=%d",
		len(hot1), hot1[0].Title, len(hot2), hot2[0].Title, len(newSongs), newSongs[0].Title, len(zone1), len(zone2), len(rel))
}
