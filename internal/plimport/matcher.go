package plimport

import (
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/lyrics"
)

// BiliSearcher 抽象 B 站候选视频搜索能力，便于测试注入假搜索器。
type BiliSearcher interface {
	SearchMatchCandidates(ctx context.Context, keyword string, page int) ([]bilibili.SearchMatchVideo, bool, error)
}

// MatcherOptions 配置批量匹配速率与退避参数。
type MatcherOptions struct {
	MinDelay     time.Duration
	Jitter       time.Duration
	RetryBackoff time.Duration
	MaxCache     int
}

// Matcher 负责将外部歌单曲目精准匹配到 B 站视频，并内建防风控限速与版本一致性打分。
type Matcher struct {
	searcher     BiliSearcher
	minDelay     time.Duration
	jitter       time.Duration
	retryBackoff time.Duration
	maxCache     int
}

// NewMatcher 创建默认防风控限速配置的 B 站曲目匹配器。
func NewMatcher(searcher BiliSearcher, opts *MatcherOptions) *Matcher {
	m := &Matcher{
		searcher:     searcher,
		minDelay:     950 * time.Millisecond,
		jitter:       350 * time.Millisecond,
		retryBackoff: 3 * time.Second,
		maxCache:     8,
	}
	if opts != nil {
		if opts.MinDelay >= 0 {
			m.minDelay = opts.MinDelay
		}
		if opts.Jitter >= 0 {
			m.jitter = opts.Jitter
		}
		if opts.RetryBackoff >= 0 {
			m.retryBackoff = opts.RetryBackoff
		}
		if opts.MaxCache > 0 {
			m.maxCache = opts.MaxCache
		}
	}
	return m
}

// WaitPace 在两次 B 站搜索之间插入带随机抖动的温和间隔，降低触发 -412/-799 的概率。
func (m *Matcher) WaitPace(ctx context.Context) error {
	d := m.minDelay
	if m.jitter > 0 {
		d += time.Duration(rand.Int64N(int64(m.jitter)))
	}
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// MatchOne 为单首源曲目检索并打分排序 B 站候选视频，返回最优匹配与缓存的 Top N 候选项。
// 遇到 B 站风控错误时会自动退避重试一次；若仍命中风控则返回 ErrRiskControl 供外层自动暂停批次。
func (m *Matcher) MatchOne(ctx context.Context, src SourceTrack) (MatchResult, error) {
	res := MatchResult{
		Source:      src,
		Status:      MatchUnmatched,
		SelectedIdx: -1,
		DuplicateOf: -1,
	}
	if m.searcher == nil {
		res.Status = MatchError
		res.Err = "未配置 B 站搜索器"
		return res, fmt.Errorf("plimport: nil searcher")
	}

	primaryQ := BuildPrimaryQuery(src)
	if primaryQ == "" {
		res.Status = MatchUnmatched
		res.ConfidenceReason = "缺少有效歌名"
		return res, nil
	}

	rawVideos, err := m.searchWithBackoff(ctx, primaryQ)
	if err != nil {
		res.Status = MatchError
		res.Err = formatSearchErr(err)
		return res, err
	}

	merged := mergeUniqueVideos(nil, rawVideos)
	ranked := RankCandidates(src, merged)

	// 若主查询未达到高置信度，且存在更干净的降噪查询词，则补搜一次并合并重排
	needFallback := len(ranked) == 0 || ranked[0].Score < 52
	if needFallback {
		if fbQ := BuildFallbackQuery(src, primaryQ); fbQ != "" {
			if err := m.WaitPace(ctx); err != nil {
				res.Status = MatchPending
				return res, err
			}
			if fbVideos, fbErr := m.searchWithBackoff(ctx, fbQ); fbErr == nil && len(fbVideos) > 0 {
				merged = mergeUniqueVideos(merged, fbVideos)
				ranked = RankCandidates(src, merged)
			} else if errors.Is(fbErr, bilibili.ErrRiskControl) {
				// 已有主查询结果时不丢弃；无结果时向上传递风控信号触发暂停
				if len(ranked) == 0 {
					res.Status = MatchError
					res.Err = formatSearchErr(fbErr)
					return res, fbErr
				}
			}
		}
	}

	if len(ranked) > m.maxCache {
		ranked = ranked[:m.maxCache]
	}
	res.Candidates = ranked

	if len(ranked) == 0 {
		res.Status = MatchUnmatched
		res.ConfidenceReason = "B 站未搜到相关视频"
		return res, nil
	}

	top := ranked[0]
	if top.Score < 26 {
		res.Status = MatchUnmatched
		if top.Reason != "" {
			res.ConfidenceReason = top.Reason
		} else {
			res.ConfidenceReason = "候选相关性过低"
		}
		return res, nil
	}

	picked := top.Track
	res.Selected = &picked
	res.SelectedIdx = 0
	res.ConfidenceReason = top.Reason
	if top.Score >= 52 && top.Reason == "" {
		res.Status = MatchMatched
	} else {
		res.Status = MatchReview
		if res.ConfidenceReason == "" {
			res.ConfidenceReason = "建议试听核对版本"
		}
	}
	return res, nil
}

func (m *Matcher) searchWithBackoff(ctx context.Context, keyword string) ([]bilibili.SearchMatchVideo, error) {
	videos, _, err := m.searcher.SearchMatchCandidates(ctx, keyword, 1)
	if err == nil {
		return videos, nil
	}
	if !errors.Is(err, bilibili.ErrRiskControl) || m.retryBackoff <= 0 {
		return nil, err
	}
	t := time.NewTimer(m.retryBackoff)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
	}
	videos2, _, err2 := m.searcher.SearchMatchCandidates(ctx, keyword, 1)
	return videos2, err2
}

