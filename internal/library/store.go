package library

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/diag"
)

// Playlist 表示一个本地自建或从 B 站导入的歌单。
// 歌单内单曲按 LWW-Element-Set 维护增删时间戳，确保多端离线同时修改同一歌单时互不覆盖。
type Playlist struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	NameUpdatedAt time.Time            `json:"name_updated_at,omitempty"`
	CreatedAt     time.Time            `json:"created_at"`
	UpdatedAt     time.Time            `json:"updated_at,omitempty"`
	Tracks        []bilibili.Track     `json:"tracks"`
	TrackAdded    map[string]time.Time `json:"track_added,omitempty"`
	TrackRemoved  map[string]time.Time `json:"track_removed,omitempty"`
}

// Equal 比较两个本地歌单的全部字段（含曲目顺序、LWW 增删时间戳与时区无关的时间比较），
// 供 MyGo ui.For / ui.List / ui.Store 直接判等。
func (p Playlist) Equal(o Playlist) bool {
	return p.ID == o.ID &&
		p.Name == o.Name &&
		p.NameUpdatedAt.Equal(o.NameUpdatedAt) &&
		p.CreatedAt.Equal(o.CreatedAt) &&
		p.UpdatedAt.Equal(o.UpdatedAt) &&
		slices.Equal(p.Tracks, o.Tracks) &&
		maps.EqualFunc(p.TrackAdded, o.TrackAdded, time.Time.Equal) &&
		maps.EqualFunc(p.TrackRemoved, o.TrackRemoved, time.Time.Equal)
}

// WebDAVConfig 保存设备本地的 WebDAV 同步连接配置（不会上传到云端）。
type WebDAVConfig struct {
	Enabled    bool      `json:"enabled"`
	Endpoint   string    `json:"endpoint"`
	Username   string    `json:"username"`
	Password   string    `json:"password"`
	RemoteDir  string    `json:"remote_dir"`
	AutoSync   bool      `json:"auto_sync"`
	LastSyncAt time.Time `json:"last_sync_at,omitempty"`
}

// Equal 比较两份 WebDAV 配置的全部字段（按时区无关的瞬间比较 LastSyncAt）。
func (c WebDAVConfig) Equal(o WebDAVConfig) bool {
	return c.Enabled == o.Enabled &&
		c.Endpoint == o.Endpoint &&
		c.Username == o.Username &&
		c.Password == o.Password &&
		c.RemoteDir == o.RemoteDir &&
		c.AutoSync == o.AutoSync &&
		c.LastSyncAt.Equal(o.LastSyncAt)
}

// Configured 判断是否已填写可用的 WebDAV 服务器地址。
func (c WebDAVConfig) Configured() bool {
	return strings.TrimSpace(c.Endpoint) != ""
}

// NormalizedRemoteDir 返回规范化后的远端目录路径（留空时默认 /MyBilibili，显式填写 "/" 表示直接使用服务器根路径）。
func (c WebDAVConfig) NormalizedRemoteDir() string {
	dir := strings.TrimSpace(c.RemoteDir)
	if dir == "" {
		return "/MyBilibili"
	}
	dir = strings.ReplaceAll(dir, "\\", "/")
	if dir == "/" {
		return "/"
	}
	if !strings.HasPrefix(dir, "/") {
		dir = "/" + dir
	}
	dir = strings.TrimRight(dir, "/")
	if dir == "" {
		return "/"
	}
	return dir
}

// NetEaseBinding 记录单曲（bvid:cid）手动或确认绑定的网易云歌曲，供歌词与网易云评论共用并跨端同步。
type NetEaseBinding struct {
	SongID string `json:"song_id"`
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
}

// TrackMetaOverride 记录单曲（bvid:cid 或单 P bvid）的自定义展示歌名与歌手（如手动编辑或跨平台导入保留），
// 仅用于界面与系统媒体控制展示，不改写原始 B 站视频标题，并支持跨端同步。
type TrackMetaOverride struct {
	Title  string `json:"title,omitempty"`
	Artist string `json:"artist,omitempty"`
	Source string `json:"source,omitempty"` // "manual" | "import"
}

// RoomConfig 保存本机「一起听」昵称与稳定设备标识（不同步至 WebDAV）。
type RoomConfig struct {
	ClientID string `json:"client_id,omitempty"`
	Nickname string `json:"nickname,omitempty"`
}

