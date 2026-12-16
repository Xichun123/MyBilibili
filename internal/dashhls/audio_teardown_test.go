package dashhls

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"
)

// slowReadSeeker 模拟真实远程流：读取较慢，且 Close 会立刻让读取报错。
type slowReadSeeker struct {
	data   []byte
	size   int64
	off    int64
	delay  time.Duration
	mu     sync.Mutex
	closed bool
}

func (s *slowReadSeeker) Read(p []byte) (int, error) {
	time.Sleep(s.delay)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return 0, io.ErrClosedPipe
	}
	if s.off >= s.size {
		return 0, io.EOF
	}
	n := copy(p, s.data[s.off:])
	s.off += int64(n)
	return n, nil
}

func (s *slowReadSeeker) Seek(off int64, whence int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch whence {
	case io.SeekStart:
		s.off = off
	case io.SeekEnd:
		s.off = s.size + off
	case io.SeekCurrent:
		s.off += off
	}
	if s.off < 0 {
		s.off = 0
	}
	return s.off, nil
}

func (s *slowReadSeeker) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

// TestRemoveAudioWhileStreamingDoesNotTruncate 验证在途 Range 请求不会因 RemoveAudio
// 立即关闭底层流而收到截断的响应（引用计数延迟关闭）。
func TestRemoveAudioWhileStreamingDoesNotTruncate(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()

	payload := bytes.Repeat([]byte("abcd"), 1024*1024) // 4MB
	rs := &slowReadSeeker{data: append([]byte(nil), payload...), size: int64(len(payload)), delay: 2 * time.Millisecond}
	id, audioURL, err := srv.RegisterAudio(rs, "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudio: %v", err)
	}

	done := make(chan error, 1)
	started := make(chan struct{})
	go func() {
		resp, err := http.Get(audioURL)
		if err != nil {
			done <- err
			return
		}
		defer resp.Body.Close()
		var got bytes.Buffer
		buf := make([]byte, 4096)
		first := true
		for {
			n, readErr := resp.Body.Read(buf)
			got.Write(buf[:n])
			if first && n > 0 {
				first = false
				close(started)
			}
			if readErr == io.EOF {
				break
			}
			if readErr != nil {
				done <- readErr
				return
			}
			time.Sleep(time.Millisecond) // 模拟慢速消费
		}
		if !bytes.Equal(got.Bytes(), payload) {
			done <- io.ErrUnexpectedEOF
			return
		}
		done <- nil
	}()

	// 等请求体已开始被读取后再注销，确保 RemoveAudio 落在传输中途
	<-started
	time.Sleep(2 * time.Millisecond)
	srv.RemoveAudio(id)

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("in-flight request was truncated: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("in-flight request timed out")
	}
}

// TestServerCloseDoesNotWaitForSlowClient 验证存在慢客户端时 Close 不会卡满 Shutdown 超时。
func TestServerCloseDoesNotWaitForSlowClient(t *testing.T) {
	srv, err := NewServer(nil)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	payload := bytes.Repeat([]byte{0x5a}, 64<<20)
	_, audioURL, err := srv.RegisterAudio(bytes.NewReader(payload), "audio/mp4")
	if err != nil {
		t.Fatalf("RegisterAudio: %v", err)
	}
	// 用原始 TCP 连接发起 Range 请求并设置极小的接收窗口、完全不读响应，制造写阻塞的慢客户端。
	u, err := url.Parse(audioURL)
	if err != nil {
		t.Fatalf("parse url: %v", err)
	}
	rawConn, err := net.DialTimeout("tcp", u.Host, 2*time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer rawConn.Close()
	if tc, ok := rawConn.(*net.TCPConn); ok {
		_ = tc.SetReadBuffer(4096)
	}
	req := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\nRange: bytes=0-%d\r\n\r\n", u.RequestURI(), u.Host, len(payload)-1)
	if _, err := rawConn.Write([]byte(req)); err != nil {
		t.Fatalf("write req: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // 让服务端开始写响应并阻塞

	start := time.Now()
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("Close took %v, expected fast return", elapsed)
	}
}
