package plimport

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"
)

const (
	desktopUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	mobileUA  = "Mozilla/5.0 (iPhone; CPU iPhone OS 17_6 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 Mobile/15E148 Safari/604.1"
)

// Parser 负责跨平台免登录解析外部歌单链接、歌单码与文本/文件。
type Parser struct {
	httpClient *http.Client

	// 可在单元测试中覆写各平台上游地址
	neteaseBaseURL    string
	qqCBaseURL        string
	qqIBaseURL        string
	qqUBaseURL        string
	kugouCmdURL       string
	kugouCDNBaseURL   string
	kugouMobileWebURL string
	kugouLegacyURL    string
	kuwoWebBaseURL    string
	kuwoNPLBaseURL    string
	qishuiAPIBases    []string
	qishuiShareBase   string
	spotifyEmbedBase  string
	spotifyPartnerURL string
	appleWebBase      string
	appleAMPBase      string

	appleMu    sync.Mutex
	appleToken string
}

// NewParser 创建继承系统代理配置的外部歌单解析器。
func NewParser() *Parser {
	return NewParserWithClient(&http.Client{
		Transport: netproxy.Transport(),
		Timeout:   15 * time.Second,
	})
}

// NewParserWithClient 使用指定 HTTP 客户端创建解析器（便于测试注入 mock Server）。
func NewParserWithClient(hc *http.Client) *Parser {
	if hc == nil {
		hc = &http.Client{
			Transport: netproxy.Transport(),
			Timeout:   15 * time.Second,
		}
	}
	return &Parser{
		httpClient:        hc,
		neteaseBaseURL:    "https://music.163.com",
		qqCBaseURL:        "https://c.y.qq.com",
		qqIBaseURL:        "https://i.y.qq.com",
		qqUBaseURL:        "https://u.y.qq.com",
		kugouCmdURL:       "https://t.kugou.com/command/",
		kugouCDNBaseURL:   "https://pubsongscdn.kugou.com",
		kugouMobileWebURL: "https://m.kugou.com",
		kugouLegacyURL:    "http://mobilecdn.kugou.com",
		kuwoWebBaseURL:    "https://www.kuwo.cn",
		kuwoNPLBaseURL:    "https://nplserver.kuwo.cn",
		qishuiAPIBases: []string{
			"https://beta-luna.douyin.com",
			"https://api.qishui.com",
			"https://api5-lf.qishui.com",
		},
		qishuiShareBase:   "https://music.douyin.com",
		spotifyEmbedBase:  "https://open.spotify.com",
		spotifyPartnerURL: "https://api-partner.spotify.com/pathfinder/v1/query",
		appleWebBase:      "https://music.apple.com",
		appleAMPBase:      "https://amp-api.music.apple.com",
	}
}