// State 是应用持久化到本地的完整状态。
type State struct {
	Session               bilibili.Session          `json:"session"`
	Favorites             []bilibili.Track          `json:"favorites"`
	FavoriteUpdated       map[string]time.Time      `json:"favorite_updated,omitempty"`
	FavoriteRemoved       map[string]time.Time      `json:"favorite_removed,omitempty"`
	Playlists             []Playlist                `json:"playlists"`
	DeletedPlaylists      map[string]time.Time      `json:"deleted_playlists,omitempty"`
	History               []bilibili.Track          `json:"history"`
	HistoryUpdated        map[string]time.Time      `json:"history_updated,omitempty"`
	SearchHistory         []string                  `json:"search_history,omitempty"`
	LyricOffsets          map[string]float64        `json:"lyric_offsets"`
	LyricOffsetUpdated    map[string]time.Time      `json:"lyric_offset_updated,omitempty"`
	NetEaseBindings       map[string]NetEaseBinding    `json:"netease_bindings,omitempty"`
	NetEaseBindingUpdated map[string]time.Time         `json:"netease_binding_updated,omitempty"`
	TrackMetaOverrides    map[string]TrackMetaOverride `json:"track_meta_overrides,omitempty"`
	TrackMetaUpdated      map[string]time.Time         `json:"track_meta_updated,omitempty"`
	CustomNoiseWords      []string                     `json:"custom_noise_words,omitempty"`
	LibraryUpdatedAt      time.Time                    `json:"library_updated_at,omitempty"`
	ThemeMode             string                       `json:"theme_mode"` // "system" | "light" | "dark"
	Volume                float64                      `json:"volume"`
	DeskLyrics            bool                         `json:"desk_lyrics"`
	DeskLocked            bool                         `json:"desk_locked"`
	DeskFontSize          float32                      `json:"desk_font_size"`
	DeskShowTrans         bool                         `json:"desk_show_trans"`
	CacheMaxMB            int64                        `json:"cache_max_mb"`
	AudioQualityPref      int                          `json:"audio_quality_pref"` // 0 自动最高, 30280 192K, 30232 132K, 30216 64K
	MVLyricsVisible       bool                         `json:"mv_lyrics_visible"`  // MV 界面默认关闭叠加歌词
	LoopMode              int                          `json:"loop_mode,omitempty"`
	FavoriteDedup         *bool                        `json:"favorite_dedup,omitempty"`
	SmartTitleClean       *bool                        `json:"smart_title_clean,omitempty"`
	AutoCheckUpdate       *bool                        `json:"auto_check_update,omitempty"`
	IgnoredUpdateVersion string               `json:"ignored_update_version,omitempty"`
	WebDAV               WebDAVConfig         `json:"webdav"`
	Room                 RoomConfig           `json:"room,omitempty"`
}

// Store 负责线程安全地读写本地歌单、历史、偏好与登录凭据。
type Store struct {
	mu                sync.RWMutex
	path              string
	state             State
	onChange          func()
	metaByBVID        map[string]TrackMetaOverride // 仅在单一条目对应某 BV 时做 O(1) 无 CID 兜底索引
	metaBVIDAmbiguous map[string]bool
	neByBVID          map[string]NetEaseBinding
	neBVIDAmbiguous   map[string]bool
}

// DefaultStatePath 返回系统用户配置目录下的默认持久化文件路径。
func DefaultStatePath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "MyBilibili", "state.json")
}

func defaultState() State {
	return State{
		FavoriteUpdated:       make(map[string]time.Time),
		FavoriteRemoved:       make(map[string]time.Time),
		DeletedPlaylists:      make(map[string]time.Time),
		HistoryUpdated:        make(map[string]time.Time),
		LyricOffsets:          make(map[string]float64),
		LyricOffsetUpdated:    make(map[string]time.Time),
		NetEaseBindings:       make(map[string]NetEaseBinding),
		NetEaseBindingUpdated: make(map[string]time.Time),
		TrackMetaOverrides:    make(map[string]TrackMetaOverride),
		TrackMetaUpdated:      make(map[string]time.Time),
		ThemeMode:             "dark",
		Volume:                0.85,
		DeskFontSize:          28,
		DeskShowTrans:         true,
		CacheMaxMB:            1024,
		WebDAV: WebDAVConfig{
			RemoteDir: "/MyBilibili",
		},
	}
}

