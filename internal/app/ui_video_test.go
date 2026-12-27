package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/dashhls"
	"mybilibili/internal/player"
)

type testFakeAudioInst struct {
	mu      sync.Mutex
	playing bool
	pos     time.Duration
	dur     time.Duration
}

func (f *testFakeAudioInst) Play()                   { f.mu.Lock(); f.playing = true; f.mu.Unlock() }
func (f *testFakeAudioInst) Pause()                  { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *testFakeAudioInst) Stop()                   { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *testFakeAudioInst) Close()                  { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *testFakeAudioInst) Playing() bool           { f.mu.Lock(); defer f.mu.Unlock(); return f.playing }
func (f *testFakeAudioInst) Position() time.Duration { f.mu.Lock(); defer f.mu.Unlock(); return f.pos }
func (f *testFakeAudioInst) Duration() time.Duration { f.mu.Lock(); defer f.mu.Unlock(); return f.dur }
func (f *testFakeAudioInst) Seek(d time.Duration)    { f.mu.Lock(); f.pos = d; f.mu.Unlock() }
func (f *testFakeAudioInst) SetVolume(float64)       {}
func (f *testFakeAudioInst) SetSpeed(float64)        {}
func (f *testFakeAudioInst) OnEnd(func()) func()     { return func() {} }
func (f *testFakeAudioInst) advance(d time.Duration) { f.mu.Lock(); f.pos += d; f.mu.Unlock() }

type testFakeAudioBackend struct{ inst *testFakeAudioInst }

func (b *testFakeAudioBackend) OpenURL(context.Context, *http.Client, []string, player.URLRefresher, *cache.Manager, string) (player.AudioInstance, error) {
	return b.inst, nil
}
func (b *testFakeAudioBackend) OpenFile(*os.File) (player.AudioInstance, error) { return b.inst, nil }

type testFakeVideoInst struct {
	mu        sync.Mutex
	ready     bool
	buffering bool
	playing   bool
	ended     bool
	closed    bool
	pos       time.Duration
	dur       time.Duration
	err       error
	seekCalls int
	statusSig *ui.Signal[int]
}

