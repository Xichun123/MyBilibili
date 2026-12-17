package cache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/bilibili"
)

const DefaultMaxBytes int64 = 1 << 30 // 默认临时缓存上限 1 GiB

// PinnedItem 记录一首手动离线下载并固定防清理的曲目。
type PinnedItem struct {
	Track        bilibili.Track `json:"track"`
	QualityLabel string         `json:"quality_label"`
	SizeBytes    int64          `json:"size_bytes"`
	DownloadedAt time.Time      `json:"downloaded_at"`
}

type chunkMeta struct {
	TrackKey   string    `json:"track_key"`
	TotalSize  int64     `json:"total_size"`
	LastAccess time.Time `json:"last_access"`
}

// Stats 汇总当前缓存与离线下载占用情况。
type Stats struct {
	TempBytes   int64
	PinnedBytes int64
	PinnedCount int
	MaxBytes    int64
}

// Manager 统一管理流式音频分片磁盘缓存（LRU 自动淘汰）与手动固定离线下载（永不自动清理）。
type Manager struct {
	mu       sync.RWMutex
	rootDir  string
	maxBytes int64
	evicting bool
}

// DefaultDir 返回系统标准缓存目录下的 MyBilibili 音频缓存路径。
func DefaultDir() string {
	base, err := os.UserCacheDir()
	if err != nil || base == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "MyBilibili", "audio")
}

// Open 初始化音频缓存目录。
func Open(dir string, maxBytes int64) (*Manager, error) {
	if dir == "" {
		dir = DefaultDir()
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	for _, sub := range []string{"chunks", "pinned"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, err
		}
	}
	return &Manager{
		rootDir:  dir,
		maxBytes: maxBytes,
	}, nil
}

func safeKey(trackKey string) string {
	r := strings.NewReplacer(":", "_", "/", "_", "\\", "_", " ", "_")
	return r.Replace(trackKey)
}

func (m *Manager) chunkDir(trackKey string) string {
	return filepath.Join(m.rootDir, "chunks", safeKey(trackKey))
}

func (m *Manager) pinnedAudioPath(trackKey string) string {
	return filepath.Join(m.rootDir, "pinned", safeKey(trackKey)+".m4s")
}

func (m *Manager) pinnedMetaPath(trackKey string) string {
	return filepath.Join(m.rootDir, "pinned", safeKey(trackKey)+".json")
}

// SetMaxBytes 更新临时缓存上限并按需触发 LRU 清理。
func (m *Manager) SetMaxBytes(maxBytes int64) {
	if maxBytes < 64<<20 {
		maxBytes = 64 << 20
	}
	m.mu.Lock()
	m.maxBytes = maxBytes
	m.mu.Unlock()
	go m.EvictIfNeeded()
}

// MaxBytes 返回当前配置的临时缓存上限。
func (m *Manager) MaxBytes() int64 {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.maxBytes
}

// ReadChunk 读取磁盘中缓存的分片，自动校验预期字节长度；若文件损坏则自动删除并返回 false。
func (m *Manager) ReadChunk(trackKey string, chunkIdx int64, expectedSize int) ([]byte, int64, bool) {
	if m == nil || trackKey == "" {
		return nil, 0, false
	}
	dir := m.chunkDir(trackKey)
	metaBytes, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, 0, false
	}
	var meta chunkMeta
	if err := json.Unmarshal(metaBytes, &meta); err != nil || meta.TotalSize <= 0 {
		_ = os.RemoveAll(dir)
		return nil, 0, false
	}
	p := filepath.Join(dir, strconv.FormatInt(chunkIdx, 10)+".bin")
	data, err := os.ReadFile(p)
	if err != nil {
		return nil, 0, false
	}
	if expectedSize > 0 && len(data) != expectedSize {
		// 坏块自愈：删除损坏分片，交由上层回源重拉。
		_ = os.Remove(p)
		return nil, 0, false
	}
	meta.LastAccess = time.Now()
	if encoded, err := json.Marshal(meta); err == nil {
		_ = writeFileAtomic(filepath.Join(dir, "meta.json"), encoded, 0o644, false)
	}
	return data, meta.TotalSize, true
}

