package comments

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"mybilibili/internal/bilibili"
)

const (
	neteaseReferer = "https://music.163.com/"
	neteaseEAPIKey = "e82ckenh8dichen8"
)

// FetchNetEase 拉取指定网易云歌曲的一页评论。
// 优先使用明文 v2 接口（支持推荐/最热/最新与楼中楼条数），触发风控或异常时自动回退至 eapi 加密通道与 v1 经典接口。
func (s *Service) FetchNetEase(ctx context.Context, songID string, sort SortMode, cursor string, pageNo, pageSize int) (*Page, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return nil, fmt.Errorf("comments: empty netease song id")
	}
	if sort == "" {
		sort = SortHot
	}
	if pageNo <= 0 {
		pageNo = 1
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	if pageNo == 1 && cursor == "" {
		if cached, ok := s.getCachedPage(SourceNetEase, songID, sort); ok {
			return cached, nil
		}
	}

	page, err := s.fetchNetEaseV2(ctx, songID, sort, cursor, pageNo, pageSize, false)
	if err != nil {
		// 明文接口受限（如 -460）或异常时自动走 eapi 通道兜底。
		if eapiPage, eapiErr := s.fetchNetEaseV2(ctx, songID, sort, cursor, pageNo, pageSize, true); eapiErr == nil {
			page, err = eapiPage, nil
		}
	}
	if err != nil && pageNo == 1 && cursor == "" {
		if v1Page, v1Err := s.fetchNetEaseV1(ctx, songID, sort, pageSize); v1Err == nil {
			page, err = v1Page, nil
		}
	}
	if err != nil {
		return nil, err
	}
	if pageNo == 1 && cursor == "" {
		s.putCachedPage(SourceNetEase, songID, sort, page)
	}
	return page, nil
}

// FetchNetEaseFloor 拉取网易云单条主评论的楼中楼回复页（cursor 首次传 "-1" 或 ""）。
func (s *Service) FetchNetEaseFloor(ctx context.Context, songID, parentCommentID, cursor string, limit int) (*FloorPage, error) {
	songID = strings.TrimSpace(songID)
	parentCommentID = strings.TrimSpace(parentCommentID)
	if songID == "" || parentCommentID == "" {
		return nil, fmt.Errorf("comments: missing netease floor params")
	}
	if limit <= 0 {
		limit = 20
	}
	if cursor == "" {
		cursor = "-1"
	}
	fp, err := s.fetchNetEaseFloorReq(ctx, songID, parentCommentID, cursor, limit, false)
	if err != nil {
		if eapiFP, eapiErr := s.fetchNetEaseFloorReq(ctx, songID, parentCommentID, cursor, limit, true); eapiErr == nil {
			return eapiFP, nil
		}
		return nil, err
	}
	return fp, nil
}

func neteaseSortCode(sort SortMode) int {
	switch sort {
	case SortRecommend:
		// 实测 v2 接口按推荐排序必须传 99；传 1 会被静默降级并在翻页时报 code=400。
		return 99
	case SortLatest:
		return 3
	default:
		return 2
	}
}

type rawNetEaseComment struct {
	CommentID int64 `json:"commentId"`
	User      *struct {
		UserID    int64  `json:"userId"`
		Nickname  string `json:"nickname"`
		AvatarURL string `json:"avatarUrl"`
	} `json:"user"`
	Content    string `json:"content"`
	Time       int64  `json:"time"` // 毫秒
	TimeStr    string `json:"timeStr"`
	LikedCount int    `json:"likedCount"`
	IPLocation *struct {
		Location string `json:"location"`
	} `json:"ipLocation"`
	BeReplied []struct {
		BeRepliedCommentID int64  `json:"beRepliedCommentId"`
		Content            string `json:"content"`
		Status             int    `json:"status"`
		User               *struct {
			Nickname string `json:"nickname"`
		} `json:"user"`
	} `json:"beReplied"`
	ShowFloorComment *struct {
		ReplyCount int `json:"replyCount"`
	} `json:"showFloorComment"`
}

