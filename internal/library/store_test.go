package library

import (
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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

func TestStoreRenamePlaylist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	pl, err := store.CreatePlaylist("听力", nil)
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	var changes atomic.Int32
	store.SetOnLibraryChange(func() { changes.Add(1) })

	// 空名称与纯空白名称均被拒绝，且不触发变更回调。
	for _, bad := range []string{"", "   ", "\t\n"} {
		if _, err := store.RenamePlaylist(pl.ID, bad); err == nil || err.Error() != "歌单名称不能为空" {
			t.Fatalf("expected empty-name error for %q, got %v", bad, err)
		}
	}
	// 未知歌单 ID 被拒绝。
	if _, err := store.RenamePlaylist("pl_missing", "新名字"); err == nil || err.Error() != "未找到歌单" {
		t.Fatalf("expected not-found error, got %v", err)
	}
	// 同名（含首尾空白）不写盘、不触发回调，时间戳不变。
	same, err := store.RenamePlaylist(pl.ID, "  听力  ")
	if err != nil {
		t.Fatalf("RenamePlaylist same name: %v", err)
	}
	if same.Name != "听力" || !same.NameUpdatedAt.Equal(pl.NameUpdatedAt) || !same.UpdatedAt.Equal(pl.UpdatedAt) {
		t.Fatalf("expected unchanged playlist on same-name rename, got %+v", same)
	}
	if n := changes.Load(); n != 0 {
		t.Fatalf("expected no change callbacks so far, got %d", n)
	}

	time.Sleep(2 * time.Millisecond)
	renamed, err := store.RenamePlaylist(pl.ID, "  英语听力  ")
	if err != nil {
		t.Fatalf("RenamePlaylist: %v", err)
	}
	if renamed.Name != "英语听力" || renamed.ID != pl.ID {
		t.Fatalf("unexpected renamed playlist: %+v", renamed)
	}
	if !renamed.NameUpdatedAt.After(pl.NameUpdatedAt) || !renamed.UpdatedAt.After(pl.UpdatedAt) {
		t.Fatalf("expected name/updated timestamps to advance: before=%+v after=%+v", pl, renamed)
	}
	if n := changes.Load(); n != 1 {
		t.Fatalf("expected exactly 1 change callback after rename, got %d", n)
	}
	if got := store.ExportSyncPayload().UpdatedAt; got.Before(renamed.NameUpdatedAt) {
		t.Fatalf("expected library timestamp >= rename time, got %v < %v", got, renamed.NameUpdatedAt)
	}

	reloaded, err := Open(path)
	if err != nil {
		t.Fatalf("Re-open: %v", err)
	}
	pls := reloaded.Playlists()
	if len(pls) != 1 || pls[0].Name != "英语听力" || !pls[0].NameUpdatedAt.Equal(renamed.NameUpdatedAt) {
		t.Fatalf("expected renamed playlist persisted, got %+v", pls)
	}
}

