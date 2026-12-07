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
		a.page.Set(PageSearch)
		a.dataMu.Lock()
		a.searchResults = []bilibili.Track{track}
		a.dataMu.Unlock()
		bumpSig(a.searchVer)

		tt := ui.NewTester(a.View, 1220, 780)
		return a, tt, pl, track
	}

	t.Run("AddToPlaylistModal", func(t *testing.T) {
		a, tt, pl, track := newTestApp(t)
		a.darkMode.Set(false)
		a.themePref.Set("light")
		tt.Frame()
		if err := tt.Click("添加到歌单"); err != nil {
			t.Fatalf("open add-to-playlist modal: %v", err)
		}
		if !a.addToPlModalOpen.Peek() || !tt.HasText("0 首") {
			t.Fatalf("expected add-to-playlist modal open, open=%v texts=%q", a.addToPlModalOpen.Peek(), tt.Texts())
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
		if a.addToPlModalOpen.Peek() {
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
			tt.ClickAt(ui.Point{X: r.X - 24, Y: r.Y - 48}) // 弹窗卡片内空白区
		} else {
			t.Fatalf("expected updated playlist count '1 首' in reopened modal")
		}
		if !a.addToPlModalOpen.Peek() {
			t.Fatalf("clicking inside modal card should not trigger scrim close")
		}
		tt.ClickAt(ui.Point{X: 20, Y: 20})
		if a.addToPlModalOpen.Peek() {
			t.Fatalf("clicking outside modal card on scrim should close add-to-playlist modal")
		}
	})

	t.Run("LoginModal", func(t *testing.T) {
		a, tt, _, _ := newTestApp(t)
		a.loginModalOpen.Set(true)
		a.loginTab.Set(0)
		tt.Frame()
		if err := tt.Click("粘贴 Cookie"); err != nil {
			t.Fatalf("click '粘贴 Cookie' in desktop login modal failed: %v", err)
		}
		if !a.loginModalOpen.Peek() || a.loginTab.Peek() != 1 || !tt.HasText("验证并登录") {
			t.Fatalf("expected desktop login modal switched to cookie tab, open=%v tab=%d", a.loginModalOpen.Peek(), a.loginTab.Peek())
		}
		tt.ClickAt(ui.Point{X: 20, Y: 20})
		if a.loginModalOpen.Peek() {
			t.Fatalf("clicking outside login modal on scrim should close login modal")
		}
	})

	t.Run("LyricSearchModal", func(t *testing.T) {
		a, tt, _, _ := newTestApp(t)
		a.lyricModalOpen.Set(true)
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
		bumpSig(a.lyricsVer)
		tt.Frame()
		if err := tt.Click("Slow English Podcast"); err != nil {
			t.Fatalf("click candidate row in desktop lyric modal failed: %v", err)
		}
		if a.lyricModalOpen.Peek() {
			t.Fatalf("expected lyric modal to close after applying candidate")
		}
		a.lyricModalOpen.Set(true)
		tt.Frame()
		tt.ClickAt(ui.Point{X: 20, Y: 20})
		if a.lyricModalOpen.Peek() {
			t.Fatalf("clicking outside lyric modal on scrim should close lyric modal")
		}
	})
}

func newRenameTestApp(t *testing.T, w, h float32) (*App, *ui.Tester, library.Playlist) {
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
	a.darkMode.Set(false)
	a.themePref.Set("light")
	return a, ui.NewTester(a.View, w, h), pl
}

func storedPlaylistName(t *testing.T, a *App, id string) string {
	t.Helper()
	pl := findPlaylist(a.store.Playlists(), id)
	if pl == nil {
		t.Fatalf("playlist %s missing from store", id)
	}
	return pl.Name
}

// clearAndType 清空已全选的重命名输入框后输入新名称（模拟真实键盘输入）。
func clearAndType(t *testing.T, a *App, tt *ui.Tester, text string) {
	t.Helper()
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if a.renamePlInput.Peek() != "" {
		t.Fatalf("expected prefilled name fully selected and cleared by Backspace, got %q", a.renamePlInput.Peek())
	}
	if text != "" {
		tt.Type(text)
		tt.Frame()
	}
}

