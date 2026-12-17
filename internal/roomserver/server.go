package roomserver

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/roomproto"
)

// Config 配置房间中继服务的容量与限流参数。
type Config struct {
	MaxRooms          int
	MaxConnections    int
	MaxRoomMembers    int
	MaxQueueSize      int
	CreatePerIPPerMin int
	ActionsPerConnSec int
	EmptyRoomGrace    time.Duration
	TrustProxyHeaders bool
	// AllowedOriginPatterns 列出允许跨源连接的浏览器 Origin host 模式（path.Match 语义）。
	// 原生客户端不发 Origin 头，默认即被接受；设为空则只有同源/无 Origin 的请求能连接。
	AllowedOriginPatterns []string
	WriteTimeout          time.Duration
	ReadIdleTimeout       time.Duration
	Now                   func() time.Time
}

func (c Config) withDefaults() Config {
	if c.MaxRooms <= 0 {
		c.MaxRooms = 200
	}
	if c.MaxConnections <= 0 {
		c.MaxConnections = 1000
	}
	if c.MaxRoomMembers <= 0 {
		c.MaxRoomMembers = roomproto.MaxRoomMembers
	}
	if c.MaxQueueSize <= 0 {
		c.MaxQueueSize = roomproto.MaxQueueSize
	}
	if c.CreatePerIPPerMin <= 0 {
		c.CreatePerIPPerMin = 12
	}
	if c.ActionsPerConnSec <= 0 {
		c.ActionsPerConnSec = 15
	}
	if c.EmptyRoomGrace <= 0 {
		c.EmptyRoomGrace = roomproto.EmptyRoomGrace
	}
	if c.WriteTimeout <= 0 {
		c.WriteTimeout = 8 * time.Second
	}
	if c.ReadIdleTimeout <= 0 {
		c.ReadIdleTimeout = 75 * time.Second
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	return c
}

type ipCreateWindow struct {
	timestamps []time.Time
}

type connRateWindow struct {
	sec   int64
	count int
}

type clientConn struct {
	id string
	// connSecret 是服务端生成的、随连接下发的一次性成员凭证。
	// 断线重连时客户端必须携带该凭证才能替换旧连接，防止仅凭公开的成员 ID 冒充他人（包括房主）。
	connSecret string
	nickname   string
	avatarURL  string
	joinedAt   int64
	remoteIP   string
	ws         *websocket.Conn
	send       chan []byte
	sendMu     sync.Mutex
	sendClosed bool
	roomCode   string
	rateWindow connRateWindow
}

func (c *clientConn) enqueue(payload []byte) bool {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.sendClosed {
		return false
	}
	select {
	case c.send <- payload:
		return true
	default:
		return false
	}
}

func (c *clientConn) closeSend() {
	c.sendMu.Lock()
	if !c.sendClosed {
		c.sendClosed = true
		close(c.send)
	}
	c.sendMu.Unlock()
}

type room struct {
	code        string
	rev         uint64
	controlMode roomproto.ControlMode
	hostID      string
	members     []*clientConn
	playback    roomproto.PlaybackState
	emptySince  time.Time
	itemSeq     uint64
}

func (r *room) nextItemID() string {
	r.itemSeq++
	return fmt.Sprintf("i%d", r.itemSeq)
}

func (r *room) snapshotLocked(maxMembers int) roomproto.RoomState {
	members := make([]roomproto.Member, 0, len(r.members))
	for _, m := range r.members {
		members = append(members, roomproto.Member{
			ID:        m.id,
			Nickname:  m.nickname,
			AvatarURL: m.avatarURL,
			JoinedAt:  m.joinedAt,
			IsHost:    m.id == r.hostID,
		})
	}
	queueCopy := make([]roomproto.QueueItem, len(r.playback.Queue))
	copy(queueCopy, r.playback.Queue)
	pb := r.playback
	pb.Queue = queueCopy
	return roomproto.RoomState{
		Code:        r.code,
		Rev:         r.rev,
		ControlMode: r.controlMode,
		HostID:      r.hostID,
		MaxMembers:  maxMembers,
		Members:     members,
		Playback:    pb,
	}
}

func (r *room) settlePositionLocked(nowMs int64) float64 {
	pos := r.playback.TargetPosition(nowMs)
	r.playback.AnchorPosSec = pos
	r.playback.AnchorServerMs = nowMs
	return pos
}

func (r *room) findMemberLocked(id string) *clientConn {
	for _, m := range r.members {
		if m.id == id {
			return m
		}
	}
	return nil
}

// Hub 是内存型一起听房间调度器，同时实现 http.Handler。
type Hub struct {
	cfg       Config
	startedAt time.Time
	mux       *http.ServeMux

	mu        sync.Mutex
	rooms     map[string]*room
	conns     map[*clientConn]struct{}
	ipCreates map[string]*ipCreateWindow
	closed    atomic.Bool
	stopCh    chan struct{}
	stopOnce  sync.Once
}

// NewHub 创建房间调度器并启动过期空房清理协程。
func NewHub(cfg Config) *Hub {
	cfg = cfg.withDefaults()
	h := &Hub{
		cfg:       cfg,
		startedAt: cfg.Now(),
		rooms:     make(map[string]*room),
		conns:     make(map[*clientConn]struct{}),
		ipCreates: make(map[string]*ipCreateWindow),
		stopCh:    make(chan struct{}),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", h.handleHealthz)
	mux.HandleFunc("/ws", h.handleWS)
	h.mux = mux

	go h.cleanupLoop()
	return h
}

// ServeHTTP 实现 http.Handler。
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mux.ServeHTTP(w, r)
}

// Close 停止后台清理并关闭所有活跃连接。
func (h *Hub) Close() {
	h.closed.Store(true)
	h.stopOnce.Do(func() {
		close(h.stopCh)
	})
	h.mu.Lock()
	conns := make([]*clientConn, 0, len(h.conns))
	for c := range h.conns {
		conns = append(conns, c)
	}
	h.conns = make(map[*clientConn]struct{})
	h.rooms = make(map[string]*room)
	h.mu.Unlock()

	for _, c := range conns {
		c.closeSend()
		_ = c.ws.CloseNow()
	}
}

// Stats 返回当前房间数与连接数（便于监控与测试）。
func (h *Hub) Stats() (rooms int, conns int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms), len(h.conns)
}

