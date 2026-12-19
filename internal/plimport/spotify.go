package plimport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

const spotifyFetchPlaylistHash = "a65e12194ed5fc443a1cdebed5fabe33ca5b07b987185d63c72483867ad13cb4"

var (
	reSpotifyPlaylistID = regexp.MustCompile(`(?i)/playlist/([A-Za-z0-9]{16,32})`)
	reNextDataScript    = regexp.MustCompile(`(?is)<script[^>]+id=["']__NEXT_DATA__["'][^>]*>(.*?)</script>`)
)

func extractSpotifyPlaylistID(rawURL string) string {
	if m := reSpotifyPlaylistID.FindStringSubmatch(rawURL); len(m) == 2 {
		return m[1]
	}
	return ""
}

func (p *Parser) parseSpotifyURL(ctx context.Context, rawURL string) (*SourcePlaylist, error) {
	pid := extractSpotifyPlaylistID(rawURL)
	if pid == "" {
		return nil, fmt.Errorf("未从 Spotify 链接中识别到歌单 ID，请确认粘贴的是公开歌单链接")
	}
	return p.parseSpotifyByID(ctx, pid)
}

func (p *Parser) parseSpotifyByID(ctx context.Context, pid string) (*SourcePlaylist, error) {
	embedURL := strings.TrimRight(p.spotifyEmbedBase, "/") + "/embed/playlist/" + url.PathEscape(pid)
	body, status, err := p.doHTTP(ctx, http.MethodGet, embedURL, nil, map[string]string{
		"Accept": "text/html,application/xhtml+xml",
	}, 12<<20)
	if err != nil {
		return nil, fmt.Errorf("请求 Spotify 歌单失败（可能需要代理访问）：%w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("无法读取 Spotify 歌单（HTTP %d），请确认歌单为公开状态或改用 CSV 导出导入", status)
	}

	m := reNextDataScript.FindSubmatch(body)
	if len(m) < 2 {
		return nil, fmt.Errorf("未从 Spotify 页面提取到歌单数据，建议通过 Exportify 导出 CSV 后导入")
	}

	var nextData struct {
		Props struct {
			PageProps struct {
				State struct {
					Settings struct {
						Session struct {
							AccessToken string `json:"accessToken"`
						} `json:"session"`
					} `json:"settings"`
					Data struct {
						Entity struct {
							Name     string `json:"name"`
							Subtitle string `json:"subtitle"`
							CoverArt struct {
								Sources []struct {
									URL string `json:"url"`
								} `json:"sources"`
							} `json:"coverArt"`
							TrackList []struct {
								URI      string `json:"uri"`
								Title    string `json:"title"`
								Subtitle string `json:"subtitle"`
								Duration int    `json:"duration"` // 毫秒
							} `json:"trackList"`
						} `json:"entity"`
					} `json:"data"`
				} `json:"state"`
			} `json:"pageProps"`
		} `json:"props"`
	}
	if err := json.Unmarshal(m[1], &nextData); err != nil {
		return nil, fmt.Errorf("解析 Spotify 页面数据失败：%w", err)
	}

	st := nextData.Props.PageProps.State
	token := strings.TrimSpace(st.Settings.Session.AccessToken)
	ent := st.Data.Entity

	// 优先通过匿名 Pathfinder GraphQL 分页拉取完整歌单（突破 embed 100 首截断并拿到完整专辑名）
	if token != "" {
		if full, err := p.fetchSpotifyPathfinder(ctx, pid, token); err == nil && full != nil && len(full.Tracks) > 0 {
			return full, nil
		}
	}

	// 自动降级至 embed 内嵌曲目（最多 100 首）
	tracks := make([]SourceTrack, 0, len(ent.TrackList))
	for _, it := range ent.TrackList {
		title := strings.TrimSpace(it.Title)
		if title == "" {
			continue
		}
		dur := 0
		if it.Duration > 0 {
			dur = (it.Duration + 500) / 1000
		}
		tracks = append(tracks, SourceTrack{
			Index:       len(tracks),
			ID:          strings.TrimPrefix(strings.TrimSpace(it.URI), "spotify:track:"),
			Title:       title,
			Artist:      strings.ReplaceAll(strings.TrimSpace(it.Subtitle), ", ", " / "),
			DurationSec: dur,
		})
	}
	if len(tracks) == 0 {
		return nil, fmt.Errorf("Spotify 歌单内没有可公开读取的曲目，请确认歌单已设为公开")
	}

	cover := ""
	if len(ent.CoverArt.Sources) > 0 {
		cover = normalizeHTTPSURL(ent.CoverArt.Sources[0].URL)
	}
	name := strings.TrimSpace(ent.Name)
	if name == "" {
		name = "Spotify 歌单"
	}
	out := &SourcePlaylist{
		Platform:   PlatformSpotify,
		SourceID:   pid,
		Name:       name,
		Creator:    strings.TrimSpace(ent.Subtitle),
		CoverURL:   cover,
		TotalCount: len(tracks),
		Tracks:     tracks,
	}
	if len(tracks) >= 100 {
		out.Truncated = true
		out.Warning = "Spotify 预览通道最多返回前 100 首；超大歌单可用 Exportify 导出 CSV 后导入"
	}
	return out, nil
}

func (p *Parser) fetchSpotifyPathfinder(ctx context.Context, pid, token string) (*SourcePlaylist, error) {
	const pageSize = 100
	const maxPages = 20
	var (
		tracks     []SourceTrack
		title      string
		desc       string
		creator    string
		cover      string
		totalCount int
	)

	extJSON, _ := json.Marshal(map[string]any{
		"persistedQuery": map[string]any{
			"version":    1,
			"sha256Hash": spotifyFetchPlaylistHash,
		},
	})

	for offset := 0; offset < maxPages*pageSize; offset += pageSize {
		varsJSON, _ := json.Marshal(map[string]any{
			"uri":                       "spotify:playlist:" + pid,
			"offset":                    offset,
			"limit":                     pageSize,
			"enableWatchFeedEntrypoint": false,
		})
		q := url.Values{}
		q.Set("operationName", "fetchPlaylist")
		q.Set("variables", string(varsJSON))
		q.Set("extensions", string(extJSON))

		ep := p.spotifyPartnerURL + "?" + q.Encode()
		body, status, err := p.doHTTP(ctx, http.MethodGet, ep, nil, map[string]string{
			"Authorization": "Bearer " + token,
			"Accept":        "application/json",
		}, 12<<20)
		if err != nil || status != http.StatusOK {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("spotify pathfinder status=%d", status)
		}

		var resp struct {
			Data struct {
				PlaylistV2 *struct {
					Name        string `json:"name"`
					Description string `json:"description"`
					OwnerV2     struct {
						Data struct {
							Name string `json:"name"`
						} `json:"data"`
					} `json:"ownerV2"`
					Images struct {
						Items []struct {
							Sources []struct {
								URL string `json:"url"`
							} `json:"sources"`
						} `json:"items"`
					} `json:"images"`
					Content struct {
						TotalCount int `json:"totalCount"`
						Items      []struct {
							ItemV2 struct {
								Data struct {
									TypeName string `json:"__typename"`
									URI      string `json:"uri"`
									Name     string `json:"name"`
									Artists  struct {
										Items []struct {
											Profile struct {
												Name string `json:"name"`
											} `json:"profile"`
										} `json:"items"`
									} `json:"artists"`
									AlbumOfTrack struct {
										Name     string `json:"name"`
										CoverArt struct {
											Sources []struct {
												URL string `json:"url"`
											} `json:"sources"`
										} `json:"coverArt"`
									} `json:"albumOfTrack"`
									TrackDuration struct {
										TotalMilliseconds int `json:"totalMilliseconds"`
									} `json:"trackDuration"`
								} `json:"data"`
							} `json:"itemV2"`
						} `json:"items"`
					} `json:"content"`
				} `json:"playlistV2"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &resp); err != nil || resp.Data.PlaylistV2 == nil {
			if len(tracks) > 0 {
				break
			}
			return nil, fmt.Errorf("spotify pathfinder decode err")
		}
		pv := resp.Data.PlaylistV2
		if offset == 0 {
			title = strings.TrimSpace(pv.Name)
			desc = strings.TrimSpace(pv.Description)
			creator = strings.TrimSpace(pv.OwnerV2.Data.Name)
			totalCount = pv.Content.TotalCount
			if len(pv.Images.Items) > 0 && len(pv.Images.Items[0].Sources) > 0 {
				cover = normalizeHTTPSURL(pv.Images.Items[0].Sources[0].URL)
			}
		}

		items := pv.Content.Items
		if len(items) == 0 {
			break
		}
		for _, item := range items {
			d := item.ItemV2.Data
			if d.TypeName != "" && d.TypeName != "Track" {
				continue
			}
			name := strings.TrimSpace(d.Name)
			if name == "" {
				continue
			}
			artists := make([]string, 0, len(d.Artists.Items))
			for _, a := range d.Artists.Items {
				if n := strings.TrimSpace(a.Profile.Name); n != "" {
					artists = append(artists, n)
				}
			}
			trCover := ""
			if len(d.AlbumOfTrack.CoverArt.Sources) > 0 {
				trCover = normalizeHTTPSURL(d.AlbumOfTrack.CoverArt.Sources[0].URL)
			}
			dur := 0
			if d.TrackDuration.TotalMilliseconds > 0 {
				dur = (d.TrackDuration.TotalMilliseconds + 500) / 1000
			}
			tracks = append(tracks, SourceTrack{
				Index:       len(tracks),
				ID:          strings.TrimPrefix(strings.TrimSpace(d.URI), "spotify:track:"),
				Title:       name,
				Artist:      strings.Join(artists, " / "),
				Album:       strings.TrimSpace(d.AlbumOfTrack.Name),
				DurationSec: dur,
				CoverURL:    trCover,
			})
		}
		if totalCount > 0 && offset+len(items) >= totalCount {
			break
		}
		if len(items) < pageSize {
			break
		}
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("spotify pathfinder empty")
	}
	if title == "" {
		title = "Spotify 歌单"
	}
	out := &SourcePlaylist{
		Platform:    PlatformSpotify,
		SourceID:    pid,
		Name:        title,
		Creator:     creator,
		CoverURL:    cover,
		Description: desc,
		TotalCount:  max(totalCount, len(tracks)),
		Tracks:      tracks,
	}
	if totalCount > len(tracks) {
		out.Truncated = true
		out.Warning = fmt.Sprintf("歌单共 %d 首，单次已拉取前 %d 首", totalCount, len(tracks))
	}
	return out, nil
}
