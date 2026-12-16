package dashhls

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestDecodeSIDXAndRenderPlaylists(t *testing.T) {
	// 构造一个标准 version=0、包含 2 个分片的 sidx box。
	box := make([]byte, 32+24)
	binary.BigEndian.PutUint32(box[0:4], uint32(len(box)))
	copy(box[4:8], "sidx")
	box[8] = 0                                   // version 0
	binary.BigEndian.PutUint32(box[12:16], 1)    // reference_ID
	binary.BigEndian.PutUint32(box[16:20], 1000) // timescale = 1000
	binary.BigEndian.PutUint32(box[20:24], 0)    // earliest_presentation_time
	binary.BigEndian.PutUint32(box[24:28], 100)  // first_offset = 100
	binary.BigEndian.PutUint16(box[30:32], 2)    // reference_count = 2

	// ref 1: size 5000, duration 4500ms
	binary.BigEndian.PutUint32(box[32:36], 5000)
	binary.BigEndian.PutUint32(box[36:40], 4500)
	// ref 2: size 6000, duration 5000ms
	binary.BigEndian.PutUint32(box[44:48], 6000)
	binary.BigEndian.PutUint32(box[48:52], 5000)

	segs, err := parseSIDX(box, 2000)
	if err != nil {
		t.Fatalf("parseSIDX error: %v", err)
	}
	if len(segs) != 2 {
		t.Fatalf("expected 2 segments, got %d", len(segs))
	}
	if segs[0].Start != 2100 || segs[0].End != 7099 || segs[0].Duration != 4.5 {
		t.Fatalf("unexpected seg[0]: %+v", segs[0])
	}
	if segs[1].Start != 7100 || segs[1].End != 13099 || segs[1].Duration != 5.0 {
		t.Fatalf("unexpected seg[1]: %+v", segs[1])
	}

	media := renderMediaPlaylist("v", trackPlan{initStart: 0, initEnd: 800, segments: segs}, 4.25)
	if strings.Contains(media, "EXT-X-BYTERANGE") {
		t.Fatalf("playlist must not use EXT-X-BYTERANGE for cross-platform compatibility")
	}
	if !strings.Contains(media, "#EXT-X-START:TIME-OFFSET=4.250,PRECISE=YES") {
		t.Fatalf("expected EXT-X-START tag in media playlist:\n%s", media)
	}
	if !strings.Contains(media, `URI="seg?t=v&s=0&e=800"`) || !strings.Contains(media, "seg?t=v&s=2100&e=7099") {
		t.Fatalf("unexpected playlist:\n%s", media)
	}

	master := renderMasterPlaylist(trackPlan{codec: "avc1.640028", width: 1920, height: 1080, bandwidth: 2500000}, 4.25)
	if strings.Contains(master, "TYPE=AUDIO") || !strings.Contains(master, "video.m3u8") || !strings.Contains(master, "#EXT-X-START:TIME-OFFSET=4.250,PRECISE=YES") {
		t.Fatalf("expected video-only master playlist with EXT-X-START:\n%s", master)
	}
	if got := segmentIndexForTime(segs, 0); got != 0 {
		t.Fatalf("expected index 0 at 0s, got %d", got)
	}
	if got := segmentIndexForTime(segs, 5*time.Second); got != 1 {
		t.Fatalf("expected index 1 at 5s, got %d", got)
	}
	if got := segmentIndexForTime(segs, 99*time.Second); got != 1 {
		t.Fatalf("expected last index 1 past end, got %d", got)
	}
}

func TestAudioRangeEndpoint(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	payload := make([]byte, 4096)
	for i := range payload {
		payload[i] = byte((i * 31) % 251)
	}
	id, audioURL, err := srv.RegisterAudio(bytes.NewReader(payload), "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudio: %v", err)
	}

	// 1. 全量 GET 应返回 200 且字节一致。
	resp, err := http.Get(audioURL)
	if err != nil {
		t.Fatalf("GET audio: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, payload) {
		t.Fatalf("unexpected full response: status=%d len=%d", resp.StatusCode, len(body))
	}

	// 2. 并发 Range 请求应返回 206 且内容精确无竞态。
	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		start := i * 256
		end := start + 199
		go func(s, e int) {
			defer wg.Done()
			req, _ := http.NewRequest(http.MethodGet, audioURL, nil)
			req.Header.Set("Range", "bytes="+strings.Join([]string{strconv.Itoa(s), strconv.Itoa(e)}, "-"))
			r, err := http.DefaultClient.Do(req)
			if err != nil {
				errCh <- err
				return
			}
			got, _ := io.ReadAll(r.Body)
			r.Body.Close()
			if r.StatusCode != http.StatusPartialContent || !bytes.Equal(got, payload[s:e+1]) {
				errCh <- io.ErrUnexpectedEOF
			}
		}(start, end)
	}
	wg.Wait()
	close(errCh)
	for e := range errCh {
		t.Fatalf("concurrent range failed: %v", e)
	}

	// 3. 注销后应返回 404。
	srv.RemoveAudio(id)
	resp2, err := http.Get(audioURL)
	if err != nil {
		t.Fatalf("GET after remove: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after RemoveAudio, got %d", resp2.StatusCode)
	}
}

