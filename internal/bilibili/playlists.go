package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// PlaylistCategory 表示推荐多 P 歌单的风格/场景分类。
type PlaylistCategory string

const (
	PlaylistCatFeatured     PlaylistCategory = "featured"     // 精选
	PlaylistCatChinese      PlaylistCategory = "chinese"      // 华语
	PlaylistCatWestern      PlaylistCategory = "western"      // 欧美
	PlaylistCatJapanese     PlaylistCategory = "japanese"     // 日语/ACG
	PlaylistCatInstrumental PlaylistCategory = "instrumental" // 纯音乐
	PlaylistCatCantonese    PlaylistCategory = "cantonese"    // 粤语
	PlaylistCatStudy        PlaylistCategory = "study"        // 学习
)

// PlaylistCategoryMeta 描述单个歌单分类的展示标签与内部检索配置。
type PlaylistCategoryMeta struct {
	ID    PlaylistCategory
	Label string
}

// PlaylistCategories 返回推荐歌单的全部有序分类列表。
func PlaylistCategories() []PlaylistCategoryMeta {
	return []PlaylistCategoryMeta{
		{ID: PlaylistCatFeatured, Label: "精选"},
		{ID: PlaylistCatChinese, Label: "华语"},
		{ID: PlaylistCatWestern, Label: "欧美"},
		{ID: PlaylistCatJapanese, Label: "日语/ACG"},
		{ID: PlaylistCatInstrumental, Label: "纯音乐"},
		{ID: PlaylistCatCantonese, Label: "粤语"},
		{ID: PlaylistCatStudy, Label: "学习"},
	}
}

// PlaylistItem 表示一个经过分 P 校验的 B 站多 P 歌单视频。
type PlaylistItem struct {
	BVID      string `json:"bvid"`
	AID       int64  `json:"aid,omitempty"`
	Title     string `json:"title"`
	Artist    string `json:"artist"`
	ArtistMID int64  `json:"artist_mid,omitempty"`
	CoverURL  string `json:"cover_url"`
	Duration  int    `json:"duration"`   // 总时长（秒）
	PageCount int    `json:"page_count"` // 真实分 P 数量（>= 5）
	Favorites int    `json:"favorites"`  // 收藏量
	PlayCount int    `json:"play_count"` // 播放量
	Category  string `json:"category,omitempty"`
}

const (
	minMultiPlaylistPages       = 5
	minSearchPlaylistPages      = 3
	maxPlaylistCheckCount       = 18
	maxSearchPlaylistCheckCount = 24 // 歌单搜索单页全量校验全部 24 条候选，避免漏掉同页尾部歌单
	playlistCheckWorkers        = 4
	searchPlaylistCheckWorkers  = 6
	minPlaylistRichResults      = 6
	minSearchPlaylistRichCount  = 10
	minStrictRelevantCount      = 4
	playlistSearchRegionTID     = "3" // 音乐主分区（视频搜索接口使用旧主分区 tid=3）
)

type playlistQuerySpec struct {
	keyword  string
	order    string // stow / totalrank / click
	tids     string // 空字符串沿用 playlistSearchRegionTID，"all" 表示不限分区
	duration string // 空字符串沿用 "4"（60 分钟以上），"0" 表示不限时长
}

type playlistCategoryConfig struct {
	label        string
	queries      []playlistQuerySpec
	matchKeywords []string
}

