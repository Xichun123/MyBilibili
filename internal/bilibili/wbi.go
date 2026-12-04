package bilibili

import (
	"context"
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

var wbiMixinKeyEncTab = [...]int{
	46, 47, 18, 2, 53, 8, 23, 32, 15, 50, 10, 31, 58, 3, 45, 35,
	27, 43, 5, 49, 33, 9, 42, 19, 29, 28, 14, 39, 12, 38, 41, 13,
	37, 48, 7, 16, 24, 55, 40, 61, 26, 17, 0, 1, 60, 51, 30, 4,
	22, 25, 54, 21, 56, 59, 6, 63, 57, 62, 11, 36, 20, 34, 44, 52,
}

func deriveMixinKey(imgKey, subKey string) string {
	orig := imgKey + subKey
	if len(orig) < 64 {
		return ""
	}
	var b strings.Builder
	b.Grow(32)
	for i := 0; i < 32; i++ {
		idx := wbiMixinKeyEncTab[i]
		if idx < len(orig) {
			b.WriteByte(orig[idx])
		}
	}
	return b.String()
}

func extractWBIKeyFromURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err == nil && u.Path != "" {
		raw = u.Path
	}
	base := path.Base(raw)
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		return base[:dot]
	}
	return base
}

func filterWBIValue(v string) string {
	var b strings.Builder
	b.Grow(len(v))
	for i := 0; i < len(v); i++ {
		switch v[i] {
		case '!', '\'', '(', ')', '*':
			continue
		default:
			b.WriteByte(v[i])
		}
	}
	return b.String()
}

// encodeURIComponent 严格模拟 JS encodeURIComponent：
// 空格编码为 %20（绝不使用 +），百分号十六进制字母全部大写。
func encodeURIComponent(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s) * 2)
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isUnreserved := (ch >= 'a' && ch <= 'z') ||
			(ch >= 'A' && ch <= 'Z') ||
			(ch >= '0' && ch <= '9') ||
			ch == '-' || ch == '_' || ch == '.' || ch == '!' || ch == '~' || ch == '*' || ch == '\'' || ch == '(' || ch == ')'
		if isUnreserved {
			b.WriteByte(ch)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexDigits[ch>>4])
			b.WriteByte(hexDigits[ch&0x0F])
		}
	}
	return b.String()
}

// SignWBIWithKey 使用给定 imgKey/subKey 和时间戳生成已签名的查询串。
func SignWBIWithKey(params map[string]string, imgKey, subKey string, now time.Time) (string, error) {
	mixinKey := deriveMixinKey(imgKey, subKey)
	if len(mixinKey) != 32 {
		return "", fmt.Errorf("bilibili: invalid wbi keys")
	}

	merged := make(map[string]string, len(params)+1)
	for k, v := range params {
		if k == "w_rid" || k == "wts" {
			continue
		}
		merged[k] = filterWBIValue(v)
	}
	merged["wts"] = strconv.FormatInt(now.Unix(), 10)

	keys := make([]string, 0, len(merged))
	for k := range merged {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var query strings.Builder
	for i, k := range keys {
		if i > 0 {
			query.WriteByte('&')
		}
		query.WriteString(encodeURIComponent(k))
		query.WriteByte('=')
		query.WriteString(encodeURIComponent(merged[k]))
	}
	baseQuery := query.String()
	sum := md5.Sum([]byte(baseQuery + mixinKey))
	wRid := hex.EncodeToString(sum[:])
	return baseQuery + "&w_rid=" + wRid, nil
}

func (c *Client) getWBIKeys(ctx context.Context, forceRefresh bool) (string, string, error) {
	c.mu.RLock()
	if !forceRefresh && c.wbiImgKey != "" && c.wbiSubKey != "" && time.Since(c.wbiFetchedAt) < 6*time.Hour {
		img, sub := c.wbiImgKey, c.wbiSubKey
		c.mu.RUnlock()
		return img, sub, nil
	}
	c.mu.RUnlock()

	var resp struct {
		Code int `json:"code"`
		Data struct {
			WbiImg struct {
				ImgURL string `json:"img_url"`
				SubURL string `json:"sub_url"`
			} `json:"wbi_img"`
		} `json:"data"`
	}
	if err := c.getJSON(ctx, "https://api.bilibili.com/x/web-interface/nav", &resp); err != nil {
		return "", "", err
	}
	imgKey := extractWBIKeyFromURL(resp.Data.WbiImg.ImgURL)
	subKey := extractWBIKeyFromURL(resp.Data.WbiImg.SubURL)
	if imgKey == "" || subKey == "" {
		return "", "", fmt.Errorf("bilibili: nav returned empty wbi keys (code=%d)", resp.Code)
	}

	c.mu.Lock()
	c.wbiImgKey = imgKey
	c.wbiSubKey = subKey
	c.wbiFetchedAt = time.Now()
	c.mu.Unlock()
	return imgKey, subKey, nil
}

func (c *Client) signWBI(ctx context.Context, params map[string]string, forceRefresh bool) (string, error) {
	imgKey, subKey, err := c.getWBIKeys(ctx, forceRefresh)
	if err != nil {
		return "", err
	}
	return SignWBIWithKey(params, imgKey, subKey, time.Now())
}

// refreshBiliTicket 通过官方 GenWebTicket 接口获取 3 天有效的 bili_ticket 以显著降低风控概率。
func (c *Client) refreshBiliTicket(ctx context.Context) error {
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	mac := hmac.New(sha256.New, []byte("XgwSnGZ1p"))
	mac.Write([]byte("ts" + ts))
	hexSign := hex.EncodeToString(mac.Sum(nil))

	c.mu.RLock()
	csrf := c.session.BiliJCT
	c.mu.RUnlock()

	q := url.Values{}
	q.Set("key_id", "ec02")
	q.Set("hexsign", hexSign)
	q.Set("context[ts]", ts)
	if csrf != "" {
		q.Set("csrf", csrf)
	}
	endpoint := "https://api.bilibili.com/bapis/bilibili.api.ticket.v1.Ticket/GenWebTicket?" + q.Encode()
	body, _, err := c.doRequest(ctx, "POST", endpoint, nil, "")
	if err != nil {
		return err
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			Ticket    string `json:"ticket"`
			CreatedAt int64  `json:"created_at"`
			TTL       int64  `json:"ttl"`
			Nav       struct {
				Img string `json:"img"`
				Sub string `json:"sub"`
			} `json:"nav"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return err
	}
	if resp.Code != 0 || resp.Data.Ticket == "" {
		return fmt.Errorf("bilibili: gen web ticket failed (code=%d)", resp.Code)
	}

	c.mu.Lock()
	c.session.BiliTicket = resp.Data.Ticket
	ttl := resp.Data.TTL
	if ttl <= 0 {
		ttl = 259200
	}
	c.session.TicketExpireAt = time.Now().Add(time.Duration(ttl) * time.Second)
	if img := extractWBIKeyFromURL(resp.Data.Nav.Img); img != "" {
		if sub := extractWBIKeyFromURL(resp.Data.Nav.Sub); sub != "" {
			c.wbiImgKey = img
			c.wbiSubKey = sub
			c.wbiFetchedAt = time.Now()
		}
	}
	c.mu.Unlock()
	return nil
}