// CleanupExpired 立即清理已超过空房宽限期的房间（供定时任务与测试调用）。
func (h *Hub) CleanupExpired() int {
	now := h.cfg.Now()
	removed := 0
	h.mu.Lock()
	for code, r := range h.rooms {
		if len(r.members) == 0 && !r.emptySince.IsZero() && now.Sub(r.emptySince) >= h.cfg.EmptyRoomGrace {
			delete(h.rooms, code)
			removed++
		}
	}
	cutoff := now.Add(-2 * time.Minute)
	for ip, win := range h.ipCreates {
		kept := win.timestamps[:0]
		for _, ts := range win.timestamps {
			if ts.After(cutoff) {
				kept = append(kept, ts)
			}
		}
		if len(kept) == 0 {
			delete(h.ipCreates, ip)
		} else {
			win.timestamps = kept
		}
	}
	h.mu.Unlock()
	return removed
}

func (h *Hub) cleanupLoop() {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-h.stopCh:
			return
		case <-ticker.C:
			h.CleanupExpired()
		}
	}
}

func (h *Hub) handleHealthz(w http.ResponseWriter, r *http.Request) {
	rooms, conns := h.Stats()
	uptime := int64(h.cfg.Now().Sub(h.startedAt).Seconds())
	if uptime < 0 {
		uptime = 0
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":          true,
		"rooms":       rooms,
		"connections": conns,
		"uptime_sec":  uptime,
	})
}

func (h *Hub) clientIP(r *http.Request) string {
	if h.cfg.TrustProxyHeaders {
		if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
			if idx := strings.IndexByte(xff, ','); idx >= 0 {
				xff = xff[:idx]
			}
			if ip := strings.TrimSpace(xff); ip != "" {
				return ip
			}
		}
		if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
			return xri
		}
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func (h *Hub) handleWS(w http.ResponseWriter, r *http.Request) {
	if h.closed.Load() {
		http.Error(w, "server shutting down", http.StatusServiceUnavailable)
		return
	}
	h.mu.Lock()
	tooMany := len(h.conns) >= h.cfg.MaxConnections
	h.mu.Unlock()
	if tooMany {
		http.Error(w, "server busy", http.StatusServiceUnavailable)
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: h.cfg.AllowedOriginPatterns,
	})
	if err != nil {
		return
	}
	ws.SetReadLimit(roomproto.MaxMessageBytes)

	conn := &clientConn{
		remoteIP: h.clientIP(r),
		ws:       ws,
		send:     make(chan []byte, 32),
	}

	h.mu.Lock()
	if len(h.conns) >= h.cfg.MaxConnections {
		h.mu.Unlock()
		_ = ws.Close(websocket.StatusTryAgainLater, "server busy")
		return
	}
	h.conns[conn] = struct{}{}
	h.mu.Unlock()

	defer func() {
		h.detachClient(conn, false)
		h.mu.Lock()
		delete(h.conns, conn)
		h.mu.Unlock()
		conn.closeSend()
		_ = ws.Close(websocket.StatusNormalClosure, "")
	}()

	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		for payload := range conn.send {
			wctx, cancel := context.WithTimeout(context.Background(), h.cfg.WriteTimeout)
			err := ws.Write(wctx, websocket.MessageText, payload)
			cancel()
			if err != nil {
				_ = ws.Close(websocket.StatusGoingAway, "write failed")
				return
			}
		}
	}()

	for {
		rctx, cancel := context.WithTimeout(r.Context(), h.cfg.ReadIdleTimeout)
		typ, data, err := ws.Read(rctx)
		cancel()
		if err != nil {
			break
		}
		if typ != websocket.MessageText {
			continue
		}
		var msg roomproto.ClientMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			h.sendError(conn, roomproto.ErrInvalidRequest, "消息格式无效")
			continue
		}
		if !h.allowAction(conn, msg.Type) {
			h.sendError(conn, roomproto.ErrRateLimited, "操作过于频繁，请稍后再试")
			continue
		}
		if stop := h.handleMessage(conn, msg); stop {
			break
		}
	}

	conn.closeSend()
	<-writerDone
}

