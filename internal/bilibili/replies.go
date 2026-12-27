package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// VideoReply 表示 B 站视频评论区的一条评论或回复。
type VideoReply struct {
	RPID       int64
	RootID     int64
	Author     string
	Avatar     string
	Content    string
	Likes      int
	CTime      int64
	IPLocation string
	Pinned     bool
	ReplyCount int
	Replies    []VideoReply
}

// Equal 比较两条视频评论的所有展示字段与嵌套回复。
func (r VideoReply) Equal(o VideoReply) bool {
	return r.RPID == o.RPID &&
		r.RootID == o.RootID &&
		r.Author == o.Author &&
		r.Avatar == o.Avatar &&
		r.Content == o.Content &&
		r.Likes == o.Likes &&
		r.CTime == o.CTime &&
		r.IPLocation == o.IPLocation &&
		r.Pinned == o.Pinned &&
		r.ReplyCount == o.ReplyCount &&
		slices.EqualFunc(r.Replies, o.Replies, VideoReply.Equal)
}

// VideoReplyPage 表示 B 站视频评论区的一页数据。
type VideoReplyPage struct {
	Total        int
	IsEnd        bool
	NextOffset   string
	GuestLimited bool
	Replies      []VideoReply
}

// Equal 比较两页视频评论数据。
func (p VideoReplyPage) Equal(o VideoReplyPage) bool {
	return p.Total == o.Total &&
		p.IsEnd == o.IsEnd &&
		p.NextOffset == o.NextOffset &&
		p.GuestLimited == o.GuestLimited &&
		slices.EqualFunc(p.Replies, o.Replies, VideoReply.Equal)
}

type rawBiliReply struct {
	RPID    int64 `json:"rpid"`
	Root    int64 `json:"root"`
	Like    int   `json:"like"`
	CTime   int64 `json:"ctime"`
	RCount  int   `json:"rcount"`
	Member  struct {
		Uname  string `json:"uname"`
		Avatar string `json:"avatar"`
	} `json:"member"`
	Content struct {
		Message string `json:"message"`
	} `json:"content"`
	ReplyControl struct {
		Location string `json:"location"`
	} `json:"reply_control"`
	Replies []rawBiliReply `json:"replies"`
}

func convertRawBiliReply(r rawBiliReply, pinned bool) VideoReply {
	loc := strings.TrimSpace(r.ReplyControl.Location)
	loc = strings.TrimPrefix(loc, "IP属地：")
	loc = strings.TrimPrefix(loc, "IP属地:")
	loc = strings.TrimSpace(loc)

	out := VideoReply{
		RPID:       r.RPID,
		RootID:     r.Root,
		Author:     strings.TrimSpace(r.Member.Uname),
		Avatar:     normalizeImageURL(r.Member.Avatar),
		Content:    strings.TrimSpace(r.Content.Message),
		Likes:      r.Like,
		CTime:      r.CTime,
		IPLocation: loc,
		Pinned:     pinned,
		ReplyCount: r.RCount,
	}
	if len(r.Replies) > 0 {
		out.Replies = make([]VideoReply, 0, len(r.Replies))
		for _, sub := range r.Replies {
			if strings.TrimSpace(sub.Content.Message) == "" {
				continue
			}
			out.Replies = append(out.Replies, convertRawBiliReply(sub, false))
		}
	}
	return out
}

