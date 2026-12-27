package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

func TestIsCurrentTrackMatching(t *testing.T) {
	resolvedP1 := &bilibili.Track{BVID: "BV1PLAYING05", CID: 101, Page: 1, TotalPages: 2}
	resolvedP2 := &bilibili.Track{BVID: "BV1PLAYING05", CID: 102, Page: 2, TotalPages: 2}
	unresolved := &bilibili.Track{BVID: "BV1PLAYING05", CID: 0, Page: 1, TotalPages: 2}

	cases := []struct {
		name    string
		current *bilibili.Track
		item    bilibili.Track
		want    bool
	}{
		{
			name:    "nil current",
			current: nil,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 0},
			want:    false,
		},
		{
			name:    "search row without CID matches resolved P1",
			current: resolvedP1,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 0, Page: 1, TotalPages: 2},
			want:    true,
		},
		{
			name:    "search row without CID matches resolved P2 of same video",
			current: resolvedP2,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 0, Page: 1, TotalPages: 2},
			want:    true,
		},
		{
			name:    "different BVID never matches",
			current: resolvedP1,
			item:    bilibili.Track{BVID: "BV1OTHER0001", CID: 0},
			want:    false,
		},
		{
			name:    "multi-P detail row P1 does not match resolved P2",
			current: resolvedP2,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 101, Page: 1, TotalPages: 2},
			want:    false,
		},
		{
			name:    "multi-P detail row P2 matches resolved P2",
			current: resolvedP2,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 102, Page: 2, TotalPages: 2},
			want:    true,
		},
		{
			name:    "unresolved current only highlights P1 on multi-P detail",
			current: unresolved,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 101, Page: 1, TotalPages: 2},
			want:    true,
		},
		{
			name:    "unresolved current does not highlight P2 on multi-P detail",
			current: unresolved,
			item:    bilibili.Track{BVID: "BV1PLAYING05", CID: 102, Page: 2, TotalPages: 2},
			want:    false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isCurrentTrack(tc.current, tc.item); got != tc.want {
				t.Fatalf("isCurrentTrack(%+v, %+v) = %v, want %v", tc.current, tc.item, got, tc.want)
			}
		})
	}
}

func TestSearchRowHighlightsWhenResolvedCIDPlays(t *testing.T) {
	a := newTestApp(t)
	a.page.Set(PageSearch)

	searchRow := bilibili.Track{
		BVID:       "BV1PLAYING05",
		CID:        0, // 搜索接口不返回 CID
		Title:      "周杰伦十大超神现场",
		Artist:     "到处看花花",
		Duration:   5006,
		Page:       1,
		TotalPages: 2,
		Source:     "搜索",
	}
	a.dataMu.Lock()
	a.searchResults = []bilibili.Track{
		{BVID: "BV1OTHER0001", CID: 0, Title: "其他曲目", Artist: "其他UP", Duration: 300, Page: 1},
		searchRow,
	}
	a.dataMu.Unlock()
	bumpSig(a.searchVer)

	// 开播后解析出真实 CID，Key 从 "BVID" 变为 "BVID:CID"，搜索行仍须识别为当前曲目
	resolved := searchRow
	resolved.CID = 987654321
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{resolved}, 0)
	bumpSig(a.playerVer)

	tt := ui.NewTester(a.View, 1220, 780)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()

	if _, hasPlaying := tt.Find("正在播放"); !hasPlaying {
		if _, hasPaused := tt.Find("当前已暂停"); !hasPaused {
			t.Fatalf("expected active track equalizer indicator on search row with CID=0, texts=%q", tt.Texts())
		}
	}
	assertCleanReactivity(t, tt)
}
