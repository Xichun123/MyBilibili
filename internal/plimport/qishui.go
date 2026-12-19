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
	reQishuiID     = regexp.MustCompile(`(?i)(?:playlist_id|id)=(\d{6,})`)
	reQishuiRouter = regexp.MustCompile(`_ROUTER_DATA\s*=\s*(\{.*?\})\s*;?\s*</script>`)
)

func extractQishuiPlaylistID(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil {
		for _, k := range []string{"playlist_id", "id"} {
			if id := strings.TrimSpace(u.Query().Get(k)); id != "" && rePureDigits.MatchString(id) {
				return id
			}
		}
	}
	if m := reQishuiID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (p *Parser) parseQishuiURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	id := extractQishuiPlaylistID(rawURL)
	if id == "" {
		return nil, fmt.Errorf("未从汽水音乐链接中识别到歌单 ID，请确认粘贴的是歌单分享链接")
	}
	return p.parseQishuiByID(ctx, id)
}

type qishuiTrackEntity struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Duration int    `json:"duration"` // 毫秒
	Album    struct {
		Name string `json:"name"`
	} `json:"album"`
	Artists []struct {
		Name string `json:"name"`
	} `json:"artists"`
}

func (t qishuiTrackEntity) toSourceTrack() SourceTrack {
	names := make([]string, 0, len(t.Artists))
	for _, a := range t.Artists {
		if n := strings.TrimSpace(a.Name); n != "" {
			names = append(names, n)
		}
	}
	dur := 0
	if t.Duration > 0 {
		if t.Duration > 36000 {
			dur = (t.Duration + 500) / 1000
		} else {
			dur = t.Duration
		}
	}
	return SourceTrack{
		ID:          strings.TrimSpace(t.ID),
		Title:       strings.TrimSpace(t.Name),
		Artist:      strings.Join(names, " / "),
		Album:       strings.TrimSpace(t.Album.Name),
		DurationSec: dur,
	}
}

type qishuiMediaResource struct {
	Type   string `json:"type"`
	Entity struct {
		Track        *qishuiTrackEntity `json:"track"`
		TrackWrapper *struct {
			Track *qishuiTrackEntity `json:"track"`
		} `json:"track_wrapper"`
	} `json:"entity"`
}

func (m qishuiMediaResource) extractTrack() (SourceTrack, bool) {
	if m.Type != "" && !strings.EqualFold(m.Type, "track") {
		return SourceTrack{}, false
	}
	tr := m.Entity.Track
	if tr == nil && m.Entity.TrackWrapper != nil {
		tr = m.Entity.TrackWrapper.Track
	}
	if tr == nil || strings.TrimSpace(tr.Name) == "" {
		return SourceTrack{}, false
	}
	return tr.toSourceTrack(), true
}

func (p *Parser) parseQishuiByID(ctx context.Context, pid string) (*SourcePlaylist, error) {
	for _, base := range p.qishuiAPIBases {
		if pl, err := p.fetchQishuiAPI(ctx, base, pid); err == nil && pl != nil && len(pl.Tracks) > 0 {
			return pl, nil
		}
	}
	if pl, err := p.fetchQishuiHTML(ctx, pid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}
	return nil, fmt.Errorf("未读取到汽水音乐歌单曲目，请检查链接是否正确或歌单是否已公开")
}

