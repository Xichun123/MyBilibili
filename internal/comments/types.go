package comments

import (
	"net/http"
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