func (h *Hub) allowAction(conn *clientConn, msgType string) bool {
	if msgType == roomproto.MsgPing || msgType == roomproto.MsgLeave {
		return true
	}
	sec := h.cfg.Now().Unix()
	if conn.rateWindow.sec != sec {
		conn.rateWindow.sec = sec
		conn.rateWindow.count = 0
	}
	conn.rateWindow.count++
	return conn.rateWindow.count <= h.cfg.ActionsPerConnSec
}

func (h *Hub) allowCreateRoomLocked(ip string, now time.Time) bool {
	win, ok := h.ipCreates[ip]
	if !ok {
		win = &ipCreateWindow{}
		h.ipCreates[ip] = win
	}
	cutoff := now.Add(-time.Minute)
	kept := win.timestamps[:0]
	for _, ts := range win.timestamps {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= h.cfg.CreatePerIPPerMin {
		win.timestamps = kept
		return false
	}
	win.timestamps = append(kept, now)
	return true
}

func (h *Hub) handleMessage(conn *clientConn, msg roomproto.ClientMessage) (shouldClose bool) {
	switch msg.Type {
	case roomproto.MsgPing:
		h.sendMsg(conn, roomproto.ServerMessage{
			Type:     roomproto.SrvPong,
			ClientMs: msg.ClientMs,
			ServerMs: h.cfg.Now().UnixMilli(),
		})
		return false

	case roomproto.MsgHelloCreate:
		h.handleCreate(conn, msg)
		return false

	case roomproto.MsgHelloJoin:
		h.handleJoin(conn, msg)
		return false

	case roomproto.MsgLeave:
		h.detachClient(conn, true)
		return true
	}

	if conn.roomCode == "" {
		h.sendError(conn, roomproto.ErrInvalidRequest, "请先创建或加入房间")
		return false
	}

	switch msg.Type {
	case roomproto.MsgUpdateProfile:
		h.handleUpdateProfile(conn, msg)
	case roomproto.MsgSetControlMode:
		h.handleSetControlMode(conn, msg)
	case roomproto.MsgTransferHost:
		h.handleTransferHost(conn, msg)
	case roomproto.MsgPlayQueue:
		h.handlePlayQueue(conn, msg)
	case roomproto.MsgPlaySingle:
		h.handlePlaySingle(conn, msg)
	case roomproto.MsgEnqueueNext:
		h.handleEnqueueNext(conn, msg)
	case roomproto.MsgPlayAt:
		h.handlePlayAt(conn, msg)
	case roomproto.MsgRemoveAt:
		h.handleRemoveAt(conn, msg)
	case roomproto.MsgSetPlaying:
		h.handleSetPlaying(conn, msg)
	case roomproto.MsgSeek:
		h.handleSeek(conn, msg)
	case roomproto.MsgNext:
		h.handleNext(conn, msg)
	case roomproto.MsgPrev:
		h.handlePrev(conn, msg)
	case roomproto.MsgSetSpeed:
		h.handleSetSpeed(conn, msg)
	case roomproto.MsgSetLoopMode:
		h.handleSetLoopMode(conn, msg)
	default:
		h.sendError(conn, roomproto.ErrInvalidRequest, "不支持的操作类型")
	}
	return false
}

func (h *Hub) handleCreate(conn *clientConn, msg roomproto.ClientMessage) {
	if conn.roomCode != "" {
		h.detachClient(conn, true)
	}
	now := h.cfg.Now()
	nowMs := now.UnixMilli()

	h.mu.Lock()
	if len(h.rooms) >= h.cfg.MaxRooms {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrServerBusy, "当前房间数量已达上限，请稍后再试")
		return
	}
	if !h.allowCreateRoomLocked(conn.remoteIP, now) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrRateLimited, "创建房间过于频繁，请稍后再试")
		return
	}

	code, err := h.generateUniqueCodeLocked()
	if err != nil {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrServerBusy, "无法生成房间号，请重试")
		return
	}

	conn.id = sanitizeClientID(msg.ClientID)
	conn.connSecret = newConnSecret()
	conn.nickname = roomproto.SanitizeNickname(msg.Nickname)
	conn.avatarURL = roomproto.SanitizeAvatarURL(msg.AvatarURL)
	conn.joinedAt = nowMs
	conn.roomCode = code

	mode := msg.ControlMode
	if !mode.Valid() {
		mode = roomproto.ControlModeFree
	}
	speed := clampSpeed(msg.Speed)
	loopMode := clampLoopMode(msg.LoopMode)

	r := &room{
		code:        code,
		rev:         1,
		controlMode: mode,
		hostID:      conn.id,
		members:     []*clientConn{conn},
		playback: roomproto.PlaybackState{
			Index:          -1,
			Speed:          speed,
			LoopMode:       loopMode,
			AnchorServerMs: nowMs,
		},
	}

	if len(msg.Tracks) > 0 {
		tracks, startIdx := capTracksForRoom(msg.Tracks, msg.StartIndex, h.cfg.MaxQueueSize)
		queue := make([]roomproto.QueueItem, 0, len(tracks))
		for _, t := range tracks {
			if strings.TrimSpace(t.BVID) == "" {
				continue
			}
			queue = append(queue, roomproto.QueueItem{
				ID:          r.nextItemID(),
				Track:       t,
				AddedByID:   conn.id,
				AddedByName: conn.nickname,
				AddedAt:     nowMs,
			})
		}
		if len(queue) > 0 {
			if startIdx < 0 || startIdx >= len(queue) {
				startIdx = 0
			}
			pos := msg.PosSec
			if pos < 0 {
				pos = 0
			}
			r.playback.Queue = queue
			r.playback.Index = startIdx
			r.playback.Playing = msg.Playing
			r.playback.AnchorPosSec = pos
			r.playback.AnchorServerMs = nowMs
		}
	}

	h.rooms[code] = r
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	h.mu.Unlock()

	h.sendMsg(conn, roomproto.ServerMessage{
		Type:     roomproto.SrvWelcome,
		MemberID: conn.id,
		Secret:   conn.connSecret,
		ServerMs: nowMs,
		State:    &state,
	})
}

