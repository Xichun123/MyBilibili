package library

import (
	"path/filepath"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestMergeSyncPayloadsMultiDevice(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trackA := bilibili.Track{BVID: "BV1AAA", CID: 1, Title: "Song A"}
	trackB := bilibili.Track{BVID: "BV1BBB", CID: 2, Title: "Song B"}
	trackC := bilibili.Track{BVID: "BV1CCC", CID: 3, Title: "Song C"}

	// 设备 A（本地）：喜欢 A、取消喜欢 C；有歌单 P1（较旧）和 P2（新）；删除了 P3；歌词偏移 A=+1.0s
	local := SyncPayload{
		UpdatedAt: t0.Add(20 * time.Minute),
		Favorites: []bilibili.Track{trackA},
		FavoriteUpdated: map[string]time.Time{
			trackA.Key(): t0.Add(5 * time.Minute),
		},
		FavoriteRemoved: map[string]time.Time{
			trackC.Key(): t0.Add(15 * time.Minute),
		},
		Playlists: []Playlist{
			{ID: "p1", Name: "老歌单", CreatedAt: t0, UpdatedAt: t0.Add(2 * time.Minute), Tracks: []bilibili.Track{trackA}},
			{ID: "p2", Name: "Mac 新增歌单", CreatedAt: t0.Add(10 * time.Minute), UpdatedAt: t0.Add(10 * time.Minute), Tracks: []bilibili.Track{trackA}},
		},
		DeletedPlaylists: map[string]time.Time{
			"p3": t0.Add(18 * time.Minute),
		},
		History: []bilibili.Track{trackA},
		LyricOffsets: map[string]float64{
			trackA.Key(): 1.0,
		},
		LyricOffsetUpdated: map[string]time.Time{
			trackA.Key(): t0.Add(20 * time.Minute),
		},
	}

	// 设备 B（云端）：喜欢 B 和 C（C 在 10 分钟时喜欢，早于本地 15 分钟的取消）；更新了 P1；还保留着旧 P3；歌词偏移 A=-0.5s（较旧）
	remote := SyncPayload{
		UpdatedAt: t0.Add(12 * time.Minute),
		Favorites: []bilibili.Track{trackB, trackC},
		FavoriteUpdated: map[string]time.Time{
			trackB.Key(): t0.Add(12 * time.Minute),
			trackC.Key(): t0.Add(10 * time.Minute),
		},
		Playlists: []Playlist{
			{ID: "p1", Name: "更新后的歌单", CreatedAt: t0, UpdatedAt: t0.Add(12 * time.Minute), Tracks: []bilibili.Track{trackA, trackB}},
			{ID: "p3", Name: "已被删歌单", CreatedAt: t0.Add(1 * time.Minute), UpdatedAt: t0.Add(3 * time.Minute), Tracks: []bilibili.Track{trackC}},
		},
		History: []bilibili.Track{trackB, trackA},
		LyricOffsets: map[string]float64{
			trackA.Key(): -0.5,
			trackB.Key(): 0.5,
		},
		LyricOffsetUpdated: map[string]time.Time{
			trackA.Key(): t0.Add(5 * time.Minute),
			trackB.Key(): t0.Add(12 * time.Minute),
		},
	}

	merged := MergeSyncPayloads(local, remote)

	// 1. 喜欢列表应保留 B 和 A（B 更新所以排在前面），且 C 因 15 分钟时的取消墓碑被移除
	if len(merged.Favorites) != 2 {
		t.Fatalf("expected 2 merged favorites, got %d: %+v", len(merged.Favorites), merged.Favorites)
	}
	if merged.Favorites[0].Key() != trackB.Key() || merged.Favorites[1].Key() != trackA.Key() {
		t.Fatalf("unexpected favorites order: %+v", merged.Favorites)
	}

	// 2. 歌单应保留更新后的 P1 和新增的 P2，删除 P3
	if len(merged.Playlists) != 2 {
		t.Fatalf("expected 2 merged playlists, got %d: %+v", len(merged.Playlists), merged.Playlists)
	}
	if merged.Playlists[0].ID != "p1" || merged.Playlists[0].Name != "更新后的歌单" || len(merged.Playlists[0].Tracks) != 2 {
		t.Fatalf("expected remote newer p1 to win, got %+v", merged.Playlists[0])
	}
	if merged.Playlists[1].ID != "p2" {
		t.Fatalf("expected p2 to survive, got %+v", merged.Playlists[1])
	}

	// 3. 歌词偏移 A 应保留较新的 +1.0s，B 应保留 +0.5s
	if merged.LyricOffsets[trackA.Key()] != 1.0 || merged.LyricOffsets[trackB.Key()] != 0.5 {
		t.Fatalf("unexpected lyric offsets: %+v", merged.LyricOffsets)
	}

	// 4. 最近播放应去重合并包含 A 与 B
	if len(merged.History) != 2 {
		t.Fatalf("expected 2 merged history items, got %d", len(merged.History))
	}
}

func TestStoreSyncExcludesSecretsAndPersistsWebDAVConfig(t *testing.T) {
	store, err := Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if err := store.SaveSession(bilibili.Session{SESSDATA: "secret-cookie", BiliJCT: "csrf"}); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}
	if err := store.SaveWebDAVConfig(WebDAVConfig{
		Enabled:   true,
		Endpoint:  "https://dav.jianguoyun.com/dav/",
		Username:  "user@example.com",
		Password:  "app-pass",
		RemoteDir: "MyBilibili",
		AutoSync:  true,
	}); err != nil {
		t.Fatalf("SaveWebDAVConfig: %v", err)
	}
	cfg := store.WebDAVConfig()
	if cfg.RemoteDir != "/MyBilibili" || !cfg.Configured() || !cfg.AutoSync {
		t.Fatalf("unexpected normalized WebDAV config: %+v", cfg)
	}
	// ApplySyncPayload 不得破坏本地登录态或 WebDAV 凭据
	tr := bilibili.Track{BVID: "BV1SYNC", CID: 9, Title: "Cloud Track"}
	if err := store.ApplySyncPayload(SyncPayload{
		UpdatedAt: time.Now().UTC(),
		Favorites: []bilibili.Track{tr},
	}); err != nil {
		t.Fatalf("ApplySyncPayload: %v", err)
	}
	if store.Session().SESSDATA != "secret-cookie" {
		t.Fatalf("ApplySyncPayload unexpectedly modified local Bilibili session")
	}
	if store.WebDAVConfig().Password != "app-pass" {
		t.Fatalf("ApplySyncPayload unexpectedly modified local WebDAV credentials")
	}
	if !store.IsFavorite(tr.Key()) {
		t.Fatalf("expected cloud favorite to be applied")
	}
}