func readStateFile(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	st := defaultState()
	if err := json.Unmarshal(data, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// Open 加载或初始化指定路径的本地状态存储。
// 若主状态文件损坏或丢失且存在有效的 .bak 备份，将自动从备份恢复并修复主文件，避免应用启动崩溃。
func Open(path string) (*Store, error) {
	if path == "" {
		path = DefaultStatePath()
	}
	s := &Store{
		path:  path,
		state: defaultState(),
	}
	loaded, err := readStateFile(path)
	if err != nil {
		bakPath := path + ".bak"
		if bakState, bakErr := readStateFile(bakPath); bakErr == nil {
			s.state = bakState
			s.normalizeLoadedStateLocked()
			if !os.IsNotExist(err) {
				_ = os.Rename(path, path+".corrupt")
			}
			if data, mErr := json.MarshalIndent(s.state, "", "  "); mErr == nil {
				if wErr := writeFileSyncAtomic(path, data, 0o600); wErr != nil {
					diag.Logger("library").Warn("rewrite_recovered_state_failed", "path", path, "err", wErr)
				}
			}
			diag.Logger("library").Warn("recovered_state_from_backup", "path", path, "backup", bakPath, "primary_err", err)
			return s, nil
		}
		if os.IsNotExist(err) {
			return s, nil
		}
		return s, err
	}
	s.state = loaded
	s.normalizeLoadedStateLocked()
	return s, nil
}

func (s *Store) normalizeLoadedStateLocked() {
	s.ensureMapsLocked()
	if s.state.ThemeMode == "" {
		s.state.ThemeMode = "dark"
	}
	if s.state.Volume <= 0 || s.state.Volume > 1 {
		s.state.Volume = 0.85
	}
	if s.state.DeskFontSize < 18 || s.state.DeskFontSize > 48 {
		s.state.DeskFontSize = 28
	}
	if s.state.CacheMaxMB < 128 {
		s.state.CacheMaxMB = 1024
	}
	if strings.TrimSpace(s.state.WebDAV.RemoteDir) == "" {
		s.state.WebDAV.RemoteDir = "/MyBilibili"
	}
}

func (s *Store) ensureMapsLocked() {
	if s.state.FavoriteUpdated == nil {
		s.state.FavoriteUpdated = make(map[string]time.Time)
	}
	if s.state.FavoriteRemoved == nil {
		s.state.FavoriteRemoved = make(map[string]time.Time)
	}
	if s.state.DeletedPlaylists == nil {
		s.state.DeletedPlaylists = make(map[string]time.Time)
	}
	if s.state.HistoryUpdated == nil {
		s.state.HistoryUpdated = make(map[string]time.Time)
	}
	if s.state.LyricOffsets == nil {
		s.state.LyricOffsets = make(map[string]float64)
	}
	if s.state.LyricOffsetUpdated == nil {
		s.state.LyricOffsetUpdated = make(map[string]time.Time)
	}
	if s.state.NetEaseBindings == nil {
		s.state.NetEaseBindings = make(map[string]NetEaseBinding)
	}
	if s.state.NetEaseBindingUpdated == nil {
		s.state.NetEaseBindingUpdated = make(map[string]time.Time)
	}
	if s.state.TrackMetaOverrides == nil {
		s.state.TrackMetaOverrides = make(map[string]TrackMetaOverride)
	}
	if s.state.TrackMetaUpdated == nil {
		s.state.TrackMetaUpdated = make(map[string]time.Time)
	}
	s.rebuildBVIDIndexesLocked()
	for i := range s.state.Playlists {
		if s.state.Playlists[i].TrackAdded == nil {
			s.state.Playlists[i].TrackAdded = make(map[string]time.Time)
		}
		if s.state.Playlists[i].TrackRemoved == nil {
			s.state.Playlists[i].TrackRemoved = make(map[string]time.Time)
		}
	}
}

// SetOnLibraryChange 注册曲库数据发生本地变更时的回调（用于触发防抖自动同步）。
func (s *Store) SetOnLibraryChange(fn func()) {
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

func (s *Store) notifyLibraryChanged() {
	s.mu.RLock()
	fn := s.onChange
	s.mu.RUnlock()
	if fn != nil {
		fn()
	}
}

func (s *Store) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	bakPath := s.path + ".bak"
	if prev, err := os.ReadFile(s.path); err == nil && len(prev) > 0 && json.Valid(prev) {
		if !bytes.Equal(prev, data) {
			_ = writeFileSyncAtomic(bakPath, prev, 0o600)
		}
	}
	if err := writeFileSyncAtomic(s.path, data, 0o600); err != nil {
		return err
	}
	if _, err := os.Stat(bakPath); os.IsNotExist(err) {
		_ = writeFileSyncAtomic(bakPath, data, 0o600)
	}
	return nil
}

func writeFileSyncAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	syncDirBestEffort(dir)
	return nil
}

func syncDirBestEffort(dir string) {
	d, err := os.Open(dir)
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

func (s *Store) Session() bilibili.Session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Session
}

func (s *Store) SaveSession(sess bilibili.Session) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Session = sess
	return s.saveLocked()
}

func (s *Store) ThemeMode() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.ThemeMode
}

func (s *Store) SetThemeMode(mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.ThemeMode = mode
	return s.saveLocked()
}

func (s *Store) Volume() float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Volume
}

func (s *Store) SetVolume(v float64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Volume = v
	return s.saveLocked()
}

func (s *Store) CustomNoiseWords() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.state.CustomNoiseWords...)
}

func (s *Store) Favorites() []bilibili.Track {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]bilibili.Track(nil), s.state.Favorites...)
}

func (s *Store) IsFavorite(trackKey string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.state.Favorites {
		if t.Key() == trackKey {
			return true
		}
	}
	return false
}

// IsFavoriteTrack 判断指定曲目是否已在「我喜欢」中（兼容未解析 CID 的单 P 曲目）。
func (s *Store) IsFavoriteTrack(track bilibili.Track) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.state.Favorites {
		if SameTrack(t, track) {
			return true
		}
	}
	return false
}

// ToggleFavorite 切换“我喜欢”状态并返回操作后的布尔值。
func (s *Store) ToggleFavorite(track bilibili.Track) (bool, error) {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	key := track.Key()
	var liked bool
	found := false
	for i, existing := range s.state.Favorites {
		if SameTrack(existing, track) {
			rmKey := existing.Key()
			s.state.Favorites = append(s.state.Favorites[:i], s.state.Favorites[i+1:]...)
			if rmKey != "" {
				s.state.FavoriteRemoved[rmKey] = now
			}
			if key != "" && key != rmKey {
				s.state.FavoriteRemoved[key] = now
			}
			liked = false
			found = true
			break
		}
	}
	if !found {
		s.state.Favorites = append([]bilibili.Track{track}, s.state.Favorites...)
		s.state.FavoriteUpdated[key] = now
		delete(s.state.FavoriteRemoved, key)
		liked = true
	}
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return liked, err
}

