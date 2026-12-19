package plimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var (
	reQQPathID  = regexp.MustCompile(`(?i)/(?:playlist|playsquare|taoge)/(\d+)`)
	reQQQueryID = regexp.MustCompile(`(?i)[?&](?:id|disstid)=(\d+)`)
)

func extractQQPlaylistID(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil {
		for _, k := range []string{"id", "disstid"} {
			if id := strings.TrimSpace(u.Query().Get(k)); id != "" && rePureDigits.MatchString(id) {
				return id
			}
		}
		if m := reQQPathID.FindStringSubmatch(u.Path); len(m) == 2 {
			return m[1]
		}
		if u.Fragment != "" {
			if m := reQQQueryID.FindStringSubmatch(u.Fragment); len(m) == 2 {
				return m[1]
			}
			if m := reQQPathID.FindStringSubmatch(u.Fragment); len(m) == 2 {
				return m[1]
			}
		}
	}
	if m := reQQPathID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	if m := reQQQueryID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (p *Parser) parseQQURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	id := extractQQPlaylistID(rawURL)
	if id == "" {
		return nil, fmt.Errorf("未从 QQ 音乐链接中识别到歌单 ID，请确认粘贴的是歌单分享链接")
	}
	return p.parseQQByID(ctx, id)
}

func (p *Parser) parseQQByID(ctx context.Context, disstid string) (*SourcePlaylist, error) {
	disstid = strings.TrimSpace(disstid)
	if disstid == "" {
		return nil, fmt.Errorf("QQ 音乐歌单 ID 不能为空")
	}

	// 1. 主通道：fcg_ucc_getcdinfo_byids_cp.fcg（免 Cookie 单次返回全量歌单）
	if pl, err := p.fetchQQViaUCC(ctx, disstid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}

	// 2. 备用通道 1：fcg_v8_playlist_cp.fcg
	if pl, err := p.fetchQQViaV8(ctx, disstid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}

	// 3. 备用通道 2：musicu.fcg 分页（每页 30 首）
	if pl, err := p.fetchQQViaMusicu(ctx, disstid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}

	return nil, fmt.Errorf("未读取到 QQ 音乐歌单曲目，请检查歌单链接是否正确，或确认 QQ 音乐「个人主页与歌单」已设为公开")
}

type qqRawSong struct {
	ID       int64  `json:"id"`
	MID      string `json:"mid"`
	Name     string `json:"name"`
	SongID   int64  `json:"songid"`
	SongMID  string `json:"songmid"`
	SongName string `json:"songname"`
	Interval int    `json:"interval"` // 秒
	Album    struct {
		Name string `json:"name"`
	} `json:"album"`
	AlbumName string `json:"albumname"`
	Singer    []struct {
		Name string `json:"name"`
	} `json:"singer"`
}

func (s qqRawSong) toSourceTrack() SourceTrack {
	title := strings.TrimSpace(s.Name)
	if title == "" {
		title = strings.TrimSpace(s.SongName)
	}
	singers := make([]string, 0, len(s.Singer))
	for _, sg := range s.Singer {
		if n := strings.TrimSpace(sg.Name); n != "" {
			singers = append(singers, n)
		}
	}
	album := strings.TrimSpace(s.Album.Name)
	if album == "" {
		album = strings.TrimSpace(s.AlbumName)
	}
	id := strings.TrimSpace(s.MID)
	if id == "" {
		id = strings.TrimSpace(s.SongMID)
	}
	if id == "" && s.ID > 0 {
		id = strconv.FormatInt(s.ID, 10)
	}
	if id == "" && s.SongID > 0 {
		id = strconv.FormatInt(s.SongID, 10)
	}
	return SourceTrack{
		ID:          id,
		Title:       title,
		Artist:      strings.Join(singers, " / "),
		Album:       album,
		DurationSec: max(0, s.Interval),
	}
}

func stripJSONP(data []byte) []byte {
	s := bytes.TrimSpace(data)
	if len(s) == 0 || s[0] == '{' || s[0] == '[' {
		return s
	}
	open := bytes.IndexByte(s, '(')
	closeIdx := bytes.LastIndexByte(s, ')')
	if open > 0 && closeIdx > open {
		return bytes.TrimSpace(s[open+1 : closeIdx])
	}
	return s
}