var playlistCategoryConfigs = map[PlaylistCategory]playlistCategoryConfig{
	PlaylistCatFeatured: {
		label: "精选",
		queries: []playlistQuerySpec{
			{keyword: "分P 歌单 合集", order: "stow"},
			{keyword: "歌单 分P 精选", order: "totalrank"},
		},
	},
	PlaylistCatChinese: {
		label: "华语",
		queries: []playlistQuerySpec{
			{keyword: "华语 歌单 分P", order: "totalrank"},
			{keyword: "华语 经典 歌单 分P", order: "stow"},
		},
		matchKeywords: []string{
			"华语", "国语", "中文", "华语乐坛", "民谣", "老歌", "情歌", "金曲",
			"80后", "90后", "00后", "周杰伦", "林俊杰", "陈奕迅", "王菲", "李荣浩", "赵雷", "邓紫棋",
		},
	},
	PlaylistCatWestern: {
		label: "欧美",
		queries: []playlistQuerySpec{
			{keyword: "欧美 歌单 分P", order: "totalrank"},
			{keyword: "英文 歌单 分P", order: "stow"},
		},
		matchKeywords: []string{
			"欧美", "英文", "英语", "english", "pop", "rock", "r&b", "hiphop", "dj", "欧美流行", "billboard",
		},
	},
	PlaylistCatJapanese: {
		label: "日语/ACG",
		queries: []playlistQuerySpec{
			{keyword: "日语 歌单 分P", order: "totalrank"},
			{keyword: "动漫 二次元 歌单 分P", order: "stow"},
		},
		matchKeywords: []string{
			"日语", "日文", "日系", "日本", "二次元", "acg", "动漫", "番剧", "j-pop", "jpop",
			"vocaloid", "术力口", "city pop", "初音", "动漫神曲",
		},
	},
	PlaylistCatInstrumental: {
		label: "纯音乐",
		queries: []playlistQuerySpec{
			{keyword: "纯音乐 歌单 分P", order: "totalrank"},
			{keyword: "轻音乐 钢琴 歌单 分P", order: "stow"},
		},
		matchKeywords: []string{
			"纯音乐", "纯音", "轻音乐", "钢琴", "器乐", "bgm", "伴奏", "原声", "ost",
			"爵士", "jazz", "lo-fi", "lofi", "氛围", "助眠", "治愈音乐", "无歌词",
		},
	},
	PlaylistCatCantonese: {
		label: "粤语",
		queries: []playlistQuerySpec{
			{keyword: "粤语 歌单 分P", order: "totalrank"},
			{keyword: "港乐 粤语 歌单 分P", order: "stow"},
		},
		matchKeywords: []string{
			"粤语", "港乐", "香港", "广东", "beyond", "张国荣", "陈奕迅", "黄家驹", "谭咏麟", "张学友", "阿梨粤",
		},
	},
	PlaylistCatStudy: {
		label: "学习",
		queries: []playlistQuerySpec{
			{keyword: "写作业 歌单 分P", order: "totalrank"},
			{keyword: "学习 纯音乐 分P", order: "totalrank"},
			{keyword: "学习 歌单 分P", order: "totalrank"},
		},
		matchKeywords: []string{
			"学习", "自习", "作业", "看书", "专注", "考研", "刷题", "备考", "复习",
			"阅读", "工作", "办公", "提神", "防困", "轻音乐", "纯音乐", "卷王", "伴读", "写字",
		},
	},
}

// rejectedPlaylistTitleFragments 过滤 B 站常见的单曲循环 1 小时、整轨不分 P 等假歌单标题。
var rejectedPlaylistTitleFragments = []string{
	"循环歌单",
	"单曲循环",
	"不分p",
	"无分p",
	"一小时循环",
	"1小时循环",
	"循环播放",
}

func isRejectedPlaylistTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	if lower == "" {
		return true
	}
	for _, frag := range rejectedPlaylistTitleFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

func matchesPlaylistCategory(cat PlaylistCategory, title string) bool {
	cfg, ok := playlistCategoryConfigs[cat]
	if !ok || len(cfg.matchKeywords) == 0 {
		return true
	}
	lower := strings.ToLower(title)
	for _, kw := range cfg.matchKeywords {
		if strings.Contains(lower, strings.ToLower(kw)) {
			return true
		}
	}
	return false
}

// rejectedSearchPlaylistTitleFragments 过滤用户主动搜歌单时的单曲循环/假分 P 标题；
// 故意保留“值得单曲循环的歌单”这类真实多 P 歌单，单 P 循环视频已由 PageCount >= 3 精准过滤。
var rejectedSearchPlaylistTitleFragments = []string{
	"循环歌单",
	"不分p",
	"无分p",
	"一小时循环",
	"1小时循环",
	"循环播放",
}

func isRejectedSearchPlaylistTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	if lower == "" {
		return true
	}
	for _, frag := range rejectedSearchPlaylistTitleFragments {
		if strings.Contains(lower, frag) {
			return true
		}
	}
	return false
}

