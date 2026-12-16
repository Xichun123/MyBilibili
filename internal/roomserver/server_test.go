package roomserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/roomproto"
)

func dialTestClient(t *testing.T, baseURL string) *websocket.Conn {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(baseURL, "http") + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close(websocket.StatusNormalClosure, "") })
	return conn
}

func sendClientMsg(t *testing.T, conn *websocket.Conn, msg roomproto.ClientMessage) {
	t.Helper()
	data, err := json.Marshal(msg)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageText, data); err != nil {
		t.Fatalf("write: %v", err)
	}
}

func readServerMsg(t *testing.T, conn *websocket.Conn) roomproto.ServerMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var msg roomproto.ServerMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	return msg
}

func TestRoomLifecycleHostModeAndAutoEndedDedup(t *testing.T) {
	var nowMu sync.Mutex
	now := time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		nowMu.Lock()
		now = now.Add(d)
		nowMu.Unlock()
	}

	hub := NewHub(Config{
		MaxRoomMembers: 3,
		EmptyRoomGrace: 30 * time.Second,
		Now:            getNow,
	})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	// Health check
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("healthz failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// Host creates room with 2 tracks.
	host := dialTestClient(t, srv.URL)
	sendClientMsg(t, host, roomproto.ClientMessage{
		Type:     roomproto.MsgHelloCreate,
		ClientID: "host-01",
		Nickname: "小明",
		Tracks: []bilibili.Track{
			{BVID: "BV1a", CID: 1, Title: "第一首", Duration: 180},
			{BVID: "BV1b", CID: 2, Title: "第二首", Duration: 200},
		},
		StartIndex: 0,
		PosSec:     12,
		Playing:    true,
		Speed:      1.0,
	})
	welcomeHost := readServerMsg(t, host)
	if welcomeHost.Type != roomproto.SrvWelcome || welcomeHost.State == nil {
		t.Fatalf("unexpected welcome: %+v", welcomeHost)
	}
	code := welcomeHost.State.Code
	if !roomproto.IsValidRoomCode(code) {
		t.Fatalf("invalid room code: %q", code)
	}

	// Guest joins room.
	guest := dialTestClient(t, srv.URL)
	sendClientMsg(t, guest, roomproto.ClientMessage{
		Type:     roomproto.MsgHelloJoin,
		Code:     code,
		ClientID: "guest-01",
		Nickname: "小红",
	})
	welcomeGuest := readServerMsg(t, guest)
	if welcomeGuest.Type != roomproto.SrvWelcome || len(welcomeGuest.State.Members) != 2 {
		t.Fatalf("guest join failed: %+v", welcomeGuest)
	}
	// Host receives join notice.
	joinNotice := readServerMsg(t, host)
	if joinNotice.Type != roomproto.SrvState || joinNotice.Notice == nil || !strings.Contains(joinNotice.Notice.Message, "小红") {
		t.Fatalf("expected join notice, got: %+v", joinNotice)
	}

	// Host switches to ControlModeHost.
	sendClientMsg(t, host, roomproto.ClientMessage{
		Type:        roomproto.MsgSetControlMode,
		ControlMode: roomproto.ControlModeHost,
	})
	_ = readServerMsg(t, host)
	modeMsg := readServerMsg(t, guest)
	if modeMsg.State.ControlMode != roomproto.ControlModeHost {
		t.Fatalf("expected host mode, got %v", modeMsg.State.ControlMode)
	}

	// In host mode, guest cannot pause.
	sendClientMsg(t, guest, roomproto.ClientMessage{
		Type:    roomproto.MsgSetPlaying,
		Playing: false,
	})
	errMsg := readServerMsg(t, guest)
	if errMsg.Type != roomproto.SrvError || errMsg.ErrorCode != roomproto.ErrPermissionDenied {
		t.Fatalf("expected permission denied, got %+v", errMsg)
	}

	// In host mode, guest CAN enqueue next track.
	sendClientMsg(t, guest, roomproto.ClientMessage{
		Type: roomproto.MsgEnqueueNext,
		Track: &bilibili.Track{
			BVID: "BV1c", CID: 3, Title: "小红点的歌", Duration: 210,
		},
	})
	addHost := readServerMsg(t, host)
	addGuest := readServerMsg(t, guest)
	if len(addHost.State.Playback.Queue) != 3 || addHost.State.Playback.Queue[1].AddedByName != "小红" {
		t.Fatalf("expected guest track inserted at index 1, got %+v", addHost.State.Playback.Queue)
	}
	curRev := addGuest.State.Rev

	// Both clients report track ended with the same FromRev -> should only advance ONCE.
	sendClientMsg(t, host, roomproto.ClientMessage{
		Type:    roomproto.MsgNext,
		FromRev: curRev,
		Reason:  "ended",
	})
	sendClientMsg(t, guest, roomproto.ClientMessage{
		Type:    roomproto.MsgNext,
		FromRev: curRev,
		Reason:  "ended",
	})
	nextHost := readServerMsg(t, host)
	nextGuest := readServerMsg(t, guest)
	if nextHost.State.Playback.Index != 1 || nextGuest.State.Playback.Index != 1 {
		t.Fatalf("expected index 1 after ended dedup, got host=%d guest=%d", nextHost.State.Playback.Index, nextGuest.State.Playback.Index)
	}
	// Verify no second state broadcast was sent (ping returns pong immediately).
	sendClientMsg(t, host, roomproto.ClientMessage{Type: roomproto.MsgPing, ClientMs: 42})
	pong := readServerMsg(t, host)
	if pong.Type != roomproto.SrvPong || pong.ClientMs != 42 {
		t.Fatalf("expected immediate pong (no duplicate ended advance), got %+v", pong)
	}

	// Host leaves -> guest becomes new host automatically.
	sendClientMsg(t, host, roomproto.ClientMessage{Type: roomproto.MsgLeave})
	hostChanged := readServerMsg(t, guest)
	if hostChanged.State.HostID != "guest-01" || len(hostChanged.State.Members) != 1 {
		t.Fatalf("expected host transfer to guest-01, got %+v", hostChanged.State)
	}

	// Guest disconnects unexpectedly -> room enters empty grace, expires after 30s.
	_ = guest.Close(websocket.StatusNormalClosure, "drop")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rooms, conns := hub.Stats()
		if rooms == 1 && conns == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if rooms, _ := hub.Stats(); rooms != 1 {
		t.Fatalf("expected room kept during grace period, rooms=%d", rooms)
	}
	advance(31 * time.Second)
	if removed := hub.CleanupExpired(); removed != 1 {
		t.Fatalf("expected 1 expired room cleaned, got %d", removed)
	}
	if rooms, _ := hub.Stats(); rooms != 0 {
		t.Fatalf("expected 0 rooms after grace, got %d", rooms)
	}
}

