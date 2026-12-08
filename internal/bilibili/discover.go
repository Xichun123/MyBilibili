package bilibili

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	// minDiscoverTrackDuration 过滤音乐区推荐流与相关视频中的超短段子/切片（秒）。
	minDiscoverTrackDuration = 60
	// discoverZoneRegionID 是 B 站新版 v2 音乐主分区 ID（旧版 rid=3 已停更）。
	discoverZoneRegionID = 1003
)

// pureMusicTIDs 是用于过滤 ranking/v2?rid=1003 与优先排序相关推荐的纯音乐子分区白名单。
// 覆盖：28 原创音乐、29 音乐现场、30 VOCALOID·UTAU、31 翻唱、59 演奏、193 MV；
// 刻意剔除 138 搞笑、21 日常、24 MAD·AMV、243 乐评盘点、244 音乐教学等非纯听歌内容。
var pureMusicTIDs = map[int]bool{
	28:  true,
	29:  true,
	30:  true,
	31:  true,
	59:  true,
	193: true,
}

// relatedMusicTIDs 用于在「猜你喜欢」相关视频中把音乐类（含音乐综合与鬼畜音乐向）优先排在前面。
var relatedMusicTIDs = map[int]bool{
	28:  true,
	29:  true,
	30:  true,
	31:  true,
	59:  true,
	130: true,
	193: true,
	22:  true,
	26:  true,
	126: true,
}

// parseFlexInt64 解析 B 站音乐中枢接口中可能以字符串或数字形式返回的 aid/cid 字段。
func parseFlexInt64(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	s = strings.Trim(s, `"`)
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return v
}

type comprehensiveRankResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List []comprehensiveRankItem `json:"list"`
	} `json:"data"`
}

type comprehensiveRankItem struct {
	MusicTitle     string          `json:"music_title"`
	Author         string          `json:"author"`
	Cover          string          `json:"cover"`
	BVID           string          `json:"bvid"`
	AID            json.RawMessage `json:"aid"`
	CID            json.RawMessage `json:"cid"`
	RelatedArchive *struct {
		BVID     string          `json:"bvid"`
		AID      json.RawMessage `json:"aid"`
		CID      json.RawMessage `json:"cid"`
		Cover    string          `json:"cover"`
		Title    string          `json:"title"`
		UID      int64           `json:"uid"`
		Username string          `json:"username"`
		Duration int             `json:"duration"`
	} `json:"related_archive"`
}

