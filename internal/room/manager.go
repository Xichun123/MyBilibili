package room

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/diag"
	"mybilibili/internal/player"
	"mybilibili/internal/roomproto"
)

// Status 描述客户端当前与「一起听」房间的连接状态。
type Status int

const (
	StatusDisconnected Status = iota
	StatusConnecting
	StatusConnected
	StatusReconnecting
)

func (s Status) Label() string {
	switch s {
	case StatusConnecting:
		return "正在连接…"
	case StatusConnected:
		return "已连接"
	case StatusReconnecting:
		return "断线重连中…"
	default:
		return "未加入房间"
	}
}

// Snapshot 是供 UI 线程安全读取的房间只读快照。
type Snapshot struct {
	Status           Status
	ServerURL        string
	Code             string
	MemberID         string
	HostID           string
	IsHost           bool
	ControlMode      roomproto.ControlMode
	CanControl       bool
	MaxMembers       int
	Members          []roomproto.Member
	QueueItems       []roomproto.QueueItem
	Rev              uint64
	ReconnectAttempt int
	LastError        string
}

// Active 返回是否处于已连接或重连中的房间会话。
func (s Snapshot) Active() bool {
	return s.Status == StatusConnected || s.Status == StatusReconnecting
}

// AddedByAt 返回共享队列指定索引的点歌人昵称。
func (s Snapshot) AddedByAt(index int) string {
	if index < 0 || index >= len(s.QueueItems) {
		return ""
	}
	return s.QueueItems[index].AddedByName
}

// GenerateClientID 生成随机的持久化客户端标识。
func GenerateClientID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("mb%x", binary.BigEndian.Uint64(b[:]))
}

// Manager 负责「一起听」长连接、时钟偏移估算、断线重连与本地播放器双向同步。
type Manager struct {
	player     *player.Controller
	httpClient *http.Client
	clientID   string

	mu               sync.Mutex
	onChange         func()
	onNotice         func(msg string, isErr bool)
	status           Status
	serverURL        string
	wsURL            string
	nickname         string
	avatarURL        string
	memberID         string
	memberSecret     string
	state            *roomproto.RoomState
	lastError        string
	reconnectAttempt int

	clockOffsetMs  float64
	hasClockSample bool
	bestRTTMs      int64
	pingInterval   time.Duration
	driftInterval  time.Duration
	driftLimit     time.Duration
	dialTimeout    time.Duration
	writeTimeout   time.Duration

	sessionGen      uint64
	sessionCancel   context.CancelFunc
	conn            *websocket.Conn
	sendCh          chan []byte
	wakeReconnectCh chan struct{}
}

// NewManager 创建房间同步管理器。
func NewManager(ctrl *player.Controller, clientID string) *Manager {
	if strings.TrimSpace(clientID) == "" {
		clientID = GenerateClientID()
	}
	tr := netproxy.Transport().Clone()
	return &Manager{
		player: ctrl,
		httpClient: &http.Client{
			Transport: tr,
		},
		clientID:        clientID,
		pingInterval:    15 * time.Second,
		driftInterval:   2500 * time.Millisecond,
		driftLimit:      2 * time.Second,
		dialTimeout:     10 * time.Second,
		writeTimeout:    6 * time.Second,
		wakeReconnectCh: make(chan struct{}, 1),
	}
}

// SetCallbacks 注册状态变更回调与轻提示通知回调。
func (m *Manager) SetCallbacks(onChange func(), onNotice func(msg string, isErr bool)) {
	m.mu.Lock()
	m.onChange = onChange
	m.onNotice = onNotice
	m.mu.Unlock()
}

// Snapshot 返回当前房间状态的线程安全副本。
func (m *Manager) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()

	snap := Snapshot{
		Status:           m.status,
		ServerURL:        m.serverURL,
		MemberID:         m.memberID,
		CanControl:       true,
		MaxMembers:       roomproto.MaxRoomMembers,
		ReconnectAttempt: m.reconnectAttempt,
		LastError:        m.lastError,
	}
	if m.state != nil {
		snap.Code = m.state.Code
		snap.HostID = m.state.HostID
		snap.IsHost = m.memberID != "" && m.state.HostID == m.memberID
		snap.ControlMode = m.state.ControlMode
		snap.CanControl = m.state.ControlMode == roomproto.ControlModeFree || snap.IsHost
		if m.state.MaxMembers > 0 {
			snap.MaxMembers = m.state.MaxMembers
		}
		snap.Rev = m.state.Rev
		if len(m.state.Members) > 0 {
			snap.Members = append([]roomproto.Member(nil), m.state.Members...)
		}
		if len(m.state.Playback.Queue) > 0 {
			snap.QueueItems = append([]roomproto.QueueItem(nil), m.state.Playback.Queue...)
		}
	}
	return snap
}

