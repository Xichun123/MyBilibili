package room

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/player"
	"mybilibili/internal/roomproto"
	"mybilibili/internal/roomserver"
)

type fakeAudioInstance struct {
	mu      sync.Mutex
	playing bool
	pos     time.Duration
	dur     time.Duration
	vol     float64
	speed   float64
	onEnd   func()
	seeks   int
}

func (f *fakeAudioInstance) Play()                  { f.mu.Lock(); f.playing = true; f.mu.Unlock() }
func (f *fakeAudioInstance) Pause()                 { f.mu.Lock(); f.playing = false; f.mu.Unlock() }
func (f *fakeAudioInstance) Stop()                  { f.mu.Lock(); f.playing = false; f.pos = 0; f.mu.Unlock() }
func (f *fakeAudioInstance) Close()                 {}
func (f *fakeAudioInstance) Playing() bool          { f.mu.Lock(); defer f.mu.Unlock(); return f.playing }
func (f *fakeAudioInstance) Position() time.Duration { f.mu.Lock(); defer f.mu.Unlock(); return f.pos }
func (f *fakeAudioInstance) Duration() time.Duration { f.mu.Lock(); defer f.mu.Unlock(); return f.dur }
func (f *fakeAudioInstance) Seek(d time.Duration)   { f.mu.Lock(); f.pos = d; f.seeks++; f.mu.Unlock() }
func (f *fakeAudioInstance) SetVolume(v float64)    { f.mu.Lock(); f.vol = v; f.mu.Unlock() }
func (f *fakeAudioInstance) SetSpeed(s float64)     { f.mu.Lock(); f.speed = s; f.mu.Unlock() }
func (f *fakeAudioInstance) OnEnd(fn func()) func() { f.mu.Lock(); f.onEnd = fn; f.mu.Unlock(); return func() {} }

type fakeAudioBackend struct {
	mu       sync.Mutex
	lastInst *fakeAudioInstance
}

func (b *fakeAudioBackend) OpenURL(ctx context.Context, _ *http.Client, _ []string, _ player.URLRefresher, _ *cache.Manager, _ string) (player.AudioInstance, error) {
	inst := &fakeAudioInstance{dur: 3 * time.Minute, speed: 1.0}
	b.mu.Lock()
	b.lastInst = inst
	b.mu.Unlock()
	return inst, nil
}
func (b *fakeAudioBackend) OpenFile(_ *os.File) (player.AudioInstance, error) {
	inst := &fakeAudioInstance{dur: 3 * time.Minute, speed: 1.0}
	b.mu.Lock()
	b.lastInst = inst
	b.mu.Unlock()
	return inst, nil
}

type noopVideoOpener struct{}

func (noopVideoOpener) OpenURL(_ string) (player.VideoInstance, error) { return nil, nil }

type noopSysMedia struct{}

func (noopSysMedia) OnCommand(func(mygo.MediaCommand, time.Duration)) func() { return func() {} }
func (noopSysMedia) Update(string, string, string, []byte, time.Duration, time.Duration, float64, bool) {
}
func (noopSysMedia) UpdatePlayback(bool, time.Duration) {}
func (noopSysMedia) Clear()                             {}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newFakeBiliClient(t *testing.T) *bilibili.Client {
	t.Helper()
	c := bilibili.NewClient()
	c.SetSession(bilibili.Session{Buvid3: "test-buvid3", Buvid4: "test-buvid4"})
	c.HTTPClient().Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var payload any
		switch {
		case strings.Contains(r.URL.Path, "/x/web-interface/nav"):
			payload = map[string]any{
				"code": 0,
				"data": map[string]any{
					"wbi_img": map[string]any{
						"img_url": "https://i0.hdslb.com/bfs/wbi/7cd084941338484aae1ad9425b84077c.png",
						"sub_url": "https://i0.hdslb.com/bfs/wbi/4932caff0ff746eab6f01bf08b70ac45.png",
					},
				},
			}
		case strings.Contains(r.URL.Path, "/playurl"):
			payload = map[string]any{
				"code": 0,
				"data": map[string]any{
					"timelength": 180000,
					"dash": map[string]any{
						"duration": 180,
						"audio": []map[string]any{{
							"id":        30280,
							"baseUrl":   "http://example.invalid/audio.m4s",
							"bandwidth": 192000,
							"codecs":    "mp4a.40.2",
						}},
					},
				},
			}
		default:
			payload = map[string]any{"code": 0, "data": map[string]any{}}
		}
		raw, _ := json.Marshal(payload)
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(bytes.NewReader(raw)),
		}, nil
	})
	return c
}