// WriteChunk 将单个 128KB 音频分片原子写入磁盘缓存，并异步检查是否需要 LRU 淘汰。
func (m *Manager) WriteChunk(trackKey string, chunkIdx int64, totalSize int64, data []byte) {
	if m == nil || trackKey == "" || len(data) == 0 || totalSize <= 0 {
		return
	}
	dir := m.chunkDir(trackKey)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	target := filepath.Join(dir, strconv.FormatInt(chunkIdx, 10)+".bin")
	if err := writeFileAtomic(target, data, 0o644, false); err != nil {
		return
	}

	meta := chunkMeta{
		TrackKey:   trackKey,
		TotalSize:  totalSize,
		LastAccess: time.Now(),
	}
	if encoded, err := json.Marshal(meta); err == nil {
		_ = writeFileAtomic(filepath.Join(dir, "meta.json"), encoded, 0o644, false)
	}

	m.mu.Lock()
	already := m.evicting
	if !already {
		m.evicting = true
	}
	m.mu.Unlock()
	if !already {
		go func() {
			defer func() {
				m.mu.Lock()
				m.evicting = false
				m.mu.Unlock()
			}()
			m.EvictIfNeeded()
		}()
	}
}

// InvalidateTrack 删除某首曲目的所有临时分片缓存（用于解码出错时坏缓存自愈）。
func (m *Manager) InvalidateTrack(trackKey string) {
	if m == nil || trackKey == "" {
		return
	}
	_ = os.RemoveAll(m.chunkDir(trackKey))
}

// ClearTemp 清空所有临时流式缓存，保留全部手动离线下载曲目。
func (m *Manager) ClearTemp() error {
	if m == nil {
		return nil
	}
	chunksRoot := filepath.Join(m.rootDir, "chunks")
	entries, err := os.ReadDir(chunksRoot)
	if err != nil {
		return err
	}
	for _, e := range entries {
		_ = os.RemoveAll(filepath.Join(chunksRoot, e.Name()))
	}
	return nil
}

// EvictIfNeeded 按最久未听（LRU）淘汰临时分片缓存，直到总大小低于 maxBytes。
func (m *Manager) EvictIfNeeded() {
	if m == nil {
		return
	}
	maxBytes := m.MaxBytes()
	chunksRoot := filepath.Join(m.rootDir, "chunks")
	entries, err := os.ReadDir(chunksRoot)
	if err != nil {
		return
	}

	type dirInfo struct {
		path       string
		size       int64
		lastAccess time.Time
	}
	var dirs []dirInfo
	var total int64
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		full := filepath.Join(chunksRoot, e.Name())
		sz := dirSize(full)
		total += sz
		last := time.Time{}
		if raw, err := os.ReadFile(filepath.Join(full, "meta.json")); err == nil {
			var meta chunkMeta
			if json.Unmarshal(raw, &meta) == nil {
				last = meta.LastAccess
			}
		}
		if last.IsZero() {
			if st, err := e.Info(); err == nil {
				last = st.ModTime()
			}
		}
		dirs = append(dirs, dirInfo{path: full, size: sz, lastAccess: last})
	}
	if total <= maxBytes {
		return
	}
	sort.Slice(dirs, func(i, j int) bool {
		return dirs[i].lastAccess.Before(dirs[j].lastAccess)
	})
	for _, d := range dirs {
		if total <= maxBytes {
			break
		}
		if err := os.RemoveAll(d.path); err == nil {
			total -= d.size
		}
	}
}

// OpenPinned 若曲目已手动离线下载到本地，返回可直接供 mygo/audio 解码播放的本地文件。
func (m *Manager) OpenPinned(trackKey string) (*os.File, *PinnedItem, bool) {
	if m == nil || trackKey == "" {
		return nil, nil, false
	}
	metaRaw, err := os.ReadFile(m.pinnedMetaPath(trackKey))
	if err != nil {
		return nil, nil, false
	}
	var item PinnedItem
	if err := json.Unmarshal(metaRaw, &item); err != nil {
		return nil, nil, false
	}
	f, err := os.Open(m.pinnedAudioPath(trackKey))
	if err != nil {
		return nil, nil, false
	}
	if st, err := f.Stat(); err != nil || st.Size() == 0 {
		_ = f.Close()
		return nil, nil, false
	}
	return f, &item, true
}

// IsPinned 判断曲目是否已离线固定下载。
func (m *Manager) IsPinned(trackKey string) bool {
	if m == nil || trackKey == "" {
		return false
	}
	_, err := os.Stat(m.pinnedAudioPath(trackKey))
	return err == nil
}

