package dashhls

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mybilibili/internal/bilibili"
)

// RefreshFunc 在拉取分片遇到 403 或直链过期时用于刷新同一稿件的最新流地址。
type RefreshFunc func(ctx context.Context) (*bilibili.StreamSet, error)

type segment struct {
	Start    int64
	End      int64
	Duration float64
}

type trackPlan struct {
	initStart int64
	initEnd   int64
	segments  []segment
	codec     string
	width     int
	height    int
	bandwidth int
}

type session struct {
	id      string
	bvid    string
	cid     int64
	refresh RefreshFunc

	mu         sync.RWMutex
	videoURLs  []string
	audioURLs  []string
	videoPlan  trackPlan
	audioPlan  trackPlan
	totalDur   float64
	createdAt  time.Time
	cache      map[string][]byte
	cacheOrder []string
}

// Server 在本机回环地址提供零重封装虚拟 HLS 服务，让系统原生视频控件（AVFoundation / Media Foundation / GStreamer）
// 直接硬解 B 站 DASH 分离音视频流。
type Server struct {
	httpClient *http.Client
	listener   net.Listener
	httpServer *http.Server
	baseURL    string

	mu       sync.RWMutex
	sessions map[string]*session
	seq      atomic.Uint64
}

// NewServer 启动本地 127.0.0.1 虚拟 HLS 代理服务器。
func NewServer(httpClient *http.Client) (*Server, error) {
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{
				MaxIdleConns:        32,
				MaxIdleConnsPerHost: 16,
				IdleConnTimeout:     90 * time.Second,
			},
			Timeout: 25 * time.Second,
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	s := &Server{
		httpClient: httpClient,
		listener:   ln,
		baseURL:    "http://" + ln.Addr().String(),
		sessions:   make(map[string]*session),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v/", s.handleRequest)
	s.httpServer = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = s.httpServer.Serve(ln)
	}()
	return s, nil
}

// Close 停止本地代理服务。
func (s *Server) Close() error {
	if s == nil || s.httpServer == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpServer.Shutdown(ctx)
}

// Register 为指定 DASH 流构建虚拟 HLS 会话并返回 master.m3u8 地址。
func (s *Server) Register(ctx context.Context, streams *bilibili.StreamSet, refresh RefreshFunc) (string, string, error) {
	if streams == nil || streams.BestVideo == nil || streams.BestAudio == nil {
		return "", "", errors.New("dashhls: missing video or audio stream")
	}

	var (
		vPlan, aPlan trackPlan
		vErr, aErr   error
		wg           sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		vPlan, vErr = s.buildTrackPlan(ctx, streams.BestVideo.URLs, streams.BestVideo.InitRange, streams.BestVideo.IndexRange, streams.Duration)
		vPlan.codec = streams.BestVideo.Codec
		vPlan.width = streams.BestVideo.Width
		vPlan.height = streams.BestVideo.Height
		vPlan.bandwidth = streams.BestVideo.Bandwidth
	}()
	go func() {
		defer wg.Done()
		aPlan, aErr = s.buildTrackPlan(ctx, streams.BestAudio.URLs, streams.BestAudio.InitRange, streams.BestAudio.IndexRange, streams.Duration)
		aPlan.codec = streams.BestAudio.Codec
		aPlan.bandwidth = streams.BestAudio.Bandwidth
	}()
	wg.Wait()
	if vErr != nil {
		return "", "", fmt.Errorf("dashhls: build video plan: %w", vErr)
	}
	if aErr != nil {
		return "", "", fmt.Errorf("dashhls: build audio plan: %w", aErr)
	}

	id := fmt.Sprintf("s%d", s.seq.Add(1))
	sess := &session{
		id:        id,
		bvid:      streams.BVID,
		cid:       streams.CID,
		refresh:   refresh,
		videoURLs: append([]string(nil), streams.BestVideo.URLs...),
		audioURLs: append([]string(nil), streams.BestAudio.URLs...),
		videoPlan: vPlan,
		audioPlan: aPlan,
		totalDur:  float64(streams.Duration),
		createdAt: time.Now(),
		cache:     make(map[string][]byte),
	}

	s.mu.Lock()
	// 仅保留最近 4 个会话，防止长期运行残留旧内存缓存。
	if len(s.sessions) >= 4 {
		var oldestID string
		var oldestTime time.Time
		for k, v := range s.sessions {
			if oldestID == "" || v.createdAt.Before(oldestTime) {
				oldestID = k
				oldestTime = v.createdAt
			}
		}
		delete(s.sessions, oldestID)
	}
	s.sessions[id] = sess
	s.mu.Unlock()

	// 异步预热 init 段和首个媒体分片，缩短首帧时间。
	go s.prefetchFirst(sess)

	masterURL := fmt.Sprintf("%s/v/%s/master.m3u8", s.baseURL, id)
	return id, masterURL, nil
}