// CanControl 返回当前用户是否拥有房间播控权限（未入房时恒为 true）。
func (m *Manager) CanControl() bool {
	return m.Snapshot().CanControl
}

// CreateRoom 创建新房间，并自动带入本地当前正在播的曲目与队列。
func (m *Manager) CreateRoom(ctx context.Context, serverURL, nickname, avatarURL string, mode roomproto.ControlMode) (string, error) {
	wsURL, _, err := roomproto.NormalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	if !mode.Valid() {
		mode = roomproto.ControlModeFree
	}
	nick := roomproto.SanitizeNickname(nickname)
	avatar := roomproto.SanitizeAvatarURL(avatarURL)

	var pSnap player.Snapshot
	if m.player != nil {
		pSnap = m.player.Snapshot()
	}

	hello := roomproto.ClientMessage{
		Type:        roomproto.MsgHelloCreate,
		ClientID:    m.clientID,
		Nickname:    nick,
		AvatarURL:   avatar,
		ControlMode: mode,
		Tracks:      pSnap.Queue,
		StartIndex:  pSnap.QueueIndex,
		PosSec:      pSnap.Position.Seconds(),
		Playing:     pSnap.Playing,
		Speed:       pSnap.Speed,
		LoopMode:    int(pSnap.LoopMode),
	}
	return m.startSession(ctx, serverURL, wsURL, nick, avatar, hello, false)
}

// JoinRoom 按 6 位房间号或邀请口令加入已有房间。
func (m *Manager) JoinRoom(ctx context.Context, serverURL, codeOrInvite, nickname, avatarURL string) (string, error) {
	code := roomproto.ParseRoomCode(codeOrInvite)
	if code == "" {
		return "", errors.New("请输入有效的 6 位房间号或邀请口令")
	}
	wsURL, _, err := roomproto.NormalizeServerURL(serverURL)
	if err != nil {
		return "", err
	}
	nick := roomproto.SanitizeNickname(nickname)
	avatar := roomproto.SanitizeAvatarURL(avatarURL)

	hello := roomproto.ClientMessage{
		Type:      roomproto.MsgHelloJoin,
		Code:      code,
		ClientID:  m.clientID,
		Nickname:  nick,
		AvatarURL: avatar,
	}
	return m.startSession(ctx, serverURL, wsURL, nick, avatar, hello, true)
}

func (m *Manager) startSession(ctx context.Context, rawServerURL, wsURL, nick, avatar string, hello roomproto.ClientMessage, applyInitialState bool) (string, error) {
	m.LeaveRoom()

	m.mu.Lock()
	m.sessionGen++
	gen := m.sessionGen
	m.status = StatusConnecting
	m.serverURL = strings.TrimSpace(rawServerURL)
	if m.serverURL == "" {
		m.serverURL = roomproto.DefaultServerURL
	}
	m.wsURL = wsURL
	m.nickname = nick
	m.avatarURL = avatar
	m.lastError = ""
	m.reconnectAttempt = 0
	m.hasClockSample = false
	m.bestRTTMs = 0
	m.clockOffsetMs = 0
	m.mu.Unlock()
	m.notifyChange()

	conn, welcome, err := m.dialAndHandshake(ctx, wsURL, hello)
	if err != nil {
		diag.Logger("room").Warn("room_connect_failed", "ws_url", wsURL, "err", err)
		m.mu.Lock()
		if m.sessionGen == gen {
			m.status = StatusDisconnected
			m.lastError = err.Error()
		}
		m.mu.Unlock()
		m.notifyChange()
		return "", err
	}

	sessCtx, cancel := context.WithCancel(context.Background())
	sendCh := make(chan []byte, 32)

	m.mu.Lock()
	if m.sessionGen != gen {
		m.mu.Unlock()
		cancel()
		_ = conn.CloseNow()
		return "", errors.New("连接已取消")
	}
	m.status = StatusConnected
	m.memberID = welcome.MemberID
	m.memberSecret = welcome.Secret
	m.state = cloneRoomState(welcome.State)
	m.lastError = ""
	m.reconnectAttempt = 0
	m.sessionCancel = cancel
	m.conn = conn
	m.sendCh = sendCh
	code := m.state.Code
	memberID := m.memberID
	m.mu.Unlock()
	diag.Logger("room").Info("room_connected", "code", code, "member_id", memberID, "ws_url", wsURL)

	if m.player != nil {
		m.player.SetRoomInterceptor(m)
		if applyInitialState && welcome.State != nil {
			m.applyStateToPlayer(welcome.State, true)
		}
	}
	m.notifyChange()

	go m.runSession(sessCtx, gen, conn, sendCh)
	return code, nil
}