func buildSyntheticFMP4Audio(seg0, seg1 []byte) (full []byte, initBytes []byte) {
	ftyp := make([]byte, 24)
	binary.BigEndian.PutUint32(ftyp[0:4], uint32(len(ftyp)))
	copy(ftyp[4:8], "ftyp")
	copy(ftyp[8:12], "iso5")

	moov := make([]byte, 32)
	binary.BigEndian.PutUint32(moov[0:4], uint32(len(moov)))
	copy(moov[4:8], "moov")
	for i := 8; i < len(moov); i++ {
		moov[i] = byte(i)
	}

	sidx := make([]byte, 32+24)
	binary.BigEndian.PutUint32(sidx[0:4], uint32(len(sidx)))
	copy(sidx[4:8], "sidx")
	sidx[8] = 0                                   // version 0
	binary.BigEndian.PutUint32(sidx[12:16], 1)    // reference_ID
	binary.BigEndian.PutUint32(sidx[16:20], 1000) // timescale = 1000
	binary.BigEndian.PutUint32(sidx[20:24], 0)    // earliest_presentation_time
	binary.BigEndian.PutUint32(sidx[24:28], 0)    // first_offset = 0
	binary.BigEndian.PutUint16(sidx[30:32], 2)    // reference_count = 2
	binary.BigEndian.PutUint32(sidx[32:36], uint32(len(seg0)))
	binary.BigEndian.PutUint32(sidx[36:40], 4200) // 4.2s
	binary.BigEndian.PutUint32(sidx[44:48], uint32(len(seg1)))
	binary.BigEndian.PutUint32(sidx[48:52], 5800) // 5.8s

	initBytes = append(append([]byte(nil), ftyp...), moov...)
	full = append(append([]byte(nil), initBytes...), sidx...)
	full = append(full, seg0...)
	full = append(full, seg1...)
	return full, initBytes
}

