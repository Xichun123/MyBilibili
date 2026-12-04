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
	if err := store.RecordSearchHistory("夜曲"); err != nil {
		t.Fatalf("RecordSearchHistory 1: %v", err)
	}
	if err := store.RecordSearchHistory("米津玄师"); err != nil {
		t.Fatalf("RecordSearchHistory 2: %v", err)
	}
	if err := store.RecordSearchHistory("夜曲"); err != nil {
		t.Fatalf("RecordSearchHistory dedup: %v", err)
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
	sh := reloaded.SearchHistory()
	if len(sh) != 2 || sh[0] != "夜曲" || sh[1] != "米津玄师" {
		t.Fatalf("unexpected search history after reload: %+v", sh)
	}
	if err := reloaded.ClearSearchHistory(); err != nil {
		t.Fatalf("ClearSearchHistory: %v", err)
	}
	if len(reloaded.SearchHistory()) != 0 {
		t.Fatalf("expected empty search history after clear")
	}
	if off := reloaded.LyricOffset(track.Key()); off != -1.5 {
		t.Fatalf("expected offset -1.5, got %v", off)
	}

	// 验证音质偏好与 MV 叠加歌词默认关闭及持久化。
	if reloaded.AudioQualityPref() != bilibili.AudioQualityAuto {
		t.Fatalf("expected default audio quality auto (0), got %d", reloaded.AudioQualityPref())
	}
	if reloaded.MVLyricsVisible() {
		t.Fatalf("expected MV overlay lyrics disabled by default")
	}
	if err := reloaded.SetAudioQualityPref(bilibili.AudioQuality132K); err != nil {
		t.Fatalf("SetAudioQualityPref: %v", err)
	}
	if err := reloaded.SetMVLyricsVisible(true); err != nil {
		t.Fatalf("SetMVLyricsVisible: %v", err)
	}
	reloaded2, err := Open(path)
	if err != nil {
		t.Fatalf("Re-open 2: %v", err)
	}
	if reloaded2.AudioQualityPref() != bilibili.AudioQuality132K {
		t.Fatalf("expected persisted audio quality 132K, got %d", reloaded2.AudioQualityPref())
	}
	if !reloaded2.MVLyricsVisible() {
		t.Fatalf("expected persisted MVLyricsVisible=true")
	}
}