// genericPlaylistIntentWords 用于剥离用户已输入的通用歌单意图词，避免拼接“歌单 歌单”并提取真实主体词。
var genericPlaylistIntentWords = []string{
	"多p歌单", "分p歌单", "歌单", "合集", "分p", "分集", "全集", "精选集", "精选", "连播", "串烧", "playlist",
}

// extractPlaylistSearchCore 将用户输入的搜索词整理为干净的核心检索主体与相关性校验词。
// 例如“王力宏 歌单” -> core="王力宏", tokens=["王力宏"]；
// “王力宏的歌单” -> core="王力宏", tokens=["王力宏"]；
// 若用户仅输入“歌单”等通用词，则原样保留且不做强制主体匹配。
func extractPlaylistSearchCore(keyword string) (string, []string) {
	raw := strings.TrimSpace(keyword)
	if raw == "" {
		return "", nil
	}
	// 先按空白拆词并移除纯意图词；若单段中粘连了“的歌单/歌单/合集”后缀也一并剥离。
	fields := strings.Fields(raw)
	tokens := make([]string, 0, len(fields))
	for _, f := range fields {
		cleaned := stripPlaylistIntentSuffix(f)
		if cleaned == "" {
			continue
		}
		if isGenericPlaylistIntentWord(cleaned) {
			continue
		}
		tokens = append(tokens, cleaned)
	}
	if len(tokens) == 0 {
		return raw, nil
	}
	return strings.Join(tokens, " "), tokens
}

func isGenericPlaylistIntentWord(word string) bool {
	lower := strings.ToLower(strings.TrimSpace(word))
	if lower == "" {
		return true
	}
	for _, g := range genericPlaylistIntentWords {
		if lower == g {
			return true
		}
	}
	return false
}

func stripPlaylistIntentSuffix(word string) string {
	s := strings.TrimSpace(word)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	suffixes := []string{"的歌单", "的合集", "歌单", "合集", "分p", "分集", "全集", "精选集", "playlist"}
	for _, suf := range suffixes {
		if len(lower) > len(suf) && strings.HasSuffix(lower, suf) {
			trimmed := strings.TrimRight(s[:len(s)-len(suf)], "的 ·-_")
			if trimmed != "" {
				return trimmed
			}
		}
	}
	return s
}

func searchPlaylistMatchScore(tokens []string, title, author string) int {
	if len(tokens) == 0 {
		return 2
	}
	haystack := strings.ToLower(title + " " + author)
	matched := 0
	for _, tok := range tokens {
		if strings.Contains(haystack, strings.ToLower(tok)) {
			matched++
		}
	}
	if matched == len(tokens) {
		return 2 // 全部核心词命中
	}
	if matched > 0 {
		return 1 // 部分核心词命中
	}
	return 0
}

func isAccompanimentTitle(title string) bool {
	lower := strings.ToLower(title)
	return strings.Contains(lower, "伴奏") || strings.Contains(lower, "ktv")
}

type playlistSearchCandidate struct {
	BVID          string
	AID           int64
	Title         string
	Artist        string
	ArtistMID     int64
	CoverURL      string
	Duration      int
	Favorites     int
	PlayCount     int
	Relevant      bool
	MatchScore    int
	Accompaniment bool
}

type playlistSearchResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		VVoucher string `json:"v_voucher"`
		NumPages int    `json:"numPages"`
		Result   []struct {
			BVID      string `json:"bvid"`
			AID       int64  `json:"aid"`
			Title     string `json:"title"`
			Author    string `json:"author"`
			MID       int64  `json:"mid"`
			Pic       string `json:"pic"`
			Duration  string `json:"duration"`
			Length    string `json:"length"`
			Favorites int    `json:"favorites"`
			Play      int    `json:"play"`
		} `json:"result"`
	} `json:"data"`
}

