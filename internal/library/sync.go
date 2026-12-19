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
	HistoryUpdated     map[string]time.Time `json:"history_updated,omitempty"`
	LyricOffsets          map[string]float64        `json:"lyric_offsets,omitempty"`
	LyricOffsetUpdated    map[string]time.Time      `json:"lyric_offset_updated,omitempty"`
	NetEaseBindings       map[string]NetEaseBinding    `json:"netease_bindings,omitempty"`
	NetEaseBindingUpdated map[string]time.Time         `json:"netease_binding_updated,omitempty"`
	TrackMetaOverrides    map[string]TrackMetaOverride `json:"track_meta_overrides,omitempty"`
	TrackMetaUpdated      map[string]time.Time         `json:"track_meta_updated,omitempty"`
	CustomNoiseWords      []string                     `json:"custom_noise_words,omitempty"`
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
		pls[i] = clonePlaylist(pl)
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
		HistoryUpdated:     cloneTimeMap(s.state.HistoryUpdated),
		LyricOffsets:          cloneFloatMap(s.state.LyricOffsets),
		LyricOffsetUpdated:    cloneTimeMap(s.state.LyricOffsetUpdated),
		NetEaseBindings:       cloneBindingMap(s.state.NetEaseBindings),
		NetEaseBindingUpdated: cloneTimeMap(s.state.NetEaseBindingUpdated),
		TrackMetaOverrides:    cloneTrackMetaMap(s.state.TrackMetaOverrides),
		TrackMetaUpdated:      cloneTimeMap(s.state.TrackMetaUpdated),
		CustomNoiseWords:      append([]string(nil), s.state.CustomNoiseWords...),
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
		pls[i] = clonePlaylist(pl)
	}
	s.state.Playlists = pls
	s.state.DeletedPlaylists = cloneTimeMap(p.DeletedPlaylists)

	hist := append([]bilibili.Track(nil), p.History...)
	if len(hist) > 100 {
		hist = hist[:100]
	}
	s.state.History = hist
	s.state.HistoryUpdated = cloneTimeMap(p.HistoryUpdated)

	s.state.LyricOffsets = cloneFloatMap(p.LyricOffsets)
	s.state.LyricOffsetUpdated = cloneTimeMap(p.LyricOffsetUpdated)
	s.state.NetEaseBindings = cloneBindingMap(p.NetEaseBindings)
	s.state.NetEaseBindingUpdated = cloneTimeMap(p.NetEaseBindingUpdated)
	s.state.TrackMetaOverrides = cloneTrackMetaMap(p.TrackMetaOverrides)
	s.state.TrackMetaUpdated = cloneTimeMap(p.TrackMetaUpdated)
	s.state.CustomNoiseWords = append([]string(nil), p.CustomNoiseWords...)
	s.rebuildBVIDIndexesLocked()
	if !p.UpdatedAt.IsZero() {
		s.state.LibraryUpdatedAt = p.UpdatedAt.UTC()
	} else {
		s.state.LibraryUpdatedAt = time.Now().UTC()
	}
}

