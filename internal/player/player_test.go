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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/aac"
	_ "github.com/egoist/mygo/audio/flac"
	_ "github.com/egoist/mygo/audio/mp4"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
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

type fakeAudioInstance struct {
	mu         sync.Mutex
	playing    bool
	pos        time.Duration
	dur        time.Duration
	vol        float64
	speed      float64
	playCalls  int
	pauseCalls int
	stopCalls  int
	closeCalls int
	seekCalls  int
}

func (f *fakeAudioInstance) Play() {
	f.mu.Lock()
	f.playing = true
	f.playCalls++
	f.mu.Unlock()
}

func (f *fakeAudioInstance) Pause() {
	f.mu.Lock()
	f.playing = false
	f.pauseCalls++
	f.mu.Unlock()
}

func (f *fakeAudioInstance) Stop() {
	f.mu.Lock()
	f.playing = false
	f.stopCalls++
	f.mu.Unlock()
}

func (f *fakeAudioInstance) Close() {
	f.mu.Lock()
	f.playing = false
	f.closeCalls++
	f.mu.Unlock()
}

func (f *fakeAudioInstance) Playing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing
}

func (f *fakeAudioInstance) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *fakeAudioInstance) Duration() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dur
}

func (f *fakeAudioInstance) Seek(d time.Duration) {
	f.mu.Lock()
	f.pos = d
	f.seekCalls++
	f.mu.Unlock()
}

func (f *fakeAudioInstance) SetVolume(v float64) {
	f.mu.Lock()
	f.vol = v
	f.mu.Unlock()
}

func (f *fakeAudioInstance) SetSpeed(s float64) {
	f.mu.Lock()
	f.speed = s
	f.mu.Unlock()
}

func (f *fakeAudioInstance) OnEnd(fn func()) func() { return func() {} }

type fakeAudioBackend struct {
	openURLCalls atomic.Int32
	inst         *fakeAudioInstance
}

func (b *fakeAudioBackend) OpenURL(ctx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (AudioInstance, error) {
	b.openURLCalls.Add(1)
	return b.inst, nil
}

func (b *fakeAudioBackend) OpenFile(f *os.File) (AudioInstance, error) {
	return b.inst, nil
}

type noopVideoOpener struct{}

func (noopVideoOpener) OpenURL(url string) (*ui.VideoPlayer, error) {
	return nil, fmt.Errorf("noop video opener in headless test")
}

func TestSetVideoModeZeroAudioInterruption(t *testing.T) {
	// 搭建本地假视频源供 dashhls 构建纯视频会话，验证纯音频 ↔ MV 任意切换时纯音频实例零暂停、零关闭、零重建。
	videoPayload := bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03}, 4096)
	videoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
		parts := strings.Split(rng, "-")
		start, _ := strconv.ParseInt(parts[0], 10, 64)
		end, _ := strconv.ParseInt(parts[1], 10, 64)
		if end >= int64(len(videoPayload)) {
			end = int64(len(videoPayload)) - 1
		}
		chunk := videoPayload[start : end+1]
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(videoPayload)))
		w.WriteHeader(http.StatusPartialContent)
		_, _ = w.Write(chunk)
	}))
	defer videoSrv.Close()

	hlsSrv, err := dashhls.NewServer(videoSrv.Client())
	if err != nil {
		t.Fatalf("dashhls.NewServer: %v", err)
	}
	defer hlsSrv.Close()

	audioInst := &fakeAudioInstance{
		playing: true,
		pos:     42 * time.Second,
		dur:     210 * time.Second,
		vol:     0.85,
		speed:   1.0,
	}
	audioEng := &fakeAudioBackend{inst: audioInst}

	c := NewController(bilibili.NewClient(), hlsSrv, audioEng, noopVideoOpener{}, NewDesktopSystemMedia(false))
	defer c.Close()

	// 预置正在播放的纯音频曲目与可用视频流。
	track := bilibili.Track{BVID: "BV1TEST00001", CID: 1001, Title: "Test Song", Duration: 210}
	streams := &bilibili.StreamSet{
		BVID:     track.BVID,
		CID:      track.CID,
		Duration: 210,
		Deadline: time.Now().Add(time.Hour),
		BestAudio: &bilibili.AudioStream{
			ID:           bilibili.AudioQuality192K,
			QualityLabel: "192K 高品质",
			URLs:         []string{videoSrv.URL},
		},
		BestVideo: &bilibili.VideoStream{
			ID:           80,
			QualityLabel: "1080P",
			Codec:        "avc1.640028",
			Width:        1920,
			Height:       1080,
			Bandwidth:    2000000,
			URLs:         []string{videoSrv.URL},
		},
	}
	c.mu.Lock()
	c.current = &track
	c.streams = streams
	c.audioInst = audioInst
	c.desiredPlay = true
	c.activeAudioID = bilibili.AudioQuality192K
	c.activeAudioLabel = "192K 高品质"
	c.mu.Unlock()

	// 纯音频 -> MV 剧场 -> 封面小窗 -> 全屏 -> 纯音频 -> 再次 MV 剧场
	c.SetVideoMode(VideoTheater)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		urlReady := c.pendingVideoURL != ""
		c.mu.Unlock()
		if urlReady {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	c.mu.Lock()
	gotURL := c.pendingVideoURL
	c.mu.Unlock()
	if gotURL == "" {
		t.Fatalf("expected dashhls master URL to be prepared for MV overlay")
	}

	c.SetVideoMode(VideoCover)
	c.SetVideoMode(VideoFullScreen)
	c.SetVideoMode(VideoOff)
	c.SetVideoMode(VideoTheater)

	// 验证整个来回切换过程中音频主实例从未被暂停、停止、关闭或重建。
	audioInst.mu.Lock()
	defer audioInst.mu.Unlock()
	if !audioInst.playing {
		t.Fatalf("audio instance stopped playing during video mode switches")
	}
	if audioInst.closeCalls != 0 || audioInst.stopCalls != 0 || audioInst.pauseCalls != 0 {
		t.Fatalf("expected 0 audio interruptions, got close=%d stop=%d pause=%d",
			audioInst.closeCalls, audioInst.stopCalls, audioInst.pauseCalls)
	}
	if audioEng.openURLCalls.Load() != 0 {
		t.Fatalf("expected 0 audio stream reopens, got %d", audioEng.openURLCalls.Load())
	}

	// 验证 MV 模式下调节音量、拖动进度仍直接作用在音频主实例上。
	audioInst.mu.Unlock()
	c.SetVolume(0.4)
	c.Seek(65 * time.Second)
	audioInst.mu.Lock()
	if audioInst.vol != 0.4 {
		t.Fatalf("expected audio volume 0.4 in MV mode, got %v", audioInst.vol)
	}
	if audioInst.pos != 65*time.Second {
		t.Fatalf("expected audio position 65s in MV mode, got %v", audioInst.pos)
	}
}