func (h *Hub) handleJoin(conn *clientConn, msg roomproto.ClientMessage) {
	code := roomproto.ParseRoomCode(msg.Code)
	if code == "" {
		h.sendError(conn, roomproto.ErrInvalidRequest, "请输入有效的 6 位房间号")
		return
	}
	if conn.roomCode != "" && conn.roomCode != code {
		h.detachClient(conn, true)
	}

	nowMs := h.cfg.Now().UnixMilli()
	var evicted *clientConn

	h.mu.Lock()
	r, ok := h.rooms[code]
	if !ok {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrRoomNotFound, "房间不存在或已解散")
		return
	}

	clientID := sanitizeClientID(msg.ClientID)
	nickname := roomproto.SanitizeNickname(msg.Nickname)
	avatarURL := roomproto.SanitizeAvatarURL(msg.AvatarURL)

	// 检查同 clientID 断线重连替换旧连接：必须携带服务端此前下发的 connSecret，
	// 否则视为新成员（不允许通过公开的成员 ID 顶替房主等身份）。
	replaced := false
	for i, existing := range r.members {
		if existing == conn {
			existing.nickname = nickname
			existing.avatarURL = avatarURL
			replaced = true
			break
		}
		if existing.id == clientID && existing.connSecret != "" &&
			subtle.ConstantTimeCompare([]byte(msg.Secret), []byte(existing.connSecret)) == 1 {
			evicted = existing
			existing.roomCode = ""
			conn.id = clientID
			conn.connSecret = existing.connSecret
			conn.nickname = nickname
			conn.avatarURL = avatarURL
			conn.joinedAt = existing.joinedAt
			conn.roomCode = code
			r.members[i] = conn
			replaced = true
			break
		}
	}

	if !replaced {
		if len(r.members) >= h.cfg.MaxRoomMembers {
			h.mu.Unlock()
			h.sendError(conn, roomproto.ErrRoomFull, fmt.Sprintf("房间人数已满（上限 %d 人）", h.cfg.MaxRoomMembers))
			return
		}
		// 成员 ID 在房间内必须唯一：若该 ID 已被其他成员占用（例如未携带 secret 的冒名者），
		// 拒绝复用，改为分配新的服务端 ID，避免同 id 造成权限判定混淆。
		if r.findMemberLocked(clientID) != nil {
			clientID = newMemberID()
		}
		conn.id = clientID
		conn.connSecret = newConnSecret()
		conn.nickname = nickname
		conn.avatarURL = avatarURL
		conn.joinedAt = nowMs
		conn.roomCode = code
		r.members = append(r.members, conn)
	}

	r.emptySince = time.Time{}
	// 若房间此前全员离开但保留了宽限期：原房主重连恢复房主，否则首位重入成员接任房主。
	if r.findMemberLocked(r.hostID) == nil && len(r.members) > 0 {
		r.hostID = r.members[0].id
	}
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	others := make([]*clientConn, 0, len(r.members))
	for _, m := range r.members {
		if m != conn {
			others = append(others, m)
		}
	}
	h.mu.Unlock()

	h.sendMsg(conn, roomproto.ServerMessage{
		Type:      roomproto.SrvWelcome,
		MemberID:  conn.id,
		Secret:    conn.connSecret,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
	})

	if evicted != nil {
		evicted.closeSend()
		// 旧连接可能已失联，Close 会等待对端握手最长约 5 秒；直接 CloseNow 避免拖慢新连接的入房响应。
		_ = evicted.ws.CloseNow()
	}

	if !replaced && len(others) > 0 {
		h.broadcast(others, roomproto.ServerMessage{
			Type:     roomproto.SrvState,
			ServerMs: nowMs,
			State:    &state,
			Notice: &roomproto.EventNotice{
				Kind:      "join",
				ActorID:   conn.id,
				ActorName: conn.nickname,
				Message:   fmt.Sprintf("%s 加入了房间", conn.nickname),
			},
		})
	}
}