func parsePlaylistSearchCandidates(resp *playlistSearchResp, cat PlaylistCategory) []playlistSearchCandidate {
	if resp == nil || len(resp.Data.Result) == 0 {
		return nil
	}
	out := make([]playlistSearchCandidate, 0, len(resp.Data.Result))
	seen := make(map[string]struct{}, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		bvid := strings.TrimSpace(r.BVID)
		if bvid == "" {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		title := CleanSearchTitle(r.Title)
		if isRejectedPlaylistTitle(title) {
			continue
		}
		seen[bvid] = struct{}{}
		durStr := r.Duration
		if durStr == "" {
			durStr = r.Length
		}
		out = append(out, playlistSearchCandidate{
			BVID:      bvid,
			AID:       r.AID,
			Title:     title,
			Artist:    strings.TrimSpace(r.Author),
			ArtistMID: r.MID,
			CoverURL:  normalizeImageURL(r.Pic),
			Duration:  parseColonDuration(durStr),
			Favorites: r.Favorites,
			PlayCount: r.Play,
			Relevant:  matchesPlaylistCategory(cat, title),
		})
	}
	// 主题命中的候选排在前面校验分 P，避免浪费请求在跨分类爆款上。
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Relevant != out[j].Relevant {
			return out[i].Relevant
		}
		return out[i].Favorites > out[j].Favorites
	})
	return out
}

func (c *Client) searchPlaylistCandidates(ctx context.Context, cat PlaylistCategory, spec playlistQuerySpec, page int) ([]playlistSearchCandidate, error) {
	resp, err := c.rawSearchPlaylistResp(ctx, spec, page)
	if err != nil {
		return nil, err
	}
	return parsePlaylistSearchCandidates(resp, cat), nil
}

