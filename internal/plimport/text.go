package plimport

import (
	"encoding/csv"
	"fmt"
	"io"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var (
	reLineNumberPrefix = regexp.MustCompile(`^\s*(?:\d{1,4}\s*[\.、\)\]]\s*|\(\d{1,4}\)\s*|（\d{1,4}）\s*)`)
	reDoubleSpaces     = regexp.MustCompile(`\s{2,}`)
	reExtInf           = regexp.MustCompile(`(?i)^#EXTINF:\s*(-?\d+(?:\.\d+)?)\s*,(.*)$`)
)

func looksLikeM3U(raw string) bool {
	upper := strings.ToUpper(raw)
	return strings.Contains(upper, "#EXTM3U") || strings.Contains(upper, "#EXTINF:")
}

func looksLikeCSV(raw string) bool {
	lines := nonEmptyLines(raw)
	if len(lines) < 2 {
		return false
	}
	header := strings.ToLower(lines[0])
	if !strings.Contains(header, ",") {
		return false
	}
	hasTitle := containsAny(header, "track name", "song name", "song", "title", "歌名", "歌曲名", "歌曲", "曲名")
	hasArtist := containsAny(header, "artist", "singer", "歌手", "艺人", "艺术家")
	return hasTitle && hasArtist
}

// ParseTextPlaylist 解析纯文本、M3U/M3U8 或 CSV（兼容 Exportify / Soundiiz / 洛雪导出）歌单内容。
func ParseTextPlaylist(raw string, opts ParseOptions) (*SourcePlaylist, error) {
	cleaned := strings.TrimPrefix(raw, "\uFEFF")
	cleaned = strings.ReplaceAll(cleaned, "\r\n", "\n")
	cleaned = strings.ReplaceAll(cleaned, "\r", "\n")
	if strings.TrimSpace(cleaned) == "" {
		return nil, fmt.Errorf("输入内容为空")
	}

	name := strings.TrimSpace(opts.DefaultName)
	if name == "" {
		name = "导入的歌单"
	}

	var tracks []SourceTrack
	switch {
	case looksLikeM3U(cleaned):
		tracks = parseM3UTracks(cleaned, opts.SwapArtistTitle)
	case looksLikeCSV(cleaned):
		tracks = parseCSVTracks(cleaned, opts.SwapArtistTitle)
	default:
		tracks = parsePlainTextTracks(cleaned, opts.SwapArtistTitle)
	}

	if len(tracks) == 0 {
		return nil, fmt.Errorf("未能从内容中解析出有效曲目，请检查格式（例如每行一首「歌名 - 歌手」）")
	}
	for i := range tracks {
		tracks[i].Index = i
	}
	return &SourcePlaylist{
		Platform:   PlatformText,
		Name:       name,
		TotalCount: len(tracks),
		Tracks:     tracks,
	}, nil
}

func parseM3UTracks(raw string, swap bool) []SourceTrack {
	lines := strings.Split(raw, "\n")
	var out []SourceTrack
	pendingDur := -1
	pendingDisplay := ""
	hasExtInf := false

	for _, rawLine := range lines {
		ln := strings.TrimSpace(rawLine)
		if ln == "" {
			continue
		}
		if strings.HasPrefix(ln, "#") {
			if m := reExtInf.FindStringSubmatch(ln); len(m) == 3 {
				if f, err := strconv.ParseFloat(strings.TrimSpace(m[1]), 64); err == nil && f > 0 {
					pendingDur = int(f + 0.5)
				} else {
					pendingDur = 0
				}
				pendingDisplay = strings.TrimSpace(m[2])
				hasExtInf = true
			}
			continue
		}

		// 媒体路径行：若上方有 #EXTINF 则优先使用 #EXTINF，否则回退文件名去后缀
		display := pendingDisplay
		dur := 0
		if hasExtInf {
			dur = max(0, pendingDur)
		}
		if display == "" {
			base := filepath.Base(strings.ReplaceAll(ln, "\\", "/"))
			ext := filepath.Ext(base)
			display = strings.TrimSuffix(base, ext)
		}
		// M3U 标准通常为 "歌手 - 歌名"，故默认按 artist-title 切分；swap 时翻转
		title, artist := splitTrackPair(display, !swap)
		if title != "" {
			out = append(out, SourceTrack{
				Title:       title,
				Artist:      artist,
				DurationSec: dur,
			})
		}
		pendingDur = -1
		pendingDisplay = ""
		hasExtInf = false
	}

	// 兼容仅粘贴 #EXTINF 片段未附文件路径的情况
	if hasExtInf && pendingDisplay != "" {
		title, artist := splitTrackPair(pendingDisplay, !swap)
		if title != "" {
			out = append(out, SourceTrack{
				Title:       title,
				Artist:      artist,
				DurationSec: max(0, pendingDur),
			})
		}
	}
	return out
}

func parseCSVTracks(raw string, swap bool) []SourceTrack {
	r := csv.NewReader(strings.NewReader(raw))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true

	header, err := r.Read()
	if err != nil || len(header) == 0 {
		return nil
	}
	titleCol, artistCol, albumCol, durCol := -1, -1, -1, -1
	durInMS := false
	for i, h := range header {
		k := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\uFEFF")))
		switch {
		case titleCol < 0 && containsAny(k, "track name", "song name", "song", "title", "name", "歌名", "歌曲名", "歌曲", "曲名"):
			if !strings.Contains(k, "artist") && !strings.Contains(k, "album") && !strings.Contains(k, "playlist") {
				titleCol = i
			}
		case artistCol < 0 && containsAny(k, "artist", "singer", "歌手", "艺人", "艺术家"):
			artistCol = i
		case albumCol < 0 && containsAny(k, "album", "专辑"):
			albumCol = i
		case durCol < 0 && containsAny(k, "duration", "length", "时长"):
			durCol = i
			if strings.Contains(k, "ms") || strings.Contains(k, "毫秒") {
				durInMS = true
			}
		}
	}
	if titleCol < 0 {
		titleCol = 0
	}

	var out []SourceTrack
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil || len(rec) == 0 {
			continue
		}
		col := func(idx int) string {
			if idx < 0 || idx >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[idx])
		}
		title := col(titleCol)
		artist := col(artistCol)
		album := col(albumCol)
		if swap && artist != "" {
			title, artist = artist, title
		}
		// Exportify 多歌手常以分号分隔（如 "Jay Chou;Fei Yu-ching"）
		artist = strings.ReplaceAll(artist, ";", " / ")
		if title == "" {
			continue
		}
		dur := parseDurationValue(col(durCol), durInMS)
		out = append(out, SourceTrack{
			Title:       title,
			Artist:      artist,
			Album:       album,
			DurationSec: dur,
		})
	}
	return out
}

