package bilibili

import (
	"fmt"
	"strings"
	"time"
)

// Track 表示一首可播放曲目的最小单元，以 (BVID, CID) 联合唯一标识。
// 单 P 视频视为 TotalPages == 1 的特例。
type Track struct {
	BVID       string `json:"bvid"`
	AID        int64  `json:"aid,omitempty"`
	CID        int64  `json:"cid"`
	Title      string `json:"title"`
	PartTitle  string `json:"part_title,omitempty"`
	Artist     string `json:"artist"`
	ArtistMID  int64  `json:"artist_mid,omitempty"`
	CoverURL   string `json:"cover_url"`
	Duration   int    `json:"duration"` // 秒
	Page       int    `json:"page,omitempty"`
	TotalPages int    `json:"total_pages,omitempty"`
	Source     string `json:"source,omitempty"`
}

// Key 返回单曲的唯一键。
func (t Track) Key() string {
	if t.CID > 0 {
		return fmt.Sprintf("%s:%d", t.BVID, t.CID)
	}
	return t.BVID
}

// DisplayTitle 返回面向听歌界面的展示标题。
// 多 P 视频优先展示分 P 标题，单 P 视频展示稿件标题。
func (t Track) DisplayTitle() string {
	if t.TotalPages > 1 && strings.TrimSpace(t.PartTitle) != "" {
		return strings.TrimSpace(t.PartTitle)
	}
	return strings.TrimSpace(t.Title)
}

// Subtitle 返回副标题（艺人名，多 P 时附带外层合集标题）。
func (t Track) Subtitle() string {
	if t.TotalPages > 1 && strings.TrimSpace(t.PartTitle) != "" && strings.TrimSpace(t.Title) != "" && t.PartTitle != t.Title {
		if t.Artist != "" {
			return t.Artist + " · " + t.Title
		}
		return t.Title
	}
	return t.Artist
}

// VideoPage 表示多 P 视频中的单个分 P。
type VideoPage struct {
	CID      int64  `json:"cid"`
	Page     int    `json:"page"`
	Part     string `json:"part"`
	Duration int    `json:"duration"`
}

// SeasonEpisode 表示合集中的单个视频。
type SeasonEpisode struct {
	BVID     string `json:"bvid"`
	AID      int64  `json:"aid"`
	CID      int64  `json:"cid"`
	Title    string `json:"title"`
	CoverURL string `json:"cover_url"`
	Duration int    `json:"duration"`
}

// SeasonInfo 表示 B 站合集信息。
type SeasonInfo struct {
	ID       int64           `json:"id"`
	MID      int64           `json:"mid"`
	Title    string          `json:"title"`
	CoverURL string          `json:"cover_url"`
	Episodes []SeasonEpisode `json:"episodes,omitempty"`
}

// VideoDetail 表示视频详情与分 P 信息。
type VideoDetail struct {
	BVID      string      `json:"bvid"`
	AID       int64       `json:"aid"`
	CID       int64       `json:"cid"`
	Title     string      `json:"title"`
	Desc      string      `json:"desc"`
	CoverURL  string      `json:"cover_url"`
	Duration  int         `json:"duration"`
	Artist    string      `json:"artist"`
	ArtistMID int64       `json:"artist_mid"`
	Pages     []VideoPage `json:"pages"`
	Season    *SeasonInfo `json:"season,omitempty"`
}

// ToTracks 将视频详情展开为一个或多个单曲。
func (d VideoDetail) ToTracks() []Track {
	if len(d.Pages) == 0 {
		return []Track{{
			BVID:       d.BVID,
			AID:        d.AID,
			CID:        d.CID,
			Title:      d.Title,
			Artist:     d.Artist,
			ArtistMID:  d.ArtistMID,
			CoverURL:   d.CoverURL,
			Duration:   d.Duration,
			Page:       1,
			TotalPages: 1,
		}}
	}
	tracks := make([]Track, 0, len(d.Pages))
	for _, p := range d.Pages {
		dur := p.Duration
		if dur <= 0 {
			dur = d.Duration
		}
		tracks = append(tracks, Track{
			BVID:       d.BVID,
			AID:        d.AID,
			CID:        p.CID,
			Title:      d.Title,
			PartTitle:  p.Part,
			Artist:     d.Artist,
			ArtistMID:  d.ArtistMID,
			CoverURL:   d.CoverURL,
			Duration:   dur,
			Page:       p.Page,
			TotalPages: len(d.Pages),
		})
	}
	return tracks
}

