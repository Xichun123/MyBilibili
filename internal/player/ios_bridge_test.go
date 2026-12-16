package player

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/dashhls"
)

type fakeIOSEngine struct {
	mu          sync.Mutex
	openErr     error
	openedURLs  []string
	playCount   int
	pauseCount  int
	stopCount   int
	lastSeek    time.Duration
	lastVolume  float64
	lastSpeed   float64
	state       iosPlaybackSnapshot
	metaTitle   string
	metaPlaying bool
	metaPos     time.Duration
	metaRate    float64
	cleared     int
	cmdCB       func(cmd iosMediaCommand, pos time.Duration)
	endCB       func()
}

type noopCloser struct{ fn func() }

func (n noopCloser) Close() error {
	if n.fn != nil {
		n.fn()
	}
	return nil
}

func (f *fakeIOSEngine) OpenURL(url string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.openErr != nil {
		return f.openErr
	}
	f.openedURLs = append(f.openedURLs, url)
	// 模拟原生 AVPlayer 替换 item 后瞬间重置状态快照。
	f.state = iosPlaybackSnapshot{Buffering: true}
	return nil
}
func (f *fakeIOSEngine) Play() {
	f.mu.Lock()
	f.playCount++
	f.state.Playing = true
	f.state.Buffering = false
	f.mu.Unlock()
}
func (f *fakeIOSEngine) Pause() {
	f.mu.Lock()
	f.pauseCount++
	f.state.Playing = false
	f.mu.Unlock()
}
func (f *fakeIOSEngine) Stop() {
	f.mu.Lock()
	f.stopCount++
	f.state = iosPlaybackSnapshot{}
	f.mu.Unlock()
}
func (f *fakeIOSEngine) Seek(d time.Duration) {
	f.mu.Lock()
	f.lastSeek = d
	f.state.PositionMs = d.Milliseconds()
	f.mu.Unlock()
}
func (f *fakeIOSEngine) SetVolume(v float64) {
	f.mu.Lock()
	f.lastVolume = v
	f.mu.Unlock()
}
func (f *fakeIOSEngine) SetSpeed(s float64) {
	f.mu.Lock()
	f.lastSpeed = s
	f.mu.Unlock()
}
func (f *fakeIOSEngine) State() iosPlaybackSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}
func (f *fakeIOSEngine) UpdateMetadata(title, artist, album string, artwork []byte, duration, position time.Duration, rate float64, playing bool) {
	f.mu.Lock()
	f.metaTitle = title
	f.metaPlaying = playing
	f.metaPos = position
	f.metaRate = rate
	f.mu.Unlock()
}
func (f *fakeIOSEngine) UpdatePlayback(playing bool, position time.Duration, rate float64) {
	f.mu.Lock()
	f.metaPlaying = playing
	f.metaPos = position
	f.metaRate = rate
	f.mu.Unlock()
}
func (f *fakeIOSEngine) ClearMetadata() {
	f.mu.Lock()
	f.cleared++
	f.mu.Unlock()
}
func (f *fakeIOSEngine) OnCommand(cb func(cmd iosMediaCommand, position time.Duration)) io.Closer {
	f.mu.Lock()
	f.cmdCB = cb
	f.mu.Unlock()
	return noopCloser{fn: func() {
		f.mu.Lock()
		f.cmdCB = nil
		f.mu.Unlock()
	}}
}
func (f *fakeIOSEngine) OnEnded(cb func()) io.Closer {
	f.mu.Lock()
	f.endCB = cb
	f.mu.Unlock()
	return noopCloser{fn: func() {
		f.mu.Lock()
		f.endCB = nil
		f.mu.Unlock()
	}}
}

type fakeIOSVideoView struct {
	mu     sync.Mutex
	url    string
	muted  bool
	vol    float64
	rate   float64
	seek   time.Duration
	state  iosVideoSnapshot
	closed bool
}