// Parse 解析用户输入（链接、分享文案、纯数字 ID 或多行文本/CSV/M3U）并返回标准化外部歌单。
func (p *Parser) Parse(ctx context.Context, rawInput string, opts ParseOptions) (*SourcePlaylist, error) {
	det := DetectInput(rawInput)
	switch det.Kind {
	case InputEmpty:
		return nil, fmt.Errorf("请粘贴歌单链接、歌单码或曲目文本")

	case InputText:
		return ParseTextPlaylist(rawInput, opts)

	case InputKugouCode:
		return p.parseKugouByCode(ctx, det.ID)

	case InputAmbiguousNumeric:
		plat := opts.PlatformHint
		if plat == PlatformUnknown {
			return nil, fmt.Errorf("识别为纯数字 ID（%s），请先选择来源平台（网易云 / QQ 音乐 / 酷狗码 / 酷我）", det.ID)
		}
		switch plat {
		case PlatformNetEase:
			return p.parseNetEaseByID(ctx, det.ID)
		case PlatformQQ:
			return p.parseQQByID(ctx, det.ID)
		case PlatformKugou:
			return p.parseKugouByCode(ctx, det.ID)
		case PlatformKuwo:
			return p.parseKuwoByID(ctx, det.ID)
		default:
			return nil, fmt.Errorf("暂不支持通过纯数字 ID 导入 %s", plat.Label())
		}

	case InputURL:
		resolvedURL := det.RawURL
		plat := det.Platform
		// 对短链或跳转域名统一跟随 HTTP 重定向，避免各平台重复处理
		if needsRedirectFollow(resolvedURL) {
			ua := desktopUA
			if plat == PlatformKugou || plat == PlatformQishui {
				ua = mobileUA
			}
			if next, err := p.resolveRedirects(ctx, resolvedURL, ua); err == nil && next != "" {
				resolvedURL = next
				if p2 := detectPlatformFromURL(resolvedURL); p2 != PlatformUnknown {
					plat = p2
				}
			}
		}

		switch plat {
		case PlatformNetEase:
			return p.parseNetEaseURL(ctx, resolvedURL)
		case PlatformQQ:
			return p.parseQQURL(ctx, resolvedURL)
		case PlatformKugou:
			return p.parseKugouURL(ctx, resolvedURL)
		case PlatformKuwo:
			return p.parseKuwoURL(ctx, resolvedURL)
		case PlatformQishui:
			return p.parseQishuiURL(ctx, resolvedURL)
		case PlatformSpotify:
			return p.parseSpotifyURL(ctx, resolvedURL)
		case PlatformApple:
			return p.parseAppleURL(ctx, resolvedURL)
		default:
			return nil, fmt.Errorf("暂不支持该链接来源，支持网易云、QQ 音乐、酷狗、酷我、汽水音乐、Spotify、Apple Music 或粘贴文本歌单")
		}
	default:
		return nil, fmt.Errorf("无法识别该输入格式")
	}
}

func needsRedirectFollow(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "163cn.tv", "163cn.com", "c6.y.qq.com", "t.kugou.com", "t1.kugou.com",
		"t.kuwo.cn", "qishui.douyin.com", "spotify.link", "spoti.fi", "geo.music.apple.com":
		return true
	}
	if strings.Contains(host, "kuwo.cn") && strings.HasPrefix(strings.ToLower(u.Path), "/s/") {
		return true
	}
	return false
}

// resolveRedirects 跟随最多 8 跳 HTTP 3xx 重定向，返回最终落地 URL。
func (p *Parser) resolveRedirects(ctx context.Context, rawURL, ua string) (string, error) {
	noFollow := *p.httpClient
	noFollow.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	cur := rawURL
	for i := 0; i < 8; i++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if err != nil {
			return cur, err
		}
		if ua != "" {
			req.Header.Set("User-Agent", ua)
		}
		resp, err := noFollow.Do(req)
		if err != nil {
			return cur, err
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if resp.StatusCode < 300 || resp.StatusCode >= 400 {
			return cur, nil
		}
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc == "" {
			return cur, nil
		}
		base, err := url.Parse(cur)
		if err != nil {
			return cur, err
		}
		next, err := base.Parse(loc)
		if err != nil {
			return cur, err
		}
		if next.Scheme != "http" && next.Scheme != "https" {
			return cur, nil
		}
		cur = next.String()
	}
	return cur, nil
}

func (p *Parser) doHTTP(ctx context.Context, method, endpoint string, body io.Reader, headers map[string]string, maxBytes int64) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("User-Agent", desktopUA)
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")
	for k, v := range headers {
		if v == "" {
			// Go net/http 删除 User-Agent 会自动补 "Go-http-client/1.1"，显式置空串可真正省略 UA 头（酷狗口令接口依赖此行为）
			req.Header.Set(k, "")
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if maxBytes <= 0 {
		maxBytes = 12 << 20
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	return data, resp.StatusCode, err
}

func normalizeHTTPSURL(u string) string {
	u = strings.TrimSpace(u)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "//") {
		return "https:" + u
	}
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}
