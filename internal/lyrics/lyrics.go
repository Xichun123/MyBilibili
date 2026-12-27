package lyrics

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/bilibili"
)

// Line 表示一条同步歌词（可选带外语中文翻译）。
type Line struct {
	Time  time.Duration
	Text  string
	Trans string
}

// Document 表示一次匹配到的完整歌词结果。
type Document struct {
	Source   string // "网易云音乐" / "LRCLIB" / "B站字幕"
	SongID   string // 命中网易云音乐时的歌曲 ID，便于评论模块直接复用
	Title    string
	Artist   string
	Synced   bool
	Lines    []Line
	Plain    string
	Offset   float64
	MatchedQ string
}

// Equal 比较两份歌词文档的全部字段与同步歌词行切片，供 MyGo 响应式列表与 Store 复用。
func (d Document) Equal(o Document) bool {
	return d.Source == o.Source &&
		d.SongID == o.SongID &&
		d.Title == o.Title &&
		d.Artist == o.Artist &&
		d.Synced == o.Synced &&
		d.Plain == o.Plain &&
		d.Offset == o.Offset &&
		d.MatchedQ == o.MatchedQ &&
		slices.Equal(d.Lines, o.Lines)
}

// Candidate 表示手动搜词返回的一条可选候选。
type Candidate struct {
	ID       string
	Source   string
	Title    string
	Artist   string
	Album    string
	Duration int // 秒
	Synced   string
	Plain    string
}

var (
	reLeadingNum  = regexp.MustCompile(`(?i)^\s*(?:p?\d{1,3}\s*[\.、\-\s_]+\s*|\(\d{1,3}\)\s*|（\d{1,3}）\s*)`)
	reBracketed   = regexp.MustCompile(`[【\[][^】\]]*[】\]]`)
	reBookTitle   = regexp.MustCompile(`《([^》]+)》`)
	reParenNoise  = regexp.MustCompile(`(?i)[\(（]\s*(official\s*mv|mv|live|完整版|纯享版?|高音质|无损|hi-?res|4k|8k|60帧|修复版?|翻唱|cover|中字|中日双语|官方|动态歌词|歌词版|现场版?|伴奏)[^)）]*[\)）]`)
	reTailNoise   = regexp.MustCompile(`(?i)\b(official\s*music\s*video|official\s*mv|music\s*video|4k\s*修复|2160p|1080p|60fps|hi-?res|flac|mv|pv|live)\b`)
	reLRCTime     = regexp.MustCompile(`\[(\d{1,2}):(\d{2})(?:[\.:](\d{1,3}))?\]`)
	reMultiSpaces = regexp.MustCompile(`\s+`)
)