func TestRoomMemberCapAndTransferHost(t *testing.T) {
	hub := NewHub(Config{MaxRoomMembers: 2})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	c1 := dialTestClient(t, srv.URL)
	sendClientMsg(t, c1, roomproto.ClientMessage{Type: roomproto.MsgHelloCreate, ClientID: "user-001", Nickname: "A"})
	w1 := readServerMsg(t, c1)
	code := w1.State.Code

	c2 := dialTestClient(t, srv.URL)
	sendClientMsg(t, c2, roomproto.ClientMessage{Type: roomproto.MsgHelloJoin, Code: code, ClientID: "user-002", Nickname: "B"})
	_ = readServerMsg(t, c2)
	_ = readServerMsg(t, c1)

	// 3rd user rejected with room_full.
	c3 := dialTestClient(t, srv.URL)
	sendClientMsg(t, c3, roomproto.ClientMessage{Type: roomproto.MsgHelloJoin, Code: code, ClientID: "user-003", Nickname: "C"})
	fullErr := readServerMsg(t, c3)
	if fullErr.Type != roomproto.SrvError || fullErr.ErrorCode != roomproto.ErrRoomFull {
		t.Fatalf("expected room_full, got %+v", fullErr)
	}

	// Host transfers host to B.
	sendClientMsg(t, c1, roomproto.ClientMessage{Type: roomproto.MsgTransferHost, TargetMemberID: "user-002"})
	t1 := readServerMsg(t, c1)
	t2 := readServerMsg(t, c2)
	if t1.State.HostID != "user-002" || t2.State.HostID != "user-002" {
		t.Fatalf("expected host user-002, got %s / %s", t1.State.HostID, t2.State.HostID)
	}
}
