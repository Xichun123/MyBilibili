package roomproto

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"mybilibili/internal/bilibili"
)

const (
	// DefaultServerURL 是官方默认一起听房间服务地址。
	DefaultServerURL = "https://comusic.ixichun.com"
	// DefaultInviteBaseURL 是一起听官方邀请落地页基础地址。
	DefaultInviteBaseURL = "https://mybilibili.ixichun.com/join"

	CodeLength       = 6
	CodeAlphabet     = "23456789ABCDEFGHJKLMNPQRSTUVWXYZ"
	MaxRoomMembers   = 16
	MaxQueueSize     = 100
	MaxNicknameRunes = 24
	EmptyRoomGrace   = 2 * time.Minute
	MaxMessageBytes  = 128 * 1024
)

// ControlMode 表示房间的播控权限模式。
type ControlMode string

const (
	// ControlModeFree 自由共控：全员可点歌与控制播放。
	ControlModeFree ControlMode = "free"
	// ControlModeHost 房主主控：仅房主可播控，听众可点歌。
	ControlModeHost ControlMode = "host"
)

func (m ControlMode) Valid() bool {
	return m == ControlModeFree || m == ControlModeHost
}

func (m ControlMode) Label() string {
	if m == ControlModeHost {
		return "房主主控"
	}
	return "自由共控"
}

// Member 描述房间内一名在线成员。
type Member struct {
	ID        string `json:"id"`
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatar_url,omitempty"`
	JoinedAt  int64  `json:"joined_at"`
	IsHost    bool   `json:"is_host"`
}

// QueueItem 描述房间共享队列中的一首曲目。
type QueueItem struct {
	ID          string         `json:"id"`
	Track       bilibili.Track `json:"track"`
	AddedByID   string         `json:"added_by_id,omitempty"`
	AddedByName string         `json:"added_by_name,omitempty"`
	AddedAt     int64          `json:"added_at,omitempty"`
}

// PlaybackState 描述房间当前的权威播放状态。
type PlaybackState struct {
	Queue          []QueueItem `json:"queue"`
	Index          int         `json:"index"`
	Playing        bool        `json:"playing"`
	AnchorPosSec   float64     `json:"anchor_pos_sec"`
	AnchorServerMs int64       `json:"anchor_server_ms"`
	Speed          float64     `json:"speed"`
	LoopMode       int         `json:"loop_mode"`
}

// CurrentItem 返回当前正在播放的队列项（若无则返回 nil）。
func (p PlaybackState) CurrentItem() *QueueItem {
	if p.Index < 0 || p.Index >= len(p.Queue) {
		return nil
	}
	item := p.Queue[p.Index]
	return &item
}

// TargetPosition 根据服务端当前时间戳（毫秒）推算目标播放位置（秒）。
func (p PlaybackState) TargetPosition(serverNowMs int64) float64 {
	pos := p.AnchorPosSec
	if pos < 0 {
		pos = 0
	}
	speed := p.Speed
	if speed < 0.5 || speed > 2.0 {
		speed = 1.0
	}
	if p.Playing && p.AnchorServerMs > 0 && serverNowMs > p.AnchorServerMs {
		elapsed := float64(serverNowMs-p.AnchorServerMs) / 1000.0
		pos += elapsed * speed
	}
	if item := p.CurrentItem(); item != nil && item.Track.Duration > 0 {
		maxDur := float64(item.Track.Duration)
		if pos > maxDur {
			pos = maxDur
		}
	}
	if pos < 0 {
		pos = 0
	}
	return pos
}

// RoomState 是服务端广播给客户端的完整房间快照。
type RoomState struct {
	Code        string        `json:"code"`
	Rev         uint64        `json:"rev"`
	ControlMode ControlMode   `json:"control_mode"`
	HostID      string        `json:"host_id"`
	MaxMembers  int           `json:"max_members"`
	Members     []Member      `json:"members"`
	Playback    PlaybackState `json:"playback"`
}

// EventNotice 表示一次状态变更附带的轻提示文案。
type EventNotice struct {
	Kind      string `json:"kind"`
	ActorID   string `json:"actor_id,omitempty"`
	ActorName string `json:"actor_name,omitempty"`
	Message   string `json:"message"`
}