// CleanTitle 从 B 站复杂视频标题中提取干净的歌名与歌手提示，避免序号与噪声词导致搜词失败。
func CleanTitle(rawTitle, uploader string, extraNoise []string) (song string, artistHint string) {
	s := strings.TrimSpace(rawTitle)
	if s == "" {
		return "", strings.TrimSpace(uploader)
	}

	// 优先采用面向展示的高置信结构解析（严格遵循《》/「」书名号与防倒置规则），
	// 避免把 "《斑马，斑马》- 宋冬野 2018专场" 错拆成 song="宋冬野" 导致搜出错误歌曲歌词。
	if parsed := ParseDisplayTitle(s, uploader, extraNoise); parsed.Confident && parsed.Title != "" {
		pureSong := stripVersionSuffixForSearch(parsed.Title, parsed.VersionTag)
		if pureSong != "" && parsed.Artist != "" {
			return pureSong, parsed.Artist
		}
		if pureSong != "" && !strings.Contains(pureSong, " - ") {
			return pureSong, strings.TrimSpace(uploader)
		}
	}

	// 优先保留书名号里的核心歌名线索（如：周杰伦《夜曲》官方MV），但也保留前面的歌手名。
	var bookSong string
	if m := reBookTitle.FindStringSubmatch(s); len(m) == 2 {
		bookSong = strings.TrimSpace(m[1])
	}

	s = reBracketed.ReplaceAllString(s, " ")
	s = reLeadingNum.ReplaceAllString(s, "")
	s = reParenNoise.ReplaceAllString(s, " ")
	s = reTailNoise.ReplaceAllString(s, " ")
	for _, w := range []string{"官方MV", "官方版", "完整版", "纯享版", "纯享", "修复版", "高清修复", "高音质", "无损音质", "动态歌词", "歌词版", "现场版", "中文字幕", "中日双语"} {
		s = strings.ReplaceAll(s, w, " ")
	}
	for _, custom := range extraNoise {
		if custom = strings.TrimSpace(custom); custom != "" {
			s = strings.ReplaceAll(s, custom, " ")
		}
	}
	s = strings.ReplaceAll(s, "《", " ")
	s = strings.ReplaceAll(s, "》", " ")
	s = strings.TrimSpace(reMultiSpaces.ReplaceAllString(s, " "))
	s = strings.TrimSpace(reLeadingNum.ReplaceAllString(s, ""))

	// 尝试拆分 "歌手 - 歌名" 或合集分 P 常见的 "歌名-歌手" 结构。
	for _, sep := range []string{" - ", " — ", " – ", " / ", "-", "—", "–"} {
		if parts := strings.SplitN(s, sep, 2); len(parts) == 2 {
			left := strings.TrimSpace(parts[0])
			right := strings.TrimSpace(parts[1])
			if left != "" && right != "" {
				// 截取右侧前段，丢弃 “新专辑《...》即将发行” 等尾部宣传语。
				rightFields := strings.Fields(right)
				if len(rightFields) > 0 && len(right) > 16 {
					right = rightFields[0]
				}
				return right, left
			}
		}
	}

	if bookSong != "" {
		// 书名号前的文字若简短，很可能是歌手名。
		before := strings.TrimSpace(strings.SplitN(rawTitle, "《", 2)[0])
		before = strings.TrimSpace(reBracketed.ReplaceAllString(before, " "))
		before = strings.TrimSpace(reLeadingNum.ReplaceAllString(before, ""))
		before = strings.Trim(before, "-—–·:： ")
		if before != "" && len([]rune(before)) <= 12 {
			return bookSong, before
		}
		return bookSong, strings.TrimSpace(uploader)
	}

	return s, strings.TrimSpace(uploader)
}

func stripVersionSuffixForSearch(title, versionTag string) string {
	t := strings.TrimSpace(title)
	if versionTag != "" {
		t = strings.TrimSpace(strings.TrimSuffix(t, "("+versionTag+")"))
	}
	return strings.TrimSpace(t)
}

// TitlesPlausiblyMatch 判断两个歌曲标题在规范化后是否存在有效字面交集，
// 用于防止网易云自动搜词错配无关歌曲（如《斑马，斑马》误匹配《董小姐》）。
func TitlesPlausiblyMatch(a, b string) bool {
	na := normalizeMatchToken(a)
	nb := normalizeMatchToken(b)
	if na == "" || nb == "" {
		return false
	}
	if na == nb {
		return true
	}
	ra := []rune(na)
	rb := []rune(nb)
	if len(ra) >= 2 && strings.Contains(nb, na) {
		return true
	}
	if len(rb) >= 2 && strings.Contains(na, nb) {
		return true
	}
	// 检查是否存在 >=2 字连续子串交集（覆盖 "斑马斑马" vs "斑马斑马Live" 或轻度副标题差异）
	if len(ra) >= 2 && len(rb) >= 2 {
		short, long := ra, nb
		if len(rb) < len(ra) {
			short, long = rb, na
		}
		for i := 0; i+2 <= len(short); i++ {
			if strings.Contains(long, string(short[i:i+2])) {
				return true
			}
		}
	}
	return false
}

// ParseLRC 解析标准 LRC 文本，并按时间戳就近合并中文翻译。
func ParseLRC(lrcText, transText string) []Line {
	lines := parseSingleLRC(lrcText)
	if len(lines) == 0 {
		return nil
	}
	trans := parseSingleLRC(transText)
	if len(trans) > 0 {
		for i := range lines {
			bestIdx := -1
			bestDiff := 350 * time.Millisecond
			for j := range trans {
				diff := lines[i].Time - trans[j].Time
				if diff < 0 {
					diff = -diff
				}
				if diff <= bestDiff {
					bestDiff = diff
					bestIdx = j
				}
			}
			if bestIdx >= 0 && trans[bestIdx].Text != "" && trans[bestIdx].Text != lines[i].Text {
				lines[i].Trans = trans[bestIdx].Text
			}
		}
	}
	return lines
}

