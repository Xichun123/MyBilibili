package plimport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

var (
	reNetEasePathID = regexp.MustCompile(`(?i)/playlist/(\d+)`)
	reNetEaseQuery  = regexp.MustCompile(`(?i)[?&]id=(\d+)`)
)

func extractNetEasePlaylistID(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil {
		if id := strings.TrimSpace(u.Query().Get("id")); id != "" && rePureDigits.MatchString(id) {
			return id
		}
		if u.Fragment != "" {
			if m := reNetEaseQuery.FindStringSubmatch(u.Fragment); len(m) == 2 {
				return m[1]
			}
			if m := reNetEasePathID.FindStringSubmatch(u.Fragment); len(m) == 2 {
				return m[1]
			}
		}
		if m := reNetEasePathID.FindStringSubmatch(u.Path); len(m) == 2 {
			return m[1]
		}
	}
	if m := reNetEaseQuery.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	if m := reNetEasePathID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (p *Parser) parseNetEaseURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	id := extractNetEasePlaylistID(rawURL)
	if id == "" {
		return nil, fmt.Errorf("未从网易云链接中识别到歌单 ID，请确认粘贴的是歌单分享链接")
	}
	return p.parseNetEaseByID(ctx, id)
}

type netEaseRawSong struct {
	ID int64  `json:"id"`
	Name string `json:"name"`
	DT int    `json:"dt"` // 毫秒
	AR []struct {
		Name string `json:"name"`
	} `json:"ar"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
	AL struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"al"`
	Album struct {
		Name   string `json:"name"`
		PicURL string `json:"picUrl"`
	} `json:"album"`
	Duration int `json:"duration"` // 旧接口毫秒
}

func (s netEaseRawSong) toSourceTrack() SourceTrack {
	names := make([]string, 0, len(s.AR)+len(s.Artists))
	if len(s.AR) > 0 {
		for _, a := range s.AR {
			if t := strings.TrimSpace(a.Name); t != "" {
				names = append(names, t)
			}
		}
	} else {
		for _, a := range s.Artists {
			if t := strings.TrimSpace(a.Name); t != "" {
				names = append(names, t)
			}
		}
	}
	album := strings.TrimSpace(s.AL.Name)
	cover := strings.TrimSpace(s.AL.PicURL)
	if album == "" {
		album = strings.TrimSpace(s.Album.Name)
	}
	if cover == "" {
		cover = strings.TrimSpace(s.Album.PicURL)
	}
	ms := s.DT
	if ms <= 0 {
		ms = s.Duration
	}
	dur := 0
	if ms > 0 {
		dur = (ms + 500) / 1000
	}
	return SourceTrack{
		ID:          strconv.FormatInt(s.ID, 10),
		Title:       strings.TrimSpace(s.Name),
		Artist:      strings.Join(names, " / "),
		Album:       album,
		DurationSec: dur,
		CoverURL:    normalizeHTTPSURL(cover),
	}
}

