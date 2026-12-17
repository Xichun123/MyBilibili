package library

import (
	"path/filepath"
	"testing"

	"mybilibili/internal/bilibili"
)

func TestFindDuplicateInTracksCrossBVID(t *testing.T) {
	existing := []bilibili.Track{
		{BVID: "BV1AAA111", CID: 1001, Title: "【4K修复】周杰伦《夜曲》官方MV (Hi-Res)", Artist: "杰威尔搬运号"},
		{BVID: "BV1BBB222", CID: 2002, Title: "陈奕迅 - 十年 [高音质完整版]", Artist: "怀旧金曲"},
		{BVID: "BV1CCC333", CID: 3003, Title: "陈粒 - 光", Artist: "民谣馆"},
		{BVID: "BV1DDD444", CID: 4004, Title: "林俊杰 - 晴天 (翻唱)", Artist: "音乐人A"},
	}

	// 1. 跨 BV 号不同标题噪声的同一首歌应命中
	m := FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1ZZZ999",
		CID:    9001,
		Title:  "周杰伦 - 夜曲 现场纯享版",
		Artist: "另一个UP主",
	}, existing, nil, true)
	if m.Kind != DuplicateSameSong || m.Existing.BVID != "BV1AAA111" {
		t.Fatalf("expected cross-BVID same-song match BV1AAA111, got %+v", m)
	}

	// 2. 歌名-歌手 与 歌手-歌名 顺序相反也应命中
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1YYY888",
		CID:    8001,
		Title:  "十年 - 陈奕迅 (歌词版)",
		Artist: "热歌合集",
	}, existing, nil, true)
	if m.Kind != DuplicateSameSong || m.Existing.BVID != "BV1BBB222" {
		t.Fatalf("expected reversed title-artist match BV1BBB222, got %+v", m)
	}

	// 3. 关掉跨 BV 号开关时不应命中不同 BV 号
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1ZZZ999",
		CID:    9001,
		Title:  "周杰伦 - 夜曲",
		Artist: "另一个UP主",
	}, existing, nil, false)
	if m.Kind != DuplicateNone {
		t.Fatalf("expected DuplicateNone when crossBVID=false, got %+v", m)
	}

	// 4. 双方标题都显式写出不同原唱歌手时不误判
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1EEE555",
		CID:    5005,
		Title:  "周杰伦 - 晴天",
		Artist: "音乐人B",
	}, existing, nil, true)
	if m.Kind != DuplicateNone {
		t.Fatalf("expected different explicit artists not to collide, got %+v", m)
	}

	// 5. 单字歌名在歌手不一致时不误判，歌手一致时才命中
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1FFF666",
		CID:    6006,
		Title:  "光 - 未知歌手",
		Artist: "其他UP",
	}, existing, nil, true)
	if m.Kind != DuplicateNone {
		t.Fatalf("expected 1-char title with different artist not to collide, got %+v", m)
	}
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:   "BV1GGG777",
		CID:    7007,
		Title:  "陈粒《光》无损音质",
		Artist: "随便搬运",
	}, existing, nil, true)
	if m.Kind != DuplicateSameSong || m.Existing.BVID != "BV1CCC333" {
		t.Fatalf("expected 1-char title with same artist to match BV1CCC333, got %+v", m)
	}

	// 6. 同一单 P 视频在 CID=0 与 CID>0 时应视为精确同视频
	m = FindDuplicateInTracks(bilibili.Track{
		BVID:  "BV1AAA111",
		CID:   0,
		Title: "【4K修复】周杰伦《夜曲》官方MV (Hi-Res)",
	}, existing, nil, false)
	if m.Kind != DuplicateSameVideo {
		t.Fatalf("expected DuplicateSameVideo for same single-P BVID without CID, got %+v", m)
	}
}

func TestStoreLoopModeAndFavoriteDedupPersistence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if st.LoopMode() != 0 {
		t.Fatalf("default loop mode = %d, want 0", st.LoopMode())
	}
	if !st.FavoriteDedupEnabled() {
		t.Fatalf("default favorite dedup should be true")
	}

	if err := st.SetLoopMode(2); err != nil {
		t.Fatalf("set loop mode: %v", err)
	}
	if err := st.SetFavoriteDedupEnabled(false); err != nil {
		t.Fatalf("set favorite dedup false: %v", err)
	}

	reopened, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if reopened.LoopMode() != 2 {
		t.Fatalf("reopened loop mode = %d, want 2", reopened.LoopMode())
	}
	if reopened.FavoriteDedupEnabled() {
		t.Fatalf("reopened favorite dedup = true, want false")
	}
	if err := reopened.SetFavoriteDedupEnabled(true); err != nil {
		t.Fatalf("set favorite dedup true: %v", err)
	}
	reopened2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen 2: %v", err)
	}
	if !reopened2.FavoriteDedupEnabled() {
		t.Fatalf("reopened2 favorite dedup = false, want true")
	}
}
