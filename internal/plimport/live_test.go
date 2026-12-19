package plimport

import (
	"context"
	"os"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestLiveExternalPlaylistParsingAndBilibiliMatch(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live external playlist & Bilibili match tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	p := NewParser()

	// 1. 网易云公开歌单（普通大歌单：验证 trackIds 分批全量拉取，不截断在 6/10 首）
	t.Run("NetEase", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://music.163.com/#/playlist?id=24381616", ParseOptions{})
		if err != nil {
			t.Fatalf("NetEase parse: %v", err)
		}
		if len(pl.Tracks) < 50 {
			t.Fatalf("expected NetEase playlist full tracks >= 50, got %d", len(pl.Tracks))
		}
		t.Logf("NetEase %q: %d tracks (first: %s - %s, %ds)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist, pl.Tracks[0].DurationSec)
	})

	// 2. QQ 音乐公开歌单
	t.Run("QQMusic", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://y.qq.com/n/ryqq/playlist/7217720898", ParseOptions{})
		if err != nil {
			t.Fatalf("QQ parse: %v", err)
		}
		if len(pl.Tracks) < 10 {
			t.Fatalf("expected QQ playlist >= 10 tracks, got %d", len(pl.Tracks))
		}
		t.Logf("QQ %q: %d tracks (first: %s - %s, %ds)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist, pl.Tracks[0].DurationSec)
	})

	// 3. 汽水音乐公开歌单
	t.Run("Qishui", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://music.douyin.com/qishui/share/playlist?playlist_id=7203983736064622592", ParseOptions{})
		if err != nil {
			t.Logf("Qishui live skipped/failed (may be region-sensitive): %v", err)
			return
		}
		t.Logf("Qishui %q: %d tracks (first: %s - %s)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist)
	})

	// 4. 酷狗歌单码
	t.Run("KugouCode", func(t *testing.T) {
		pl, err := p.Parse(ctx, "酷狗码：40725013", ParseOptions{})
		if err != nil {
			t.Fatalf("Kugou parse: %v", err)
		}
		if len(pl.Tracks) < 20 {
			t.Fatalf("expected Kugou >= 20 tracks, got %d", len(pl.Tracks))
		}
		t.Logf("Kugou %q: %d tracks (first: %s - %s)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist)
	})

	// 4.5 酷我音乐公开歌单
	t.Run("Kuwo", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://www.kuwo.cn/playlist_detail/2267788529", ParseOptions{})
		if err != nil {
			t.Logf("Kuwo live warning: %v", err)
			return
		}
		t.Logf("Kuwo %q: %d tracks (first: %s - %s)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist)
	})

	// 4.6 Spotify 公开歌单
	t.Run("Spotify", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", ParseOptions{})
		if err != nil {
			t.Logf("Spotify live warning (proxy may be required): %v", err)
			return
		}
		t.Logf("Spotify %q: %d tracks (first: %s - %s)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist)
	})

	// 4.7 Apple Music 公开歌单
	t.Run("AppleMusic", func(t *testing.T) {
		pl, err := p.Parse(ctx, "https://music.apple.com/us/playlist/pl.b8afd0ec852542f785a5f7a4a9a80d6a", ParseOptions{})
		if err != nil {
			t.Logf("Apple Music live warning: %v", err)
			return
		}
		t.Logf("Apple Music %q: %d tracks (first: %s - %s)", pl.Name, len(pl.Tracks), pl.Tracks[0].Title, pl.Tracks[0].Artist)
	})

	// 5. 实网 B 站匹配验证（匹配 3 首经典华语歌）
	t.Run("BilibiliLiveMatch", func(t *testing.T) {
		bili := bilibili.NewClient()
		matcher := NewMatcher(bili, &MatcherOptions{MinDelay: 900 * time.Millisecond, Jitter: 200 * time.Millisecond})
		samples := []SourceTrack{
			{Index: 0, Title: "晴天", Artist: "周杰伦", DurationSec: 269},
			{Index: 1, Title: "江南", Artist: "林俊杰", DurationSec: 268},
			{Index: 2, Title: "海阔天空", Artist: "Beyond", DurationSec: 326},
		}
		for i, src := range samples {
			if i > 0 {
				_ = matcher.WaitPace(ctx)
			}
			res, err := matcher.MatchOne(ctx, src)
			if err != nil {
				t.Fatalf("MatchOne(%s): %v", src.Title, err)
			}
			if res.Selected == nil {
				t.Fatalf("expected match for %s - %s, got status=%v reason=%q", src.Title, src.Artist, res.Status, res.ConfidenceReason)
			}
			t.Logf("[%d] %s - %s -> %s (%s, %ds, status=%v, reason=%q, cands=%d)",
				i+1, src.Title, src.Artist, res.Selected.Title, res.Selected.BVID, res.Selected.Duration, res.Status, res.ConfidenceReason, len(res.Candidates))
		}
	})
}