func parseSingleLRC(raw string) []Line {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []Line
	for _, rawLine := range strings.Split(raw, "\n") {
		rawLine = strings.TrimSpace(rawLine)
		if rawLine == "" {
			continue
		}
		matches := reLRCTime.FindAllStringSubmatch(rawLine, -1)
		if len(matches) == 0 {
			continue
		}
		text := strings.TrimSpace(reLRCTime.ReplaceAllString(rawLine, ""))
		if text == "" {
			continue
		}
		for _, m := range matches {
			minVal, _ := strconv.Atoi(m[1])
			secVal, _ := strconv.Atoi(m[2])
			msVal := 0
			if len(m) > 3 && m[3] != "" {
				frac := m[3]
				switch len(frac) {
				case 1:
					msVal, _ = strconv.Atoi(frac)
					msVal *= 100
				case 2:
					msVal, _ = strconv.Atoi(frac)
					msVal *= 10
				default:
					msVal, _ = strconv.Atoi(frac[:3])
				}
			}
			ts := time.Duration(minVal)*time.Minute + time.Duration(secVal)*time.Second + time.Duration(msVal)*time.Millisecond
			out = append(out, Line{Time: ts, Text: text})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Time < out[j].Time
	})
	return out
}

// ActiveIndex 根据当前播放时间与单曲偏移量（正值表示歌词提前，负值表示歌词延后）返回当前激活行索引。
func ActiveIndex(lines []Line, pos time.Duration, offsetSec float64) int {
	if len(lines) == 0 {
		return -1
	}
	adjusted := pos + time.Duration(offsetSec*float64(time.Second))
	idx := -1
	for i, ln := range lines {
		if ln.Time <= adjusted {
			idx = i
		} else {
			break
		}
	}
	return idx
}

// Fetcher 聚合网易云音乐、LRCLIB 与 B 站自带字幕三层歌词来源。
type Fetcher struct {
	httpClient *http.Client
	bili       *bilibili.Client
}

func NewFetcher(bili *bilibili.Client) *Fetcher {
	return &Fetcher{
		httpClient: &http.Client{
			Transport: netproxy.Transport(),
			Timeout:   10 * time.Second,
		},
		bili:       bili,
	}
}

// FetchForTrack 为一首 B 站曲目自动匹配最准确的同步歌词（网易云 -> LRCLIB -> B站自带字幕兜底）。
func (f *Fetcher) FetchForTrack(ctx context.Context, track bilibili.Track, extraNoise []string) (*Document, error) {
	song, artist := CleanTitle(track.DisplayTitle(), track.Artist, extraNoise)
	query := strings.TrimSpace(song)
	if artist != "" && !strings.Contains(strings.ToLower(query), strings.ToLower(artist)) {
		query = strings.TrimSpace(query + " " + artist)
	}
	if query == "" {
		query = track.DisplayTitle()
	}

	// 1. 网易云音乐（支持中文翻译与高准确度时长比对）。
	if doc, err := f.fetchFromNetEase(ctx, query, song, track.Duration); err == nil && doc != nil && len(doc.Lines) > 0 {
		doc.MatchedQ = query
		return doc, nil
	}
	if song != "" && song != query {
		if doc, err := f.fetchFromNetEase(ctx, song, song, track.Duration); err == nil && doc != nil && len(doc.Lines) > 0 {
			doc.MatchedQ = song
			return doc, nil
		}
	}

	// 2. LRCLIB（海外、华语版权原唱与日文/英文歌覆盖好）。
	if doc, err := f.fetchFromLRCLIB(ctx, query, track.Duration); err == nil && doc != nil && len(doc.Lines) > 0 {
		doc.MatchedQ = query
		return doc, nil
	}
	if song != "" && song != query {
		if doc, err := f.fetchFromLRCLIB(ctx, song, track.Duration); err == nil && doc != nil && len(doc.Lines) > 0 {
			doc.MatchedQ = song
			return doc, nil
		}
	}
	if artist != "" && artist != query && artist != strings.TrimSpace(track.Artist) {
		if doc, err := f.fetchFromLRCLIB(ctx, artist, track.Duration); err == nil && doc != nil && len(doc.Lines) > 0 {
			doc.MatchedQ = artist
			return doc, nil
		}
	}

	// 3. B 站自带 CC/AI 字幕兜底。
	if doc, err := f.FetchBilibiliSubtitle(ctx, track.BVID, track.CID); err == nil && doc != nil && len(doc.Lines) > 0 {
		doc.MatchedQ = track.DisplayTitle()
		return doc, nil
	}

	return &Document{
		Source:   "未找到同步歌词",
		Title:    song,
		Artist:   artist,
		MatchedQ: query,
	}, nil
}

