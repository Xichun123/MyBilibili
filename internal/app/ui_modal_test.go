package app

import (
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
	"mybilibili/internal/lyrics"
)

func findPlaylist(pls []library.Playlist, id string) *library.Playlist {
	for i := range pls {
		if pls[i].ID == id {
			return &pls[i]
		}
	}
	return nil
}

func TestDesktopModalsNotBlockedByScrim(t *testing.T) {
	newTestApp := func(t *testing.T) (*App, *ui.Tester, library.Playlist, bilibili.Track) {
		t.Helper()
		tmp := t.TempDir()
		a, err := New(Options{
			StatePath:       filepath.Join(tmp, "state.json"),
			CacheDir:        filepath.Join(tmp, "cache"),
			Headless:        true,
			SkipAutoRefresh: true,
		})
		if err != nil {
			t.Fatalf("app.New: %v", err)
		}
		t.Cleanup(func() { a.Close() })

		pl, err := a.store.CreatePlaylist("听力", nil)
		if err != nil {
			t.Fatalf("CreatePlaylist: %v", err)
		}
		track := bilibili.Track{
			BVID:       "BV1xx411c7mD",
			CID:        123456,
			Title:      "【慢速英语播客】沉浸式日常对话",
			Artist:     "YouTube口语精选",
			Duration:   3600,
			TotalPages: 120,
		}
		a.page = PageSearch
		a.dataMu.Lock()
		a.searchResults = []bilibili.Track{track}
		a.dataMu.Unlock()

		tt := ui.NewTester(a.View, 1220, 780)
		return a, tt, pl, track
	}

	t.Run("AddToPlaylistModal", func(t *testing.T) {
		a, tt, pl, track := newTestApp(t)
		a.darkMode = false
		a.themePref = "light"
		tt.Frame()
		if err := tt.Click("添加到歌单"); err != nil {
			t.Fatalf("open add-to-playlist modal: %v", err)
		}
		if !a.addToPlModalOpen || !tt.HasText("0 首") {
			t.Fatalf("expected add-to-playlist modal open, open=%v texts=%q", a.addToPlModalOpen, tt.Texts())
		}

		// 像素级校验：浅色模式下弹窗卡片底色应保持纯白（未被半透明遮罩覆盖变灰），而弹窗外区域应被遮罩压暗
		if r, ok := tt.Find("0 首"); ok {
			img := tt.Image()
			// r 是歌单行右侧的“0 首”，其上方 40px 处位于弹窗卡片白色背景内（与标题“添加到歌单”同行偏右空白处）
			cardPx := img.RGBAAt(int(r.X-24), int(r.Y-48))
			scrimPx := img.RGBAAt(20, 20)
			if cardPx.R < 245 || cardPx.G < 245 || cardPx.B < 245 {
				t.Fatalf("expected bright white modal card above scrim at (%d,%d), got RGBA=%+v (row rect=%+v)", int(r.X-24), int(r.Y-48), cardPx, r)
			}
			if scrimPx.R > 210 || scrimPx.G > 210 || scrimPx.B > 210 {
				t.Fatalf("expected dimmed scrim outside modal card, got RGBA=%+v", scrimPx)
			}
		} else {
			t.Fatalf("expected to locate modal playlist row rect")
		}

		// 点击弹窗内歌单项（“0 首”仅存在于弹窗行内，与左侧栏的“听力”不重名）
		if err := tt.Click("0 首"); err != nil {
			t.Fatalf("click playlist row in add-to-playlist modal failed: %v", err)
		}
		if a.addToPlModalOpen {
			t.Fatalf("expected add-to-playlist modal to close after adding track")
		}
		gotPl := findPlaylist(a.store.Playlists(), pl.ID)
		if gotPl == nil || len(gotPl.Tracks) != 1 || gotPl.Tracks[0].Key() != track.Key() {
			t.Fatalf("expected track added to playlist %q, got %+v", pl.Name, gotPl)
		}

		// 重新打开后：点弹窗空白标题区不关闭，点弹窗外遮罩应关闭
		if err := tt.Click("添加到歌单"); err != nil {
			t.Fatalf("re-open add-to-playlist modal: %v", err)
		}
		if r, ok := tt.Find("1 首"); ok {
			tt.ClickAt(r.X-24, r.Y-48) // 弹窗卡片内空白区
		} else {
			t.Fatalf("expected updated playlist count '1 首' in reopened modal")
		}
		if !a.addToPlModalOpen {
			t.Fatalf("clicking inside modal card should not trigger scrim close")
		}
		tt.ClickAt(20, 20)
		if a.addToPlModalOpen {
			t.Fatalf("clicking outside modal card on scrim should close add-to-playlist modal")
		}
	})

	t.Run("LoginModal", func(t *testing.T) {
		a, tt, _, _ := newTestApp(t)
		a.loginModalOpen = true
		a.loginTab = 0
		tt.Frame()
		if err := tt.Click("粘贴 Cookie"); err != nil {
			t.Fatalf("click '粘贴 Cookie' in desktop login modal failed: %v", err)
		}
		if !a.loginModalOpen || a.loginTab != 1 || !tt.HasText("验证并登录") {
			t.Fatalf("expected desktop login modal switched to cookie tab, open=%v tab=%d", a.loginModalOpen, a.loginTab)
		}
		tt.ClickAt(20, 20)
		if a.loginModalOpen {
			t.Fatalf("clicking outside login modal on scrim should close login modal")
		}
	})

	t.Run("LyricSearchModal", func(t *testing.T) {
		a, tt, _, _ := newTestApp(t)
		a.lyricModalOpen = true
		a.dataMu.Lock()
		a.lyricCandidates = []lyrics.Candidate{
			{
				Title:    "Slow English Podcast",
				Artist:   "Talk Nora",
				Source:   "LRCLIB",
				Duration: 300,
				Synced:   "[00:01.00]Hello world",
			},
		}
		a.dataMu.Unlock()
		tt.Frame()
		if err := tt.Click("Slow English Podcast"); err != nil {
			t.Fatalf("click candidate row in desktop lyric modal failed: %v", err)
		}
		if a.lyricModalOpen {
			t.Fatalf("expected lyric modal to close after applying candidate")
		}
		a.lyricModalOpen = true
		tt.Frame()
		tt.ClickAt(20, 20)
		if a.lyricModalOpen {
			t.Fatalf("clicking outside lyric modal on scrim should close lyric modal")
		}
	})
}