// AudioStream 描述一条 DASH 纯音频流。
type AudioStream struct {
	ID           int      `json:"id"`
	Codec        string   `json:"codec"`
	MimeType     string   `json:"mime_type"`
	Bandwidth    int      `json:"bandwidth"`
	URLs         []string `json:"urls"`
	InitRange    string   `json:"init_range"`
	IndexRange   string   `json:"index_range"`
	QualityLabel string   `json:"quality_label"`
	IsFLAC       bool     `json:"is_flac"`
}

// VideoStream 描述一条 DASH 纯视频流。
type VideoStream struct {
	ID           int      `json:"id"`
	CodecID      int      `json:"codec_id"`
	Codec        string   `json:"codec"`
	MimeType     string   `json:"mime_type"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	FrameRate    string   `json:"frame_rate"`
	Bandwidth    int      `json:"bandwidth"`
	URLs         []string `json:"urls"`
	InitRange    string   `json:"init_range"`
	IndexRange   string   `json:"index_range"`
	QualityLabel string   `json:"quality_label"`
}

// LoudnessInfo 记录服务端可能返回的响度参考元数据。
type LoudnessInfo struct {
	MeasuredI    float64 `json:"measured_i,omitempty"`
	TargetI      float64 `json:"target_i,omitempty"`
	TargetOffset float64 `json:"target_offset,omitempty"`
}

// StreamSet 是一次 playurl 返回的完整音视频流集合。
type StreamSet struct {
	BVID      string        `json:"bvid"`
	CID       int64         `json:"cid"`
	Duration  int           `json:"duration"` // 秒
	Audio     []AudioStream `json:"audio"`
	Video     []VideoStream `json:"video"`
	BestAudio *AudioStream  `json:"best_audio,omitempty"`
	BestVideo *VideoStream  `json:"best_video,omitempty"`
	Loudness  *LoudnessInfo `json:"loudness,omitempty"`
	FetchedAt time.Time     `json:"fetched_at"`
	Deadline  time.Time     `json:"deadline"`
}

// 常用 B 站音频品质档位 ID。
const (
	AudioQualityAuto  = 0     // 自动最高（优先无损 FLAC）
	AudioQualityHiRes = 30251 // Hi-Res 无损 FLAC
	AudioQuality192K  = 30280 // 192K 高品质
	AudioQuality132K  = 30232 // 132K 标准
	AudioQuality64K   = 30216 // 64K 流畅
)

// audioQualityRank 返回音质排序权重（越大越高）。
func audioQualityRank(id int, isFLAC bool) int {
	if isFLAC || id == AudioQualityHiRes {
		return 400
	}
	switch id {
	case AudioQuality192K:
		return 300
	case AudioQuality132K:
		return 200
	case AudioQuality64K:
		return 100
	default:
		return id
	}
}

// AudioOptions 返回按音质从高到低去重后的可选音轨列表。
func (s *StreamSet) AudioOptions() []AudioStream {
	if s == nil || len(s.Audio) == 0 {
		return nil
	}
	seen := make(map[int]bool, len(s.Audio))
	out := make([]AudioStream, 0, len(s.Audio))
	for _, a := range s.Audio {
		if seen[a.ID] {
			continue
		}
		seen[a.ID] = true
		out = append(out, a)
	}
	return out
}

// SelectAudio 按偏好档位从音轨集合中挑选最匹配的一条音轨。
// preferredID 为 0（自动最高）时返回最高可用音质；指定档位不存在时优先回退到不高于该档位的最高音轨。
func (s *StreamSet) SelectAudio(preferredID int) *AudioStream {
	if s == nil {
		return nil
	}
	if len(s.Audio) == 0 {
		if s.BestAudio != nil {
			cp := *s.BestAudio
			return &cp
		}
		return nil
	}
	if preferredID <= 0 {
		cp := s.Audio[0]
		return &cp
	}
	for _, a := range s.Audio {
		if a.ID == preferredID || (preferredID == AudioQualityHiRes && a.IsFLAC) {
			cp := a
			return &cp
		}
	}
	wantRank := audioQualityRank(preferredID, preferredID == AudioQualityHiRes)
	for _, a := range s.Audio {
		if audioQualityRank(a.ID, a.IsFLAC) <= wantRank {
			cp := a
			return &cp
		}
	}
	cp := s.Audio[len(s.Audio)-1]
	return &cp
}

// IsExpiringSoon 判断直链是否已过期或即将在提前窗口内过期。
func (s *StreamSet) IsExpiringSoon(lead time.Duration) bool {
	if s == nil {
		return true
	}
	if !s.Deadline.IsZero() {
		return time.Now().Add(lead).After(s.Deadline)
	}
	// 没有明确 deadline 时，保守按 100 分钟失效计算（B 站常规有效期约 120 分钟）。
	return time.Since(s.FetchedAt) > 100*time.Minute
}

// Session 保存 B 站登录与设备身份凭据。
type Session struct {
	SESSDATA        string    `json:"sessdata,omitempty"`
	BiliJCT         string    `json:"bili_jct,omitempty"`
	DedeUserID      string    `json:"dede_user_id,omitempty"`
	DedeUserIDCkMd5 string    `json:"dede_user_id_ck_md5,omitempty"`
	RefreshToken    string    `json:"refresh_token,omitempty"`
	Buvid3          string    `json:"buvid3,omitempty"`
	Buvid4          string    `json:"buvid4,omitempty"`
	BNut            string    `json:"b_nut,omitempty"`
	BiliTicket      string    `json:"bili_ticket,omitempty"`
	TicketExpireAt  time.Time `json:"ticket_expire_at,omitempty"`
}

// LoggedIn 判断是否已持有用户登录态。
func (s Session) LoggedIn() bool {
	return s.SESSDATA != "" && s.DedeUserID != ""
}

// UserInfo 描述当前登录用户资料。
type UserInfo struct {
	MID      int64  `json:"mid"`
	Name     string `json:"name"`
	Avatar   string `json:"avatar"`
	VIPType  int    `json:"vip_type"` // 0 无, 1 月度, 2 年度
	VIPLabel string `json:"vip_label"`
}

// QRCodeSession 表示一次扫码登录会话。
type QRCodeSession struct {
	URL       string    `json:"url"`
	QRCodeKey string    `json:"qrcode_key"`
	CreatedAt time.Time `json:"created_at"`
}

// QRCodeStatus 描述轮询扫码状态。
type QRCodeStatus int

const (
	QRCodeWaiting QRCodeStatus = iota
	QRCodeScanned
	QRCodeConfirmed
	QRCodeExpired
)

// QRCodePollResult 表示扫码轮询结果。
type QRCodePollResult struct {
	Status  QRCodeStatus
	Message string
	Session Session
}

// Folder 表示收藏夹或订阅合集。
type Folder struct {
	ID         int64  `json:"id"`
	MID        int64  `json:"mid"`
	Title      string `json:"title"`
	CoverURL   string `json:"cover_url"`
	MediaCount int    `json:"media_count"`
	IsSeason   bool   `json:"is_season,omitempty"`
}

// FolderPage 表示分页拉取的一页曲目。
type FolderPage struct {
	Tracks  []Track `json:"tracks"`
	HasMore bool    `json:"has_more"`
}

// SearchOrder 描述 B 站视频搜索排序方式。
type SearchOrder string

const (
	SearchOrderDefault SearchOrder = ""        // 综合排序（totalrank）
	SearchOrderClick   SearchOrder = "click"   // 最多播放
	SearchOrderPubdate SearchOrder = "pubdate" // 最新发布
	SearchOrderStow    SearchOrder = "stow"    // 最多收藏
	SearchOrderDM      SearchOrder = "dm"      // 最多弹幕
)

// SearchPage 表示一次搜索分页返回的视频结果与分页信息。
type SearchPage struct {
	Tracks     []Track `json:"tracks"`
	Page       int     `json:"page"`
	NumPages   int     `json:"num_pages"`
	NumResults int     `json:"num_results"`
	HasMore    bool    `json:"has_more"`
}

// SubtitleTrack 描述 B 站自带的一条字幕轨。
type SubtitleTrack struct {
	Lang    string `json:"lang"`
	LangDoc string `json:"lang_doc"`
	URL     string `json:"url"`
}

// SubtitleCue 描述字幕中的一条时间片段。
type SubtitleCue struct {
	From    float64 `json:"from"`
	To      float64 `json:"to"`
	Content string  `json:"content"`
}