func TestAudioHLSEndpointForIOS(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	seg0 := bytes.Repeat([]byte("A"), 512)
	seg1 := bytes.Repeat([]byte("B"), 768)
	full, wantInit := buildSyntheticFMP4Audio(seg0, seg1)

	id, hlsURL, err := srv.RegisterAudioHLS(bytes.NewReader(full), "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudioHLS: %v", err)
	}
	if !strings.HasSuffix(hlsURL, "/index.m3u8") {
		t.Fatalf("expected virtual HLS index.m3u8 URL, got %q", hlsURL)
	}

	// 1. 拉取虚拟 HLS 播放列表，应包含 EXT-X-MAP 与 2 个分片。
	resp, err := http.Get(hlsURL)
	if err != nil {
		t.Fatalf("GET index.m3u8: %v", err)
	}
	playlistBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	playlist := string(playlistBytes)
	if resp.StatusCode != http.StatusOK ||
		!strings.Contains(playlist, `#EXT-X-MAP:URI="init.mp4"`) ||
		!strings.Contains(playlist, "#EXTINF:4.200000,") ||
		!strings.Contains(playlist, "#EXTINF:5.800000,") ||
		!strings.Contains(playlist, "#EXT-X-TARGETDURATION:6") ||
		!strings.Contains(playlist, "#EXT-X-ENDLIST") {
		t.Fatalf("unexpected audio HLS playlist (status=%d):\n%s", resp.StatusCode, playlist)
	}

	base := strings.TrimSuffix(hlsURL, "index.m3u8")

	// 2. 拉取 init.mp4（含 Range 206 请求）。
	initResp, err := http.Get(base + "init.mp4")
	if err != nil {
		t.Fatalf("GET init.mp4: %v", err)
	}
	gotInit, _ := io.ReadAll(initResp.Body)
	initResp.Body.Close()
	if initResp.StatusCode != http.StatusOK || !bytes.Equal(gotInit, wantInit) {
		t.Fatalf("init.mp4 mismatch: status=%d got=%d want=%d", initResp.StatusCode, len(gotInit), len(wantInit))
	}

	// 3. 解析播放列表中的两个 seg.m4s URL 并校验精确字节与 Range 206。
	var segURIs []string
	for _, line := range strings.Split(playlist, "\n") {
		if strings.HasPrefix(line, "seg.m4s?") {
			segURIs = append(segURIs, line)
		}
	}
	if len(segURIs) != 2 {
		t.Fatalf("expected 2 segment URIs, got %v", segURIs)
	}
	for i, want := range [][]byte{seg0, seg1} {
		r, err := http.Get(base + segURIs[i])
		if err != nil {
			t.Fatalf("GET seg %d: %v", i, err)
		}
		got, _ := io.ReadAll(r.Body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || !bytes.Equal(got, want) {
			t.Fatalf("seg %d mismatch: status=%d len=%d want=%d", i, r.StatusCode, len(got), len(want))
		}
	}
	rangeReq, _ := http.NewRequest(http.MethodGet, base+segURIs[1], nil)
	rangeReq.Header.Set("Range", "bytes=10-109")
	rangeResp, err := http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatalf("Range GET seg 1: %v", err)
	}
	rangeBody, _ := io.ReadAll(rangeResp.Body)
	rangeResp.Body.Close()
	if rangeResp.StatusCode != http.StatusPartialContent || !bytes.Equal(rangeBody, seg1[10:110]) {
		t.Fatalf("expected 206 partial segment, status=%d len=%d", rangeResp.StatusCode, len(rangeBody))
	}

	// 4. 非 fMP4（如裸 FLAC 或无 sidx M4A）应平滑回退到直连 Range 端点。
	rawFlac := append([]byte("fLaC"), bytes.Repeat([]byte{0x42}, 256)...)
	flacID, flacURL, err := srv.RegisterAudioHLS(bytes.NewReader(rawFlac), "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudioHLS raw flac: %v", err)
	}
	if !strings.HasSuffix(flacURL, ".flac") {
		t.Fatalf("expected .flac fallback URL, got %q", flacURL)
	}
	fResp, err := http.Get(flacURL)
	if err != nil {
		t.Fatalf("GET raw flac: %v", err)
	}
	fBody, _ := io.ReadAll(fResp.Body)
	fResp.Body.Close()
	if fResp.StatusCode != http.StatusOK || !bytes.Equal(fBody, rawFlac) || fResp.Header.Get("Content-Type") != "audio/flac" {
		t.Fatalf("unexpected raw flac fallback: status=%d ct=%q len=%d", fResp.StatusCode, fResp.Header.Get("Content-Type"), len(fBody))
	}
	srv.RemoveAudio(flacID)

	// 5. 注销后 index.m3u8 与 seg 均应返回 404。
	srv.RemoveAudio(id)
	after, err := http.Get(hlsURL)
	if err != nil {
		t.Fatalf("GET after remove: %v", err)
	}
	after.Body.Close()
	if after.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after RemoveAudio, got %d", after.StatusCode)
	}
}

type blockingReadSeeker struct {
	size      int64
	inReadAt  chan struct{}
	closedCh  chan struct{}
	closeOnce sync.Once
	closed    atomic.Bool
}

func (b *blockingReadSeeker) Read(p []byte) (int, error) {
	return 0, io.EOF
}

func (b *blockingReadSeeker) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekEnd:
		return b.size + offset, nil
	case io.SeekStart:
		return offset, nil
	default:
		return 0, nil
	}
}

func (b *blockingReadSeeker) ReadAt(p []byte, off int64) (int, error) {
	select {
	case b.inReadAt <- struct{}{}:
	default:
	}
	<-b.closedCh
	return 0, io.ErrClosedPipe
}

func (b *blockingReadSeeker) Close() error {
	b.closed.Store(true)
	b.closeOnce.Do(func() {
		close(b.closedCh)
	})
	return nil
}

func TestRemoveAudioInterruptsBlockedReadAtImmediately(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	rs := &blockingReadSeeker{
		size:     4096,
		inReadAt: make(chan struct{}, 1),
		closedCh: make(chan struct{}),
	}
	id, audioURL, err := srv.RegisterAudio(rs, "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudio: %v", err)
	}

	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		resp, err := http.Get(audioURL)
		if err == nil {
			_, _ = io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	}()

	select {
	case <-rs.inReadAt:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for HTTP handler to enter ReadAt")
	}

	removeDone := make(chan struct{})
	go func() {
		srv.RemoveAudio(id)
		close(removeDone)
	}()

	select {
	case <-removeDone:
	case <-time.After(500 * time.Millisecond):
		_ = rs.Close()
		t.Fatalf("RemoveAudio deadlocked/blocked waiting for in-flight ReadAt")
	}

	if !rs.closed.Load() {
		t.Fatalf("expected underlying reader Close() to be called")
	}
	select {
	case <-reqDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("in-flight HTTP request did not unblock after RemoveAudio")
	}
}