// Remove 移除不再使用的视频会话，释放其分片缓存。
func (s *Server) Remove(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	delete(s.sessions, id)
	s.mu.Unlock()
}

func (s *Server) prefetchFirst(sess *session) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if sess.videoPlan.initEnd >= sess.videoPlan.initStart {
		_, _ = s.fetchRange(ctx, sess, "v", sess.videoPlan.initStart, sess.videoPlan.initEnd)
	}
	if sess.audioPlan.initEnd >= sess.audioPlan.initStart {
		_, _ = s.fetchRange(ctx, sess, "a", sess.audioPlan.initStart, sess.audioPlan.initEnd)
	}
	if len(sess.videoPlan.segments) > 0 {
		seg := sess.videoPlan.segments[0]
		_, _ = s.fetchRange(ctx, sess, "v", seg.Start, seg.End)
	}
	if len(sess.audioPlan.segments) > 0 {
		seg := sess.audioPlan.segments[0]
		_, _ = s.fetchRange(ctx, sess, "a", seg.Start, seg.End)
	}
}

func parseByteRange(spec string) (int64, int64, bool) {
	parts := strings.Split(strings.TrimSpace(spec), "-")
	if len(parts) != 2 {
		return 0, 0, false
	}
	a, err1 := strconv.ParseInt(strings.TrimSpace(parts[0]), 10, 64)
	b, err2 := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
	if err1 != nil || err2 != nil || a < 0 || b < a {
		return 0, 0, false
	}
	return a, b, true
}

func (s *Server) buildTrackPlan(ctx context.Context, urls []string, initSpec, indexSpec string, durationSec int) (trackPlan, error) {
	initStart, initEnd, hasInit := parseByteRange(initSpec)
	idxStart, idxEnd, hasIdx := parseByteRange(indexSpec)

	if hasInit && hasIdx {
		rawSidx, err := s.downloadRangeFromURLs(ctx, urls, idxStart, idxEnd)
		if err == nil {
			if segs, err := parseSIDX(rawSidx, idxEnd+1); err == nil && len(segs) > 0 {
				return trackPlan{
					initStart: initStart,
					initEnd:   initEnd,
					segments:  segs,
				}, nil
			}
		}
	}

	// 兜底：若流缺失标准 sidx，探测总长度并将全部数据作为一个完整分片。
	totalSize, err := s.probeSize(ctx, urls)
	if err != nil {
		return trackPlan{}, err
	}
	if !hasInit {
		initStart = 0
		initEnd = min(totalSize-1, 1023)
	}
	mediaStart := initEnd + 1
	if hasIdx && idxEnd+1 > mediaStart {
		mediaStart = idxEnd + 1
	}
	dur := float64(durationSec)
	if dur <= 0 {
		dur = 10
	}
	return trackPlan{
		initStart: initStart,
		initEnd:   initEnd,
		segments: []segment{{
			Start:    mediaStart,
			End:      totalSize - 1,
			Duration: dur,
		}},
	}, nil
}

// parseSIDX 解析 ISO BMFF sidx (Segment Index Box) 得到所有媒体分片的字节偏移和时长。
func parseSIDX(data []byte, baseOffset int64) ([]segment, error) {
	// 在数据中查找 "sidx" box。
	offset := 0
	for offset+8 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		boxType := string(data[offset+4 : offset+8])
		if size == 0 || offset+size > len(data) {
			size = len(data) - offset
		}
		if boxType == "sidx" {
			return decodeSIDXBox(data[offset:offset+size], baseOffset)
		}
		if size < 8 {
			break
		}
		offset += size
	}
	return nil, errors.New("dashhls: sidx box not found")
}

