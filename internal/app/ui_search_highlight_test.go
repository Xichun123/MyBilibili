package app

import (
	"os"
	"path/filepath"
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

func TestSearchListHighlightsPlayingTrack(t *testing.T) {
	shotDir := os.Getenv("MYBILI_SEARCH_SHOT_DIR")
	if shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
	}

	setup := func(t *testing.T) (*App, bilibili.Track, bilibili.Track) {
		t.Helper()
		tmp := t.TempDir()
		a, err := New(Options{
			StatePath:       filepath.Join(tmp, "state.json"),
			CacheDir:        filepath.Join(tmp, "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("New: %v", err)
		}
		t.Cleanup(a.Close)

		a.darkMode = false
		a.themePref = "light"
		a.page = PageSearch

		// 搜索接口（SearchVideos）不返回 CID，因此搜索列表项的 CID 恒为 0
		other := bilibili.Track{
			BVID:     "BV1OTHER0001",
			CID:      0,
			Title:    "周杰伦最巅峰时期的十大封神现场",
			Artist:   "故事的小黄瓜",
			Duration: 3026,
			Page:     1,
			Source:   "搜索",
		}
		playingSearchRow := bilibili.Track{
			BVID:       "BV1PLAYING05",
			CID:        0,
			Title:      "周杰伦十大超神现场",
			Artist:     "到处看花花",
			Duration:   5006,
			Page:       1,
			TotalPages: 2,
			Source:     "搜索",
		}
		a.dataMu.Lock()
		a.searchResults = []bilibili.Track{other, playingSearchRow}
		a.dataMu.Unlock()

		// 播放器开播后经 VideoDetail 解析拿到真实 CID，此时 snap.Track.Key() 为 "BVID:CID"，
		// 与搜索列表项的 Key()（纯 "BVID"）不再相等。
		resolvedPlaying := playingSearchRow
		resolvedPlaying.CID = 987654321
		resolvedPlaying.Duration = 2832
		resolvedPlaying.PartTitle = "上篇"
		a.player.SetCallbacks(nil, nil)
		a.player.PlayQueue([]bilibili.Track{resolvedPlaying}, 0)

		return a, other, playingSearchRow
	}

	t.Run("DesktopSearchRowHighlighted", func(t *testing.T) {
		a, other, playingRow := setup(t)
		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()

		if shotDir != "" {
			saveTestPNG(t, tt, filepath.Join(shotDir, "desktop-search-highlight.png"))
		}

		rOther, ok1 := tt.Find(other.Title)
		rPlay, ok2 := tt.Find(playingRow.Title)
		if !ok1 || !ok2 {
			t.Fatalf("failed to locate search rows: ok1=%v ok2=%v texts=%q", ok1, ok2, tt.Texts())
		}

		// 正在播放/当前曲目左侧序号应被声波图标替代（可访问标签存在，且不再显示第 2 行的数字“2”）
		if _, hasPlaying := tt.Find("正在播放"); !hasPlaying {
			if _, hasPaused := tt.Find("当前已暂停"); !hasPaused {
				t.Fatalf("expected active track equalizer indicator label on desktop search row, texts=%q", tt.Texts())
			}
		}

		img := tt.Image()
		// 取每行右侧空白区域（标题右边，避开文字与按钮）的像素，比较两行底色是否拉开明显高亮
		sampleX := int(rPlay.X + rPlay.W + 40)
		pxOther := img.RGBAAt(sampleX, int(rOther.Y+rOther.H/2))
		pxPlay := img.RGBAAt(sampleX, int(rPlay.Y+rPlay.H/2))

		// 浅色主题下 AccentSoft 为柔和暖红浅底，R 通道显著高于 B 通道；未选中行应为中性冷灰画布底色
		playRedDelta := int(pxPlay.R) - int(pxPlay.B)
		otherRedDelta := int(pxOther.R) - int(pxOther.B)
		if playRedDelta <= otherRedDelta+8 {
			t.Fatalf("expected active search row to have AccentSoft highlight background: other=%+v (R-B=%d) playing=%+v (R-B=%d)",
				pxOther, otherRedDelta, pxPlay, playRedDelta)
		}
	})

	t.Run("MobileSearchRowHighlighted", func(t *testing.T) {
		a, other, playingRow := setup(t)
		mt := ui.NewTester(a.View, 390, 844)
		mt.Frame()
		mt.Advance(250 * time.Millisecond)
		mt.Frame()

		if shotDir != "" {
			saveTestPNG(t, mt, filepath.Join(shotDir, "mobile-search-highlight.png"))
		}

		rOther, ok1 := mt.Find(other.Title)
		rPlay, ok2 := mt.Find(playingRow.Title)
		if !ok1 || !ok2 {
			t.Fatalf("failed to locate mobile search rows: ok1=%v ok2=%v texts=%q", ok1, ok2, mt.Texts())
		}

		if _, hasPlaying := mt.Find("正在播放"); !hasPlaying {
			if _, hasPaused := mt.Find("当前已暂停"); !hasPaused {
				t.Fatalf("expected active track equalizer indicator label on mobile search row, texts=%q", mt.Texts())
			}
		}

		img := mt.Image()
		pxOther := img.RGBAAt(int(rOther.X+4), int(rOther.Y-5))
		pxPlay := img.RGBAAt(int(rPlay.X+4), int(rPlay.Y-5))
		playRedDelta := int(pxPlay.R) - int(pxPlay.B)
		otherRedDelta := int(pxOther.R) - int(pxOther.B)
		if playRedDelta <= otherRedDelta+8 {
			t.Fatalf("expected active mobile search row to have AccentSoft highlight background: other=%+v (R-B=%d) playing=%+v (R-B=%d)",
				pxOther, otherRedDelta, pxPlay, playRedDelta)
		}
	})

	t.Run("DesktopMultiPDetailHighlightsOnlyActivePart", func(t *testing.T) {
		a, _, _ := setup(t)
		a.page = PageVideoDetail
		a.dataMu.Lock()
		a.detail = &bilibili.VideoDetail{
			BVID:   "BV1MULTIP001",
			CID:    1001,
			Title:  "周杰伦经典现场合集",
			Artist: "到处看花花",
			Pages: []bilibili.VideoPage{
				{CID: 1001, Page: 1, Part: "第一首 晴天", Duration: 260},
				{CID: 1002, Page: 2, Part: "第二首 七里香", Duration: 290},
			},
		}
		a.dataMu.Unlock()

		tracks := a.detail.ToTracks()
		a.player.PlayQueue(tracks, 1) // 播放 P2

		tt := ui.NewTester(a.View, 1220, 780)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()

		rP1, ok1 := tt.Find(tracks[0].DisplayTitle())
		rP2, ok2 := tt.Find(tracks[1].DisplayTitle())
		if !ok1 || !ok2 {
			t.Fatalf("failed to locate multi-P rows: ok1=%v ok2=%v texts=%q", ok1, ok2, tt.Texts())
		}
		img := tt.Image()
		sampleX := int(rP2.X + rP2.W + 40)
		pxP1 := img.RGBAAt(sampleX, int(rP1.Y+rP1.H/2))
		pxP2 := img.RGBAAt(sampleX, int(rP2.Y+rP2.H/2))
		if int(pxP2.R)-int(pxP2.B) <= int(pxP1.R)-int(pxP1.B)+8 {
			t.Fatalf("expected only P2 highlighted: P1=%+v P2=%+v", pxP1, pxP2)
		}
	})

	t.Run("MobileSearchSortAndPaginationControls", func(t *testing.T) {
		a, _, _ := setup(t)
		a.dataMu.Lock()
		a.searchKeyword = "周杰伦"
		a.searchTotal = 1000
		a.searchHasMore = true
		a.dataMu.Unlock()

		tt := ui.NewTester(a.View, 390, 844)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()

		for _, label := range []string{"综合", "最多播放", "最新发布", "加载更多"} {
			if _, ok := tt.Find(label); !ok {
				t.Fatalf("expected mobile search control %q, texts=%q", label, tt.Texts())
			}
		}
		if got := formatSearchCountLabel(36, 1000); got != "搜索结果 · 已加载 36 / 1000+" {
			t.Fatalf("unexpected count label: %q", got)
		}
		if got := formatSearchCountLabel(18, 18); got != "搜索结果 · 共 18 条" {
			t.Fatalf("unexpected exact count label: %q", got)
		}
	})
}
