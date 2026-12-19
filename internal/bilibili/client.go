package bilibili

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

const (
	DefaultUserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/134.0.0.0 Safari/537.36"
	DefaultReferer   = "https://www.bilibili.com/"
	DefaultOrigin    = "https://www.bilibili.com"
)

var (
	ErrNotLoggedIn = errors.New("bilibili: not logged in")
	ErrRiskControl = errors.New("bilibili: risk control triggered")
	ErrNoAudio     = errors.New("bilibili: no playable audio stream found")
)

var (
	reHTMLTags = regexp.MustCompile(`<[^>]+>`)
	reBVID     = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)
)

// Client 封装全部 B 站 Web API 调用、登录态与风控预热。
type Client struct {
	httpClient *http.Client

	mu             sync.RWMutex
	session        Session
	wbiImgKey      string
	wbiSubKey      string
	wbiFetchedAt   time.Time
	guestReady     bool
	pageCountCache map[string]int
}

// NewClient 创建一个带连接复用的 B 站接口客户端。
func NewClient() *Client {
	transport := netproxy.Transport().Clone()
	transport.MaxIdleConns = 32
	transport.MaxIdleConnsPerHost = 16
	transport.IdleConnTimeout = 90 * time.Second
	return &Client{
		httpClient: &http.Client{
			Transport: transport,
			Timeout:   20 * time.Second,
		},
	}
}

// HTTPClient 暴露底层复用连接池，供流代理复用。
func (c *Client) HTTPClient() *http.Client {
	return c.httpClient
}

// SetSession 载入已持久化的登录或设备凭据。
func (c *Client) SetSession(s Session) {
	c.mu.Lock()
	c.session = s
	if s.Buvid3 != "" {
		c.guestReady = true
	}
	c.mu.Unlock()
}

// ParseCookieSession 从完整 Cookie 字符串或纯 SESSDATA 值中提取 B 站登录凭据，
// 方便手机端用户无法用本机扫本机二维码时直接粘贴 Cookie 登录。
func ParseCookieSession(raw string) Session {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return Session{}
	}
	if len(trimmed) > 7 && strings.EqualFold(trimmed[:7], "cookie:") {
		trimmed = strings.TrimSpace(trimmed[7:])
	}
	var sess Session
	if !strings.Contains(trimmed, "=") {
		sess.SESSDATA = strings.Trim(trimmed, "\"' ")
		return sess
	}
	for _, part := range strings.Split(trimmed, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), "\"'")
		switch k {
		case "SESSDATA":
			sess.SESSDATA = v
		case "bili_jct":
			sess.BiliJCT = v
		case "DedeUserID":
			sess.DedeUserID = v
		case "DedeUserID__ckMd5":
			sess.DedeUserIDCkMd5 = v
		case "buvid3":
			sess.Buvid3 = v
		case "buvid4":
			sess.Buvid4 = v
		case "b_nut":
			sess.BNut = v
		}
	}
	return sess
}

// Session 返回当前会话的拷贝。
func (c *Client) Session() Session {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.session
}

// ClearLogin 清除登录态，保留设备指纹以便继续游客浏览。
func (c *Client) ClearLogin() {
	c.mu.Lock()
	c.session.SESSDATA = ""
	c.session.BiliJCT = ""
	c.session.DedeUserID = ""
	c.session.DedeUserIDCkMd5 = ""
	c.session.RefreshToken = ""
	c.mu.Unlock()
}

// EnsureGuestIdentity 预热 buvid3 / buvid4 / b_nut / bili_ticket，避免搜索与取流触发 -412/-352。
func (c *Client) EnsureGuestIdentity(ctx context.Context) error {
	c.mu.RLock()
	hasBuvid := c.session.Buvid3 != "" && c.session.Buvid4 != "" && c.session.BNut != ""
	hasValidTicket := c.session.BiliTicket != "" && time.Now().Add(time.Hour).Before(c.session.TicketExpireAt)
	c.mu.RUnlock()

	if !hasBuvid {
		var spiResp struct {
			Code int `json:"code"`
			Data struct {
				B3 string `json:"b_3"`
				B4 string `json:"b_4"`
			} `json:"data"`
		}
		if err := c.getJSON(ctx, "https://api.bilibili.com/x/frontend/finger/spi", &spiResp); err == nil && spiResp.Code == 0 {
			c.mu.Lock()
			if spiResp.Data.B3 != "" {
				c.session.Buvid3 = spiResp.Data.B3
			}
			if spiResp.Data.B4 != "" {
				c.session.Buvid4 = spiResp.Data.B4
			}
			if c.session.BNut == "" {
				c.session.BNut = strconv.FormatInt(time.Now().Unix(), 10)
			}
			c.guestReady = true
			c.mu.Unlock()
		}
	}

	if !hasValidTicket {
		_ = c.refreshBiliTicket(ctx)
	}
	return nil
}

func (c *Client) cookieHeader() string {
	c.mu.RLock()
	s := c.session
	c.mu.RUnlock()

	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	add("buvid3", s.Buvid3)
	add("buvid4", s.Buvid4)
	add("b_nut", s.BNut)
	add("bili_ticket", s.BiliTicket)
	add("SESSDATA", s.SESSDATA)
	add("bili_jct", s.BiliJCT)
	add("DedeUserID", s.DedeUserID)
	add("DedeUserID__ckMd5", s.DedeUserIDCkMd5)
	return strings.Join(parts, "; ")
}

// guestCookieHeader 仅拼接设备风控 Cookie（不含登录态 SESSDATA），避免千人千面个性化污染跨平台歌单搜歌排序。
func (c *Client) guestCookieHeader() string {
	c.mu.RLock()
	s := c.session
	c.mu.RUnlock()

	var parts []string
	add := func(k, v string) {
		if v != "" {
			parts = append(parts, k+"="+v)
		}
	}
	add("buvid3", s.Buvid3)
	add("buvid4", s.Buvid4)
	add("b_nut", s.BNut)
	add("bili_ticket", s.BiliTicket)
	return strings.Join(parts, "; ")
}