func (v *testFakeVideoInst) Render() ui.Element {
	return ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill))
}
func (v *testFakeVideoInst) Play()             { v.mu.Lock(); v.playing = true; v.mu.Unlock() }
func (v *testFakeVideoInst) Pause()            { v.mu.Lock(); v.playing = false; v.mu.Unlock() }
func (v *testFakeVideoInst) Close()            { v.mu.Lock(); v.playing = false; v.closed = true; v.mu.Unlock() }
func (v *testFakeVideoInst) SetMuted(bool)     {}
func (v *testFakeVideoInst) SetVolume(float64) {}
func (v *testFakeVideoInst) SetRate(float64)   {}
func (v *testFakeVideoInst) Seek(d time.Duration) {
	v.mu.Lock()
	v.pos = d
	v.seekCalls++
	v.mu.Unlock()
}
func (v *testFakeVideoInst) Err() error {
	if v.statusSig != nil {
		v.statusSig.Get()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}
func (v *testFakeVideoInst) Ready() bool {
	if v.statusSig != nil {
		v.statusSig.Get()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.ready
}
func (v *testFakeVideoInst) Position() time.Duration { v.mu.Lock(); defer v.mu.Unlock(); return v.pos }
func (v *testFakeVideoInst) Duration() time.Duration { v.mu.Lock(); defer v.mu.Unlock(); return v.dur }
func (v *testFakeVideoInst) Buffering() bool {
	if v.statusSig != nil {
		v.statusSig.Get()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.buffering
}
func (v *testFakeVideoInst) Playing() bool { v.mu.Lock(); defer v.mu.Unlock(); return v.playing }
func (v *testFakeVideoInst) Ended() bool   { v.mu.Lock(); defer v.mu.Unlock(); return v.ended }

type testFakeVideoOpener struct {
	mu     sync.Mutex
	inst   *testFakeVideoInst
	opened int
}

func (o *testFakeVideoOpener) OpenURL(string) (player.VideoInstance, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened++
	return o.inst, nil
}

type rewriteHostRT struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt *rewriteHostRT) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = rt.target.Scheme
	clone.URL.Host = rt.target.Host
	clone.Host = rt.target.Host
	return rt.base.RoundTrip(clone)
}

func newFakeBiliAndHLS(t *testing.T) (*bilibili.Client, *dashhls.Server, bilibili.Track) {
	t.Helper()
	videoPayload := bytes.Repeat([]byte{0x00, 0x01, 0x02, 0x03}, 4096)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/x/web-interface/nav":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"isLogin":false,"wbi_img":{"img_url":"https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png","sub_url":"https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png"}}}`))
		case "/x/frontend/finger/spi":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"code":0,"data":{"b_3":"TESTBUVID3","b_4":"TESTBUVID4"}}`))
		case "/x/player/wbi/playurl", "/x/player/playurl":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(w, `{"code":0,"data":{"timelength":231000,"dash":{"duration":231,"video":[{"id":80,"baseUrl":"%s/video.m4s","bandwidth":2000000,"mimeType":"video/mp4","codecs":"avc1.640028","width":1920,"height":1080,"codecid":7}],"audio":[{"id":30280,"baseUrl":"%s/audio.m4s","bandwidth":192000,"mimeType":"audio/mp4","codecs":"mp4a.40.2"}]}}}`, srv.URL, srv.URL)
		case "/video.m4s", "/audio.m4s":
			rng := strings.TrimPrefix(r.Header.Get("Range"), "bytes=")
			parts := strings.Split(rng, "-")
			start, _ := strconv.ParseInt(parts[0], 10, 64)
			end := int64(len(videoPayload)) - 1
			if len(parts) == 2 && parts[1] != "" {
				if parsed, err := strconv.ParseInt(parts[1], 10, 64); err == nil && parsed < end {
					end = parsed
				}
			}
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(videoPayload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(videoPayload[start : end+1])
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	parsed, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("url.Parse: %v", err)
	}
	bili := bilibili.NewClient()
	bili.HTTPClient().Transport = &rewriteHostRT{target: parsed, base: srv.Client().Transport}
	hlsSrv, err := dashhls.NewServer(srv.Client())
	if err != nil {
		t.Fatalf("dashhls.NewServer: %v", err)
	}
	t.Cleanup(func() { _ = hlsSrv.Close() })

	return bili, hlsSrv, bilibili.Track{
		BVID:     "BV1TESTVIDEO1",
		CID:      10001,
		Title:    "001. 郁可唯 - 去有风的地方",
		Artist:   "发狂的音乐细胞",
		Duration: 231,
	}
}

func setupVideoTestApp(t *testing.T, width, height int, audioInst *testFakeAudioInst, videoInst *testFakeVideoInst) (*App, *player.Controller, *testFakeVideoOpener, *ui.Tester, bilibili.Track) {
	t.Helper()
	bili, hlsSrv, track := newFakeBiliAndHLS(t)
	opener := &testFakeVideoOpener{inst: videoInst}

	a := newTestApp(t)
	a.player.Close()
	a.hls = hlsSrv
	ctrl := player.NewController(bili, hlsSrv, &testFakeAudioBackend{inst: audioInst}, opener, player.NewDesktopSystemMedia(false))
	ctrl.SetCallbacks(a.onPlayerChanged, nil)
	a.player = ctrl
	a.trayPlayer = ctrl

	tt := ui.NewTester(a.View, float32(width), float32(height))
	tt.Frame()

	ctrl.PlaySingle(track)
	waitCondition(t, 3*time.Second, func() bool {
		tt.Frame()
		snap := ctrl.Snapshot()
		return !snap.Loading && snap.Track != nil
	})
	return a, ctrl, opener, tt, track
}

func waitVideoOpened(t *testing.T, opener *testFakeVideoOpener, tt *ui.Tester) {
	t.Helper()
	waitCondition(t, 3*time.Second, func() bool {
		tt.Frame()
		opener.mu.Lock()
		defer opener.mu.Unlock()
		return opener.opened > 0
	})
}

func TestVideoModeSwitchClearsCurtainAndSyncsDrift(t *testing.T) {
	for _, tc := range []struct {
		name           string
		width, height  int
		mode           player.VideoMode
		withStatusSig  bool
		initialAudioAt time.Duration
		initialVideoAt time.Duration
	}{
		{name: "DesktopTheater_SignalBacked", width: 1220, height: 780, mode: player.VideoTheater, withStatusSig: true, initialAudioAt: 89 * time.Second, initialVideoAt: 0},
		{name: "MobileFullScreen_Polling", width: 412, height: 892, mode: player.VideoFullScreen, withStatusSig: false, initialAudioAt: 50 * time.Second, initialVideoAt: 50 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			audioInst := &testFakeAudioInst{playing: true, pos: tc.initialAudioAt, dur: 231 * time.Second}
			videoInst := &testFakeVideoInst{pos: tc.initialVideoAt, dur: 231 * time.Second}
			if tc.withStatusSig {
				videoInst.statusSig = ui.NewSignal(0)
			}
			a, ctrl, opener, tt, _ := setupVideoTestApp(t, tc.width, tc.height, audioInst, videoInst)
			audioInst.Seek(tc.initialAudioAt)

			a.setVideoModeWithWindow(tc.mode)
			waitVideoOpened(t, opener, tt)

			if !tt.HasText("正在加载原视频画面…") {
				t.Fatalf("expected loading curtain before video ready, texts=%q", tt.Texts())
			}

			// 底层解码出首帧变为 Ready 后暗幕撤去，且纯音频持续播放不中断
			videoInst.mu.Lock()
			videoInst.ready = true
			videoInst.playing = true
			videoInst.mu.Unlock()
			if videoInst.statusSig != nil {
				bumpSig(videoInst.statusSig)
			}
			for range 20 {
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
			}

			snap := ctrl.Snapshot()
			if !snap.VideoReady || !snap.Playing || tt.HasText("正在加载原视频画面…") {
				t.Fatalf("expected ready video, continuous audio, and cleared curtain; snap=%+v", snap)
			}

			// 音频推进产生 2s 漂移后，playTick 驱动 SyncVideoOnMainThread 调用 Seek 纠偏
			audioInst.advance(2 * time.Second)
			for range 8 {
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
			}
			videoInst.mu.Lock()
			seeks := videoInst.seekCalls
			videoInst.mu.Unlock()
			if seeks == 0 {
				t.Fatalf("expected playTick sync to correct 2s audio/video drift via Seek")
			}
			assertCleanReactivity(t, tt)
		})
	}
}

func TestVideoErrorFallsBackToAudioWithoutHangingCurtain(t *testing.T) {
	audioInst := &testFakeAudioInst{playing: true, pos: 30 * time.Second, dur: 231 * time.Second}
	videoInst := &testFakeVideoInst{pos: 30 * time.Second, dur: 231 * time.Second, statusSig: ui.NewSignal(0)}
	a, ctrl, opener, tt, _ := setupVideoTestApp(t, 1220, 780, audioInst, videoInst)

	a.setVideoModeWithWindow(player.VideoTheater)
	waitVideoOpened(t, opener, tt)

	videoInst.mu.Lock()
	videoInst.err = errors.New("avfoundation decode error")
	videoInst.mu.Unlock()
	bumpSig(videoInst.statusSig)

	for range 6 {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}

	snap := ctrl.Snapshot()
	if snap.VideoMode != player.VideoOff || !snap.Playing || tt.HasText("正在加载原视频画面…") {
		t.Fatalf("expected fallback to continuous pure audio without hanging curtain, snap=%+v", snap)
	}
	videoInst.mu.Lock()
	closed := videoInst.closed
	videoInst.mu.Unlock()
	if !closed {
		t.Fatalf("expected failed video instance closed")
	}
	assertCleanReactivity(t, tt)
}
