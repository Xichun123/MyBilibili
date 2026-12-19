package plimport

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const kugouH5Salt = "NVPh5oo715z5DIWAeQlhMDsWXXQV4hwt"

var (
	reKugouGCID       = regexp.MustCompile(`(?i)(gcid_[a-z0-9]+)`)
	reKugouCollection = regexp.MustCompile(`(?i)(collection_\d+_\d+_\d+_\d+)`)
	reKugouSpecialID  = regexp.MustCompile(`(?i)/special/single/(\d+)`)
	reKugouOutputJSON = regexp.MustCompile(`window\.\$output\s*=\s*(\{.*?\})\s*;?\s*</script>`)
)

func (p *Parser) parseKugouURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	u, err := url.Parse(rawURL)
	if err == nil {
		if gcid := strings.TrimSpace(u.Query().Get("src_cid")); gcid != "" {
			if !strings.HasPrefix(strings.ToLower(gcid), "gcid_") {
				gcid = "gcid_" + gcid
			}
			return p.parseKugouGCID(ctx, gcid)
		}
		if col := strings.TrimSpace(u.Query().Get("global_specialid")); col != "" {
			return p.fetchKugouCollection(ctx, col, "", "", "", 0)
		}
		if col := strings.TrimSpace(u.Query().Get("global_collection_id")); col != "" {
			return p.fetchKugouCollection(ctx, col, "", "", "", 0)
		}
		if sp := strings.TrimSpace(u.Query().Get("specialid")); sp != "" && rePureDigits.MatchString(sp) {
			return p.fetchKugouLegacySpecial(ctx, sp)
		}
	}
	if m := reKugouCollection.FindStringSubmatch(rawURL); len(m) == 2 {
		return p.fetchKugouCollection(ctx, m[1], "", "", "", 0)
	}
	if m := reKugouGCID.FindStringSubmatch(rawURL); len(m) == 2 {
		return p.parseKugouGCID(ctx, m[1])
	}
	if m := reKugouSpecialID.FindStringSubmatch(rawURL); len(m) == 2 {
		return p.fetchKugouLegacySpecial(ctx, m[1])
	}
	return nil, fmt.Errorf("未从酷狗链接中识别到歌单标识，请尝试复制「酷狗歌单码」或歌单分享链接")
}