// ClientMessage 是客户端发往服务端的 JSON 消息。
type ClientMessage struct {
	Type           string           `json:"type"`
	Code           string           `json:"code,omitempty"`
	ClientID       string           `json:"client_id,omitempty"`
	Secret         string           `json:"secret,omitempty"`
	Nickname       string           `json:"nickname,omitempty"`
	AvatarURL      string           `json:"avatar_url,omitempty"`
	ControlMode    ControlMode      `json:"control_mode,omitempty"`
	TargetMemberID string           `json:"target_member_id,omitempty"`
	Tracks         []bilibili.Track `json:"tracks,omitempty"`
	Track          *bilibili.Track  `json:"track,omitempty"`
	StartIndex     int              `json:"start_index,omitempty"`
	Index          int              `json:"index,omitempty"`
	PosSec         float64          `json:"pos_sec,omitempty"`
	Playing        bool             `json:"playing,omitempty"`
	Speed          float64          `json:"speed,omitempty"`
	LoopMode       int              `json:"loop_mode,omitempty"`
	FromRev        uint64           `json:"from_rev,omitempty"`
	Reason         string           `json:"reason,omitempty"`
	ClientMs       int64            `json:"client_ms,omitempty"`
}

// ServerMessage 是服务端发往客户端的 JSON 消息。
type ServerMessage struct {
	Type      string       `json:"type"`
	MemberID  string       `json:"member_id,omitempty"`
	Secret    string       `json:"secret,omitempty"`
	ServerMs  int64        `json:"server_ms,omitempty"`
	ClientMs  int64        `json:"client_ms,omitempty"`
	State     *RoomState   `json:"state,omitempty"`
	Notice    *EventNotice `json:"notice,omitempty"`
	ForceSeek bool         `json:"force_seek,omitempty"`
	ErrorCode string       `json:"error_code,omitempty"`
	Message   string       `json:"message,omitempty"`
}

// 常见客户端 -> 服务端消息类型常量。
const (
	MsgHelloCreate    = "hello_create"
	MsgHelloJoin      = "hello_join"
	MsgPing           = "ping"
	MsgUpdateProfile  = "update_profile"
	MsgSetControlMode = "set_control_mode"
	MsgTransferHost   = "transfer_host"
	MsgPlayQueue      = "play_queue"
	MsgPlaySingle     = "play_single"
	MsgEnqueueNext    = "enqueue_next"
	MsgPlayAt         = "play_at"
	MsgRemoveAt       = "remove_at"
	MsgSetPlaying     = "set_playing"
	MsgSeek           = "seek"
	MsgNext           = "next"
	MsgPrev           = "prev"
	MsgSetSpeed       = "set_speed"
	MsgSetLoopMode    = "set_loop_mode"
	MsgLeave          = "leave"
)

// 常见服务端 -> 客户端消息类型常量。
const (
	SrvWelcome = "welcome"
	SrvState   = "state"
	SrvPong    = "pong"
	SrvError   = "error"
)

// 错误码常量。
const (
	ErrRoomNotFound     = "room_not_found"
	ErrRoomFull         = "room_full"
	ErrServerBusy       = "server_busy"
	ErrPermissionDenied = "permission_denied"
	ErrRateLimited      = "rate_limited"
	ErrInvalidRequest   = "invalid_request"
)

// SanitizeNickname 规整并截断成员昵称。
func SanitizeNickname(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" {
		return "听友"
	}
	if utf8.RuneCountInString(s) > MaxNicknameRunes {
		runes := []rune(s)
		s = strings.TrimSpace(string(runes[:MaxNicknameRunes]))
		if s == "" {
			return "听友"
		}
	}
	return s
}

// SanitizeAvatarURL 仅保留安全的 http/https 头像地址。
func SanitizeAvatarURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > 512 {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return s
}

var (
	roomCodeURLRe     = regexp.MustCompile(`(?i)(?:mybilibili://room/|/join/)([2-9A-HJ-NP-Z]{6})(?:[/?#\s]|$)`)
	roomCodeLabeledRe = regexp.MustCompile(`(?i)(?:房间号|room|code)\s*[:：#]?\s*([2-9A-HJ-NP-Z]{6})\b`)
	roomCodeTokenRe   = regexp.MustCompile(`(?i)\b([2-9A-HJ-NP-Z]{6})\b`)
)

// IsValidRoomCode 检查是否为合法的 6 位房间号。
func IsValidRoomCode(code string) bool {
	if len(code) != CodeLength {
		return false
	}
	for i := 0; i < len(code); i++ {
		if !strings.ContainsRune(CodeAlphabet, rune(code[i])) {
			return false
		}
	}
	return true
}

