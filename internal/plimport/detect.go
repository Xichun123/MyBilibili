package plimport

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	reExtractURL = regexp.MustCompile(`https?://[^\s<>'"\p{Han}]+`)
	reKugouCode  = regexp.MustCompile(`(?i)(?:酷狗码|酷狗歌单码|kugou\s*code)\s*[:：#]?\s*(\d{5,15})`)
	rePureDigits = regexp.MustCompile(`^\d{5,15}$`)
	reTrailingURLPunct = regexp.MustCompile(`[)\]}>"'.,;!?，。！？；：）》」】]+$`)
)

// DetectInput 分析用户粘贴的链接、微信/App 分享文案、纯数字 ID 或多行歌单文本。
func DetectInput(raw string) DetectedInput {
	trimmed := strings.TrimSpace(strings.TrimPrefix(raw, "\uFEFF"))
	if trimmed == "" {
		return DetectedInput{Kind: InputEmpty}
	}

	// 1. 优先识别显式「酷狗码：12345678」文案（不依赖 URL）
	if m := reKugouCode.FindStringSubmatch(trimmed); len(m) == 2 {
		return DetectedInput{
			Kind:     InputKugouCode,
			Platform: PlatformKugou,
			ID:       m[1],
			Summary:  fmt.Sprintf("已识别：酷狗歌单码（%s）", m[1]),
		}
	}

	// 2. 从分享文案或链接中提取 URL（如：分享xxx创建的歌单「yyy」https://163cn.tv/xxx）
	if rawURL := extractFirstURL(trimmed); rawURL != "" {
		// 若多行文本里只有少量行或明显是 App 分享文案（<= 4 行且不含 M3U/CSV 特征），按链接解析
		lines := countNonEmptyLines(trimmed)
		if lines <= 4 && !looksLikeM3U(trimmed) && !looksLikeCSV(trimmed) {
			plat := detectPlatformFromURL(rawURL)
			if plat != PlatformUnknown {
				return DetectedInput{
					Kind:     InputURL,
					Platform: plat,
					RawURL:   rawURL,
					Summary:  "已识别：" + plat.Label() + "歌单链接",
				}
			}
			// 单行未知域名 URL 仍标为 URL，便于后续给出明确提示
			if lines == 1 {
				return DetectedInput{
					Kind:     InputURL,
					Platform: PlatformUnknown,
					RawURL:   rawURL,
					Summary:  "暂不支持该链接域名，请粘贴受支持平台链接或文本歌单",
				}
			}
		}
	}

	// 3. 纯数字 ID（可能是网易云 / QQ 音乐 / 酷狗码 / 酷我，存在歧义）
	if rePureDigits.MatchString(trimmed) {
		return DetectedInput{
			Kind:    InputAmbiguousNumeric,
			ID:      trimmed,
			Summary: "识别为纯数字歌单 ID，请选择来源平台",
		}
	}

	// 4. 其余视为文本 / M3U / CSV 歌单
	n := estimateTextTrackCount(trimmed)
	summary := "已识别：纯文本歌单"
	switch {
	case looksLikeM3U(trimmed):
		summary = fmt.Sprintf("已识别：M3U 播放列表（约 %d 首）", n)
	case looksLikeCSV(trimmed):
		summary = fmt.Sprintf("已识别：CSV 歌单表格（约 %d 首）", n)
	case n > 0:
		summary = fmt.Sprintf("已识别：文本歌单（约 %d 首）", n)
	}
	return DetectedInput{
		Kind:      InputText,
		Platform:  PlatformText,
		LineCount: n,
		Summary:   summary,
	}
}

// IsExternalPlaylistURL 判断粘贴到搜索框或剪贴板的文本是否包含受支持的外部平台歌单链接或酷狗码。
func IsExternalPlaylistURL(raw string) bool {
	d := DetectInput(raw)
	if d.Kind == InputKugouCode {
		return true
	}
	if d.Kind != InputURL || d.Platform == PlatformUnknown {
		return false
	}
	return true
}

func extractFirstURL(s string) string {
	m := reExtractURL.FindString(s)
	if m == "" {
		return ""
	}
	m = reTrailingURLPunct.ReplaceAllString(m, "")
	return strings.TrimSpace(m)
}

func detectPlatformFromURL(rawURL string) Platform {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return PlatformUnknown
	}
	host := strings.ToLower(u.Hostname())
	path := strings.ToLower(u.Path)
	rawLower := strings.ToLower(rawURL)

	switch {
	case host == "163cn.tv" || host == "163cn.com" || strings.HasSuffix(host, ".163cn.tv") ||
		host == "music.163.com" || strings.HasSuffix(host, ".music.163.com"):
		return PlatformNetEase

	case host == "y.qq.com" || strings.HasSuffix(host, ".y.qq.com"):
		return PlatformQQ

	case host == "kugou.com" || strings.HasSuffix(host, ".kugou.com"):
		return PlatformKugou

	case host == "kuwo.cn" || strings.HasSuffix(host, ".kuwo.cn"):
		return PlatformKuwo

	case host == "qishui.douyin.com" || strings.HasSuffix(host, ".qishui.com") || host == "qishui.com" ||
		(host == "music.douyin.com" && (strings.Contains(path, "qishui") || strings.Contains(rawLower, "playlist_id="))):
		return PlatformQishui

	case host == "open.spotify.com" || host == "play.spotify.com" || host == "spotify.link" || host == "spoti.fi":
		return PlatformSpotify

	case host == "music.apple.com" || host == "geo.music.apple.com" || host == "itunes.apple.com":
		return PlatformApple

	default:
		return PlatformUnknown
	}
}

func countNonEmptyLines(s string) int {
	n := 0
	for _, ln := range strings.Split(s, "\n") {
		if strings.TrimSpace(ln) != "" {
			n++
		}
	}
	return n
}

func estimateTextTrackCount(s string) int {
	pl, err := ParseTextPlaylist(s, ParseOptions{})
	if err != nil || pl == nil {
		return 0
	}
	return len(pl.Tracks)
}