func convertRawNetEaseComment(r rawNetEaseComment, now time.Time) Comment {
	author := "网易云用户"
	avatar := ""
	if r.User != nil {
		if name := strings.TrimSpace(r.User.Nickname); name != "" {
			author = name
		}
		avatar = NormalizeAvatarURL(r.User.AvatarURL)
	}
	tsSec := r.Time / 1000
	timeStr := strings.TrimSpace(r.TimeStr)
	if timeStr == "" && tsSec > 0 {
		timeStr = FormatRelativeTime(tsSec, now)
	}
	ipLoc := ""
	if r.IPLocation != nil {
		ipLoc = strings.TrimSpace(r.IPLocation.Location)
	}
	replyCount := 0
	if r.ShowFloorComment != nil && r.ShowFloorComment.ReplyCount > 0 {
		replyCount = r.ShowFloorComment.ReplyCount
	}

	var quoted *QuotedComment
	if len(r.BeReplied) > 0 {
		br := r.BeReplied[0]
		qContent := FormatCommentText(br.Content, SourceNetEase)
		qAuthor := ""
		if br.User != nil {
			qAuthor = strings.TrimSpace(br.User.Nickname)
		}
		deleted := br.Status < 0 || qContent == ""
		if deleted {
			qContent = "原评论已删除"
		}
		if qAuthor != "" || qContent != "" {
			quoted = &QuotedComment{
				ID:      strconv.FormatInt(br.BeRepliedCommentID, 10),
				Author:  qAuthor,
				Content: qContent,
				Deleted: deleted,
			}
		}
	}

	formatted := FormatCommentText(r.Content, SourceNetEase)
	return Comment{
		ID:         strconv.FormatInt(r.CommentID, 10),
		Source:     SourceNetEase,
		Author:     author,
		AvatarURL:  avatar,
		Content:    formatted,
		RawContent: strings.TrimSpace(r.Content),
		TimeStr:    timeStr,
		Timestamp:  tsSec,
		LikedCount: r.LikedCount,
		IPLocation: ipLoc,
		ReplyCount: replyCount,
		BeReplied:  quoted,
	}
}

func (s *Service) fetchNetEaseV2(ctx context.Context, songID string, sort SortMode, cursor string, pageNo, pageSize int, useEAPI bool) (*Page, error) {
	threadID := "R_SO_4_" + songID
	sortCode := neteaseSortCode(sort)

	var (
		endpoint string
		form     url.Values
	)
	if useEAPI {
		payload := map[string]any{
			"threadId":  threadID,
			"pageNo":    strconv.Itoa(pageNo),
			"pageSize":  strconv.Itoa(pageSize),
			"sortType":  strconv.Itoa(sortCode),
			"showInner": "true",
			"header":    `{"os":"pc","appver":"3.0.18.203152"}`,
		}
		if cursor != "" {
			payload["cursor"] = cursor
		}
		enc, err := eapiEncrypt("/api/v2/resource/comments", payload)
		if err != nil {
			return nil, err
		}
		endpoint = strings.TrimRight(s.neteaseEAPIBaseURL, "/") + "/eapi/v2/resource/comments"
		form = url.Values{"params": {enc}}
	} else {
		endpoint = strings.TrimRight(s.neteaseBaseURL, "/") + "/api/v2/resource/comments"
		form = url.Values{}
		form.Set("threadId", threadID)
		form.Set("pageNo", strconv.Itoa(pageNo))
		form.Set("pageSize", strconv.Itoa(pageSize))
		form.Set("sortType", strconv.Itoa(sortCode))
		form.Set("showInner", "true")
		if cursor != "" {
			form.Set("cursor", cursor)
		}
	}

	body, err := s.doNetEasePost(ctx, endpoint, form)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			TotalCount int                 `json:"totalCount"`
			HasMore    bool                `json:"hasMore"`
			Cursor     string              `json:"cursor"`
			Comments   []rawNetEaseComment `json:"comments"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease comments v2: code=%d %s", resp.Code, resp.Message)
	}

	now := time.Now()
	items := make([]Comment, 0, len(resp.Data.Comments))
	for _, r := range resp.Data.Comments {
		if strings.TrimSpace(r.Content) == "" {
			continue
		}
		items = append(items, convertRawNetEaseComment(r, now))
	}
	nextCursor := strings.TrimSpace(resp.Data.Cursor)
	hasMore := resp.Data.HasMore && len(items) > 0 && nextCursor != ""
	return &Page{
		Source:     SourceNetEase,
		Sort:       sort,
		ResourceID: songID,
		TotalCount: resp.Data.TotalCount,
		HasMore:    hasMore,
		NextCursor: nextCursor,
		NextPage:   pageNo + 1,
		Comments:   items,
	}, nil
}

func (s *Service) fetchNetEaseFloorReq(ctx context.Context, songID, parentCommentID, cursor string, limit int, useEAPI bool) (*FloorPage, error) {
	threadID := "R_SO_4_" + songID
	var (
		endpoint string
		form     url.Values
	)
	if useEAPI {
		payload := map[string]any{
			"parentCommentId": parentCommentID,
			"threadId":        threadID,
			"limit":           strconv.Itoa(limit),
			"time":            cursor,
			"header":          `{"os":"pc","appver":"3.0.18.203152"}`,
		}
		enc, err := eapiEncrypt("/api/resource/comment/floor/get", payload)
		if err != nil {
			return nil, err
		}
		endpoint = strings.TrimRight(s.neteaseEAPIBaseURL, "/") + "/eapi/resource/comment/floor/get"
		form = url.Values{"params": {enc}}
	} else {
		endpoint = strings.TrimRight(s.neteaseBaseURL, "/") + "/api/resource/comment/floor/get"
		form = url.Values{}
		form.Set("parentCommentId", parentCommentID)
		form.Set("threadId", threadID)
		form.Set("limit", strconv.Itoa(limit))
		form.Set("time", cursor)
	}

	body, err := s.doNetEasePost(ctx, endpoint, form)
	if err != nil {
		return nil, err
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			TotalCount   int                 `json:"totalCount"`
			HasMore      bool                `json:"hasMore"`
			Time         int64               `json:"time"`
			OwnerComment *rawNetEaseComment  `json:"ownerComment"`
			Comments     []rawNetEaseComment `json:"comments"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease floor: code=%d %s", resp.Code, resp.Message)
	}

	now := time.Now()
	var owner *Comment
	if resp.Data.OwnerComment != nil && resp.Data.OwnerComment.CommentID > 0 {
		c := convertRawNetEaseComment(*resp.Data.OwnerComment, now)
		owner = &c
	}
	replies := make([]Comment, 0, len(resp.Data.Comments))
	for _, r := range resp.Data.Comments {
		if strings.TrimSpace(r.Content) == "" {
			continue
		}
		replies = append(replies, convertRawNetEaseComment(r, now))
	}
	nextCursor := ""
	if resp.Data.Time > 0 {
		nextCursor = strconv.FormatInt(resp.Data.Time, 10)
	}
	return &FloorPage{
		Source:     SourceNetEase,
		ParentID:   parentCommentID,
		TotalCount: resp.Data.TotalCount,
		HasMore:    resp.Data.HasMore && len(replies) > 0 && nextCursor != "",
		NextCursor: nextCursor,
		Owner:      owner,
		Replies:    replies,
	}, nil
}