func formatSearchErr(err error) string {
	if errors.Is(err, bilibili.ErrRiskControl) {
		return "触发 B 站请求频率限制，请稍后继续"
	}
	return err.Error()
}

func mergeUniqueVideos(base, extra []bilibili.SearchMatchVideo) []bilibili.SearchMatchVideo {
	seen := make(map[string]struct{}, len(base)+len(extra))
	out := make([]bilibili.SearchMatchVideo, 0, len(base)+len(extra))
	for _, v := range base {
		if v.Track.BVID == "" {
			continue
		}
		if _, ok := seen[v.Track.BVID]; ok {
			continue
		}
		seen[v.Track.BVID] = struct{}{}
		out = append(out, v)
	}
	for _, v := range extra {
		if v.Track.BVID == "" {
			continue
		}
		if _, ok := seen[v.Track.BVID]; ok {
			continue
		}
		seen[v.Track.BVID] = struct{}{}
		out = append(out, v)
	}
	return out
}

var (
	reFeatClause   = regexp.MustCompile(`(?i)[\(\[（【]?\s*(?:feat\.?|ft\.?|with)\s+[^)\]）】]+[\)\]）】]?`)
	reSourceParens = regexp.MustCompile(`\s*[\(（\[【][^\)）\]】]{1,48}[\)）\]】]`)
	reArtistSplit  = regexp.MustCompile(`\s*(?:/|、|,|，|&|×|x|feat\.?|ft\.?)\s*`)
)

// BuildPrimaryQuery 构造主搜索词（歌名 + 主歌手），兼顾中英文与常见修饰括号。
func BuildPrimaryQuery(src SourceTrack) string {
	title := strings.TrimSpace(src.Title)
	if title == "" {
		return ""
	}
	artist := primaryArtist(src.Artist)
	if artist != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(artist)) {
		return strings.TrimSpace(title + " " + artist)
	}
	return title
}

// BuildFallbackQuery 构造剥离影视剧括号注记与 feat. 副标题后的兜底搜索词。
func BuildFallbackQuery(src SourceTrack, primaryQ string) string {
	base := strings.TrimSpace(reFeatClause.ReplaceAllString(src.Title, " "))
	base = strings.TrimSpace(reSourceParens.ReplaceAllString(base, " "))
	base = strings.Join(strings.Fields(base), " ")
	if base == "" {
		base = strings.TrimSpace(src.Title)
	}
	artist := primaryArtist(src.Artist)
	if artist != "" {
		q := strings.TrimSpace(base + " " + artist)
		if !strings.EqualFold(q, primaryQ) && q != "" {
			return q
		}
	}
	if base != "" && !strings.EqualFold(base, primaryQ) {
		return base
	}
	return ""
}

func primaryArtist(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parts := splitArtists(raw)
	if len(parts) == 0 {
		return raw
	}
	return parts[0]
}

