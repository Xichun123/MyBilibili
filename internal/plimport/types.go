package plimport

import (
	"slices"

	"mybilibili/internal/bilibili"
)

// Platform 表示外部歌单的来源平台。
type Platform string

const (
	PlatformUnknown Platform = ""
	PlatformNetEase Platform = "netease"
	PlatformQQ      Platform = "qq"
	PlatformKugou   Platform = "kugou"
	PlatformKuwo    Platform = "kuwo"
	PlatformQishui  Platform = "qishui"
	PlatformSpotify Platform = "spotify"
	PlatformApple   Platform = "apple"
	PlatformText    Platform = "text"
)

// Label 返回面向界面的中文平台名称。
func (p Platform) Label() string {
	switch p {
	case PlatformNetEase:
		return "网易云音乐"
	case PlatformQQ:
		return "QQ 音乐"
	case PlatformKugou:
		return "酷狗音乐"
	case PlatformKuwo:
		return "酷我音乐"
	case PlatformQishui:
		return "汽水音乐"
	case PlatformSpotify:
		return "Spotify"
	case PlatformApple:
		return "Apple Music"
	case PlatformText:
		return "文本 / 文件"
	default:
		return "未知来源"
	}
}

// NumericPlatformChoices 返回纯数字 ID 歧义场景下供用户选择的平台顺序。
func NumericPlatformChoices() []Platform {
	return []Platform{
		PlatformNetEase,
		PlatformQQ,
		PlatformKugou,
		PlatformKuwo,
	}
}

// InputKind 描述对用户输入内容的初步识别结果。
type InputKind int

const (
	InputEmpty InputKind = iota
	InputURL
	InputKugouCode
	InputAmbiguousNumeric
	InputText
)

// DetectedInput 保存输入识别结果，供界面实时展示来源徽章与渐进式选项。
type DetectedInput struct {
	Kind      InputKind
	Platform  Platform
	RawURL    string
	ID        string
	LineCount int
	Summary   string
}

// ParseOptions 控制解析外部歌单时的附加行为。
type ParseOptions struct {
	PlatformHint    Platform // 纯数字 ID 时由用户指定的平台
	SwapArtistTitle bool     // 纯文本解析时互换歌名与歌手
	DefaultName     string   // 文本或文件导入时的默认歌单名（如文件名）
}

// SourceTrack 表示从外部平台或文本/文件解析出的单条原始曲目。
type SourceTrack struct {
	Index       int    `json:"index"`
	ID          string `json:"id,omitempty"` // 原平台歌曲 ID（如网易云 songID）
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album,omitempty"`
	DurationSec int    `json:"duration_sec,omitempty"`
	CoverURL    string `json:"cover_url,omitempty"`
}

// SourcePlaylist 表示解析完成的外部歌单元数据与完整曲目列表。
type SourcePlaylist struct {
	Platform    Platform      `json:"platform"`
	SourceID    string        `json:"source_id,omitempty"`
	Name        string        `json:"name"`
	Creator     string        `json:"creator,omitempty"`
	CoverURL    string        `json:"cover_url,omitempty"`
	Description string        `json:"description,omitempty"`
	TotalCount  int           `json:"total_count"`
	Truncated   bool          `json:"truncated,omitempty"`
	Warning     string        `json:"warning,omitempty"`
	Tracks      []SourceTrack `json:"tracks"`
}

// Equal 比较两份外部歌单解析结果的全部字段与曲目列表。
func (p SourcePlaylist) Equal(o SourcePlaylist) bool {
	return p.Platform == o.Platform &&
		p.SourceID == o.SourceID &&
		p.Name == o.Name &&
		p.Creator == o.Creator &&
		p.CoverURL == o.CoverURL &&
		p.Description == o.Description &&
		p.TotalCount == o.TotalCount &&
		p.Truncated == o.Truncated &&
		p.Warning == o.Warning &&
		slices.Equal(p.Tracks, o.Tracks)
}

// MatchStatus 表示单首源曲目在 B 站的匹配状态。
type MatchStatus int

const (
	MatchPending   MatchStatus = iota // 等待匹配
	MatchRunning                      // 正在搜索匹配
	MatchMatched                      // 高置信度匹配
	MatchReview                       // 已匹配但建议人工确认（如时长偏差较大/无时长校验/疑似翻唱）
	MatchUnmatched                    // 未找到可信结果
	MatchError                        // 搜索出错（如限流或网络异常）
)

// MatchCandidate 表示单首曲目在 B 站搜索得到的候选视频与评分详情。
type MatchCandidate struct {
	Track     bilibili.Track
	Score     float64
	Reason    string
	TypeID    int
	TypeName  string
	PlayCount int
	Favorites int
}

// MatchResult 记录单首源曲目在 B 站的完整匹配状态与缓存候选项。
type MatchResult struct {
	Source           SourceTrack
	Status           MatchStatus
	Selected         *bilibili.Track
	SelectedIdx      int // 对应 Candidates 下标；手动选择站外搜出结果时可为 -1
	Candidates       []MatchCandidate
	ConfidenceReason string
	Err              string
	DuplicateOf      int // >= 0 表示与列表中较早下标的选中曲目指向同一 B 站视频
}

// Equal 比较两条导入匹配结果的全部展示与状态字段（含 Selected 值比较与 Candidates 切片），
// 供 MyGo ui.For / ui.List / ui.Store 直接判等。
func (r MatchResult) Equal(o MatchResult) bool {
	if r.Source != o.Source ||
		r.Status != o.Status ||
		r.SelectedIdx != o.SelectedIdx ||
		r.ConfidenceReason != o.ConfidenceReason ||
		r.Err != o.Err ||
		r.DuplicateOf != o.DuplicateOf {
		return false
	}
	if (r.Selected == nil) != (o.Selected == nil) || (r.Selected != nil && *r.Selected != *o.Selected) {
		return false
	}
	return slices.Equal(r.Candidates, o.Candidates)
}
