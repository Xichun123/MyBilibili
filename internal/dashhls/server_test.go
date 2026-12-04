package dashhls

import (
	"context"
	"encoding/binary"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestDecodeSIDXAndRenderPlaylists(t *testing.T) {
	// 构造一个标准 version=0、包含 2 个分片的 sidx box。
	box := make([]byte, 32+24)
	binary.BigEndian.PutUint32(box[0:4], uint32(len(box)))
	copy(box[4:8], "sidx")
	box[8] = 0                                   // version 0
	binary.BigEndian.PutUint32(box[12:16], 1)    // reference_ID
	binary.BigEndian.PutUint32(box[16:20], 1000) // timescale = 1000
	binary.BigEndian.PutUint32(box[20:24], 0)    // earliest_presentation_time
	binary.BigEndian.PutUint32(box[24:28], 100)  // first_offset = 100
	binary.BigEndian.PutUint16(box[30:32], 2)    // reference_count = 2

	// ref 1: size 5000, duration 4500ms
	binary.BigEndian.PutUint32(box[32:36], 5000)
	binary.BigEndian.PutUint32(box[36:40], 4500)
	// ref 2: size 6000, duration 5000ms
	binary.BigEndian.PutUint32(box[44:48], 6000)
	binary.BigEndian.PutUint32(box[48:52], 5000)

	segs, err := parseSIDX(box, 2000)
	if err != nil {
		t.Fatalf("parseSIDX error: %v", err)
	}
	if len(segs) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(segs))
	}
	if segs[0].Start != 2100 || segs[0].End != 7099 || segs[0].Duration != 4.5 {
		t.Fatalf("unexpected seg[0]: %+v", segs[0])
	}
	if segs[1].Start != 7100 || segs[1].End != 13099 || segs[1].Duration != 5.0 {
		t.Fatalf("unexpected seg[1]: %+v", segs[1])
	}

	media := renderMediaPlaylist("v", trackPlan{initStart: 0, initEnd: 800, segments: segs}, 4.25)
	if strings.Contains(media, "EXT-X-BYTERANGE") {
		t.Fatalf("playlist must not use EXT-X-BYTERANGE for cross-platform compatibility")
	}
	if !strings.Contains(media, "#EXT-X-START:TIME-OFFSET=4.250,PRECISE=YES") {
		t.Fatalf("expected EXT-X-START tag in media playlist:\n%s", media)
	}
	if !strings.Contains(media, `URI="seg?t=v&s=0&e=800"`) || !strings.Contains(media, "seg?t=v&s=2100&e=7099") {
		t.Fatalf("unexpected playlist:\n%s", media)
	}

	master := renderMasterPlaylist(trackPlan{codec: "avc1.640028", width: 1920, height: 1080, bandwidth: 2500000}, 4.25)
	if strings.Contains(master, "TYPE=AUDIO") || !strings.Contains(master, "video.m3u8") || !strings.Contains(master, "#EXT-X-START:TIME-OFFSET=4.250,PRECISE=YES") {
		t.Fatalf("expected video-only master playlist with EXT-X-START:\n%s", master)
	}
	if got := segmentIndexForTime(segs, 0); got != 0 {
		t.Fatalf("expected index 0 at 0s, got %d", got)
	}
	if got := segmentIndexForTime(segs, 5*time.Second); got != 1 {
		t.Fatalf("expected index 1 at 5s, got %d", got)
	}
	if got := segmentIndexForTime(segs, 99*time.Second); got != 1 {
		t.Fatalf("expected last index 1 past end, got %d", got)
	}
}

func TestLiveDashHLSProxy(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to test live Bilibili DASH->HLS proxy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	client := bilibili.NewClient()
	tracks, err := client.SearchVideos(ctx, "夜曲 周杰伦", 1)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("SearchVideos: %v (len=%d)", err, len(tracks))
	}
	streams, err := client.PlayURL(ctx, tracks[0].BVID, 0)
	if err != nil {
		t.Fatalf("PlayURL: %v", err)
	}

	srv, err := NewServer(client.HTTPClient())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	_, masterURL, err := srv.Register(ctx, streams, 10*time.Second, nil)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	resp, err := http.Get(masterURL)
	if err != nil {
		t.Fatalf("GET master.m3u8: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "video.m3u8") {
		t.Fatalf("unexpected master.m3u8 (%d):\n%s", resp.StatusCode, string(body))
	}

	videoURL := strings.Replace(masterURL, "master.m3u8", "video.m3u8", 1)
	vResp, err := http.Get(videoURL)
	if err != nil {
		t.Fatalf("GET video.m3u8: %v", err)
	}
	vBody, _ := io.ReadAll(vResp.Body)
	vResp.Body.Close()
	if vResp.StatusCode != 200 || !strings.Contains(string(vBody), "#EXT-X-MAP") {
		t.Fatalf("unexpected video.m3u8 (%d):\n%s", vResp.StatusCode, string(vBody))
	}
	t.Logf("Live dashhls verified: master & video playlists ready (%d lines)", strings.Count(string(vBody), "\n"))
}