func TestComputeVideoSyncZones(t *testing.T) {
	// 1. 死区内（±45ms）：不 Seek，恢复标准倍速。
	act := computeVideoSync(10*time.Second, 10*time.Second-20*time.Millisecond, true, true, false, false, 1.0, 1.05, 2*time.Second, 500*time.Millisecond)
	if act.shouldSeek || !act.shouldRate || act.targetRate != 1.0 {
		t.Fatalf("deadband should restore nominal rate 1.0 without seeking, got %+v", act)
	}

	// 2. 视频落后 200ms：平滑加速追赶（1.05x），不硬跳。
	act = computeVideoSync(10*time.Second, 9800*time.Millisecond, true, true, false, false, 1.0, 1.0, 2*time.Second, 500*time.Millisecond)
	if act.shouldSeek || !act.shouldRate || act.targetRate <= 1.03 || act.targetRate >= 1.07 {
		t.Fatalf("expected gentle speed-up ~1.05x for 200ms lag, got %+v", act)
	}

	// 3. 视频超前 200ms（1.5x 倍速下）：按基础倍速平滑减速。
	act = computeVideoSync(10*time.Second, 10200*time.Millisecond, true, true, false, false, 1.5, 1.5, 2*time.Second, 500*time.Millisecond)
	if act.shouldSeek || !act.shouldRate || act.targetRate >= 1.5 {
		t.Fatalf("expected gentle slow-down below 1.5x when video leads, got %+v", act)
	}

	// 4. 偏差超过 450ms 且过冷却期：硬跳到音频实时进度 + 50ms 提前量。
	act = computeVideoSync(20*time.Second, 19*time.Second, true, true, false, false, 1.0, 1.05, 2*time.Second, 500*time.Millisecond)
	if !act.shouldSeek || act.seekTarget != 20*time.Second+videoSyncSeekLead {
		t.Fatalf("expected hard seek to %v, got %+v", 20*time.Second+videoSyncSeekLead, act)
	}

	// 5. 刚 Seek 完处于冷却期：不得频繁重复 Seek。
	act = computeVideoSync(20*time.Second, 19*time.Second, true, true, false, false, 1.0, 1.0, 300*time.Millisecond, 500*time.Millisecond)
	if act.shouldSeek {
		t.Fatalf("expected seek cooldown to prevent repeated seeks, got %+v", act)
	}

	// 6. 暂停状态下用户拖动进度条：静帧对齐到音频位置。
	act = computeVideoSync(35*time.Second, 10*time.Second, false, true, false, false, 1.0, 1.0, 2*time.Second, 500*time.Millisecond)
	if !act.wantPause || !act.shouldSeek || act.seekTarget != 35*time.Second {
		t.Fatalf("expected pause + seek to 35s when paused and scrubbed, got %+v", act)
	}

	// 7. 视频略早于音频结束：保持定格尾帧不循环；若用户回拖则恢复播放。
	act = computeVideoSync(180*time.Second, 179800*time.Millisecond, true, false, false, true, 1.0, 1.0, 2*time.Second, 500*time.Millisecond)
	if act.wantPlay || act.shouldSeek {
		t.Fatalf("expected video to hold final frame near track end, got %+v", act)
	}
	act = computeVideoSync(120*time.Second, 180*time.Second, true, false, false, true, 1.0, 1.0, 2*time.Second, 500*time.Millisecond)
	if !act.shouldSeek || !act.wantPlay {
		t.Fatalf("expected backward seek after video end to resume sync, got %+v", act)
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