func (h *Hub) detachClient(conn *clientConn, explicit bool) {
	now := h.cfg.Now()
	nowMs := now.UnixMilli()

	h.mu.Lock()
	code := conn.roomCode
	if code == "" {
		h.mu.Unlock()
		return
	}
	conn.roomCode = ""
	r, ok := h.rooms[code]
	if !ok {
		h.mu.Unlock()
		return
	}

	idx := -1
	for i, m := range r.members {
		if m == conn {
			idx = i
			break
		}
	}
	if idx < 0 {
		h.mu.Unlock()
		return
	}
	r.members = append(r.members[:idx], r.members[idx+1:]...)

	if len(r.members) == 0 {
		if explicit {
			// 主动离开且房内无人，直接解散（除非只是短断线）
			delete(h.rooms, code)
		} else {
			// 意外断线且房内无人：保留宽限期并冻结进度，避免空转
			r.settlePositionLocked(nowMs)
			r.emptySince = now
		}
		h.mu.Unlock()
		return
	}

	noticeMsg := fmt.Sprintf("%s 离开了房间", conn.nickname)
	noticeKind := "leave"
	if r.hostID == conn.id {
		newHost := r.members[0]
		r.hostID = newHost.id
		noticeMsg = fmt.Sprintf("%s 已离开，房主顺延给 %s", conn.nickname, newHost.nickname)
		noticeKind = "host_changed"
	}
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
		Notice: &roomproto.EventNotice{
			Kind:      noticeKind,
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   noticeMsg,
		},
	})
}

func (h *Hub) handleUpdateProfile(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	newNick := roomproto.SanitizeNickname(msg.Nickname)
	newAvatar := roomproto.SanitizeAvatarURL(msg.AvatarURL)
	if conn.nickname == newNick && conn.avatarURL == newAvatar {
		h.mu.Unlock()
		return
	}
	conn.nickname = newNick
	conn.avatarURL = newAvatar
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
	})
}

func (h *Hub) handleSetControlMode(conn *clientConn, msg roomproto.ClientMessage) {
	if !msg.ControlMode.Valid() {
		h.sendError(conn, roomproto.ErrInvalidRequest, "无效的权限模式")
		return
	}
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if r.hostID != conn.id {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "仅房主可切换房间模式")
		return
	}
	if r.controlMode == msg.ControlMode {
		h.mu.Unlock()
		return
	}
	r.controlMode = msg.ControlMode
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
		Notice: &roomproto.EventNotice{
			Kind:      "mode_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("房间已切换为「%s」模式", msg.ControlMode.Label()),
		},
	})
}

func (h *Hub) handleTransferHost(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if r.hostID != conn.id {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "仅房主可转让权限")
		return
	}
	target := r.findMemberLocked(strings.TrimSpace(msg.TargetMemberID))
	if target == nil || target.id == conn.id {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrInvalidRequest, "目标成员不在房间内")
		return
	}
	r.hostID = target.id
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
		Notice: &roomproto.EventNotice{
			Kind:      "host_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("房主已转让给 %s", target.nickname),
		},
	})
}

func (h *Hub) canControlLocked(r *room, conn *clientConn) bool {
	return r.controlMode == roomproto.ControlModeFree || r.hostID == conn.id
}

func (h *Hub) handlePlayQueue(conn *clientConn, msg roomproto.ClientMessage) {
	if len(msg.Tracks) == 0 {
		return
	}
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可替换播放列表")
		return
	}
	tracks, startIdx := capTracksForRoom(msg.Tracks, msg.StartIndex, h.cfg.MaxQueueSize)
	queue := make([]roomproto.QueueItem, 0, len(tracks))
	for _, t := range tracks {
		if strings.TrimSpace(t.BVID) == "" {
			continue
		}
		queue = append(queue, roomproto.QueueItem{
			ID:          r.nextItemID(),
			Track:       t,
			AddedByID:   conn.id,
			AddedByName: conn.nickname,
			AddedAt:     nowMs,
		})
	}
	if len(queue) == 0 {
		h.mu.Unlock()
		return
	}
	if startIdx < 0 || startIdx >= len(queue) {
		startIdx = 0
	}
	pos := msg.PosSec
	if pos < 0 {
		pos = 0
	}
	r.playback.Queue = queue
	r.playback.Index = startIdx
	r.playback.Playing = true
	r.playback.AnchorPosSec = pos
	r.playback.AnchorServerMs = nowMs
	r.rev++
	title := queue[startIdx].Track.DisplayTitle()
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice: &roomproto.EventNotice{
			Kind:      "track_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 切换播放《%s》", conn.nickname, title),
		},
	})
}

