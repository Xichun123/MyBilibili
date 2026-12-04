package library

import (
	"maps"
	"sort"
	"time"

	"mybilibili/internal/bilibili"
)

// SyncPayload 是通过 WebDAV 在多端同步的可移植曲库快照。
// 明确不包含 B 站登录 Cookie、WebDAV 密码以及界面主题/音量/桌面歌词等设备本地偏好。
type SyncPayload struct {
	UpdatedAt          time.Time            `json:"updated_at"`
	Favorites          []bilibili.Track     `json:"favorites"`
	FavoriteUpdated    map[string]time.Time `json:"favorite_updated,omitempty"`
	FavoriteRemoved    map[string]time.Time `json:"favorite_removed,omitempty"`
	Playlists          []Playlist           `json:"playlists"`
	DeletedPlaylists   map[string]time.Time `json:"deleted_playlists,omitempty"`
	History            []bilibili.Track     `json:"history"`
	LyricOffsets       map[string]float64   `json:"lyric_offsets,omitempty"`
	LyricOffsetUpdated map[string]time.Time `json:"lyric_offset_updated,omitempty"`
	CustomNoiseWords   []string             `json:"custom_noise_words,omitempty"`
}

// ExportSyncPayload 导出当前本地曲库快照，准备上传或与云端合并。
func (s *Store) ExportSyncPayload() SyncPayload {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.exportSyncLocked()
}

func (s *Store) exportSyncLocked() SyncPayload {
	pls := make([]Playlist, len(s.state.Playlists))
	for i, pl := range s.state.Playlists {
		pl.Tracks = append([]bilibili.Track(nil), pl.Tracks...)
		pls[i] = pl
	}
	updatedAt := s.state.LibraryUpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	return SyncPayload{
		UpdatedAt:          updatedAt,
		Favorites:          append([]bilibili.Track(nil), s.state.Favorites...),
		FavoriteUpdated:    cloneTimeMap(s.state.FavoriteUpdated),
		FavoriteRemoved:    cloneTimeMap(s.state.FavoriteRemoved),
		Playlists:          pls,
		DeletedPlaylists:   cloneTimeMap(s.state.DeletedPlaylists),
		History:            append([]bilibili.Track(nil), s.state.History...),
		LyricOffsets:       cloneFloatMap(s.state.LyricOffsets),
		LyricOffsetUpdated: cloneTimeMap(s.state.LyricOffsetUpdated),
		CustomNoiseWords:   append([]string(nil), s.state.CustomNoiseWords...),
	}
}

// ApplySyncPayload 将指定快照直接写入本地曲库（用于强制从云端恢复或合并回写；不会触发自动同步回调）。
func (s *Store) ApplySyncPayload(p SyncPayload) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applySyncLocked(p)
	return s.saveLocked()
}

// MergeAndApplyRemote 将云端快照与本地曲库智能合并后落盘，并返回合并后的最新快照用于回传云端。
func (s *Store) MergeAndApplyRemote(remote SyncPayload) (SyncPayload, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	local := s.exportSyncLocked()
	merged := MergeSyncPayloads(local, remote)
	s.applySyncLocked(merged)
	if err := s.saveLocked(); err != nil {
		return SyncPayload{}, err
	}
	return merged, nil
}

func (s *Store) applySyncLocked(p SyncPayload) {
	s.ensureMapsLocked()
	s.state.Favorites = append([]bilibili.Track(nil), p.Favorites...)
	s.state.FavoriteUpdated = cloneTimeMap(p.FavoriteUpdated)
	s.state.FavoriteRemoved = cloneTimeMap(p.FavoriteRemoved)

	pls := make([]Playlist, len(p.Playlists))
	for i, pl := range p.Playlists {
		pl.Tracks = append([]bilibili.Track(nil), pl.Tracks...)
		pls[i] = pl
	}
	s.state.Playlists = pls
	s.state.DeletedPlaylists = cloneTimeMap(p.DeletedPlaylists)

	hist := append([]bilibili.Track(nil), p.History...)
	if len(hist) > 100 {
		hist = hist[:100]
	}
	s.state.History = hist

	s.state.LyricOffsets = cloneFloatMap(p.LyricOffsets)
	s.state.LyricOffsetUpdated = cloneTimeMap(p.LyricOffsetUpdated)
	s.state.CustomNoiseWords = append([]string(nil), p.CustomNoiseWords...)
	if !p.UpdatedAt.IsZero() {
		s.state.LibraryUpdatedAt = p.UpdatedAt.UTC()
	} else {
		s.state.LibraryUpdatedAt = time.Now().UTC()
	}
}