// AddFavorite 将单曲加入「我喜欢」（若已存在同视频则跳过并返回 added=false）。
func (s *Store) AddFavorite(track bilibili.Track) (bool, error) {
	s.mu.Lock()
	s.ensureMapsLocked()
	for _, existing := range s.state.Favorites {
		if SameTrack(existing, track) {
			s.mu.Unlock()
			return false, nil
		}
	}
	now := time.Now().UTC()
	key := track.Key()
	s.state.Favorites = append([]bilibili.Track{track}, s.state.Favorites...)
	s.state.FavoriteUpdated[key] = now
	delete(s.state.FavoriteRemoved, key)
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return true, err
}

func (s *Store) History() []bilibili.Track {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]bilibili.Track(nil), s.state.History...)
}

// RecordHistory 将曲目记入最近播放列表头部并去重，最多保留 100 条。
func (s *Store) RecordHistory(track bilibili.Track) error {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	key := track.Key()
	filtered := make([]bilibili.Track, 0, len(s.state.History)+1)
	filtered = append(filtered, track)
	for _, h := range s.state.History {
		if h.Key() == key {
			continue
		}
		filtered = append(filtered, h)
		if len(filtered) >= 100 {
			break
		}
	}
	s.state.History = filtered
	if key != "" {
		s.state.HistoryUpdated[key] = now
	}
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

func (s *Store) SearchHistory() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.state.SearchHistory...)
}

// RecordSearchHistory 将搜索关键词记入本地最近搜索头部并去重，最多保留 20 条。
func (s *Store) RecordSearchHistory(keyword string) error {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil
	}
	s.mu.Lock()
	filtered := make([]string, 0, len(s.state.SearchHistory)+1)
	filtered = append(filtered, keyword)
	for _, item := range s.state.SearchHistory {
		if item == keyword {
			continue
		}
		filtered = append(filtered, item)
		if len(filtered) >= 20 {
			break
		}
	}
	s.state.SearchHistory = filtered
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

// ClearSearchHistory 清空本地搜索历史记录。
func (s *Store) ClearSearchHistory() error {
	s.mu.Lock()
	s.state.SearchHistory = nil
	err := s.saveLocked()
	s.mu.Unlock()
	return err
}

func (s *Store) Playlists() []Playlist {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Playlist, len(s.state.Playlists))
	for i, pl := range s.state.Playlists {
		out[i] = clonePlaylist(pl)
	}
	return out
}

func clonePlaylist(pl Playlist) Playlist {
	pl.Tracks = append([]bilibili.Track(nil), pl.Tracks...)
	pl.TrackAdded = cloneTimeMap(pl.TrackAdded)
	pl.TrackRemoved = cloneTimeMap(pl.TrackRemoved)
	return pl
}

func (s *Store) CreatePlaylist(name string, initialTracks []bilibili.Track) (Playlist, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Playlist{}, fmt.Errorf("歌单名称不能为空")
	}
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	added := make(map[string]time.Time, len(initialTracks))
	tracks := make([]bilibili.Track, 0, len(initialTracks))
	for _, tr := range initialTracks {
		k := tr.Key()
		if k == "" {
			continue
		}
		if _, dup := added[k]; dup {
			continue
		}
		tracks = append(tracks, tr)
		added[k] = now
	}
	pl := Playlist{
		ID:            fmt.Sprintf("pl_%d", now.UnixNano()),
		Name:          name,
		NameUpdatedAt: now,
		CreatedAt:     now,
		UpdatedAt:     now,
		Tracks:        tracks,
		TrackAdded:    added,
		TrackRemoved:  make(map[string]time.Time),
	}
	s.state.Playlists = append(s.state.Playlists, pl)
	delete(s.state.DeletedPlaylists, pl.ID)
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return clonePlaylist(pl), err
}

// RenamePlaylist 修改本地歌单名称，并刷新名称时间戳以便多端同步保留较新的名称。
func (s *Store) RenamePlaylist(playlistID, newName string) (Playlist, error) {
	newName = strings.TrimSpace(newName)
	if newName == "" {
		return Playlist{}, fmt.Errorf("歌单名称不能为空")
	}
	s.mu.Lock()
	idx := -1
	for i := range s.state.Playlists {
		if s.state.Playlists[i].ID == playlistID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return Playlist{}, fmt.Errorf("未找到歌单")
	}
	if s.state.Playlists[idx].Name == newName {
		pl := clonePlaylist(s.state.Playlists[idx])
		s.mu.Unlock()
		return pl, nil
	}
	now := time.Now().UTC()
	s.state.Playlists[idx].Name = newName
	s.state.Playlists[idx].NameUpdatedAt = now
	s.state.Playlists[idx].UpdatedAt = now
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	pl := clonePlaylist(s.state.Playlists[idx])
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return pl, err
}