func (c *Client) doRequest(ctx context.Context, method, endpoint string, body io.Reader, contentType string) ([]byte, []*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", DefaultUserAgent)
	req.Header.Set("Referer", DefaultReferer)
	req.Header.Set("Origin", DefaultOrigin)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if ck := c.cookieHeader(); ck != "" {
		req.Header.Set("Cookie", ck)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode == http.StatusPreconditionFailed {
		return data, resp.Cookies(), fmt.Errorf("%w: http 412", ErrRiskControl)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return data, resp.Cookies(), fmt.Errorf("bilibili: http %d on %s", resp.StatusCode, endpoint)
	}
	return data, resp.Cookies(), nil
}

func (c *Client) getJSON(ctx context.Context, endpoint string, dst any) error {
	data, _, err := c.doRequest(ctx, http.MethodGet, endpoint, nil, "")
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (c *Client) getWBIJSON(ctx context.Context, baseURL string, params map[string]string, dst any) error {
	_ = c.EnsureGuestIdentity(ctx)

	for attempt := 0; attempt < 2; attempt++ {
		q, err := c.signWBI(ctx, params, attempt > 0)
		if err != nil {
			return err
		}
		data, _, err := c.doRequest(ctx, http.MethodGet, baseURL+"?"+q, nil, "")
		if err != nil {
			if attempt == 0 && errors.Is(err, ErrRiskControl) {
				continue
			}
			return err
		}
		var env struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(data, &env); err != nil {
			return err
		}
		if env.Code == -352 && attempt == 0 {
			continue
		}
		if env.Code == -101 {
			return ErrNotLoggedIn
		}
		if env.Code == -352 || env.Code == -412 {
			return fmt.Errorf("%w: code=%d %s", ErrRiskControl, env.Code, env.Message)
		}
		return json.Unmarshal(data, dst)
	}
	return ErrRiskControl
}

// CreateQRCode 生成 B 站网页扫码登录二维码会话。
func (c *Client) CreateQRCode(ctx context.Context) (QRCodeSession, error) {
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			URL       string `json:"url"`
			QRCodeKey string `json:"qrcode_key"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, "https://passport.bilibili.com/x/passport-login/web/qrcode/generate", &resp); err != nil {
		return QRCodeSession{}, err
	}
	if resp.Code != 0 || resp.Data.URL == "" || resp.Data.QRCodeKey == "" {
		return QRCodeSession{}, fmt.Errorf("bilibili: generate qrcode failed (code=%d %s)", resp.Code, resp.Message)
	}
	return QRCodeSession{
		URL:       resp.Data.URL,
		QRCodeKey: resp.Data.QRCodeKey,
		CreatedAt: time.Now(),
	}, nil
}

// PollQRCode 轮询扫码状态，确认成功后自动更新客户端登录态。
func (c *Client) PollQRCode(ctx context.Context, qrcodeKey string) (QRCodePollResult, error) {
	endpoint := "https://passport.bilibili.com/x/passport-login/web/qrcode/poll?qrcode_key=" + url.QueryEscape(qrcodeKey)
	body, cookies, err := c.doRequest(ctx, http.MethodGet, endpoint, nil, "")
	if err != nil {
		return QRCodePollResult{}, err
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			URL          string `json:"url"`
			RefreshToken string `json:"refresh_token"`
			Code         int    `json:"code"`
			Message      string `json:"message"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return QRCodePollResult{}, err
	}

	switch resp.Data.Code {
	case 86101:
		return QRCodePollResult{Status: QRCodeWaiting, Message: "等待扫码"}, nil
	case 86090:
		return QRCodePollResult{Status: QRCodeScanned, Message: "已扫码，请在手机上确认登录"}, nil
	case 86038:
		return QRCodePollResult{Status: QRCodeExpired, Message: "二维码已过期，请刷新"}, nil
	case 0:
		c.mu.Lock()
		s := c.session
		for _, ck := range cookies {
			switch ck.Name {
			case "SESSDATA":
				s.SESSDATA = ck.Value
			case "bili_jct":
				s.BiliJCT = ck.Value
			case "DedeUserID":
				s.DedeUserID = ck.Value
			case "DedeUserID__ckMd5":
				s.DedeUserIDCkMd5 = ck.Value
			}
		}
		if resp.Data.URL != "" {
			if u, err := url.Parse(resp.Data.URL); err == nil {
				q := u.Query()
				if s.SESSDATA == "" {
					s.SESSDATA = q.Get("SESSDATA")
				}
				if s.BiliJCT == "" {
					s.BiliJCT = q.Get("bili_jct")
				}
				if s.DedeUserID == "" {
					s.DedeUserID = q.Get("DedeUserID")
				}
				if s.DedeUserIDCkMd5 == "" {
					s.DedeUserIDCkMd5 = q.Get("DedeUserID__ckMd5")
				}
			}
		}
		if resp.Data.RefreshToken != "" {
			s.RefreshToken = resp.Data.RefreshToken
		}
		c.session = s
		c.mu.Unlock()
		return QRCodePollResult{
			Status:  QRCodeConfirmed,
			Message: "登录成功",
			Session: s,
		}, nil
	default:
		return QRCodePollResult{Status: QRCodeWaiting, Message: resp.Data.Message}, nil
	}
}

// FetchUserInfo 获取当前已登录用户信息。
func (c *Client) FetchUserInfo(ctx context.Context) (UserInfo, error) {
	var resp struct {
		Code int `json:"code"`
		Data struct {
			IsLogin bool   `json:"isLogin"`
			MID     int64  `json:"mid"`
			Uname   string `json:"uname"`
			Face    string `json:"face"`
			VipType int    `json:"vipType"`
			Vip     struct {
				Label struct {
					Text string `json:"text"`
				} `json:"label"`
			} `json:"vip"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, "https://api.bilibili.com/x/web-interface/nav", &resp); err != nil {
		return UserInfo{}, err
	}
	if resp.Code != 0 || !resp.Data.IsLogin {
		return UserInfo{}, ErrNotLoggedIn
	}
	return UserInfo{
		MID:      resp.Data.MID,
		Name:     resp.Data.Uname,
		Avatar:   normalizeImageURL(resp.Data.Face),
		VIPType:  resp.Data.VipType,
		VIPLabel: resp.Data.Vip.Label.Text,
	}, nil
}

// CheckCookieNeedRefresh 检查登录凭证是否需要续期。
func (c *Client) CheckCookieNeedRefresh(ctx context.Context) (bool, error) {
	s := c.Session()
	if !s.LoggedIn() {
		return false, nil
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Refresh   bool  `json:"refresh"`
			Timestamp int64 `json:"timestamp"`
		} `json:"data"`
	}
	endpoint := "https://passport.bilibili.com/x/passport-login/web/cookie/info?csrf=" + url.QueryEscape(s.BiliJCT)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return false, err
	}
	if resp.Code == -101 {
		return false, ErrNotLoggedIn
	}
	return resp.Data.Refresh, nil
}

// CleanSearchTitle 去除搜索接口返回的 HTML 高亮标签并反转义实体。
func CleanSearchTitle(raw string) string {
	noTag := reHTMLTags.ReplaceAllString(raw, "")
	return strings.TrimSpace(html.UnescapeString(noTag))
}

// ExtractBVID 从用户输入（BV号或完整视频链接）中提取标准 BVID。
func ExtractBVID(input string) string {
	return reBVID.FindString(strings.TrimSpace(input))
}

func normalizeImageURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "//") {
		return "https:" + raw
	}
	if strings.HasPrefix(raw, "http://") {
		return "https://" + strings.TrimPrefix(raw, "http://")
	}
	return raw
}

func parseColonDuration(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	parts := strings.Split(raw, ":")
	total := 0
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			return 0
		}
		total = total*60 + n
	}
	return total
}

// SearchVideos 按关键词搜索 B 站视频（默认按相关性，支持翻页）。
func (c *Client) SearchVideos(ctx context.Context, keyword string, page int) ([]Track, error) {
	tracks, _, err := c.SearchVideosPage(ctx, keyword, page)
	return tracks, err
}

// SearchVideosPage 按关键词分页搜索 B 站视频，严格依据 B 站返回的 numPages 判断是否还有下一页。
func (c *Client) SearchVideosPage(ctx context.Context, keyword string, page int) ([]Track, bool, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, false, nil
	}
	if page <= 0 {
		page = 1
	}

	_ = c.EnsureGuestIdentity(ctx)

	type searchResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			VVoucher string `json:"v_voucher"`
			NumPages int    `json:"numPages"`
			Result   []struct {
				BVID     string `json:"bvid"`
				AID      int64  `json:"aid"`
				Title    string `json:"title"`
				Author   string `json:"author"`
				MID      int64  `json:"mid"`
				Pic      string `json:"pic"`
				Duration string `json:"duration"`
				Length   string `json:"length"`
			} `json:"result"`
		} `json:"data"`
	}

	doSearch := func(endpoint string) (*searchResp, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", DefaultUserAgent)
		req.Header.Set("Origin", "https://search.bilibili.com")
		req.Header.Set("Referer", "https://search.bilibili.com/video")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		if ck := c.cookieHeader(); ck != "" {
			req.Header.Set("Cookie", ck)
		}
		httpResp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer httpResp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(httpResp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		if httpResp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("bilibili: search http %d", httpResp.StatusCode)
		}
		var out searchResp
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	q := url.Values{}
	q.Set("search_type", "video")
	q.Set("keyword", keyword)
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", "24")

	// 优先走标准 search/type（无登录态不易触发 v_voucher）；若触发风控再自动切换 WBI 版重试。
	resp, err := doSearch("https://api.bilibili.com/x/web-interface/search/type?" + q.Encode())
	if err != nil || resp.Code != 0 || resp.Data.VVoucher != "" || len(resp.Data.Result) == 0 {
		wbiQ, signErr := c.signWBI(ctx, map[string]string{
			"search_type": "video",
			"keyword":     keyword,
			"page":        strconv.Itoa(page),
			"page_size":   "24",
		}, false)
		if signErr == nil {
			if resp2, err2 := doSearch("https://api.bilibili.com/x/web-interface/wbi/search/type?" + wbiQ); err2 == nil && resp2.Code == 0 && len(resp2.Data.Result) > 0 {
				resp = resp2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, false, err
	}
	if resp.Code != 0 {
		return nil, false, fmt.Errorf("bilibili: search failed (code=%d %s)", resp.Code, resp.Message)
	}
	if resp.Data.VVoucher != "" && len(resp.Data.Result) == 0 {
		return nil, false, fmt.Errorf("%w: search returned v_voucher", ErrRiskControl)
	}

	tracks := make([]Track, 0, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		if r.BVID == "" {
			continue
		}
		durStr := r.Duration
		if durStr == "" {
			durStr = r.Length
		}
		tracks = append(tracks, Track{
			BVID:       r.BVID,
			AID:        r.AID,
			Title:      CleanSearchTitle(r.Title),
			Artist:     strings.TrimSpace(r.Author),
			ArtistMID:  r.MID,
			CoverURL:   normalizeImageURL(r.Pic),
			Duration:   parseColonDuration(durStr),
			Page:       1,
			TotalPages: 0, // 搜索接口不返回分 P 数，0 表示待按需查询确认
			Source:     "搜索",
		})
	}
	hasMore := resp.Data.NumPages > 0 && page < resp.Data.NumPages
	return tracks, hasMore, nil
}

// SearchMatchCandidates 面向跨平台歌单导入搜索 B 站候选视频：
// 优先不携带用户登录 Cookie 规避个性化排序干扰，并保留分区 ID/名称、标签与播放/收藏量用于精细打分。
// 命中风控或限流（HTTP 412/429、-412/-799/-352、v_voucher）时返回包装后的 ErrRiskControl。
func (c *Client) SearchMatchCandidates(ctx context.Context, keyword string, page int) ([]SearchMatchVideo, bool, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, false, nil
	}
	if page <= 0 {
		page = 1
	}

	_ = c.EnsureGuestIdentity(ctx)

	type matchSearchResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			VVoucher string `json:"v_voucher"`
			NumPages int    `json:"numPages"`
			Result   []struct {
				BVID      string          `json:"bvid"`
				AID       int64           `json:"aid"`
				Title     string          `json:"title"`
				Author    string          `json:"author"`
				MID       int64           `json:"mid"`
				Pic       string          `json:"pic"`
				Duration  string          `json:"duration"`
				Length    string          `json:"length"`
				TypeID    json.RawMessage `json:"typeid"`
				TypeName  string          `json:"typename"`
				Tag       string          `json:"tag"`
				Play      int             `json:"play"`
				Favorites int             `json:"favorites"`
			} `json:"result"`
		} `json:"data"`
	}

	doSearch := func(endpoint, cookie string) (*matchSearchResp, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", DefaultUserAgent)
		req.Header.Set("Origin", "https://search.bilibili.com")
		req.Header.Set("Referer", "https://search.bilibili.com/video")
		req.Header.Set("Accept", "application/json, text/plain, */*")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		httpResp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer httpResp.Body.Close()
		body, err := io.ReadAll(io.LimitReader(httpResp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		if httpResp.StatusCode == http.StatusPreconditionFailed || httpResp.StatusCode == http.StatusTooManyRequests {
			return nil, fmt.Errorf("%w: search http %d", ErrRiskControl, httpResp.StatusCode)
		}
		if httpResp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("bilibili: search http %d", httpResp.StatusCode)
		}
		var out matchSearchResp
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	q := url.Values{}
	q.Set("search_type", "video")
	q.Set("keyword", keyword)
	q.Set("page", strconv.Itoa(page))
	q.Set("page_size", "20")

	guestCK := c.guestCookieHeader()
	resp, err := doSearch("https://api.bilibili.com/x/web-interface/search/type?"+q.Encode(), guestCK)
	if err != nil || resp.Code != 0 || resp.Data.VVoucher != "" || len(resp.Data.Result) == 0 {
		wbiQ, signErr := c.signWBI(ctx, map[string]string{
			"search_type": "video",
			"keyword":     keyword,
			"page":        strconv.Itoa(page),
			"page_size":   "20",
		}, false)
		if signErr == nil {
			ck := guestCK
			if ck == "" {
				ck = c.cookieHeader()
			}
			if resp2, err2 := doSearch("https://api.bilibili.com/x/web-interface/wbi/search/type?"+wbiQ, ck); err2 == nil && resp2.Code == 0 && len(resp2.Data.Result) > 0 {
				resp = resp2
				err = nil
			} else if fullCK := c.cookieHeader(); fullCK != "" && fullCK != ck {
				// 仅在游客通道触发风控且用户已登录时借用登录态兜底一次
				if resp3, err3 := doSearch("https://api.bilibili.com/x/web-interface/wbi/search/type?"+wbiQ, fullCK); err3 == nil && resp3.Code == 0 && len(resp3.Data.Result) > 0 {
					resp = resp3
					err = nil
				}
			}
		}
	}
	if err != nil {
		return nil, false, err
	}
	if resp.Code == -412 || resp.Code == -799 || resp.Code == -352 {
		return nil, false, fmt.Errorf("%w: search code=%d %s", ErrRiskControl, resp.Code, resp.Message)
	}
	if resp.Code != 0 {
		return nil, false, fmt.Errorf("bilibili: search failed (code=%d %s)", resp.Code, resp.Message)
	}
	if resp.Data.VVoucher != "" && len(resp.Data.Result) == 0 {
		return nil, false, fmt.Errorf("%w: search returned v_voucher", ErrRiskControl)
	}

	out := make([]SearchMatchVideo, 0, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		bvid := strings.TrimSpace(r.BVID)
		if bvid == "" {
			continue
		}
		durStr := r.Duration
		if durStr == "" {
			durStr = r.Length
		}
		tid := parseFlexibleInt(r.TypeID)
		out = append(out, SearchMatchVideo{
			Track: Track{
				BVID:       bvid,
				AID:        r.AID,
				Title:      CleanSearchTitle(r.Title),
				Artist:     strings.TrimSpace(r.Author),
				ArtistMID:  r.MID,
				CoverURL:   normalizeImageURL(r.Pic),
				Duration:   parseColonDuration(durStr),
				Page:       1,
				TotalPages: 0,
				Source:     "歌单导入",
			},
			TypeID:    tid,
			TypeName:  strings.TrimSpace(r.TypeName),
			Tag:       strings.TrimSpace(r.Tag),
			PlayCount: r.Play,
			Favorites: r.Favorites,
		})
	}
	hasMore := resp.Data.NumPages > 0 && page < resp.Data.NumPages
	return out, hasMore, nil
}

func parseFlexibleInt(raw json.RawMessage) int {
	s := strings.TrimSpace(string(raw))
	s = strings.Trim(s, `"`)
	if s == "" || s == "null" {
		return 0
	}
	v, _ := strconv.Atoi(s)
	return v
}

// PageCount 轻量查询指定 BV 号的分 P 数量（走公开 pagelist 接口并按 BV 内存缓存）。
func (c *Client) PageCount(ctx context.Context, bvid string) (int, error) {
	bvid = strings.TrimSpace(bvid)
	if bvid == "" {
		return 1, nil
	}
	c.mu.RLock()
	if n, ok := c.pageCountCache[bvid]; ok {
		c.mu.RUnlock()
		return n, nil
	}
	c.mu.RUnlock()

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    []struct {
			CID  int64 `json:"cid"`
			Page int   `json:"page"`
		} `json:"data"`
	}
	endpoint := "https://api.bilibili.com/x/player/pagelist?bvid=" + url.QueryEscape(bvid)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return 0, err
	}
	if resp.Code != 0 {
		return 0, fmt.Errorf("bilibili: pagelist failed (code=%d %s)", resp.Code, resp.Message)
	}
	n := len(resp.Data)
	if n < 1 {
		n = 1
	}
	c.mu.Lock()
	if c.pageCountCache == nil {
		c.pageCountCache = make(map[string]int)
	}
	c.pageCountCache[bvid] = n
	c.mu.Unlock()
	return n, nil
}

// MusicRanking 获取 B 站音乐综合热歌榜第一页（兼容已有调用入口）。
func (c *Client) MusicRanking(ctx context.Context) ([]Track, error) {
	return c.MusicHotRank(ctx, 1)
}

// VideoDetail 获取视频详情、全部分 P 与关联合集信息。
func (c *Client) VideoDetail(ctx context.Context, bvid string) (VideoDetail, error) {
	bvid = ExtractBVID(bvid)
	if bvid == "" {
		return VideoDetail{}, fmt.Errorf("bilibili: invalid bvid")
	}

	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			BVID     string `json:"bvid"`
			AID      int64  `json:"aid"`
			CID      int64  `json:"cid"`
			Title    string `json:"title"`
			Desc     string `json:"desc"`
			Pic      string `json:"pic"`
			Duration int    `json:"duration"`
			Owner    struct {
				MID  int64  `json:"mid"`
				Name string `json:"name"`
			} `json:"owner"`
			Pages []struct {
				CID      int64  `json:"cid"`
				Page     int    `json:"page"`
				Part     string `json:"part"`
				Duration int    `json:"duration"`
			} `json:"pages"`
			UGCSeason *struct {
				ID       int64  `json:"id"`
				MID      int64  `json:"mid"`
				Title    string `json:"title"`
				Cover    string `json:"cover"`
				Sections []struct {
					Episodes []struct {
						BVID  string `json:"bvid"`
						AID   int64  `json:"aid"`
						CID   int64  `json:"cid"`
						Title string `json:"title"`
						Arc   struct {
							Pic      string `json:"pic"`
							Duration int    `json:"duration"`
						} `json:"arc"`
					} `json:"episodes"`
				} `json:"sections"`
			} `json:"ugc_season"`
		} `json:"data"`
	}
	if err := c.getWBIJSON(ctx, "https://api.bilibili.com/x/web-interface/wbi/view", map[string]string{
		"bvid": bvid,
	}, &resp); err != nil {
		return VideoDetail{}, err
	}
	if resp.Code != 0 {
		return VideoDetail{}, fmt.Errorf("bilibili: video detail failed (code=%d %s)", resp.Code, resp.Message)
	}

	detail := VideoDetail{
		BVID:      resp.Data.BVID,
		AID:       resp.Data.AID,
		CID:       resp.Data.CID,
		Title:     strings.TrimSpace(resp.Data.Title),
		Desc:      strings.TrimSpace(resp.Data.Desc),
		CoverURL:  normalizeImageURL(resp.Data.Pic),
		Duration:  resp.Data.Duration,
		Artist:    strings.TrimSpace(resp.Data.Owner.Name),
		ArtistMID: resp.Data.Owner.MID,
	}
	for _, p := range resp.Data.Pages {
		detail.Pages = append(detail.Pages, VideoPage{
			CID:      p.CID,
			Page:     p.Page,
			Part:     strings.TrimSpace(p.Part),
			Duration: p.Duration,
		})
	}
	if resp.Data.UGCSeason != nil {
		sec := &SeasonInfo{
			ID:       resp.Data.UGCSeason.ID,
			MID:      resp.Data.UGCSeason.MID,
			Title:    strings.TrimSpace(resp.Data.UGCSeason.Title),
			CoverURL: normalizeImageURL(resp.Data.UGCSeason.Cover),
		}
		for _, s := range resp.Data.UGCSeason.Sections {
			for _, ep := range s.Episodes {
				sec.Episodes = append(sec.Episodes, SeasonEpisode{
					BVID:     ep.BVID,
					AID:      ep.AID,
					CID:      ep.CID,
					Title:    strings.TrimSpace(ep.Title),
					CoverURL: normalizeImageURL(ep.Arc.Pic),
					Duration: ep.Arc.Duration,
				})
			}
		}
		detail.Season = sec
	}
	return detail, nil
}