func parsePlainTextTracks(raw string, swap bool) []SourceTrack {
	var out []SourceTrack
	for _, rawLine := range strings.Split(raw, "\n") {
		ln := strings.TrimSpace(rawLine)
		if ln == "" || strings.HasPrefix(ln, "#") || strings.HasPrefix(ln, "//") {
			continue
		}
		// 跳过单独一行 URL
		lower := strings.ToLower(ln)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			continue
		}
		ln = strings.TrimSpace(reLineNumberPrefix.ReplaceAllString(ln, ""))
		if ln == "" {
			continue
		}

		var title, artist, album string
		if strings.Contains(ln, "\t") {
			parts := compactSplit(strings.Split(ln, "\t"))
			if len(parts) >= 1 {
				title = parts[0]
			}
			if len(parts) >= 2 {
				artist = parts[1]
			}
			if len(parts) >= 3 {
				album = parts[2]
			}
			if swap && artist != "" {
				title, artist = artist, title
			}
		} else if parts := compactSplit(reDoubleSpaces.Split(ln, -1)); len(parts) >= 2 {
			// 洛雪导出默认格式：歌名  歌手  专辑
			title = parts[0]
			artist = parts[1]
			if len(parts) >= 3 {
				album = parts[2]
			}
			if swap && artist != "" {
				title, artist = artist, title
			}
		} else {
			// 普通纯文本默认按「歌名 - 歌手」解析；swap 为 true 时切换为「歌手 - 歌名」
			title, artist = splitTrackPair(ln, swap)
		}

		title = strings.TrimSpace(title)
		artist = strings.TrimSpace(artist)
		if title == "" {
			continue
		}
		out = append(out, SourceTrack{
			Title:  title,
			Artist: artist,
			Album:  strings.TrimSpace(album),
		})
	}
	return out
}

func splitTrackPair(line string, artistFirst bool) (title, artist string) {
	line = strings.TrimSpace(line)
	for _, sep := range []string{" - ", " — ", " – ", " － ", " | ", "｜", "-", "—", "–", "－"} {
		if idx := strings.Index(line, sep); idx > 0 {
			left := strings.TrimSpace(line[:idx])
			right := strings.TrimSpace(line[idx+len(sep):])
			if left != "" && right != "" {
				if artistFirst {
					return right, left
				}
				return left, right
			}
		}
	}
	return line, ""
}

func parseDurationValue(s string, inMS bool) int {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	if strings.Contains(s, ":") {
		parts := strings.Split(s, ":")
		total := 0
		for _, p := range parts {
			n, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil {
				return 0
			}
			total = total*60 + n
		}
		return total
	}
	v, err := strconv.Atoi(s)
	if err != nil || v <= 0 {
		return 0
	}
	if inMS || v > 36000 {
		return (v + 500) / 1000
	}
	return v
}

func compactSplit(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func nonEmptyLines(raw string) []string {
	var out []string
	for _, ln := range strings.Split(raw, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
