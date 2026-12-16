package dashhls

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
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

	mu          sync.RWMutex
	videoURLs   []string
	videoPlan   trackPlan
	startOffset float64
	totalDur    float64
	createdAt   time.Time
	cache       map[string][]byte
	cacheOrder  []string
}

type audioStream struct {
	seekMu      sync.Mutex
	rs          io.ReadSeeker
	ra          io.ReaderAt
	size        int64
	contentType string
	fileExt     string
	modTime     time.Time
	hlsPlan     *trackPlan
	closed      atomic.Bool
	closeOnce   sync.Once
}

func (a *audioStream) ReadAt(p []byte, off int64) (int, error) {
	if a.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	if a.ra != nil {
		return a.ra.ReadAt(p, off)
	}
	a.seekMu.Lock()
	defer a.seekMu.Unlock()
	if a.closed.Load() {
		return 0, io.ErrClosedPipe
	}
	if _, err := a.rs.Seek(off, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(a.rs, p)
}

func (a *audioStream) close() {
	a.closed.Store(true)
	a.closeOnce.Do(func() {
		if c, ok := a.rs.(io.Closer); ok {
			_ = c.Close()
		}
	})
}

// Server 在本机回环地址提供零重封装虚拟 HLS 服务与音频 Range 代理，让系统原生音视频控件
// 直接硬解 B 站 DASH 分离音视频流。
type Server struct {
	httpClient *http.Client
	listener   net.Listener
	httpServer *http.Server
	baseURL    string

	mu           sync.RWMutex
	sessions     map[string]*session
	audioStreams map[string]*audioStream
	seq          atomic.Uint64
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
		httpClient:   httpClient,
		listener:     ln,
		baseURL:      "http://" + ln.Addr().String(),
		sessions:     make(map[string]*session),
		audioStreams: make(map[string]*audioStream),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/v/", s.handleRequest)
	mux.HandleFunc("/a/", s.handleAudioRequest)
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
	s.mu.Lock()
	streams := make([]*audioStream, 0, len(s.audioStreams))
	for id, st := range s.audioStreams {
		streams = append(streams, st)
		delete(s.audioStreams, id)
	}
	s.mu.Unlock()
	for _, st := range streams {
		st.close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpServer.Shutdown(ctx)
}

// RegisterAudio 将任意可 Seek 的音频流（如分片缓存读取器）注册到本地回环 HTTP Range 端点，
// 供 Android Media3 ExoPlayer 等原生解码器直接流式播放并支持任意拖拽定位。
func (s *Server) RegisterAudio(rs io.ReadSeeker, contentType string) (string, string, error) {
	return s.registerAudio(rs, contentType, false)
}

// RegisterAudioHLS 将可 Seek 的音频流注册到本机回环服务：
// 若流为标准 DASH fMP4（含 ftyp/moov/sidx），则暴露零重封装虚拟 HLS v7 VOD 端点
// （/a/<id>/index.m3u8），使 iOS AVPlayer 可精准识别总时长、秒级随机 Seek 并原生硬解
// AAC-LC / HE-AAC / Hi-Res FLAC；若不含 sidx（如常规非分片 M4A 或裸 FLAC），则自动回退
// 到 HTTP Range 端点（/a/<id>.m4a 或 /a/<id>.flac）。
func (s *Server) RegisterAudioHLS(rs io.ReadSeeker, contentType string) (string, string, error) {
	return s.registerAudio(rs, contentType, true)
}

func (s *Server) registerAudio(rs io.ReadSeeker, contentType string, preferHLS bool) (string, string, error) {
	if s == nil || rs == nil {
		return "", "", errors.New("dashhls: missing audio stream")
	}
	size, err := rs.Seek(0, io.SeekEnd)
	if err != nil {
		return "", "", fmt.Errorf("dashhls: probe audio size: %w", err)
	}
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", "", fmt.Errorf("dashhls: rewind audio stream: %w", err)
	}
	if size <= 0 {
		return "", "", errors.New("dashhls: empty audio stream")
	}
	if contentType == "" {
		contentType = "audio/mp4"
	}
	fileExt := ".m4a"
	var hlsPlan *trackPlan
	if preferHLS {
		if plan, detectedExt, detectedCT := probeAudioContainer(rs, size); plan != nil {
			hlsPlan = plan
		} else {
			if detectedExt != "" {
				fileExt = detectedExt
			}
			if detectedCT != "" {
				contentType = detectedCT
			}
		}
		_, _ = rs.Seek(0, io.SeekStart)
	}
	ra, _ := rs.(io.ReaderAt)
	id := fmt.Sprintf("a%d", s.seq.Add(1))
	st := &audioStream{
		rs:          rs,
		ra:          ra,
		size:        size,
		contentType: contentType,
		fileExt:     fileExt,
		modTime:     time.Now(),
		hlsPlan:     hlsPlan,
	}
	s.mu.Lock()
	s.audioStreams[id] = st
	s.mu.Unlock()
	if hlsPlan != nil {
		return id, fmt.Sprintf("%s/a/%s/index.m3u8", s.baseURL, id), nil
	}
	return id, fmt.Sprintf("%s/a/%s%s", s.baseURL, id, fileExt), nil
}

// probeAudioContainer 从音频流头部扫描 ISO BMFF 顶层 box（ftyp/moov/sidx），
// 无需额外网络请求即可直接从第 0 块缓存或本地离线文件中构建虚拟 HLS 分片表。
func probeAudioContainer(rs io.ReadSeeker, totalSize int64) (plan *trackPlan, ext string, contentType string) {
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return nil, "", ""
	}
	// 先嗅探前 12 字节识别裸 FLAC 或 ISO BMFF。
	var magic [12]byte
	n, err := io.ReadFull(rs, magic[:min(int64(len(magic)), totalSize)])
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, "", ""
	}
	if n >= 4 && string(magic[:4]) == "fLaC" {
		return nil, ".flac", "audio/flac"
	}
	if n < 8 {
		return nil, "", ""
	}

	const maxScanBytes int64 = 1 << 20 // 顶层头信息上限 1 MiB，避免异常文件全量扫描
	var (
		offset  int64
		hasFtyp bool
		hasMoov bool
		initEnd int64
	)
	for offset+8 <= totalSize && offset < maxScanBytes {
		if _, err := rs.Seek(offset, io.SeekStart); err != nil {
			break
		}
		var hdr [16]byte
		readLen := int64(8)
		if offset+16 <= totalSize {
			readLen = 16
		}
		rn, rErr := io.ReadFull(rs, hdr[:readLen])
		if rErr != nil && !errors.Is(rErr, io.ErrUnexpectedEOF) {
			break
		}
		if rn < 8 {
			break
		}
		size32 := binary.BigEndian.Uint32(hdr[0:4])
		boxType := string(hdr[4:8])
		var boxSize int64
		switch size32 {
		case 0:
			boxSize = totalSize - offset
		case 1:
			if rn < 16 {
				return nil, "", ""
			}
			extSize := binary.BigEndian.Uint64(hdr[8:16])
			if extSize < 16 || extSize > uint64(totalSize-offset) {
				return nil, "", ""
			}
			boxSize = int64(extSize)
		default:
			boxSize = int64(size32)
		}
		if boxSize < 8 || boxSize > totalSize-offset {
			break
		}
		boxEnd := offset + boxSize - 1

		switch boxType {
		case "ftyp":
			hasFtyp = true
		case "moov":
			hasMoov = true
			initEnd = boxEnd
		case "sidx":
			if !hasFtyp || !hasMoov {
				break
			}
			if boxSize > 2<<20 {
				return nil, "", ""
			}
			if _, err := rs.Seek(offset, io.SeekStart); err != nil {
				return nil, "", ""
			}
			sidxData := make([]byte, boxSize)
			if _, err := io.ReadFull(rs, sidxData); err != nil {
				return nil, "", ""
			}
			segs, err := decodeSIDXBox(sidxData, boxEnd+1)
			if err != nil || len(segs) == 0 {
				return nil, "", ""
			}
			valid := make([]segment, 0, len(segs))
			for _, sg := range segs {
				if sg.Start < 0 || sg.Start >= totalSize {
					continue
				}
				if sg.End >= totalSize {
					sg.End = totalSize - 1
				}
				if sg.End < sg.Start {
					continue
				}
				valid = append(valid, sg)
			}
			if len(valid) == 0 {
				return nil, "", ""
			}
			return &trackPlan{
				initStart: 0,
				initEnd:   initEnd,
				segments:  valid,
			}, ".m4a", "audio/mp4"
		case "moof", "mdat":
			// 已进入媒体数据区仍未遇到 sidx，说明不是标准单文件 DASH fMP4，走普通 Range 兜底。
			if hasFtyp || hasMoov {
				return nil, ".m4a", "audio/mp4"
			}
			return nil, "", ""
		}
		offset += boxSize
	}
	if hasFtyp || hasMoov {
		return nil, ".m4a", "audio/mp4"
	}
	return nil, "", ""
}

