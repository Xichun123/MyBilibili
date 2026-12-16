package library

import (
	"regexp"
	"strings"
	"unicode"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/lyrics"
)

var reDedupTailNoise = regexp.MustCompile(`(?i)(?:^|\s+)(现场版?|纯享版?|完整版?|官方版?|高清版?|超清版?|无损版?|修复版?|歌词版?|原版|翻唱版?|翻唱|live|mv|pv|cover|hi-?res|flac|4k|1080p|60fps)(?:\s+|$)`)

// DuplicateKind 描述收藏单曲时命中的重复类型。
type DuplicateKind int

const (
	DuplicateNone      DuplicateKind = iota
	DuplicateSameVideo               // 同一视频/同一分 P
	DuplicateSameSong                // 跨 BV 号但清洗后的歌名一致
)

// DuplicateMatch 记录命中的已有曲目与重复类型。
type DuplicateMatch struct {
	Kind     DuplicateKind
	Existing bilibili.Track
}

// SameTrack 判断两条曲目记录是否指向同一段 B 站视频/分 P。
// 兼容列表项尚未解析 CID（CID == 0）与播放后已填充真实 CID 的单 P 匹配。
func SameTrack(a, b bilibili.Track) bool {
	ka, kb := strings.TrimSpace(a.Key()), strings.TrimSpace(b.Key())
	if ka != "" && ka == kb {
		return true
	}
	if a.BVID != "" && a.BVID == b.BVID {
		if a.CID > 0 && b.CID > 0 {
			return a.CID == b.CID
		}
		if a.TotalPages <= 1 && b.TotalPages <= 1 {
			return true
		}
	}
	return false
}

// FindDuplicateInTracks 在已有曲目列表中查找与 target 重复的曲目。
// 总是检测精确同视频重复；仅当 crossBVID 为 true 时启用跨 BV 号同歌匹配。
func FindDuplicateInTracks(target bilibili.Track, existing []bilibili.Track, extraNoise []string, crossBVID bool) DuplicateMatch {
	for _, item := range existing {
		if SameTrack(item, target) {
			return DuplicateMatch{Kind: DuplicateSameVideo, Existing: item}
		}
	}
	if !crossBVID {
		return DuplicateMatch{}
	}
	tSig := extractSongSignature(target, extraNoise)
	if tSig.song == "" {
		return DuplicateMatch{}
	}
	for _, item := range existing {
		eSig := extractSongSignature(item, extraNoise)
		if songSignatureMatch(tSig, eSig) {
			return DuplicateMatch{Kind: DuplicateSameSong, Existing: item}
		}
	}
	return DuplicateMatch{}
}

// FindDuplicateFavorite 检查 target 在「我喜欢」中是否存在重复项。
func (s *Store) FindDuplicateFavorite(target bilibili.Track, crossBVID bool) DuplicateMatch {
	s.mu.RLock()
	favs := append([]bilibili.Track(nil), s.state.Favorites...)
	noise := append([]string(nil), s.state.CustomNoiseWords...)
	s.mu.RUnlock()
	return FindDuplicateInTracks(target, favs, noise, crossBVID)
}

// FindDuplicateInPlaylist 检查 target 在指定本地歌单中是否存在重复项。
func (s *Store) FindDuplicateInPlaylist(playlistID string, target bilibili.Track, crossBVID bool) DuplicateMatch {
	s.mu.RLock()
	var tracks []bilibili.Track
	for _, pl := range s.state.Playlists {
		if pl.ID == playlistID {
			tracks = append([]bilibili.Track(nil), pl.Tracks...)
			break
		}
	}
	noise := append([]string(nil), s.state.CustomNoiseWords...)
	s.mu.RUnlock()
	if len(tracks) == 0 {
		return DuplicateMatch{}
	}
	return FindDuplicateInTracks(target, tracks, noise, crossBVID)
}

type songSignature struct {
	song           string
	artist         string
	explicitArtist bool // true 表示歌手线索来自视频标题而非 B 站 UP 主名
}

func extractSongSignature(tr bilibili.Track, extraNoise []string) songSignature {
	rawTitle := strings.TrimSpace(tr.DisplayTitle())
	if rawTitle == "" {
		return songSignature{}
	}
	song, artistHint := lyrics.CleanTitle(rawTitle, tr.Artist, extraNoise)
	song = stripDedupVersionNoise(song)
	normSong := normalizeDedupToken(song)
	if normSong == "" {
		normSong = normalizeDedupToken(rawTitle)
	}
	normArtist := normalizeDedupToken(artistHint)
	normUploader := normalizeDedupToken(tr.Artist)
	explicitArtist := normArtist != "" && normArtist != normUploader
	return songSignature{
		song:           normSong,
		artist:         normArtist,
		explicitArtist: explicitArtist,
	}
}

func songSignatureMatch(a, b songSignature) bool {
	if a.song == "" || b.song == "" {
		return false
	}

	// 兼容「歌手 - 歌名」与「歌名 - 歌手」书写顺序相反的标题。
	if a.artist != "" && b.artist != "" && a.song == b.artist && a.artist == b.song {
		return true
	}

	if a.song != b.song {
		return false
	}

	// 单字歌名（如「光」「风」）容易撞名，仅当歌手信息也能吻合时视为同歌。
	if len([]rune(a.song)) < 2 {
		return a.artist != "" && b.artist != "" && artistsCompatible(a.artist, b.artist)
	}

	// 若双方标题均明确写出了不同原唱歌手（非搬运 UP 主名），不误判为同一首歌。
	if a.explicitArtist && b.explicitArtist && !artistsCompatible(a.artist, b.artist) {
		return false
	}
	return true
}

func artistsCompatible(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	return a == b || strings.Contains(a, b) || strings.Contains(b, a)
}

func stripDedupVersionNoise(s string) string {
	cur := strings.TrimSpace(s)
	for range 3 {
		next := strings.TrimSpace(reDedupTailNoise.ReplaceAllString(cur, " "))
		if next == "" || next == cur {
			break
		}
		cur = next
	}
	return cur
}

// normalizeDedupToken 将歌名/歌手名标准化为小写紧凑字符序列，移除空白、标点与全角差异。
func normalizeDedupToken(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.TrimSpace(s) {
		// 全角 ASCII（！..～）转半角
		if r >= 0xFF01 && r <= 0xFF5E {
			r -= 0xFEE0
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}
