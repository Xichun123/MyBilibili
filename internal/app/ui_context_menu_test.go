package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
)

func TestDesktopContextMenuCoreActions(t *testing.T) {
	a := newTestApp(t)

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
		BVID:     "BV1FAV0002",
		CID:      2001,
		Title:    "断桥残雪 - 许嵩",
		Artist:   "无损音乐合集",
		Duration: 228,
		Page:     1,
	}
	_, _ = a.store.AddFavorite(favTrack)
	_, _ = a.store.AddFavorite(otherTrack)
	pl, err := a.store.CreatePlaylist("英语", nil)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	bumpSig(a.libraryVer)
	a.page.Set(PageFavorites)

	tt := ui.NewTester(a.View, 1220, 780)
	tt.SetSystemMenus(true)
	tt.Frame()

	// 1. 「我喜欢的音乐」行右键菜单：核心条目、加入子菜单歌单、分 P 浏览器链接与取消喜欢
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
	if gotPl, ok := a.playlistByID(pl.ID); !ok || len(gotPl.Tracks) != 1 || gotPl.Tracks[0].Key() != favTrack.Key() {
		t.Fatalf("expected favTrack added to 英语 playlist via submenu, got %+v", gotPl.Tracks)
	}

	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick for open browser: %v", err)
	}
	if err := tt.ChooseMenuItem("在浏览器中打开"); err != nil {
		t.Fatalf("ChooseMenuItem 在浏览器中打开: %v", err)
	}
	if len(openedURLs) != 1 || openedURLs[0] != "https://www.bilibili.com/video/BV1FAV0001?p=3" {
		t.Fatalf("expected bilibili URL with ?p=3 opened, got %v", openedURLs)
	}

	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick for unfavorite: %v", err)
	}
	if err := tt.ChooseMenuItem("取消喜欢"); err != nil {
		t.Fatalf("ChooseMenuItem 取消喜欢: %v", err)
	}
	tt.Frame()
	if a.store.IsFavoriteTrack(favTrack) || tt.HasText("爱错 - 王力宏") {
		t.Fatalf("expected favTrack removed from favorites")
	}

	// 2. 侧边栏本地歌单右键打开 -> 曲目行右键「从当前歌单移除」 -> 侧边栏右键「删除歌单」
	if err := tt.RightClick("英语"); err != nil {
		t.Fatalf("RightClick sidebar playlist: %v", err)
	}
	for _, want := range []string{"播放歌单", "打开歌单", "重命名歌单…", "删除歌单"} {
		if !slices.Contains(tt.Menu(), want) {
			t.Fatalf("sidebar playlist context menu missing %q; got=%v", want, tt.Menu())
		}
	}
	if err := tt.ChooseMenuItem("打开歌单"); err != nil {
		t.Fatalf("ChooseMenuItem 打开歌单: %v", err)
	}
	tt.Frame()
	if err := tt.RightClick("爱错 - 王力宏"); err != nil {
		t.Fatalf("RightClick local playlist track: %v", err)
	}
	if err := tt.ChooseMenuItem("从当前歌单移除"); err != nil {
		t.Fatalf("ChooseMenuItem 从当前歌单移除: %v", err)
	}
	if latestPl, ok := a.playlistByID(pl.ID); !ok || len(latestPl.Tracks) != 0 {
		t.Fatalf("expected track removed from local playlist, got %+v", latestPl.Tracks)
	}

	if err := tt.RightClick("英语"); err != nil {
		t.Fatalf("RightClick sidebar playlist for delete: %v", err)
	}
	if err := tt.ChooseMenuItem("删除歌单"); err != nil {
		t.Fatalf("ChooseMenuItem 删除歌单: %v", err)
	}
	if _, ok := a.playlistByID(pl.ID); ok {
		t.Fatalf("expected playlist deleted via sidebar context menu")
	}

	// 3. 待播队列抽屉右键「从队列移除」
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
	if err := tt.ChooseMenuItem("从队列移除"); err != nil {
		t.Fatalf("ChooseMenuItem 从队列移除: %v", err)
	}
	if gotLen := len(a.player.Snapshot().Queue); gotLen != 1 {
		t.Fatalf("expected queue length 1 after removal, got %d", gotLen)
	}

	assertCleanReactivity(t, tt)
}