func (v *fakeIOSVideoView) NativeView() uintptr { return 0x1234 }
func (v *fakeIOSVideoView) OpenURL(url string) error {
	v.mu.Lock()
	v.url = url
	v.mu.Unlock()
	return nil
}
func (v *fakeIOSVideoView) Play() {
	v.mu.Lock()
	v.state.Playing = true
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) Pause() {
	v.mu.Lock()
	v.state.Playing = false
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) Seek(d time.Duration) {
	v.mu.Lock()
	v.seek = d
	v.state.PositionMs = d.Milliseconds()
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) SetRate(r float64) {
	v.mu.Lock()
	v.rate = r
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) SetMuted(m bool) {
	v.mu.Lock()
	v.muted = m
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) SetVolume(vol float64) {
	v.mu.Lock()
	v.vol = vol
	v.mu.Unlock()
}
func (v *fakeIOSVideoView) State() iosVideoSnapshot {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.state
}
func (v *fakeIOSVideoView) Close() {
	v.mu.Lock()
	v.closed = true
	v.mu.Unlock()
}

func makeTestFMP4(segPayload []byte) []byte {
	ftyp := make([]byte, 24)
	binary.BigEndian.PutUint32(ftyp[0:4], uint32(len(ftyp)))
	copy(ftyp[4:8], "ftyp")
	copy(ftyp[8:12], "iso5")

	moov := make([]byte, 32)
	binary.BigEndian.PutUint32(moov[0:4], uint32(len(moov)))
	copy(moov[4:8], "moov")

	sidx := make([]byte, 32+12)
	binary.BigEndian.PutUint32(sidx[0:4], uint32(len(sidx)))
	copy(sidx[4:8], "sidx")
	binary.BigEndian.PutUint32(sidx[12:16], 1)
	binary.BigEndian.PutUint32(sidx[16:20], 1000)
	binary.BigEndian.PutUint16(sidx[30:32], 1)
	binary.BigEndian.PutUint32(sidx[32:36], uint32(len(segPayload)))
	binary.BigEndian.PutUint32(sidx[36:40], 5000)

	var out []byte
	out = append(out, ftyp...)
	out = append(out, moov...)
	out = append(out, sidx...)
	out = append(out, segPayload...)
	return out
}