func (p *Parser) parseNetEaseByID(ctx context.Context, pid string) (*SourcePlaylist, error) {
	pid = strings.TrimSpace(pid)
	if pid == "" {
		return nil, fmt.Errorf("网易云歌单 ID 不能为空")
	}

	form := url.Values{}
	form.Set("id", pid)
	form.Set("n", "100000")
	form.Set("s", "8")

	endpoint := strings.TrimRight(p.neteaseBaseURL, "/") + "/api/v6/playlist/detail"
	headers := map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
		"Referer":      "https://music.163.com/",
		"Origin":       "https://music.163.com",
	}
	body, status, err := p.doHTTP(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()), headers, 16<<20)
	if err != nil {
		return nil, fmt.Errorf("请求网易云歌单失败：%w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("网易云歌单接口返回 HTTP %d", status)
	}

	var resp struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		Playlist *struct {
			ID          int64  `json:"id"`
			Name        string `json:"name"`
			CoverImgURL string `json:"coverImgUrl"`
			Description string `json:"description"`
			TrackCount  int    `json:"trackCount"`
			Creator     struct {
				Nickname string `json:"nickname"`
			} `json:"creator"`
			Tracks   []netEaseRawSong `json:"tracks"`
			TrackIDs []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
		} `json:"playlist"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("解析网易云歌单响应失败：%w", err)
	}
	if resp.Code == 401 || resp.Code == 403 {
		return nil, fmt.Errorf("该网易云歌单为私密歌单，请在网易云音乐中将其设为公开后再导入")
	}
	if resp.Code != 200 || resp.Playlist == nil {
		if resp.Message != "" {
			return nil, fmt.Errorf("读取网易云歌单失败：%s（code=%d）", resp.Message, resp.Code)
		}
		return nil, fmt.Errorf("未找到网易云歌单（code=%d），请检查链接或是否已设为公开", resp.Code)
	}

	pl := resp.Playlist
	byID := make(map[int64]SourceTrack, max(len(pl.Tracks), len(pl.TrackIDs)))
	for _, s := range pl.Tracks {
		if s.ID > 0 && strings.TrimSpace(s.Name) != "" {
			byID[s.ID] = s.toSourceTrack()
		}
	}

	// 普通用户歌单免登录时 tracks 会被截断，但 trackIds 返回全量；分批通过 v3/song/detail 补全
	orderedIDs := make([]int64, 0, len(pl.TrackIDs))
	missing := make([]int64, 0)
	seenID := make(map[int64]struct{}, len(pl.TrackIDs))
	for _, tid := range pl.TrackIDs {
		if tid.ID <= 0 {
			continue
		}
		if _, dup := seenID[tid.ID]; dup {
			continue
		}
		seenID[tid.ID] = struct{}{}
		orderedIDs = append(orderedIDs, tid.ID)
		if _, ok := byID[tid.ID]; !ok {
			missing = append(missing, tid.ID)
		}
	}

	if len(missing) > 0 {
		fetched := p.fetchNetEaseSongsBatch(ctx, missing)
		for id, tr := range fetched {
			byID[id] = tr
		}
	}

	tracks := make([]SourceTrack, 0, max(len(orderedIDs), len(pl.Tracks)))
	if len(orderedIDs) > 0 {
		for _, id := range orderedIDs {
			if tr, ok := byID[id]; ok && tr.Title != "" {
				tr.Index = len(tracks)
				tracks = append(tracks, tr)
			}
		}
	} else {
		for _, s := range pl.Tracks {
			tr := s.toSourceTrack()
			if tr.Title != "" {
				tr.Index = len(tracks)
				tracks = append(tracks, tr)
			}
		}
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("网易云歌单内没有可导入的曲目（若为隐私/「我喜欢」歌单请先设为公开）")
	}

	total := pl.TrackCount
	if total < len(tracks) {
		total = len(tracks)
	}
	name := strings.TrimSpace(pl.Name)
	if name == "" {
		name = "网易云歌单 " + pid
	}
	out := &SourcePlaylist{
		Platform:    PlatformNetEase,
		SourceID:    pid,
		Name:        name,
		Creator:     strings.TrimSpace(pl.Creator.Nickname),
		CoverURL:    normalizeHTTPSURL(pl.CoverImgURL),
		Description: strings.TrimSpace(pl.Description),
		TotalCount:  total,
		Tracks:      tracks,
	}
	if total > len(tracks) {
		out.Truncated = true
		out.Warning = fmt.Sprintf("原歌单共 %d 首，实际解析出 %d 首（部分灰歌或下架曲目已跳过）", total, len(tracks))
	}
	return out, nil
}

func (p *Parser) fetchNetEaseSongsBatch(ctx context.Context, ids []int64) map[int64]SourceTrack {
	const chunkSize = 200
	var chunks [][]int64
	for i := 0; i < len(ids); i += chunkSize {
		end := min(i+chunkSize, len(ids))
		chunks = append(chunks, ids[i:end])
	}

	var (
		mu     sync.Mutex
		result = make(map[int64]SourceTrack, len(ids))
		sem    = make(chan struct{}, 4)
		wg     sync.WaitGroup
	)

	for _, chunk := range chunks {
		chunk := chunk
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			songs, err := p.fetchNetEaseSongDetailChunk(ctx, chunk)
			if err != nil {
				return
			}
			mu.Lock()
			for _, s := range songs {
				if s.ID > 0 && strings.TrimSpace(s.Name) != "" {
					result[s.ID] = s.toSourceTrack()
				}
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return result
}

func (p *Parser) fetchNetEaseSongDetailChunk(ctx context.Context, ids []int64) ([]netEaseRawSong, error) {
	type idObj struct {
		ID int64 `json:"id"`
	}
	objs := make([]idObj, len(ids))
	for i, id := range ids {
		objs[i] = idObj{ID: id}
	}
	rawC, err := json.Marshal(objs)
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("c", string(rawC))

	endpoint := strings.TrimRight(p.neteaseBaseURL, "/") + "/api/v3/song/detail"
	headers := map[string]string{
		"Content-Type": "application/x-www-form-urlencoded",
		"Referer":      "https://music.163.com/",
		"Origin":       "https://music.163.com",
	}
	body, status, err := p.doHTTP(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()), headers, 12<<20)
	if err == nil && status == http.StatusOK {
		var resp struct {
			Code  int              `json:"code"`
			Songs []netEaseRawSong `json:"songs"`
		}
		if json.Unmarshal(body, &resp) == nil && resp.Code == 200 && len(resp.Songs) > 0 {
			return resp.Songs, nil
		}
	}

	// 兜底旧接口 GET /api/song/detail?ids=[...]
	idStrs := make([]string, len(ids))
	for i, id := range ids {
		idStrs[i] = strconv.FormatInt(id, 10)
	}
	fallbackURL := fmt.Sprintf("%s/api/song/detail?ids=[%s]", strings.TrimRight(p.neteaseBaseURL, "/"), strings.Join(idStrs, ","))
	body2, status2, err2 := p.doHTTP(ctx, http.MethodGet, fallbackURL, nil, map[string]string{
		"Referer": "https://music.163.com/",
	}, 12<<20)
	if err2 != nil {
		return nil, err2
	}
	if status2 != http.StatusOK {
		return nil, fmt.Errorf("netease song detail http %d", status2)
	}
	var resp2 struct {
		Code  int              `json:"code"`
		Songs []netEaseRawSong `json:"songs"`
	}
	if err := json.Unmarshal(body2, &resp2); err != nil {
		return nil, err
	}
	return resp2.Songs, nil
}