func TestProbeAudioContainerEdgeCases(t *testing.T) {
	// 1. size32 == 1 with extSize < 16 must bail cleanly without overwriting contentType.
	smallExt := make([]byte, 32)
	binary.BigEndian.PutUint32(smallExt[0:4], 1)
	copy(smallExt[4:8], "free")
	binary.BigEndian.PutUint64(smallExt[8:16], 12)
	if plan, ext, ct := probeAudioContainer(bytes.NewReader(smallExt), int64(len(smallExt))); plan != nil || ext != "" || ct != "" {
		t.Fatalf("expected empty probe for invalid extSize<16, got plan=%v ext=%q ct=%q", plan, ext, ct)
	}

	// 2. size32 == 1 with uint64 overflow sizes must not overflow offset+boxSize.
	for _, huge := range []uint64{math.MaxUint64, math.MaxInt64, math.MaxInt64 + 1} {
		overflowBox := make([]byte, 32)
		binary.BigEndian.PutUint32(overflowBox[0:4], 1)
		copy(overflowBox[4:8], "free")
		binary.BigEndian.PutUint64(overflowBox[8:16], huge)
		if plan, ext, ct := probeAudioContainer(bytes.NewReader(overflowBox), int64(len(overflowBox))); plan != nil || ext != "" || ct != "" {
			t.Fatalf("expected empty probe for huge extSize=%d, got plan=%v ext=%q ct=%q", huge, plan, ext, ct)
		}
	}

	// 3. Non-MP4 payload (e.g. MP3) must return empty ext/ct and preserve caller Content-Type.
	mp3 := append([]byte("ID3\x03\x00\x00\x00\x00\x00\x00"), bytes.Repeat([]byte{0xFF}, 64)...)
	if plan, ext, ct := probeAudioContainer(bytes.NewReader(mp3), int64(len(mp3))); plan != nil || ext != "" || ct != "" {
		t.Fatalf("expected empty probe for non-MP4 stream, got plan=%v ext=%q ct=%q", plan, ext, ct)
	}

	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	id, u, err := srv.RegisterAudioHLS(bytes.NewReader(mp3), "audio/mpeg")
	if err != nil {
		t.Fatalf("RegisterAudioHLS mp3: %v", err)
	}
	defer srv.RemoveAudio(id)
	resp, err := http.Get(u)
	if err != nil {
		t.Fatalf("GET mp3 fallback: %v", err)
	}
	resp.Body.Close()
	if gotCT := resp.Header.Get("Content-Type"); gotCT != "audio/mpeg" {
		t.Fatalf("expected caller Content-Type audio/mpeg preserved, got %q", gotCT)
	}
}

func TestLiveDashHLSProxy(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to test live Bilibili DASH->HLS proxy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	client := bilibili.NewClient()
	tracks, err := client.SearchVideos(ctx, "夜曲 周杰伦", 1)
	if err != nil || len(tracks) == 0 {
		t.Fatalf("SearchVideos: %v (len=%d)", err, len(tracks))
	}
	streams, err := client.PlayURL(ctx, tracks[0].BVID, 0)
	if err != nil {
		t.Fatalf("PlayURL: %v", err)
	}

	srv, err := NewServer(client.HTTPClient())
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	_, masterURL, err := srv.Register(ctx, streams, 10*time.Second, nil)
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	resp, err := http.Get(masterURL)
	if err != nil {
		t.Fatalf("GET master.m3u8: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "video.m3u8") {
		t.Fatalf("unexpected master.m3u8 (%d):\n%s", resp.StatusCode, string(body))
	}

	videoURL := strings.Replace(masterURL, "master.m3u8", "video.m3u8", 1)
	vResp, err := http.Get(videoURL)
	if err != nil {
		t.Fatalf("GET video.m3u8: %v", err)
	}
	vBody, _ := io.ReadAll(vResp.Body)
	vResp.Body.Close()
	if vResp.StatusCode != 200 || !strings.Contains(string(vBody), "#EXT-X-MAP") {
		t.Fatalf("unexpected video.m3u8 (%d):\n%s", vResp.StatusCode, string(vBody))
	}
	t.Logf("Live dashhls verified: master & video playlists ready (%d lines)", strings.Count(string(vBody), "\n"))
}