// LeaveRoom 主动离开当前房间并恢复本地单人播放控制。
func (m *Manager) LeaveRoom() {
	if m.player != nil {
		m.player.SetRoomInterceptor(nil)
	}

	m.mu.Lock()
	m.sessionGen++
	cancel := m.sessionCancel
	conn := m.conn
	wasActive := m.status != StatusDisconnected || m.state != nil
	m.sessionCancel = nil
	m.conn = nil
	m.sendCh = nil
	m.status = StatusDisconnected
	m.state = nil
	m.memberID = ""
	m.memberSecret = ""
	m.lastError = ""
	m.reconnectAttempt = 0
	m.mu.Unlock()

	if conn != nil {
		if data, err := json.Marshal(roomproto.ClientMessage{Type: roomproto.MsgLeave}); err == nil {
			wctx, wcancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = conn.Write(wctx, websocket.MessageText, data)
			wcancel()
		}
		_ = conn.CloseNow()
	}
	if cancel != nil {
		cancel()
	}
	if wasActive {
		m.notifyChange()
	}
}

// Close 在应用退出时释放全部连接和协程。
func (m *Manager) Close() {
	m.LeaveRoom()
}

// ReconnectNow 立即唤醒重连退避（例如移动端从后台恢复前台时调用）。
func (m *Manager) ReconnectNow() {
	select {
	case m.wakeReconnectCh <- struct{}{}:
	default:
	}
}

// UpdateProfile 更新昵称和头像，若当前在房内会实时广播给其他成员。
func (m *Manager) UpdateProfile(nickname, avatarURL string) {
	nick := roomproto.SanitizeNickname(nickname)
	avatar := roomproto.SanitizeAvatarURL(avatarURL)
	m.mu.Lock()
	m.nickname = nick
	m.avatarURL = avatar
	connected := m.status == StatusConnected
	m.mu.Unlock()
	if connected {
		m.send(roomproto.ClientMessage{
			Type:      roomproto.MsgUpdateProfile,
			Nickname:  nick,
			AvatarURL: avatar,
		})
	}
}

// SetControlMode 由房主切换房间控制模式（自由共控 / 房主主控）。
func (m *Manager) SetControlMode(mode roomproto.ControlMode) {
	if !mode.Valid() {
		return
	}
	m.send(roomproto.ClientMessage{
		Type:        roomproto.MsgSetControlMode,
		ControlMode: mode,
	})
}

// TransferHost 由房主将权限转让给指定在线成员。
func (m *Manager) TransferHost(memberID string) {
	memberID = strings.TrimSpace(memberID)
	if memberID == "" {
		return
	}
	m.send(roomproto.ClientMessage{
		Type:           roomproto.MsgTransferHost,
		TargetMemberID: memberID,
	})
}

