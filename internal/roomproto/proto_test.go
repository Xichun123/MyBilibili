package roomproto

import (
	"testing"

	"mybilibili/internal/bilibili"
)

func TestParseRoomCode(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"a3k9p2", "A3K9P2"},
		{"A3K-9P2", "A3K9P2"},
		{"来 MyBilibili 一起听《晴天》吧！房间号：k7m2x9（复制后粘贴）", "K7M2X9"},
		{"https://mybilibili.ixichun.com/join/a7k9p2?title=%E6%99%B4%E5%A4%A9", "A7K9P2"},
		{"mybilibili://room/k7m2x9", "K7M2X9"},
		{"Room: 234567", "234567"},
		{"无效房间号 000000", ""}, // 0 is excluded from alphabet
		{"O1I234", ""},        // O, 1, I excluded
		{"", ""},
	}
	for _, tc := range cases {
		if got := ParseRoomCode(tc.in); got != tc.want {
			t.Errorf("ParseRoomCode(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsExplicitRoomInvite(t *testing.T) {
	if !IsExplicitRoomInvite("mybilibili://room/A7K9P2") {
		t.Fatal("expected deep link to be explicit invite")
	}
	if !IsExplicitRoomInvite("https://mybilibili.ixichun.com/join/A7K9P2") {
		t.Fatal("expected web join link to be explicit invite")
	}
	if !IsExplicitRoomInvite(FormatInviteText("A7K9P2", "晴天")) {
		t.Fatal("expected formatted invite text to be explicit invite")
	}
	if !IsExplicitRoomInvite("room:A7K9P2") {
		t.Fatal("expected room: prefix to be explicit invite")
	}
	if IsExplicitRoomInvite("SUMMER") {
		t.Fatal("plain 6-letter English word must not trigger explicit invite")
	}
	if IsExplicitRoomInvite("A7K9P2") {
		t.Fatal("bare 6-char code without label/URL must not hijack search")
	}
}

func TestNormalizeServerURL(t *testing.T) {
	ws, health, err := NormalizeServerURL("")
	if err != nil {
		t.Fatalf("empty default failed: %v", err)
	}
	if ws != "wss://comusic.ixichun.com/ws" || health != "https://comusic.ixichun.com/healthz" {
		t.Fatalf("unexpected defaults: ws=%q health=%q", ws, health)
	}

	ws, health, err = NormalizeServerURL("comusic.ixichun.com")
	if err != nil || ws != "wss://comusic.ixichun.com/ws" || health != "https://comusic.ixichun.com/healthz" {
		t.Fatalf("bare host failed: ws=%q health=%q err=%v", ws, health, err)
	}

	ws, health, err = NormalizeServerURL("http://127.0.0.1:8090/ws")
	if err != nil || ws != "ws://127.0.0.1:8090/ws" || health != "http://127.0.0.1:8090/healthz" {
		t.Fatalf("local http failed: ws=%q health=%q err=%v", ws, health, err)
	}

	if _, _, err := NormalizeServerURL("ftp://example.com"); err == nil {
		t.Fatal("expected unsupported scheme error")
	}
}

func TestPlaybackTargetPosition(t *testing.T) {
	pb := PlaybackState{
		Queue: []QueueItem{{
			ID:    "q1",
			Track: bilibili.Track{BVID: "BV1xx", CID: 1, Duration: 180},
		}},
		Index:          0,
		Playing:        true,
		AnchorPosSec:   10,
		AnchorServerMs: 10000,
		Speed:          1.5,
	}
	if got := pb.TargetPosition(14000); got != 16 {
		t.Fatalf("playing target pos = %v, want 16", got)
	}
	// Clamped to track duration.
	if got := pb.TargetPosition(500000); got != 180 {
		t.Fatalf("clamped target pos = %v, want 180", got)
	}
	pb.Playing = false
	if got := pb.TargetPosition(20000); got != 10 {
		t.Fatalf("paused target pos = %v, want 10", got)
	}
}

func TestSanitizeNickname(t *testing.T) {
	if got := SanitizeNickname("   \n\t "); got != "听友" {
		t.Fatalf("empty nickname = %q", got)
	}
	long := "这是一个非常非常非常非常非常非常非常非常非常非常长的名字"
	got := SanitizeNickname(long)
	if len([]rune(got)) != MaxNicknameRunes {
		t.Fatalf("truncated rune len = %d, want %d", len([]rune(got)), MaxNicknameRunes)
	}
}