func decodeSIDXBox(box []byte, defaultBaseOffset int64) ([]segment, error) {
	if len(box) < 32 {
		return nil, errors.New("dashhls: sidx box too short")
	}
	version := box[8]
	pos := 12
	// reference_ID (4), timescale (4)
	if pos+8 > len(box) {
		return nil, errors.New("dashhls: truncated sidx header")
	}
	timescale := binary.BigEndian.Uint32(box[pos+4 : pos+8])
	pos += 8
	if timescale == 0 {
		return nil, errors.New("dashhls: zero sidx timescale")
	}

	var firstOffset uint64
	if version == 0 {
		if pos+8 > len(box) {
			return nil, errors.New("dashhls: truncated sidx v0")
		}
		firstOffset = uint64(binary.BigEndian.Uint32(box[pos+4 : pos+8]))
		pos += 8
	} else {
		if pos+16 > len(box) {
			return nil, errors.New("dashhls: truncated sidx v1")
		}
		firstOffset = binary.BigEndian.Uint64(box[pos+8 : pos+16])
		pos += 16
	}
	// reserved (2), reference_count (2)
	if pos+4 > len(box) {
		return nil, errors.New("dashhls: truncated sidx ref count")
	}
	refCount := int(binary.BigEndian.Uint16(box[pos+2 : pos+4]))
	pos += 4

	cur := defaultBaseOffset + int64(firstOffset)
	segs := make([]segment, 0, refCount)
	for i := 0; i < refCount; i++ {
		if pos+12 > len(box) {
			break
		}
		w0 := binary.BigEndian.Uint32(box[pos : pos+4])
		refSize := int64(w0 & 0x7FFFFFFF)
		subDur := binary.BigEndian.Uint32(box[pos+4 : pos+8])
		pos += 12
		if refSize <= 0 {
			continue
		}
		segs = append(segs, segment{
			Start:    cur,
			End:      cur + refSize - 1,
			Duration: float64(subDur) / float64(timescale),
		})
		cur += refSize
	}
	return segs, nil
}

func (s *Server) probeSize(ctx context.Context, urls []string) (int64, error) {
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
		req.Header.Set("Referer", bilibili.DefaultReferer)
		req.Header.Set("Range", "bytes=0-0")
		resp, err := s.httpClient.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if cr := resp.Header.Get("Content-Range"); strings.Contains(cr, "/") {
			parts := strings.Split(cr, "/")
			if total, err := strconv.ParseInt(parts[len(parts)-1], 10, 64); err == nil && total > 0 {
				return total, nil
			}
		}
		if resp.ContentLength > 0 {
			return resp.ContentLength, nil
		}
		lastErr = fmt.Errorf("http %d", resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("no candidate urls")
	}
	return 0, lastErr
}

func (s *Server) downloadRangeFromURLs(ctx context.Context, urls []string, start, end int64) ([]byte, error) {
	var lastErr error
	for _, u := range urls {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("User-Agent", bilibili.DefaultUserAgent)
		req.Header.Set("Referer", bilibili.DefaultReferer)
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", start, end))
		resp, err := s.httpClient.Do(req)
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
			return body, nil
		}
		lastErr = fmt.Errorf("http %d", resp.StatusCode)
	}
	if lastErr == nil {
		lastErr = errors.New("no candidate urls")
	}
	return nil, lastErr
}