func parseComprehensiveRankItems(items []comprehensiveRankItem) []Track {
	tracks := make([]Track, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		aid := parseFlexInt64(it.AID)
		cid := parseFlexInt64(it.CID)
		dur := 0
		artistMID := int64(0)
		cover := strings.TrimSpace(it.Cover)
		title := strings.TrimSpace(it.MusicTitle)
		artist := strings.TrimSpace(it.Author)

		if ra := it.RelatedArchive; ra != nil {
			// 优先采用 related_archive 的 bvid/aid/duration，保证时长准确且对应有效代表稿件；
			// B 站该接口的 related_archive.cid 存在误填为 related_archive.aid 的异常（直接取流会返回 -404），
			// 而外层 it.cid 才是真实分 P cid，因此当 ra.cid == ra.aid 时不覆盖外层 cid。
			if rb := strings.TrimSpace(ra.BVID); rb != "" {
				bvid = rb
				raAID := parseFlexInt64(ra.AID)
				raCID := parseFlexInt64(ra.CID)
				if raAID > 0 {
					aid = raAID
				}
				if raCID > 0 && raCID != raAID {
					cid = raCID
				} else if cid > 0 && cid == raAID {
					cid = 0
				}
			}
			if ra.Duration > 0 {
				dur = ra.Duration
			}
			artistMID = ra.UID
			if cover == "" {
				cover = strings.TrimSpace(ra.Cover)
			}
			if title == "" {
				title = strings.TrimSpace(ra.Title)
			}
			if artist == "" {
				artist = strings.TrimSpace(ra.Username)
			}
		}
		if bvid == "" {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		seen[bvid] = struct{}{}
		tracks = append(tracks, Track{
			BVID:       bvid,
			AID:        aid,
			CID:        cid,
			Title:      title,
			Artist:     artist,
			ArtistMID:  artistMID,
			CoverURL:   normalizeImageURL(cover),
			Duration:   dur,
			Page:       1,
			TotalPages: 1,
			Source:     "热歌榜",
		})
	}
	return tracks
}

// MusicHotRank 获取发现页「热歌榜」曲目（主数据源为 B 站官方「全站音乐榜」周榜，
// page=1 为最新一期，点刷新递增 page 切换近期往期周榜）；
// 当主接口不可用时自动按「综合热歌榜 -> 新版音乐区排行榜（去噪）」逐级兜底。
func (c *Client) MusicHotRank(ctx context.Context, page int) ([]Track, error) {
	if page < 1 {
		page = 1
	}
	tracks, err := c.MusicToplistPage(ctx, page)
	if err == nil && len(tracks) > 0 {
		return tracks, nil
	}

	var resp comprehensiveRankResp
	endpoint := fmt.Sprintf("https://api.bilibili.com/x/centralization/interface/music/comprehensive/web/rank?pn=%d&ps=20&web_location=333.1351", page)
	if fbErr := c.getJSON(ctx, endpoint, &resp); fbErr == nil && resp.Code == 0 {
		if fbTracks := parseComprehensiveRankItems(resp.Data.List); len(fbTracks) > 0 {
			return fbTracks, nil
		}
	}
	if fbTracks, fbErr := c.MusicZoneRanking(ctx); fbErr == nil && len(fbTracks) > 0 {
		return fbTracks, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("music hot rank returned empty list")
}

type toplistPeriodsResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List map[string][]struct {
			ID          int   `json:"ID"`
			Period      int   `json:"priod"`
			PublishTime int64 `json:"publish_time"`
		} `json:"list"`
	} `json:"data"`
}

type toplistMusicResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List []toplistMusicItem `json:"list"`
	} `json:"data"`
}

type toplistMusicItem struct {
	MusicTitle       string `json:"music_title"`
	Singer           string `json:"singer"`
	MVBVID           string `json:"mv_bvid"`
	MVAID            int64  `json:"mv_aid"`
	MVCover          string `json:"mv_cover"`
	CreationBVID     string `json:"creation_bvid"`
	CreationAID      int64  `json:"creation_aid"`
	CreationFirstCID int64  `json:"creation_first_cid"`
	CreationCover    string `json:"creation_cover"`
	CreationTitle    string `json:"creation_title"`
	CreationUP       int64  `json:"creation_up"`
	CreationNickname string `json:"creation_nickname"`
	CreationDuration int    `json:"creation_duration"`
}

func parseToplistItems(items []toplistMusicItem) []Track {
	tracks := make([]Track, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.MVBVID)
		aid := it.MVAID
		cid := int64(0)
		cover := strings.TrimSpace(it.MVCover)
		dur := 0
		if bvid == "" {
			bvid = strings.TrimSpace(it.CreationBVID)
			aid = it.CreationAID
			cid = it.CreationFirstCID
			dur = it.CreationDuration
		}
		if cover == "" {
			cover = strings.TrimSpace(it.CreationCover)
		}
		if bvid == "" {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		seen[bvid] = struct{}{}
		title := strings.TrimSpace(it.MusicTitle)
		if title == "" {
			title = strings.TrimSpace(it.CreationTitle)
		}
		artist := strings.TrimSpace(it.Singer)
		if artist == "" {
			artist = strings.TrimSpace(it.CreationNickname)
		}
		tracks = append(tracks, Track{
			BVID:       bvid,
			AID:        aid,
			CID:        cid,
			Title:      title,
			Artist:     artist,
			ArtistMID:  it.CreationUP,
			CoverURL:   normalizeImageURL(cover),
			Duration:   dur,
			Page:       1,
			TotalPages: 1,
			Source:     "全站音乐榜",
		})
	}
	return tracks
}