func (s *Store) AddTrackToPlaylist(playlistID string, track bilibili.Track) error {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	key := track.Key()
	changed := false
	found := false
	for i := range s.state.Playlists {
		if s.state.Playlists[i].ID != playlistID {
			continue
		}
		found = true
		dup := false
		for _, existing := range s.state.Playlists[i].Tracks {
			if SameTrack(existing, track) {
				dup = true
				break
			}
		}
		if !dup {
			s.state.Playlists[i].Tracks = append(s.state.Playlists[i].Tracks, track)
			if key != "" {
				s.state.Playlists[i].TrackAdded[key] = now
			}
			s.state.Playlists[i].UpdatedAt = now
			s.state.LibraryUpdatedAt = now
			changed = true
		}
		break
	}
	if !found {
		s.mu.Unlock()
		return fmt.Errorf("未找到歌单")
	}
	var err error
	if changed {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if changed && err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

// AddTracksToPlaylist 批量向指定本地歌单追加曲目（按原顺序写入、自动跳过同视频重复项、单次原子落盘并触发同步通知）。
func (s *Store) AddTracksToPlaylist(playlistID string, tracks []bilibili.Track) (added int, skipped int, err error) {
	if len(tracks) == 0 {
		return 0, 0, nil
	}
	s.mu.Lock()
	s.ensureMapsLocked()
	idx := -1
	for i := range s.state.Playlists {
		if s.state.Playlists[i].ID == playlistID {
			idx = i
			break
		}
	}
	if idx < 0 {
		s.mu.Unlock()
		return 0, 0, fmt.Errorf("未找到歌单")
	}
	now := time.Now().UTC()
	pl := &s.state.Playlists[idx]
	for _, track := range tracks {
		key := track.Key()
		if key == "" {
			skipped++
			continue
		}
		dup := false
		for _, existing := range pl.Tracks {
			if SameTrack(existing, track) {
				dup = true
				break
			}
		}
		if dup {
			skipped++
			continue
		}
		pl.Tracks = append(pl.Tracks, track)
		pl.TrackAdded[key] = now
		delete(pl.TrackRemoved, key)
		added++
	}
	if added > 0 {
		pl.UpdatedAt = now
		s.state.LibraryUpdatedAt = now
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if added > 0 && err == nil {
		s.notifyLibraryChanged()
	}
	return added, skipped, err
}

func (s *Store) RemoveTrackFromPlaylist(playlistID, trackKey string) error {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	changed := false
	for i := range s.state.Playlists {
		if s.state.Playlists[i].ID != playlistID {
			continue
		}
		tracks := s.state.Playlists[i].Tracks
		for j, t := range tracks {
			if t.Key() == trackKey {
				s.state.Playlists[i].Tracks = append(tracks[:j], tracks[j+1:]...)
				if trackKey != "" {
					s.state.Playlists[i].TrackRemoved[trackKey] = now
				}
				s.state.Playlists[i].UpdatedAt = now
				s.state.LibraryUpdatedAt = now
				changed = true
				break
			}
		}
		break
	}
	var err error
	if changed {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if changed && err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

func (s *Store) DeletePlaylist(playlistID string) error {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	changed := false
	for i, pl := range s.state.Playlists {
		if pl.ID == playlistID {
			s.state.Playlists = append(s.state.Playlists[:i], s.state.Playlists[i+1:]...)
			s.state.DeletedPlaylists[playlistID] = now
			s.state.LibraryUpdatedAt = now
			changed = true
			break
		}
	}
	var err error
	if changed {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if changed && err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

func (s *Store) LyricOffset(trackKey string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.LyricOffsets[trackKey]
}

func (s *Store) SetLyricOffset(trackKey string, offsetSec float64) error {
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	if offsetSec == 0 {
		delete(s.state.LyricOffsets, trackKey)
	} else {
		s.state.LyricOffsets[trackKey] = offsetSec
	}
	s.state.LyricOffsetUpdated[trackKey] = now
	s.state.LibraryUpdatedAt = now
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

// DeskSettings 返回桌面悬浮歌词的持久化配置。
type DeskSettings struct {
	Enabled   bool
	Locked    bool
	FontSize  float32
	ShowTrans bool
}

func (s *Store) DeskSettings() DeskSettings {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return DeskSettings{
		Enabled:   s.state.DeskLyrics,
		Locked:    s.state.DeskLocked,
		FontSize:  s.state.DeskFontSize,
		ShowTrans: s.state.DeskShowTrans,
	}
}

func (s *Store) SaveDeskSettings(d DeskSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.DeskLyrics = d.Enabled
	s.state.DeskLocked = d.Locked
	if d.FontSize >= 18 && d.FontSize <= 48 {
		s.state.DeskFontSize = d.FontSize
	}
	s.state.DeskShowTrans = d.ShowTrans
	return s.saveLocked()
}

func (s *Store) CacheMaxMB() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.CacheMaxMB
}

func (s *Store) SetCacheMaxMB(mb int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mb < 128 {
		mb = 128
	}
	s.state.CacheMaxMB = mb
	return s.saveLocked()
}

// AudioQualityPref 返回用户设置的默认偏好音质 ID（0 表示自动最高）。
func (s *Store) AudioQualityPref() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.AudioQualityPref
}

// SetAudioQualityPref 保存默认偏好音质。
func (s *Store) SetAudioQualityPref(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch id {
	case bilibili.AudioQualityAuto, bilibili.AudioQualityHiRes, bilibili.AudioQuality192K, bilibili.AudioQuality132K, bilibili.AudioQuality64K:
		s.state.AudioQualityPref = id
	default:
		s.state.AudioQualityPref = bilibili.AudioQualityAuto
	}
	return s.saveLocked()
}

// MVLyricsVisible 返回是否在原视频（MV）界面显示叠加歌词（默认 false）。
func (s *Store) MVLyricsVisible() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.MVLyricsVisible
}

// SetMVLyricsVisible 保存原视频（MV）叠加歌词显示偏好。
func (s *Store) SetMVLyricsVisible(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.MVLyricsVisible = on
	return s.saveLocked()
}

// LoopMode 返回持久化的播放循环模式（0 列表循环, 1 单曲循环, 2 随机播放）。
func (s *Store) LoopMode() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.LoopMode < 0 || s.state.LoopMode > 2 {
		return 0
	}
	return s.state.LoopMode
}

// SetLoopMode 持久化当前播放循环模式。
func (s *Store) SetLoopMode(mode int) error {
	if mode < 0 || mode > 2 {
		mode = 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.LoopMode = mode
	return s.saveLocked()
}

// FavoriteDedupEnabled 返回是否开启收藏单曲防重模式（跨 BV 号同歌检测，默认开启）。
func (s *Store) FavoriteDedupEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.FavoriteDedup == nil {
		return true
	}
	return *s.state.FavoriteDedup
}

// SetFavoriteDedupEnabled 保存收藏单曲防重模式开关。
func (s *Store) SetFavoriteDedupEnabled(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := on
	s.state.FavoriteDedup = &v
	return s.saveLocked()
}

// SmartTitleCleanEnabled 返回是否开启「自动精简 B 站视频标题」（默认开启，全端生效）。
func (s *Store) SmartTitleCleanEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.SmartTitleClean == nil {
		return true
	}
	return *s.state.SmartTitleClean
}

// SetSmartTitleCleanEnabled 保存「自动精简 B 站视频标题」开关。
func (s *Store) SetSmartTitleCleanEnabled(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := on
	s.state.SmartTitleClean = &v
	return s.saveLocked()
}

// RoomConfig 返回当前本机「一起听」房间设置。
func (s *Store) RoomConfig() RoomConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.state.Room
}

// SaveRoomConfig 保存本机「一起听」昵称（保留已生成的 ClientID）。
func (s *Store) SaveRoomConfig(cfg RoomConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg.Nickname = strings.TrimSpace(cfg.Nickname)
	if strings.TrimSpace(cfg.ClientID) == "" {
		cfg.ClientID = s.state.Room.ClientID
	}
	s.state.Room = cfg
	return s.saveLocked()
}

// EnsureRoomClientID 返回并持久化本机「一起听」稳定成员 ID。
func (s *Store) EnsureRoomClientID(fallback string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(s.state.Room.ClientID) != "" {
		return s.state.Room.ClientID
	}
	s.state.Room.ClientID = strings.TrimSpace(fallback)
	_ = s.saveLocked()
	return s.state.Room.ClientID
}

// WebDAVConfig 返回当前的 WebDAV 同步配置。
func (s *Store) WebDAVConfig() WebDAVConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cfg := s.state.WebDAV
	if strings.TrimSpace(cfg.RemoteDir) == "" {
		cfg.RemoteDir = "/MyBilibili"
	}
	return cfg
}

// SaveWebDAVConfig 保存 WebDAV 连接与自动同步配置。
func (s *Store) SaveWebDAVConfig(cfg WebDAVConfig) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Username = strings.TrimSpace(cfg.Username)
	cfg.RemoteDir = cfg.NormalizedRemoteDir()
	// 保留已记录的最近同步时间（若调用方未显式覆写）
	if cfg.LastSyncAt.IsZero() {
		cfg.LastSyncAt = s.state.WebDAV.LastSyncAt
	}
	s.state.WebDAV = cfg
	return s.saveLocked()
}

