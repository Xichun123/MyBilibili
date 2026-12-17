package player

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/netproxy"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/cache"
	"mybilibili/internal/diag"
)

const (
	remoteChunkSize   = 128 << 10 // 128 KB 分块，兼顾起播速度与 Range 请求效率
	remoteMaxCached   = 96        // 单流最多缓存 12 MB 热点分块
	remotePrefetchNum = 2         // 顺序播放时向前预取 2 个分块
)

// URLRefresher 在音频分片拉取返回 403 / 直链过期时刷新最新候选节点列表。
type URLRefresher func(ctx context.Context) ([]string, error)

// RemoteReadSeeker 面向 mygo/audio (audio/mp4) 实现分块按需流式读取、LRU 缓存、
// 顺序预取、多 CDN 自动降级以及 403 自动续签。
type RemoteReadSeeker struct {
	client    *http.Client
	refresh   URLRefresher
	diskCache *cache.Manager
	cacheKey  string

	ctx    context.Context
	cancel context.CancelFunc

	mu          sync.Mutex
	urls        []string
	size        int64
	pos         int64
	closed      bool
	chunks      map[int64][]byte
	chunkOrder  []int64
	inflight    map[int64]chan struct{}
	lastRefresh time.Time
}

// NewRemoteReadSeeker 探测远程音频总长度并创建一个可随机定位的分段流读取器。
// openCtx 仅用于首块打开阶段的取消控制；打开成功后流的生命周期独立于 openCtx，由 Close() 管理。
func NewRemoteReadSeeker(openCtx context.Context, client *http.Client, urls []string, refresh URLRefresher) (*RemoteReadSeeker, error) {
	return NewCachedRemoteReadSeeker(openCtx, client, urls, refresh, nil, "")
}

// NewCachedRemoteReadSeeker 创建带磁盘分片缓存（LRU 淘汰 + 坏块自愈）的分段流读取器。
func NewCachedRemoteReadSeeker(openCtx context.Context, client *http.Client, urls []string, refresh URLRefresher, diskCache *cache.Manager, cacheKey string) (*RemoteReadSeeker, error) {
	if len(urls) == 0 {
		return nil, errors.New("player: empty audio urls")
	}
	if client == nil {
		client = &http.Client{
			Transport: netproxy.Transport(),
			Timeout:   20 * time.Second,
		}
	}
	streamCtx, cancel := context.WithCancel(context.Background())
	rs := &RemoteReadSeeker{
		client:    client,
		refresh:   refresh,
		diskCache: diskCache,
		cacheKey:  cacheKey,
		ctx:       streamCtx,
		cancel:    cancel,
		urls:      append([]string(nil), urls...),
		chunks:    make(map[int64][]byte),
		inflight:  make(map[int64]chan struct{}),
	}

	// 优先命中本地磁盘第 0 块缓存，二次听同一首歌毫秒级起播。
	if diskCache != nil && cacheKey != "" {
		if cached, total, ok := diskCache.ReadChunk(cacheKey, 0, 0); ok && len(cached) > 0 && total > 0 {
			rs.size = total
			rs.storeChunkLocked(0, cached)
			go rs.prefetch(1)
			return rs, nil
		}
	}

	// 首块直接请求 0..remoteChunkSize-1：一次 RTT 同时拿回总长度 + MP4 头部与 sidx 索引。
	firstData, total, err := rs.fetchRange(openCtx, 0, remoteChunkSize-1)
	if err != nil {
		cancel()
		return nil, err
	}
	if total <= 0 {
		total = int64(len(firstData))
	}
	rs.size = total
	rs.storeChunkLocked(0, firstData)
	if diskCache != nil && cacheKey != "" {
		go diskCache.WriteChunk(cacheKey, 0, total, firstData)
	}
	go rs.prefetch(1)
	return rs, nil
}

// Size 返回远程流总字节数。
func (r *RemoteReadSeeker) Size() int64 {
	return r.size
}

// Close 关闭并中止正在进行的预取或下载请求。
func (r *RemoteReadSeeker) Close() error {
	r.mu.Lock()
	r.closed = true
	r.chunks = nil
	r.chunkOrder = nil
	r.mu.Unlock()
	r.cancel()
	return nil
}

// Read 实现 io.Reader。
func (r *RemoteReadSeeker) Read(p []byte) (int, error) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return 0, io.ErrClosedPipe
	}
	pos := r.pos
	r.mu.Unlock()

	if pos >= r.size {
		return 0, io.EOF
	}
	n, err := r.ReadAt(p, pos)
	if n > 0 {
		r.mu.Lock()
		r.pos = pos + int64(n)
		r.mu.Unlock()
	}
	return n, err
}

// Seek 实现 io.Seeker。
func (r *RemoteReadSeeker) Seek(offset int64, whence int) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return 0, io.ErrClosedPipe
	}
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = r.pos + offset
	case io.SeekEnd:
		next = r.size + offset
	default:
		return 0, errors.New("player: invalid seek whence")
	}
	if next < 0 {
		return 0, errors.New("player: negative seek offset")
	}
	r.pos = next
	return next, nil
}

// ReadAt 实现 io.ReaderAt，支持 mp4/fMP4 解封装器直接按偏移读取 init/sidx/moof。
func (r *RemoteReadSeeker) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("player: negative read offset")
	}
	if off >= r.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}

	totalRead := 0
	for totalRead < len(p) && off < r.size {
		chunkIdx := off / remoteChunkSize
		chunkOff := int(off % remoteChunkSize)
		chunk, err := r.getChunk(chunkIdx)
		if err != nil {
			if totalRead > 0 {
				return totalRead, nil
			}
			return 0, err
		}
		if chunkOff >= len(chunk) {
			break
		}
		n := copy(p[totalRead:], chunk[chunkOff:])
		totalRead += n
		off += int64(n)
	}
	if totalRead == 0 {
		return 0, io.EOF
	}
	if off >= r.size && totalRead < len(p) {
		return totalRead, io.EOF
	}
	return totalRead, nil
}