func (p *Parser) parseKugouByCode(ctx context.Context, code string) (*SourcePlaylist, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, fmt.Errorf("酷狗歌单码不能为空")
	}
	payload := map[string]any{
		"appid":      1001,
		"clientver":  9020,
		"mid":        "21511157a05844bd085308bc76ef3343",
		"clienttime": 640612895,
		"key":        "36164c4015e704673c588ee202b9ecb8",
		"data":       code,
	}
	rawReq, _ := json.Marshal(payload)
	body, status, err := p.doHTTP(ctx, http.MethodPost, p.kugouCmdURL, bytes.NewReader(rawReq), map[string]string{
		"Content-Type": "application/json",
		"User-Agent":   "",
		"KG-RC":        "1",
		"KG-THash":     "network_super_call.cpp:3676261689:379",
	}, 4<<20)
	if err != nil {
		return nil, fmt.Errorf("解析酷狗歌单码失败：%w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("酷狗歌单码接口返回 HTTP %d", status)
	}

	var resp struct {
		Status int `json:"status"`
		Data   struct {
			Info struct {
				Type               int             `json:"type"`
				Name               string          `json:"name"`
				Count              int             `json:"count"`
				GlobalCollectionID string          `json:"global_collection_id"`
				ID                 json.RawMessage `json:"id"`
				Img                string          `json:"img"`
				ImgSize            string          `json:"img_size"`
				ImgURL             string          `json:"imgurl"`
				Username           string          `json:"username"`
			} `json:"info"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Status != 1 {
		return nil, fmt.Errorf("未识别到有效的酷狗歌单码（%s），请核对歌单码或改用分享链接", code)
	}
	info := resp.Data.Info
	cover := info.ImgSize
	if cover == "" {
		cover = info.ImgURL
	}
	if cover == "" {
		cover = info.Img
	}
	if info.GlobalCollectionID != "" {
		return p.fetchKugouCollection(ctx, info.GlobalCollectionID, info.Name, info.Username, normalizeKugouCover(cover), info.Count)
	}
	if idStr := parseFlexibleString(info.ID); idStr != "" && idStr != "0" {
		return p.fetchKugouLegacySpecial(ctx, idStr)
	}
	return nil, fmt.Errorf("酷狗码未关联可公开读取的歌单")
}

func (p *Parser) parseKugouGCID(ctx context.Context, gcid string) (*SourcePlaylist, error) {
	endpoint := strings.TrimRight(p.kugouMobileWebURL, "/") + "/songlist/" + url.PathEscape(gcid) + "/"
	body, status, err := p.doHTTP(ctx, http.MethodGet, endpoint, nil, map[string]string{
		"User-Agent": mobileUA,
		"Referer":    "https://m.kugou.com/",
	}, 8<<20)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("读取酷狗分享页失败（HTTP %d）", status)
	}

	m := reKugouOutputJSON.FindSubmatch(body)
	if len(m) < 2 {
		return nil, fmt.Errorf("未从酷狗分享页提取到歌单信息，建议在酷狗 App 中使用「酷狗码」导入")
	}
	var out struct {
		Info struct {
			ListInfo struct {
				Name               string `json:"name"`
				Count              int    `json:"count"`
				GlobalCollectionID string `json:"global_collection_id"`
				SpecialID          int64  `json:"specialid"`
				ListCreateUserID   int64  `json:"list_create_userid"`
				ListCreateUsername string `json:"list_create_username"`
				Pic                string `json:"pic"`
			} `json:"listinfo"`
			Songs []kugouRawSong `json:"songs"`
		} `json:"info"`
	}
	if err := json.Unmarshal(m[1], &out); err != nil {
		return nil, fmt.Errorf("解析酷狗分享页数据失败：%w", err)
	}
	li := out.Info.ListInfo
	cover := normalizeKugouCover(li.Pic)

	// 优先走全量 collection 分页
	colID := strings.TrimSpace(li.GlobalCollectionID)
	if colID == "" {
		colID = decodeKugouGCIDToCollection(gcid, li.ListCreateUserID)
	}
	if colID != "" {
		if pl, err := p.fetchKugouCollection(ctx, colID, li.Name, li.ListCreateUsername, cover, li.Count); err == nil && pl != nil && len(pl.Tracks) > 0 {
			return pl, nil
		}
	}
	if li.SpecialID > 0 {
		if pl, err := p.fetchKugouLegacySpecial(ctx, strconv.FormatInt(li.SpecialID, 10)); err == nil && pl != nil && len(pl.Tracks) > 0 {
			return pl, nil
		}
	}

	// 兜底：使用分享页内嵌预览曲目
	tracks := make([]SourceTrack, 0, len(out.Info.Songs))
	for _, s := range out.Info.Songs {
		tr := s.toSourceTrack()
		if tr.Title != "" {
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
		}
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("酷狗歌单暂无可读取曲目，建议使用酷狗码导入")
	}
	name := strings.TrimSpace(li.Name)
	if name == "" {
		name = "酷狗歌单"
	}
	total := max(li.Count, len(tracks))
	pl := &SourcePlaylist{
		Platform:   PlatformKugou,
		SourceID:   gcid,
		Name:       name,
		Creator:    strings.TrimSpace(li.ListCreateUsername),
		CoverURL:   cover,
		TotalCount: total,
		Tracks:     tracks,
	}
	if total > len(tracks) {
		pl.Truncated = true
		pl.Warning = fmt.Sprintf("分享页仅含前 %d/%d 首预览，在酷狗中生成「酷狗码」粘贴可导入全部曲目", len(tracks), total)
	}
	return pl, nil
}

// decodeKugouGCIDToCollection 尝试从 gcid_3z<owner_b35>z<list_b35>z0<xx> 反推出全量 collection_3_<owner>_<list>_0。
func decodeKugouGCIDToCollection(gcid string, expectedOwner int64) string {
	s := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(gcid)), "gcid_")
	if !strings.HasPrefix(s, "3z") {
		return ""
	}
	parts := strings.Split(s[2:], "z")
	if len(parts) < 2 {
		return ""
	}
	owner, err1 := strconv.ParseInt(parts[0], 35, 64)
	listID, err2 := strconv.ParseInt(parts[1], 35, 64)
	if err1 != nil || err2 != nil || owner <= 0 || listID <= 0 {
		return ""
	}
	if expectedOwner > 0 && owner != expectedOwner {
		return ""
	}
	return fmt.Sprintf("collection_3_%d_%d_0", owner, listID)
}

type kugouRawSong struct {
	Hash       string `json:"hash"`
	Name       string `json:"name"`
	Filename   string `json:"filename"`
	TimeLen    int    `json:"timelen"`  // 毫秒
	Duration   int    `json:"duration"` // 秒（旧接口）
	Cover      string `json:"cover"`
	SingerInfo []struct {
		Name string `json:"name"`
	} `json:"singerinfo"`
	AlbumInfo struct {
		Name string `json:"name"`
	} `json:"albuminfo"`
}

func (s kugouRawSong) toSourceTrack() SourceTrack {
	rawName := strings.TrimSpace(s.Name)
	if rawName == "" {
		rawName = strings.TrimSpace(s.Filename)
	}
	singers := make([]string, 0, len(s.SingerInfo))
	for _, sg := range s.SingerInfo {
		if n := strings.TrimSpace(sg.Name); n != "" {
			singers = append(singers, n)
		}
	}
	artist := strings.Join(singers, " / ")
	title := rawName
	// 酷狗曲名常带 "歌手 - 歌名" 前缀，若能拆出则清理为干净歌名
	if sepIdx := strings.Index(rawName, " - "); sepIdx > 0 {
		left := strings.TrimSpace(rawName[:sepIdx])
		right := strings.TrimSpace(rawName[sepIdx+3:])
		if right != "" {
			title = right
			if artist == "" {
				artist = left
			}
		}
	}
	dur := 0
	if s.TimeLen > 0 {
		dur = (s.TimeLen + 500) / 1000
	} else if s.Duration > 0 {
		dur = s.Duration
	}
	return SourceTrack{
		ID:          strings.TrimSpace(s.Hash),
		Title:       title,
		Artist:      artist,
		Album:       strings.TrimSpace(s.AlbumInfo.Name),
		DurationSec: dur,
		CoverURL:    normalizeKugouCover(s.Cover),
	}
}

func (p *Parser) fetchKugouCollection(ctx context.Context, collectionID, fallbackName, creator, cover string, expectedTotal int) (*SourcePlaylist, error) {
	const pageSize = 100
	const maxPages = 30
	mid := randomHex32()
	uuid := randomHex32()

	var (
		tracks []SourceTrack
		seen   = make(map[string]struct{})
		total  = expectedTotal
	)

	base := strings.TrimRight(p.kugouCDNBaseURL, "/") + "/v2/get_other_list_file"
	for page := 1; page <= maxPages; page++ {
		params := map[string]string{
			"srcappid":             "2919",
			"clientver":            "20000",
			"clienttime":           strconv.FormatInt(time.Now().UnixMilli(), 10),
			"mid":                  mid,
			"uuid":                 uuid,
			"dfid":                 "-",
			"uid":                  "0",
			"appid":                "1058",
			"token":                "",
			"type":                 "0",
			"module":               "playlist",
			"global_collection_id": collectionID,
			"page":                 strconv.Itoa(page),
			"pagesize":             strconv.Itoa(pageSize),
		}
		params["signature"] = signKugouH5(params)

		q := url.Values{}
		for k, v := range params {
			q.Set(k, v)
		}
		body, status, err := p.doHTTP(ctx, http.MethodGet, base+"?"+q.Encode(), nil, map[string]string{
			"User-Agent": mobileUA,
			"Referer":    "https://activity.kugou.com/",
		}, 12<<20)
		if err != nil || status != http.StatusOK {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("kugou collection http %d", status)
		}

		var resp struct {
			Status int `json:"status"`
			Data   struct {
				Count int            `json:"count"`
				Info  []kugouRawSong `json:"info"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || resp.Status != 1 {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("kugou collection status=%d", resp.Status)
		}
		if resp.Data.Count > total {
			total = resp.Data.Count
		}
		if len(resp.Data.Info) == 0 {
			break
		}
		added := 0
		for _, s := range resp.Data.Info {
			tr := s.toSourceTrack()
			if tr.Title == "" {
				continue
			}
			key := tr.ID
			if key == "" {
				key = tr.Title + "\x00" + tr.Artist
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
			added++
		}
		if added == 0 || len(resp.Data.Info) < pageSize || (total > 0 && len(tracks) >= total) {
			break
		}
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("酷狗歌单内暂无可读取曲目")
	}
	name := strings.TrimSpace(fallbackName)
	if name == "" {
		name = "酷狗歌单"
	}
	return &SourcePlaylist{
		Platform:   PlatformKugou,
		SourceID:   collectionID,
		Name:       name,
		Creator:    strings.TrimSpace(creator),
		CoverURL:   cover,
		TotalCount: max(total, len(tracks)),
		Tracks:     tracks,
	}, nil
}

func (p *Parser) fetchKugouLegacySpecial(ctx context.Context, specialID string) (*SourcePlaylist, error) {
	base := strings.TrimRight(p.kugouLegacyURL, "/")
	var name, creator, cover string
	var total int

	if infoBody, st, err := p.doHTTP(ctx, http.MethodGet, base+"/api/v3/special/info?specialid="+url.QueryEscape(specialID), nil, nil, 4<<20); err == nil && st == http.StatusOK {
		var infoResp struct {
			Data struct {
				SpecialName string `json:"specialname"`
				SongCount   int    `json:"songcount"`
				ImgURL      string `json:"imgurl"`
				Nickname    string `json:"nickname"`
			} `json:"data"`
		}
		if json.Unmarshal(infoBody, &infoResp) == nil {
			name = strings.TrimSpace(infoResp.Data.SpecialName)
			total = infoResp.Data.SongCount
			cover = normalizeKugouCover(infoResp.Data.ImgURL)
			creator = strings.TrimSpace(infoResp.Data.Nickname)
		}
	}

	const pageSize = 100
	var tracks []SourceTrack
	for page := 1; page <= 20; page++ {
		ep := fmt.Sprintf("%s/api/v3/special/song?specialid=%s&page=%d&pagesize=%d&version=9108&area_code=1", base, url.QueryEscape(specialID), page, pageSize)
		body, st, err := p.doHTTP(ctx, http.MethodGet, ep, nil, nil, 8<<20)
		if err != nil || st != http.StatusOK {
			break
		}
		var resp struct {
			Data struct {
				Total int            `json:"total"`
				Info  []kugouRawSong `json:"info"`
			} `json:"data"`
		}
		if json.Unmarshal(body, &resp) != nil || len(resp.Data.Info) == 0 {
			break
		}
		if resp.Data.Total > total {
			total = resp.Data.Total
		}
		for _, s := range resp.Data.Info {
			tr := s.toSourceTrack()
			if tr.Title != "" {
				tr.Index = len(tracks)
				tracks = append(tracks, tr)
			}
		}
		if len(resp.Data.Info) < pageSize || (total > 0 && len(tracks) >= total) {
			break
		}
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("未读取到酷狗歌单曲目")
	}
	if name == "" {
		name = "酷狗歌单 " + specialID
	}
	return &SourcePlaylist{
		Platform:   PlatformKugou,
		SourceID:   specialID,
		Name:       name,
		Creator:    creator,
		CoverURL:   cover,
		TotalCount: max(total, len(tracks)),
		Tracks:     tracks,
	}, nil
}

func signKugouH5(params map[string]string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "signature" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString(kugouH5Salt)
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(params[k])
	}
	sb.WriteString(kugouH5Salt)
	sum := md5.Sum([]byte(sb.String()))
	return hex.EncodeToString(sum[:])
}

func normalizeKugouCover(u string) string {
	u = strings.ReplaceAll(strings.TrimSpace(u), "{size}", "400")
	return normalizeHTTPSURL(u)
}

func randomHex32() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