func splitArtists(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	parts := reArtistSplit.Split(raw, -1)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

type versionRule struct {
	name     string
	label    string
	keywords []string
	penalty  float64
}

var versionRules = []versionRule{
	{
		name:     "ai_kichiku",
		label:    "疑似AI/鬼畜",
		keywords: []string{"ai翻唱", "ai演唱", "ai翻奏", "ai版", "ai孙燕姿", "鬼畜", "音mad", "人力vocaloid"},
		penalty:  42,
	},
	{
		name:     "inst",
		label:    "疑似伴奏",
		keywords: []string{"伴奏", "消音", "ktv", "instrumental", "纯伴奏", "无人声", "karaoke", "off vocal", "offvocal", "inst."},
		penalty:  38,
	},
	{
		name:     "tutorial",
		label:    "疑似教学/解说",
		keywords: []string{"教学", "教程", "吉他谱", "钢琴谱", "简谱", "和弦", "指弹谱", "reaction", "鉴赏", "解说", "乐评", "翻跳", "宅舞", "舞蹈版", "铃声"},
		penalty:  36,
	},
	{
		name:     "compilation",
		label:    "疑似合集/循环",
		keywords: []string{"循环", "1小时", "一小时", "30分钟", "串烧", "合集", "盘点", "歌单", "精选集", "连播"},
		penalty:  34,
	},
	{
		name:     "cover",
		label:    "疑似翻唱",
		keywords: []string{"翻唱", "cover", "男声版", "女声版", "翻唱版"},
		penalty:  24,
	},
	{
		name:     "instrument",
		label:    "疑似器乐演奏",
		keywords: []string{"钢琴版", "吉他版", "指弹", "古筝", "二胡", "笛子", "唢呐", "小提琴", "大提琴", "纯音乐", "演奏", "翻奏", "八音盒", "piano", "guitar"},
		penalty:  24,
	},
	{
		name:     "remix",
		label:    "疑似Remix/变速",
		keywords: []string{"remix", "dj版", "dj ", " dj", "慢放", "slowed", "sped up", "加速版", "降调", "升调", "0.8x", "1.2x", "nightcore", "电音版", "mashup"},
		penalty:  24,
	},
	{
		name:     "live",
		label:    "现场版",
		keywords: []string{"live", "现场", "演唱会", "音乐节", "巡演", "舞台"},
		penalty:  10,
	},
}

// RankCandidates 对 B 站搜索结果按歌名、歌手、时长、版本词一致性、分区与品质信号综合打分并降序排序。
func RankCandidates(src SourceTrack, videos []bilibili.SearchMatchVideo) []MatchCandidate {
	if len(videos) == 0 {
		return nil
	}
	srcTitleFull := normKey(src.Title)
	srcTitleCore := normKey(stripParensForMatch(src.Title))
	if srcTitleCore == "" {
		srcTitleCore = srcTitleFull
	}
	srcArtists := splitArtists(src.Artist)
	srcArtistsNorm := make([]string, 0, len(srcArtists))
	for _, a := range srcArtists {
		if na := normKey(a); na != "" {
			srcArtistsNorm = append(srcArtistsNorm, na)
		}
	}
	srcLower := strings.ToLower(src.Title + " " + src.Album + " " + src.Artist)

	out := make([]MatchCandidate, 0, len(videos))
	for _, v := range videos {
		score, reason := scoreSingleCandidate(src, srcTitleFull, srcTitleCore, srcArtistsNorm, srcLower, v)
		out = append(out, MatchCandidate{
			Track:     v.Track,
			Score:     score,
			Reason:    reason,
			TypeID:    v.TypeID,
			TypeName:  v.TypeName,
			PlayCount: v.PlayCount,
			Favorites: v.Favorites,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].PlayCount > out[j].PlayCount
	})
	return out
}

func scoreSingleCandidate(
	src SourceTrack,
	srcTitleFull, srcTitleCore string,
	srcArtistsNorm []string,
	srcLower string,
	v bilibili.SearchMatchVideo,
) (float64, string) {
	candTitleNorm := normKey(v.Track.Title)
	cleanSong, cleanArtist := lyrics.CleanTitle(v.Track.Title, v.Track.Artist, nil)
	candCleanNorm := normKey(cleanSong)
	candArtistNorm := normKey(v.Track.Artist)
	candCleanArtistNorm := normKey(cleanArtist)

	var (
		score   float64
		reasons []string
	)
	addReason := func(r string) {
		if r == "" {
			return
		}
		for _, ex := range reasons {
			if ex == r {
				return
			}
		}
		reasons = append(reasons, r)
	}

	// 1. 歌名相关性（0..45）
	titleScore := bestTitleScore(srcTitleFull, srcTitleCore, candTitleNorm, candCleanNorm)
	score += titleScore

	// 2. 歌手匹配（-12..+24）
	if len(srcArtistsNorm) > 0 {
		matchedPrimary := false
		matchedAny := false
		uploaderOfficial := false
		for i, a := range srcArtistsNorm {
			inTitle := strings.Contains(candTitleNorm, a) || (candCleanArtistNorm != "" && strings.Contains(candCleanArtistNorm, a))
			inUploader := strings.Contains(candArtistNorm, a)
			if inTitle || inUploader {
				matchedAny = true
				if i == 0 {
					matchedPrimary = true
				}
				if inUploader {
					uploaderOfficial = true
				}
			}
		}
		switch {
		case matchedPrimary:
			score += 22
			if uploaderOfficial {
				score += 2
			}
		case matchedAny:
			score += 15
		default:
			score -= 12
			addReason("未见歌手名")
		}
	}

	// 3. 时长接近度（有源时长时高权重；无源时长时过滤明显过短/超长合集）
	if src.DurationSec > 0 && v.Track.Duration > 0 {
		diff := v.Track.Duration - src.DurationSec
		if diff < 0 {
			diff = -diff
		}
		switch {
		case v.Track.Duration < 45 && src.DurationSec >= 90:
			score -= 38
			addReason("视频片段过短")
		case v.Track.Duration >= 900 && src.DurationSec < 600:
			score -= 44
			addReason("疑似合集/长视频")
		case diff <= 5:
			score += 22
		case diff <= 12:
			score += 18
		case diff <= 22:
			score += 11
		case diff <= 35:
			score += 3
			addReason(fmt.Sprintf("时长差 %ds", diff))
		case diff <= 60:
			score -= 10
			addReason(fmt.Sprintf("时长差 %ds", diff))
		default:
			score -= 26
			addReason(fmt.Sprintf("时长差 %ds", diff))
		}
	} else if v.Track.Duration > 0 {
		switch {
		case v.Track.Duration < 45:
			score -= 24
			addReason("视频片段过短")
		case v.Track.Duration >= 900:
			score -= 32
			addReason("疑似合集/长视频")
		case v.Track.Duration >= 100 && v.Track.Duration <= 420:
			score += 12
		default:
			score += 4
		}
	}

	// 4. 版本修饰词一致性（原曲无翻唱/伴奏/AI/教学/Remix 时强惩罚此类候选）
	candTextLower := strings.ToLower(v.Track.Title + " " + v.Tag + " " + v.TypeName)
	for _, rule := range versionRules {
		srcHas := hasAnyKeyword(srcLower, rule.keywords)
		candHas := hasAnyKeyword(candTextLower, rule.keywords)
		if candHas && !srcHas {
			score -= rule.penalty
			addReason(rule.label)
		} else if candHas && srcHas {
			score += 10
		}
	}

	// 5. B 站视频分区权重（优先 MV / 音乐综合 / 原创音乐，降权非原曲区）
	switch v.TypeID {
	case 193: // MV
		score += 8
	case 130: // 音乐综合
		score += 6
	case 28: // 原创音乐
		score += 5
	case 267: // 音乐电台
		score += 2
	case 31: // 翻唱
		if !hasAnyKeyword(srcLower, []string{"翻唱", "cover"}) {
			score -= 14
			if !hasReason(reasons, "疑似翻唱") {
				addReason("翻唱分区")
			}
		}
	case 29: // 音乐现场
		if !hasAnyKeyword(srcLower, []string{"live", "现场", "演唱会"}) {
			score -= 6
			if !hasReason(reasons, "现场版") {
				addReason("现场分区")
			}
		}
	case 26, 22, 119: // 音MAD / 鬼畜
		score -= 35
		addReason("鬼畜/音MAD分区")
	case 20, 154: // 舞蹈
		score -= 25
		addReason("舞蹈分区")
	case 201, 238: // 科普 / 运动
		score -= 24
	}

	// 6. 高品质原版线索加分
	if hasAnyKeyword(strings.ToLower(v.Track.Title), []string{
		"官方mv", "official mv", "official music video", "hi-res", "hires", "无损", "flac", "纯享", "完整版", "官方版", "原版", "高音质",
	}) {
		score += 6
	}

	// 7. 温和播放量平局打破项（封顶 +5，防止爆款二创压过精准匹配）
	if v.PlayCount > 0 {
		score += min(5.0, math.Log10(float64(v.PlayCount+1))*0.8)
	}

	// 若歌名几乎完全不相关，封顶分数防止仅靠歌手+时长误匹配
	if titleScore < 12 && score > 24 {
		score = 24
		addReason("歌名差异较大")
	}

	// 只保留最多 2 个最核心提示语，保持界面清爽
	reason := ""
	if len(reasons) > 0 {
		if len(reasons) > 2 {
			reasons = reasons[:2]
		}
		reason = strings.Join(reasons, " · ")
	}
	return math.Round(score*10) / 10, reason
}

func bestTitleScore(srcFull, srcCore, candTitle, candClean string) float64 {
	best := 0.0
	for _, s := range []string{srcFull, srcCore} {
		if s == "" {
			continue
		}
		for _, c := range []string{candClean, candTitle} {
			if c == "" {
				continue
			}
			sc := pairTitleScore(s, c)
			if sc > best {
				best = sc
			}
		}
	}
	return best
}

func pairTitleScore(src, cand string) float64 {
	if src == "" || cand == "" {
		return 0
	}
	if src == cand {
		return 45
	}
	srcRunes := []rune(src)
	candRunes := []rune(cand)
	if strings.Contains(cand, src) {
		extra := len(candRunes) - len(srcRunes)
		sc := 40.0 - min(8.0, float64(extra)*0.22)
		if sc < 32 {
			sc = 32
		}
		return sc
	}
	if strings.Contains(src, cand) && len(candRunes) >= 2 {
		ratio := float64(len(candRunes)) / float64(len(srcRunes))
		return 24.0 + 14.0*ratio
	}
	lcs := lcsLength(srcRunes, candRunes)
	if lcs == 0 {
		return 0
	}
	recall := float64(lcs) / float64(len(srcRunes))
	precision := float64(lcs) / float64(len(candRunes))
	f1 := 2 * recall * precision / (recall + precision)
	return (0.65*recall + 0.35*f1) * 36.0
}

func lcsLength(a, b []rune) int {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	// 防极端超长标题 O(N*M) 过大
	if len(a) > 64 {
		a = a[:64]
	}
	if len(b) > 96 {
		b = b[:96]
	}
	prev := make([]int, len(b)+1)
	curr := make([]int, len(b)+1)
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				curr[j] = prev[j-1] + 1
			} else if prev[j] >= curr[j-1] {
				curr[j] = prev[j]
			} else {
				curr[j] = curr[j-1]
			}
		}
		prev, curr = curr, prev
		for j := range curr {
			curr[j] = 0
		}
	}
	return prev[len(b)]
}