// MergeSyncPayloads 对本地与云端两份曲库快照做确定性无覆盖双向合并：
// - 我喜欢的音乐：按 LWW-Element-Set 合并，双端各自新喜欢的歌全部保留，较新的取消喜欢生效；
// - 本地歌单：按歌单 ID 匹配，歌单内每首歌曲均按增删时间戳（LWW-Element-Set）精确合并，
//   彻底避免双端离线同时修改同一歌单时相互覆盖；名称取较新修改时间，删除尊重较新墓碑；
// - 最近播放：按每首歌最后播放时间降序去重合并（最多 100 条）；
// - 歌词偏移：按单曲维度以较新修改为准。
func MergeSyncPayloads(local, remote SyncPayload) SyncPayload {
	out := SyncPayload{
		UpdatedAt:          time.Now().UTC(),
		FavoriteUpdated:    mergeMaxTimeMaps(local.FavoriteUpdated, remote.FavoriteUpdated),
		FavoriteRemoved:    mergeMaxTimeMaps(local.FavoriteRemoved, remote.FavoriteRemoved),
		DeletedPlaylists:   mergeMaxTimeMaps(local.DeletedPlaylists, remote.DeletedPlaylists),
		HistoryUpdated:     mergeMaxTimeMaps(local.HistoryUpdated, remote.HistoryUpdated),
		LyricOffsets:          make(map[string]float64),
		LyricOffsetUpdated:    make(map[string]time.Time),
		NetEaseBindings:       make(map[string]NetEaseBinding),
		NetEaseBindingUpdated: make(map[string]time.Time),
		TrackMetaOverrides:    make(map[string]TrackMetaOverride),
		TrackMetaUpdated:      make(map[string]time.Time),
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

	// 2. 合并本地歌单（歌单内曲目按单曲增删时间戳做 LWW-Element-Set 合并，绝不整单覆盖）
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
			chosen = normalizePlaylist(lp, local.UpdatedAt)
		case !hasL && hasR:
			chosen = normalizePlaylist(rp, remote.UpdatedAt)
		default:
			chosen = mergeSinglePlaylist(lp, rp, local.UpdatedAt, remote.UpdatedAt)
		}
		plTime := playlistLatestTimestamp(chosen)
		if delAt, deleted := out.DeletedPlaylists[id]; deleted && delAt.After(plTime) {
			continue
		}
		mergedPls = append(mergedPls, chosen)
	}
	sort.SliceStable(mergedPls, func(i, j int) bool {
		if !mergedPls[i].CreatedAt.Equal(mergedPls[j].CreatedAt) {
			return mergedPls[i].CreatedAt.Before(mergedPls[j].CreatedAt)
		}
		return mergedPls[i].ID < mergedPls[j].ID
	})
	out.Playlists = mergedPls

	// 3. 合并最近播放（按单曲最后播放时间戳降序去重合并，最多保留 100 条）
	type histEntry struct {
		track    bilibili.Track
		playedAt time.Time
		order    int
	}
	histMap := make(map[string]histEntry)
	histSeq := 0
	ingestHist := func(tracks []bilibili.Track, upd map[string]time.Time, fallback time.Time) {
		for idx, tr := range tracks {
			k := tr.Key()
			if k == "" {
				continue
			}
			ts := upd[k]
			if ts.IsZero() && !fallback.IsZero() {
				// 无单曲时间戳时按列表位次递减微秒，保留原先后顺序
				ts = fallback.Add(-time.Duration(idx) * time.Microsecond)
			}
			prev, ok := histMap[k]
			if !ok || ts.After(prev.playedAt) {
				histMap[k] = histEntry{track: tr, playedAt: ts, order: histSeq}
				histSeq++
			}
		}
	}
	if remote.UpdatedAt.After(local.UpdatedAt) {
		ingestHist(remote.History, remote.HistoryUpdated, remote.UpdatedAt)
		ingestHist(local.History, local.HistoryUpdated, local.UpdatedAt)
	} else {
		ingestHist(local.History, local.HistoryUpdated, local.UpdatedAt)
		ingestHist(remote.History, remote.HistoryUpdated, remote.UpdatedAt)
	}
	histList := make([]histEntry, 0, len(histMap))
	for k, e := range histMap {
		if !e.playedAt.IsZero() && e.playedAt.After(out.HistoryUpdated[k]) {
			out.HistoryUpdated[k] = e.playedAt
		}
		histList = append(histList, e)
	}
	sort.SliceStable(histList, func(i, j int) bool {
		if !histList[i].playedAt.Equal(histList[j].playedAt) {
			return histList[i].playedAt.After(histList[j].playedAt)
		}
		return histList[i].order < histList[j].order
	})
	if len(histList) > 100 {
		histList = histList[:100]
	}
	out.History = make([]bilibili.Track, 0, len(histList))
	for _, e := range histList {
		out.History = append(out.History, e.track)
	}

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

	// 4.5 合并单曲网易云歌曲绑定（LWW）
	bindingKeys := make(map[string]struct{})
	for k := range local.NetEaseBindings {
		bindingKeys[k] = struct{}{}
	}
	for k := range local.NetEaseBindingUpdated {
		bindingKeys[k] = struct{}{}
	}
	for k := range remote.NetEaseBindings {
		bindingKeys[k] = struct{}{}
	}
	for k := range remote.NetEaseBindingUpdated {
		bindingKeys[k] = struct{}{}
	}
	for k := range bindingKeys {
		lt := local.NetEaseBindingUpdated[k]
		if lt.IsZero() {
			if _, ok := local.NetEaseBindings[k]; ok {
				lt = local.UpdatedAt
			}
		}
		rt := remote.NetEaseBindingUpdated[k]
		if rt.IsZero() {
			if _, ok := remote.NetEaseBindings[k]; ok {
				rt = remote.UpdatedAt
			}
		}
		if rt.After(lt) {
			out.NetEaseBindingUpdated[k] = rt
			if v, ok := remote.NetEaseBindings[k]; ok && v.SongID != "" {
				out.NetEaseBindings[k] = v
			}
		} else {
			if !lt.IsZero() {
				out.NetEaseBindingUpdated[k] = lt
			}
			if v, ok := local.NetEaseBindings[k]; ok && v.SongID != "" {
				out.NetEaseBindings[k] = v
			}
		}
	}

	// 4.6 合并单曲自定义展示歌名/歌手覆盖（LWW，含清空重置墓碑）
	metaKeys := make(map[string]struct{})
	for k := range local.TrackMetaOverrides {
		metaKeys[k] = struct{}{}
	}
	for k := range local.TrackMetaUpdated {
		metaKeys[k] = struct{}{}
	}
	for k := range remote.TrackMetaOverrides {
		metaKeys[k] = struct{}{}
	}
	for k := range remote.TrackMetaUpdated {
		metaKeys[k] = struct{}{}
	}
	for k := range metaKeys {
		lt := local.TrackMetaUpdated[k]
		if lt.IsZero() {
			if _, ok := local.TrackMetaOverrides[k]; ok {
				lt = local.UpdatedAt
			}
		}
		rt := remote.TrackMetaUpdated[k]
		if rt.IsZero() {
			if _, ok := remote.TrackMetaOverrides[k]; ok {
				rt = remote.UpdatedAt
			}
		}
		if rt.After(lt) {
			out.TrackMetaUpdated[k] = rt
			if v, ok := remote.TrackMetaOverrides[k]; ok && (v.Title != "" || v.Artist != "") {
				out.TrackMetaOverrides[k] = v
			}
		} else {
			if !lt.IsZero() {
				out.TrackMetaUpdated[k] = lt
			}
			if v, ok := local.TrackMetaOverrides[k]; ok && (v.Title != "" || v.Artist != "") {
				out.TrackMetaOverrides[k] = v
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

func normalizePlaylist(pl Playlist, fallback time.Time) Playlist {
	out := clonePlaylist(pl)
	base := playlistTimestamp(out, fallback)
	if out.NameUpdatedAt.IsZero() {
		out.NameUpdatedAt = base
	}
	for _, tr := range out.Tracks {
		k := tr.Key()
		if k != "" && out.TrackAdded[k].IsZero() {
			out.TrackAdded[k] = base
		}
	}
	return out
}

func mergeSinglePlaylist(lp, rp Playlist, localFallback, remoteFallback time.Time) Playlist {
	l := normalizePlaylist(lp, localFallback)
	r := normalizePlaylist(rp, remoteFallback)

	// 1. 歌单名称按较新的名称修改时间生效
	name := l.Name
	nameAt := l.NameUpdatedAt
	if r.NameUpdatedAt.After(nameAt) || (r.NameUpdatedAt.Equal(nameAt) && name == "") {
		name = r.Name
		nameAt = r.NameUpdatedAt
	}

	// 2. 创建时间取较早的非零值
	createdAt := l.CreatedAt
	if createdAt.IsZero() || (!r.CreatedAt.IsZero() && r.CreatedAt.Before(createdAt)) {
		createdAt = r.CreatedAt
	}

	// 3. 歌单内单曲按 LWW-Element-Set 合并：双端新加的歌全部保留，较新的移除生效
	addedMap := mergeMaxTimeMaps(l.TrackAdded, r.TrackAdded)
	removedMap := mergeMaxTimeMaps(l.TrackRemoved, r.TrackRemoved)

	type plTrackEntry struct {
		track   bilibili.Track
		addedAt time.Time
		order   int
	}
	trackMap := make(map[string]plTrackEntry)
	seq := 0
	ingest := func(pl Playlist, fallback time.Time) {
		for _, tr := range pl.Tracks {
			k := tr.Key()
			if k == "" {
				continue
			}
			ts := pl.TrackAdded[k]
			if ts.IsZero() {
				ts = playlistTimestamp(pl, fallback)
			}
			prev, ok := trackMap[k]
			if !ok || ts.After(prev.addedAt) {
				trackMap[k] = plTrackEntry{track: tr, addedAt: ts, order: seq}
				seq++
			}
		}
	}
	ingest(l, localFallback)
	ingest(r, remoteFallback)

	kept := make([]plTrackEntry, 0, len(trackMap))
	for k, e := range trackMap {
		if !e.addedAt.IsZero() && e.addedAt.After(addedMap[k]) {
			addedMap[k] = e.addedAt
		}
		remAt := removedMap[k]
		if !remAt.IsZero() && remAt.After(e.addedAt) {
			continue
		}
		kept = append(kept, e)
	}
	sort.SliceStable(kept, func(i, j int) bool {
		if !kept[i].addedAt.Equal(kept[j].addedAt) {
			return kept[i].addedAt.Before(kept[j].addedAt)
		}
		return kept[i].order < kept[j].order
	})

	tracks := make([]bilibili.Track, 0, len(kept))
	for _, e := range kept {
		tracks = append(tracks, e.track)
	}

	out := Playlist{
		ID:            l.ID,
		Name:          name,
		NameUpdatedAt: nameAt,
		CreatedAt:     createdAt,
		UpdatedAt:     maxTime(l.UpdatedAt, r.UpdatedAt),
		Tracks:        tracks,
		TrackAdded:    addedMap,
		TrackRemoved:  removedMap,
	}
	out.UpdatedAt = playlistLatestTimestamp(out)
	return out
}

func playlistLatestTimestamp(pl Playlist) time.Time {
	latest := maxTime(pl.UpdatedAt, pl.NameUpdatedAt)
	latest = maxTime(latest, pl.CreatedAt)
	for _, ts := range pl.TrackAdded {
		latest = maxTime(latest, ts)
	}
	for _, ts := range pl.TrackRemoved {
		latest = maxTime(latest, ts)
	}
	return latest
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// SyncPayloadsEqual 判断两份曲库快照在业务内容上是否完全等价（忽略快照自身的 UpdatedAt）。
// 用于双向同步时跳过无变化的冗余云端 PUT，降低网盘限流风险。
func SyncPayloadsEqual(a, b SyncPayload) bool {
	if len(a.Favorites) != len(b.Favorites) ||
		len(a.Playlists) != len(b.Playlists) ||
		len(a.History) != len(b.History) ||
		len(a.CustomNoiseWords) != len(b.CustomNoiseWords) ||
		len(a.LyricOffsets) != len(b.LyricOffsets) ||
		len(a.NetEaseBindings) != len(b.NetEaseBindings) ||
		len(a.TrackMetaOverrides) != len(b.TrackMetaOverrides) {
		return false
	}
	for i := range a.Favorites {
		if a.Favorites[i].Key() != b.Favorites[i].Key() {
			return false
		}
	}
	if !timeMapsEqual(a.FavoriteUpdated, b.FavoriteUpdated) ||
		!timeMapsEqual(a.FavoriteRemoved, b.FavoriteRemoved) ||
		!timeMapsEqual(a.DeletedPlaylists, b.DeletedPlaylists) ||
		!timeMapsEqual(a.HistoryUpdated, b.HistoryUpdated) ||
		!timeMapsEqual(a.LyricOffsetUpdated, b.LyricOffsetUpdated) ||
		!timeMapsEqual(a.NetEaseBindingUpdated, b.NetEaseBindingUpdated) ||
		!timeMapsEqual(a.TrackMetaUpdated, b.TrackMetaUpdated) {
		return false
	}
	for k, v := range a.LyricOffsets {
		if bv, ok := b.LyricOffsets[k]; !ok || bv != v {
			return false
		}
	}
	for k, v := range a.NetEaseBindings {
		if bv, ok := b.NetEaseBindings[k]; !ok || bv != v {
			return false
		}
	}
	for k, v := range a.TrackMetaOverrides {
		if bv, ok := b.TrackMetaOverrides[k]; !ok || bv != v {
			return false
		}
	}
	for i := range a.History {
		if a.History[i].Key() != b.History[i].Key() {
			return false
		}
	}
	for i := range a.CustomNoiseWords {
		if a.CustomNoiseWords[i] != b.CustomNoiseWords[i] {
			return false
		}
	}
	for i := range a.Playlists {
		ap, bp := a.Playlists[i], b.Playlists[i]
		if ap.ID != bp.ID || ap.Name != bp.Name || len(ap.Tracks) != len(bp.Tracks) {
			return false
		}
		if !ap.NameUpdatedAt.Equal(bp.NameUpdatedAt) || !ap.CreatedAt.Equal(bp.CreatedAt) {
			return false
		}
		for j := range ap.Tracks {
			if ap.Tracks[j].Key() != bp.Tracks[j].Key() {
				return false
			}
		}
		if !timeMapsEqual(ap.TrackAdded, bp.TrackAdded) || !timeMapsEqual(ap.TrackRemoved, bp.TrackRemoved) {
			return false
		}
	}
	return true
}

func timeMapsEqual(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for k, av := range a {
		bv, ok := b[k]
		if !ok || !av.Equal(bv) {
			return false
		}
	}
	return true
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


func cloneBindingMap(in map[string]NetEaseBinding) map[string]NetEaseBinding {
	out := make(map[string]NetEaseBinding, len(in))
	maps.Copy(out, in)
	return out
}

func cloneTrackMetaMap(in map[string]TrackMetaOverride) map[string]TrackMetaOverride {
	out := make(map[string]TrackMetaOverride, len(in))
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