func (m *Manager) dialAndHandshake(ctx context.Context, wsURL string, hello roomproto.ClientMessage) (*websocket.Conn, roomproto.ServerMessage, error) {
	dctx, cancel := context.WithTimeout(ctx, m.dialTimeout)
	defer cancel()

	t0 := time.Now().UnixMilli()
	conn, _, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{
		HTTPClient: m.httpClient,
	})
	if err != nil {
		return nil, roomproto.ServerMessage{}, fmt.Errorf("无法连接一起听服务器：%v", err)
	}
	conn.SetReadLimit(roomproto.MaxMessageBytes)

	payload, err := json.Marshal(hello)
	if err != nil {
		_ = conn.CloseNow()
		return nil, roomproto.ServerMessage{}, err
	}
	if err := conn.Write(dctx, websocket.MessageText, payload); err != nil {
		_ = conn.CloseNow()
		return nil, roomproto.ServerMessage{}, fmt.Errorf("发送入房请求失败：%v", err)
	}

	_, data, err := conn.Read(dctx)
	if err != nil {
		_ = conn.CloseNow()
		return nil, roomproto.ServerMessage{}, fmt.Errorf("读取房间响应失败：%v", err)
	}
	t1 := time.Now().UnixMilli()

	var resp roomproto.ServerMessage
	if err := json.Unmarshal(data, &resp); err != nil {
		_ = conn.CloseNow()
		return nil, roomproto.ServerMessage{}, fmt.Errorf("房间响应解析失败：%v", err)
	}
	if resp.Type == roomproto.SrvError {
		_ = conn.CloseNow()
		msg := resp.Message
		if msg == "" {
			msg = "加入房间失败"
		}
		return nil, resp, &serverError{Code: resp.ErrorCode, Message: msg}
	}
	if resp.Type != roomproto.SrvWelcome || resp.State == nil {
		_ = conn.CloseNow()
		return nil, resp, errors.New("服务器返回了意外的握手消息")
	}
	if resp.ServerMs > 0 {
		m.recordClockSample(t0, t1, resp.ServerMs)
	}
	return conn, resp, nil
}

type serverError struct {
	Code    string
	Message string
}

func (e *serverError) Error() string { return e.Message }

func (m *Manager) runSession(ctx context.Context, gen uint64, initialConn *websocket.Conn, initialSend chan []byte) {
	conn := initialConn
	sendCh := initialSend

	for {
		m.serveConn(ctx, gen, conn, sendCh)
		if ctx.Err() != nil {
			return
		}

		// 连接异常断开：进入自动重连循环。
		m.mu.Lock()
		if m.sessionGen != gen || m.state == nil {
			m.mu.Unlock()
			return
		}
		code := m.state.Code
		wsURL := m.wsURL
		nick := m.nickname
		avatar := m.avatarURL
		memberID := m.memberID
		if memberID == "" {
			memberID = m.clientID
		}
		secret := m.memberSecret
		m.status = StatusReconnecting
		m.conn = nil
		m.sendCh = nil
		m.mu.Unlock()
		diag.Logger("room").Warn("room_disconnected_reconnecting", "code", code, "member_id", memberID)
		m.notifyChange()

		backoffs := []time.Duration{1 * time.Second, 2 * time.Second, 4 * time.Second, 6 * time.Second, 10 * time.Second}
		attempt := 0
		var nextConn *websocket.Conn
		var nextSend chan []byte

		for {
			wait := backoffs[attempt]
			if attempt < len(backoffs)-1 {
				attempt++
			}
			m.mu.Lock()
			if m.sessionGen != gen {
				m.mu.Unlock()
				return
			}
			m.reconnectAttempt++
			m.mu.Unlock()
			m.notifyChange()

			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-m.wakeReconnectCh:
				timer.Stop()
			case <-timer.C:
			}

			hello := roomproto.ClientMessage{
				Type:      roomproto.MsgHelloJoin,
				Code:      code,
				ClientID:  memberID,
				Secret:    secret,
				Nickname:  nick,
				AvatarURL: avatar,
			}
			c, welcome, err := m.dialAndHandshake(ctx, wsURL, hello)
			if err != nil {
				diag.Logger("room").Warn("room_reconnect_attempt_failed", "code", code, "attempt", attempt, "err", err)
				var srvErr *serverError
				if errors.As(err, &srvErr) && (srvErr.Code == roomproto.ErrRoomNotFound || srvErr.Code == roomproto.ErrRoomFull) {
					diag.Logger("room").Warn("room_fatal_ended", "code", code, "err_code", srvErr.Code, "reason", srvErr.Message)
					m.handleFatalRoomEnded(gen, srvErr.Message)
					return
				}
				continue
			}

			nextConn = c
			nextSend = make(chan []byte, 32)
			m.mu.Lock()
			if m.sessionGen != gen {
				m.mu.Unlock()
				_ = nextConn.CloseNow()
				return
			}
			m.status = StatusConnected
			m.memberID = welcome.MemberID
			m.memberSecret = welcome.Secret
			m.state = cloneRoomState(welcome.State)
			m.conn = nextConn
			m.sendCh = nextSend
			m.reconnectAttempt = 0
			m.lastError = ""
			m.mu.Unlock()

			m.applyStateToPlayer(welcome.State, true)
			diag.Logger("room").Info("room_reconnected", "code", code, "member_id", welcome.MemberID, "rev", welcome.State.Rev)
			m.notifyChange()
			m.notifyNotice("已重新连接一起听房间", false)
			break
		}

		conn = nextConn
		sendCh = nextSend
	}
}

