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

	// 设备 A（本地）：喜欢 A、取消喜欢 C；有歌单 P1（较旧）和 P2（新）；删除了 P3；歌词偏移 A=+1.0s；历史 C(t+3) > A(t+1)
	local := SyncPayload{
		UpdatedAt:       t0.Add(20 * time.Minute),
		Favorites:       []bilibili.Track{trackA},
		FavoriteUpdated: map[string]time.Time{trackA.Key(): t0.Add(5 * time.Minute)},
		FavoriteRemoved: map[string]time.Time{trackC.Key(): t0.Add(15 * time.Minute)},
		Playlists: []Playlist{
			{ID: "p1", Name: "老歌单", CreatedAt: t0, UpdatedAt: t0.Add(2 * time.Minute), Tracks: []bilibili.Track{trackA}},
			{ID: "p2", Name: "Mac 新增歌单", CreatedAt: t0.Add(10 * time.Minute), UpdatedAt: t0.Add(10 * time.Minute), Tracks: []bilibili.Track{trackA}},
		},
		DeletedPlaylists:   map[string]time.Time{"p3": t0.Add(18 * time.Minute)},
		History:            []bilibili.Track{trackC, trackA},
		HistoryUpdated:     map[string]time.Time{trackA.Key(): t0.Add(1 * time.Minute), trackC.Key(): t0.Add(3 * time.Minute)},
		LyricOffsets:       map[string]float64{trackA.Key(): 1.0},
		LyricOffsetUpdated: map[string]time.Time{trackA.Key(): t0.Add(20 * time.Minute)},
		NetEaseBindings: map[string]NetEaseBinding{
			trackA.Key(): {SongID: "186016", Title: "晴天", Artist: "周杰伦"},
			trackC.Key(): {SongID: "999", Title: "稻香", Artist: "周杰伦"},
		},
		NetEaseBindingUpdated: map[string]time.Time{trackA.Key(): t0.Add(5 * time.Minute), trackC.Key(): t0.Add(5 * time.Minute)},
	}

	// 设备 B（云端）：喜欢 B 和 C（C 早于本地取消墓碑）；更新了 P1；旧 P3；歌词偏移 A=-0.5s（较旧）；历史 B(t+2)；更新 A 的网易云绑定
	remote := SyncPayload{
		UpdatedAt:       t0.Add(12 * time.Minute),
		Favorites:       []bilibili.Track{trackB, trackC},
		FavoriteUpdated: map[string]time.Time{trackB.Key(): t0.Add(12 * time.Minute), trackC.Key(): t0.Add(10 * time.Minute)},
		Playlists: []Playlist{
			{ID: "p1", Name: "更新后的歌单", CreatedAt: t0, UpdatedAt: t0.Add(12 * time.Minute), Tracks: []bilibili.Track{trackA, trackB}},
			{ID: "p3", Name: "已被删歌单", CreatedAt: t0.Add(1 * time.Minute), UpdatedAt: t0.Add(3 * time.Minute), Tracks: []bilibili.Track{trackC}},
		},
		History:               []bilibili.Track{trackB},
		HistoryUpdated:        map[string]time.Time{trackB.Key(): t0.Add(2 * time.Minute)},
		LyricOffsets:          map[string]float64{trackA.Key(): -0.5, trackB.Key(): 0.5},
		LyricOffsetUpdated:    map[string]time.Time{trackA.Key(): t0.Add(5 * time.Minute), trackB.Key(): t0.Add(12 * time.Minute)},
		NetEaseBindings:       map[string]NetEaseBinding{trackA.Key(): {SongID: "418603077", Title: "晴天 (Live)", Artist: "周杰伦"}},
		NetEaseBindingUpdated: map[string]time.Time{trackA.Key(): t0.Add(12 * time.Minute)},
	}

	merged := MergeSyncPayloads(local, remote)

	if len(merged.Favorites) != 2 || merged.Favorites[0].Key() != trackB.Key() || merged.Favorites[1].Key() != trackA.Key() {
		t.Fatalf("unexpected merged favorites: %+v", merged.Favorites)
	}
	if len(merged.Playlists) != 2 || merged.Playlists[0].ID != "p1" || merged.Playlists[0].Name != "更新后的歌单" || len(merged.Playlists[0].Tracks) != 2 || merged.Playlists[1].ID != "p2" {
		t.Fatalf("unexpected merged playlists: %+v", merged.Playlists)
	}
	if merged.LyricOffsets[trackA.Key()] != 1.0 || merged.LyricOffsets[trackB.Key()] != 0.5 {
		t.Fatalf("unexpected lyric offsets: %+v", merged.LyricOffsets)
	}
	if len(merged.History) != 3 || merged.History[0].Key() != trackC.Key() || merged.History[1].Key() != trackB.Key() || merged.History[2].Key() != trackA.Key() {
		t.Fatalf("expected chronological history [C, B, A], got %+v", merged.History)
	}
	if merged.NetEaseBindings[trackA.Key()].SongID != "418603077" || merged.NetEaseBindings[trackC.Key()].SongID != "999" {
		t.Fatalf("unexpected merged NetEase bindings: %+v", merged.NetEaseBindings)
	}
	if SyncPayloadsEqual(local, merged) {
		t.Fatalf("SyncPayloadsEqual must detect merged differences")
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
	if cfg := store.WebDAVConfig(); cfg.RemoteDir != "/MyBilibili" || !cfg.Configured() || !cfg.AutoSync {
		t.Fatalf("unexpected normalized WebDAV config: %+v", cfg)
	}
	// ApplySyncPayload 不得破坏本地登录态或 WebDAV 凭据
	tr := bilibili.Track{BVID: "BV1SYNC", CID: 9, Title: "Cloud Track"}
	if err := store.ApplySyncPayload(SyncPayload{UpdatedAt: time.Now().UTC(), Favorites: []bilibili.Track{tr}}); err != nil {
		t.Fatalf("ApplySyncPayload: %v", err)
	}
	if store.Session().SESSDATA != "secret-cookie" || store.WebDAVConfig().Password != "app-pass" || !store.IsFavorite(tr.Key()) {
		t.Fatalf("ApplySyncPayload broke local secrets or missed favorite")
	}
}