// ParseRoomCode 从纯房间号、邀请链接、deep link 或中文邀请口令中提取标准大写 6 位房间号。
func ParseRoomCode(input string) string {
	s := strings.TrimSpace(input)
	if s == "" {
		return ""
	}
	// 先尝试整体去除空白和短横线后直接匹配
	compact := strings.ToUpper(strings.NewReplacer(" ", "", "-", "", "\t", "", "\r", "", "\n", "").Replace(s))
	if IsValidRoomCode(compact) {
		return compact
	}
	if m := roomCodeURLRe.FindStringSubmatch(s); len(m) == 2 {
		cand := strings.ToUpper(m[1])
		if IsValidRoomCode(cand) {
			return cand
		}
	}
	if m := roomCodeLabeledRe.FindStringSubmatch(s); len(m) == 2 {
		cand := strings.ToUpper(m[1])
		if IsValidRoomCode(cand) {
			return cand
		}
	}
	if m := roomCodeTokenRe.FindStringSubmatch(s); len(m) == 2 {
		cand := strings.ToUpper(m[1])
		if IsValidRoomCode(cand) {
			return cand
		}
	}
	return ""
}

// IsExplicitRoomInvite 判断文本是否为明确的一起听邀请链接或带标签的口令，避免将普通 6 位英文词误判为房间号。
func IsExplicitRoomInvite(input string) bool {
	s := strings.TrimSpace(input)
	if s == "" {
		return false
	}
	if m := roomCodeURLRe.FindStringSubmatch(s); len(m) == 2 && IsValidRoomCode(strings.ToUpper(m[1])) {
		return true
	}
	if m := roomCodeLabeledRe.FindStringSubmatch(s); len(m) == 2 && IsValidRoomCode(strings.ToUpper(m[1])) {
		return true
	}
	return false
}

// FormatInviteURL 生成可点击直达官网邀请落地页的分享链接。
func FormatInviteURL(code string, currentTrackTitle string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	base := DefaultInviteBaseURL + "/" + code
	title := strings.TrimSpace(currentTrackTitle)
	if title == "" {
		return base
	}
	if runes := []rune(title); len(runes) > 36 {
		title = strings.TrimSpace(string(runes[:36]))
	}
	return base + "?title=" + url.QueryEscape(title)
}

// FormatInviteText 生成包含官网直达链接与房间号的中文邀请口令。
func FormatInviteText(code string, currentTrackTitle string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	title := strings.TrimSpace(currentTrackTitle)
	inviteURL := FormatInviteURL(code, title)
	if title != "" {
		return fmt.Sprintf("来 MyBilibili 一起听《%s》吧！打开 %s 或复制本条口令打开「一起听」一键加入（房间号：%s）", title, inviteURL, code)
	}
	return fmt.Sprintf("来 MyBilibili 一起听歌吧！打开 %s 或复制本条口令打开「一起听」一键加入（房间号：%s）", inviteURL, code)
}

// NormalizeServerURL 规整用户填写或默认的房间服务器地址，返回 WebSocket 连接地址与健康检查地址。
func NormalizeServerURL(raw string) (wsURL string, healthURL string, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		s = DefaultServerURL
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", "", fmt.Errorf("服务器地址格式无效: %w", err)
	}
	if u.Host == "" {
		return "", "", errors.New("服务器地址缺少主机名")
	}

	wsScheme := ""
	httpScheme := ""
	switch strings.ToLower(u.Scheme) {
	case "https", "wss":
		wsScheme = "wss"
		httpScheme = "https"
	case "http", "ws":
		wsScheme = "ws"
		httpScheme = "http"
	default:
		return "", "", fmt.Errorf("不支持的协议: %s", u.Scheme)
	}

	basePath := strings.TrimRight(u.Path, "/")
	basePath = strings.TrimSuffix(basePath, "/ws")

	wsCopy := *u
	wsCopy.Scheme = wsScheme
	wsCopy.Path = basePath + "/ws"
	wsCopy.RawQuery = ""
	wsCopy.Fragment = ""

	httpCopy := *u
	httpCopy.Scheme = httpScheme
	httpCopy.Path = basePath + "/healthz"
	httpCopy.RawQuery = ""
	httpCopy.Fragment = ""

	return wsCopy.String(), httpCopy.String(), nil
}