func TestIOSBackendAudioHLSQualitySwitchAndOffline(t *testing.T) {
	fmp4 := makeTestFMP4(bytes.Repeat([]byte{0x5A}, 1024))
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "audio.m4s", time.Now(), bytes.NewReader(fmp4))
	}))
	defer cdn.Close()

	hlsSrv, err := dashhls.NewServer(cdn.Client())
	if err != nil {
		t.Fatalf("dashhls.NewServer: %v", err)
	}
	defer hlsSrv.Close()

	eng := &fakeIOSEngine{}
	vid := &fakeIOSVideoView{state: iosVideoSnapshot{Ready: true, PositionMs: 12000, DurationMs: 240000}}
	ab, vo, sm := newIOSBackends(eng, func() (iosVideoViewClient, error) { return vid, nil }, hlsSrv, true)

	// 1. 在线曲目应通过虚拟 HLS 端点打开，且切换音质时旧实例冻结进度不归零。
	inst1, err := ab.OpenURL(context.Background(), cdn.Client(), []string{cdn.URL + "/track.m4s"}, nil, nil, "")
	if err != nil {
		t.Fatalf("OpenURL #1: %v", err)
	}
	if len(eng.openedURLs) != 1 || !strings.HasSuffix(eng.openedURLs[0], "/index.m3u8") {
		t.Fatalf("expected virtual HLS URL for iOS, got %v", eng.openedURLs)
	}
	inst1.Play()
	eng.mu.Lock()
	eng.state.Playing = true
	eng.state.PositionMs = 42300
	eng.state.DurationMs = 180000
	eng.mu.Unlock()

	// 模拟切音质：先 OpenURL #2（替换底层 AVPlayer item），再读取旧实例位置并关闭旧实例。
	inst2, err := ab.OpenURL(context.Background(), cdn.Client(), []string{cdn.URL + "/track_hi.m4s"}, nil, nil, "")
	if err != nil {
		t.Fatalf("OpenURL #2: %v", err)
	}
	if got := inst1.Position(); got != 42300*time.Millisecond {
		t.Fatalf("expected frozen pre-switch position 42.3s, got %v", got)
	}
	if !inst1.Playing() {
		t.Fatalf("expected frozen pre-switch playing=true")
	}
	// 关闭旧实例不应误停正在准备的新实例。
	inst1.Close()
	if eng.stopCount != 0 {
		t.Fatalf("closing superseded instance must not stop active engine, stopCount=%d", eng.stopCount)
	}
	// 关闭当前活跃实例应停止引擎并清理 HLS 端点。
	inst2.Close()
	if eng.stopCount != 1 {
		t.Fatalf("closing active instance should stop engine once, stopCount=%d", eng.stopCount)
	}

	// 2. 离线 .m4s 文件应同样走本地回环虚拟 HLS，规避 iOS AVURLAsset 对 .m4s 扩展名的拒绝。
	tmpFile := filepath.Join(t.TempDir(), "BV1TEST_1.m4s")
	if err := os.WriteFile(tmpFile, fmp4, 0o600); err != nil {
		t.Fatalf("write offline m4s: %v", err)
	}
	f, err := os.Open(tmpFile)
	if err != nil {
		t.Fatalf("open offline m4s: %v", err)
	}
	offInst, err := ab.OpenFile(f)
	if err != nil {
		t.Fatalf("OpenFile offline m4s: %v", err)
	}
	lastURL := eng.openedURLs[len(eng.openedURLs)-1]
	if !strings.HasSuffix(lastURL, "/index.m3u8") {
		t.Fatalf("expected offline .m4s to open via local virtual HLS, got %q", lastURL)
	}
	resp, err := http.Get(lastURL)
	if err != nil {
		t.Fatalf("GET offline HLS: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "#EXT-X-MAP") {
		t.Fatalf("unexpected offline HLS playlist (%d): %s", resp.StatusCode, string(body))
	}
	offInst.Close()

	// 3. 系统锁屏播控与远程命令映射。
	sm.Update("晴天", "周杰伦", "叶惠美", []byte{1, 2, 3}, 4*time.Minute, 30*time.Second, 1.25, true)
	if eng.metaTitle != "晴天" || !eng.metaPlaying || eng.metaRate != 1.25 {
		t.Fatalf("unexpected metadata sync: title=%q playing=%v rate=%v", eng.metaTitle, eng.metaPlaying, eng.metaRate)
	}
	sm.UpdatePlayback(false, 45*time.Second)
	if eng.metaPlaying || eng.metaPos != 45*time.Second || eng.metaRate != 1.25 {
		t.Fatalf("unexpected playback sync: playing=%v pos=%v rate=%v", eng.metaPlaying, eng.metaPos, eng.metaRate)
	}
	cmdCh := make(chan struct {
		cmd mygo.MediaCommand
		pos time.Duration
	}, 4)
	offCmd := sm.OnCommand(func(cmd mygo.MediaCommand, pos time.Duration) {
		cmdCh <- struct {
			cmd mygo.MediaCommand
			pos time.Duration
		}{cmd, pos}
	})
	defer offCmd()

	eng.mu.Lock()
	eng.state.Playing = true
	cb := eng.cmdCB
	eng.mu.Unlock()
	cb(iosCmdTogglePlayPause, 0)
	cb(iosCmdSeek, 90*time.Second)

	got1 := <-cmdCh
	got2 := <-cmdCh
	seen := map[mygo.MediaCommand]time.Duration{got1.cmd: got1.pos, got2.cmd: got2.pos}
	if _, ok := seen[mygo.MediaPause]; !ok {
		t.Fatalf("expected toggle while playing -> MediaPause, got %+v", seen)
	}
	if pos, ok := seen[mygo.MediaSeek]; !ok || pos != 90*time.Second {
		t.Fatalf("expected MediaSeek 90s, got %+v", seen)
	}
	sm.Clear()
	if eng.cleared != 1 {
		t.Fatalf("expected ClearMetadata once, got %d", eng.cleared)
	}

	// 4. 视频画轨代理。
	vi, err := vo.OpenURL("http://127.0.0.1:9999/v/s1/master.m3u8")
	if err != nil {
		t.Fatalf("VideoOpener.OpenURL: %v", err)
	}
	vi.SetMuted(true)
	vi.SetRate(1.05)
	vi.Play()
	if !vi.Ready() || !vi.Playing() || vi.Position() != 12*time.Second || vi.Duration() != 240*time.Second {
		t.Fatalf("unexpected video state: ready=%v playing=%v pos=%v dur=%v", vi.Ready(), vi.Playing(), vi.Position(), vi.Duration())
	}
	vi.Close()
	if !vid.closed {
		t.Fatalf("expected underlying iOS video view closed")
	}
}