// MarkWebDAVSynced 更新最近一次成功同步的时间。
func (s *Store) MarkWebDAVSynced(at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.WebDAV.LastSyncAt = at.UTC()
	return s.saveLocked()
}

// AutoCheckUpdate 返回是否开启启动时静默检查更新（默认 true）。
func (s *Store) AutoCheckUpdate() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.state.AutoCheckUpdate == nil {
		return true
	}
	return *s.state.AutoCheckUpdate
}

// SetAutoCheckUpdate 保存启动时自动检查更新开关。
func (s *Store) SetAutoCheckUpdate(on bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := on
	s.state.AutoCheckUpdate = &v
	return s.saveLocked()
}

// IgnoredUpdateVersion 返回用户选择忽略提醒的版本号。
func (s *Store) IgnoredUpdateVersion() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return strings.TrimSpace(s.state.IgnoredUpdateVersion)
}

// SetIgnoredUpdateVersion 保存忽略提醒的版本号（传空字符串清除）。
func (s *Store) SetIgnoredUpdateVersion(ver string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.IgnoredUpdateVersion = strings.TrimSpace(ver)
	return s.saveLocked()
}


// NetEaseBinding 返回某首 B 站单曲（trackKey = bvid:cid）已持久化的网易云歌曲绑定。
func (s *Store) NetEaseBinding(trackKey string) (NetEaseBinding, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	b, ok := s.state.NetEaseBindings[trackKey]
	if !ok || strings.TrimSpace(b.SongID) == "" {
		return NetEaseBinding{}, false
	}
	return b, true
}

