package lyrics

import "testing"

func TestPickConfidentNetEaseCandidate(t *testing.T) {
	cands := []Candidate{
		{ID: "1", Title: "晴天 (DJ版)", Artist: "某DJ", Duration: 190},
		{ID: "186016", Title: "晴天", Artist: "周杰伦", Duration: 269},
	}
	got, ok := pickConfidentNetEaseCandidate(cands, "晴天", "周杰伦", 270)
	if !ok || got.ID != "186016" {
		t.Fatalf("expected exact song 186016, got (%+v, %v)", got, ok)
	}

	// Reject unrelated song with completely different title (e.g. Bilibili original/podcast).
	unrelated := []Candidate{
		{ID: "999", Title: "毫不相干的歌曲", Artist: "某歌手", Duration: 240},
	}
	if _, ok := pickConfidentNetEaseCandidate(unrelated, "程序员深夜写代码白噪音", "某UP主", 3600); ok {
		t.Fatalf("expected unrelated candidate to be rejected")
	}

	// Reject huge duration mismatch when artist doesn't match (e.g. 1-hour mix vs 3-min track).
	longMix := []Candidate{
		{ID: "186016", Title: "晴天", Artist: "翻唱路人", Duration: 269},
	}
	if _, ok := pickConfidentNetEaseCandidate(longMix, "晴天", "某合集UP", 3600); ok {
		t.Fatalf("expected huge duration mismatch without artist match to be rejected")
	}
}