func waitUntil(t *testing.T, timeout time.Duration, cond func() bool, desc string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestTwoClientsSyncAndHostMode(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{MaxRoomMembers: 8})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	bili := newFakeBiliClient(t)
	audioA := &fakeAudioBackend{}
	audioB := &fakeAudioBackend{}
	ctrlA := player.NewController(bili, nil, audioA, noopVideoOpener{}, noopSysMedia{})
	ctrlB := player.NewController(bili, nil, audioB, noopVideoOpener{}, noopSysMedia{})
	defer ctrlA.Close()
	defer ctrlB.Close()

	// Seed player A with 2 tracks before creating room.
	t1 := bilibili.Track{BVID: "BV1xx411c7m1", CID: 101, Title: "第一首歌", Artist: "歌手A", Duration: 180}
	t2 := bilibili.Track{BVID: "BV1xx411c7m2", CID: 102, Title: "第二首歌", Artist: "歌手B", Duration: 200}
	ctrlA.PlayQueue([]bilibili.Track{t1, t2}, 0)
	waitUntil(t, 2*time.Second, func() bool {
		s := ctrlA.Snapshot()
		return !s.Loading && s.Playing && s.Track != nil && s.Track.BVID == "BV1xx411c7m1"
	}, "player A initial load")

	mgrA := NewManager(ctrlA, "client-A")
	mgrB := NewManager(ctrlB, "client-B")
	defer mgrA.Close()
	defer mgrB.Close()

	var noticesB []string
	var nMu sync.Mutex
	mgrB.SetCallbacks(nil, func(msg string, _ bool) {
		nMu.Lock()
		noticesB = append(noticesB, msg)
		nMu.Unlock()
	})

	ctx := context.Background()
	code, err := mgrA.CreateRoom(ctx, srv.URL, "房主小明", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}

	invite := roomproto.FormatInviteText(code, t1.Title)
	if joined, err := mgrB.JoinRoom(ctx, srv.URL, invite, "听友小红", ""); err != nil || joined != code {
		t.Fatalf("JoinRoom via invite text failed: joined=%q err=%v", joined, err)
	}

	// Player B should load BV1xx411c7m1 and play.
	waitUntil(t, 3*time.Second, func() bool {
		s := ctrlB.Snapshot()
		return !s.Loading && s.Playing && s.Track != nil && s.Track.BVID == "BV1xx411c7m1" && len(s.Queue) == 2
	}, "player B initial sync")

	// In free mode, B pauses -> A also pauses.
	ctrlB.Pause()
	waitUntil(t, 2*time.Second, func() bool {
		return !ctrlA.Snapshot().Playing && !ctrlB.Snapshot().Playing
	}, "free mode pause sync")

	// A switches to host-only mode.
	mgrA.SetControlMode(roomproto.ControlModeHost)
	waitUntil(t, 2*time.Second, func() bool {
		return mgrB.Snapshot().ControlMode == roomproto.ControlModeHost && !mgrB.Snapshot().CanControl
	}, "host mode switch")

	// B tries to resume -> blocked by host mode!
	ctrlB.Play()
	waitUntil(t, 2*time.Second, func() bool {
		nMu.Lock()
		defer nMu.Unlock()
		for _, msg := range noticesB {
			if strings.Contains(msg, "房主主控") {
				return true
			}
		}
		return false
	}, "host mode permission notice on B")
	if ctrlA.Snapshot().Playing {
		t.Fatalf("expected A to remain paused after listener Play in host mode")
	}

	// B can still request a song (PlaySingle in host mode becomes EnqueueNext).
	t3 := bilibili.Track{BVID: "BV1xx411c7m3", CID: 103, Title: "小红点的歌", Artist: "歌手C", Duration: 190}
	ctrlB.PlaySingle(t3)
	waitUntil(t, 2*time.Second, func() bool {
		snap := mgrA.Snapshot()
		return len(snap.QueueItems) == 3 && snap.QueueItems[1].Track.BVID == "BV1xx411c7m3" && snap.QueueItems[1].AddedByName == "听友小红"
	}, "listener enqueue next in host mode")

	// Host seeks to 45s and plays -> B seeks and plays too.
	ctrlA.Seek(45 * time.Second)
	ctrlA.Play()
	waitUntil(t, 2*time.Second, func() bool {
		s := ctrlB.Snapshot()
		return s.Playing && s.Position >= 44*time.Second && s.Position <= 47*time.Second
	}, "host seek + play sync to B")

	// Host transfers host to B -> B regains control.
	mgrA.TransferHost("client-B")
	waitUntil(t, 2*time.Second, func() bool {
		return mgrB.Snapshot().IsHost && mgrB.Snapshot().CanControl && !mgrA.Snapshot().IsHost
	}, "transfer host to B")

	// Leave restores solo local control.
	mgrB.LeaveRoom()
	waitUntil(t, 2*time.Second, func() bool {
		return mgrB.Snapshot().Status == StatusDisconnected && mgrA.Snapshot().IsHost
	}, "B leaves and A becomes host again")
}

