package plimport

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mybilibili/internal/bilibili"
)

type fakeBiliSearcher struct {
	fn func(ctx context.Context, keyword string, page int) ([]bilibili.SearchMatchVideo, bool, error)
}

func (f *fakeBiliSearcher) SearchMatchCandidates(ctx context.Context, keyword string, page int) ([]bilibili.SearchMatchVideo, bool, error) {
	return f.fn(ctx, keyword, page)
}

func TestRankCandidatesScoringAndVersionParity(t *testing.T) {
	src := SourceTrack{
		Title:       "晴天",
		Artist:      "周杰伦",
		DurationSec: 269,
	}

	videos := []bilibili.SearchMatchVideo{
		{
			Track:     bilibili.Track{BVID: "BV1cover", Title: "【女声翻唱】晴天 - 周杰伦 Cover", Artist: "翻唱UP", Duration: 268},
			TypeID:    31,
			TypeName:  "翻唱",
			PlayCount: 800000,
		},
		{
			Track:     bilibili.Track{BVID: "BV1inst", Title: "晴天 周杰伦 纯伴奏 KTV版 消音", Artist: "伴奏君", Duration: 269},
			TypeID:    130,
			PlayCount: 200000,
		},
		{
			Track:     bilibili.Track{BVID: "BV1loop", Title: "周杰伦 晴天 单曲循环1小时 纯享", Artist: "循环电台", Duration: 3600},
			TypeID:    130,
			PlayCount: 900000,
		},
		{
			Track:     bilibili.Track{BVID: "BV1mv", Title: "周杰伦《晴天》官方MV 4K修复 高音质", Artist: "杰威尔音乐", Duration: 272},
			TypeID:    193,
			TypeName:  "MV",
			PlayCount: 500000,
		},
		{
			Track:     bilibili.Track{BVID: "BV1ai", Title: "【AI孙燕姿】AI翻唱 周杰伦 晴天", Artist: "整活区", Duration: 270},
			TypeID:    26,
			PlayCount: 2000000,
		},
	}

	ranked := RankCandidates(src, videos)
	if len(ranked) != len(videos) {
		t.Fatalf("expected %d candidates, got %d", len(videos), len(ranked))
	}
	if ranked[0].Track.BVID != "BV1mv" {
		t.Fatalf("expected official MV BV1mv ranked #1, got %s (score=%.1f, reason=%q); all=%+v", ranked[0].Track.BVID, ranked[0].Score, ranked[0].Reason, ranked)
	}
	if ranked[0].Score < 65 {
		t.Fatalf("expected high confidence score >= 65 for official MV, got %.1f", ranked[0].Score)
	}

	// 当原曲明确标明 Live 时，现场版应胜过非现场或不被惩罚
	liveSrc := SourceTrack{Title: "红玫瑰 (Live)", Artist: "陈奕迅", DurationSec: 255}
	liveRanked := RankCandidates(liveSrc, []bilibili.SearchMatchVideo{
		{
			Track:    bilibili.Track{BVID: "BV1studio", Title: "陈奕迅 - 红玫瑰 伴奏版", Artist: "伴奏", Duration: 255},
			TypeID:   130,
		},
		{
			Track:    bilibili.Track{BVID: "BV1live", Title: "陈奕迅《红玫瑰》演唱会 Live 现场纯享", Artist: "Eason", Duration: 258},
			TypeID:   29,
		},
	})
	if liveRanked[0].Track.BVID != "BV1live" {
		t.Fatalf("expected Live video ranked #1 when source asks for Live, got %+v", liveRanked[0])
	}
}

func TestMatcherFallbackRiskControlAndDuplicates(t *testing.T) {
	ctx := context.Background()
	var queries []string
	searcher := &fakeBiliSearcher{
		fn: func(_ context.Context, keyword string, _ int) ([]bilibili.SearchMatchVideo, bool, error) {
			queries = append(queries, keyword)
			if strings.Contains(keyword, "电视剧") {
				return nil, false, nil
			}
			return []bilibili.SearchMatchVideo{
				{
					Track:     bilibili.Track{BVID: "BV1ok", Title: "周杰伦《兰亭序》官方MV 无损", Artist: "官方", Duration: 253},
					TypeID:    193,
					PlayCount: 300000,
				},
			}, false, nil
		},
	}
	m := NewMatcher(searcher, &MatcherOptions{MinDelay: 0, Jitter: 0, RetryBackoff: 0})
	res, err := m.MatchOne(ctx, SourceTrack{
		Index:       0,
		Title:       "兰亭序（电视剧插曲）",
		Artist:      "周杰伦",
		DurationSec: 253,
	})
	if err != nil {
		t.Fatalf("MatchOne: %v", err)
	}
	if len(queries) != 2 {
		t.Fatalf("expected primary + fallback query, got %v", queries)
	}
	if res.Status != MatchMatched || res.Selected == nil || res.Selected.BVID != "BV1ok" {
		t.Fatalf("unexpected match result: %+v", res)
	}

	// 风控错误透传
	riskSearcher := &fakeBiliSearcher{
		fn: func(_ context.Context, _ string, _ int) ([]bilibili.SearchMatchVideo, bool, error) {
			return nil, false, bilibili.ErrRiskControl
		},
	}
	mRisk := NewMatcher(riskSearcher, &MatcherOptions{MinDelay: 0, Jitter: 0, RetryBackoff: 0})
	resRisk, errRisk := mRisk.MatchOne(ctx, SourceTrack{Title: "晴天", Artist: "周杰伦"})
	if !errors.Is(errRisk, bilibili.ErrRiskControl) || resRisk.Status != MatchError {
		t.Fatalf("expected ErrRiskControl + MatchError, got status=%v err=%v", resRisk.Status, errRisk)
	}

	// 批内重复检测与未匹配清单导出
	t1 := bilibili.Track{BVID: "BV1same", CID: 1}
	t2 := bilibili.Track{BVID: "BV1same", CID: 1}
	batch := []MatchResult{
		{Source: SourceTrack{Title: "A", Artist: "X"}, Status: MatchMatched, Selected: &t1},
		{Source: SourceTrack{Title: "A(重)", Artist: "X"}, Status: MatchMatched, Selected: &t2},
		{Source: SourceTrack{Title: "B", Artist: "Y"}, Status: MatchUnmatched},
	}
	MarkBatchDuplicates(batch)
	if batch[0].DuplicateOf != -1 || batch[1].DuplicateOf != 0 {
		t.Fatalf("unexpected duplicate flags: %d, %d", batch[0].DuplicateOf, batch[1].DuplicateOf)
	}
	if got := FormatUnmatchedLines(batch); got != "B - Y" {
		t.Fatalf("FormatUnmatchedLines = %q, want %q", got, "B - Y")
	}
}
