package comments

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	reCommentEmoji = regexp.MustCompile(`\[[^\s\[\]]{1,12}\]`)
	reExcessLines  = regexp.MustCompile(`\n{3,}`)
	reTimestamp    = regexp.MustCompile(`(\d{1,2}):([0-5]\d)(?::([0-5]\d))?`)
)

// 常见网易云音乐文本表情码到系统原生 Unicode Emoji 的映射表（零额外图片请求）。
var neteaseEmojiMap = map[string]string{
	"[大哭]": "😭", "[流泪]": "😢", "[泪]": "😢", "[悲伤]": "😔",
	"[微笑]": "🙂", "[可爱]": "😊", "[憨笑]": "😄", "[大笑]": "😂",
	"[笑哭]": "😂", "[呲牙]": "😁", "[偷笑]": "🤭", "[坏笑]": "😏",
	"[奸笑]": "😏", "[色]": "😍", "[亲亲]": "😘", "[飞吻]": "😘",
	"[害羞]": "😳", "[吐舌]": "😜", "[调皮]": "😜", "[鬼脸]": "😜",
	"[得意]": "😎", "[酷]": "😎", "[墨镜]": "😎", "[撇嘴]": "😒",
	"[委屈]": "🥺", "[皱眉]": "😟", "[惶恐]": "😨", "[恐惧]": "😱",
	"[惊恐]": "😱", "[惊讶]": "😮", "[吃惊]": "😮", "[呆]": "😶",
	"[发呆]": "😶", "[石化]": "🗿", "[晕]": "😵", "[生病]": "🤒",
	"[口罩]": "😷", "[吐]": "🤮", "[怒]": "😠", "[生气]": "😠",
	"[发怒]": "😡", "[咒骂]": "🤬", "[抓狂]": "😫", "[哀伤]": "😞",
	"[困]": "😪", "[睡]": "😴", "[打哈欠]": "🥱", "[闭嘴]": "🤐",
	"[嘘]": "🤫", "[思考]": "🤔", "[疑问]": "❓", "[汗]": "😅",
	"[尴尬]": "😅", "[流汗]": "😓", "[衰]": "😩", "[骷髅]": "💀",
	"[裂开]": "🤯", "[狗头]": "🐶", "[狗狗]": "🐶", "[猪头]": "🐷",
	"[猫]": "🐱", "[星星]": "⭐", "[月亮]": "🌙", "[太阳]": "☀️",
	"[爱心]": "❤️", "[心碎]": "💔", "[点赞]": "👍", "[强]": "👍",
	"[大拇指]": "👍", "[弱]": "👎", "[握手]": "🤝", "[胜利]": "✌️",
	"[抱拳]": "🙏", "[拜托]": "🙏", "[合十]": "🙏", "[鼓掌]": "👏",
	"[加油]": "💪", "[玫瑰]": "🌹", "[凋谢]": "🥀", "[礼物]": "🎁",
	"[蛋糕]": "🎂", "[干杯]": "🍻", "[咖啡]": "☕", "[音乐]": "🎵",
	"[听歌]": "🎧", "[火]": "🔥", "[吐血]": "🩸", "[摸头]": "🤗",
	"[抱抱]": "🤗", "[拥抱]": "🤗", "[比心]": "🫶", "[OK]": "👌",
	"[ok]": "👌", "[机智]": "💡", "[吃瓜]": "🍉", "[打call]": "📣",
	"[派对]": "🎉", "[撒花]": "🎉", "[庆祝]": "🎉", "[福]": "🧧",
	"[再见]": "👋", "[拜拜]": "👋", "[抠鼻]": "🤨", "[白眼]": "🙄",
	"[翻白眼]": "🙄", "[鄙视]": "😒", "[无奈]": "🤷", "[叹气]": "😮‍💨",
	"[幽灵]": "👻", "[便便]": "💩", "[闪电]": "⚡", "[彩虹]": "🌈",
	// 网易云常见新表情与 B 站常见文字表情码
	"[认可]": "👍", "[加一]": "➕", "[跳舞]": "💃", "[拜]": "🙏",
	"[这边]": "👉", "[星星眼]": "🤩", "[泪目]": "🥹", "[发疯]": "🤪",
	"[赞]": "👍", "[心]": "❤️", "[支持]": "👍", "[喜欢]": "😍",
	"[doge]": "🐶", "[脱单doge]": "🐶", "[tv_doge]": "🐶", "[tv_微笑]": "🙂",
	"[tv_白眼]": "🙄", "[tv_流泪]": "😢", "[tv_大哭]": "😭", "[tv_点赞]": "👍",
	"[tv_可爱]": "😊", "[tv_偷笑]": "🤭", "[tv_坏笑]": "😏", "[tv_思考]": "🤔",
	"[tv_害羞]": "😳", "[tv_发怒]": "😡", "[tv_惊讶]": "😮", "[tv_汗]": "😅",
	"[妙啊]": "👏", "[滑稽]": "😏", "[藏狐]": "🦊", "[脸红]": "😳",
	"[辣眼睛]": "😖", "[灵魂出窍]": "👻", "[疼]": "😣", "[嘘声]": "🤫",
}