func TestDesktopRenamePlaylistFromSidebar(t *testing.T) {
	a, tt, pl := newRenameTestApp(t, 1220, 780)
	a.page.Set(PageSearch)
	tt.Frame()

	editLabel := "重命名歌单：" + pl.Name
	r, ok := tt.Find(editLabel)
	if !ok {
		t.Fatalf("expected sidebar rename button for playlist, texts=%q", tt.Texts())
	}
	// 悬停歌单行后点击重命名按钮：只打开弹窗，不触发整行跳转到歌单页
	tt.MoveTo(ui.Point{X: r.X - 60, Y: r.Y + r.H/2})
	tt.Frame()
	if err := tt.Click(editLabel); err != nil {
		t.Fatalf("click sidebar rename button: %v", err)
	}
	if !a.renamePlModalOpen.Peek() || a.renamePlID.Peek() != pl.ID || a.renamePlInput.Peek() != "听力" {
		t.Fatalf("expected rename modal open with prefilled name, open=%v id=%q input=%q", a.renamePlModalOpen.Peek(), a.renamePlID.Peek(), a.renamePlInput.Peek())
	}
	if a.page.Peek() != PageSearch {
		t.Fatalf("clicking rename button must not trigger sidebar row navigation, page=%q", a.page.Peek())
	}

	// 像素级校验：浅色模式下弹窗卡片保持纯白（未被遮罩压灰），弹窗外区域被遮罩压暗
	title, ok := tt.Find("重命名歌单")
	if !ok {
		t.Fatalf("expected rename modal title, texts=%q", tt.Texts())
	}
	img := tt.Image()
	cx, cy := int(title.X+title.W+40), int(title.Y+title.H/2)
	cardPx := img.RGBAAt(cx, cy)
	if cardPx.R < 245 || cardPx.G < 245 || cardPx.B < 245 {
		t.Fatalf("expected bright white rename card above scrim at (%d,%d), got RGBA=%+v", cx, cy, cardPx)
	}
	if scrimPx := img.RGBAAt(20, 20); scrimPx.R > 210 || scrimPx.G > 210 || scrimPx.B > 210 {
		t.Fatalf("expected dimmed scrim outside rename card, got RGBA=%+v", scrimPx)
	}
	// 空名称：提示错误并保留弹窗，歌单名不变
	clearAndType(t, a, tt, "")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click save with empty name: %v", err)
	}
	if !a.renamePlModalOpen.Peek() || !tt.HasText("歌单名称不能为空") {
		t.Fatalf("expected empty-name error toast with modal kept open, open=%v texts=%q", a.renamePlModalOpen.Peek(), tt.Texts())
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "听力" {
		t.Fatalf("empty name must not change playlist, got %q", got)
	}

	// 输入新名称并回车保存：弹窗关闭，store 与侧边栏同步更新
	tt.Type("英语听力")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("expected rename modal closed after Enter submit")
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "英语听力" {
		t.Fatalf("expected store name '英语听力', got %q", got)
	}
	if _, ok := tt.Find("英语听力"); !ok || !tt.HasText("已重命名歌单") {
		t.Fatalf("expected sidebar to show renamed playlist and success toast, texts=%q", tt.Texts())
	}
	if _, ok := tt.Find("重命名歌单：英语听力"); !ok {
		t.Fatalf("expected sidebar rename button label to follow new name")
	}

	// 点击歌单名主体仍正常进入歌单页
	if err := tt.Click("英语听力"); err != nil {
		t.Fatalf("click sidebar playlist row: %v", err)
	}
	if a.page.Peek() != PagePlaylist || a.selectedPlaylist.Peek() != pl.ID || a.renamePlModalOpen.Peek() {
		t.Fatalf("expected row click to open playlist page only, page=%q sel=%q modal=%v", a.page.Peek(), a.selectedPlaylist.Peek(), a.renamePlModalOpen.Peek())
	}

	// 输入框聚焦时按 Esc 关闭弹窗
	if err := tt.Click("重命名歌单：英语听力"); err != nil {
		t.Fatalf("re-open rename modal: %v", err)
	}
	if !a.renamePlModalOpen.Peek() {
		t.Fatalf("expected rename modal re-opened")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("expected Esc to close rename modal while its input has focus")
	}

	// 点击卡片内空白处不会关闭弹窗；焦点离开输入框后按 Esc 仍可关闭
	if err := tt.Click("重命名歌单：英语听力"); err != nil {
		t.Fatalf("re-open rename modal: %v", err)
	}
	tt.ClickAt(ui.Point{X: float32(cx), Y: float32(cy)})
	if !a.renamePlModalOpen.Peek() {
		t.Fatalf("clicking inside rename card should not close it")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("expected Esc to close rename modal after focus left its input")
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "英语听力" {
		t.Fatalf("Esc must not change playlist name, got %q", got)
	}
	assertCleanReactivity(t, tt)
}

func TestDesktopRenamePlaylistFromDetailPage(t *testing.T) {
	a, tt, pl := newRenameTestApp(t, 1220, 780)
	a.page.Set(PagePlaylist)
	a.selectedPlaylist.Set(pl.ID)
	tt.Frame()

	open := func() {
		t.Helper()
		if err := tt.Click("重命名"); err != nil {
			t.Fatalf("click detail page rename button: %v", err)
		}
		if !a.renamePlModalOpen.Peek() || a.renamePlID.Peek() != pl.ID {
			t.Fatalf("expected rename modal opened from detail page, open=%v id=%q", a.renamePlModalOpen.Peek(), a.renamePlID.Peek())
		}
	}

	// 点击遮罩关闭
	open()
	tt.ClickAt(ui.Point{X: 20, Y: 20})
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("clicking scrim should close rename modal")
	}
	// 点击取消关闭
	open()
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("click cancel: %v", err)
	}
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("cancel should close rename modal")
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "听力" {
		t.Fatalf("closing without saving must keep name, got %q", got)
	}

	// 完成改名，详情页标题同步更新
	open()
	clearAndType(t, a, tt, "  通勤歌单 ")
	if err := tt.Click("保存"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("expected rename modal closed after save")
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "通勤歌单" {
		t.Fatalf("expected trimmed store name '通勤歌单', got %q", got)
	}
	if a.page.Peek() != PagePlaylist || !tt.HasText("本地自建歌单 · 共 0 首") {
		t.Fatalf("expected to stay on playlist detail page, page=%q", a.page.Peek())
	}
	n := 0
	for _, s := range tt.Texts() {
		if s == "通勤歌单" {
			n++
		}
	}
	if n < 2 {
		t.Fatalf("expected new name in both sidebar and detail title, got %d occurrences, texts=%q", n, tt.Texts())
	}
}