func (h *Hub) handlePlaySingle(conn *clientConn, msg roomproto.ClientMessage) {
	if msg.Track == nil || strings.TrimSpace(msg.Track.BVID) == "" {
		return
	}
	track := *msg.Track
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		// 房主主控模式下，听众点播单曲自动降级为「下一首点歌」
		h.mu.Unlock()
		h.handleEnqueueNext(conn, msg)
		return
	}

	found := -1
	for i, item := range r.playback.Queue {
		if item.Track.Key() == track.Key() {
			found = i
			break
		}
	}
	if found >= 0 {
		r.playback.Index = found
	} else {
		insertAt := r.playback.Index + 1
		if insertAt < 0 || insertAt > len(r.playback.Queue) {
			insertAt = len(r.playback.Queue)
		}
		item := roomproto.QueueItem{
			ID:          r.nextItemID(),
			Track:       track,
			AddedByID:   conn.id,
			AddedByName: conn.nickname,
			AddedAt:     nowMs,
		}
		r.playback.Queue = insertQueueItem(r.playback.Queue, insertAt, item, h.cfg.MaxQueueSize, &r.playback.Index)
		r.playback.Index = insertAt
		if r.playback.Index >= len(r.playback.Queue) {
			r.playback.Index = len(r.playback.Queue) - 1
		}
	}
	r.playback.Playing = true
	r.playback.AnchorPosSec = 0
	r.playback.AnchorServerMs = nowMs
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice: &roomproto.EventNotice{
			Kind:      "track_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 正在播放《%s》", conn.nickname, track.DisplayTitle()),
		},
	})
}

func (h *Hub) handleEnqueueNext(conn *clientConn, msg roomproto.ClientMessage) {
	if msg.Track == nil || strings.TrimSpace(msg.Track.BVID) == "" {
		return
	}
	track := *msg.Track
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}

	item := roomproto.QueueItem{
		ID:          r.nextItemID(),
		Track:       track,
		AddedByID:   conn.id,
		AddedByName: conn.nickname,
		AddedAt:     nowMs,
	}

	forceSeek := false
	noticeMsg := fmt.Sprintf("%s 点了《%s》", conn.nickname, track.DisplayTitle())
	if len(r.playback.Queue) == 0 {
		r.playback.Queue = []roomproto.QueueItem{item}
		r.playback.Index = 0
		r.playback.Playing = true
		r.playback.AnchorPosSec = 0
		r.playback.AnchorServerMs = nowMs
		forceSeek = true
	} else {
		insertAt := r.playback.Index + 1
		if insertAt < 0 || insertAt > len(r.playback.Queue) {
			insertAt = len(r.playback.Queue)
		}
		r.playback.Queue = insertQueueItem(r.playback.Queue, insertAt, item, h.cfg.MaxQueueSize, &r.playback.Index)
	}
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: forceSeek,
		Notice: &roomproto.EventNotice{
			Kind:      "track_added",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   noticeMsg,
		},
	})
}

func (h *Hub) handlePlayAt(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可切歌")
		return
	}
	if msg.Index < 0 || msg.Index >= len(r.playback.Queue) {
		h.mu.Unlock()
		return
	}
	r.playback.Index = msg.Index
	r.playback.Playing = true
	r.playback.AnchorPosSec = 0
	r.playback.AnchorServerMs = nowMs
	r.rev++
	title := r.playback.Queue[msg.Index].Track.DisplayTitle()
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice: &roomproto.EventNotice{
			Kind:      "track_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 切换到《%s》", conn.nickname, title),
		},
	})
}

func (h *Hub) handleRemoveAt(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可移除队列曲目")
		return
	}
	idx := msg.Index
	if idx < 0 || idx >= len(r.playback.Queue) {
		h.mu.Unlock()
		return
	}
	wasCurrent := idx == r.playback.Index
	removedTitle := r.playback.Queue[idx].Track.DisplayTitle()
	r.playback.Queue = append(r.playback.Queue[:idx], r.playback.Queue[idx+1:]...)

	forceSeek := false
	if idx < r.playback.Index {
		r.playback.Index--
	} else if wasCurrent {
		forceSeek = true
		if len(r.playback.Queue) == 0 {
			r.playback.Index = -1
			r.playback.Playing = false
			r.playback.AnchorPosSec = 0
			r.playback.AnchorServerMs = nowMs
		} else {
			if r.playback.Index >= len(r.playback.Queue) {
				r.playback.Index = 0
			}
			r.playback.Playing = true
			r.playback.AnchorPosSec = 0
			r.playback.AnchorServerMs = nowMs
		}
	}
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: forceSeek,
		Notice: &roomproto.EventNotice{
			Kind:      "playback_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 移除了《%s》", conn.nickname, removedTitle),
		},
	})
}