// FormatCommentText 规范化评论正文：转换网易云与 B 站常见方括号表情码、压缩连续空行并裁剪首尾空白。
func FormatCommentText(raw string, _ Source) string {
	s := strings.ReplaceAll(raw, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = reCommentEmoji.ReplaceAllStringFunc(s, func(tok string) string {
		if repl, ok := neteaseEmojiMap[tok]; ok {
			return repl
		}
		return tok
	})
	s = reExcessLines.ReplaceAllString(s, "\n\n")
	return strings.TrimSpace(s)
}

// NormalizeAvatarURL 将头像链接统一升级为 HTTPS 并附加轻量缩略图参数，避免原图撑爆内存。
func NormalizeAvatarURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if strings.HasPrefix(u, "//") {
		u = "https:" + u
	} else if strings.HasPrefix(u, "http://") {
		u = "https://" + strings.TrimPrefix(u, "http://")
	}
	switch {
	case strings.Contains(u, "music.126.net"):
		if !strings.Contains(u, "param=") {
			sep := "?"
			if strings.Contains(u, "?") {
				sep = "&"
			}
			u += sep + "param=80y80"
		}
	case strings.Contains(u, "hdslb.com"):
		if !strings.Contains(u, "@") {
			u += "@80w_80h_1c.jpg"
		}
	}
	return u
}

// FormatCount 将点赞或评论数量格式化为易读短文案（如 1.2万）。
func FormatCount(n int) string {
	if n <= 0 {
		return ""
	}
	if n < 10000 {
		return strconv.Itoa(n)
	}
	if n < 100000000 {
		v := float64(n) / 10000.0
		if v >= 100 {
			return fmt.Sprintf("%.0f万", v)
		}
		s := fmt.Sprintf("%.1f", v)
		s = strings.TrimSuffix(s, ".0")
		return s + "万"
	}
	v := float64(n) / 100000000.0
	s := fmt.Sprintf("%.1f", v)
	s = strings.TrimSuffix(s, ".0")
	return s + "亿"
}

// FormatRelativeTime 将 Unix 秒时间戳格式化为清爽的中文时间显示。
func FormatRelativeTime(unixSec int64, now time.Time) string {
	if unixSec <= 0 {
		return ""
	}
	t := time.Unix(unixSec, 0).In(now.Location())
	diff := now.Sub(t)
	switch {
	case diff < 0:
		return t.Format("2006-01-02")
	case diff < time.Minute:
		return "刚刚"
	case diff < time.Hour:
		return fmt.Sprintf("%d分钟前", int(diff.Minutes()))
	case diff < 24*time.Hour && t.YearDay() == now.YearDay() && t.Year() == now.Year():
		return fmt.Sprintf("%d小时前", int(diff.Hours()))
	case now.AddDate(0, 0, -1).YearDay() == t.YearDay() && now.AddDate(0, 0, -1).Year() == t.Year():
		return "昨天 " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("01-02")
	default:
		return t.Format("2006-01-02")
	}
}

func isDigitOrColon(b byte) bool {
	return (b >= '0' && b <= '9') || b == ':'
}

// ExtractTimestamps 从 B 站评论正文中提取可点击空降的时间点（MM:SS 或 HH:MM:SS），去重并过滤超出曲目时长的值。
func ExtractTimestamps(text string, maxDurationSec int) []TimestampRef {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	indices := reTimestamp.FindAllStringSubmatchIndex(text, 12)
	if len(indices) == 0 {
		return nil
	}
	seen := make(map[int]struct{}, len(indices))
	out := make([]TimestampRef, 0, len(indices))
	for _, idx := range indices {
		start, end := idx[0], idx[1]
		if (start > 0 && isDigitOrColon(text[start-1])) || (end < len(text) && isDigitOrColon(text[end])) {
			continue
		}
		a, err1 := strconv.Atoi(text[idx[2]:idx[3]])
		b, err2 := strconv.Atoi(text[idx[4]:idx[5]])
		if err1 != nil || err2 != nil {
			continue
		}
		var sec int
		var label string
		if idx[6] >= 0 && idx[7] >= 0 {
			c, err3 := strconv.Atoi(text[idx[6]:idx[7]])
			if err3 != nil || a > 23 {
				continue
			}
			sec = a*3600 + b*60 + c
			label = fmt.Sprintf("%d:%02d:%02d", a, b, c)
		} else {
			sec = a*60 + b
			label = fmt.Sprintf("%02d:%02d", a, b)
		}
		if sec <= 0 {
			continue
		}
		if maxDurationSec > 0 && sec >= maxDurationSec {
			continue
		}
		if _, dup := seen[sec]; dup {
			continue
		}
		seen[sec] = struct{}{}
		out = append(out, TimestampRef{Label: label, Seconds: sec})
		if len(out) >= 4 {
			break
		}
	}
	return out
}

// FoldText 按最大行数与最大字数折叠长评论，返回裁剪后的文本及是否发生了折叠。
func FoldText(text string, maxLines, maxRunes int) (string, bool) {
	if maxLines <= 0 {
		maxLines = 5
	}
	if maxRunes <= 0 {
		maxRunes = 180
	}
	lines := strings.Split(text, "\n")
	truncated := false
	if len(lines) > maxLines {
		lines = lines[:maxLines]
		truncated = true
	}
	joined := strings.Join(lines, "\n")
	runes := []rune(joined)
	if len(runes) > maxRunes {
		joined = strings.TrimRight(string(runes[:maxRunes]), " \t\n")
		truncated = true
	}
	if truncated {
		return strings.TrimRight(joined, " \t\n") + "…", true
	}
	return text, false
}