type rawDashMedia struct {
	ID          int      `json:"id"`
	BaseURL     string   `json:"baseUrl"`
	BaseURLAlt  string   `json:"base_url"`
	BackupURL   []string `json:"backupUrl"`
	BackupAlt   []string `json:"backup_url"`
	Bandwidth   int      `json:"bandwidth"`
	MimeType    string   `json:"mimeType"`
	MimeTypeAlt string   `json:"mime_type"`
	Codecs      string   `json:"codecs"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	FrameRate   string   `json:"frameRate"`
	CodecID     int      `json:"codecid"`
	SegmentBase struct {
		Initialization string `json:"Initialization"`
		IndexRange     string `json:"indexRange"`
	} `json:"SegmentBase"`
	SegmentBaseAlt struct {
		Initialization string `json:"initialization"`
		IndexRange     string `json:"index_range"`
	} `json:"segment_base"`
}

func (m rawDashMedia) mime() string {
	if m.MimeType != "" {
		return m.MimeType
	}
	return m.MimeTypeAlt
}

func (m rawDashMedia) initRange() string {
	if m.SegmentBase.Initialization != "" {
		return m.SegmentBase.Initialization
	}
	return m.SegmentBaseAlt.Initialization
}

func (m rawDashMedia) indexRange() string {
	if m.SegmentBase.IndexRange != "" {
		return m.SegmentBase.IndexRange
	}
	return m.SegmentBaseAlt.IndexRange
}

func (m rawDashMedia) rankedURLs() []string {
	primary := m.BaseURL
	if primary == "" {
		primary = m.BaseURLAlt
	}
	backups := m.BackupURL
	if len(backups) == 0 {
		backups = m.BackupAlt
	}
	return rankCDNURLs(primary, backups)
}

// rankCDNURLs 按节点可靠性重排候选流地址：正规镜像 CDN 优先，慢速 PCDN (mcdn / szbdyd) 降权置底。
func rankCDNURLs(primary string, backups []string) []string {
	seen := make(map[string]struct{})
	var all []string
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" {
			return
		}
		if _, ok := seen[u]; ok {
			return
		}
		seen[u] = struct{}{}
		all = append(all, u)
	}
	add(primary)
	for _, b := range backups {
		add(b)
	}

	score := func(raw string) int {
		lower := strings.ToLower(raw)
		switch {
		case strings.Contains(lower, "mcdn.bilivideo") || strings.Contains(lower, ".szbdyd.com") || strings.Contains(lower, "os=mcdn"):
			return 30
		case strings.Contains(lower, "upos-") && strings.Contains(lower, "mirror"):
			return 1
		case strings.Contains(lower, "upos-") || strings.Contains(lower, "akamaized"):
			return 5
		default:
			return 10
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		return score(all[i]) < score(all[j])
	})
	return all
}

func parseDeadlineFromURLs(urls []string) time.Time {
	for _, raw := range urls {
		u, err := url.Parse(raw)
		if err != nil {
			continue
		}
		dl := u.Query().Get("deadline")
		if dl == "" {
			continue
		}
		if sec, err := strconv.ParseInt(dl, 10, 64); err == nil && sec > 0 {
			return time.Unix(sec, 0)
		}
	}
	return time.Time{}
}

func audioQualityLabel(id int, isFLAC bool) string {
	if isFLAC || id == 30251 {
		return "Hi-Res 无损"
	}
	switch id {
	case 30280:
		return "192K 高品质"
	case 30232:
		return "132K 标准"
	case 30216:
		return "64K 流畅"
	case 30250:
		return "杜比全景声"
	default:
		return fmt.Sprintf("%d", id)
	}
}

func videoQualityLabel(qn int) string {
	switch qn {
	case 120:
		return "4K"
	case 116:
		return "1080P 60帧"
	case 112:
		return "1080P 高码率"
	case 80:
		return "1080P"
	case 64:
		return "720P"
	case 32:
		return "480P"
	case 16:
		return "360P"
	default:
		return fmt.Sprintf("%dP", qn)
	}
}

// allowHEAACFallback 控制在硬件解码支持 HE-AAC 的平台（Android Media3 ExoPlayer）下，
// 当某条视频全部音轨均为 HE-AAC（mp4a.40.5/40.29）时允许兜底播放。
var allowHEAACFallback = runtime.GOOS == "android"

func isHEAACCodec(codec string) bool {
	lower := strings.ToLower(strings.TrimSpace(codec))
	return strings.HasPrefix(lower, "mp4a.40.5") || strings.HasPrefix(lower, "mp4a.40.29")
}

// isSupportedAudioCodec 过滤掉纯 Go 解码器不支持的 HE-AAC (SBR/PS) 与杜比 E-AC-3。
func isSupportedAudioCodec(codec string, isFLAC bool) bool {
	if isFLAC {
		return true
	}
	lower := strings.ToLower(strings.TrimSpace(codec))
	if lower == "" {
		return true
	}
	if isHEAACCodec(lower) {
		return false
	}
	if strings.Contains(lower, "ec-3") || strings.Contains(lower, "ac-3") || strings.Contains(lower, "ac-4") {
		return false
	}
	return strings.HasPrefix(lower, "mp4a.40.2") || strings.HasPrefix(lower, "flac")
}

// parsePlayURLPayload 解析 playurl 原始 JSON 响应，便于单测离线覆盖。
func parsePlayURLPayload(bvid string, cid int64, raw []byte) (*StreamSet, error) {
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			Dash *struct {
				Duration int            `json:"duration"`
				Video    []rawDashMedia `json:"video"`
				Audio    []rawDashMedia `json:"audio"`
				Flac     *struct {
					Display bool          `json:"display"`
					Audio   *rawDashMedia `json:"audio"`
				} `json:"flac"`
			} `json:"dash"`
			Volume *struct {
				MeasuredI    float64 `json:"measured_i"`
				TargetI      float64 `json:"target_i"`
				TargetOffset float64 `json:"target_offset"`
			} `json:"volume"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili: playurl failed (code=%d %s)", resp.Code, resp.Message)
	}
	if resp.Data.Dash == nil {
		return nil, ErrNoAudio
	}

	out := &StreamSet{
		BVID:      bvid,
		CID:       cid,
		Duration:  resp.Data.Dash.Duration,
		FetchedAt: time.Now(),
	}
	if resp.Data.Volume != nil && (resp.Data.Volume.MeasuredI != 0 || resp.Data.Volume.TargetOffset != 0) {
		out.Loudness = &LoudnessInfo{
			MeasuredI:    resp.Data.Volume.MeasuredI,
			TargetI:      resp.Data.Volume.TargetI,
			TargetOffset: resp.Data.Volume.TargetOffset,
		}
	}

	// 1. 优先收录大会员 Hi-Res 无损 FLAC（在 dash.flac.audio，而非 dash.audio）。
	if resp.Data.Dash.Flac != nil && resp.Data.Dash.Flac.Audio != nil {
		m := *resp.Data.Dash.Flac.Audio
		urls := m.rankedURLs()
		if len(urls) > 0 {
			out.Audio = append(out.Audio, AudioStream{
				ID:           m.ID,
				Codec:        m.Codecs,
				MimeType:     m.mime(),
				Bandwidth:    m.Bandwidth,
				URLs:         urls,
				InitRange:    m.initRange(),
				IndexRange:   m.indexRange(),
				QualityLabel: audioQualityLabel(m.ID, true),
				IsFLAC:       true,
			})
		}
	}

	// 2. 收录常规 DASH 音轨，跳过 HE-AAC / 杜比。
	for _, m := range resp.Data.Dash.Audio {
		if !isSupportedAudioCodec(m.Codecs, false) {
			continue
		}
		urls := m.rankedURLs()
		if len(urls) == 0 {
			continue
		}
		out.Audio = append(out.Audio, AudioStream{
			ID:           m.ID,
			Codec:        m.Codecs,
			MimeType:     m.mime(),
			Bandwidth:    m.Bandwidth,
			URLs:         urls,
			InitRange:    m.initRange(),
			IndexRange:   m.indexRange(),
			QualityLabel: audioQualityLabel(m.ID, false),
			IsFLAC:       false,
		})
	}
	// 2b. 若该视频全部音轨均为 HE-AAC 且当前平台支持硬解（如 Android Media3），兜底收录 HE-AAC 音轨。
	if len(out.Audio) == 0 && allowHEAACFallback {
		for _, m := range resp.Data.Dash.Audio {
			if !isHEAACCodec(m.Codecs) {
				continue
			}
			urls := m.rankedURLs()
			if len(urls) == 0 {
				continue
			}
			out.Audio = append(out.Audio, AudioStream{
				ID:           m.ID,
				Codec:        m.Codecs,
				MimeType:     m.mime(),
				Bandwidth:    m.Bandwidth,
				URLs:         urls,
				InitRange:    m.initRange(),
				IndexRange:   m.indexRange(),
				QualityLabel: audioQualityLabel(m.ID, false),
				IsFLAC:       false,
			})
		}
	}
	if len(out.Audio) == 0 {
		return nil, ErrNoAudio
	}

	// 音频按 FLAC 优先，再按带宽从高到低排序。
	sort.SliceStable(out.Audio, func(i, j int) bool {
		if out.Audio[i].IsFLAC != out.Audio[j].IsFLAC {
			return out.Audio[i].IsFLAC
		}
		if out.Audio[i].ID != out.Audio[j].ID {
			return out.Audio[i].ID > out.Audio[j].ID
		}
		return out.Audio[i].Bandwidth > out.Audio[j].Bandwidth
	})
	bestAudio := out.Audio[0]
	out.BestAudio = &bestAudio
	out.Deadline = parseDeadlineFromURLs(bestAudio.URLs)

	// 3. 收录视频轨：优先硬件解码兼容性最高的 H.264 (codecid=7)，再 HEVC (12)，最后 AV1 (13)。
	for _, m := range resp.Data.Dash.Video {
		urls := m.rankedURLs()
		if len(urls) == 0 {
			continue
		}
		out.Video = append(out.Video, VideoStream{
			ID:           m.ID,
			CodecID:      m.CodecID,
			Codec:        m.Codecs,
			MimeType:     m.mime(),
			Width:        m.Width,
			Height:       m.Height,
			FrameRate:    m.FrameRate,
			Bandwidth:    m.Bandwidth,
			URLs:         urls,
			InitRange:    m.initRange(),
			IndexRange:   m.indexRange(),
			QualityLabel: videoQualityLabel(m.ID),
		})
	}
	if len(out.Video) > 0 {
		out.BestVideo = selectBestVideo(out.Video)
		if out.Deadline.IsZero() && out.BestVideo != nil {
			out.Deadline = parseDeadlineFromURLs(out.BestVideo.URLs)
		}
	}
	return out, nil
}