func TestMergeSamePlaylistConcurrentEditsNoOverwrite(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	trackA := bilibili.Track{BVID: "BV1AAA", CID: 1, Title: "Song A"}
	trackZ := bilibili.Track{BVID: "BV1ZZZ", CID: 9, Title: "Song Z"}
	trackX := bilibili.Track{BVID: "BV1XXX", CID: 2, Title: "Mac Added X"}
	trackY := bilibili.Track{BVID: "BV1YYY", CID: 3, Title: "Android Added Y"}

	// 设备 A（本地）离线往同一歌单 p1 新增 X（10:05）
	local := SyncPayload{
		UpdatedAt: t0.Add(5 * time.Minute),
		Playlists: []Playlist{{
			ID: "p1", Name: "通勤歌单", NameUpdatedAt: t0, CreatedAt: t0, UpdatedAt: t0.Add(5 * time.Minute),
			Tracks:     []bilibili.Track{trackA, trackZ, trackX},
			TrackAdded: map[string]time.Time{trackA.Key(): t0, trackZ.Key(): t0, trackX.Key(): t0.Add(5 * time.Minute)},
		}},
	}

	// 设备 B（云端）离线往同一歌单 p1 新增 Y（10:10）、改名（10:11）、删除 Z（10:12）
	remote := SyncPayload{
		UpdatedAt: t0.Add(12 * time.Minute),
		Playlists: []Playlist{{
			ID: "p1", Name: "通勤精选", NameUpdatedAt: t0.Add(11 * time.Minute), CreatedAt: t0, UpdatedAt: t0.Add(12 * time.Minute),
			Tracks:       []bilibili.Track{trackA, trackY},
			TrackAdded:   map[string]time.Time{trackA.Key(): t0, trackZ.Key(): t0, trackY.Key(): t0.Add(10 * time.Minute)},
			TrackRemoved: map[string]time.Time{trackZ.Key(): t0.Add(12 * time.Minute)},
		}},
	}

	// 无论哪端作为本地合并，X 与 Y 均保留、Z 被墓碑移除、较新名称胜出
	for _, merged := range []SyncPayload{MergeSyncPayloads(local, remote), MergeSyncPayloads(remote, local)} {
		if len(merged.Playlists) != 1 || merged.Playlists[0].Name != "通勤精选" {
			t.Fatalf("unexpected merged playlist metadata: %+v", merged.Playlists)
		}
		tracks := merged.Playlists[0].Tracks
		if len(tracks) != 3 || tracks[0].Key() != trackA.Key() || tracks[1].Key() != trackX.Key() || tracks[2].Key() != trackY.Key() {
			t.Fatalf("expected tracks [A, X, Y], got %+v", tracks)
		}
	}

	// 10:15 重新把 Z 加回歌单，合并后应恢复；同一份快照仅 UpdatedAt 不同时应判定等价
	merged := MergeSyncPayloads(local, remote)
	reAdded := SyncPayload{
		UpdatedAt: t0.Add(15 * time.Minute),
		Playlists: []Playlist{{
			ID: "p1", Name: "通勤精选", NameUpdatedAt: t0.Add(11 * time.Minute), CreatedAt: t0, UpdatedAt: t0.Add(15 * time.Minute),
			Tracks:     []bilibili.Track{trackA, trackX, trackY, trackZ},
			TrackAdded: map[string]time.Time{trackA.Key(): t0, trackX.Key(): t0.Add(5 * time.Minute), trackY.Key(): t0.Add(10 * time.Minute), trackZ.Key(): t0.Add(15 * time.Minute)},
		}},
	}
	merged2 := MergeSyncPayloads(merged, reAdded)
	if len(merged2.Playlists[0].Tracks) != 4 || merged2.Playlists[0].Tracks[3].Key() != trackZ.Key() {
		t.Fatalf("expected re-added track Z to revive, got %+v", merged2.Playlists[0].Tracks)
	}
	copyPayload := merged2
	copyPayload.UpdatedAt = t0.Add(99 * time.Minute)
	if !SyncPayloadsEqual(merged2, copyPayload) {
		t.Fatalf("expected identical payloads with different UpdatedAt to be equal")
	}
}