func (s *Server) fetchRange(ctx context.Context, sess *session, track string, start, end int64) ([]byte, error) {
	key := fmt.Sprintf("%s:%d-%d", track, start, end)
	sess.mu.RLock()
	if cached, ok := sess.cache[key]; ok {
		sess.mu.RUnlock()
		return cached, nil
	}
	var urls []string
	if track == "v" {
		urls = append([]string(nil), sess.videoURLs...)
	} else {
		urls = append([]string(nil), sess.audioURLs...)
	}
	sess.mu.RUnlock()

	data, err := s.downloadRangeFromURLs(ctx, urls, start, end)
	if err != nil && sess.refresh != nil {
		// 遇到 403 / 链接失效时尝试静默续签并重试。
		if refreshed, rErr := sess.refresh(ctx); rErr == nil && refreshed != nil {
			sess.mu.Lock()
			if refreshed.BestVideo != nil && len(refreshed.BestVideo.URLs) > 0 {
				sess.videoURLs = append([]string(nil), refreshed.BestVideo.URLs...)
			}
			if refreshed.BestAudio != nil && len(refreshed.BestAudio.URLs) > 0 {
				sess.audioURLs = append([]string(nil), refreshed.BestAudio.URLs...)
			}
			if track == "v" {
				urls = append([]string(nil), sess.videoURLs...)
			} else {
				urls = append([]string(nil), sess.audioURLs...)
			}
			sess.mu.Unlock()
			data, err = s.downloadRangeFromURLs(ctx, urls, start, end)
		}
	}
	if err != nil {
		return nil, err
	}

	// 仅缓存 <= 4MB 的热点分片，最多保留最近 16 个。
	if len(data) <= 4<<20 {
		sess.mu.Lock()
		if _, exists := sess.cache[key]; !exists {
			if len(sess.cacheOrder) >= 16 {
				evict := sess.cacheOrder[0]
				sess.cacheOrder = sess.cacheOrder[1:]
				delete(sess.cache, evict)
			}
			sess.cache[key] = data
			sess.cacheOrder = append(sess.cacheOrder, key)
		}
		sess.mu.Unlock()
	}
	return data, nil
}

func (s *Server) handleRequest(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/v/")
	parts := strings.SplitN(trimmed, "/", 2)
	if len(parts) != 2 {
		http.NotFound(w, r)
		return
	}
	id, resource := parts[0], parts[1]

	s.mu.RLock()
	sess := s.sessions[id]
	s.mu.RUnlock()
	if sess == nil {
		http.NotFound(w, r)
		return
	}

	switch resource {
	case "master.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, renderMasterPlaylist(sess.videoPlan, sess.audioPlan))
	case "video.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, renderMediaPlaylist("v", sess.videoPlan))
	case "audio.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, renderMediaPlaylist("a", sess.audioPlan))
	case "seg":
		track := r.URL.Query().Get("t")
		start, err1 := strconv.ParseInt(r.URL.Query().Get("s"), 10, 64)
		end, err2 := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
		if (track != "v" && track != "a") || err1 != nil || err2 != nil || start < 0 || end < start {
			http.Error(w, "invalid segment range", http.StatusBadRequest)
			return
		}
		data, err := s.fetchRange(r.Context(), sess, track, start, end)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		if track == "v" {
			w.Header().Set("Content-Type", "video/mp4")
		} else {
			w.Header().Set("Content-Type", "audio/mp4")
		}
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	default:
		http.NotFound(w, r)
	}
}

func renderMasterPlaylist(v, a trackPlan) string {
	bw := v.bandwidth + a.bandwidth
	if bw <= 0 {
		bw = 2000000
	}
	var codecs []string
	if v.codec != "" {
		codecs = append(codecs, v.codec)
	}
	if a.codec != "" {
		codecs = append(codecs, a.codec)
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	b.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	b.WriteString("#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"audio\",NAME=\"Default\",DEFAULT=YES,AUTOSELECT=YES,URI=\"audio.m3u8\"\n")
	fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d,AUDIO=\"audio\"", bw)
	if v.width > 0 && v.height > 0 {
		fmt.Fprintf(&b, ",RESOLUTION=%dx%d", v.width, v.height)
	}
	if len(codecs) > 0 {
		fmt.Fprintf(&b, ",CODECS=\"%s\"", strings.Join(codecs, ","))
	}
	b.WriteString("\nvideo.m3u8\n")
	return b.String()
}

func renderMediaPlaylist(track string, plan trackPlan) string {
	maxDur := 1.0
	for _, seg := range plan.segments {
		if seg.Duration > maxDur {
			maxDur = seg.Duration
		}
	}
	target := int(maxDur) + 1

	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", target)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")
	fmt.Fprintf(&b, "#EXT-X-MAP:URI=\"seg?t=%s&s=%d&e=%d\"\n", track, plan.initStart, plan.initEnd)
	for _, seg := range plan.segments {
		dur := seg.Duration
		if dur <= 0 {
			dur = 1.0
		}
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n", dur)
		fmt.Fprintf(&b, "seg?t=%s&s=%d&e=%d\n", track, seg.Start, seg.End)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}