func stripParensForMatch(s string) string {
	s = reFeatClause.ReplaceAllString(s, " ")
	s = reSourceParens.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func normKey(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return ""
	}
	var sb strings.Builder
	sb.Grow(len(s))
	for _, r := range s {
		// 全角转半角
		if r >= 0xFF01 && r <= 0xFF5E {
			r = r - 0xFEE0
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Han, r) {
			sb.WriteRune(r)
		}
	}
	return sb.String()
}

func hasAnyKeyword(s string, keywords []string) bool {
	for _, kw := range keywords {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func hasReason(reasons []string, target string) bool {
	for _, r := range reasons {
		if r == target {
			return true
		}
	}
	return false
}

// MarkBatchDuplicates 扫描整批匹配结果，标记命中同一 B 站视频（同 BVID + 同 CID）的重复条目。
func MarkBatchDuplicates(results []MatchResult) {
	firstSeen := make(map[string]int, len(results))
	for i := range results {
		results[i].DuplicateOf = -1
		if results[i].Selected == nil || results[i].Selected.BVID == "" {
			continue
		}
		key := fmt.Sprintf("%s:%d", results[i].Selected.BVID, results[i].Selected.CID)
		if prevIdx, ok := firstSeen[key]; ok {
			results[i].DuplicateOf = prevIdx
		} else {
			firstSeen[key] = i
		}
	}
}

// FormatUnmatchedLines 将未匹配或匹配失败的曲目整理为「歌名 - 歌手」纯文本清单，方便用户复制留底或稍后重试。
func FormatUnmatchedLines(results []MatchResult) string {
	var lines []string
	for _, r := range results {
		if r.Status != MatchUnmatched && r.Status != MatchError {
			continue
		}
		if r.Source.Artist != "" {
			lines = append(lines, r.Source.Title+" - "+r.Source.Artist)
		} else if r.Source.Title != "" {
			lines = append(lines, r.Source.Title)
		}
	}
	return strings.Join(lines, "\n")
}
