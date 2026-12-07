package app

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/comments"
)

func seedCommentsTestApp(t *testing.T, dark bool) (*App, bilibili.Track) {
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

	a.darkMode.Set(dark)
	if dark {
		a.themePref.Set("dark")
	} else {
		a.themePref.Set("light")
	}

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
		"高中晚自习下课的时候，走廊里总是飘着一阵微风，MP3 里循环的就是这首晴天。",
		"那时候总觉得时间很慢，一张草稿纸可以写满整个夏天，耳机分给同桌一半就能开心一整天。",
		"后来毕业各自去了不同的城市，偶尔在地铁里随机播到前奏，心里还是会突然安静下来。",
		"原来有些歌不是用来听旋律的，而是用来封存某一年夏天的空气和阳光。",
		"愿每一个此刻还在听这首歌的人，都能在忙碌的生活里留住一点温柔。",
		"—— 写给十年前坐在教室窗边的自己 ❤️",
	}, "\n")

	neItems := []comments.Comment{
		{
			ID:         "1001",
			Source:     comments.SourceNetEase,
			Author:     "夏夜晚风",
			Content:    longStory,
			TimeStr:    "2021-06-18",
			LikedCount: 128400,
			IPLocation: "浙江",
			ReplyCount: 14,
			BeReplied: &comments.QuotedComment{
				ID:      "900",
				Author:  "听风的少年",
				Content: "从前从前，有个人爱你很久。",
			},
		},
		{
			ID:         "1002",
			Source:     comments.SourceNetEase,
			Author:     "晴天小猪",
			Content:    "前奏吉他一响，整个青春都回来了 😭",
			TimeStr:    "昨天 22:15",
			LikedCount: 4320,
			IPLocation: "四川",
			ReplyCount: 3,
			BeReplied: &comments.QuotedComment{
				ID:      "899",
				Content: "原评论已删除",
				Deleted: true,
			},
		},
		{
			ID:         "1003",
			Source:     comments.SourceNetEase,
			Author:     "云村路人",
			Content:    "没想到在 B 站听歌也能顺手刷到云村热评，太舒服了 👍",
			TimeStr:    "3天前",
			LikedCount: 618,
			IPLocation: "上海",
		},
	}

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
	a.commentItems = neItems
	a.commentFloors = map[string]*commentFloorState{
		"1001": {
			total:   14,
			hasMore: true,
			replies: []comments.Comment{
				{
					ID:         "10011",
					Source:     comments.SourceNetEase,
					Author:     "橘子汽水",
					Content:    "同款记忆，MP3 还是那种带小屏幕的纽曼 😄",
					TimeStr:    "2021-06-19",
					LikedCount: 256,
					IPLocation: "江苏",
				},
				{
					ID:         "10012",
					Source:     comments.SourceNetEase,
					Author:     "旧时光胶囊",
					Content:    "十年过去了，前奏还是能一秒把人拉回高三晚自习。",
					TimeStr:    "08-14",
					LikedCount: 89,
					IPLocation: "广东",
					BeReplied: &comments.QuotedComment{
						ID:     "10011",
						Author: "橘子汽水",
					},
				},
			},
		},
	}
	a.dataMu.Unlock()
	bumpSig(a.commentsVer)
	return a, track
}

func seedBiliComments(a *App, track bilibili.Track) {
	a.dataMu.Lock()
	a.commentTrackKey = track.Key()
	a.commentSource = comments.SourceBilibili
	a.commentSort = comments.SortHot
	a.commentTotal = 243137
	a.commentHasMore = false
	a.commentGuestLimited = true
	a.commentItems = []comments.Comment{
		{
			ID:         "b1",
			Source:     comments.SourceBilibili,
			Author:     "音乐搬运站",
			Content:    "合集时间戳指路：02:15 副歌高潮，03:40 尾奏吉他独奏，喜欢的朋友点个三连！",
			TimeStr:    "2024-05-01",
			LikedCount: 15200,
			IPLocation: "北京",
			Pinned:     true,
			ReplyCount: 6,
			Timestamps: comments.ExtractTimestamps("02:15 03:40", track.Duration),
		},
		{
			ID:         "b2",
			Source:     comments.SourceBilibili,
			Author:     "弹幕护体",
			Content:    "B 站 4K 修复版音质真的绝了，配合网易云热评双厨狂喜。",
			TimeStr:    "2小时前",
			LikedCount: 812,
			IPLocation: "广东",
			ReplyCount: 2,
		},
		{
			ID:         "b3",
			Source:     comments.SourceBilibili,
			Author:     "深夜听歌人",
			Content:    "02:15 空降成功，循环一下午了。",
			TimeStr:    "昨天 19:20",
			LikedCount: 194,
			IPLocation: "湖北",
			Timestamps: comments.ExtractTimestamps("02:15", track.Duration),
		},
	}
	a.dataMu.Unlock()
	bumpSig(a.commentsVer)
}