// SetNetEaseBinding 保存或清除某首单曲的网易云歌曲绑定，并触发多端同步通知。
func (s *Store) SetNetEaseBinding(trackKey string, binding NetEaseBinding) error {
	trackKey = strings.TrimSpace(trackKey)
	if trackKey == "" {
		return nil
	}
	binding.SongID = strings.TrimSpace(binding.SongID)
	binding.Title = strings.TrimSpace(binding.Title)
	binding.Artist = strings.TrimSpace(binding.Artist)

	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	if binding.SongID == "" {
		delete(s.state.NetEaseBindings, trackKey)
	} else {
		s.state.NetEaseBindings[trackKey] = binding
	}
	s.state.NetEaseBindingUpdated[trackKey] = now
	s.state.LibraryUpdatedAt = now
	s.rebuildBVIDIndexesLocked()
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

// SetNetEaseBindings 批量写入多首单曲的网易云歌曲绑定（如导入网易云歌单时一次性自动绑定歌词与评论）。
// 当 overwriteExisting 为 false 时，保留用户已手动绑定的条目不予覆盖。
func (s *Store) SetNetEaseBindings(bindings map[string]NetEaseBinding, overwriteExisting bool) error {
	if len(bindings) == 0 {
		return nil
	}
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	changed := false
	for trackKey, binding := range bindings {
		trackKey = strings.TrimSpace(trackKey)
		binding.SongID = strings.TrimSpace(binding.SongID)
		binding.Title = strings.TrimSpace(binding.Title)
		binding.Artist = strings.TrimSpace(binding.Artist)
		if trackKey == "" || binding.SongID == "" {
			continue
		}
		if !overwriteExisting {
			if prev, ok := s.state.NetEaseBindings[trackKey]; ok && strings.TrimSpace(prev.SongID) != "" {
				continue
			}
		}
		s.state.NetEaseBindings[trackKey] = binding
		s.state.NetEaseBindingUpdated[trackKey] = now
		changed = true
	}
	var err error
	if changed {
		s.state.LibraryUpdatedAt = now
		s.rebuildBVIDIndexesLocked()
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if changed && err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

func trackKeyBVID(trackKey string) string {
	if idx := strings.IndexByte(trackKey, ':'); idx > 0 {
		return trackKey[:idx]
	}
	return trackKey
}

func (s *Store) rebuildBVIDIndexesLocked() {
	s.metaByBVID = make(map[string]TrackMetaOverride, len(s.state.TrackMetaOverrides))
	s.metaBVIDAmbiguous = make(map[string]bool)
	for k, v := range s.state.TrackMetaOverrides {
		if strings.TrimSpace(v.Title) == "" && strings.TrimSpace(v.Artist) == "" {
			continue
		}
		bvid := trackKeyBVID(k)
		if bvid == "" {
			continue
		}
		if _, exists := s.metaByBVID[bvid]; exists {
			s.metaBVIDAmbiguous[bvid] = true
			delete(s.metaByBVID, bvid)
		} else if !s.metaBVIDAmbiguous[bvid] {
			s.metaByBVID[bvid] = v
		}
	}

	s.neByBVID = make(map[string]NetEaseBinding, len(s.state.NetEaseBindings))
	s.neBVIDAmbiguous = make(map[string]bool)
	for k, v := range s.state.NetEaseBindings {
		if strings.TrimSpace(v.SongID) == "" {
			continue
		}
		bvid := trackKeyBVID(k)
		if bvid == "" {
			continue
		}
		if _, exists := s.neByBVID[bvid]; exists {
			s.neBVIDAmbiguous[bvid] = true
			delete(s.neByBVID, bvid)
		} else if !s.neBVIDAmbiguous[bvid] {
			s.neByBVID[bvid] = v
		}
	}
}

// NetEaseBindingForTrack 查找某首 B 站曲目的网易云绑定，兼容单 P 列表项尚未填充 CID 的场景。
func (s *Store) NetEaseBindingForTrack(tr bilibili.Track) (NetEaseBinding, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := tr.Key()
	if key != "" {
		if b, ok := s.state.NetEaseBindings[key]; ok && strings.TrimSpace(b.SongID) != "" {
			return b, true
		}
	}
	if tr.TotalPages <= 1 && tr.BVID != "" {
		if b, ok := s.state.NetEaseBindings[tr.BVID]; ok && strings.TrimSpace(b.SongID) != "" {
			return b, true
		}
		if tr.CID == 0 && !s.neBVIDAmbiguous[tr.BVID] {
			if b, ok := s.neByBVID[tr.BVID]; ok && strings.TrimSpace(b.SongID) != "" {
				return b, true
			}
		}
	}
	return NetEaseBinding{}, false
}

// TrackMetaOverride 返回指定 trackKey 的自定义歌名/歌手覆盖记录。
func (s *Store) TrackMetaOverride(trackKey string) (TrackMetaOverride, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.state.TrackMetaOverrides[trackKey]
	if !ok || (strings.TrimSpace(m.Title) == "" && strings.TrimSpace(m.Artist) == "") {
		return TrackMetaOverride{}, false
	}
	return m, true
}

// TrackMetaOverrideForTrack 查找某首 B 站曲目的自定义展示歌名与歌手，
// 优先精确匹配 bvid:cid，对单 P 曲目额外兼容“保存时无 CID、播放时有 CID”及反向场景（均 O(1)）。
func (s *Store) TrackMetaOverrideForTrack(tr bilibili.Track) (TrackMetaOverride, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	key := tr.Key()
	if key != "" {
		if m, ok := s.state.TrackMetaOverrides[key]; ok && (strings.TrimSpace(m.Title) != "" || strings.TrimSpace(m.Artist) != "") {
			return m, true
		}
	}
	if tr.TotalPages <= 1 && tr.BVID != "" {
		if m, ok := s.state.TrackMetaOverrides[tr.BVID]; ok && (strings.TrimSpace(m.Title) != "" || strings.TrimSpace(m.Artist) != "") {
			return m, true
		}
		if tr.CID == 0 && !s.metaBVIDAmbiguous[tr.BVID] {
			if m, ok := s.metaByBVID[tr.BVID]; ok && (strings.TrimSpace(m.Title) != "" || strings.TrimSpace(m.Artist) != "") {
				return m, true
			}
		}
	}
	return TrackMetaOverride{}, false
}

// SetTrackMetaOverride 保存或清除某首单曲的自定义展示歌名/歌手（传空标题且空歌手则清除并恢复默认）。
// 若为单 P 曲目且曾以裸 BVID 保存过导入记录，会一并清理旧键避免残留冲突。
func (s *Store) SetTrackMetaOverride(tr bilibili.Track, meta TrackMetaOverride) error {
	trackKey := strings.TrimSpace(tr.Key())
	if trackKey == "" {
		return nil
	}
	meta.Title = strings.TrimSpace(meta.Title)
	meta.Artist = strings.TrimSpace(meta.Artist)
	meta.Source = strings.TrimSpace(meta.Source)
	if meta.Source == "" && (meta.Title != "" || meta.Artist != "") {
		meta.Source = "manual"
	}

	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	if meta.Title == "" && meta.Artist == "" {
		delete(s.state.TrackMetaOverrides, trackKey)
		s.state.TrackMetaUpdated[trackKey] = now
		// 单 P 曲目清空覆盖时，顺带清除可能以裸 BVID 保存的旧记录（如跨平台导入时未拿到 CID）
		if tr.TotalPages <= 1 && tr.BVID != "" && tr.BVID != trackKey {
			if _, exists := s.state.TrackMetaOverrides[tr.BVID]; exists {
				delete(s.state.TrackMetaOverrides, tr.BVID)
				s.state.TrackMetaUpdated[tr.BVID] = now
			}
		}
	} else {
		s.state.TrackMetaOverrides[trackKey] = meta
		s.state.TrackMetaUpdated[trackKey] = now
		if tr.TotalPages <= 1 && tr.BVID != "" && tr.BVID != trackKey {
			if _, exists := s.state.TrackMetaOverrides[tr.BVID]; exists {
				delete(s.state.TrackMetaOverrides, tr.BVID)
				s.state.TrackMetaUpdated[tr.BVID] = now
			}
		}
	}
	s.state.LibraryUpdatedAt = now
	s.rebuildBVIDIndexesLocked()
	err := s.saveLocked()
	s.mu.Unlock()
	if err == nil {
		s.notifyLibraryChanged()
	}
	return err
}

// SetTrackMetaOverrides 批量写入多首单曲的展示元数据（如跨平台导入歌单时一次性保留原歌名与歌手）。
// 当 overwriteManual 为 false 时，绝不覆盖用户已经手动编辑过的曲目。
func (s *Store) SetTrackMetaOverrides(overrides map[string]TrackMetaOverride, overwriteManual bool) error {
	if len(overrides) == 0 {
		return nil
	}
	s.mu.Lock()
	s.ensureMapsLocked()
	now := time.Now().UTC()
	changed := false
	for trackKey, meta := range overrides {
		trackKey = strings.TrimSpace(trackKey)
		meta.Title = strings.TrimSpace(meta.Title)
		meta.Artist = strings.TrimSpace(meta.Artist)
		meta.Source = strings.TrimSpace(meta.Source)
		if trackKey == "" || (meta.Title == "" && meta.Artist == "") {
			continue
		}
		if meta.Source == "" {
			meta.Source = "import"
		}
		if !overwriteManual {
			if prev, ok := s.state.TrackMetaOverrides[trackKey]; ok && prev.Source == "manual" && (strings.TrimSpace(prev.Title) != "" || strings.TrimSpace(prev.Artist) != "") {
				continue
			}
		}
		s.state.TrackMetaOverrides[trackKey] = meta
		s.state.TrackMetaUpdated[trackKey] = now
		changed = true
	}
	var err error
	if changed {
		s.state.LibraryUpdatedAt = now
		s.rebuildBVIDIndexesLocked()
		err = s.saveLocked()
	}
	s.mu.Unlock()
	if changed && err == nil {
		s.notifyLibraryChanged()
	}
	return err
}