func (s *Service) fetchNetEaseV1(ctx context.Context, songID string, sort SortMode, pageSize int) (*Page, error) {
	endpoint := fmt.Sprintf(
		"%s/api/v1/resource/comments/R_SO_4_%s?limit=%d&offset=0",
		strings.TrimRight(s.neteaseBaseURL, "/"),
		url.PathEscape(songID),
		pageSize,
	)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
	req.Header.Set("Referer", neteaseReferer)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("netease comments v1: status=%d", resp.StatusCode)
	}

	var payload struct {
		Code        int                 `json:"code"`
		Total       int                 `json:"total"`
		More        bool                `json:"more"`
		HotComments []rawNetEaseComment `json:"hotComments"`
		Comments    []rawNetEaseComment `json:"comments"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	if payload.Code != 200 {
		return nil, fmt.Errorf("netease comments v1: code=%d", payload.Code)
	}

	rawList := payload.HotComments
	if sort == SortLatest || len(rawList) == 0 {
		rawList = payload.Comments
	}
	now := time.Now()
	items := make([]Comment, 0, len(rawList))
	for _, r := range rawList {
		if strings.TrimSpace(r.Content) == "" {
			continue
		}
		items = append(items, convertRawNetEaseComment(r, now))
	}
	return &Page{
		Source:     SourceNetEase,
		Sort:       sort,
		ResourceID: songID,
		TotalCount: payload.Total,
		HasMore:    false,
		NextPage:   2,
		Comments:   items,
	}, nil
}

func (s *Service) doNetEasePost(ctx context.Context, endpoint string, form url.Values) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
	req.Header.Set("Referer", neteaseReferer)

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("netease post %s: status=%d", endpoint, resp.StatusCode)
	}
	return body, nil
}

// eapiEncrypt 使用纯 Go 标准库实现网易云 eapi AES-128-ECB 加密封装。
func eapiEncrypt(apiPath string, payload map[string]any) (string, error) {
	jsonBytes, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	digestInput := "nobody" + apiPath + "use" + string(jsonBytes) + "md5forencrypt"
	sum := md5.Sum([]byte(digestInput))
	digest := hex.EncodeToString(sum[:])

	plain := []byte(apiPath + "-36cd479b6b5-" + string(jsonBytes) + "-36cd479b6b5-" + digest)
	block, err := aes.NewCipher([]byte(neteaseEAPIKey))
	if err != nil {
		return "", err
	}
	bs := block.BlockSize()
	pad := bs - (len(plain) % bs)
	padded := append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)

	cipherText := make([]byte, len(padded))
	for i := 0; i < len(padded); i += bs {
		block.Encrypt(cipherText[i:i+bs], padded[i:i+bs])
	}
	return strings.ToUpper(hex.EncodeToString(cipherText)), nil
}