// MusicToplist 获取 B 站官方「全站音乐榜」最新一期周榜（list_type=1）。
func (c *Client) MusicToplist(ctx context.Context) ([]Track, error) {
	return c.MusicToplistPage(ctx, 1)
}

// MusicToplistPage 获取 B 站官方「全站音乐榜」按发布时间倒序的第 page 期周榜（page=1 为最新一期）。
func (c *Client) MusicToplistPage(ctx context.Context, page int) ([]Track, error) {
	if page < 1 {
		page = 1
	}
	var pResp toplistPeriodsResp
	if err := c.getJSON(ctx, "https://api.bilibili.com/x/copyright-music-publicity/toplist/all_period?list_type=1", &pResp); err != nil {
		return nil, err
	}
	if pResp.Code != 0 {
		return nil, fmt.Errorf("toplist periods failed: code=%d msg=%s", pResp.Code, pResp.Message)
	}
	type periodEntry struct {
		id  int
		pub int64
	}
	periods := make([]periodEntry, 0, 64)
	for _, entries := range pResp.Data.List {
		for _, e := range entries {
			if e.ID > 0 {
				periods = append(periods, periodEntry{id: e.ID, pub: e.PublishTime})
			}
		}
	}
	if len(periods) == 0 {
		return nil, fmt.Errorf("toplist periods empty")
	}
	sort.Slice(periods, func(i, j int) bool {
		if periods[i].pub != periods[j].pub {
			return periods[i].pub > periods[j].pub
		}
		return periods[i].id > periods[j].id
	})
	chosen := periods[(page-1)%len(periods)]

	var mResp toplistMusicResp
	endpoint := fmt.Sprintf("https://api.bilibili.com/x/copyright-music-publicity/toplist/music_list?list_id=%d", chosen.id)
	if err := c.getJSON(ctx, endpoint, &mResp); err != nil {
		return nil, err
	}
	if mResp.Code != 0 {
		return nil, fmt.Errorf("toplist music list failed: code=%d msg=%s", mResp.Code, mResp.Message)
	}
	return parseToplistItems(mResp.Data.List), nil
}

type newMusicResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List []newMusicItem `json:"list"`
	} `json:"data"`
}

type newMusicItem struct {
	MusicTitle  string          `json:"music_title"`
	Author      string          `json:"author"`
	Cover       string          `json:"cover"`
	BVID        string          `json:"bvid"`
	AID         json.RawMessage `json:"aid"`
	CID         json.RawMessage `json:"cid"`
	PublishTime string          `json:"publish_time"`
}

func parseNewMusicItems(items []newMusicItem) []Track {
	tracks := make([]Track, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		seen[bvid] = struct{}{}
		tracks = append(tracks, Track{
			BVID:       bvid,
			AID:        parseFlexInt64(it.AID),
			CID:        parseFlexInt64(it.CID),
			Title:      strings.TrimSpace(it.MusicTitle),
			Artist:     strings.TrimSpace(it.Author),
			CoverURL:   normalizeImageURL(it.Cover),
			Duration:   0,
			Page:       1,
			TotalPages: 1,
			Source:     "新歌速递",
		})
	}
	return tracks
}

// MusicNewReleases 获取 B 站官方「新歌速递」（不可用时回退至全站音乐周榜）。
func (c *Client) MusicNewReleases(ctx context.Context) ([]Track, error) {
	var resp newMusicResp
	err := c.getJSON(ctx, "https://api.bilibili.com/x/centralization/interface/new/music?plat=2&web_location=333.1351", &resp)
	if err == nil && resp.Code == 0 {
		if tracks := parseNewMusicItems(resp.Data.List); len(tracks) > 0 {
			return tracks, nil
		}
	}
	if tracks, fbErr := c.MusicToplist(ctx); fbErr == nil && len(tracks) > 0 {
		return tracks, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("new music failed: code=%d msg=%s", resp.Code, resp.Message)
}

type regionFeedResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		Archives []regionFeedArchive `json:"archives"`
	} `json:"data"`
}