func (p *Parser) fetchQQViaUCC(ctx context.Context, disstid string) (*SourcePlaylist, error) {
	q := url.Values{}
	q.Set("type", "1")
	q.Set("json", "1")
	q.Set("utf8", "1")
	q.Set("onlysong", "0")
	q.Set("new_format", "1")
	q.Set("disstid", disstid)
	q.Set("format", "json")
	q.Set("g_tk", "5381")
	q.Set("loginUin", "0")
	q.Set("hostUin", "0")
	q.Set("inCharset", "utf8")
	q.Set("outCharset", "utf-8")
	q.Set("notice", "0")
	q.Set("platform", "yqq")
	q.Set("needNewCode", "0")

	endpoint := strings.TrimRight(p.qqCBaseURL, "/") + "/qzone/fcg-bin/fcg_ucc_getcdinfo_byids_cp.fcg?" + q.Encode()
	body, status, err := p.doHTTP(ctx, http.MethodGet, endpoint, nil, map[string]string{
		"Referer": "https://y.qq.com/",
		"Origin":  "https://y.qq.com",
	}, 16<<20)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("qq ucc http %d", status)
	}

	var resp struct {
		Code    int `json:"code"`
		Subcode int `json:"subcode"`
		CDList  []struct {
			DissName string      `json:"dissname"`
			Logo     string      `json:"logo"`
			Nickname string      `json:"nickname"`
			Desc     string      `json:"desc"`
			SongNum  int         `json:"songnum"`
			SongList []qqRawSong `json:"songlist"`
		} `json:"cdlist"`
	}
	if err := json.Unmarshal(stripJSONP(body), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 || len(resp.CDList) == 0 {
		return nil, fmt.Errorf("qq ucc code=%d", resp.Code)
	}
	cd := resp.CDList[0]
	tracks := make([]SourceTrack, 0, len(cd.SongList))
	for _, s := range cd.SongList {
		tr := s.toSourceTrack()
		if tr.Title != "" {
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
		}
	}
	name := strings.TrimSpace(cd.DissName)
	if name == "" {
		name = "QQ 音乐歌单 " + disstid
	}
	total := max(cd.SongNum, len(tracks))
	return &SourcePlaylist{
		Platform:    PlatformQQ,
		SourceID:    disstid,
		Name:        name,
		Creator:     strings.TrimSpace(cd.Nickname),
		CoverURL:    normalizeHTTPSURL(cd.Logo),
		Description: strings.TrimSpace(cd.Desc),
		TotalCount:  total,
		Tracks:      tracks,
	}, nil
}

func (p *Parser) fetchQQViaV8(ctx context.Context, disstid string) (*SourcePlaylist, error) {
	q := url.Values{}
	q.Set("id", disstid)
	q.Set("format", "json")
	q.Set("inCharset", "utf-8")
	q.Set("outCharset", "utf-8")

	endpoint := strings.TrimRight(p.qqCBaseURL, "/") + "/v8/fcg-bin/fcg_v8_playlist_cp.fcg?" + q.Encode()
	body, status, err := p.doHTTP(ctx, http.MethodGet, endpoint, nil, map[string]string{
		"Referer": "https://y.qq.com/",
	}, 16<<20)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("qq v8 http %d", status)
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			CDList []struct {
				DissName string      `json:"dissname"`
				Logo     string      `json:"logo"`
				Nickname string      `json:"nickname"`
				Desc     string      `json:"desc"`
				SongNum  int         `json:"songnum"`
				SongList []qqRawSong `json:"songlist"`
			} `json:"cdlist"`
		} `json:"data"`
	}
	if err := json.Unmarshal(stripJSONP(body), &resp); err != nil {
		return nil, err
	}
	if resp.Code != 0 || len(resp.Data.CDList) == 0 {
		return nil, fmt.Errorf("qq v8 code=%d", resp.Code)
	}
	cd := resp.Data.CDList[0]
	tracks := make([]SourceTrack, 0, len(cd.SongList))
	for _, s := range cd.SongList {
		tr := s.toSourceTrack()
		if tr.Title != "" {
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
		}
	}
	name := strings.TrimSpace(cd.DissName)
	if name == "" {
		name = "QQ 音乐歌单 " + disstid
	}
	return &SourcePlaylist{
		Platform:    PlatformQQ,
		SourceID:    disstid,
		Name:        name,
		Creator:     strings.TrimSpace(cd.Nickname),
		CoverURL:    normalizeHTTPSURL(cd.Logo),
		Description: strings.TrimSpace(cd.Desc),
		TotalCount:  max(cd.SongNum, len(tracks)),
		Tracks:      tracks,
	}, nil
}