// FetchBilibiliSubtitle 直接拉取 B 站视频自带 CC/AI 字幕（支持一键切回原字幕）。
func (f *Fetcher) FetchBilibiliSubtitle(ctx context.Context, bvid string, cid int64) (*Document, error) {
	if f.bili == nil || bvid == "" || cid <= 0 {
		return nil, fmt.Errorf("lyrics: missing bilibili track ids")
	}
	subs, err := f.bili.Subtitles(ctx, bvid, cid)
	if err != nil || len(subs) == 0 {
		return nil, fmt.Errorf("lyrics: no bilibili subtitles")
	}
	chosen := subs[0]
	for _, s := range subs {
		if strings.HasPrefix(s.Lang, "zh") {
			chosen = s
			break
		}
	}
	cues, err := f.bili.DownloadSubtitle(ctx, chosen.URL)
	if err != nil || len(cues) == 0 {
		return nil, fmt.Errorf("lyrics: empty bilibili subtitle")
	}
	lines := make([]Line, 0, len(cues))
	for _, cue := range cues {
		txt := strings.TrimSpace(cue.Content)
		if txt == "" {
			continue
		}
		lines = append(lines, Line{
			Time: time.Duration(cue.From * float64(time.Second)),
			Text: txt,
		})
	}
	return &Document{
		Source: "B站字幕 (" + chosen.LangDoc + ")",
		Synced: true,
		Lines:  lines,
	}, nil
}

// SearchCandidates 并发检索网易云音乐与 LRCLIB，供用户在歌词页手动搜索并切换候选歌词。
func (f *Fetcher) SearchCandidates(ctx context.Context, keyword string) ([]Candidate, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	var (
		wg  sync.WaitGroup
		ne  []Candidate
		lrc []Candidate
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if res, err := f.searchNetEase(ctx, keyword, 8); err == nil {
			ne = res
		}
	}()
	go func() {
		defer wg.Done()
		if res, err := f.searchLRCLIB(ctx, keyword); err == nil {
			lrc = res
		}
	}()
	wg.Wait()

	// 优先把带同步时间轴的 LRCLIB 原唱匹配与网易云候选交替呈现，避免纯翻唱霸屏
	var syncedLRC, plainLRC []Candidate
	for _, c := range lrc {
		if strings.TrimSpace(c.Synced) != "" {
			syncedLRC = append(syncedLRC, c)
		} else if strings.TrimSpace(c.Plain) != "" {
			plainLRC = append(plainLRC, c)
		}
	}

	out := make([]Candidate, 0, len(ne)+len(syncedLRC)+len(plainLRC))
	maxN := max(len(syncedLRC), len(ne))
	for i := 0; i < maxN; i++ {
		if i < len(syncedLRC) {
			out = append(out, syncedLRC[i])
		}
		if i < len(ne) {
			out = append(out, ne[i])
		}
	}
	out = append(out, plainLRC...)
	return out, nil
}

// LoadCandidate 加载用户手动选中的一条候选歌词。
func (f *Fetcher) LoadCandidate(ctx context.Context, cand Candidate) (*Document, error) {
	if cand.Source == "LRCLIB" {
		lines := ParseLRC(cand.Synced, "")
		return &Document{
			Source: "LRCLIB",
			Title:  cand.Title,
			Artist: cand.Artist,
			Synced: len(lines) > 0,
			Lines:  lines,
			Plain:  cand.Plain,
		}, nil
	}
	return f.fetchNetEaseLyricByID(ctx, cand.ID, cand.Title, cand.Artist)
}


// FetchNetEaseLyricByID 直接按指定网易云歌曲 ID 拉取同步歌词（用于持久化歌曲绑定直连）。
func (f *Fetcher) FetchNetEaseLyricByID(ctx context.Context, songID, title, artist string) (*Document, error) {
	songID = strings.TrimSpace(songID)
	if songID == "" {
		return nil, fmt.Errorf("lyrics: empty netease song id")
	}
	return f.fetchNetEaseLyricByID(ctx, songID, title, artist)
}

// SearchNetEase 仅检索网易云音乐歌曲候选（用于评论区的「换一首匹配」）。
func (f *Fetcher) SearchNetEase(ctx context.Context, keyword string, limit int) ([]Candidate, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}
	if limit <= 0 {
		limit = 10
	}
	return f.searchNetEase(ctx, keyword, limit)
}