func (m *Manager) serveConn(ctx context.Context, gen uint64, conn *websocket.Conn, sendCh chan []byte) {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer conn.CloseNow()

	// 写协程
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for {
			select {
			case <-connCtx.Done():
				return
			case payload := <-sendCh:
				wctx, wcancel := context.WithTimeout(connCtx, m.writeTimeout)
				err := conn.Write(wctx, websocket.MessageText, payload)
				wcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// 心跳与时钟校准协程
	go func() {
		// 刚建连后先发一次 Ping 校准时钟
		m.sendPingOn(sendCh)
		pingTicker := time.NewTicker(m.pingInterval)
		driftTicker := time.NewTicker(m.driftInterval)
		defer pingTicker.Stop()
		defer driftTicker.Stop()
		for {
			select {
			case <-connCtx.Done():
				return
			case <-pingTicker.C:
				m.sendPingOn(sendCh)
			case <-driftTicker.C:
				m.syncDriftTick(gen)
			}
		}
	}()

	// 读循环
	for {
		_, data, err := conn.Read(connCtx)
		if err != nil {
			cancel()
			<-writerDone
			return
		}
		var msg roomproto.ServerMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		m.handleServerMessage(gen, msg)
	}
}

func (m *Manager) sendPingOn(sendCh chan []byte) {
	data, err := json.Marshal(roomproto.ClientMessage{
		Type:     roomproto.MsgPing,
		ClientMs: time.Now().UnixMilli(),
	})
	if err != nil {
		return
	}
	select {
	case sendCh <- data:
	default:
	}
}

func (m *Manager) handleServerMessage(gen uint64, msg roomproto.ServerMessage) {
	switch msg.Type {
	case roomproto.SrvPong:
		if msg.ClientMs > 0 && msg.ServerMs > 0 {
			m.recordClockSample(msg.ClientMs, time.Now().UnixMilli(), msg.ServerMs)
		}

	case roomproto.SrvState:
		if msg.State == nil {
			return
		}
		m.mu.Lock()
		if m.sessionGen != gen {
			m.mu.Unlock()
			return
		}
		if m.state != nil && msg.State.Rev < m.state.Rev {
			m.mu.Unlock()
			return
		}
		m.state = cloneRoomState(msg.State)
		selfID := m.memberID
		m.mu.Unlock()

		m.applyStateToPlayer(msg.State, msg.ForceSeek)
		m.notifyChange()
		if msg.Notice != nil && strings.TrimSpace(msg.Notice.Message) != "" {
			// 本人自己执行的常规点歌/播控不重复弹“自己操作”噪声提示；房间事件（模式/房主变更）全员展示。
			show := msg.Notice.ActorID == "" || msg.Notice.ActorID != selfID || msg.Notice.Kind == "mode_changed" || msg.Notice.Kind == "host_changed"
			if show {
				m.notifyNotice(msg.Notice.Message, false)
			}
		}

	case roomproto.SrvError:
		if strings.TrimSpace(msg.Message) != "" {
			diag.Logger("room").Warn("room_server_error", "err_code", msg.ErrorCode, "message", msg.Message)
			m.notifyNotice(msg.Message, true)
		}
	}
}

func (m *Manager) handleFatalRoomEnded(gen uint64, reason string) {
	m.mu.Lock()
	if m.sessionGen != gen {
		m.mu.Unlock()
		return
	}
	m.sessionGen++
	m.status = StatusDisconnected
	m.state = nil
	m.memberID = ""
	m.memberSecret = ""
	m.conn = nil
	m.sendCh = nil
	m.lastError = reason
	m.reconnectAttempt = 0
	m.mu.Unlock()

	if m.player != nil {
		m.player.SetRoomInterceptor(nil)
	}
	m.notifyChange()
	if strings.TrimSpace(reason) != "" {
		m.notifyNotice(reason, true)
	}
}

func (m *Manager) syncDriftTick(gen uint64) {
	m.mu.Lock()
	if m.sessionGen != gen || m.status != StatusConnected || m.state == nil {
		m.mu.Unlock()
		return
	}
	st := cloneRoomState(m.state)
	m.mu.Unlock()
	if st != nil && st.Playback.Playing {
		m.applyStateToPlayer(st, false)
	}
}

func (m *Manager) applyStateToPlayer(st *roomproto.RoomState, forceSeek bool) {
	if m.player == nil || st == nil {
		return
	}
	tracks := make([]bilibili.Track, len(st.Playback.Queue))
	for i, item := range st.Playback.Queue {
		tracks[i] = item.Track
	}
	serverNowMs := m.estimatedServerNowMs()
	targetSec := st.Playback.TargetPosition(serverNowMs)
	m.player.ApplyRemoteState(player.RemotePlaybackTarget{
		Queue:      tracks,
		Index:      st.Playback.Index,
		Playing:    st.Playback.Playing,
		Position:   time.Duration(targetSec * float64(time.Second)),
		Speed:      st.Playback.Speed,
		LoopMode:   player.LoopMode(st.Playback.LoopMode),
		ForceSeek:  forceSeek,
		DriftLimit: m.driftLimit,
	})
}

func (m *Manager) recordClockSample(t0Ms, t1Ms, serverMs int64) {
	rtt := t1Ms - t0Ms
	if rtt < 0 {
		rtt = 0
	}
	// 丢弃明显拥塞的 RTT 样本（保留首样本）
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.hasClockSample && rtt > 1500 {
		return
	}
	sample := float64(serverMs) - float64(t0Ms+rtt/2)
	if !m.hasClockSample || rtt <= m.bestRTTMs {
		m.clockOffsetMs = sample
		m.bestRTTMs = rtt
		m.hasClockSample = true
		return
	}
	// 轻量指数平滑，避免单次网络抖动导致时间基准跳变。
	m.clockOffsetMs = m.clockOffsetMs*0.8 + sample*0.2
}

func (m *Manager) estimatedServerNowMs() int64 {
	m.mu.Lock()
	offset := m.clockOffsetMs
	m.mu.Unlock()
	return time.Now().UnixMilli() + int64(math.Round(offset))
}

func (m *Manager) send(msg roomproto.ClientMessage) bool {
	m.mu.Lock()
	ch := m.sendCh
	status := m.status
	m.mu.Unlock()
	if status != StatusConnected || ch == nil {
		m.notifyNotice("房间连接重连中，请稍候", true)
		return false
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return false
	}
	select {
	case ch <- data:
		return true
	default:
		return false
	}
}

func (m *Manager) notifyChange() {
	m.mu.Lock()
	fn := m.onChange
	m.mu.Unlock()
	if fn != nil {
		fn()
	}
}

func (m *Manager) notifyNotice(msg string, isErr bool) {
	m.mu.Lock()
	fn := m.onNotice
	m.mu.Unlock()
	if fn != nil {
		fn(msg, isErr)
	}
}

// --- 实现 player.RoomInterceptor ---

func (m *Manager) activeAndPermission() (active bool, canControl bool, rev uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status != StatusConnected && m.status != StatusReconnecting {
		return false, true, 0
	}
	if m.state == nil {
		return true, false, 0
	}
	can := m.state.ControlMode == roomproto.ControlModeFree || (m.memberID != "" && m.state.HostID == m.memberID)
	return true, can, m.state.Rev
}

func (m *Manager) HandlePlayQueue(tracks []bilibili.Track, startIndex int) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		// 房主主控模式下点击列表单曲，平滑转为点歌加入下一首。
		if startIndex >= 0 && startIndex < len(tracks) {
			t := tracks[startIndex]
			if m.send(roomproto.ClientMessage{Type: roomproto.MsgEnqueueNext, Track: &t}) {
				m.notifyNotice(fmt.Sprintf("房主主控中，已为你点歌：《%s》", t.DisplayTitle()), false)
			}
		}
		return true
	}
	if len(tracks) > roomproto.MaxQueueSize {
		m.notifyNotice(fmt.Sprintf("房间共享队列上限 %d 首，已同步当前曲目附近 %d 首", roomproto.MaxQueueSize, roomproto.MaxQueueSize), false)
	}
	m.send(roomproto.ClientMessage{
		Type:       roomproto.MsgPlayQueue,
		Tracks:     tracks,
		StartIndex: startIndex,
	})
	return true
}