func (p *Parser) fetchQQViaMusicu(ctx context.Context, disstid string) (*SourcePlaylist, error) {
	idNum, err := strconv.ParseInt(disstid, 10, 64)
	if err != nil || idNum <= 0 {
		return nil, fmt.Errorf("invalid qq disstid")
	}

	const pageSize = 30
	const maxPages = 80
	var (
		tracks      []SourceTrack
		seen        = make(map[string]struct{})
		title       string
		creator     string
		cover       string
		desc        string
		totalNum    int
		songBegin   int
	)

	endpoint := strings.TrimRight(p.qqUBaseURL, "/") + "/cgi-bin/musicu.fcg"
	for page := 0; page < maxPages; page++ {
		payload := map[string]any{
			"req_0": map[string]any{
				"module": "music.srfDissInfo.aiDissInfo",
				"method": "uniform_get_Dissinfo",
				"param": map[string]any{
					"disstid":      idNum,
					"enc_host_uin": "",
					"tag":          1,
					"userinfo":     1,
					"song_begin":   songBegin,
					"song_num":     pageSize,
				},
			},
			"comm": map[string]any{
				"g_tk":     5381,
				"uin":      0,
				"format":   "json",
				"platform": "h5",
			},
		}
		rawReq, _ := json.Marshal(payload)
		body, status, err := p.doHTTP(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq), map[string]string{
			"Content-Type": "application/json",
			"Referer":      "https://y.qq.com/",
		}, 8<<20)
		if err != nil || status != http.StatusOK {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("qq musicu failed")
		}
		var resp struct {
			Code int `json:"code"`
			Req0 struct {
				Code int `json:"code"`
				Data struct {
					DirInfo struct {
						Title    string `json:"title"`
						PicURL   string `json:"picurl"`
						HostNick string `json:"host_nick"`
						Desc     string `json:"desc"`
						SongNum  int    `json:"songnum"`
					} `json:"dirinfo"`
					SongList []qqRawSong `json:"songlist"`
				} `json:"data"`
			} `json:"req_0"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || resp.Code != 0 || resp.Req0.Code != 0 {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("qq musicu decode/code err")
		}
		if page == 0 {
			di := resp.Req0.Data.DirInfo
			title = strings.TrimSpace(di.Title)
			cover = normalizeHTTPSURL(di.PicURL)
			creator = strings.TrimSpace(di.HostNick)
			desc = strings.TrimSpace(di.Desc)
			totalNum = di.SongNum
		}
		batch := resp.Req0.Data.SongList
		if len(batch) == 0 {
			break
		}
		added := 0
		for _, s := range batch {
			tr := s.toSourceTrack()
			if tr.Title == "" {
				continue
			}
			dedupKey := tr.ID
			if dedupKey == "" {
				dedupKey = tr.Title + "\x00" + tr.Artist
			}
			if _, ok := seen[dedupKey]; ok {
				continue
			}
			seen[dedupKey] = struct{}{}
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
			added++
		}
		songBegin += len(batch)
		if added == 0 || (totalNum > 0 && songBegin >= totalNum) || len(batch) < pageSize {
			break
		}
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("qq musicu empty")
	}
	if title == "" {
		title = "QQ 音乐歌单 " + disstid
	}
	return &SourcePlaylist{
		Platform:    PlatformQQ,
		SourceID:    disstid,
		Name:        title,
		Creator:     creator,
		CoverURL:    cover,
		Description: desc,
		TotalCount:  max(totalNum, len(tracks)),
		Tracks:      tracks,
	}, nil
}