func TestStoreBackupRecoveryOnCorruptPrimary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	bakPath := path + ".bak"

	store, err := Open(path)
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	t1 := bilibili.Track{BVID: "BV1BAK000001", CID: 101, Title: "第一首", Artist: "歌手A", Duration: 200}
	t2 := bilibili.Track{BVID: "BV1BAK000002", CID: 102, Title: "第二首", Artist: "歌手B", Duration: 210}

	// 首次写盘后即应生成有效 .bak 备份。
	if _, err := store.ToggleFavorite(t1); err != nil {
		t.Fatalf("ToggleFavorite t1: %v", err)
	}
	if _, err := os.Stat(bakPath); err != nil {
		t.Fatalf("expected .bak created after first save: %v", err)
	}

	// 第二次写盘后 .bak 保留上一份健康快照（含 t1），主文件含 t1 + t2。
	if _, err := store.CreatePlaylist("备份歌单", []bilibili.Track{t1}); err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := store.ToggleFavorite(t2); err != nil {
		t.Fatalf("ToggleFavorite t2: %v", err)
	}

	// 模拟主文件写盘断电截断损坏。
	if err := os.WriteFile(path, []byte(`{"favorites":[{"bvid":"BV1BROKEN`), 0o600); err != nil {
		t.Fatalf("corrupt primary: %v", err)
	}

	recovered, err := Open(path)
	if err != nil {
		t.Fatalf("expected Open to recover from .bak, got err: %v", err)
	}
	if !recovered.IsFavorite(t1.Key()) {
		t.Fatalf("expected t1 recovered from backup")
	}
	if len(recovered.Playlists()) != 1 || recovered.Playlists()[0].Name != "备份歌单" {
		t.Fatalf("expected playlist recovered from backup, got %+v", recovered.Playlists())
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("expected corrupt primary preserved as .corrupt: %v", err)
	}

	// 验证主文件已被自动修复：删除 .bak 后再次 Open 仍可正常加载。
	if err := os.Remove(bakPath); err != nil {
		t.Fatalf("remove bak: %v", err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen repaired primary: %v", err)
	}
	if !reopened.IsFavorite(t1.Key()) {
		t.Fatalf("expected repaired primary to contain t1")
	}

	// 验证主文件丢失但 .bak 存在时也可自动恢复。
	if _, err := reopened.ToggleFavorite(t2); err != nil {
		t.Fatalf("re-save to regenerate bak: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove primary: %v", err)
	}
	fromMissing, err := Open(path)
	if err != nil || !fromMissing.IsFavorite(t1.Key()) {
		t.Fatalf("expected recovery when primary missing and .bak valid, err=%v", err)
	}

	// 主文件与 .bak 同时损坏时应返回错误而非静默清空。
	if err := os.WriteFile(path, []byte("{bad"), 0o600); err != nil {
		t.Fatalf("corrupt primary 2: %v", err)
	}
	if err := os.WriteFile(bakPath, []byte("{also bad"), 0o600); err != nil {
		t.Fatalf("corrupt bak: %v", err)
	}
	if _, err := Open(path); err == nil {
		t.Fatalf("expected error when both primary and .bak are corrupted")
	}

	// 确认目录中无残留临时文件。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file: %s", e.Name())
		}
	}
}

func TestStoreBatchAddTracksAndNetEaseBindings(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t1 := bilibili.Track{BVID: "BV1a", CID: 1, Title: "晴天"}
	t2 := bilibili.Track{BVID: "BV1b", CID: 2, Title: "稻香"}
	t3 := bilibili.Track{BVID: "BV1c", CID: 3, Title: "夜曲"}

	pl, err := st.CreatePlaylist("导入测试", []bilibili.Track{t1})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	added, skipped, err := st.AddTracksToPlaylist(pl.ID, []bilibili.Track{t1, t2, t2, t3})
	if err != nil {
		t.Fatalf("AddTracksToPlaylist: %v", err)
	}
	if added != 2 || skipped != 2 {
		t.Fatalf("expected added=2 skipped=2, got added=%d skipped=%d", added, skipped)
	}
	got := st.Playlists()[0]
	if len(got.Tracks) != 3 || got.Tracks[0].BVID != "BV1a" || got.Tracks[1].BVID != "BV1b" || got.Tracks[2].BVID != "BV1c" {
		t.Fatalf("expected preserved order [BV1a,BV1b,BV1c], got %+v", got.Tracks)
	}

	// 手动绑定 t1 后批量写入（overwriteExisting=false 应保留手动绑定，写入 t2/t3）
	if err := st.SetNetEaseBinding(t1.Key(), NetEaseBinding{SongID: "manual_1", Title: "手动晴天"}); err != nil {
		t.Fatalf("SetNetEaseBinding: %v", err)
	}
	if err := st.SetNetEaseBindings(map[string]NetEaseBinding{
		t1.Key(): {SongID: "auto_1", Title: "自动晴天"},
		t2.Key(): {SongID: "auto_2", Title: "稻香", Artist: "周杰伦"},
		t3.Key(): {SongID: "auto_3", Title: "夜曲", Artist: "周杰伦"},
	}, false); err != nil {
		t.Fatalf("SetNetEaseBindings: %v", err)
	}
	b1, ok := st.NetEaseBinding(t1.Key())
	if !ok || b1.SongID != "manual_1" {
		t.Fatalf("expected manual binding preserved, got %+v ok=%v", b1, ok)
	}
	b2, ok := st.NetEaseBinding(t2.Key())
	if !ok || b2.SongID != "auto_2" {
		t.Fatalf("expected auto_2 persisted, got %+v ok=%v", b2, ok)
	}
}
