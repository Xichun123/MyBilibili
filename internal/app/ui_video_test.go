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
	"path/filepath"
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

type testFakeAudioBackend struct {
	inst *testFakeAudioInst
}

func (b *testFakeAudioBackend) OpenURL(context.Context, *http.Client, []string, player.URLRefresher, *cache.Manager, string) (player.AudioInstance, error) {
	return b.inst, nil
}
func (b *testFakeAudioBackend) OpenFile(*os.File) (player.AudioInstance, error) { return b.inst, nil }

type testFakeVideoInst struct {
	mu        sync.Mutex
	colorHex  string
	ready     bool
	buffering bool
	playing   bool
	ended     bool
	closed    bool
	pos       time.Duration
	dur       time.Duration
	err       error
	seekCalls int
	lastSeek  time.Duration
	rateCalls int
	lastRate  float64
	statusSig *ui.Signal[int] // 可选模拟桌面端 ui.VideoPlayer 内部信号
}

func (v *testFakeVideoInst) Render() ui.Element {
	hex := v.colorHex
	if hex == "" {
		hex = "#1E90FF"
	}
	return ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex(hex)))
}
func (v *testFakeVideoInst) Play()            { v.mu.Lock(); v.playing = true; v.mu.Unlock() }
func (v *testFakeVideoInst) Pause()           { v.mu.Lock(); v.playing = false; v.mu.Unlock() }
func (v *testFakeVideoInst) Close()           { v.mu.Lock(); v.playing = false; v.closed = true; v.mu.Unlock() }
func (v *testFakeVideoInst) SetMuted(bool)    {}
func (v *testFakeVideoInst) SetVolume(float64) {}
func (v *testFakeVideoInst) SetRate(r float64) {
	v.mu.Lock()
	v.rateCalls++
	v.lastRate = r
	v.mu.Unlock()
}
func (v *testFakeVideoInst) Seek(d time.Duration) {
	v.mu.Lock()
	v.pos = d
	v.seekCalls++
	v.lastSeek = d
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
func (v *testFakeVideoInst) Position() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.pos
}
func (v *testFakeVideoInst) Duration() time.Duration {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.dur
}
func (v *testFakeVideoInst) Buffering() bool {
	if v.statusSig != nil {
		v.statusSig.Get()
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.buffering
}
func (v *testFakeVideoInst) Playing() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.playing
}
func (v *testFakeVideoInst) Ended() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.ended
}

type testFakeVideoOpener struct {
	mu      sync.Mutex
	inst    *testFakeVideoInst
	opened  int
	lastURL string
}

func (o *testFakeVideoOpener) OpenURL(url string) (player.VideoInstance, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened++
	o.lastURL = url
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
			chunk := videoPayload[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(videoPayload)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(chunk)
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

	track := bilibili.Track{
		BVID:     "BV1TESTVIDEO1",
		CID:      10001,
		Title:    "001. 郁可唯 - 去有风的地方",
		Artist:   "发狂的音乐细胞",
		Duration: 231,
	}
	return bili, hlsSrv, track
}

func setupVideoTestApp(t *testing.T, width, height int, audioInst *testFakeAudioInst, videoInst *testFakeVideoInst) (*App, *player.Controller, *testFakeVideoOpener, *ui.Tester, bilibili.Track) {
	t.Helper()
	bili, hlsSrv, track := newFakeBiliAndHLS(t)
	opener := &testFakeVideoOpener{inst: videoInst}

	tmp := t.TempDir()
	a, err := New(Options{
		StatePath:       filepath.Join(tmp, "state.json"),
		CacheDir:        filepath.Join(tmp, "cache"),
		Headless:        true,
		SkipAutoRefresh: true,
	})
	if err != nil {
		t.Fatalf("app.New: %v", err)
	}
	t.Cleanup(func() { a.Close() })

	a.player.Close()
	a.hls = hlsSrv
	ctrl := player.NewController(bili, hlsSrv, &testFakeAudioBackend{inst: audioInst}, opener, player.NewDesktopSystemMedia(false))
	ctrl.SetCallbacks(a.onPlayerChanged, nil)
	a.player = ctrl
	a.trayPlayer = ctrl

	tt := ui.NewTester(a.View, float32(width), float32(height))
	tt.Frame()

	ctrl.PlaySingle(track)
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		snap := ctrl.Snapshot()
		if !snap.Loading && snap.Track != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	return a, ctrl, opener, tt, track
}

func waitVideoOpened(t *testing.T, opener *testFakeVideoOpener, tt *ui.Tester, ctrl *player.Controller) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		opener.mu.Lock()
		opened := opener.opened
		opener.mu.Unlock()
		if opened > 0 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("video opener was never called; snap=%+v", ctrl.Snapshot())
}