func (m *Manager) HandlePlaySingle(track bilibili.Track) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		t := track
		if m.send(roomproto.ClientMessage{Type: roomproto.MsgEnqueueNext, Track: &t}) {
			m.notifyNotice(fmt.Sprintf("房主主控中，已为你点歌：《%s》", t.DisplayTitle()), false)
		}
		return true
	}
	t := track
	m.send(roomproto.ClientMessage{
		Type:  roomproto.MsgPlaySingle,
		Track: &t,
	})
	return true
}

func (m *Manager) HandleEnqueueNext(track bilibili.Track) bool {
	active, _, _ := m.activeAndPermission()
	if !active {
		return false
	}
	t := track
	if m.send(roomproto.ClientMessage{Type: roomproto.MsgEnqueueNext, Track: &t}) {
		m.notifyNotice(fmt.Sprintf("已为房间点歌：《%s》", t.DisplayTitle()), false)
	}
	return true
}

func (m *Manager) HandlePlayAt(index int) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可切歌", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:  roomproto.MsgPlayAt,
		Index: index,
	})
	return true
}

func (m *Manager) HandleRemoveFromQueue(index int) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可移除队列曲目", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:  roomproto.MsgRemoveAt,
		Index: index,
	})
	return true
}

func (m *Manager) HandleSetPlaying(playing bool, pos time.Duration) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可控制播放与暂停", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:    roomproto.MsgSetPlaying,
		Playing: playing,
	})
	return true
}

