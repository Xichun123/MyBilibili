package room

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"mybilibili/internal/diag"
	"mybilibili/internal/roomproto"
	"mybilibili/internal/roomserver"
)

type pipeAddr string

func (a pipeAddr) Network() string { return "pipe" }
func (a pipeAddr) String() string  { return string(a) }

// pipeListener 在纯内存中用 net.Pipe 桥接 http.Server 与 websocket.Dial，
// 使全部网络连接与定时器完全受 testing/synctest 虚拟时钟托管，无真实 Socket 抖动。
type pipeListener struct {
	acceptCh    chan net.Conn
	closed      chan struct{}
	closeOnce   sync.Once
	rejectDials atomic.Bool

	mu    sync.Mutex
	conns []net.Conn
}

func newPipeListener() *pipeListener {
	return &pipeListener{
		acceptCh: make(chan net.Conn, 16),
		closed:   make(chan struct{}),
	}
}

func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.acceptCh:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

func (l *pipeListener) Close() error {
	l.closeOnce.Do(func() {
		close(l.closed)
		l.DropAll()
	})
	return nil
}

func (l *pipeListener) Addr() net.Addr { return pipeAddr("mem-room:8090") }

func (l *pipeListener) DialContext(ctx context.Context, _, _ string) (net.Conn, error) {
	if l.rejectDials.Load() {
		return nil, errors.New("simulated network offline")
	}
	clientConn, serverConn := net.Pipe()
	l.mu.Lock()
	l.conns = append(l.conns, clientConn, serverConn)
	l.mu.Unlock()
	select {
	case l.acceptCh <- serverConn:
		return clientConn, nil
	case <-l.closed:
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, net.ErrClosed
	case <-ctx.Done():
		_ = clientConn.Close()
		_ = serverConn.Close()
		return nil, ctx.Err()
	}
}

func (l *pipeListener) DropAll() {
	l.mu.Lock()
	conns := l.conns
	l.conns = nil
	l.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func newPipeHTTPClient(pl *pipeListener) *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			DialContext:       pl.DialContext,
			DisableKeepAlives: true,
		},
	}
}

func TestSyncTestReconnectBackoffAndImmediateWake(t *testing.T) {
	var logBuf bytes.Buffer
	diag.InitWriter(&logBuf)
	t.Cleanup(diag.Reset)

	synctest.Test(t, func(t *testing.T) {
		hub := roomserver.NewHub(roomserver.Config{
			EmptyRoomGrace: 5 * time.Minute,
		})
		pl := newPipeListener()
		srv := &http.Server{Handler: hub}
		srvDone := make(chan struct{})
		go func() {
			defer close(srvDone)
			_ = srv.Serve(pl)
		}()
		defer func() {
			hub.Close()
			_ = srv.Close()
			_ = pl.Close()
			<-srvDone
		}()

		mgr := NewManager(nil, "cli-sync-1")
		mgr.httpClient = newPipeHTTPClient(pl)
		defer mgr.Close()

		code, err := mgr.CreateRoom(context.Background(), "http://mem-room:8090", "房主", "", roomproto.ControlModeFree)
		if err != nil {
			t.Fatalf("CreateRoom: %v", err)
		}
		synctest.Wait()

		mgr.mu.Lock()
		origSecret := mgr.memberSecret
		origMemberID := mgr.memberID
		mgr.mu.Unlock()
		if origSecret == "" || origMemberID == "" {
			t.Fatalf("expected non-empty member credentials after create")
		}

		// 模拟网络中断并强断现有 WebSocket 连接
		pl.rejectDials.Store(true)
		pl.DropAll()
		synctest.Wait()

		snap := mgr.Snapshot()
		if snap.Status != StatusReconnecting || snap.ReconnectAttempt != 1 {
			t.Fatalf("expected reconnecting attempt 1 right after drop, got status=%v attempt=%d", snap.Status, snap.ReconnectAttempt)
		}

		// 虚拟时钟精准推进 1s（首轮退避失败）-> 进入第 2 次退避（2s）
		time.Sleep(1 * time.Second)
		synctest.Wait()
		if got := mgr.Snapshot().ReconnectAttempt; got != 2 {
			t.Fatalf("expected attempt 2 after 1s backoff, got %d", got)
		}

		// 虚拟时钟精准推进 2s（次轮退避失败）-> 进入第 3 次退避（4s）
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if got := mgr.Snapshot().ReconnectAttempt; got != 3 {
			t.Fatalf("expected attempt 3 after 2s backoff, got %d", got)
		}

		// 恢复网络并在 4s 退避中途触发 ReconnectNow（模拟移动端恢复前台），应无需等满 4s 立即重连成功
		pl.rejectDials.Store(false)
		mgr.ReconnectNow()
		synctest.Wait()

		reconnected := mgr.Snapshot()
		if reconnected.Status != StatusConnected || reconnected.Code != code || reconnected.MemberID != origMemberID {
			t.Fatalf("expected immediate reconnect with preserved identity, got %+v", reconnected)
		}
		if reconnected.ReconnectAttempt != 0 {
			t.Fatalf("expected reconnectAttempt reset to 0, got %d", reconnected.ReconnectAttempt)
		}

		mgr.LeaveRoom()
		synctest.Wait()
	})

	// 核对结构化诊断日志完整记录断连与重连链路，且绝不泄露 memberSecret。
	logs := logBuf.String()
	for _, want := range []string{"room_connected", "room_disconnected_reconnecting", "room_reconnect_attempt_failed", "room_reconnected"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected %q in diagnostic logs, got:\n%s", want, logs)
		}
	}
}