// selectBestVideo 优先选择 1080P/720P 档位的 H.264 (AVC) 或 HEVC 视频轨，兼顾画质与切流起播速度。
func selectBestVideo(videos []VideoStream) *VideoStream {
	if len(videos) == 0 {
		return nil
	}
	codecRank := func(id int) int {
		switch id {
		case 7: // AVC / H.264，跨平台硬解兼容性最好
			return 0
		case 12: // HEVC / H.265
			return 1
		default: // AV1 等
			return 2
		}
	}
	qnScore := func(qn int) int {
		switch qn {
		case 80: // 1080P 最佳平衡
			return 0
		case 64: // 720P
			return 1
		case 112: // 1080P+
			return 2
		case 32: // 480P
			return 3
		case 116: // 1080P60
			return 4
		default:
			return 10
		}
	}
	sorted := make([]VideoStream, len(videos))
	copy(sorted, videos)
	sort.SliceStable(sorted, func(i, j int) bool {
		ci, cj := codecRank(sorted[i].CodecID), codecRank(sorted[j].CodecID)
		if ci != cj {
			return ci < cj
		}
		qi, qj := qnScore(sorted[i].ID), qnScore(sorted[j].ID)
		if qi != qj {
			return qi < qj
		}
		return sorted[i].Bandwidth > sorted[j].Bandwidth
	})
	best := sorted[0]
	return &best
}