func (c *Client) rawSearchPlaylistResp(ctx context.Context, spec playlistQuerySpec, page int) (*playlistSearchResp, error) {
	doSearch := func(endpoint string) (*playlistSearchResp, error) {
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
			return nil, fmt.Errorf("bilibili: playlist search http %d", httpResp.StatusCode)
		}
		var out playlistSearchResp
		if err := json.Unmarshal(body, &out); err != nil {
			return nil, err
		}
		return &out, nil
	}

	tids := spec.tids
	if tids == "" {
		tids = playlistSearchRegionTID
	}
	dur := spec.duration
	if dur == "" {
		dur = "4"
	}
	params := map[string]string{
		"search_type": "video",
		"keyword":     spec.keyword,
		"page":        strconv.Itoa(page),
		"page_size":   "24",
	}
	if tids != "all" {
		params["tids"] = tids
	}
	if dur != "0" {
		params["duration"] = dur
	}
	if spec.order != "" && spec.order != "totalrank" {
		params["order"] = spec.order
	}

	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	resp, err := doSearch("https://api.bilibili.com/x/web-interface/search/type?" + q.Encode())
	if err != nil || resp.Code != 0 || resp.Data.VVoucher != "" || len(resp.Data.Result) == 0 {
		if wbiQ, signErr := c.signWBI(ctx, params, false); signErr == nil {
			if resp2, err2 := doSearch("https://api.bilibili.com/x/web-interface/wbi/search/type?" + wbiQ); err2 == nil && resp2.Code == 0 && len(resp2.Data.Result) > 0 {
				resp = resp2
				err = nil
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("bilibili: playlist search failed (code=%d %s)", resp.Code, resp.Message)
	}
	if resp.Data.VVoucher != "" && len(resp.Data.Result) == 0 {
		return nil, fmt.Errorf("%w: playlist search returned v_voucher", ErrRiskControl)
	}
	return resp, nil
}

func parseUserSearchPlaylistCandidates(resp *playlistSearchResp, matchTokens []string, wantAccompaniment bool) []playlistSearchCandidate {
	if resp == nil || len(resp.Data.Result) == 0 {
		return nil
	}
	out := make([]playlistSearchCandidate, 0, len(resp.Data.Result))
	seen := make(map[string]struct{}, len(resp.Data.Result))
	for _, r := range resp.Data.Result {
		bvid := strings.TrimSpace(r.BVID)
		if bvid == "" {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		title := CleanSearchTitle(r.Title)
		if isRejectedSearchPlaylistTitle(title) {
			continue
		}
		durStr := r.Duration
		if durStr == "" {
			durStr = r.Length
		}
		dur := parseColonDuration(durStr)
		// 跳过明显为单曲的短视频（< 6 分钟），避免浪费 pagelist 请求。
		if dur > 0 && dur < 6*60 {
			continue
		}
		author := strings.TrimSpace(r.Author)
		score := searchPlaylistMatchScore(matchTokens, title, author)
		// 用户明确搜某个歌手/主题时，标题与 UP 主完全不包含核心词的跨主题爆款直接丢弃。
		if len(matchTokens) > 0 && score == 0 {
			continue
		}
		seen[bvid] = struct{}{}
		acc := !wantAccompaniment && isAccompanimentTitle(title)
		out = append(out, playlistSearchCandidate{
			BVID:          bvid,
			AID:           r.AID,
			Title:         title,
			Artist:        author,
			ArtistMID:     r.MID,
			CoverURL:      normalizeImageURL(r.Pic),
			Duration:      dur,
			Favorites:     r.Favorites,
			PlayCount:     r.Play,
			Relevant:      score >= 2,
			MatchScore:    score,
			Accompaniment: acc,
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].MatchScore != out[j].MatchScore {
			return out[i].MatchScore > out[j].MatchScore
		}
		if out[i].Accompaniment != out[j].Accompaniment {
			return !out[i].Accompaniment
		}
		return out[i].Favorites > out[j].Favorites
	})
	return out
}

func filterAndRankSearchPlaylists(cands []playlistSearchCandidate, pageCounts map[string]int) []PlaylistItem {
	type scoredItem struct {
		item          PlaylistItem
		matchScore    int
		accompaniment bool
	}
	var fullMatch, partialMatch []scoredItem
	seen := make(map[string]struct{}, len(cands))
	for _, cand := range cands {
		if cand.BVID == "" {
			continue
		}
		if _, dup := seen[cand.BVID]; dup {
			continue
		}
		pc := pageCounts[cand.BVID]
		if pc < minSearchPlaylistPages {
			continue
		}
		seen[cand.BVID] = struct{}{}
		entry := scoredItem{
			item: PlaylistItem{
				BVID:      cand.BVID,
				AID:       cand.AID,
				Title:     cand.Title,
				Artist:    cand.Artist,
				ArtistMID: cand.ArtistMID,
				CoverURL:  cand.CoverURL,
				Duration:  cand.Duration,
				PageCount: pc,
				Favorites: cand.Favorites,
				PlayCount: cand.PlayCount,
			},
			matchScore:    cand.MatchScore,
			accompaniment: cand.Accompaniment,
		}
		if cand.MatchScore >= 2 {
			fullMatch = append(fullMatch, entry)
		} else {
			partialMatch = append(partialMatch, entry)
		}
	}

	rankFn := func(list []scoredItem) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].accompaniment != list[j].accompaniment {
				return !list[i].accompaniment
			}
			if list[i].item.Favorites != list[j].item.Favorites {
				return list[i].item.Favorites > list[j].item.Favorites
			}
			if list[i].item.PlayCount != list[j].item.PlayCount {
				return list[i].item.PlayCount > list[j].item.PlayCount
			}
			return list[i].item.PageCount > list[j].item.PageCount
		})
	}
	rankFn(fullMatch)
	rankFn(partialMatch)

	selected := fullMatch
	if len(fullMatch) < 3 && len(partialMatch) > 0 {
		selected = append(append([]scoredItem(nil), fullMatch...), partialMatch...)
	}
	out := make([]PlaylistItem, len(selected))
	for i, s := range selected {
		out[i] = s.item
	}
	return out
}

// SearchPlaylists 按用户关键词专门检索 B 站真实多 P 歌单视频（真实分 P 数 >= 3），
// 自动补全歌单检索词、剥离冗余后缀并过滤与关键词无关的跨主题爆款及假歌单。
func (c *Client) SearchPlaylists(ctx context.Context, keyword string, page int) ([]PlaylistItem, error) {
	items, _, err := c.SearchPlaylistsPage(ctx, keyword, page)
	return items, err
}