func (r *RemoteReadSeeker) getChunk(idx int64) ([]byte, error) {
	for {
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return nil, io.ErrClosedPipe
		}
		if data, ok := r.chunks[idx]; ok {
			r.mu.Unlock()
			go r.prefetch(idx + 1)
			return data, nil
		}
		if wait, loading := r.inflight[idx]; loading {
			r.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-r.ctx.Done():
				return nil, r.ctx.Err()
			}
		}
		done := make(chan struct{})
		r.inflight[idx] = done
		r.mu.Unlock()

		start := idx * remoteChunkSize
		end := start + remoteChunkSize - 1
		if r.size > 0 && end >= r.size {
			end = r.size - 1
		}
		expectedLen := int(end - start + 1)

		var (
			data []byte
			err  error
		)
		fromDisk := false
		if r.diskCache != nil && r.cacheKey != "" {
			if cached, _, ok := r.diskCache.ReadChunk(r.cacheKey, idx, expectedLen); ok {
				data = cached
				fromDisk = true
			}
		}
		if !fromDisk {
			data, _, err = r.fetchRange(r.ctx, start, end)
		}

		r.mu.Lock()
		delete(r.inflight, idx)
		close(done)
		if err == nil && !r.closed {
			r.storeChunkLocked(idx, data)
		}
		r.mu.Unlock()

		if err != nil {
			return nil, err
		}
		if !fromDisk && r.diskCache != nil && r.cacheKey != "" {
			go r.diskCache.WriteChunk(r.cacheKey, idx, r.size, data)
		}
		go r.prefetch(idx + 1)
		return data, nil
	}
}

func (r *RemoteReadSeeker) prefetch(startIdx int64) {
	maxChunk := (r.size - 1) / remoteChunkSize
	for i := int64(0); i < remotePrefetchNum; i++ {
		idx := startIdx + i
		if idx < 0 || idx > maxChunk {
			return
		}
		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return
		}
		_, cached := r.chunks[idx]
		_, loading := r.inflight[idx]
		r.mu.Unlock()
		if cached || loading {
			continue
		}
		_, _ = r.getChunk(idx)
	}
}

func (r *RemoteReadSeeker) storeChunkLocked(idx int64, data []byte) {
	if r.chunks == nil {
		return
	}
	if _, ok := r.chunks[idx]; ok {
		return
	}
	if len(r.chunkOrder) >= remoteMaxCached {
		// 保留 chunk 0（包含 ftyp/moov/sidx 索引），优先淘汰更早的中间块。
		evictPos := 0
		if r.chunkOrder[0] == 0 && len(r.chunkOrder) > 1 {
			evictPos = 1
		}
		evictIdx := r.chunkOrder[evictPos]
		r.chunkOrder = append(r.chunkOrder[:evictPos], r.chunkOrder[evictPos+1:]...)
		delete(r.chunks, evictIdx)
	}
	r.chunks[idx] = data
	r.chunkOrder = append(r.chunkOrder, idx)
}

func (r *RemoteReadSeeker) fetchRange(ctx context.Context, start, end int64) ([]byte, int64, error) {
	for attempt := 0; attempt < 2; attempt++ {
		r.mu.Lock()
		urls := append([]string(nil), r.urls...)
		r.mu.Unlock()

		var (
			lastErr error
			got403  bool
		)
		for _, u := range urls {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
			if err != nil {
				lastErr = err
				continue
			}
			req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
			req.Header.Set("Referer", bilibili.DefaultReferer)
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))

			resp, err := r.client.Do(req)
			if err != nil {
				lastErr = err
				continue
			}
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil {
				lastErr = readErr
				continue
			}
			if resp.StatusCode == http.StatusPartialContent || resp.StatusCode == http.StatusOK {
				total := parseTotalFromContentRange(resp.Header.Get("Content-Range"))
				if total <= 0 && resp.StatusCode == http.StatusOK {
					total = int64(len(body))
				}
				return body, total, nil
			}
			if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusGone {
				got403 = true
			}
			lastErr = fmt.Errorf("player: audio cdn http %d", resp.StatusCode)
		}

		if got403 && attempt == 0 && r.refresh != nil {
			r.mu.Lock()
			canRefresh := time.Since(r.lastRefresh) > 3*time.Second
			if canRefresh {
				r.lastRefresh = time.Now()
			}
			r.mu.Unlock()
			if canRefresh {
				diag.Logger("player").Warn("audio_url_403_refreshing", "cache_key", r.cacheKey, "start", start, "end", end)
				if newURLs, err := r.refresh(ctx); err == nil && len(newURLs) > 0 {
					r.mu.Lock()
					r.urls = append([]string(nil), newURLs...)
					r.mu.Unlock()
					diag.Logger("player").Info("audio_url_refreshed", "cache_key", r.cacheKey, "candidates", len(newURLs))
					continue
				} else if err != nil {
					diag.Logger("player").Warn("audio_url_refresh_failed", "cache_key", r.cacheKey, "err", err)
				}
			}
		}
		return nil, 0, lastErr
	}
	return nil, 0, errors.New("player: failed to fetch audio range")
}

func parseTotalFromContentRange(cr string) int64 {
	if !strings.Contains(cr, "/") {
		return 0
	}
	parts := strings.Split(cr, "/")
	n, err := strconv.ParseInt(strings.TrimSpace(parts[len(parts)-1]), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