func TestDriftToleranceAndAutoReconnect(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{
		MaxRoomMembers: 4,
		EmptyRoomGrace: 30 * time.Second,
	})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	bili := newFakeBiliClient(t)
	audio := &fakeAudioBackend{}
	ctrl := player.NewController(bili, nil, audio, noopVideoOpener{}, noopSysMedia{})
	defer ctrl.Close()

	t1 := bilibili.Track{BVID: "BV1xx411c7m1", CID: 101, Title: "测试曲", Artist: "歌手", Duration: 180}
	ctrl.PlayQueue([]bilibili.Track{t1}, 0)
	waitUntil(t, 2*time.Second, func() bool {
		s := ctrl.Snapshot()
		return !s.Loading && s.Playing
	}, "initial load")

	// Small drift (1s < 2s) must NOT cause a seek.
	audio.mu.Lock()
	inst := audio.lastInst
	audio.mu.Unlock()
	inst.Seek(20 * time.Second)
	seeksBefore := inst.seeks

	ctrl.ApplyRemoteState(player.RemotePlaybackTarget{
		Queue:      []bilibili.Track{t1},
		Index:      0,
		Playing:    true,
		Position:   21 * time.Second,
		Speed:      1.0,
		ForceSeek:  false,
		DriftLimit: 2 * time.Second,
	})
	if inst.seeks != seeksBefore {
		t.Fatalf("expected small drift 1s not to seek, seeks=%d -> %d", seeksBefore, inst.seeks)
	}

	// Large drift (4s > 2s) MUST trigger seek.
	ctrl.ApplyRemoteState(player.RemotePlaybackTarget{
		Queue:      []bilibili.Track{t1},
		Index:      0,
		Playing:    true,
		Position:   24 * time.Second,
		Speed:      1.0,
		ForceSeek:  false,
		DriftLimit: 2 * time.Second,
	})
	if inst.seeks != seeksBefore+1 || inst.Position() != 24*time.Second {
		t.Fatalf("expected large drift 4s to seek to 24s, pos=%v seeks=%d", inst.Position(), inst.seeks)
	}

	// Auto-reconnect after forced socket drop.
	mgr := NewManager(ctrl, "client-recon")
	defer mgr.Close()
	code, err := mgr.CreateRoom(context.Background(), srv.URL, "重连测试", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	// Simulate abrupt network drop by closing underlying ws directly.
	mgr.mu.Lock()
	rawConn := mgr.conn
	mgr.mu.Unlock()
	_ = rawConn.CloseNow()

	waitUntil(t, 2*time.Second, func() bool {
		return mgr.Snapshot().Status == StatusReconnecting
	}, "reconnecting state")
	mgr.ReconnectNow()
	waitUntil(t, 3*time.Second, func() bool {
		s := mgr.Snapshot()
		return s.Status == StatusConnected && s.Code == code && s.IsHost
	}, "reconnected as host")
}