// VideoReplies 拉取指定视频（aid）的一页评论。
// mode: 3=按热度（默认），2=按时间；nextOffset 为空表示首页。
func (c *Client) VideoReplies(ctx context.Context, aid int64, mode int, nextOffset string) (*VideoReplyPage, error) {
	if aid <= 0 {
		return nil, fmt.Errorf("bilibili: invalid aid %d", aid)
	}
	if mode != 2 && mode != 3 {
		mode = 3
	}
	pagBytes, _ := json.Marshal(struct {
		Offset string `json:"offset"`
	}{Offset: nextOffset})

	params := map[string]string{
		"oid":            strconv.FormatInt(aid, 10),
		"type":           "1",
		"mode":           strconv.Itoa(mode),
		"pagination_str": string(pagBytes),
		"plat":           "1",
		"seek_rpid":      "",
		"web_location":   "1315875",
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Cursor struct {
				AllCount        int  `json:"all_count"`
				IsEnd           bool `json:"is_end"`
				PaginationReply struct {
					NextOffset string `json:"next_offset"`
				} `json:"pagination_reply"`
			} `json:"cursor"`
			TopReplies []rawBiliReply `json:"top_replies"`
			Top        struct {
				Upper *rawBiliReply `json:"upper"`
			} `json:"top"`
			Replies []rawBiliReply `json:"replies"`
		} `json:"data"`
	}
	if err := c.getWBIJSON(ctx, "https://api.bilibili.com/x/v2/reply/wbi/main", params, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili replies: code=%d %s", resp.Code, resp.Message)
	}

	seen := make(map[int64]struct{}, len(resp.Data.Replies)+len(resp.Data.TopReplies)+1)
	items := make([]VideoReply, 0, len(resp.Data.Replies)+len(resp.Data.TopReplies)+1)

	if nextOffset == "" {
		if resp.Data.Top.Upper != nil && resp.Data.Top.Upper.RPID > 0 {
			seen[resp.Data.Top.Upper.RPID] = struct{}{}
			items = append(items, convertRawBiliReply(*resp.Data.Top.Upper, true))
		}
		for _, top := range resp.Data.TopReplies {
			if top.RPID <= 0 {
				continue
			}
			if _, ok := seen[top.RPID]; ok {
				continue
			}
			seen[top.RPID] = struct{}{}
			items = append(items, convertRawBiliReply(top, true))
		}
	}
	for _, r := range resp.Data.Replies {
		if r.RPID <= 0 {
			continue
		}
		if _, ok := seen[r.RPID]; ok {
			continue
		}
		seen[r.RPID] = struct{}{}
		items = append(items, convertRawBiliReply(r, false))
	}

	isEnd := resp.Data.Cursor.IsEnd || resp.Data.Cursor.PaginationReply.NextOffset == ""
	total := resp.Data.Cursor.AllCount
	loggedIn := strings.TrimSpace(c.Session().SESSDATA) != ""
	guestLimited := !loggedIn && nextOffset == "" && isEnd && total > len(items)

	return &VideoReplyPage{
		Total:        total,
		IsEnd:        isEnd,
		NextOffset:   resp.Data.Cursor.PaginationReply.NextOffset,
		GuestLimited: guestLimited,
		Replies:      items,
	}, nil
}

// VideoReplySubReplies 拉取某条 B 站主评论下的楼中楼回复（pn 从 1 开始）。
func (c *Client) VideoReplySubReplies(ctx context.Context, aid, rootRPID int64, page int) (*VideoReplyPage, error) {
	if aid <= 0 || rootRPID <= 0 {
		return nil, fmt.Errorf("bilibili: invalid aid=%d root=%d", aid, rootRPID)
	}
	if page <= 0 {
		page = 1
	}
	endpoint := fmt.Sprintf(
		"https://api.bilibili.com/x/v2/reply/reply?type=1&oid=%d&root=%d&ps=20&pn=%d",
		aid, rootRPID, page,
	)
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Page struct {
				Num   int `json:"num"`
				Size  int `json:"size"`
				Count int `json:"count"`
			} `json:"page"`
			Replies []rawBiliReply `json:"replies"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili sub-replies: code=%d %s", resp.Code, resp.Message)
	}
	items := make([]VideoReply, 0, len(resp.Data.Replies))
	for _, r := range resp.Data.Replies {
		if strings.TrimSpace(r.Content.Message) == "" {
			continue
		}
		items = append(items, convertRawBiliReply(r, false))
	}
	total := resp.Data.Page.Count
	size := resp.Data.Page.Size
	if size <= 0 {
		size = 20
	}
	isEnd := len(items) == 0 || page*size >= total
	return &VideoReplyPage{
		Total:   total,
		IsEnd:   isEnd,
		Replies: items,
	}, nil
}
