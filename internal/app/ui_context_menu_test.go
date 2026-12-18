package app

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

func TestDesktopContextMenusAcrossSurfaces(t *testing.T) {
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

	var openedURLs []string
	a.openExternalFn = func(raw string) error {
		openedURLs = append(openedURLs, raw)
		return nil
	}

	favTrack := bilibili.Track{
		BVID:       "BV1FAV0001",
		CID:        1003,
		Title:      "【144首华语金曲】华语乐坛神仙打架",
		PartTitle:  "爱错 - 王力宏",
		Artist:     "无损音乐合集",
		Duration:   239,
		Page:       3,
		TotalPages: 145,
	}
	otherTrack := bilibili.Track{
		BVID:       "BV1FAV0002",
		CID:        2001,
		Title:      "断桥残雪 - 许嵩",
		Artist:     "无损音乐合集",
		Duration:   228,
		Page:       1,
		TotalPages: 145,
	}
	_, _ = a.store.AddFavorite(favTrack)
	_, _ = a.store.AddFavorite(otherTrack)
	pl, err := a.store.CreatePlaylist("英语", nil)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	bumpSig(a.libraryVer)

	a.darkMode.Set(false)
	a.themePref.Set("light")
	a.page.Set(PageFavorites)

	tt := ui.NewTester(a.View, 1220, 780)
	if shotDir := os.Getenv("MYBILI_AUDIT_SHOT_DIR"); shotDir != "" {
		_ = os.MkdirAll(shotDir, 0o755)
		tt.SetSystemMenus(false)
		tt.Frame()
		if err := tt.RightClick("爱错 - 王力宏"); err == nil {
			for range 6 {
				tt.Advance(25 * time.Millisecond)
				tt.Frame()
			}
			saveTestPNG(t, tt, filepath.Join(shotDir, "04a-desktop-favorites-context-menu-light.png"))
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
		}
		a.darkMode.Set(true)
		for range 6 {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
		if err := tt.RightClick("爱错 - 王力宏"); err == nil {
			for range 6 {
				tt.Advance(25 * time.Millisecond)
				tt.Frame()
			}
			saveTestPNG(t, tt, filepath.Join(shotDir, "04b-desktop-favorites-context-menu-dark.png"))
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
		}
		a.darkMode.Set(false)
		for range 6 {
			tt.Advance(25 * time.Millisecond)
			tt.Frame()
		}
	}
	tt.SetSystemMenus(true) // 模拟桌面端原生系统右键菜单并断言完整菜单项与子菜单交互
	tt.Frame()

	// 1. 「我喜欢的音乐」行右键菜单：检查核心操作、加入子菜单歌单、浏览器打开与取消喜欢
	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick favorite row: %v", err)
	}
	tt.Frame()
	menuItems := tt.Menu()
	for _, want := range []string{"立即播放", "下一首播放", "看原视频 / MV", "取消喜欢", "添加到歌单", "离线下载", "查看全部 145P 分集", "复制 B 站链接", "在浏览器中打开"} {
		if !slices.Contains(menuItems, want) {
			t.Fatalf("favorites context menu missing %q; got=%v", want, menuItems)
		}
	}
	if err := tt.ChooseMenuItem("添加到歌单", "英语"); err != nil {
		t.Fatalf("ChooseMenuItem 添加到歌单 -> 英语: %v", err)
	}
	tt.Frame()
	gotPl, ok := a.playlistByID(pl.ID)
	if !ok || len(gotPl.Tracks) != 1 || gotPl.Tracks[0].Key() != favTrack.Key() {
		t.Fatalf("expected favTrack added to 英语 playlist via submenu, got %+v", gotPl.Tracks)
	}

	// 右键在浏览器中打开（应携带 ?p=3 定位分 P）
	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick for open browser: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("在浏览器中打开"); err != nil {
		t.Fatalf("ChooseMenuItem 在浏览器中打开: %v", err)
	}
	if len(openedURLs) != 1 || openedURLs[0] != "https://www.bilibili.com/video/BV1FAV0001?p=3" {
		t.Fatalf("expected bilibili URL with ?p=3 opened, got %v", openedURLs)
	}

	// 右键取消喜欢，行应立即从「我喜欢的音乐」移除
	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick for unfavorite: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("取消喜欢"); err != nil {
		t.Fatalf("ChooseMenuItem 取消喜欢: %v", err)
	}
	tt.Frame()
	if a.store.IsFavoriteTrack(favTrack) {
		t.Fatalf("expected favTrack removed from favorites")
	}
	if tt.HasText("爱错 - 王力宏") {
		t.Fatalf("expected unfavorited row removed from Favorites page")
	}

	// 2. 侧边栏本地歌单右键菜单：打开歌单 -> 歌单行右键「从当前歌单移除」 -> 侧边栏右键「重命名歌单…」
	if err := tt.RightClick("英语"); err != nil {
		t.Fatalf("RightClick sidebar playlist: %v", err)
	}
	tt.Frame()
	sbMenu := tt.Menu()
	for _, want := range []string{"播放歌单", "打开歌单", "重命名歌单…", "删除歌单"} {
		if !slices.Contains(sbMenu, want) {
			t.Fatalf("sidebar playlist context menu missing %q; got=%v", want, sbMenu)
		}
	}
	if err := tt.ChooseMenuItem("打开歌单"); err != nil {
		t.Fatalf("ChooseMenuItem 打开歌单: %v", err)
	}
	tt.Frame()
	if a.page.Peek() != PagePlaylist || !tt.HasText("爱错 - 王力宏") {
		t.Fatalf("expected navigated to 英语 playlist with favTrack")
	}

	// 本地歌单中的曲目行右键应提供「从当前歌单移除」并生效
	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick local playlist track: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Menu(), "从当前歌单移除") {
		t.Fatalf("expected 从当前歌单移除 in local playlist row context menu, got=%v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("从当前歌单移除"); err != nil {
		t.Fatalf("ChooseMenuItem 从当前歌单移除: %v", err)
	}
	tt.Frame()
	if latestPl, ok := a.playlistByID(pl.ID); !ok || len(latestPl.Tracks) != 0 {
		t.Fatalf("expected track removed from local playlist, got %+v", latestPl.Tracks)
	}

	// 侧边栏歌单右键「重命名歌单…」应弹出重命名弹窗
	if err := tt.RightClick("英语"); err != nil {
		t.Fatalf("RightClick sidebar playlist for rename: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("重命名歌单…"); err != nil {
		t.Fatalf("ChooseMenuItem 重命名歌单…: %v", err)
	}
	tt.Frame()
	if !a.renamePlModalOpen.Peek() {
		t.Fatalf("expected rename playlist modal opened via context menu")
	}
	a.closeRenamePlaylist()
	tt.Frame()

	// 3. 搜索页多 P 歌单卡片右键菜单
	a.page.Set(PageSearch)
	a.searchMode.Set(SearchModePlaylists)
	a.dataMu.Lock()
	a.searchPlaylists = []bilibili.PlaylistItem{
		{BVID: "BV1PLMENU1", Title: "王力宏经典97首多P歌单", Artist: "歌单君", PageCount: 97, Favorites: 10707},
	}
	a.searchPlaylistLoaded = true
	a.dataMu.Unlock()
	bumpSig(a.searchVer)
	tt.Frame()

	if err := tt.RightClick("王力宏经典97首多P歌单"); err != nil {
		t.Fatalf("RightClick playlist card: %v", err)
	}
	tt.Frame()
	plCardMenu := tt.Menu()
	for _, want := range []string{"查看全部曲目 (97P)", "连播整张歌单", "复制 B 站链接", "在浏览器中打开"} {
		if !slices.Contains(plCardMenu, want) {
			t.Fatalf("playlist card context menu missing %q; got=%v", want, plCardMenu)
		}
	}
	tt.CloseMenu()
	tt.Frame()

	// 4. 待播队列抽屉右键菜单：验证「从队列移除」
	a.player.SetCallbacks(nil, nil)
	a.player.PlayQueue([]bilibili.Track{favTrack, otherTrack}, 0)
	bumpSig(a.playerVer)
	a.queueDrawerOpen.Set(true)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if err := tt.RightClick("断桥残雪 - 许嵩"); err != nil {
		t.Fatalf("RightClick queue item: %v", err)
	}
	tt.Frame()
	if !slices.Contains(tt.Menu(), "从队列移除") {
		t.Fatalf("expected 从队列移除 in queue context menu, got=%v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("从队列移除"); err != nil {
		t.Fatalf("ChooseMenuItem 从队列移除: %v", err)
	}
	tt.Frame()
	if gotLen := len(a.player.Snapshot().Queue); gotLen != 1 {
		t.Fatalf("expected queue length 1 after context menu removal, got %d", gotLen)
	}
	a.queueDrawerOpen.Set(false)
	tt.Frame()

	// 5. 侧边栏右键「删除歌单」
	if err := tt.RightClick("英语"); err != nil {
		t.Fatalf("RightClick sidebar playlist for delete: %v", err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("删除歌单"); err != nil {
		t.Fatalf("ChooseMenuItem 删除歌单: %v", err)
	}
	tt.Frame()
	if _, ok := a.playlistByID(pl.ID); ok {
		t.Fatalf("expected playlist deleted via sidebar context menu")
	}

	assertCleanReactivity(t, tt)
}
