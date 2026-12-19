package library

import (
	"path/filepath"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestSmartTitleCleanAndTrackMetaOverridePersistenceAndSync(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")

	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !st.SmartTitleCleanEnabled() {
		t.Fatalf("SmartTitleCleanEnabled should default to true")
	}
	if err := st.SetSmartTitleCleanEnabled(false); err != nil {
		t.Fatalf("SetSmartTitleCleanEnabled: %v", err)
	}

	// 单 P 跨平台导入时可能尚未拿到 CID，随后播放时填充了 CID；两种查法必须双向命中。
	importedTrackNoCID := bilibili.Track{BVID: "BV1IMP0001", TotalPages: 1}
	importedTrackWithCID := bilibili.Track{BVID: "BV1IMP0001", CID: 9001, TotalPages: 1}
	if err := st.SetTrackMetaOverrides(map[string]TrackMetaOverride{
		importedTrackNoCID.Key(): {Title: "晴天", Artist: "周杰伦", Source: "import"},
	}, false); err != nil {
		t.Fatalf("SetTrackMetaOverrides: %v", err)
	}
	if got, ok := st.TrackMetaOverrideForTrack(importedTrackWithCID); !ok || got.Title != "晴天" || got.Artist != "周杰伦" || got.Source != "import" {
		t.Fatalf("expected CID lookup to fall back to single-P BVID override, got %+v ok=%v", got, ok)
	}

	// 手动编辑带 CID 的单 P 曲目，列表项（CID=0）也能 O(1) 命中；且再次批量导入不得覆盖手动编辑。
	manualTrackWithCID := bilibili.Track{BVID: "BV1MAN0002", CID: 9002, TotalPages: 1}
	manualTrackNoCID := bilibili.Track{BVID: "BV1MAN0002", TotalPages: 1}
	if err := st.SetTrackMetaOverride(manualTrackWithCID, TrackMetaOverride{Title: "夜曲 (收藏版)", Artist: "周杰伦", Source: "manual"}); err != nil {
		t.Fatalf("SetTrackMetaOverride: %v", err)
	}
	if got, ok := st.TrackMetaOverrideForTrack(manualTrackNoCID); !ok || got.Title != "夜曲 (收藏版)" {
		t.Fatalf("expected no-CID single-P lookup to hit CID override, got %+v ok=%v", got, ok)
	}
	if err := st.SetTrackMetaOverrides(map[string]TrackMetaOverride{
		manualTrackWithCID.Key(): {Title: "夜曲", Artist: "周杰伦", Source: "import"},
	}, false); err != nil {
		t.Fatalf("SetTrackMetaOverrides(no overwrite manual): %v", err)
	}
	if got, ok := st.TrackMetaOverrideForTrack(manualTrackWithCID); !ok || got.Title != "夜曲 (收藏版)" || got.Source != "manual" {
		t.Fatalf("manual override must not be overwritten by import batch, got %+v ok=%v", got, ok)
	}

	// 多 P 曲目不同 CID 之间绝不串用。
	mp1 := bilibili.Track{BVID: "BV1MP00003", CID: 301, Page: 1, TotalPages: 3}
	mp2 := bilibili.Track{BVID: "BV1MP00003", CID: 302, Page: 2, TotalPages: 3}
	if err := st.SetTrackMetaOverride(mp1, TrackMetaOverride{Title: "第一首", Artist: "歌手A", Source: "manual"}); err != nil {
		t.Fatalf("SetTrackMetaOverride mp1: %v", err)
	}
	if got, ok := st.TrackMetaOverrideForTrack(mp2); ok {
		t.Fatalf("multi-P cid 302 must not inherit cid 301 override, got %+v", got)
	}

	// 重载校验持久化
	reloaded, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reloaded.SmartTitleCleanEnabled() {
		t.Fatalf("SmartTitleCleanEnabled should persist false")
	}
	if got, ok := reloaded.TrackMetaOverrideForTrack(manualTrackNoCID); !ok || got.Title != "夜曲 (收藏版)" {
		t.Fatalf("reloaded single-P index broken: got %+v ok=%v", got, ok)
	}

	// WebDAV LWW 双向合并 + 清空墓碑传播 + SyncPayloadsEqual
	tOld := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	tNew := tOld.Add(5 * time.Minute)
	local := SyncPayload{
		UpdatedAt: tOld,
		TrackMetaOverrides: map[string]TrackMetaOverride{
			"BV1SYNC:1": {Title: "旧歌名", Artist: "旧歌手", Source: "import"},
			"BV1SYNC:2": {Title: "待清空", Artist: "歌手", Source: "manual"},
			"BV1LOC:3":  {Title: "本地新增", Artist: "本地歌手", Source: "manual"},
		},
		TrackMetaUpdated: map[string]time.Time{
			"BV1SYNC:1": tOld,
			"BV1SYNC:2": tOld,
			"BV1LOC:3":  tOld,
		},
	}
	remote := SyncPayload{
		UpdatedAt: tNew,
		TrackMetaOverrides: map[string]TrackMetaOverride{
			"BV1SYNC:1": {Title: "新歌名", Artist: "新歌手", Source: "manual"},
		},
		TrackMetaUpdated: map[string]time.Time{
			"BV1SYNC:1": tNew,
			"BV1SYNC:2": tNew, // 远端较新清空墓碑
		},
	}

	merged := MergeSyncPayloads(local, remote)
	if merged.TrackMetaOverrides["BV1SYNC:1"].Title != "新歌名" {
		t.Fatalf("expected newer remote override to win, got %+v", merged.TrackMetaOverrides["BV1SYNC:1"])
	}
	if _, exists := merged.TrackMetaOverrides["BV1SYNC:2"]; exists {
		t.Fatalf("expected newer remote tombstone to clear BV1SYNC:2")
	}
	if merged.TrackMetaOverrides["BV1LOC:3"].Title != "本地新增" {
		t.Fatalf("expected non-conflicting local override preserved")
	}
	if SyncPayloadsEqual(local, merged) {
		t.Fatalf("SyncPayloadsEqual must detect TrackMetaOverrides difference")
	}

	// 单 P 清空时连带清理旧裸 BVID 键
	if err := reloaded.SetTrackMetaOverride(importedTrackWithCID, TrackMetaOverride{}); err != nil {
		t.Fatalf("clear importedTrackWithCID: %v", err)
	}
	if _, ok := reloaded.TrackMetaOverrideForTrack(importedTrackWithCID); ok {
		t.Fatalf("expected clearing single-P override to remove legacy bare BVID key too")
	}
}