type regionFeedArchive struct {
	AID      int64  `json:"aid"`
	BVID     string `json:"bvid"`
	CID      int64  `json:"cid"`
	Title    string `json:"title"`
	Cover    string `json:"cover"`
	Duration int    `json:"duration"`
	Author   struct {
		MID  int64  `json:"mid"`
		Name string `json:"name"`
	} `json:"author"`
}

func parseRegionFeedArchives(items []regionFeedArchive) []Track {
	tracks := make([]Track, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		if it.Duration > 0 && it.Duration < minDiscoverTrackDuration {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		seen[bvid] = struct{}{}
		tracks = append(tracks, Track{
			BVID:       bvid,
			AID:        it.AID,
			CID:        it.CID,
			Title:      strings.TrimSpace(it.Title),
			Artist:     strings.TrimSpace(it.Author.Name),
			ArtistMID:  it.Author.MID,
			CoverURL:   normalizeImageURL(it.Cover),
			Duration:   it.Duration,
			Page:       1,
			TotalPages: 1,
			Source:     "音乐区推荐",
		})
	}
	return tracks
}

// MusicZoneFeed 获取 B 站新版音乐分区（rid=1003）实时推荐流，递增 displayID 可换一批。
// 该接口要求预热 Cookie 且单批 request_cnt <= 20，失败时自动回退至新版音乐区排行榜（去噪）。
func (c *Client) MusicZoneFeed(ctx context.Context, displayID int) ([]Track, error) {
	if displayID < 1 {
		displayID = 1
	}
	if c.Session().Buvid3 == "" {
		_ = c.EnsureGuestIdentity(ctx)
	}
	fetchBatch := func(id int) ([]Track, error) {
		var resp regionFeedResp
		endpoint := fmt.Sprintf("https://api.bilibili.com/x/web-interface/region/feed/rcmd?from_region=%d&display_id=%d&request_cnt=20", discoverZoneRegionID, id)
		if err := c.getJSON(ctx, endpoint, &resp); err != nil {
			return nil, err
		}
		if resp.Code != 0 {
			return nil, fmt.Errorf("region feed failed: code=%d msg=%s", resp.Code, resp.Message)
		}
		return parseRegionFeedArchives(resp.Data.Archives), nil
	}

	tracks, err := fetchBatch(displayID)
	if err == nil && len(tracks) > 0 {
		// 若单批过滤短段子后不足 8 首，自动补拉下一批去重拼接，保证首屏饱满。
		if len(tracks) < 8 {
			if more, mErr := fetchBatch(displayID + 1); mErr == nil && len(more) > 0 {
				seen := make(map[string]struct{}, len(tracks))
				for _, t := range tracks {
					seen[t.BVID] = struct{}{}
				}
				for _, t := range more {
					if _, dup := seen[t.BVID]; !dup {
						seen[t.BVID] = struct{}{}
						tracks = append(tracks, t)
					}
				}
			}
		}
		return tracks, nil
	}

	if fb, fbErr := c.MusicZoneRanking(ctx); fbErr == nil && len(fb) > 0 {
		return fb, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("music zone feed returned empty list")
}

type zoneRankingResp struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    struct {
		List []zoneRankingItem `json:"list"`
	} `json:"data"`
}

type zoneRankingItem struct {
	BVID     string `json:"bvid"`
	AID      int64  `json:"aid"`
	CID      int64  `json:"cid"`
	TID      int    `json:"tid"`
	Title    string `json:"title"`
	Pic      string `json:"pic"`
	Duration int    `json:"duration"`
	Videos   int    `json:"videos"`
	Owner    struct {
		MID  int64  `json:"mid"`
		Name string `json:"name"`
	} `json:"owner"`
}

func parseZoneRankingItems(items []zoneRankingItem) []Track {
	tracks := make([]Track, 0, len(items))
	fallback := make([]Track, 0, len(items))
	for _, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		if it.Duration > 0 && it.Duration < minDiscoverTrackDuration {
			continue
		}
		total := it.Videos
		if total <= 0 {
			total = 1
		}
		tr := Track{
			BVID:       bvid,
			AID:        it.AID,
			CID:        it.CID,
			Title:      strings.TrimSpace(it.Title),
			Artist:     strings.TrimSpace(it.Owner.Name),
			ArtistMID:  it.Owner.MID,
			CoverURL:   normalizeImageURL(it.Pic),
			Duration:   it.Duration,
			Page:       1,
			TotalPages: total,
			Source:     "音乐区热榜",
		}
		if pureMusicTIDs[it.TID] {
			tracks = append(tracks, tr)
		} else {
			fallback = append(fallback, tr)
		}
	}
	if len(tracks) > 0 {
		return tracks
	}
	return fallback
}

