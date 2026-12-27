package comments

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/bilibili"
)

// Source 表示评论来源平台。
type Source string

const (
	SourceNetEase  Source = "netease"
	SourceBilibili Source = "bilibili"
)

// SortMode 表示评论排序方式。
type SortMode string

const (
	SortHot       SortMode = "hot"
	SortLatest    SortMode = "latest"
	SortRecommend SortMode = "recommend"
)

// QuotedComment 表示被引用/被回复的原评论（beReplied）。
type QuotedComment struct {
	ID      string
	Author  string
	Content string
	Deleted bool
}

// TimestampRef 表示评论正文里可点击跳转的时间点（如 B 站评论中的 "02:15"）。
type TimestampRef struct {
	Label   string
	Seconds int
}

// Comment 是网易云音乐与 B 站评论统一后的展示模型（严格只读）。
type Comment struct {
	ID             string
	Source         Source
	Author         string
	AvatarURL      string
	Content        string
	RawContent     string
	TimeStr        string
	Timestamp      int64 // Unix 秒
	LikedCount     int
	IPLocation     string
	Pinned         bool
	ReplyCount     int
	BeReplied      *QuotedComment
	PreviewReplies []Comment
	Timestamps     []TimestampRef
}

// Equal 比较两条评论的全部展示与身份字段（含引用评论值比较、预览回复与时间戳切片），
// 供 MyGo ui.For / ui.List / ui.Store 直接判等并避免反射开销或无效行重建。
func (c Comment) Equal(o Comment) bool {
	if c.ID != o.ID ||
		c.Source != o.Source ||
		c.Author != o.Author ||
		c.AvatarURL != o.AvatarURL ||
		c.Content != o.Content ||
		c.RawContent != o.RawContent ||
		c.TimeStr != o.TimeStr ||
		c.Timestamp != o.Timestamp ||
		c.LikedCount != o.LikedCount ||
		c.IPLocation != o.IPLocation ||
		c.Pinned != o.Pinned ||
		c.ReplyCount != o.ReplyCount {
		return false
	}
	if (c.BeReplied == nil) != (o.BeReplied == nil) || (c.BeReplied != nil && *c.BeReplied != *o.BeReplied) {
		return false
	}
	return slices.Equal(c.Timestamps, o.Timestamps) &&
		slices.EqualFunc(c.PreviewReplies, o.PreviewReplies, Comment.Equal)
}

// Page 表示一页评论数据及游标分页信息。
type Page struct {
	Source       Source
	Sort         SortMode
	ResourceID   string
	TotalCount   int
	HasMore      bool
	NextCursor   string
	NextPage     int
	GuestLimited bool
	Comments     []Comment
}

// Equal 比较两页评论数据的全部字段与评论列表。
func (p Page) Equal(o Page) bool {
	return p.Source == o.Source &&
		p.Sort == o.Sort &&
		p.ResourceID == o.ResourceID &&
		p.TotalCount == o.TotalCount &&
		p.HasMore == o.HasMore &&
		p.NextCursor == o.NextCursor &&
		p.NextPage == o.NextPage &&
		p.GuestLimited == o.GuestLimited &&
		slices.EqualFunc(p.Comments, o.Comments, Comment.Equal)
}

// FloorPage 表示某条主评论下的楼中楼回复页。
type FloorPage struct {
	Source     Source
	ParentID   string
	TotalCount int
	HasMore    bool
	NextCursor string
	NextPage   int
	Owner      *Comment
	Replies    []Comment
}

// Equal 比较两页楼中楼回复数据的全部字段。
func (f FloorPage) Equal(o FloorPage) bool {
	if f.Source != o.Source ||
		f.ParentID != o.ParentID ||
		f.TotalCount != o.TotalCount ||
		f.HasMore != o.HasMore ||
		f.NextCursor != o.NextCursor ||
		f.NextPage != o.NextPage {
		return false
	}
	if (f.Owner == nil) != (o.Owner == nil) || (f.Owner != nil && !f.Owner.Equal(*o.Owner)) {
		return false
	}
	return slices.EqualFunc(f.Replies, o.Replies, Comment.Equal)
}

type cacheEntry struct {
	page      *Page
	expiresAt time.Time
}

// Service 提供网易云音乐与 B 站双源只读评论拉取与会话内短时缓存。
type Service struct {
	httpClient         *http.Client
	bili               *bilibili.Client
	neteaseBaseURL     string
	neteaseEAPIBaseURL string

	cacheMu    sync.Mutex
	cache      map[string]cacheEntry
	cacheOrder []string
	cacheTTL   time.Duration
	cacheMax   int
}

// NewService 创建双源评论服务；bili 可为空（无头或仅测网易云时）。
func NewService(bili *bilibili.Client) *Service {
	return &Service{
		httpClient: &http.Client{
			Transport: netproxy.Transport(),
			Timeout:   10 * time.Second,
		},
		bili:               bili,
		neteaseBaseURL:     "https://music.163.com",
		neteaseEAPIBaseURL: "https://interface.music.163.com",
		cache:              make(map[string]cacheEntry),
		cacheTTL:           5 * time.Minute,
		cacheMax:           24,
	}
}

func (s *Service) cacheKey(src Source, resourceID string, sort SortMode) string {
	return string(src) + "|" + strings.TrimSpace(resourceID) + "|" + string(sort)
}

func (s *Service) getCachedPage(src Source, resourceID string, sort SortMode) (*Page, bool) {
	key := s.cacheKey(src, resourceID, sort)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	ent, ok := s.cache[key]
	if !ok || ent.page == nil {
		return nil, false
	}
	if time.Now().After(ent.expiresAt) {
		delete(s.cache, key)
		return nil, false
	}
	return clonePage(ent.page), true
}

func (s *Service) putCachedPage(src Source, resourceID string, sort SortMode, p *Page) {
	if p == nil {
		return
	}
	key := s.cacheKey(src, resourceID, sort)
	s.cacheMu.Lock()
	defer s.cacheMu.Unlock()
	if _, exists := s.cache[key]; !exists {
		if len(s.cacheOrder) >= s.cacheMax && len(s.cacheOrder) > 0 {
			evict := s.cacheOrder[0]
			s.cacheOrder = s.cacheOrder[1:]
			delete(s.cache, evict)
		}
		s.cacheOrder = append(s.cacheOrder, key)
	}
	s.cache[key] = cacheEntry{
		page:      clonePage(p),
		expiresAt: time.Now().Add(s.cacheTTL),
	}
}

// InvalidateCache 清空会话内评论缓存（例如手动刷新或登录态变化后）。
func (s *Service) InvalidateCache() {
	s.cacheMu.Lock()
	s.cache = make(map[string]cacheEntry)
	s.cacheOrder = nil
	s.cacheMu.Unlock()
}

func clonePage(p *Page) *Page {
	if p == nil {
		return nil
	}
	cp := *p
	if len(p.Comments) > 0 {
		cp.Comments = make([]Comment, len(p.Comments))
		for i, c := range p.Comments {
			cc := c
			if c.BeReplied != nil {
				q := *c.BeReplied
				cc.BeReplied = &q
			}
			if len(c.PreviewReplies) > 0 {
				cc.PreviewReplies = append([]Comment(nil), c.PreviewReplies...)
			}
			if len(c.Timestamps) > 0 {
				cc.Timestamps = append([]TimestampRef(nil), c.Timestamps...)
			}
			cp.Comments[i] = cc
		}
	}
	return &cp
}