func (p *Parser) fetchQishuiAPI(ctx context.Context, base, pid string) (*SourcePlaylist, error) {
	endpoint := strings.TrimRight(base, "/") + "/luna/playlist/detail"
	cursor := "0"
	seen := make(map[string]struct{})
	var (
		tracks     []SourceTrack
		title      string
		creator    string
		cover      string
		totalCount int
	)

	const maxPages = 20
	for page := 0; page < maxPages; page++ {
		payload := map[string]any{
			"playlist_id": pid,
			"cursor":      cursor,
			"count":       200,
		}
		rawReq, _ := json.Marshal(payload)
		body, status, err := p.doHTTP(ctx, http.MethodPost, endpoint, bytes.NewReader(rawReq), map[string]string{
			"Content-Type": "application/json",
			"User-Agent":   "Luna/19.1.0 Android",
		}, 12<<20)
		if err != nil || status != http.StatusOK {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("qishui api status=%d err=%v", status, err)
		}

		var resp struct {
			StatusCode int `json:"status_code"`
			Playlist   *struct {
				Title       string `json:"title"`
				CountTracks int    `json:"count_tracks"`
				Owner       struct {
					Nickname string `json:"nickname"`
				} `json:"owner"`
				URLCover struct {
					URLs []string `json:"urls"`
					URI  string   `json:"uri"`
				} `json:"url_cover"`
			} `json:"playlist"`
			HasMore        bool                  `json:"has_more"`
			NextCursor     json.RawMessage       `json:"next_cursor"`
			MediaResources []qishuiMediaResource `json:"media_resources"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || resp.StatusCode != 0 {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("qishui api decode/code err")
		}
		if page == 0 && resp.Playlist != nil {
			title = strings.TrimSpace(resp.Playlist.Title)
			creator = strings.TrimSpace(resp.Playlist.Owner.Nickname)
			totalCount = resp.Playlist.CountTracks
			if len(resp.Playlist.URLCover.URLs) > 0 {
				cover = normalizeHTTPSURL(resp.Playlist.URLCover.URLs[0])
			}
		}

		added := 0
		for _, mr := range resp.MediaResources {
			tr, ok := mr.extractTrack()
			if !ok {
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

		nextCur := parseFlexibleString(resp.NextCursor)
		if !resp.HasMore || added == 0 || nextCur == "" || nextCur == cursor || nextCur == "0" {
			break
		}
		cursor = nextCur
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("qishui api empty")
	}
	if title == "" {
		title = "汽水音乐歌单 " + pid
	}
	return &SourcePlaylist{
		Platform:   PlatformQishui,
		SourceID:   pid,
		Name:       title,
		Creator:    creator,
		CoverURL:   cover,
		TotalCount: max(totalCount, len(tracks)),
		Tracks:     tracks,
	}, nil
}

func (p *Parser) fetchQishuiHTML(ctx context.Context, pid string) (*SourcePlaylist, error) {
	endpoint := strings.TrimRight(p.qishuiShareBase, "/") + "/qishui/share/playlist?playlist_id=" + url.QueryEscape(pid)
	body, status, err := p.doHTTP(ctx, http.MethodGet, endpoint, nil, map[string]string{
		"User-Agent": mobileUA,
	}, 8<<20)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("qishui html http %d", status)
	}
	m := reQishuiRouter.FindSubmatch(body)
	if len(m) < 2 {
		return nil, fmt.Errorf("qishui html missing router data")
	}
	var router struct {
		LoaderData struct {
			PlaylistPage struct {
				PlaylistInfo struct {
					Title       string `json:"title"`
					CountTracks int    `json:"count_tracks"`
				} `json:"playlistInfo"`
				Medias []qishuiMediaResource `json:"medias"`
			} `json:"playlist_page"`
		} `json:"loaderData"`
	}
	if err := json.Unmarshal(m[1], &router); err != nil {
		return nil, err
	}
	pp := router.LoaderData.PlaylistPage
	tracks := make([]SourceTrack, 0, len(pp.Medias))
	for _, mr := range pp.Medias {
		if tr, ok := mr.extractTrack(); ok {
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
		}
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("qishui html empty")
	}
	name := strings.TrimSpace(pp.PlaylistInfo.Title)
	if name == "" {
		name = "汽水音乐歌单 " + pid
	}
	total := max(pp.PlaylistInfo.CountTracks, len(tracks))
	out := &SourcePlaylist{
		Platform:   PlatformQishui,
		SourceID:   pid,
		Name:       name,
		TotalCount: total,
		Tracks:     tracks,
	}
	if total > len(tracks) {
		out.Truncated = true
		out.Warning = fmt.Sprintf("分享页仅返回前 %d/%d 首预览", len(tracks), total)
	}
	return out, nil
}

func parseFlexibleString(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	if strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		var unq string
		if json.Unmarshal(raw, &unq) == nil {
			return strings.TrimSpace(unq)
		}
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return strings.Trim(s, `"`)
}