func TestIOSBackendFailedOpenDoesNotFreezeOldAndFrozenShortCircuitsControls(t *testing.T) {
	fmp4 := makeTestFMP4(bytes.Repeat([]byte{0x5A}, 1024))
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "audio.m4s", time.Now(), bytes.NewReader(fmp4))
	}))
	defer cdn.Close()

	hlsSrv, err := dashhls.NewServer(cdn.Client())
	if err != nil {
		t.Fatalf("dashhls.NewServer: %v", err)
	}
	defer hlsSrv.Close()

	eng := &fakeIOSEngine{}
	ab, _, _ := newIOSBackends(eng, nil, hlsSrv, false)

	inst1, err := ab.OpenURL(context.Background(), cdn.Client(), []string{cdn.URL + "/a1.m4s"}, nil, nil, "")
	if err != nil {
		t.Fatalf("OpenURL #1: %v", err)
	}
	inst1.Play()
	eng.mu.Lock()
	eng.state.Playing = true
	eng.state.PositionMs = 10000
	eng.openErr = errors.New("avplayer open failed")
	eng.mu.Unlock()

	// Failed OpenURL #2 must leave inst1 live (not frozen).
	if _, err := ab.OpenURL(context.Background(), cdn.Client(), []string{cdn.URL + "/a2.m4s"}, nil, nil, ""); err == nil {
		t.Fatalf("expected OpenURL #2 error")
	}
	eng.mu.Lock()
	eng.state.PositionMs = 25000
	eng.openErr = nil
	eng.mu.Unlock()
	if got := inst1.Position(); got != 25000*time.Millisecond {
		t.Fatalf("inst1 should remain live after failed OpenURL #2, got pos=%v want 25s", got)
	}

	// Successful OpenURL #2 freezes inst1; controls on inst1 before Close() must short-circuit.
	inst2, err := ab.OpenURL(context.Background(), cdn.Client(), []string{cdn.URL + "/a2.m4s"}, nil, nil, "")
	if err != nil {
		t.Fatalf("OpenURL #2 retry: %v", err)
	}
	inst2.Play()
	inst2.SetVolume(0.75)
	inst2.SetSpeed(1.25)
	inst2.Seek(12 * time.Second)

	eng.mu.Lock()
	playBefore := eng.playCount
	pauseBefore := eng.pauseCount
	stopBefore := eng.stopCount
	eng.mu.Unlock()

	inst1.Play()
	inst1.Pause()
	inst1.Stop()
	inst1.Seek(99 * time.Second)
	inst1.SetVolume(0.1)
	inst1.SetSpeed(2.0)

	eng.mu.Lock()
	mutated := eng.playCount != playBefore || eng.pauseCount != pauseBefore || eng.stopCount != stopBefore ||
		eng.lastSeek != 12*time.Second || eng.lastVolume != 0.75 || eng.lastSpeed != 1.25
	pNow, paNow, stNow, skNow, vNow, spNow := eng.playCount, eng.pauseCount, eng.stopCount, eng.lastSeek, eng.lastVolume, eng.lastSpeed
	eng.mu.Unlock()
	if mutated {
		t.Fatalf("frozen inst1 mutated engine state: play=%d/%d pause=%d/%d stop=%d/%d seek=%v vol=%v speed=%v",
			pNow, playBefore, paNow, pauseBefore, stNow, stopBefore, skNow, vNow, spNow)
	}
	inst1.Close()
	inst2.Close()
}
