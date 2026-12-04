package library

import (
	"path/filepath"
	"testing"

	"mybilibili/internal/bilibili"
)

func TestStorePersistenceRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	track := bilibili.Track{
		BVID:     "BV1Ek4y1r7Rg",
		CID:      1001,
		Title:    "夜曲",
		Artist:   "周杰伦",
		Duration: 230,
	}

	liked, err := store.ToggleFavorite(track)
	if err != nil || !liked {
		t.Fatalf("ToggleFavorite add failed: liked=%v err=%v", liked, err)
	}
	pl, err := store.CreatePlaylist("深夜听歌", []bilibili.Track{track})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if err := store.RecordHistory(track); err != nil {
		t.Fatalf("RecordHistory: %v", err)
	}
	if err := store.SetLyricOffset(track.Key(), -1.5); err != nil {
		t.Fatalf("SetLyricOffset: %v", err)
	}

	// 重新从磁盘读取验证持久化落盘结果（而非只测内存状态）。
	reloaded, err := Open(path)
	if err != nil {
		t.Fatalf("Re-open: %v", err)
	}
	if !reloaded.IsFavorite(track.Key()) {
		t.Fatalf("expected favorite persisted")
	}
	if len(reloaded.Playlists()) != 1 || reloaded.Playlists()[0].ID != pl.ID || len(reloaded.Playlists()[0].Tracks) != 1 {
		t.Fatalf("unexpected playlists after reload: %+v", reloaded.Playlists())
	}
	if len(reloaded.History()) != 1 || reloaded.History()[0].BVID != track.BVID {
		t.Fatalf("unexpected history after reload: %+v", reloaded.History())
	}
	if off := reloaded.LyricOffset(track.Key()); off != -1.5 {
		t.Fatalf("expected offset -1.5, got %v", off)
	}
}