// MergeSyncPayloads 对本地与云端两份曲库快照做确定性双向合并：
// - 我喜欢的音乐：按 LWW-Element-Set 合并，双端各自新喜欢的歌全部保留，较新的取消喜欢生效；
// - 本地歌单：按歌单 ID 匹配，保留较新版本并尊重更新的删除墓碑；
// - 歌词偏移：按单曲维度以较新修改为准；
// - 最近播放：按较新顺序去重合并（最多 100 条）。
func MergeSyncPayloads(local, remote SyncPayload) SyncPayload {
	out := SyncPayload{
		UpdatedAt:          time.Now().UTC(),
		FavoriteUpdated:    mergeMaxTimeMaps(local.FavoriteUpdated, remote.FavoriteUpdated),
		FavoriteRemoved:    mergeMaxTimeMaps(local.FavoriteRemoved, remote.FavoriteRemoved),
		DeletedPlaylists:   mergeMaxTimeMaps(local.DeletedPlaylists, remote.DeletedPlaylists),
		LyricOffsets:       make(map[string]float64),
		LyricOffsetUpdated: make(map[string]time.Time),
	}

	// 1. 合并「我喜欢的音乐」
	type favEntry struct {
		track   bilibili.Track
		addedAt time.Time
		order   int
	}
	favMap := make(map[string]favEntry)
	orderSeq := 0
	ingestFav := func(tracks []bilibili.Track, upd map[string]time.Time, fallback time.Time) {
		for _, tr := range tracks {
			k := tr.Key()
			if k == "" {
				continue
			}
			ts := upd[k]
			if ts.IsZero() {
				ts = fallback
			}
			prev, ok := favMap[k]
			if !ok || ts.After(prev.addedAt) {
				favMap[k] = favEntry{track: tr, addedAt: ts, order: orderSeq}
				orderSeq++
			}
		}
	}
	ingestFav(local.Favorites, local.FavoriteUpdated, local.UpdatedAt)
	ingestFav(remote.Favorites, remote.FavoriteUpdated, remote.UpdatedAt)

	keptFavs := make([]favEntry, 0, len(favMap))
	for k, e := range favMap {
		if !e.addedAt.IsZero() && e.addedAt.After(out.FavoriteUpdated[k]) {
			out.FavoriteUpdated[k] = e.addedAt
		}
		remAt := out.FavoriteRemoved[k]
		if !remAt.IsZero() && remAt.After(e.addedAt) {
			continue
		}
		keptFavs = append(keptFavs, e)
	}
	sort.SliceStable(keptFavs, func(i, j int) bool {
		if !keptFavs[i].addedAt.Equal(keptFavs[j].addedAt) {
			return keptFavs[i].addedAt.After(keptFavs[j].addedAt)
		}
		return keptFavs[i].order < keptFavs[j].order
	})
	out.Favorites = make([]bilibili.Track, 0, len(keptFavs))
	for _, e := range keptFavs {
		out.Favorites = append(out.Favorites, e.track)
	}

	// 2. 合并本地歌单
	localPls := make(map[string]Playlist, len(local.Playlists))
	for _, pl := range local.Playlists {
		localPls[pl.ID] = pl
	}
	remotePls := make(map[string]Playlist, len(remote.Playlists))
	for _, pl := range remote.Playlists {
		remotePls[pl.ID] = pl
	}
	allIDs := make(map[string]struct{}, len(localPls)+len(remotePls))
	for id := range localPls {
		allIDs[id] = struct{}{}
	}
	for id := range remotePls {
		allIDs[id] = struct{}{}
	}

	mergedPls := make([]Playlist, 0, len(allIDs))
	for id := range allIDs {
		lp, hasL := localPls[id]
		rp, hasR := remotePls[id]
		var chosen Playlist
		switch {
		case hasL && !hasR:
			chosen = lp
		case !hasL && hasR:
			chosen = rp
		default:
			lt := playlistTimestamp(lp, local.UpdatedAt)
			rt := playlistTimestamp(rp, remote.UpdatedAt)
			switch {
			case rt.After(lt):
				chosen = rp
			case lt.After(rt):
				chosen = lp
			default:
				// 时间戳一致时，做曲目并集避免丢失任何一端刚加的歌
				chosen = lp
				chosen.Tracks = unionTracks(lp.Tracks, rp.Tracks)
			}
		}
		plTime := playlistTimestamp(chosen, out.UpdatedAt)
		if delAt, deleted := out.DeletedPlaylists[id]; deleted && delAt.After(plTime) {
			continue
		}
		chosen.Tracks = append([]bilibili.Track(nil), chosen.Tracks...)
		mergedPls = append(mergedPls, chosen)
	}
	sort.SliceStable(mergedPls, func(i, j int) bool {
		if !mergedPls[i].CreatedAt.Equal(mergedPls[j].CreatedAt) {
			return mergedPls[i].CreatedAt.Before(mergedPls[j].CreatedAt)
		}
		return mergedPls[i].ID < mergedPls[j].ID
	})
	out.Playlists = mergedPls

	// 3. 合并最近播放（较新的一端优先排前，去重并限制 100 条）
	firstHist, secondHist := local.History, remote.History
	if remote.UpdatedAt.After(local.UpdatedAt) {
		firstHist, secondHist = remote.History, local.History
	}
	hist := unionTracks(firstHist, secondHist)
	if len(hist) > 100 {
		hist = hist[:100]
	}
	out.History = hist

	// 4. 合并单曲歌词时间轴偏移
	offsetKeys := make(map[string]struct{})
	for k := range local.LyricOffsets {
		offsetKeys[k] = struct{}{}
	}
	for k := range local.LyricOffsetUpdated {
		offsetKeys[k] = struct{}{}
	}
	for k := range remote.LyricOffsets {
		offsetKeys[k] = struct{}{}
	}
	for k := range remote.LyricOffsetUpdated {
		offsetKeys[k] = struct{}{}
	}
	for k := range offsetKeys {
		lt := local.LyricOffsetUpdated[k]
		if lt.IsZero() {
			if _, ok := local.LyricOffsets[k]; ok {
				lt = local.UpdatedAt
			}
		}
		rt := remote.LyricOffsetUpdated[k]
		if rt.IsZero() {
			if _, ok := remote.LyricOffsets[k]; ok {
				rt = remote.UpdatedAt
			}
		}
		if rt.After(lt) {
			out.LyricOffsetUpdated[k] = rt
			if v, ok := remote.LyricOffsets[k]; ok && v != 0 {
				out.LyricOffsets[k] = v
			}
		} else {
			if !lt.IsZero() {
				out.LyricOffsetUpdated[k] = lt
			}
			if v, ok := local.LyricOffsets[k]; ok && v != 0 {
				out.LyricOffsets[k] = v
			}
		}
	}

	// 5. 合并自定义清洗噪声词
	seenWords := make(map[string]struct{})
	for _, w := range append(append([]string(nil), local.CustomNoiseWords...), remote.CustomNoiseWords...) {
		if w == "" {
			continue
		}
		if _, ok := seenWords[w]; ok {
			continue
		}
		seenWords[w] = struct{}{}
		out.CustomNoiseWords = append(out.CustomNoiseWords, w)
	}

	return out
}

func playlistTimestamp(pl Playlist, fallback time.Time) time.Time {
	if !pl.UpdatedAt.IsZero() {
		return pl.UpdatedAt
	}
	if !pl.CreatedAt.IsZero() {
		return pl.CreatedAt
	}
	return fallback
}

func unionTracks(a, b []bilibili.Track) []bilibili.Track {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]bilibili.Track, 0, len(a)+len(b))
	for _, list := range [][]bilibili.Track{a, b} {
		for _, tr := range list {
			k := tr.Key()
			if k == "" {
				continue
			}
			if _, ok := seen[k]; ok {
				continue
			}
			seen[k] = struct{}{}
			out = append(out, tr)
		}
	}
	return out
}

func cloneTimeMap(in map[string]time.Time) map[string]time.Time {
	out := make(map[string]time.Time, len(in))
	maps.Copy(out, in)
	return out
}

func cloneFloatMap(in map[string]float64) map[string]float64 {
	out := make(map[string]float64, len(in))
	maps.Copy(out, in)
	return out
}

func mergeMaxTimeMaps(a, b map[string]time.Time) map[string]time.Time {
	out := cloneTimeMap(a)
	for k, t := range b {
		if t.After(out[k]) {
			out[k] = t
		}
	}
	return out
}