func saveTestPNG(t *testing.T, tt *ui.Tester, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatalf("create %s: %v", path, err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatalf("encode %s: %v", path, err)
	}
	_ = f.Close()
}

func TestDesktopAndMobileCommentsUI(t *testing.T) {
	shotDir := os.Getenv("MYBILI_COMMENTS_SHOT_DIR")

	t.Run("DesktopNetEaseCommentsFoldFloorCopyAndRebind", func(t *testing.T) {
		a, _ := seedCommentsTestApp(t, true)
		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()

		for _, want := range []string{"歌词", "评论", "队列 (1)", "网易云热评", "B站评论", "自动匹配：《晴天》 - 周杰伦", "换一首", "展开全文", "查看 14 条回复"} {
			if !tt.HasText(want) {
				t.Fatalf("desktop netease view missing %q; texts=%q", want, tt.Texts())
			}
		}

		// Expand long comment + expand floor replies
		if err := tt.Click("展开全文"); err != nil {
			t.Fatalf("click 展开全文: %v", err)
		}
		tt.Frame()
		if !tt.HasText("收起") {
			t.Fatalf("expected 收起 after expanding long comment")
		}
		if err := tt.Click("查看 14 条回复"); err != nil {
			t.Fatalf("click 查看 14 条回复: %v", err)
		}
		tt.Frame()
		if !tt.HasText("橘子汽水") || !tt.HasText("收起回复") {
			t.Fatalf("expected expanded floor replies visible, texts=%q", tt.Texts())
		}

		if shotDir != "" {
			saveTestPNG(t, tt, filepath.Join(shotDir, "01-desk-dark-netease-hot.png"))
			// Narrow desktop window check (960x640)
			narrow := ui.NewTester(a.View, 960, 640)
			narrow.Frame()
			saveTestPNG(t, narrow, filepath.Join(shotDir, "02-desk-narrow-netease.png"))
		}

		// Copy comment text shows toast
		if err := tt.Click("复制评论"); err != nil {
			t.Fatalf("click 复制评论: %v", err)
		}
		tt.Frame()
		if !tt.HasText("已复制评论内容") {
			t.Fatalf("expected copy toast, texts=%q", tt.Texts())
		}

		// Rebind song modal opens in NetEase-only mode
		if err := tt.Click("更换匹配的网易云歌曲"); err != nil {
			t.Fatalf("click rebind: %v", err)
		}
		tt.Frame()
		if !a.lyricModalOpen.Peek() || !a.lyricModalNetEaseOnly.Peek() || !tt.HasText("搜索并绑定网易云歌曲") {
			t.Fatalf("expected NetEase rebind modal open, modal=%v neOnly=%v", a.lyricModalOpen.Peek(), a.lyricModalNetEaseOnly.Peek())
		}
		if shotDir != "" {
			saveTestPNG(t, tt, filepath.Join(shotDir, "05-desk-rebind-modal.png"))
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("DesktopLightUnmatchedAndBilibiliComments", func(t *testing.T) {
		a, track := seedCommentsTestApp(t, false)
		a.dataMu.Lock()
		a.commentMatchSongID = ""
		a.commentMatchTitle = ""
		a.commentMatchArtist = ""
		a.commentItems = nil
		a.commentTotal = 0
		a.commentHasMore = false
		a.dataMu.Unlock()
		bumpSig(a.commentsVer)

		tt := ui.NewTester(a.View, 1220, 820)
		tt.Frame()
		if !tt.HasText("暂未自动匹配到对应的网易云原曲") || !tt.HasText("手动搜索网易云歌曲") {
			t.Fatalf("expected unmatched NetEase state, texts=%q", tt.Texts())
		}
		if shotDir != "" {
			saveTestPNG(t, tt, filepath.Join(shotDir, "03-desk-light-netease-unmatched.png"))
		}

		// Bilibili dual-source view with pinned reply, timestamp pills, multi-P notice, and guest banner
		a.darkMode.Set(true)
		a.themePref.Set("dark")
		seedBiliComments(a, track)
		tt.Frame()
		for _, want := range []string{"UP主置顶", "空降 02:15", "空降 03:40", "未登录 B 站仅展示前 3 条热评", "登录 B 站", "该视频共 12P"} {
			if !tt.HasText(want) {
				t.Fatalf("desktop bili comments missing %q; texts=%q", want, tt.Texts())
			}
		}
		if shotDir != "" {
			saveTestPNG(t, tt, filepath.Join(shotDir, "04-desk-dark-bili-comments.png"))
		}
		assertCleanReactivity(t, tt)
	})

	t.Run("MobileCommentsBottomSheetAndFloorSubView", func(t *testing.T) {
		a, track := seedCommentsTestApp(t, true)
		a.nowPlayingTab.Set(0)
		a.commentSheetOpen.Set(false)

		mt := ui.NewTester(a.View, 390, 844)
		mt.Frame()
		if shotDir != "" {
			saveTestPNG(t, mt, filepath.Join(shotDir, "06-mobile-np-toolbar.png"))
		}

		if err := mt.Click("查看评论"); err != nil {
			t.Fatalf("click mobile comment button: %v", err)
		}
		mt.Frame()
		if !a.commentSheetOpen.Peek() {
			t.Fatalf("expected mobile commentSheetOpen=true")
		}
		for _, want := range []string{"网易云热评", "B站评论", "自动匹配：《晴天》 - 周杰伦", "换一首", "查看 14 条回复"} {
			if !mt.HasText(want) {
				t.Fatalf("mobile netease sheet missing %q; texts=%q", want, mt.Texts())
			}
		}
		if shotDir != "" {
			saveTestPNG(t, mt, filepath.Join(shotDir, "07-mobile-sheet-netease.png"))
		}

		// Tap floor replies -> enters in-sheet sub-view
		if err := mt.Click("查看 14 条回复"); err != nil {
			t.Fatalf("click mobile floor button: %v", err)
		}
		mt.Frame()
		if a.commentMobileFloorID.Peek() != "1001" || !mt.HasText("回复详情") || !mt.HasText("返回全部评论") || !mt.HasText("橘子汽水") {
			t.Fatalf("expected mobile floor sub-view, floorID=%q texts=%q", a.commentMobileFloorID.Peek(), mt.Texts())
		}
		if shotDir != "" {
			saveTestPNG(t, mt, filepath.Join(shotDir, "09-mobile-sheet-floor.png"))
		}

		// Return to list and verify Bilibili dual-source sheet
		if err := mt.Click("返回全部评论"); err != nil {
			t.Fatalf("click 返回全部评论: %v", err)
		}
		seedBiliComments(a, track)
		// 推进模拟时钟让弹簧分段指示器走完真实过渡帧，验证切源后的最终落位
		mt.Frame()
		mt.Advance(600 * time.Millisecond)
		mt.Frame()
		if !mt.HasText("置顶") || !mt.HasText("空降 02:15") || !mt.HasText("未登录仅显示前 3 条热评") {
			t.Fatalf("mobile bili sheet missing expected elements, texts=%q", mt.Texts())
		}
		if shotDir != "" {
			saveTestPNG(t, mt, filepath.Join(shotDir, "08-mobile-sheet-bili.png"))
		}
		assertCleanReactivity(t, mt)
	})
}

func TestCommentDebounceDoesNotFetchWhenHidden(t *testing.T) {
	a, track := seedCommentsTestApp(t, true)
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
