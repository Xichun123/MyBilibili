package player

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp4"

	"mybilibili/internal/bilibili"
)

func TestRemoteStreamSurvivesOpenContextCancel(t *testing.T) {
	// 模拟 600KB 的远程音频文件（超过首块 128KB + 预取 2 块 = 384KB）。
	payload := bytes.Repeat([]byte("ABCDEFGH"), 75*1024) // 600 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.Split(rng, "-")
		start, _ := strconv.ParseInt(parts[0], 10, 64)
		end, _ := strconv.ParseInt(parts[1], 10, 64)
		if end >= int64(len(payload)) {
			end = int64(len(payload)) - 1
		}
		chunk := payload[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(payload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer srv.Close()

	// 复现 Controller.startTrack 的行为：打开流后立刻取消加载上下文 openCtx。
	openCtx, cancel := context.WithCancel(context.Background())
	rs, err := NewRemoteReadSeeker(openCtx, srv.Client(), []string{srv.URL}, nil)
	cancel() // 模拟 startTrack 加载 goroutine 结束触发 defer cancel()
	if err != nil {
		t.Fatalf("NewRemoteReadSeeker: %v", err)
	}
	defer rs.Close()

	// 尝试读取完整 600KB（远超首块与预取），修复前会在第 2~4 块报 context canceled 提前中断。
	got, err := io.ReadAll(rs)
	if err != nil {
		t.Fatalf("read after openCtx canceled failed at %d/%d bytes: %v", len(got), len(payload), err)
	}
	if len(got) != len(payload) {
		t.Fatalf("expected %d bytes, got %d", len(payload), len(got))
	}
}

func TestQueueAndLoopModes(t *testing.T) {
	c := NewController(bilibili.NewClient(), nil, nil, nil, nil)
	defer c.Close()

	if c.Snapshot().LoopMode != LoopList {
		t.Fatalf("expected initial LoopList")
	}
	c.CycleLoopMode()
	if c.Snapshot().LoopMode != LoopOne {
		t.Fatalf("expected LoopOne")
	}
	c.CycleLoopMode()
	if c.Snapshot().LoopMode != LoopShuffle {
		t.Fatalf("expected LoopShuffle")
	}
	c.SetVolume(0.5)
	if c.Snapshot().Volume != 0.5 {
		t.Fatalf("expected volume 0.5, got %v", c.Snapshot().Volume)
	}
	c.ToggleMute()
	if !c.Snapshot().Muted {
		t.Fatalf("expected muted")
	}
	c.SetSpeed(1.5)
	if c.Snapshot().Speed != 1.5 {
		t.Fatalf("expected speed 1.5, got %v", c.Snapshot().Speed)
	}
}

func TestLiveAudioStreamDecodeAndSeek(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to test live Bilibili DASH m4s decoding via mygo/audio")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	client := bilibili.NewClient()
	tracks, err := client.SearchVideos(ctx, "夜曲 周杰伦", 1)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("SearchVideos: %v", err)
	}
	streams, err := client.PlayURL(ctx, tracks[0].BVID, 0)
	if err != nil || streams.BestAudio == nil {
		t.Fatalf("PlayURL: %v", err)
	}

	openCtx, openCancel := context.WithTimeout(ctx, 10*time.Second)
	rs, err := NewRemoteReadSeeker(openCtx, client.HTTPClient(), streams.BestAudio.URLs, nil)
	openCancel() // 模拟真实 Controller 加载 goroutine 返回后的 defer cancel()
	if err != nil {
		t.Fatalf("NewRemoteReadSeeker: %v", err)
	}
	defer rs.Close()

	dec, format, err := audio.NewDecoder(rs)
	if err != nil {
		t.Fatalf("audio.NewDecoder failed on real Bilibili m4s: %v", err)
	}
	dur := time.Duration(float64(dec.Len()) / float64(dec.SampleRate()) * float64(time.Second))
	t.Logf("Decoded real Bilibili DASH m4s: format=%s, rate=%dHz, ch=%d, dur=%v, bytes=%d",
		format, dec.SampleRate(), dec.Channels(), dur, rs.Size())

	// 连续解码至少 20 秒真实音频（跨越多个 128KB 远程块和多个 fMP4 moof 分片），验证不会在 2-3 秒提前切歌。
	buf := make([]float32, 4096)
	var decodedFrames int64
	targetFrames := int64(20) * int64(dec.SampleRate())
	for decodedFrames < targetFrames {
		n, err := dec.Read(buf)
		if err != nil {
			t.Fatalf("early decode stop at %.2fs: %v", float64(decodedFrames)/float64(dec.SampleRate()), err)
		}
		decodedFrames += int64(n) / int64(dec.Channels())
	}
	t.Logf("Continuous decode verified past %.2fs without early EOF", float64(decodedFrames)/float64(dec.SampleRate()))

	// 验证 Seek 到 30 秒处能够精准定位并继续解码真实音频帧。
	targetFrame := int64(30) * int64(dec.SampleRate())
	if err := dec.SetPosition(targetFrame); err != nil {
		t.Fatalf("SetPosition(30s) failed: %v", err)
	}
	n2, err := dec.Read(buf)
	if err != nil || n2 == 0 {
		t.Fatalf("PCM decode after Seek(30s) failed: n=%d err=%v", n2, err)
	}
	nonZero := false
	for _, s := range buf[:n2] {
		if s != 0 {
			nonZero = true
			break
		}
	}
	if !nonZero {
		t.Fatalf("expected non-zero audio samples at 30s")
	}
	t.Logf("Seek(30s) & non-zero PCM decode verified (%d samples)", n2)
}