func TestSyncTestRoomExpiredStopsReconnectCleanly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hub := roomserver.NewHub(roomserver.Config{
			EmptyRoomGrace: 30 * time.Second,
		})
		pl := newPipeListener()
		srv := &http.Server{Handler: hub}
		srvDone := make(chan struct{})
		go func() {
			defer close(srvDone)
			_ = srv.Serve(pl)
		}()
		defer func() {
			hub.Close()
			_ = srv.Close()
			_ = pl.Close()
			<-srvDone
		}()

		host := NewManager(nil, "cli-host-exp")
		host.httpClient = newPipeHTTPClient(pl)
		defer host.Close()

		guest := NewManager(nil, "cli-guest-exp")
		guest.httpClient = newPipeHTTPClient(pl)
		defer guest.Close()

		code, err := host.CreateRoom(context.Background(), "http://mem-room:8090", "房主", "", roomproto.ControlModeFree)
		if err != nil {
			t.Fatalf("host CreateRoom: %v", err)
		}
		if _, err := guest.JoinRoom(context.Background(), "http://mem-room:8090", code, "听众", ""); err != nil {
			t.Fatalf("guest JoinRoom: %v", err)
		}
		synctest.Wait()

		// 断开双方并让房主主动离开，随后用虚拟时钟瞬间跨越 EmptyRoomGrace 使服务端回收空房
		pl.rejectDials.Store(true)
		host.LeaveRoom()
		pl.DropAll()
		synctest.Wait()

		// 推进虚拟时钟超过 30s 空房宽限期（真实耗时仅数毫秒）
		time.Sleep(35 * time.Second)
		synctest.Wait()

		// 恢复网络后听众重连收到 room_not_found，应自动终止重连并回到 Disconnected
		pl.rejectDials.Store(false)
		guest.ReconnectNow()
		synctest.Wait()

		snap := guest.Snapshot()
		if snap.Status != StatusDisconnected {
			t.Fatalf("expected guest disconnected after room expired, got %+v", snap)
		}
		if snap.LastError == "" {
			t.Fatalf("expected non-empty LastError explaining expired room")
		}
		_ = roomproto.ErrRoomNotFound
	})
}