// MatchNetEaseSong 为一首 B 站曲目做较高置信度的网易云原曲匹配，宁缺毋滥，避免把无关歌曲的热评贴到 B 站原创/杂谈视频下。
func (f *Fetcher) MatchNetEaseSong(ctx context.Context, track bilibili.Track, extraNoise []string) (*Candidate, error) {
	song, artist := CleanTitle(track.DisplayTitle(), track.Artist, extraNoise)
	query := strings.TrimSpace(song)
	if artist != "" && !strings.Contains(strings.ToLower(query), strings.ToLower(artist)) {
		query = strings.TrimSpace(query + " " + artist)
	}
	if query == "" {
		query = strings.TrimSpace(track.DisplayTitle())
	}
	if query == "" {
		return nil, fmt.Errorf("lyrics: empty track title")
	}

	cands, err := f.searchNetEase(ctx, query, 6)
	if (err != nil || len(cands) == 0) && song != "" && song != query {
		cands, err = f.searchNetEase(ctx, song, 6)
	}
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	best, ok := pickConfidentNetEaseCandidate(cands, song, artist, track.Duration)
	if !ok {
		return nil, fmt.Errorf("lyrics: no confident netease song match")
	}
	return &best, nil
}

func pickConfidentNetEaseCandidate(cands []Candidate, songHint, artistHint string, durationSec int) (Candidate, bool) {
	normSong := normalizeMatchToken(songHint)
	normArtist := normalizeMatchToken(artistHint)
	if normSong == "" {
		return Candidate{}, false
	}

	bestIdx := -1
	bestScore := math.MaxFloat64
	for i, c := range cands {
		normTitle := normalizeMatchToken(c.Title)
		if normTitle == "" {
			continue
		}
		titleMatch := normTitle == normSong ||
			(len([]rune(normSong)) >= 2 && strings.Contains(normTitle, normSong)) ||
			(len([]rune(normTitle)) >= 2 && strings.Contains(normSong, normTitle))
		if !titleMatch {
			continue
		}

		score := 0.0
		if normTitle == normSong {
			score -= 10
		}
		if normArtist != "" && strings.Contains(normalizeMatchToken(c.Artist), normArtist) {
			score -= 8
		}
		if durationSec > 0 && c.Duration > 0 {
			diff := math.Abs(float64(c.Duration - durationSec))
			// 若时长差距超过 45 秒且歌手也不匹配，宁可判不匹配，避免合集/长视频错配单曲。
			if diff > 45 && (normArtist == "" || !strings.Contains(normalizeMatchToken(c.Artist), normArtist)) {
				continue
			}
			score += diff * 0.5
		}
		if score < bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return Candidate{}, false
	}
	return cands[bestIdx], true
}

