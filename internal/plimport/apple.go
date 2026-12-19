package plimport

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var (
	reApplePlaylistPath = regexp.MustCompile(`(?i)/([a-z]{2})/playlist/(?:[^/]+/)?(pl\.[A-Za-z0-9._-]+)`)
	reApplePlaylistBare = regexp.MustCompile(`(?i)/playlist/(?:[^/]+/)?(pl\.[A-Za-z0-9._-]+)`)
	reAppleServerData   = regexp.MustCompile(`(?is)<script[^>]+id=["']serialized-server-data["'][^>]*>(.*?)</script>`)
	reAppleJSAsset      = regexp.MustCompile(`src=["'](/assets/index~[^"']+\.js)["']`)
	reJWT               = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{12,}\.eyJ[A-Za-z0-9_-]{16,}\.[A-Za-z0-9_-]{16,}`)
)

func extractApplePlaylist(rawURL string) (country, pid string) {
	if m := reApplePlaylistPath.FindStringSubmatch(rawURL); len(m) == 3 {
		return strings.ToLower(m[1]), m[2]
	}
	if m := reApplePlaylistBare.FindStringSubmatch(rawURL); len(m) == 2 {
		return "us", m[1]
	}
	return "", ""
}

func (p *Parser) parseAppleURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	country, pid := extractApplePlaylist(rawURL)
	if pid == "" {
		return nil, fmt.Errorf("未从 Apple Music 链接中识别到歌单 ID，请确认粘贴的是公开歌单链接")
	}
	return p.parseAppleByID(ctx, country, pid)
}

func (p *Parser) parseAppleByID(ctx context.Context, country, pid string) (*SourcePlaylist, error) {
	if country == "" {
		country = "us"
	}

	// 1. 优先尝试匿名 Web JWT + 官方 amp-api（结构最干净且支持大歌单完整分页）
	if pl, err := p.fetchAppleViaAMP(ctx, country, pid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}

	// 2. 兜底直抓歌单 HTML 内嵌 serialized-server-data JSON
	if pl, err := p.fetchAppleViaHTML(ctx, country, pid); err == nil && pl != nil && len(pl.Tracks) > 0 {
		return pl, nil
	}

	return nil, fmt.Errorf("未读取到 Apple Music 歌单曲目，请确认歌单已设为公开或改用文本/CSV 导入")
}

func (p *Parser) fetchAppleJWT(ctx context.Context) (string, error) {
	p.appleMu.Lock()
	cached := p.appleToken
	p.appleMu.Unlock()
	if cached != "" {
		return cached, nil
	}

	base := strings.TrimRight(p.appleWebBase, "/")
	htmlBody, _, err := p.doHTTP(ctx, http.MethodGet, base+"/us/404", nil, nil, 4<<20)
	if err != nil {
		return "", err
	}
	m := reAppleJSAsset.FindSubmatch(htmlBody)
	if len(m) < 2 {
		return "", fmt.Errorf("apple js asset not found")
	}
	jsBody, st, err := p.doHTTP(ctx, http.MethodGet, base+string(m[1]), nil, nil, 12<<20)
	if err != nil || st != http.StatusOK {
		return "", fmt.Errorf("apple js bundle http %d", st)
	}
	for _, cand := range reJWT.FindAllString(string(jsBody), -1) {
		if isAppleWebJWT(cand) {
			p.appleMu.Lock()
			p.appleToken = cand
			p.appleMu.Unlock()
			return cand, nil
		}
	}
	return "", fmt.Errorf("apple AMPWebPlay jwt not found")
}

func isAppleWebJWT(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Iss string `json:"iss"`
	}
	return json.Unmarshal(payload, &claims) == nil && claims.Iss == "AMPWebPlay"
}

func (p *Parser) fetchAppleViaAMP(ctx context.Context, country, pid string) (*SourcePlaylist, error) {
	tok, err := p.fetchAppleJWT(ctx)
	if err != nil {
		return nil, err
	}

	headers := map[string]string{
		"Authorization": "Bearer " + tok,
		"Origin":        "https://music.apple.com",
		"Referer":       "https://music.apple.com/",
		"Accept":        "application/json",
	}
	ampBase := strings.TrimRight(p.appleAMPBase, "/")
	ep := fmt.Sprintf("%s/v1/catalog/%s/playlists/%s?include=tracks&extend=trackCount", ampBase, url.PathEscape(country), url.PathEscape(pid))
	body, status, err := p.doHTTP(ctx, http.MethodGet, ep, nil, headers, 12<<20)
	if err != nil || status != http.StatusOK {
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			p.appleMu.Lock()
			p.appleToken = ""
			p.appleMu.Unlock()
		}
		return nil, fmt.Errorf("apple amp http %d", status)
	}

	type ampSong struct {
		ID         string `json:"id"`
		Type       string `json:"type"`
		Attributes struct {
			Name             string `json:"name"`
			ArtistName       string `json:"artistName"`
			AlbumName        string `json:"albumName"`
			DurationInMillis int    `json:"durationInMillis"`
			Artwork          struct {
				URL string `json:"url"`
			} `json:"artwork"`
		} `json:"attributes"`
	}
	var firstResp struct {
		Data []struct {
			Attributes struct {
				Name        string `json:"name"`
				CuratorName string `json:"curatorName"`
				TrackCount  int    `json:"trackCount"`
				Description struct {
					Standard string `json:"standard"`
				} `json:"description"`
				Artwork struct {
					URL string `json:"url"`
				} `json:"artwork"`
			} `json:"attributes"`
			Relationships struct {
				Tracks struct {
					Next string    `json:"next"`
					Data []ampSong `json:"data"`
				} `json:"tracks"`
			} `json:"relationships"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &firstResp); err != nil || len(firstResp.Data) == 0 {
		return nil, fmt.Errorf("apple amp decode err")
	}

	plData := firstResp.Data[0]
	var tracks []SourceTrack
	appendSongs := func(items []ampSong) {
		for _, item := range items {
			name := strings.TrimSpace(item.Attributes.Name)
			if name == "" {
				continue
			}
			dur := 0
			if item.Attributes.DurationInMillis > 0 {
				dur = (item.Attributes.DurationInMillis + 500) / 1000
			}
			tracks = append(tracks, SourceTrack{
				Index:       len(tracks),
				ID:          strings.TrimSpace(item.ID),
				Title:       name,
				Artist:      strings.TrimSpace(item.Attributes.ArtistName),
				Album:       strings.TrimSpace(item.Attributes.AlbumName),
				DurationSec: dur,
				CoverURL:    formatAppleArtwork(item.Attributes.Artwork.URL),
			})
		}
	}

	appendSongs(plData.Relationships.Tracks.Data)
	nextPath := strings.TrimSpace(plData.Relationships.Tracks.Next)
	for page := 0; page < 20 && nextPath != ""; page++ {
		nextURL := nextPath
		if !strings.HasPrefix(nextURL, "http") {
			nextURL = ampBase + nextURL
		}
		if !strings.Contains(nextURL, "limit=") {
			sep := "?"
			if strings.Contains(nextURL, "?") {
				sep = "&"
			}
			nextURL += sep + "limit=100"
		}
		pgBody, pgSt, pgErr := p.doHTTP(ctx, http.MethodGet, nextURL, nil, headers, 12<<20)
		if pgErr != nil || pgSt != http.StatusOK {
			break
		}
		var pgResp struct {
			Next string    `json:"next"`
			Data []ampSong `json:"data"`
		}
		if json.Unmarshal(pgBody, &pgResp) != nil || len(pgResp.Data) == 0 {
			break
		}
		appendSongs(pgResp.Data)
		nextPath = strings.TrimSpace(pgResp.Next)
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("apple amp empty")
	}
	name := strings.TrimSpace(plData.Attributes.Name)
	if name == "" {
		name = "Apple Music 歌单"
	}
	return &SourcePlaylist{
		Platform:    PlatformApple,
		SourceID:    pid,
		Name:        name,
		Creator:     strings.TrimSpace(plData.Attributes.CuratorName),
		CoverURL:    formatAppleArtwork(plData.Attributes.Artwork.URL),
		Description: strings.TrimSpace(plData.Attributes.Description.Standard),
		TotalCount:  max(plData.Attributes.TrackCount, len(tracks)),
		Tracks:      tracks,
	}, nil
}

