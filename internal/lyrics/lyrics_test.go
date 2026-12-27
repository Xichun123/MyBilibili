package lyrics

import (
	"context"
	"os"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestCleanTitle(t *testing.T) {
	song, artist := CleanTitle("【4K修复】周杰伦 - 夜曲 MV 2160P修复版 新专辑《最伟大的作品》即将发行", "某搬运UP", nil)
	if song != "夜曲" && song != "最伟大的作品" {
		t.Fatalf("unexpected cleaned song=%q artist=%q", song, artist)
	}

	song2, artist2 := CleanTitle("【Hi-Res无损】米津玄师 - Lemon (官方MV 中日双语)", "音乐搬运", nil)
	if song2 != "Lemon" || artist2 != "米津玄师" {
		t.Fatalf("expected Lemon / 米津玄师, got %q / %q", song2, artist2)
	}

	// 合集分 P 常见命名：前导序号 + 无空格连字符
	song3, artist3 := CleanTitle("001. 夜曲-周杰伦", "无损音乐合集", nil)
	if (song3 != "周杰伦" || artist3 != "夜曲") && (song3 != "夜曲" || artist3 != "周杰伦") {
		t.Fatalf("expected 夜曲 & 周杰伦 without 001. prefix, got %q / %q", song3, artist3)
	}

	// 书名号在前 + 歌手与演出长尾在后：绝不可倒置成 song="宋冬野"
	song4, artist4 := CleanTitle("《斑马，斑马》- 宋冬野 总有一首歌让你感动 2018澳大利亚专场演唱会", "民谣现场", nil)
	if song4 != "斑马，斑马" || artist4 != "宋冬野" {
		t.Fatalf("expected 斑马，斑马 / 宋冬野, got %q / %q", song4, artist4)
	}
}

func TestPickBestNetEaseLyricCandidateRejectsUnrelatedSong(t *testing.T) {
	cands := []Candidate{
		{ID: "1", Title: "董小姐", Artist: "宋冬野", Duration: 312},
		{ID: "2", Title: "安和桥", Artist: "宋冬野", Duration: 250},
	}
	if got, ok := pickBestNetEaseLyricCandidate(cands, "斑马，斑马", 310); ok {
		t.Fatalf("expected unrelated song 董小姐 to be rejected for 斑马，斑马, got %+v", got)
	}

	candsWithMatch := append(cands, Candidate{ID: "3", Title: "斑马，斑马", Artist: "宋冬野", Duration: 253})
	got, ok := pickBestNetEaseLyricCandidate(candsWithMatch, "斑马，斑马", 310)
	if !ok || got.ID != "3" {
		t.Fatalf("expected 斑马，斑马 to beat closer-duration 董小姐, got %+v ok=%v", got, ok)
	}
}

func TestPickConfidentNetEaseCandidate(t *testing.T) {
	cands := []Candidate{
		{ID: "1", Title: "晴天 (DJ版)", Artist: "某DJ", Duration: 190},
		{ID: "186016", Title: "晴天", Artist: "周杰伦", Duration: 269},
	}
	if got, ok := pickConfidentNetEaseCandidate(cands, "晴天", "周杰伦", 270); !ok || got.ID != "186016" {
		t.Fatalf("expected exact song 186016, got (%+v, %v)", got, ok)
	}
	if _, ok := pickConfidentNetEaseCandidate([]Candidate{{ID: "999", Title: "毫不相干的歌曲", Artist: "某歌手", Duration: 240}}, "程序员深夜写代码白噪音", "某UP主", 3600); ok {
		t.Fatalf("expected unrelated candidate to be rejected")
	}
	if _, ok := pickConfidentNetEaseCandidate([]Candidate{{ID: "186016", Title: "晴天", Artist: "翻唱路人", Duration: 269}}, "晴天", "某合集UP", 3600); ok {
		t.Fatalf("expected huge duration mismatch without artist match to be rejected")
	}
}

func TestParseLRCAndActiveIndex(t *testing.T) {
	lrc := "[00:01.00]第一句\n[00:05.50][00:15.00]副歌句"
	trans := "[00:01.10]First line\n[00:05.40]Chorus"
	lines := ParseLRC(lrc, trans)
	if len(lines) != 3 {
		t.Fatalf("expected 3 lines, got %d", len(lines))
	}
	if lines[0].Trans != "First line" {
		t.Fatalf("expected translation attached, got %+v", lines[0])
	}
	if idx := ActiveIndex(lines, 6*time.Second, 0); idx != 1 {
		t.Fatalf("expected idx 1 at 6s, got %d", idx)
	}
	// 偏移 -1s 表示歌词延后 1s，6s 时相当于 5s，仍停留在第 0 句。
	if idx := ActiveIndex(lines, 6*time.Second, -1.0); idx != 0 {
		t.Fatalf("expected idx 0 with -1.0s offset, got %d", idx)
	}
}

func TestLiveLyricsFetch(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to test live lyrics fetch")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	f := NewFetcher(bilibili.NewClient())
	doc, err := f.FetchForTrack(ctx, bilibili.Track{
		BVID:     "BV1Ek4y1r7Rg",
		Title:    "【Hi-Res无损】周杰伦 - 夜曲 (官方MV)",
		Artist:   "周杰伦",
		Duration: 226,
	}, nil)
	if err != nil {
		t.Fatalf("FetchForTrack: %v", err)
	}
	if !doc.Synced || len(doc.Lines) < 5 {
		t.Fatalf("expected synced lyrics, got source=%s lines=%d", doc.Source, len(doc.Lines))
	}
	t.Logf("Live lyrics matched from %s: %d lines, first=%q", doc.Source, len(doc.Lines), doc.Lines[0].Text)
}
