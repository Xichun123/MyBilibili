package roomserver

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestWSRejectsCrossOriginBrowser 验证来自非白名单浏览器 Origin 的 WebSocket 连接会被拒绝，
// 防止任意网页跨域连入房间服务。
func TestWSRejectsCrossOriginBrowser(t *testing.T) {
	hub := NewHub(Config{})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: map[string][]string{"Origin": {"https://evil.example"}},
	})
	if err == nil {
		t.Fatal("expected cross-origin websocket to be rejected")
	}
	if resp == nil || resp.StatusCode != 403 {
		t.Fatalf("expected 403 for cross-origin, got resp=%v err=%v", resp, err)
	}
}