func (h *Hub) handleSetPlaying(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可控制播放与暂停")
		return
	}
	if r.playback.Index < 0 || r.playback.Index >= len(r.playback.Queue) {
		h.mu.Unlock()
		return
	}
	r.settlePositionLocked(nowMs)
	r.playback.Playing = msg.Playing
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	action := "暂停了播放"
	if msg.Playing {
		action = "继续了播放"
	}
	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice: &roomproto.EventNotice{
			Kind:      "playback_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s %s", conn.nickname, action),
		},
	})
}

func (h *Hub) handleSeek(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可拖动进度")
		return
	}
	if r.playback.Index < 0 || r.playback.Index >= len(r.playback.Queue) {
		h.mu.Unlock()
		return
	}
	pos := msg.PosSec
	if pos < 0 {
		pos = 0
	}
	r.playback.AnchorPosSec = pos
	r.playback.AnchorServerMs = nowMs
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
	})
}

func (h *Hub) handleNext(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	isAutoEnded := msg.Reason == "ended"
	if !isAutoEnded && !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可切歌")
		return
	}
	if len(r.playback.Queue) == 0 {
		h.mu.Unlock()
		return
	}
	// 自动播完切歌去重：多人几乎同时上报 ended，仅响应匹配当前版本号的第一次。
	if isAutoEnded && msg.FromRev > 0 && msg.FromRev != r.rev {
		h.mu.Unlock()
		return
	}

	nextIdx := r.playback.Index
	if isAutoEnded && r.playback.LoopMode == 1 {
		// 单曲循环
		if nextIdx < 0 || nextIdx >= len(r.playback.Queue) {
			nextIdx = 0
		}
	} else if r.playback.LoopMode == 2 && len(r.playback.Queue) > 1 {
		// 随机播放
		nextIdx = mrand.IntN(len(r.playback.Queue) - 1)
		if nextIdx >= r.playback.Index {
			nextIdx++
		}
	} else {
		nextIdx = (r.playback.Index + 1) % len(r.playback.Queue)
	}
	r.playback.Index = nextIdx
	r.playback.Playing = true
	r.playback.AnchorPosSec = 0
	r.playback.AnchorServerMs = nowMs
	r.rev++
	title := r.playback.Queue[nextIdx].Track.DisplayTitle()
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	var notice *roomproto.EventNotice
	if !isAutoEnded {
		notice = &roomproto.EventNotice{
			Kind:      "track_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 切到下一首《%s》", conn.nickname, title),
		}
	}
	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice:    notice,
	})
}

func (h *Hub) handlePrev(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可切歌")
		return
	}
	if len(r.playback.Queue) == 0 {
		h.mu.Unlock()
		return
	}
	curPos := r.playback.TargetPosition(nowMs)
	var notice *roomproto.EventNotice
	if curPos > 5 {
		r.playback.AnchorPosSec = 0
		r.playback.AnchorServerMs = nowMs
	} else {
		prevIdx := r.playback.Index - 1
		if prevIdx < 0 {
			prevIdx = len(r.playback.Queue) - 1
		}
		r.playback.Index = prevIdx
		r.playback.Playing = true
		r.playback.AnchorPosSec = 0
		r.playback.AnchorServerMs = nowMs
		notice = &roomproto.EventNotice{
			Kind:      "track_changed",
			ActorID:   conn.id,
			ActorName: conn.nickname,
			Message:   fmt.Sprintf("%s 切回上一首《%s》", conn.nickname, r.playback.Queue[prevIdx].Track.DisplayTitle()),
		}
	}
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:      roomproto.SrvState,
		ServerMs:  nowMs,
		State:     &state,
		ForceSeek: true,
		Notice:    notice,
	})
}

func (h *Hub) handleSetSpeed(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	speed := clampSpeed(msg.Speed)
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可调整倍速")
		return
	}
	r.settlePositionLocked(nowMs)
	r.playback.Speed = speed
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
	})
}