func TestMobileRenamePlaylistSheet(t *testing.T) {
	a, tt, pl := newRenameTestApp(t, 390, 844)
	a.page.Set(PagePlaylist)
	a.selectedPlaylist.Set(pl.ID)
	tt.Frame()

	if err := tt.Click("重命名歌单"); err != nil {
		t.Fatalf("click mobile rename button: %v, texts=%q", err, tt.Texts())
	}
	if !a.renamePlModalOpen.Peek() || !tt.HasText("保存名称") || a.renamePlInput.Peek() != "听力" {
		t.Fatalf("expected mobile rename sheet open with prefilled name, open=%v input=%q texts=%q", a.renamePlModalOpen.Peek(), a.renamePlInput.Peek(), tt.Texts())
	}
	// 点击抽屉外遮罩关闭
	tt.ClickAt(ui.Point{X: 195, Y: 60})
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("clicking backdrop should close mobile rename sheet")
	}

	if err := tt.Click("重命名歌单"); err != nil {
		t.Fatalf("re-open mobile rename sheet: %v", err)
	}
	// 空名称保留抽屉
	clearAndType(t, a, tt, "")
	if err := tt.Click("保存名称"); err != nil {
		t.Fatalf("click save with empty name: %v", err)
	}
	if !a.renamePlModalOpen.Peek() || !tt.HasText("歌单名称不能为空") {
		t.Fatalf("expected empty-name error with sheet kept open, open=%v", a.renamePlModalOpen.Peek())
	}
	tt.Type("睡前")
	tt.Frame()
	if err := tt.Click("保存名称"); err != nil {
		t.Fatalf("click save: %v", err)
	}
	if a.renamePlModalOpen.Peek() {
		t.Fatalf("expected mobile rename sheet closed after save")
	}
	if got := storedPlaylistName(t, a, pl.ID); got != "睡前" {
		t.Fatalf("expected store name '睡前', got %q", got)
	}
	if !tt.HasText("睡前 (0)") || !tt.HasText("已重命名歌单") {
		t.Fatalf("expected playlist chip and success toast to reflect new name, texts=%q", tt.Texts())
	}
	assertCleanReactivity(t, tt)
}

func assertCleanReactivity(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if got := tt.Untracked(); len(got) > 0 {
		t.Errorf("unexpected untracked signal reads:\n%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Errorf("unexpected static effects:\n%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Errorf("unexpected owned writes:\n%v", got)
	}
}