// PlayURL 获取指定稿件与分 P 的 DASH 音视频流集合（一次请求同时拿到纯音频与原视频轨）。
func (c *Client) PlayURL(ctx context.Context, bvid string, cid int64) (*StreamSet, error) {
	bvid = ExtractBVID(bvid)
	if bvid == "" {
		return nil, fmt.Errorf("bilibili: invalid bvid")
	}
	resolvedFromDetail := false
	if cid <= 0 {
		detail, err := c.VideoDetail(ctx, bvid)
		if err != nil {
			return nil, err
		}
		cid = detail.CID
		resolvedFromDetail = true
	}

	params := map[string]string{
		"bvid":  bvid,
		"cid":   strconv.FormatInt(cid, 10),
		"fnval": "4048",
		"fnver": "0",
		"fourk": "1",
		"otype": "json",
	}
	if !c.Session().LoggedIn() {
		params["try_look"] = "1"
	}

	_ = c.EnsureGuestIdentity(ctx)
	wbiRetried := false
	forceRefreshWBI := false
	for {
		q, err := c.signWBI(ctx, params, forceRefreshWBI)
		forceRefreshWBI = false
		if err != nil {
			return nil, err
		}
		data, _, err := c.doRequest(ctx, http.MethodGet, "https://api.bilibili.com/x/player/wbi/playurl?"+q, nil, "")
		if err != nil {
			if !wbiRetried && errors.Is(err, ErrRiskControl) {
				wbiRetried = true
				forceRefreshWBI = true
				continue
			}
			return nil, err
		}
		var env struct {
			Code int `json:"code"`
		}
		if json.Unmarshal(data, &env) == nil {
			if env.Code == -352 && !wbiRetried {
				wbiRetried = true
				forceRefreshWBI = true
				continue
			}
			if env.Code == -404 && !resolvedFromDetail {
				resolvedFromDetail = true
				if detail, dErr := c.VideoDetail(ctx, bvid); dErr == nil && detail.CID > 0 && detail.CID != cid {
					cid = detail.CID
					params["cid"] = strconv.FormatInt(cid, 10)
					continue
				}
			}
		}
		return parsePlayURLPayload(bvid, cid, data)
	}
}