// SearchPlaylistsPage 按用户关键词分页检索 B 站真实多 P 歌单视频（单页全量校验全部 24 条候选），
// 并严格依据 B 站返回的 numPages 判断是否还有下一页。
func (c *Client) SearchPlaylistsPage(ctx context.Context, keyword string, page int) ([]PlaylistItem, bool, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, false, nil
	}
	if page < 1 {
		page = 1
	}
	if c.Session().Buvid3 == "" {
		_ = c.EnsureGuestIdentity(ctx)
	}

	coreQuery, matchTokens := extractPlaylistSearchCore(keyword)
	wantAcc := isAccompanimentTitle(keyword)

	specs := []playlistQuerySpec{
		// 1) 不限时长，兼顾 30~60 分钟整张专辑合集与数小时百首歌单
		{keyword: coreQuery + " 歌单 合集", tids: playlistSearchRegionTID, duration: "0", order: "totalrank"},
		// 2) 长视频分 P 歌单补充（主词结果偏少或翻页时补足更多多 P 歌单）
		{keyword: coreQuery + " 歌单 分P", tids: playlistSearchRegionTID, duration: "4", order: "totalrank"},
		// 3) 跨分区兜底（覆盖动画/游戏 OST 等非音乐主分区的多 P 歌单）
		{keyword: coreQuery + " 歌曲 合集", tids: "all", duration: "0", order: "totalrank"},
	}

	seenBV := make(map[string]struct{}, 48)
	var allCands []playlistSearchCandidate
	pageCounts := make(map[string]int, 48)
	var firstErr error
	hasMore := false

	checkBatch := func(batch []playlistSearchCandidate) {
		toCheck := make([]string, 0, len(batch))
		for _, cand := range batch {
			if _, ok := pageCounts[cand.BVID]; ok {
				continue
			}
			toCheck = append(toCheck, cand.BVID)
			if len(toCheck) >= maxSearchPlaylistCheckCount {
				break
			}
		}
		if len(toCheck) == 0 {
			return
		}
		jobs := make(chan string, len(toCheck))
		for _, bv := range toCheck {
			jobs <- bv
		}
		close(jobs)

		var mu sync.Mutex
		var wg sync.WaitGroup
		workers := searchPlaylistCheckWorkers
		if len(toCheck) < workers {
			workers = len(toCheck)
		}
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for bv := range jobs {
					if ctx.Err() != nil {
						return
					}
					n, err := c.PageCount(ctx, bv)
					if err != nil {
						continue
					}
					mu.Lock()
					pageCounts[bv] = n
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	for qi, spec := range specs {
		resp, err := c.rawSearchPlaylistResp(ctx, spec, page)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if resp.Data.NumPages > 0 && page < resp.Data.NumPages {
			hasMore = true
		}
		cands := parseUserSearchPlaylistCandidates(resp, matchTokens, wantAcc)
		var fresh []playlistSearchCandidate
		for _, cand := range cands {
			if _, dup := seenBV[cand.BVID]; dup {
				continue
			}
			seenBV[cand.BVID] = struct{}{}
			fresh = append(fresh, cand)
		}
		if len(fresh) > 0 {
			allCands = append(allCands, fresh...)
			checkBatch(fresh)
		}

		cur := filterAndRankSearchPlaylists(allCands, pageCounts)
		if len(cur) >= minSearchPlaylistRichCount {
			return cur, hasMore, nil
		}
		if qi >= 1 && len(cur) >= 4 {
			return cur, hasMore, nil
		}
	}

	items := filterAndRankSearchPlaylists(allCands, pageCounts)
	if len(items) > 0 {
		return items, hasMore, nil
	}
	if firstErr != nil {
		return nil, false, firstErr
	}
	return nil, hasMore, nil
}

// filterAndRankPlaylists 将带分 P 校验结果的候选整理为最终多 P 歌单列表：
// 仅保留 pageCount >= minMultiPlaylistPages 的真实多 P 歌单；
// 当主题精确命中条目达到阈值时过滤跨分类噪点，并按收藏与播放口碑排序。
func filterAndRankPlaylists(cands []playlistSearchCandidate, pageCounts map[string]int, catLabel string) []PlaylistItem {
	var relevant, fallback []PlaylistItem
	seen := make(map[string]struct{}, len(cands))
	for _, cand := range cands {
		if cand.BVID == "" {
			continue
		}
		if _, dup := seen[cand.BVID]; dup {
			continue
		}
		pc := pageCounts[cand.BVID]
		if pc < minMultiPlaylistPages {
			continue
		}
		seen[cand.BVID] = struct{}{}
		item := PlaylistItem{
			BVID:      cand.BVID,
			AID:       cand.AID,
			Title:     cand.Title,
			Artist:    cand.Artist,
			ArtistMID: cand.ArtistMID,
			CoverURL:  cand.CoverURL,
			Duration:  cand.Duration,
			PageCount: pc,
			Favorites: cand.Favorites,
			PlayCount: cand.PlayCount,
			Category:  catLabel,
		}
		if cand.Relevant {
			relevant = append(relevant, item)
		} else {
			fallback = append(fallback, item)
		}
	}

	rankFn := func(list []PlaylistItem) {
		sort.SliceStable(list, func(i, j int) bool {
			if list[i].Favorites != list[j].Favorites {
				return list[i].Favorites > list[j].Favorites
			}
			if list[i].PlayCount != list[j].PlayCount {
				return list[i].PlayCount > list[j].PlayCount
			}
			return list[i].PageCount > list[j].PageCount
		})
	}
	rankFn(relevant)
	rankFn(fallback)

	if len(relevant) >= minStrictRelevantCount {
		return relevant
	}
	return append(relevant, fallback...)
}

// MusicPlaylists 按风格/场景分类获取 B 站高口碑多 P 歌单视频（真实分 P 数 >= 5），
// 递增 page 可换一批；结果自动剔除单曲循环与不分 P 串烧。
func (c *Client) MusicPlaylists(ctx context.Context, category PlaylistCategory, page int) ([]PlaylistItem, error) {
	cfg, ok := playlistCategoryConfigs[category]
	if !ok {
		category = PlaylistCatFeatured
		cfg = playlistCategoryConfigs[category]
	}
	if page < 1 {
		page = 1
	}
	if c.Session().Buvid3 == "" {
		_ = c.EnsureGuestIdentity(ctx)
	}

	seenBV := make(map[string]struct{}, 32)
	var allCands []playlistSearchCandidate
	pageCounts := make(map[string]int, 32)
	var firstErr error

	checkBatch := func(batch []playlistSearchCandidate) {
		toCheck := make([]string, 0, len(batch))
		for _, cand := range batch {
			if _, ok := pageCounts[cand.BVID]; ok {
				continue
			}
			toCheck = append(toCheck, cand.BVID)
			if len(toCheck) >= maxPlaylistCheckCount {
				break
			}
		}
		if len(toCheck) == 0 {
			return
		}
		jobs := make(chan string, len(toCheck))
		for _, bv := range toCheck {
			jobs <- bv
		}
		close(jobs)

		var mu sync.Mutex
		var wg sync.WaitGroup
		workers := playlistCheckWorkers
		if len(toCheck) < workers {
			workers = len(toCheck)
		}
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for bv := range jobs {
					if ctx.Err() != nil {
						return
					}
					n, err := c.PageCount(ctx, bv)
					if err != nil {
						continue
					}
					mu.Lock()
					pageCounts[bv] = n
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}

	for qi, spec := range cfg.queries {
		cands, err := c.searchPlaylistCandidates(ctx, category, spec, page)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		var fresh []playlistSearchCandidate
		for _, cand := range cands {
			if _, dup := seenBV[cand.BVID]; dup {
				continue
			}
			seenBV[cand.BVID] = struct{}{}
			fresh = append(fresh, cand)
		}
		if len(fresh) == 0 {
			continue
		}
		allCands = append(allCands, fresh...)
		checkBatch(fresh)

		// 主检索词已拿到足够多的真实多 P 歌单，不必再发额外搜索请求
		cur := filterAndRankPlaylists(allCands, pageCounts, cfg.label)
		if len(cur) >= minPlaylistRichResults {
			return cur, nil
		}
		// 仅在第一页或主词结果稀少时继续尝试备选检索词
		if qi >= 1 && len(cur) >= minStrictRelevantCount {
			return cur, nil
		}
	}

	items := filterAndRankPlaylists(allCands, pageCounts, cfg.label)
	if len(items) > 0 {
		return items, nil
	}
	if firstErr != nil {
		return nil, firstErr
	}
	return nil, nil
}
