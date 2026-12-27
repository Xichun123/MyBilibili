package roomserver

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"mybilibili/internal/roomproto"
)

// TestJoinRequiresConnSecretToReplaceOwner 验证：仅凭公开的成员 ID（房主 clientID）
// 不能接管房间；必须携带服务端签发的一次性 secret 才允许断线重连替换旧连接。
func TestJoinRequiresConnSecretToReplaceOwner(t *testing.T) {
	hub := NewHub(Config{})
	srv := httptest.NewServer(hub)
	defer srv.Close()
	defer hub.Close()

	host := dialTestClient(t, srv.URL)
	sendClientMsg(t, host, roomproto.ClientMessage{
		Type:     roomproto.MsgHelloCreate,
		ClientID: "host-public-id",
		Nickname: "Host",
	})
	welcome := readServerMsg(t, host)
	if welcome.Type != roomproto.SrvWelcome {
		t.Fatalf("host create failed: %+v", welcome)
	}
	if welcome.Secret == "" {
		t.Fatalf("expected server-issued secret in welcome")
	}
	roomCode := welcome.State.Code

	// 攻击者用与房主相同的 clientID 且不带 secret 尝试加入
	attacker := dialTestClient(t, srv.URL)
	sendClientMsg(t, attacker, roomproto.ClientMessage{
		Type:     roomproto.MsgHelloJoin,
		Code:     roomCode,
		ClientID: "host-public-id",
		Nickname: "FakeHost",
	})
	// 服务器应把它当作新成员（分配新的服务端 ID），且返回独立 secret
	resp := readServerMsg(t, attacker)
	if resp.Type != roomproto.SrvWelcome {
		t.Fatalf("attacker join rejected unexpectedly: %+v", resp)
	}
	if resp.MemberID == "host-public-id" {
		t.Fatalf("attacker must not obtain public host id without secret, got %q", resp.MemberID)
	}
	if resp.Secret == welcome.Secret || resp.Secret == "" {
		t.Fatalf("attacker must receive its own fresh secret, got %q", resp.Secret)
	}
	if resp.State != nil {
		for _, m := range resp.State.Members {
			if m.Nickname == "FakeHost" && m.ID == "host-public-id" {
				t.Fatalf("attacker impersonated host member: %+v", m)
			}
		}
		if resp.State.HostID != "host-public-id" {
			t.Fatalf("host ownership changed unexpectedly: %q", resp.State.HostID)
		}
	}

	// 合法重连：携带原 secret 可替换旧连接并保持房主身份
	reconnect := dialTestClient(t, srv.URL)
	sendClientMsg(t, reconnect, roomproto.ClientMessage{
		Type:     roomproto.MsgHelloJoin,
		Code:     roomCode,
		ClientID: "host-public-id",
		Secret:   welcome.Secret,
		Nickname: "Host",
	})
	w2 := readServerMsg(t, reconnect)
	if w2.Type != roomproto.SrvWelcome {
		t.Fatalf("legit reconnect failed: %+v", w2)
	}
	if w2.MemberID != "host-public-id" {
		t.Fatalf("legit reconnect should keep host id, got %q", w2.MemberID)
	}
	if w2.State == nil || w2.State.HostID != "host-public-id" {
		t.Fatalf("legit reconnect must retain host ownership")
	}
	if w2.Secret != welcome.Secret {
		t.Fatalf("reconnect should inherit the same secret")
	}
}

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
	if err == nil || resp == nil || resp.StatusCode != 403 {
		t.Fatalf("expected 403 for cross-origin, got resp=%v err=%v", resp, err)
	}
}