func (m *Manager) HandleSeek(pos time.Duration) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可拖动进度", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:   roomproto.MsgSeek,
		PosSec: pos.Seconds(),
	})
	return true
}

func (m *Manager) HandleNext(autoEnded bool) bool {
	active, can, rev := m.activeAndPermission()
	if !active {
		return false
	}
	if autoEnded {
		m.send(roomproto.ClientMessage{
			Type:    roomproto.MsgNext,
			FromRev: rev,
			Reason:  "ended",
		})
		return true
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可切歌", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:   roomproto.MsgNext,
		Reason: "manual",
	})
	return true
}

func (m *Manager) HandlePrevious(pos time.Duration) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可切歌", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:   roomproto.MsgPrev,
		PosSec: pos.Seconds(),
	})
	return true
}

func (m *Manager) HandleSetSpeed(speed float64) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可调整倍速", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:  roomproto.MsgSetSpeed,
		Speed: speed,
	})
	return true
}

func (m *Manager) HandleSetLoopMode(mode player.LoopMode) bool {
	active, can, _ := m.activeAndPermission()
	if !active {
		return false
	}
	if !can {
		m.notifyNotice("当前为房主主控模式，仅房主可切换循环模式", true)
		return true
	}
	m.send(roomproto.ClientMessage{
		Type:     roomproto.MsgSetLoopMode,
		LoopMode: int(mode),
	})
	return true
}

func cloneRoomState(in *roomproto.RoomState) *roomproto.RoomState {
	if in == nil {
		return nil
	}
	cp := *in
	if len(in.Members) > 0 {
		cp.Members = append([]roomproto.Member(nil), in.Members...)
	}
	if len(in.Playback.Queue) > 0 {
		cp.Playback.Queue = append([]roomproto.QueueItem(nil), in.Playback.Queue...)
	}
	return &cp
}
