package plimport

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var (
	reKuwoPathID   = regexp.MustCompile(`(?i)/playlist_detail/(\d+)`)
	reKuwoQueryID  = regexp.MustCompile(`(?i)[?&](?:pid|id)=(\d+)`)
	reKuwoTitle    = regexp.MustCompile(`(?is)<[^>]*class="[^"]*titleCenter[^"]*"[^>]*>(.*?)</`)
	reKuwoOGTitle  = regexp.MustCompile(`(?i)<meta[^>]+property=["']og:title["'][^>]+content=["']([^"']+)["']`)
	reKuwoSingBox  = regexp.MustCompile(`(?is)<li\b[^>]*class="[^"]*singBox[^"]*"[^>]*>(.*?)</li>`)
	reKuwoMidAttr  = regexp.MustCompile(`(?i)\bmid=["']?(\d+)["']?`)
	reKuwoSongName = regexp.MustCompile(`(?is)class="[^"]*singTexUp2[^"]*"[^>]*>(.*?)</`)
	reKuwoArtist   = regexp.MustCompile(`(?is)class="[^"]*singName[^"]*"[^>]*>(.*?)</`)
	reStripTags    = regexp.MustCompile(`<[^>]+>`)
)

func extractKuwoPlaylistID(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err == nil {
		for _, k := range []string{"pid", "id"} {
			if id := strings.TrimSpace(u.Query().Get(k)); id != "" && rePureDigits.MatchString(id) {
				return id
			}
		}
		if m := reKuwoPathID.FindStringSubmatch(u.Path); len(m) == 2 {
			return m[1]
		}
	}
	if m := reKuwoPathID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	if m := reKuwoQueryID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (p *Parser) parseKuwoURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	id := extractKuwoPlaylistID(rawURL)
	if id == "" {
		return nil, fmt.Errorf("未从酷我链接中识别到歌单 ID，请确认粘贴的是歌单分享链接")
	}
	return p.parseKuwoByID(ctx, id)
}

func (p *Parser) parseKuwoByID(ctx context.Context, pid string) (*SourcePlaylist, error) {
	pid = strings.TrimSpace(pid)
	if pid == "" {
		return nil, fmt.Errorf("酷我歌单 ID 不能为空")
	}

	// 并发拉取首屏 H5 歌单与 nplserver 元数据（封面/创建者/总数）
	type metaResult struct {
		title   string
		cover   string
		creator string
		total   int
		tracks  []SourceTrack
	}
	metaCh := make(chan metaResult, 1)
	go func() {
		metaCh <- p.fetchKuwoNPLMeta(ctx, pid)
	}()

	webBase := strings.TrimRight(p.kuwoWebBaseURL, "/")
	firstURL := webBase + "/newh5/playlist/content?pid=" + url.QueryEscape(pid)
	body, status, err := p.doHTTP(ctx, http.MethodGet, firstURL, nil, map[string]string{
		"User-Agent": mobileUA,
		"Referer":    "https://www.kuwo.cn/",
	}, 8<<20)

	var (
		tracks []SourceTrack
		seen   = make(map[string]struct{})
		title  string
	)
	if err == nil && status == http.StatusOK {
		pageHTML := string(body)
		if m := reKuwoTitle.FindStringSubmatch(pageHTML); len(m) == 2 {
			title = cleanHTMLText(m[1])
		}
		if title == "" {
			if m := reKuwoOGTitle.FindStringSubmatch(pageHTML); len(m) == 2 {
				title = cleanHTMLText(m[1])
			}
		}
		firstBatch := parseKuwoHTMLRows(pageHTML)
		for _, tr := range firstBatch {
			key := kuwoDedupKey(tr)
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			tr.Index = len(tracks)
			tracks = append(tracks, tr)
		}

		// 若首屏达到 30 首则通过 playlistByPage 继续分页拉取全部
		if len(firstBatch) >= 30 {
			for pn := 1; pn <= 40; pn++ {
				nextURL := fmt.Sprintf("%s/newh5/playlist/playlistByPage?id=%s&pn=%d&rn=30", webBase, url.QueryEscape(pid), pn)
				pgBody, pgSt, pgErr := p.doHTTP(ctx, http.MethodGet, nextURL, nil, map[string]string{
					"User-Agent": mobileUA,
					"Referer":    firstURL,
				}, 4<<20)
				if pgErr != nil || pgSt != http.StatusOK {
					break
				}
				rows := parseKuwoHTMLRows(string(pgBody))
				if len(rows) == 0 {
					break
				}
				added := 0
				for _, tr := range rows {
					key := kuwoDedupKey(tr)
					if _, dup := seen[key]; dup {
						continue
					}
					seen[key] = struct{}{}
					tr.Index = len(tracks)
					tracks = append(tracks, tr)
					added++
				}
				if added == 0 || len(rows) < 30 {
					break
				}
			}
		}
	}

	meta := <-metaCh
	if title == "" {
		title = meta.title
	}
	if len(tracks) == 0 && len(meta.tracks) > 0 {
		tracks = meta.tracks
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("未读取到酷我音乐歌单曲目，请检查链接或确认歌单已公开")
	}
	if title == "" {
		title = "酷我歌单 " + pid
	}
	total := max(meta.total, len(tracks))
	return &SourcePlaylist{
		Platform:   PlatformKuwo,
		SourceID:   pid,
		Name:       title,
		Creator:    meta.creator,
		CoverURL:   meta.cover,
		TotalCount: total,
		Tracks:     tracks,
	}, nil
}

