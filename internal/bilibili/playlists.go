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
	minMultiPlaylistPages   = 5
	maxPlaylistCheckCount   = 18
	playlistCheckWorkers    = 4
	minPlaylistRichResults  = 6
	minStrictRelevantCount  = 4
	playlistSearchRegionTID = "3" // 音乐主分区（视频搜索接口使用旧主分区 tid=3）
)

type playlistQuerySpec struct {
	keyword string
	order   string // stow / totalrank / click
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

type playlistSearchCandidate struct {
	BVID      string
	AID       int64
	Title     string
	Artist    string
	ArtistMID int64
	CoverURL  string
	Duration  int
	Favorites int
	PlayCount int
	Relevant  bool
}

type playlistSearchResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		VVoucher string `json:"v_voucher"`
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

	params := map[string]string{
		"search_type": "video",
		"keyword":     spec.keyword,
		"tids":        playlistSearchRegionTID,
		"duration":    "4",
		"page":        strconv.Itoa(page),
		"page_size":   "24",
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
	return parsePlaylistSearchCandidates(resp, cat), nil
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