// UserFolders 获取用户创建的全部收藏夹。
func (c *Client) UserFolders(ctx context.Context, mid int64) ([]Folder, error) {
	if mid <= 0 {
		return nil, ErrNotLoggedIn
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    *struct {
			List []struct {
				ID         int64  `json:"id"`
				MID        int64  `json:"mid"`
				Title      string `json:"title"`
				MediaCount int    `json:"media_count"`
			} `json:"list"`
		} `json:"data"`
	}
	endpoint := fmt.Sprintf("https://api.bilibili.com/x/v3/fav/folder/created/list-all?up_mid=%d", mid)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili: list folders failed (code=%d %s)", resp.Code, resp.Message)
	}
	if resp.Data == nil {
		return nil, nil
	}
	folders := make([]Folder, 0, len(resp.Data.List))
	for _, f := range resp.Data.List {
		folders = append(folders, Folder{
			ID:         f.ID,
			MID:        f.MID,
			Title:      strings.TrimSpace(f.Title),
			MediaCount: f.MediaCount,
		})
	}
	return folders, nil
}

// CollectedFolders 获取用户订阅的收藏夹与合集（按 has_more 完整拉取）。
func (c *Client) CollectedFolders(ctx context.Context, mid int64) ([]Folder, error) {
	if mid <= 0 {
		return nil, ErrNotLoggedIn
	}
	var all []Folder
	for pn := 1; pn <= 20; pn++ {
		var resp struct {
			Code int `json:"code"`
			Data *struct {
				HasMore bool `json:"has_more"`
				List    []struct {
					ID         int64  `json:"id"`
					MID        int64  `json:"mid"`
					Title      string `json:"title"`
					Cover      string `json:"cover"`
					MediaCount int    `json:"media_count"`
					Attr       int    `json:"attr"`
					Type       int    `json:"type"` // 11 收藏夹, 21 合集
				} `json:"list"`
			} `json:"data"`
		}
		endpoint := fmt.Sprintf("https://api.bilibili.com/x/v3/fav/folder/collected/list?pn=%d&ps=20&up_mid=%d&platform=web", pn, mid)
		if err := c.getJSON(ctx, endpoint, &resp); err != nil {
			return all, err
		}
		if resp.Code != 0 || resp.Data == nil {
			break
		}
		for _, f := range resp.Data.List {
			all = append(all, Folder{
				ID:         f.ID,
				MID:        f.MID,
				Title:      strings.TrimSpace(f.Title),
				CoverURL:   normalizeImageURL(f.Cover),
				MediaCount: f.MediaCount,
				IsSeason:   f.Type == 21,
			})
		}
		if !resp.Data.HasMore {
			break
		}
	}
	return all, nil
}