func (p *Parser) fetchKuwoNPLMeta(ctx context.Context, pid string) (out struct {
	title   string
	cover   string
	creator string
	total   int
	tracks  []SourceTrack
}) {
	ep := fmt.Sprintf("%s/pl.svc?op=getlistinfo&pid=%s&pn=0&rn=1000&encode=utf-8&keyset=pl2012&identity=kuwo&ttime=2006012011",
		strings.TrimRight(p.kuwoNPLBaseURL, "/"), url.QueryEscape(pid))
	body, st, err := p.doHTTP(ctx, http.MethodGet, ep, nil, nil, 4<<20)
	if err != nil || st != http.StatusOK {
		return out
	}
	var resp struct {
		Title     string `json:"title"`
		Pic       string `json:"pic"`
		UName     string `json:"uname"`
		Total     int    `json:"total"`
		MusicList []struct {
			ID     string `json:"id"`
			Name   string `json:"name"`
			Artist string `json:"artist"`
			Album  string `json:"album"`
		} `json:"musiclist"`
	}
	if json.Unmarshal(body, &resp) != nil {
		return out
	}
	out.title = html.UnescapeString(strings.TrimSpace(resp.Title))
	out.cover = normalizeHTTPSURL(resp.Pic)
	out.creator = html.UnescapeString(strings.TrimSpace(resp.UName))
	out.total = resp.Total
	for i, m := range resp.MusicList {
		t := html.UnescapeString(strings.TrimSpace(m.Name))
		if t == "" {
			continue
		}
		out.tracks = append(out.tracks, SourceTrack{
			Index:  i,
			ID:     strings.TrimSpace(m.ID),
			Title:  t,
			Artist: strings.ReplaceAll(html.UnescapeString(strings.TrimSpace(m.Artist)), "&", " / "),
			Album:  html.UnescapeString(strings.TrimSpace(m.Album)),
		})
	}
	return out
}

func parseKuwoHTMLRows(fragment string) []SourceTrack {
	matches := reKuwoSingBox.FindAllStringSubmatch(fragment, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make([]SourceTrack, 0, len(matches))
	for _, m := range matches {
		fullTag := m[0]
		inner := m[1]
		var id, song, artist string
		if mm := reKuwoMidAttr.FindStringSubmatch(fullTag); len(mm) == 2 {
			id = mm[1]
		}
		if sm := reKuwoSongName.FindStringSubmatch(inner); len(sm) == 2 {
			song = cleanHTMLText(sm[1])
		}
		if am := reKuwoArtist.FindStringSubmatch(inner); len(am) == 2 {
			artist = cleanHTMLText(am[1])
		}
		if song == "" {
			continue
		}
		// H5 页面 .singName 常为 "歌手-专辑" 或 "歌手-歌名"，去掉尾缀
		if song != "" && strings.HasSuffix(artist, "-"+song) {
			artist = strings.TrimSpace(strings.TrimSuffix(artist, "-"+song))
		} else if idx := strings.Index(artist, "-"); idx > 0 {
			artist = strings.TrimSpace(artist[:idx])
		}
		artist = strings.ReplaceAll(artist, "&", " / ")
		out = append(out, SourceTrack{
			ID:     id,
			Title:  song,
			Artist: artist,
		})
	}
	return out
}

func kuwoDedupKey(tr SourceTrack) string {
	if tr.ID != "" {
		return tr.ID
	}
	return tr.Title + "\x00" + tr.Artist
}

func cleanHTMLText(s string) string {
	s = reStripTags.ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}