func TestReconnectUsesServerAssignedMemberIDOnCollision(t *testing.T) {
	hub := roomserver.NewHub(roomserver.Config{
		MaxRoomMembers: 4,
		EmptyRoomGrace: 30 * time.Second,
	})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	bili := newFakeBiliClient(t)
	ctrlA := player.NewController(bili, nil, &fakeAudioBackend{}, noopVideoOpener{}, noopSysMedia{})
	ctrlB := player.NewController(bili, nil, &fakeAudioBackend{}, noopVideoOpener{}, noopSysMedia{})
	defer ctrlA.Close()
	defer ctrlB.Close()

	// 两个客户端使用相同初始 clientID，第二个入房时应被服务端改派新 memberID。
	mgrA := NewManager(ctrlA, "shared-client-id")
	mgrB := NewManager(ctrlB, "shared-client-id")
	defer mgrA.Close()
	defer mgrB.Close()

	ctx := context.Background()
	code, err := mgrA.CreateRoom(ctx, srv.URL, "房主", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("CreateRoom: %v", err)
	}
	if _, err := mgrB.JoinRoom(ctx, srv.URL, code, "听友", ""); err != nil {
		t.Fatalf("JoinRoom: %v", err)
	}

	assignedID := mgrB.Snapshot().MemberID
	if assignedID == "" || assignedID == "shared-client-id" {
		t.Fatalf("expected fresh server-assigned memberID on collision, got %q", assignedID)
	}
	if !mgrA.Snapshot().IsHost {
		t.Fatalf("expected mgrA to remain host")
	}

	// 强制断开听友连接并触发自动重连：必须携带服务端改派的 assignedID + secret，保持原 memberID 且不产生幽灵成员。
	mgrB.mu.Lock()
	rawConn := mgrB.conn
	mgrB.mu.Unlock()
	_ = rawConn.CloseNow()

	waitUntil(t, 2*time.Second, func() bool {
		return mgrB.Snapshot().Status == StatusReconnecting
	}, "mgrB reconnecting")
	mgrB.ReconnectNow()
	waitUntil(t, 3*time.Second, func() bool {
		s := mgrB.Snapshot()
		return s.Status == StatusConnected && s.Code == code
	}, "mgrB reconnected")

	if got := mgrB.Snapshot().MemberID; got != assignedID {
		t.Fatalf("expected reconnect to preserve server-assigned memberID %q, got %q", assignedID, got)
	}
	if !mgrA.Snapshot().IsHost {
		t.Fatalf("expected mgrA to remain host after mgrB reconnect")
	}
	if n := len(mgrA.Snapshot().Members); n != 2 {
		t.Fatalf("expected 2 members after reconnect, got %d", n)
	}
}

func TestLiveRoomServerEndToEnd(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live comusic.ixichun.com verification")
	}
	bili := newFakeBiliClient(t)
	ctrlA := player.NewController(bili, nil, &fakeAudioBackend{}, noopVideoOpener{}, noopSysMedia{})
	ctrlB := player.NewController(bili, nil, &fakeAudioBackend{}, noopVideoOpener{}, noopSysMedia{})
	defer ctrlA.Close()
	defer ctrlB.Close()

	mgrA := NewManager(ctrlA, "live-test-host")
	mgrB := NewManager(ctrlB, "live-test-guest")
	defer mgrA.Close()
	defer mgrB.Close()

	ctx := context.Background()
	code, err := mgrA.CreateRoom(ctx, roomproto.DefaultServerURL, "联调房主", "", roomproto.ControlModeFree)
	if err != nil {
		t.Fatalf("live CreateRoom(%s): %v", roomproto.DefaultServerURL, err)
	}
	t.Logf("live room created on %s: code=%s", roomproto.DefaultServerURL, code)

	if joined, err := mgrB.JoinRoom(ctx, roomproto.DefaultServerURL, roomproto.FormatInviteText(code, "联调测试"), "联调听友", ""); err != nil || joined != code {
		t.Fatalf("live JoinRoom: joined=%q err=%v", joined, err)
	}
	waitUntil(t, 5*time.Second, func() bool {
		return len(mgrA.Snapshot().Members) == 2 && len(mgrB.Snapshot().Members) == 2
	}, "both live members visible")

	t1 := bilibili.Track{BVID: "BV1xx411c7m1", CID: 101, Title: "公网联调曲目", Artist: "测试歌手", Duration: 180}
	ctrlA.PlaySingle(t1)
	waitUntil(t, 5*time.Second, func() bool {
		s := ctrlB.Snapshot()
		return s.Track != nil && s.Track.BVID == "BV1xx411c7m1" && s.Playing
	}, "live track sync to B")

	mgrA.SetControlMode(roomproto.ControlModeHost)
	waitUntil(t, 5*time.Second, func() bool {
		return mgrB.Snapshot().ControlMode == roomproto.ControlModeHost && !mgrB.Snapshot().CanControl
	}, "live host mode sync")

	mgrB.LeaveRoom()
	mgrA.LeaveRoom()
}