func (h *Hub) handleSetLoopMode(conn *clientConn, msg roomproto.ClientMessage) {
	nowMs := h.cfg.Now().UnixMilli()
	mode := clampLoopMode(msg.LoopMode)
	h.mu.Lock()
	r, ok := h.rooms[conn.roomCode]
	if !ok {
		h.mu.Unlock()
		return
	}
	if !h.canControlLocked(r, conn) {
		h.mu.Unlock()
		h.sendError(conn, roomproto.ErrPermissionDenied, "当前为房主主控模式，仅房主可切换循环模式")
		return
	}
	if r.playback.LoopMode == mode {
		h.mu.Unlock()
		return
	}
	r.playback.LoopMode = mode
	r.rev++
	state := r.snapshotLocked(h.cfg.MaxRoomMembers)
	targets := append([]*clientConn(nil), r.members...)
	h.mu.Unlock()

	h.broadcast(targets, roomproto.ServerMessage{
		Type:     roomproto.SrvState,
		ServerMs: nowMs,
		State:    &state,
	})
}

func (h *Hub) sendMsg(conn *clientConn, msg roomproto.ServerMessage) {
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	if !conn.enqueue(data) {
		_ = conn.ws.Close(websocket.StatusPolicyViolation, "slow consumer")
	}
}

func (h *Hub) sendError(conn *clientConn, code, message string) {
	h.sendMsg(conn, roomproto.ServerMessage{
		Type:      roomproto.SrvError,
		ServerMs:  h.cfg.Now().UnixMilli(),
		ErrorCode: code,
		Message:   message,
	})
}

func (h *Hub) broadcast(targets []*clientConn, msg roomproto.ServerMessage) {
	if len(targets) == 0 {
		return
	}
	data, err := json.Marshal(msg)
	if err != nil {
		return
	}
	for _, c := range targets {
		if !c.enqueue(data) {
			_ = c.ws.Close(websocket.StatusPolicyViolation, "slow consumer")
		}
	}
}

func (h *Hub) generateUniqueCodeLocked() (string, error) {
	alpha := roomproto.CodeAlphabet
	maxN := big.NewInt(int64(len(alpha)))
	buf := make([]byte, roomproto.CodeLength)
	for attempt := 0; attempt < 64; attempt++ {
		for i := range buf {
			n, err := rand.Int(rand.Reader, maxN)
			if err != nil {
				return "", err
			}
			buf[i] = alpha[n.Int64()]
		}
		code := string(buf)
		if _, exists := h.rooms[code]; !exists {
			return code, nil
		}
	}
	return "", errors.New("room code space exhausted")
}

func sanitizeClientID(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= 6 && len(s) <= 64 {
		valid := true
		for i := 0; i < len(s); i++ {
			ch := s[i]
			if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '-' || ch == '_') {
				valid = false
				break
			}
		}
		if valid {
			return s
		}
	}
	var b [8]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("u%x", binary.BigEndian.Uint64(b[:]))
}

// newConnSecret 生成服务端签发的随机成员凭证，仅随 Welcome 下发给对应连接，
// 用于断线重连时证明身份，避免公开的成员 ID 被冒用。
func newConnSecret() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		// crypto/rand 失败极罕见；退化为进程内唯一值，保证不会为空。
		return fmt.Sprintf("s%x", time.Now().UnixNano())
	}
	return fmt.Sprintf("s%x", b[:])
}

// newMemberID 生成服务端成员 ID（用于 clientID 冲突时改派）。
func newMemberID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("u%x", time.Now().UnixNano())
	}
	return fmt.Sprintf("u%x", binary.BigEndian.Uint64(b[:]))
}

func clampSpeed(s float64) float64 {
	if s < 0.5 || s > 2.0 {
		return 1.0
	}
	return s
}

func clampLoopMode(m int) int {
	if m < 0 || m > 2 {
		return 0
	}
	return m
}

func capTracksForRoom(tracks []bilibili.Track, startIndex int, maxSize int) ([]bilibili.Track, int) {
	if maxSize <= 0 || len(tracks) <= maxSize {
		return tracks, startIndex
	}
	if startIndex < 0 || startIndex >= len(tracks) {
		startIndex = 0
	}
	end := startIndex + maxSize
	if end > len(tracks) {
		end = len(tracks)
		start := end - maxSize
		if start < 0 {
			start = 0
		}
		return tracks[start:end], startIndex - start
	}
	return tracks[startIndex:end], 0
}

func insertQueueItem(queue []roomproto.QueueItem, insertAt int, item roomproto.QueueItem, maxSize int, currentIdx *int) []roomproto.QueueItem {
	if insertAt < 0 {
		insertAt = 0
	}
	if insertAt > len(queue) {
		insertAt = len(queue)
	}
	queue = append(queue, roomproto.QueueItem{})
	copy(queue[insertAt+1:], queue[insertAt:])
	queue[insertAt] = item
	if currentIdx != nil && *currentIdx >= insertAt {
		*currentIdx++
	}
	if maxSize > 0 && len(queue) > maxSize {
		// 优先移除队列末尾，若当前播放就在末尾则移除最旧的头部。
		if currentIdx != nil && *currentIdx == len(queue)-1 {
			queue = queue[1:]
			*currentIdx--
		} else {
			queue = queue[:len(queue)-1]
		}
	}
	return queue
}