func TestVideoStageClearsLoadingCurtainWhenVideoBecomesReady(t *testing.T) {
	for _, tc := range []struct {
		name           string
		width, height  int
		mode           player.VideoMode
		curtainText    string
		withStatusSig  bool
		initialAudioAt time.Duration
		initialVideoAt time.Duration
		checkCenterPx  bool
	}{
		{
			name:           "DesktopTheater_SignalBacked_At89s",
			width:          1220,
			height:         780,
			mode:           player.VideoTheater,
			curtainText:    "正在加载原视频画面…",
			withStatusSig:  true,
			initialAudioAt: 89 * time.Second,
			initialVideoAt: 89 * time.Second,
			checkCenterPx:  true,
		},
		{
			name:           "DesktopTheater_SignalBacked_NeedsSeekFrom0To89s",
			width:          1220,
			height:         780,
			mode:           player.VideoTheater,
			curtainText:    "正在加载原视频画面…",
			withStatusSig:  true,
			initialAudioAt: 89 * time.Second,
			initialVideoAt: 0,
			checkCenterPx:  true,
		},
		{
			name:           "DesktopTheater_NonSignalPolling",
			width:          1220,
			height:         780,
			mode:           player.VideoTheater,
			curtainText:    "正在加载原视频画面…",
			withStatusSig:  false,
			initialAudioAt: 89 * time.Second,
			initialVideoAt: 89 * time.Second,
			checkCenterPx:  true,
		},
		{
			name:           "DesktopCover_SignalBacked",
			width:          1220,
			height:         780,
			mode:           player.VideoCover,
			curtainText:    "正在同步原视频画面…",
			withStatusSig:  true,
			initialAudioAt: 35 * time.Second,
			initialVideoAt: 35 * time.Second,
		},
		{
			name:           "MobileFullScreen_NonSignalPolling",
			width:          412,
			height:         892,
			mode:           player.VideoFullScreen,
			curtainText:    "正在加载原视频画面…",
			withStatusSig:  false,
			initialAudioAt: 50 * time.Second,
			initialVideoAt: 50 * time.Second,
			checkCenterPx:  true,
		},
		{
			name:           "MobileCover_NonSignalPolling",
			width:          412,
			height:         892,
			mode:           player.VideoCover,
			curtainText:    "正在同步原视频画面…",
			withStatusSig:  false,
			initialAudioAt: 50 * time.Second,
			initialVideoAt: 50 * time.Second,
		},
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
			waitVideoOpened(t, opener, tt, ctrl)

			if !tt.HasText(tc.curtainText) {
				t.Fatalf("expected loading curtain %q before video ready, texts=%q", tc.curtainText, tt.Texts())
			}

			// 异步模拟底层视频解码出首帧变为 Ready
			videoInst.mu.Lock()
			videoInst.ready = true
			videoInst.playing = true
			videoInst.mu.Unlock()
			if videoInst.statusSig != nil {
				bumpSig(videoInst.statusSig)
			}

			for i := 0; i < 20; i++ {
				tt.Advance(100 * time.Millisecond)
				tt.Frame()
			}

			snap := ctrl.Snapshot()
			if !snap.VideoReady {
				t.Fatalf("expected snapshot.VideoReady=true after video became ready, got %+v", snap)
			}
			if tt.HasText(tc.curtainText) {
				t.Fatalf("loading curtain %q still stuck on screen! snap.VideoReady=%v texts=%q", tc.curtainText, snap.VideoReady, tt.Texts())
			}
			if tc.checkCenterPx {
				px := tt.Image().RGBAAt(tc.width/2, tc.height/2)
				if px.B < 180 {
					t.Fatalf("expected video pixels at center (%d,%d), got RGBA=%+v", tc.width/2, tc.height/2, px)
				}
			}

			// 验证播放中持续推进音频时钟时，playTick 能驱动 SyncVideoOnMainThread 纠正音画漂移。
			audioInst.advance(2 * time.Second)
			for i := 0; i < 8; i++ {
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
			}
			videoInst.mu.Lock()
			seeksAfterDrift := videoInst.seekCalls
			videoInst.mu.Unlock()
			if seeksAfterDrift == 0 {
				t.Fatalf("expected continuous playTick sync to correct 2s audio drift via video Seek")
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
	waitVideoOpened(t, opener, tt, ctrl)

	videoInst.mu.Lock()
	videoInst.err = errors.New("avfoundation decode error")
	videoInst.mu.Unlock()
	bumpSig(videoInst.statusSig)

	for i := 0; i < 6; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}

	snap := ctrl.Snapshot()
	if snap.VideoMode != player.VideoOff {
		t.Fatalf("expected fallback to VideoOff on video error, got mode=%v", snap.VideoMode)
	}
	if !snap.Playing {
		t.Fatalf("expected pure audio playback to continue uninterrupted after video error")
	}
	if tt.HasText("正在加载原视频画面…") {
		t.Fatalf("expected loading curtain gone after error fallback, texts=%q", tt.Texts())
	}
	videoInst.mu.Lock()
	closed := videoInst.closed
	videoInst.mu.Unlock()
	if !closed {
		t.Fatalf("expected failed video instance to be closed")
	}
	assertCleanReactivity(t, tt)
}

func TestLiveMacOSDashHLSAndAVFoundation(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live macOS AVFoundation + dashhls probe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()

	client := bilibili.NewClient()
	var target bilibili.Track
	for _, kw := range []string{"发狂的音乐细胞 华语女声", "郁可唯 去有风的地方", "周杰伦 晴天 MV"} {
		tracks, err := client.SearchVideos(ctx, kw, 1)
		if err == nil && len(tracks) > 0 {
			target = tracks[0]
			break
		}
	}
	if target.BVID == "" {
		t.Fatalf("could not find any Bilibili track")
	}
	detail, err := client.VideoDetail(ctx, target.BVID)
	if err != nil {
		t.Fatalf("VideoDetail(%s): %v", target.BVID, err)
	}
	target.CID = detail.CID
	streams, err := client.PlayURL(ctx, target.BVID, target.CID)
	if err != nil || streams.BestVideo == nil {
		t.Fatalf("PlayURL(%s, %d): err=%v streams=%+v", target.BVID, target.CID, err, streams)
	}
	t.Logf("Track: %s (%s cid=%d) BestVideo: id=%d label=%s codec=%s %dx%d",
		target.Title, target.BVID, target.CID,
		streams.BestVideo.ID, streams.BestVideo.QualityLabel, streams.BestVideo.Codec,
		streams.BestVideo.Width, streams.BestVideo.Height)

	for _, tc := range []struct {
		name    string
		playing bool
		atPos   time.Duration
	}{
		{name: "Playing_At89s", playing: true, atPos: 89 * time.Second},
		{name: "Paused_At89s", playing: false, atPos: 89 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hlsSrv, err := dashhls.NewServer(client.HTTPClient())
			if err != nil {
				t.Fatalf("dashhls.NewServer: %v", err)
			}
			tmp := t.TempDir()
			a, err := New(Options{
				StatePath:       filepath.Join(tmp, "state.json"),
				CacheDir:        filepath.Join(tmp, "cache"),
				Headless:        true,
				SkipAutoRefresh: true,
			})
			if err != nil {
				_ = hlsSrv.Close()
				t.Fatalf("app.New: %v", err)
			}
			t.Cleanup(func() { a.Close() })

			audioInst := &testFakeAudioInst{playing: tc.playing, pos: tc.atPos, dur: time.Duration(streams.Duration) * time.Second}
			a.player.Close()
			a.hls = hlsSrv
			ctrl := player.NewController(client, hlsSrv, &testFakeAudioBackend{inst: audioInst}, player.DesktopVideoOpener{}, player.NewDesktopSystemMedia(false))
			ctrl.SetCallbacks(a.onPlayerChanged, nil)
			a.player = ctrl
			a.trayPlayer = ctrl

			tt := ui.NewTester(a.View, 960, 640)
			tt.Frame()

			ctrl.PlaySingle(target)
			deadline := time.Now().Add(10 * time.Second)
			for time.Now().Before(deadline) {
				tt.Frame()
				snap := ctrl.Snapshot()
				if !snap.Loading && snap.Track != nil {
					break
				}
				time.Sleep(30 * time.Millisecond)
			}
			audioInst.Seek(tc.atPos)
			if !tc.playing {
				ctrl.Pause()
				tt.Frame()
			}

			a.setVideoModeWithWindow(player.VideoTheater)

			deadline = time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				tt.Advance(50 * time.Millisecond)
				tt.Frame()
				snap := ctrl.Snapshot()
				if snap.VideoReady && !tt.HasText("正在加载原视频画面…") {
					// 抽样核验视频区域确实渲染出非背景黑幕的真实解码像素（避免暗幕撤去后仍全黑）
					img := tt.Image()
					nonBg := 0
					for y := 160; y < 480; y += 16 {
						for x := 160; x < 800; x += 16 {
							px := img.RGBAAt(x, y)
							if px.R > 16 || px.G > 16 || px.B > 16 {
								nonBg++
							}
						}
					}
					if nonBg < 10 {
						t.Fatalf("FullAppView (%s) curtain cleared but video frame looks blank/black (nonBg=%d)", tc.name, nonBg)
					}
					t.Logf("FullAppView (%s) READY & curtain cleared with real video pixels (nonBg=%d)! pos=%v", tc.name, nonBg, snap.Position)
					assertCleanReactivity(t, tt)
					return
				}
				time.Sleep(50 * time.Millisecond)
			}
			snap := ctrl.Snapshot()
			t.Fatalf("FullAppView (%s) STUCK! snap.VideoReady=%v snap.Buffering=%v snap.StatusText=%q snap.LastError=%q hasLoadingText=%v",
				tc.name, snap.VideoReady, snap.Buffering, snap.StatusText, snap.LastError, tt.HasText("正在加载原视频画面…"))
		})
	}
}