// MusicZoneRanking 获取新版音乐分区（rid=1003）热门排行并按纯音乐子分区白名单去噪。
func (c *Client) MusicZoneRanking(ctx context.Context) ([]Track, error) {
	var resp zoneRankingResp
	err := c.getWBIJSON(ctx, "https://api.bilibili.com/x/web-interface/ranking/v2", map[string]string{
		"rid":  strconv.Itoa(discoverZoneRegionID),
		"type": "all",
	}, &resp)
	if err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("music zone ranking failed: code=%d msg=%s", resp.Code, resp.Message)
	}
	return parseZoneRankingItems(resp.Data.List), nil
}

type relatedVideosResp struct {
	Code    int               `json:"code"`
	Message string            `json:"message"`
	Data    []zoneRankingItem `json:"data"`
}

func parseRelatedItems(items []zoneRankingItem) []Track {
	type scored struct {
		tr      Track
		isMusic bool
		order   int
	}
	list := make([]scored, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for i, it := range items {
		bvid := strings.TrimSpace(it.BVID)
		if bvid == "" {
			continue
		}
		if it.Duration > 0 && it.Duration < minDiscoverTrackDuration {
			continue
		}
		if _, dup := seen[bvid]; dup {
			continue
		}
		seen[bvid] = struct{}{}
		total := it.Videos
		if total <= 0 {
			total = 1
		}
		list = append(list, scored{
			tr: Track{
				BVID:       bvid,
				AID:        it.AID,
				CID:        it.CID,
				Title:      strings.TrimSpace(it.Title),
				Artist:     strings.TrimSpace(it.Owner.Name),
				ArtistMID:  it.Owner.MID,
				CoverURL:   normalizeImageURL(it.Pic),
				Duration:   it.Duration,
				Page:       1,
				TotalPages: total,
				Source:     "猜你喜欢",
			},
			isMusic: relatedMusicTIDs[it.TID],
			order:   i,
		})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].isMusic != list[j].isMusic {
			return list[i].isMusic
		}
		return list[i].order < list[j].order
	})
	tracks := make([]Track, len(list))
	for i, item := range list {
		tracks[i] = item.tr
	}
	return tracks
}

// RelatedTracks 获取指定 BVID 的相关推荐曲目（免登录，已过滤短段子并优先排序音乐类视频）。
func (c *Client) RelatedTracks(ctx context.Context, bvid string) ([]Track, error) {
	bvid = ExtractBVID(bvid)
	if bvid == "" {
		return nil, fmt.Errorf("invalid bvid")
	}
	var resp relatedVideosResp
	endpoint := "https://api.bilibili.com/x/web-interface/archive/related?bvid=" + bvid
	if err := c.getJSON(ctx, endpoint, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 {
		return nil, fmt.Errorf("related tracks failed: code=%d msg=%s", resp.Code, resp.Message)
	}
	return parseRelatedItems(resp.Data), nil
}