// RemoveAudio 注销并关闭本地音频代理会话。
func (s *Server) RemoveAudio(id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	st := s.audioStreams[id]
	delete(s.audioStreams, id)
	s.mu.Unlock()
	if st != nil {
		st.close()
	}
}

func (s *Server) handleAudioRequest(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/a/")
	if trimmed == "" {
		http.NotFound(w, r)
		return
	}
	if strings.Contains(trimmed, "/") {
		parts := strings.SplitN(trimmed, "/", 2)
		id, resource := parts[0], parts[1]
		s.mu.RLock()
		st := s.audioStreams[id]
		s.mu.RUnlock()
		if st == nil || st.hlsPlan == nil {
			http.NotFound(w, r)
			return
		}
		switch resource {
		case "index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = io.WriteString(w, renderAudioHLSPlaylist(*st.hlsPlan))
		case "init.mp4":
			initStart := st.hlsPlan.initStart
			initLen := st.hlsPlan.initEnd - initStart + 1
			if initStart < 0 || initLen <= 0 || initStart+initLen > st.size {
				http.Error(w, "invalid init range", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", st.contentType)
			w.Header().Set("Accept-Ranges", "bytes")
			sr := io.NewSectionReader(st, initStart, initLen)
			http.ServeContent(w, r, "init.mp4", st.modTime, sr)
		case "seg.m4s":
			start, err1 := strconv.ParseInt(r.URL.Query().Get("s"), 10, 64)
			end, err2 := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
			if err1 != nil || err2 != nil || start < 0 || end < start || end >= st.size {
				http.Error(w, "invalid audio segment range", http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", st.contentType)
			w.Header().Set("Accept-Ranges", "bytes")
			sr := io.NewSectionReader(st, start, end-start+1)
			http.ServeContent(w, r, "seg.m4s", st.modTime, sr)
		default:
			http.NotFound(w, r)
		}
		return
	}

	id := trimmed
	id = strings.TrimSuffix(id, ".m4a")
	id = strings.TrimSuffix(id, ".flac")
	if id == "" || strings.Contains(id, "/") {
		http.NotFound(w, r)
		return
	}
	s.mu.RLock()
	st := s.audioStreams[id]
	s.mu.RUnlock()
	if st == nil {
		http.NotFound(w, r)
		return
	}
	ext := st.fileExt
	if ext == "" {
		ext = ".m4a"
	}
	w.Header().Set("Content-Type", st.contentType)
	w.Header().Set("Accept-Ranges", "bytes")
	sr := io.NewSectionReader(st, 0, st.size)
	http.ServeContent(w, r, id+ext, st.modTime, sr)
}

// Register 为指定 DASH 视频流构建纯视频虚拟 HLS 会话并返回 master.m3u8 地址。
// hintPos 表示当前音频进度，用于优先预热该时间点附近的视频分片，加快切进 MV 的首帧出画速度。
func (s *Server) Register(ctx context.Context, streams *bilibili.StreamSet, hintPos time.Duration, refresh RefreshFunc) (string, string, error) {
	if streams == nil || streams.BestVideo == nil {
		return "", "", errors.New("dashhls: missing video stream")
	}

	vPlan, vErr := s.buildTrackPlan(ctx, streams.BestVideo.URLs, streams.BestVideo.InitRange, streams.BestVideo.IndexRange, streams.Duration)
	if vErr != nil {
		return "", "", fmt.Errorf("dashhls: build video plan: %w", vErr)
	}
	vPlan.codec = streams.BestVideo.Codec
	vPlan.width = streams.BestVideo.Width
	vPlan.height = streams.BestVideo.Height
	vPlan.bandwidth = streams.BestVideo.Bandwidth

	planDur := 0.0
	for _, seg := range vPlan.segments {
		if seg.Duration > 0 {
			planDur += seg.Duration
		}
	}
	if planDur <= 0 {
		planDur = float64(streams.Duration)
	}
	startOffset := clampStartOffset(hintPos, planDur)

	id := fmt.Sprintf("s%d", s.seq.Add(1))
	sess := &session{
		id:          id,
		bvid:        streams.BVID,
		cid:         streams.CID,
		refresh:     refresh,
		videoURLs:   append([]string(nil), streams.BestVideo.URLs...),
		videoPlan:   vPlan,
		startOffset: startOffset,
		totalDur:    planDur,
		createdAt:   time.Now(),
		cache:       make(map[string][]byte),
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

	// 异步预热 init 段和当前进度附近分片，缩短切入 MV 的首帧与定位时间。
	go s.prefetchAround(sess, hintPos)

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

func (s *Server) prefetchAround(sess *session, hintPos time.Duration) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	if sess.videoPlan.initEnd >= sess.videoPlan.initStart {
		_, _ = s.fetchRange(ctx, sess, sess.videoPlan.initStart, sess.videoPlan.initEnd)
	}
	if len(sess.videoPlan.segments) == 0 {
		return
	}
	idx := segmentIndexForTime(sess.videoPlan.segments, hintPos)
	seg := sess.videoPlan.segments[idx]
	_, _ = s.fetchRange(ctx, sess, seg.Start, seg.End)
	if idx+1 < len(sess.videoPlan.segments) {
		next := sess.videoPlan.segments[idx+1]
		_, _ = s.fetchRange(ctx, sess, next.Start, next.End)
	}
}

func clampStartOffset(hintPos time.Duration, totalDur float64) float64 {
	sec := hintPos.Seconds()
	if sec <= 0.2 {
		return 0
	}
	if totalDur > 1.5 && sec > totalDur-0.8 {
		sec = totalDur - 0.8
	}
	if sec <= 0.2 {
		return 0
	}
	return sec
}

func segmentIndexForTime(segs []segment, pos time.Duration) int {
	if len(segs) == 0 || pos <= 0 {
		return 0
	}
	target := pos.Seconds()
	acc := 0.0
	for i, seg := range segs {
		dur := seg.Duration
		if dur <= 0 {
			dur = 1.0
		}
		acc += dur
		if target < acc {
			return i
		}
	}
	return len(segs) - 1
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

func (s *Server) fetchRange(ctx context.Context, sess *session, start, end int64) ([]byte, error) {
	key := fmt.Sprintf("v:%d-%d", start, end)
	sess.mu.RLock()
	if cached, ok := sess.cache[key]; ok {
		sess.mu.RUnlock()
		return cached, nil
	}
	urls := append([]string(nil), sess.videoURLs...)
	sess.mu.RUnlock()

	data, err := s.downloadRangeFromURLs(ctx, urls, start, end)
	if err != nil && sess.refresh != nil {
		// 遇到 403 / 链接失效时尝试静默续签并重试。
		if refreshed, rErr := sess.refresh(ctx); rErr == nil && refreshed != nil {
			sess.mu.Lock()
			if refreshed.BestVideo != nil && len(refreshed.BestVideo.URLs) > 0 {
				sess.videoURLs = append([]string(nil), refreshed.BestVideo.URLs...)
			}
			urls = append([]string(nil), sess.videoURLs...)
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
		_, _ = io.WriteString(w, renderMasterPlaylist(sess.videoPlan, sess.startOffset))
	case "video.m3u8":
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, renderMediaPlaylist("v", sess.videoPlan, sess.startOffset))
	case "seg":
		track := r.URL.Query().Get("t")
		start, err1 := strconv.ParseInt(r.URL.Query().Get("s"), 10, 64)
		end, err2 := strconv.ParseInt(r.URL.Query().Get("e"), 10, 64)
		if track != "v" || err1 != nil || err2 != nil || start < 0 || end < start {
			http.Error(w, "invalid segment range", http.StatusBadRequest)
			return
		}
		data, err := s.fetchRange(r.Context(), sess, start, end)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		w.Header().Set("Accept-Ranges", "bytes")
		http.ServeContent(w, r, "seg.m4s", sess.createdAt, bytes.NewReader(data))
	default:
		http.NotFound(w, r)
	}
}

func renderMasterPlaylist(v trackPlan, startOffset float64) string {
	bw := v.bandwidth
	if bw <= 0 {
		bw = 2000000
	}
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	b.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	if startOffset > 0.2 {
		fmt.Fprintf(&b, "#EXT-X-START:TIME-OFFSET=%.3f,PRECISE=YES\n", startOffset)
	}
	fmt.Fprintf(&b, "#EXT-X-STREAM-INF:BANDWIDTH=%d", bw)
	if v.width > 0 && v.height > 0 {
		fmt.Fprintf(&b, ",RESOLUTION=%dx%d", v.width, v.height)
	}
	if v.codec != "" {
		fmt.Fprintf(&b, ",CODECS=\"%s\"", v.codec)
	}
	b.WriteString("\nvideo.m3u8\n")
	return b.String()
}

func renderMediaPlaylist(track string, plan trackPlan, startOffset float64) string {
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
	if startOffset > 0.2 {
		fmt.Fprintf(&b, "#EXT-X-START:TIME-OFFSET=%.3f,PRECISE=YES\n", startOffset)
	}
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

func renderAudioHLSPlaylist(plan trackPlan) string {
	maxDur := 1.0
	for _, seg := range plan.segments {
		if seg.Duration > maxDur {
			maxDur = seg.Duration
		}
	}
	target := max(1, int(math.Ceil(maxDur)))

	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	b.WriteString("#EXT-X-VERSION:7\n")
	b.WriteString("#EXT-X-INDEPENDENT-SEGMENTS\n")
	fmt.Fprintf(&b, "#EXT-X-TARGETDURATION:%d\n", target)
	b.WriteString("#EXT-X-MEDIA-SEQUENCE:0\n")
	b.WriteString("#EXT-X-PLAYLIST-TYPE:VOD\n")
	b.WriteString("#EXT-X-MAP:URI=\"init.mp4\"\n")
	for _, seg := range plan.segments {
		dur := seg.Duration
		if dur <= 0 {
			dur = 1.0
		}
		fmt.Fprintf(&b, "#EXTINF:%.6f,\n", dur)
		fmt.Fprintf(&b, "seg.m4s?s=%d&e=%d\n", seg.Start, seg.End)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}
