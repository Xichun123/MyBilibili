package comments

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"mybilibili/internal/bilibili"
)

// FetchBilibili 拉取指定 B 站视频（Track）的一页评论。
// 若 track.AID 尚未填充，会自动调用 VideoDetail 解析一次。
func (s *Service) FetchBilibili(ctx context.Context, track bilibili.Track, sort SortMode, nextOffset string) (*Page, int64, error) {
	if s.bili == nil {
		return nil, 0, fmt.Errorf("comments: bilibili client unavailable")
	}
	aid := track.AID
	if aid <= 0 && track.BVID != "" {
		detail, err := s.bili.VideoDetail(ctx, track.BVID)
		if err != nil {
			return nil, 0, err
		}
		aid = detail.AID
	}
	if aid <= 0 {
		return nil, 0, fmt.Errorf("comments: missing bilibili aid")
	}
	if sort != SortLatest {
		sort = SortHot
	}
	resID := strconv.FormatInt(aid, 10)
	if nextOffset == "" {
		if cached, ok := s.getCachedPage(SourceBilibili, resID, sort); ok {
			return cached, aid, nil
		}
	}

	mode := 3
	if sort == SortLatest {
		mode = 2
	}
	raw, err := s.bili.VideoReplies(ctx, aid, mode, nextOffset)
	if err != nil {
		return nil, aid, err
	}

	now := time.Now()
	items := make([]Comment, 0, len(raw.Replies))
	for _, r := range raw.Replies {
		items = append(items, convertBiliReply(r, track.Duration, now))
	}

	page := &Page{
		Source:       SourceBilibili,
		Sort:         sort,
		ResourceID:   resID,
		TotalCount:   raw.Total,
		HasMore:      !raw.IsEnd && raw.NextOffset != "",
		NextCursor:   raw.NextOffset,
		GuestLimited: raw.GuestLimited,
		Comments:     items,
	}
	if nextOffset == "" {
		s.putCachedPage(SourceBilibili, resID, sort, page)
	}
	return page, aid, nil
}

// FetchBilibiliFloor 拉取 B 站某条主评论的楼中楼回复（page 从 1 开始）。
func (s *Service) FetchBilibiliFloor(ctx context.Context, aid int64, rootID string, page, trackDuration int) (*FloorPage, error) {
	if s.bili == nil {
		return nil, fmt.Errorf("comments: bilibili client unavailable")
	}
	rpid, err := strconv.ParseInt(strings.TrimSpace(rootID), 10, 64)
	if err != nil || rpid <= 0 || aid <= 0 {
		return nil, fmt.Errorf("comments: invalid bilibili floor ids")
	}
	if page <= 0 {
		page = 1
	}
	raw, err := s.bili.VideoReplySubReplies(ctx, aid, rpid, page)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	replies := make([]Comment, 0, len(raw.Replies))
	for _, r := range raw.Replies {
		replies = append(replies, convertBiliReply(r, trackDuration, now))
	}
	return &FloorPage{
		Source:     SourceBilibili,
		ParentID:   rootID,
		TotalCount: raw.Total,
		HasMore:    !raw.IsEnd,
		NextPage:   page + 1,
		Replies:    replies,
	}, nil
}

func convertBiliReply(r bilibili.VideoReply, trackDuration int, now time.Time) Comment {
	content := FormatCommentText(r.Content, SourceBilibili)
	author := strings.TrimSpace(r.Author)
	if author == "" {
		author = "B站用户"
	}
	var previews []Comment
	if len(r.Replies) > 0 {
		previews = make([]Comment, 0, len(r.Replies))
		for _, sub := range r.Replies {
			previews = append(previews, convertBiliReply(sub, trackDuration, now))
		}
	}
	return Comment{
		ID:             strconv.FormatInt(r.RPID, 10),
		Source:         SourceBilibili,
		Author:         author,
		AvatarURL:      NormalizeAvatarURL(r.Avatar),
		Content:        content,
		RawContent:     r.Content,
		TimeStr:        FormatRelativeTime(r.CTime, now),
		Timestamp:      r.CTime,
		LikedCount:     r.Likes,
		IPLocation:     r.IPLocation,
		Pinned:         r.Pinned,
		ReplyCount:     r.ReplyCount,
		PreviewReplies: previews,
		Timestamps:     ExtractTimestamps(content, trackDuration),
	}
}