// FolderResources 分页拉取收藏夹内视频，严格使用接口返回的 has_more 避免大收藏夹截断，并自动跳过已失效视频。
func (c *Client) FolderResources(ctx context.Context, mediaID int64, page int) (FolderPage, error) {
	if page <= 0 {
		page = 1
	}
	var resp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    *struct {
			HasMore bool `json:"has_more"`
			Medias  []struct {
				ID       int64  `json:"id"`
				BVID     string `json:"bvid"`
				Title    string `json:"title"`
				Cover    string `json:"cover"`
				Duration int    `json:"duration"`
				Page     int    `json:"page"`
				Attr     int    `json:"attr"` // 非 0 通常为失效稿件
				Upper    struct {
					MID  int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"upper"`
			} `json:"medias"`
		} `json:"data"`
	}
	endpoint := fmt.Sprintf("https://api.bilibili.com/x/v3/fav/resource/list?media_id=%d&pn=%d&ps=20&platform=web", mediaID, page)
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return FolderPage{}, err
	}
	if resp.Code != 0 || resp.Data == nil {
		return FolderPage{}, fmt.Errorf("bilibili: folder resources failed (code=%d %s)", resp.Code, resp.Message)
	}

	tracks := make([]Track, 0, len(resp.Data.Medias))
	for _, m := range resp.Data.Medias {
		if m.BVID == "" || m.Title == "已失效视频" || (m.Attr != 0 && m.Duration == 0) {
			continue
		}
		total := m.Page
		if total <= 0 {
			total = 1
		}
		tracks = append(tracks, Track{
			BVID:       m.BVID,
			AID:        m.ID,
			Title:      strings.TrimSpace(m.Title),
			Artist:     strings.TrimSpace(m.Upper.Name),
			ArtistMID:  m.Upper.MID,
			CoverURL:   normalizeImageURL(m.Cover),
			Duration:   m.Duration,
			Page:       1,
			TotalPages: total,
			Source:     "收藏夹",
		})
	}
	return FolderPage{
		Tracks:  tracks,
		HasMore: resp.Data.HasMore,
	}, nil
}

// SeasonResources 拉取订阅的合集内全部视频。
func (c *Client) SeasonResources(ctx context.Context, seasonID int64) ([]Track, error) {
	var all []Track
	for pn := 1; pn <= 20; pn++ {
		var resp struct {
			Code int `json:"code"`
			Data *struct {
				Info struct {
					Title string `json:"title"`
				} `json:"info"`
				Medias []struct {
					ID       int64  `json:"id"`
					BVID     string `json:"bvid"`
					Title    string `json:"title"`
					Cover    string `json:"cover"`
					Duration int    `json:"duration"`
					Upper    struct {
						MID  int64  `json:"mid"`
						Name string `json:"name"`
					} `json:"upper"`
				} `json:"medias"`
			} `json:"data"`
		}
		endpoint := fmt.Sprintf("https://api.bilibili.com/x/space/fav/season/list?season_id=%d&pn=%d&ps=20", seasonID, pn)
		if err := c.getJSON(ctx, endpoint, &resp); err != nil {
			return all, err
		}
		if resp.Code != 0 || resp.Data == nil || len(resp.Data.Medias) == 0 {
			break
		}
		for _, m := range resp.Data.Medias {
			if m.BVID == "" || m.Title == "已失效视频" {
				continue
			}
			all = append(all, Track{
				BVID:       m.BVID,
				AID:        m.ID,
				Title:      strings.TrimSpace(m.Title),
				Artist:     strings.TrimSpace(m.Upper.Name),
				ArtistMID:  m.Upper.MID,
				CoverURL:   normalizeImageURL(m.Cover),
				Duration:   m.Duration,
				Page:       1,
				TotalPages: 1,
				Source:     resp.Data.Info.Title,
			})
		}
		if len(resp.Data.Medias) < 20 {
			break
		}
	}
	return all, nil
}

// ToView 获取登录用户的“稍后再看”列表。
func (c *Client) ToView(ctx context.Context) ([]Track, error) {
	if !c.Session().LoggedIn() {
		return nil, ErrNotLoggedIn
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			List []struct {
				BVID     string `json:"bvid"`
				AID      int64  `json:"aid"`
				CID      int64  `json:"cid"`
				Title    string `json:"title"`
				Pic      string `json:"pic"`
				Duration int    `json:"duration"`
				Videos   int    `json:"videos"`
				Owner    struct {
					MID  int64  `json:"mid"`
					Name string `json:"name"`
				} `json:"owner"`
			} `json:"list"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, "https://api.bilibili.com/x/v2/history/toview/web", &resp); err != nil {
		return nil, err
	}
	if resp.Code == -101 {
		return nil, ErrNotLoggedIn
	}
	tracks := make([]Track, 0, len(resp.Data.List))
	for _, item := range resp.Data.List {
		if item.BVID == "" {
			continue
		}
		total := item.Videos
		if total <= 0 {
			total = 1
		}
		tracks = append(tracks, Track{
			BVID:       item.BVID,
			AID:        item.AID,
			CID:        item.CID,
			Title:      strings.TrimSpace(item.Title),
			Artist:     strings.TrimSpace(item.Owner.Name),
			ArtistMID:  item.Owner.MID,
			CoverURL:   normalizeImageURL(item.Pic),
			Duration:   item.Duration,
			Page:       1,
			TotalPages: total,
			Source:     "稍后再看",
		})
	}
	return tracks, nil
}

// Subtitles 拉取指定视频的 B 站自带 CC/AI 字幕列表。
func (c *Client) Subtitles(ctx context.Context, bvid string, cid int64) ([]SubtitleTrack, error) {
	if bvid == "" || cid <= 0 {
		return nil, nil
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Subtitle struct {
				Subtitles []struct {
					Lan         string `json:"lan"`
					LanDoc      string `json:"lan_doc"`
					SubtitleURL string `json:"subtitle_url"`
				} `json:"subtitles"`
			} `json:"subtitle"`
		} `json:"data"`
	}
	err := c.getWBIJSON(ctx, "https://api.bilibili.com/x/player/wbi/v2", map[string]string{
		"bvid": bvid,
		"cid":  strconv.FormatInt(cid, 10),
	}, &resp)
	if err != nil || resp.Code != 0 {
		return nil, err
	}
	out := make([]SubtitleTrack, 0, len(resp.Data.Subtitle.Subtitles))
	for _, sub := range resp.Data.Subtitle.Subtitles {
		if sub.SubtitleURL == "" {
			continue
		}
		out = append(out, SubtitleTrack{
			Lang:    sub.Lan,
			LangDoc: sub.LanDoc,
			URL:     normalizeImageURL(sub.SubtitleURL),
		})
	}
	return out, nil
}

// DownloadSubtitle 下载并解析一条 B 站 BCC JSON 字幕。
func (c *Client) DownloadSubtitle(ctx context.Context, subtitleURL string) ([]SubtitleCue, error) {
	if subtitleURL == "" {
		return nil, nil
	}
	var payload struct {
		Body []SubtitleCue `json:"body"`
	}
	if err := c.getJSON(ctx, normalizeImageURL(subtitleURL), &payload); err != nil {
		return nil, err
	}
	return payload.Body, nil
}
