package webdav

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/library"
)

type fakeWebDAVServer struct {
	mu    sync.Mutex
	user  string
	pass  string
	dirs  map[string]bool
	files map[string][]byte
}

func newFakeWebDAVServer(user, pass string) (*fakeWebDAVServer, *httptest.Server) {
	fs := &fakeWebDAVServer{
		user: user,
		pass: pass,
		dirs: map[string]bool{
			"/":    true,
			"/dav": true,
		},
		files: make(map[string][]byte),
	}
	srv := httptest.NewServer(http.HandlerFunc(fs.serveHTTP))
	return fs, srv
}

func (f *fakeWebDAVServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || u != f.user || p != f.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	clean := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))

	f.mu.Lock()
	defer f.mu.Unlock()

	switch r.Method {
	case "PROPFIND":
		if f.dirs[clean] {
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<multistatus/>`))
			return
		}
		if _, ok := f.files[clean]; ok {
			w.WriteHeader(http.StatusMultiStatus)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case "MKCOL":
		if f.dirs[clean] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parent := path.Dir(clean)
		if !f.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.dirs[clean] = true
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		data, ok := f.files[clean]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	case http.MethodPut:
		parent := path.Dir(clean)
		if !f.dirs[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.files[clean] = body
		w.WriteHeader(http.StatusCreated)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestWebDAVTwoDeviceSyncAndAuth(t *testing.T) {
	fake, srv := newFakeWebDAVServer("alice", "secret-app-pwd")
	defer srv.Close()

	// 1. 错误密码应返回明确 401 提示
	badClient, err := NewClient(library.WebDAVConfig{
		Endpoint:  srv.URL + "/dav/",
		Username:  "alice",
		Password:  "wrong",
		RemoteDir: "/apps/MyBilibili",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := badClient.TestConnection(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 auth error, got %v", err)
	}

	// 2. 正确凭据连接测试与双端（Mac + Android）双向同步
	cfg := library.WebDAVConfig{
		Enabled:   true,
		Endpoint:  srv.URL + "/dav/",
		Username:  "alice",
		Password:  "secret-app-pwd",
		RemoteDir: "/apps/MyBilibili",
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	tmp := t.TempDir()
	storeMac, err := library.Open(filepath.Join(tmp, "mac.json"))
	if err != nil {
		t.Fatalf("open mac store: %v", err)
	}
	storeAndroid, err := library.Open(filepath.Join(tmp, "android.json"))
	if err != nil {
		t.Fatalf("open android store: %v", err)
	}

	// Mac 写入敏感 Cookie、新建歌单、喜欢歌曲 A、调整歌词偏移
	_ = storeMac.SaveSession(bilibili.Session{SESSDATA: "DO_NOT_UPLOAD_COOKIE"})
	trackA := bilibili.Track{BVID: "BV1MAC", CID: 101, Title: "夜曲"}
	trackB := bilibili.Track{BVID: "BV1AND", CID: 202, Title: "稻香"}
	plMac, err := storeMac.CreatePlaylist("通勤歌单", []bilibili.Track{trackA})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	_, _ = storeMac.ToggleFavorite(trackA)
	_ = storeMac.SetLyricOffset(trackA.Key(), 1.5)

	// Mac 首次同步（自动逐级 MKCOL /dav/apps 与 /dav/apps/MyBilibili 并上传）
	res1, err := client.Sync(context.Background(), storeMac)
	if err != nil {
		t.Fatalf("Mac first sync: %v", err)
	}
	if res1.RemoteFound || res1.Playlists != 1 || res1.Favorites != 1 {
		t.Fatalf("unexpected res1: %+v", res1)
	}

	// 验证上传到 WebDAV 的 JSON 绝不包含 B 站 Cookie 或 WebDAV 密码
	fake.mu.Lock()
	uploaded := string(fake.files["/dav/apps/MyBilibili/mybilibili-sync.json"])
	fake.mu.Unlock()
	if strings.Contains(uploaded, "DO_NOT_UPLOAD_COOKIE") || strings.Contains(uploaded, "secret-app-pwd") {
		t.Fatalf("sensitive credentials leaked into WebDAV payload!")
	}

	// Android 在同步前独立喜欢歌曲 B，再执行双向同步 -> 应同时拥有 Mac 歌单、A 与 B、歌词偏移
	time.Sleep(10 * time.Millisecond)
	_, _ = storeAndroid.ToggleFavorite(trackB)
	res2, err := client.Sync(context.Background(), storeAndroid)
	if err != nil {
		t.Fatalf("Android sync: %v", err)
	}
	if !res2.RemoteFound || res2.Playlists != 1 || res2.Favorites != 2 || res2.LyricOffsets != 1 {
		t.Fatalf("unexpected res2: %+v", res2)
	}
	if !storeAndroid.IsFavorite(trackA.Key()) || !storeAndroid.IsFavorite(trackB.Key()) {
		t.Fatalf("Android missing merged favorites")
	}
	if storeAndroid.LyricOffset(trackA.Key()) != 1.5 {
		t.Fatalf("Android missing synced lyric offset, got %v", storeAndroid.LyricOffset(trackA.Key()))
	}

	// Android 给同步过来的歌单加歌，Mac 再同步 -> Mac 应拿到新歌和喜欢歌曲 B
	time.Sleep(10 * time.Millisecond)
	if err := storeAndroid.AddTrackToPlaylist(plMac.ID, trackB); err != nil {
		t.Fatalf("Android AddTrackToPlaylist: %v", err)
	}
	if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
		t.Fatalf("Android second sync: %v", err)
	}
	if _, err := client.Sync(context.Background(), storeMac); err != nil {
		t.Fatalf("Mac second sync: %v", err)
	}

	macPls := storeMac.Playlists()
	if len(macPls) != 1 || len(macPls[0].Tracks) != 2 {
		t.Fatalf("expected Mac playlist to receive Android track, got %+v", macPls)
	}
	if !storeMac.IsFavorite(trackB.Key()) {
		t.Fatalf("expected Mac to receive Android favorite B")
	}

	// 3. 测试显式 Push & Pull
	_ = storeMac.DeletePlaylist(plMac.ID)
	if _, err := client.Push(context.Background(), storeMac); err != nil {
		t.Fatalf("Push: %v", err)
	}
	if _, err := client.Pull(context.Background(), storeAndroid); err != nil {
		t.Fatalf("Pull: %v", err)
	}
	if len(storeAndroid.Playlists()) != 0 {
		t.Fatalf("expected Android playlists empty after Pull, got %d", len(storeAndroid.Playlists()))
	}
}
