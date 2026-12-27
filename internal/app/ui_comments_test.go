package app

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
)

func seedCommentsTestApp(t *testing.T) (*App, bilibili.Track) {
	t.Helper()
	a := newTestApp(t)

	track := bilibili.Track{
		BVID:       "BV1GJ411x7h7",
		AID:        80433022,
		CID:        137649199,
		Title:      "【4K修复】周杰伦 - 晴天 (官方完整版)",
		Artist:     "音乐搬运站",
		Duration:   269,
		TotalPages: 12,
		PartTitle:  "晴天",
	}
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{track}, 0)
	bumpSig(a.playerVer)
	a.nowPlayingOpen.Set(true)
	a.nowPlayingTab.Set(1)

	longStory := strings.Join([]string{
		"第一行：晚自习下课走廊里循环着这首晴天。",
		"第二行：耳机分给同桌一半就能开心一整天。",
		"第三行：后来各自去不同城市，地铁里听到前奏仍会安静。",
		"第四行：有些歌用来封存某一年夏天的空气与阳光。",
		"第五行：愿忙碌生活里也能留住一点温柔。",
		"第六行：写给十年前坐在窗边的自己。",
	}, "\n")

	a.dataMu.Lock()
	a.commentTrackKey = track.Key()
	a.commentSource = comments.SourceNetEase
	a.commentSort = comments.SortHot
	a.commentMatchSongID = "186016"
	a.commentMatchTitle = "晴天"
	a.commentMatchArtist = "周杰伦"
	a.commentMatchChecked = true
	a.commentTotal = 1969827
	a.commentHasMore = true
	a.commentItems = []comments.Comment{
		{
			ID:         "1001",
			Source:     comments.SourceNetEase,
			Author:     "夏夜晚风",
			Content:    longStory,
			TimeStr:    "2021-06-18",
			LikedCount: 128400,
			ReplyCount: 14,
		},
	}
	a.commentFloors = map[string]*commentFloorState{
		"1001": {
			total:   14,
			hasMore: true,
			replies: []comments.Comment{
				{ID: "10011", Source: comments.SourceNetEase, Author: "橘子汽水", Content: "同款青春记忆。", TimeStr: "2021-06-19", LikedCount: 256},
			},
		},
	}
	a.dataMu.Unlock()
	bumpSig(a.commentsVer)
	return a, track
}

func TestCommentsSourceSwitchAndFloor(t *testing.T) {
	a, track := seedCommentsTestApp(t)
	tt := ui.NewTester(a.View, 1220, 820)
	tt.Frame()

	for _, want := range []string{"网易云热评", "B站评论", "自动匹配：《晴天》 - 周杰伦", "展开全文", "查看 14 条回复"} {
		if !tt.HasText(want) {
			t.Fatalf("netease comments missing %q; texts=%q", want, tt.Texts())
		}
	}

	// 展开长评与楼中楼回复
	if err := tt.Click("展开全文"); err != nil {
		t.Fatalf("click 展开全文: %v", err)
	}
	if err := tt.Click("查看 14 条回复"); err != nil {
		t.Fatalf("click 查看 14 条回复: %v", err)
	}
	tt.Frame()
	if !tt.HasText("收起") || !tt.HasText("橘子汽水") || !tt.HasText("收起回复") {
		t.Fatalf("expected expanded comment and floor replies, texts=%q", tt.Texts())
	}

	// 更换匹配歌曲应打开仅限网易云的搜索绑定弹窗
	if err := tt.Click("更换匹配的网易云歌曲"); err != nil {
		t.Fatalf("click rebind: %v", err)
	}
	tt.Frame()
	if !a.lyricModalOpen.Peek() || !a.lyricModalNetEaseOnly.Peek() {
		t.Fatalf("expected NetEase-only rebind modal open, modal=%v neOnly=%v", a.lyricModalOpen.Peek(), a.lyricModalNetEaseOnly.Peek())
	}
	a.lyricModalOpen.Set(false)

	// 切换至 B 站评论源：置顶标识、时间戳空降胶囊、未登录限制与多 P 提示
	a.dataMu.Lock()
	a.commentSource = comments.SourceBilibili
	a.commentTotal = 243137
	a.commentHasMore = false
	a.commentGuestLimited = true
	a.commentItems = []comments.Comment{
		{
			ID:         "b1",
			Source:     comments.SourceBilibili,
			Author:     "音乐搬运站",
			Content:    "合集时间戳指路：02:15 副歌高潮，03:40 尾奏吉他独奏",
			TimeStr:    "2024-05-01",
			LikedCount: 15200,
			Pinned:     true,
			Timestamps: comments.ExtractTimestamps("02:15 03:40", track.Duration),
		},
	}
	a.dataMu.Unlock()
	bumpSig(a.commentsVer)
	tt.Frame()

	for _, want := range []string{"UP主置顶", "空降 02:15", "空降 03:40", "未登录 B 站仅展示前 3 条热评", "该视频共 12P"} {
		if !tt.HasText(want) {
			t.Fatalf("bilibili comments missing %q; texts=%q", want, tt.Texts())
		}
	}
	assertCleanReactivity(t, tt)
}

func TestCommentDebounceDoesNotFetchWhenHidden(t *testing.T) {
	a, track := seedCommentsTestApp(t)
	a.dataMu.Lock()
	a.commentVisible = false
	a.commentTrackKey = track.Key()
	a.dataMu.Unlock()

	a.scheduleCommentsForTrack(bilibili.Track{BVID: "BV1NEW", CID: 1, Title: "新歌"})
	time.Sleep(50 * time.Millisecond)

	a.dataMu.RLock()
	timer := a.commentDebounceTimer
	key := a.commentTrackKey
	a.dataMu.RUnlock()
	if timer != nil || key != "" {
		t.Fatalf("hidden comments panel should invalidate trackKey without starting fetch timer, timer=%v key=%q", timer, key)
	}
}