// ListPinned 返回全部已离线下载的曲目列表（按下载时间倒序）。
func (m *Manager) ListPinned() []PinnedItem {
	if m == nil {
		return nil
	}
	pinnedDir := filepath.Join(m.rootDir, "pinned")
	entries, err := os.ReadDir(pinnedDir)
	if err != nil {
		return nil
	}
	var items []PinnedItem
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(pinnedDir, e.Name()))
		if err != nil {
			continue
		}
		var item PinnedItem
		if json.Unmarshal(raw, &item) == nil && item.Track.BVID != "" {
			items = append(items, item)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].DownloadedAt.After(items[j].DownloadedAt)
	})
	return items
}

// DeletePinned 删除一首已下载的离线曲目。
func (m *Manager) DeletePinned(trackKey string) error {
	if m == nil || trackKey == "" {
		return nil
	}
	_ = os.Remove(m.pinnedAudioPath(trackKey))
	_ = os.Remove(m.pinnedMetaPath(trackKey))
	return nil
}

// DownloadPinned 将整首纯音频流完整下载到固定离线区（永不被 LRU 自动清理）。
func (m *Manager) DownloadPinned(ctx context.Context, client *http.Client, track bilibili.Track, audioStream bilibili.AudioStream, onProgress func(done, total int64)) (PinnedItem, error) {
	if m == nil {
		return PinnedItem{}, errors.New("cache manager is nil")
	}
	if len(audioStream.URLs) == 0 {
		return PinnedItem{}, errors.New("cache: empty audio urls")
	}
	if client == nil {
		client = &http.Client{
			Transport: netproxy.Transport(),
			Timeout:   60 * time.Second,
		}
	}

	var resp *http.Response
	var lastErr error
	for _, u := range audioStream.URLs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
		req.Header.Set("Referer", bilibili.DefaultReferer)
		r, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if r.StatusCode == http.StatusOK || r.StatusCode == http.StatusPartialContent {
			resp = r
			break
		}
		r.Body.Close()
		lastErr = fmt.Errorf("download http %d", r.StatusCode)
	}
	if resp == nil {
		if lastErr == nil {
			lastErr = errors.New("download failed")
		}
		return PinnedItem{}, lastErr
	}
	defer resp.Body.Close()

	targetPath := m.pinnedAudioPath(track.Key())
	f, err := os.CreateTemp(filepath.Dir(targetPath), ".pinned-*.tmp")
	if err != nil {
		return PinnedItem{}, err
	}
	tmpPath := f.Name()

	total := resp.ContentLength
	var written int64
	buf := make([]byte, 64<<10)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				f.Close()
				_ = os.Remove(tmpPath)
				return PinnedItem{}, wErr
			}
			written += int64(n)
			if onProgress != nil {
				onProgress(written, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			f.Close()
			_ = os.Remove(tmpPath)
			return PinnedItem{}, readErr
		}
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return PinnedItem{}, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return PinnedItem{}, err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		_ = os.Remove(tmpPath)
		return PinnedItem{}, err
	}

	item := PinnedItem{
		Track:        track,
		QualityLabel: audioStream.QualityLabel,
		SizeBytes:    written,
		DownloadedAt: time.Now(),
	}
	raw, err := json.MarshalIndent(item, "", "  ")
	if err != nil {
		_ = os.Remove(targetPath)
		return PinnedItem{}, err
	}
	if err := writeFileAtomic(m.pinnedMetaPath(track.Key()), raw, 0o644, true); err != nil {
		_ = os.Remove(targetPath)
		return PinnedItem{}, err
	}
	return item, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode, syncFile bool) error {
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
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if syncFile {
		if err := tmp.Sync(); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	if syncFile {
		if d, err := os.Open(dir); err == nil {
			_ = d.Sync()
			_ = d.Close()
		}
	}
	return nil
}

// Stats 统计临时缓存与离线下载的磁盘占用。
func (m *Manager) Stats() Stats {
	if m == nil {
		return Stats{}
	}
	pinned := m.ListPinned()
	var pinnedBytes int64
	for _, p := range pinned {
		pinnedBytes += p.SizeBytes
	}
	return Stats{
		TempBytes:   dirSize(filepath.Join(m.rootDir, "chunks")),
		PinnedBytes: pinnedBytes,
		PinnedCount: len(pinned),
		MaxBytes:    m.MaxBytes(),
	}
}

func dirSize(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if info, err := d.Info(); err == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