func (p *Parser) fetchAppleViaHTML(ctx context.Context, country, pid string) (*SourcePlaylist, error) {
	ep := fmt.Sprintf("%s/%s/playlist/%s", strings.TrimRight(p.appleWebBase, "/"), url.PathEscape(country), url.PathEscape(pid))
	body, status, err := p.doHTTP(ctx, http.MethodGet, ep, nil, nil, 12<<20)
	if err != nil || status != http.StatusOK {
		return nil, fmt.Errorf("apple html http %d", status)
	}
	m := reAppleServerData.FindSubmatch(body)
	if len(m) < 2 {
		return nil, fmt.Errorf("apple html missing serialized-server-data")
	}

	type section struct {
		ItemKind string `json:"itemKind"`
		Items    []struct {
			ID            string `json:"id"`
			Title         string `json:"title"`
			ArtistName    string `json:"artistName"`
			Duration      int    `json:"duration"` // 毫秒
			TertiaryLinks []struct {
				Title string `json:"title"`
			} `json:"tertiaryLinks"`
			Artwork *struct {
				Dictionary struct {
					URL string `json:"url"`
				} `json:"dictionary"`
			} `json:"artwork"`
		} `json:"items"`
	}
	type pageEntry struct {
		Data struct {
			Sections []section `json:"sections"`
		} `json:"data"`
	}

	var entries []pageEntry
	rawJSON := strings.TrimSpace(string(m[1]))
	if strings.HasPrefix(rawJSON, "[") {
		_ = json.Unmarshal([]byte(rawJSON), &entries)
	} else {
		var wrapper struct {
			Data []pageEntry `json:"data"`
		}
		if json.Unmarshal([]byte(rawJSON), &wrapper) == nil {
			entries = wrapper.Data
		}
	}

	var (
		name   string
		cover  string
		tracks []SourceTrack
	)
	for _, entry := range entries {
		for _, sec := range entry.Data.Sections {
			switch sec.ItemKind {
			case "containerDetailHeaderLockup":
				if len(sec.Items) > 0 {
					if name == "" {
						name = strings.TrimSpace(sec.Items[0].Title)
					}
					if cover == "" && sec.Items[0].Artwork != nil {
						cover = formatAppleArtwork(sec.Items[0].Artwork.Dictionary.URL)
					}
				}
			case "trackLockup":
				for _, it := range sec.Items {
					t := strings.TrimSpace(it.Title)
					if t == "" {
						continue
					}
					album := ""
					if len(it.TertiaryLinks) > 0 {
						album = strings.TrimSpace(it.TertiaryLinks[0].Title)
					}
					dur := 0
					if it.Duration > 0 {
						dur = (it.Duration + 500) / 1000
					}
					tracks = append(tracks, SourceTrack{
						Index:       len(tracks),
						ID:          strings.TrimSpace(it.ID),
						Title:       t,
						Artist:      strings.TrimSpace(it.ArtistName),
						Album:       album,
						DurationSec: dur,
					})
				}
			}
		}
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("apple html empty")
	}
	if name == "" {
		name = "Apple Music 歌单"
	}
	return &SourcePlaylist{
		Platform:   PlatformApple,
		SourceID:   pid,
		Name:       name,
		CoverURL:   cover,
		TotalCount: len(tracks),
		Tracks:     tracks,
	}, nil
}

func formatAppleArtwork(tmpl string) string {
	tmpl = strings.TrimSpace(tmpl)
	if tmpl == "" {
		return ""
	}
	r := strings.NewReplacer("{w}", "600", "{h}", "600", "{c}", "bb", "{f}", "jpg")
	return normalizeHTTPSURL(r.Replace(tmpl))
}