func normalizeMatchToken(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r >= 0x4e00 && r <= 0x9fff || r >= 0x3040 && r <= 0x30ff || r >= 0xac00 && r <= 0xd7af {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (f *Fetcher) fetchFromNetEase(ctx context.Context, query, songHint string, durationSec int) (*Document, error) {
	cands, err := f.searchNetEase(ctx, query, 6)
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	best, ok := pickBestNetEaseLyricCandidate(cands, songHint, durationSec)
	if !ok {
		return nil, fmt.Errorf("lyrics: no matching netease lyric candidate")
	}
	return f.fetchNetEaseLyricByID(ctx, best.ID, best.Title, best.Artist)
}

func pickBestNetEaseLyricCandidate(cands []Candidate, songHint string, durationSec int) (Candidate, bool) {
	if len(cands) == 0 {
		return Candidate{}, false
	}
	normHint := normalizeMatchToken(songHint)
	best := cands[0]
	bestScore := math.MaxFloat64
	bestMatched := false

	for _, c := range cands {
		normTitle := normalizeMatchToken(c.Title)
		titleMatched := normHint == "" || TitlesPlausiblyMatch(songHint, c.Title)
		score := 0.0
		if durationSec > 0 && c.Duration > 0 {
			diff := math.Abs(float64(c.Duration - durationSec))
			if diff > 15 {
				score += 100 + diff
			} else {
				score += diff
			}
		}
		if normHint != "" {
			switch {
			case normTitle == normHint:
				score -= 60
			case titleMatched:
				score -= 30
			default:
				score += 300
			}
		}
		if score < bestScore {
			bestScore = score
			best = c
			bestMatched = titleMatched
		}
	}
	// 当已有明确歌名线索但最佳候选与歌名零交集时（如搜出同歌手的另一首歌），坚决拒绝错配。
	if len([]rune(normHint)) >= 2 && !bestMatched {
		return Candidate{}, false
	}
	// 如果时长偏差过大且名称也不接近，避免强行塞入错歌歌词。
	if durationSec > 0 && best.Duration > 0 && math.Abs(float64(best.Duration-durationSec)) > 30 && !bestMatched {
		return Candidate{}, false
	}
	return best, true
}

func (f *Fetcher) searchNetEase(ctx context.Context, keyword string, limit int) ([]Candidate, error) {
	form := url.Values{}
	form.Set("s", keyword)
	form.Set("type", "1")
	form.Set("limit", strconv.Itoa(limit))
	form.Set("offset", "0")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://music.163.com/api/cloudsearch/pc", strings.NewReader(form.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Code   int `json:"code"`
		Result struct {
			Songs []struct {
				ID   int64  `json:"id"`
				Name string `json:"name"`
				DT   int    `json:"dt"` // 毫秒
				Ar   []struct {
					Name string `json:"name"`
				} `json:"ar"`
				Al struct {
					Name string `json:"name"`
				} `json:"al"`
			} `json:"songs"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(payload.Result.Songs))
	for _, s := range payload.Result.Songs {
		var artists []string
		for _, a := range s.Ar {
			if a.Name != "" {
				artists = append(artists, a.Name)
			}
		}
		out = append(out, Candidate{
			ID:       strconv.FormatInt(s.ID, 10),
			Source:   "网易云音乐",
			Title:    s.Name,
			Artist:   strings.Join(artists, " / "),
			Album:    s.Al.Name,
			Duration: s.DT / 1000,
		})
	}
	return out, nil
}

func (f *Fetcher) fetchNetEaseLyricByID(ctx context.Context, songID, title, artist string) (*Document, error) {
	endpoint := fmt.Sprintf("https://music.163.com/api/song/lyric?id=%s&lv=1&tv=1", url.QueryEscape(songID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
	req.Header.Set("Referer", "https://music.163.com/")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var payload struct {
		Lrc struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		Tlyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, err
	}
	lines := ParseLRC(payload.Lrc.Lyric, payload.Tlyric.Lyric)
	return &Document{
		Source: "网易云音乐",
		SongID: songID,
		Title:  title,
		Artist: artist,
		Synced: len(lines) > 0,
		Lines:  lines,
		Plain:  payload.Lrc.Lyric,
	}, nil
}

func (f *Fetcher) fetchFromLRCLIB(ctx context.Context, query string, durationSec int) (*Document, error) {
	cands, err := f.searchLRCLIB(ctx, query)
	if err != nil || len(cands) == 0 {
		return nil, err
	}
	var best *Candidate
	bestDiff := 999999.0
	for i := range cands {
		c := &cands[i]
		if strings.TrimSpace(c.Synced) == "" {
			continue
		}
		diff := 0.0
		if durationSec > 0 && c.Duration > 0 {
			diff = math.Abs(float64(c.Duration - durationSec))
		}
		if diff < bestDiff {
			bestDiff = diff
			best = c
		}
	}
	if best == nil || (durationSec > 0 && bestDiff > 25) {
		return nil, fmt.Errorf("lyrics: no synced lrclib match")
	}
	lines := ParseLRC(best.Synced, "")
	return &Document{
		Source: "LRCLIB",
		Title:  best.Title,
		Artist: best.Artist,
		Synced: len(lines) > 0,
		Lines:  lines,
		Plain:  best.Plain,
	}, nil
}

func (f *Fetcher) searchLRCLIB(ctx context.Context, query string) ([]Candidate, error) {
	endpoint := "https://lrclib.net/api/search?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MyBilibili Desktop Client")
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("lrclib http %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	var items []struct {
		ID           int     `json:"id"`
		TrackName    string  `json:"trackName"`
		ArtistName   string  `json:"artistName"`
		AlbumName    string  `json:"albumName"`
		Duration     float64 `json:"duration"`
		SyncedLyrics string  `json:"syncedLyrics"`
		PlainLyrics  string  `json:"plainLyrics"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}
	out := make([]Candidate, 0, len(items))
	for _, it := range items {
		out = append(out, Candidate{
			ID:       strconv.Itoa(it.ID),
			Source:   "LRCLIB",
			Title:    it.TrackName,
			Artist:   it.ArtistName,
			Album:    it.AlbumName,
			Duration: int(it.Duration),
			Synced:   it.SyncedLyrics,
			Plain:    it.PlainLyrics,
		})
	}
	return out, nil
}
