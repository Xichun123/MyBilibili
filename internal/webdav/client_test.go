package webdav

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	mu                  sync.Mutex
	user                string
	pass                string
	dirs                map[string]bool
	files               map[string][]byte
	etags               map[string]string
	seq                 int
	putCount            int
	put412Count         int
	rejectCondPutStatus int
	onAfterGet          func(cleanPath string)
}

func newFakeWebDAVServer(user, pass string) (*fakeWebDAVServer, *httptest.Server) {
	fs := &fakeWebDAVServer{
		user:  user,
		pass:  pass,
		dirs:  map[string]bool{"/": true, "/dav": true},
		files: make(map[string][]byte),
		etags: make(map[string]string),
	}
	return fs, httptest.NewServer(http.HandlerFunc(fs.serveHTTP))
}

func (f *fakeWebDAVServer) serveHTTP(w http.ResponseWriter, r *http.Request) {
	u, p, ok := r.BasicAuth()
	if !ok || u != f.user || p != f.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	clean := path.Clean("/" + strings.TrimPrefix(r.URL.Path, "/"))
	f.mu.Lock()

	switch r.Method {
	case "PROPFIND":
		_, isFile := f.files[clean]
		isDir := f.dirs[clean]
		f.mu.Unlock()
		if isDir || isFile {
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<multistatus/>`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	case "MKCOL":
		if f.dirs[clean] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		if !f.dirs[path.Dir(clean)] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.dirs[clean] = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		data, exists := f.files[clean]
		etag := f.etags[clean]
		hook := f.onAfterGet
		f.mu.Unlock()
		if !exists {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		if hook != nil {
			hook(clean)
		}
	case http.MethodPut:
		if !f.dirs[path.Dir(clean)] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			return
		}
		_, exists := f.files[clean]
		curETag := f.etags[clean]
		if f.rejectCondPutStatus > 0 && (r.Header.Get("If-None-Match") != "" || r.Header.Get("If-Match") != "") {
			status := f.rejectCondPutStatus
			f.mu.Unlock()
			w.WriteHeader(status)
			return
		}
		if (r.Header.Get("If-None-Match") == "*" && exists) ||
			(strings.TrimSpace(r.Header.Get("If-Match")) != "" && strings.TrimSpace(r.Header.Get("If-Match")) != curETag) {
			f.put412Count++
			f.mu.Unlock()
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			f.mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		f.seq++
		f.putCount++
		f.files[clean] = body
		f.etags[clean] = fmt.Sprintf(`"v%d"`, f.seq)
		w.Header().Set("ETag", f.etags[clean])
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	default:
		f.mu.Unlock()
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func TestWebDAVTwoDeviceSyncAndAuth(t *testing.T) {
	fake, srv := newFakeWebDAVServer("alice", "secret-app-pwd")
	defer srv.Close()

	badClient, err := NewClient(library.WebDAVConfig{
		Endpoint: srv.URL + "/dav/", Username: "alice", Password: "wrong", RemoteDir: "/apps/MyBilibili",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := badClient.TestConnection(context.Background()); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("expected 401 auth error, got %v", err)
	}

	client, err := NewClient(library.WebDAVConfig{
		Enabled: true, Endpoint: srv.URL + "/dav/", Username: "alice", Password: "secret-app-pwd", RemoteDir: "/apps/MyBilibili",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if err := client.TestConnection(context.Background()); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	tmp := t.TempDir()
	storeMac, _ := library.Open(filepath.Join(tmp, "mac.json"))
	storeAndroid, _ := library.Open(filepath.Join(tmp, "android.json"))

	_ = storeMac.SaveSession(bilibili.Session{SESSDATA: "DO_NOT_UPLOAD_COOKIE"})
	trackA := bilibili.Track{BVID: "BV1MAC", CID: 101, Title: "夜曲"}
	trackB := bilibili.Track{BVID: "BV1AND", CID: 202, Title: "稻香"}
	plMac, _ := storeMac.CreatePlaylist("通勤歌单", []bilibili.Track{trackA})
	_, _ = storeMac.ToggleFavorite(trackA)
	_ = storeMac.SetLyricOffset(trackA.Key(), 1.5)
	_ = storeMac.SetTrackMetaOverride(trackA, library.TrackMetaOverride{Title: "夜曲", Artist: "周杰伦", Source: "manual"})

	// Mac 首次同步（自动逐级 MKCOL 并上传）
	res1, err := client.Sync(context.Background(), storeMac)
	if err != nil || res1.RemoteFound || res1.Playlists != 1 || res1.Favorites != 1 || res1.TrackMetaOverrides != 1 {
		t.Fatalf("Mac first sync: res=%+v err=%v", res1, err)
	}

	// 敏感凭据绝不能进入云端 JSON
	fake.mu.Lock()
	uploaded := string(fake.files["/dav/apps/MyBilibili/mybilibili-sync.json"])
	fake.mu.Unlock()
	if strings.Contains(uploaded, "DO_NOT_UPLOAD_COOKIE") || strings.Contains(uploaded, "secret-app-pwd") {
		t.Fatalf("sensitive credentials leaked into WebDAV payload")
	}

	// Android 独立喜欢 B 后双向同步 -> 合并歌单、喜欢、歌词偏移与自定义歌名
	time.Sleep(10 * time.Millisecond)
	_, _ = storeAndroid.ToggleFavorite(trackB)
	res2, err := client.Sync(context.Background(), storeAndroid)
	if err != nil || !res2.RemoteFound || res2.Playlists != 1 || res2.Favorites != 2 || res2.TrackMetaOverrides != 1 || res2.LyricOffsets != 1 {
		t.Fatalf("Android sync: res=%+v err=%v", res2, err)
	}
	if !storeAndroid.IsFavorite(trackA.Key()) || !storeAndroid.IsFavorite(trackB.Key()) || storeAndroid.LyricOffset(trackA.Key()) != 1.5 {
		t.Fatalf("Android missing merged library data")
	}
	if gotMeta, ok := storeAndroid.TrackMetaOverrideForTrack(trackA); !ok || gotMeta.Title != "夜曲" || gotMeta.Artist != "周杰伦" {
		t.Fatalf("Android missing synced track meta override: ok=%v meta=%+v", ok, gotMeta)
	}

	// Android 往歌单加歌并回传，Mac 同步后拉回且再同步不触发冗余 PUT
	time.Sleep(10 * time.Millisecond)
	_ = storeAndroid.AddTrackToPlaylist(plMac.ID, trackB)
	if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
		t.Fatalf("Android second sync: %v", err)
	}
	fake.mu.Lock()
	putsBeforeCatchUp := fake.putCount
	fake.mu.Unlock()
	if _, err := client.Sync(context.Background(), storeMac); err != nil {
		t.Fatalf("Mac second sync: %v", err)
	}
	if pls := storeMac.Playlists(); len(pls) != 1 || len(pls[0].Tracks) != 2 || !storeMac.IsFavorite(trackB.Key()) {
		t.Fatalf("expected Mac to receive Android edits: pls=%+v", pls)
	}
	fake.mu.Lock()
	putsAfterCatchUp := fake.putCount
	fake.mu.Unlock()
	if putsAfterCatchUp != putsBeforeCatchUp {
		t.Fatalf("expected Mac catch-up sync to skip redundant PUT: %d -> %d", putsBeforeCatchUp, putsAfterCatchUp)
	}

	// 显式 Push & Pull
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

func TestWebDAVConditionalPutFallbackDetectsConcurrentWrite(t *testing.T) {
	newClient := func(srvURL string) *Client {
		c, err := NewClient(library.WebDAVConfig{
			Enabled: true, Endpoint: srvURL + "/dav/", Username: "alice", Password: "secret", RemoteDir: "/MyBilibili",
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}
		return c
	}

	t.Run("If-Match 501 fallback detects ETag change", func(t *testing.T) {
		fake, srv := newFakeWebDAVServer("alice", "secret")
		defer srv.Close()
		fake.rejectCondPutStatus = http.StatusNotImplemented
		client := newClient(srv.URL)

		tmp := t.TempDir()
		storeMac, _ := library.Open(filepath.Join(tmp, "mac.json"))
		storeAndroid, _ := library.Open(filepath.Join(tmp, "android.json"))
		pl, _ := storeMac.CreatePlaylist("共享", []bilibili.Track{{BVID: "BV1A", CID: 1, Title: "A"}})
		_, _ = client.Sync(context.Background(), storeMac)
		_, _ = client.Sync(context.Background(), storeAndroid)

		time.Sleep(5 * time.Millisecond)
		_ = storeMac.AddTrackToPlaylist(pl.ID, bilibili.Track{BVID: "BV1B", CID: 2, Title: "B"})
		time.Sleep(5 * time.Millisecond)
		_ = storeAndroid.AddTrackToPlaylist(pl.ID, bilibili.Track{BVID: "BV1C", CID: 3, Title: "C"})

		injected := false
		fake.mu.Lock()
		fake.onAfterGet = func(string) {
			fake.mu.Lock()
			if injected {
				fake.mu.Unlock()
				return
			}
			injected = true
			fake.onAfterGet = nil
			fake.mu.Unlock()
			if _, err := client.Sync(context.Background(), storeMac); err != nil {
				t.Errorf("concurrent mac sync failed: %v", err)
			}
		}
		fake.mu.Unlock()

		if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
			t.Fatalf("android sync failed: %v", err)
		}
		if pls := storeAndroid.Playlists(); len(pls) != 1 || len(pls[0].Tracks) != 3 {
			t.Fatalf("expected merged 3 tracks [A,B,C] without overwrite, got %+v", pls)
		}
	})

	t.Run("If-None-Match 400 fallback detects newly created remote", func(t *testing.T) {
		fake, srv := newFakeWebDAVServer("alice", "secret")
		defer srv.Close()
		fake.rejectCondPutStatus = http.StatusBadRequest
		client := newClient(srv.URL)

		tmp := t.TempDir()
		storeMac, _ := library.Open(filepath.Join(tmp, "mac.json"))
		storeAndroid, _ := library.Open(filepath.Join(tmp, "android.json"))
		trackMac := bilibili.Track{BVID: "BV1MAC", CID: 1, Title: "Mac 喜欢"}
		trackAnd := bilibili.Track{BVID: "BV1AND", CID: 2, Title: "Android 喜欢"}
		_, _ = storeMac.ToggleFavorite(trackMac)
		_, _ = storeAndroid.ToggleFavorite(trackAnd)

		baseRT := client.http.Transport
		injected := false
		client.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp, err := baseRT.RoundTrip(req)
			if err == nil && req.Method == http.MethodGet && resp.StatusCode == http.StatusNotFound && !injected {
				injected = true
				if _, sErr := newClient(srv.URL).Sync(context.Background(), storeMac); sErr != nil {
					t.Errorf("concurrent mac initial sync failed: %v", sErr)
				}
			}
			return resp, err
		})

		if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
			t.Fatalf("android initial sync failed: %v", err)
		}
		if !storeAndroid.IsFavorite(trackMac.Key()) || !storeAndroid.IsFavorite(trackAnd.Key()) {
			t.Fatalf("expected both Mac and Android favorites preserved after 400 fallback conflict")
		}
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestWebDAVRedirectStripsAuthAcrossHostOrScheme(t *testing.T) {
	client, err := NewClient(library.WebDAVConfig{
		Endpoint: "https://dav.example.com/dav/", Username: "alice", Password: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	viaReq := &http.Request{
		URL:    &url.URL{Scheme: "https", Host: "dav.example.com", Path: "/dav/"},
		Header: http.Header{"Authorization": []string{"Basic YWxpY2U6c2VjcmV0"}},
	}
	for _, tc := range []struct {
		name      string
		target    *url.URL
		wantClean bool
	}{
		{"cross host", &url.URL{Scheme: "https", Host: "evil.example.com", Path: "/steal"}, true},
		{"subdomain redirect", &url.URL{Scheme: "https", Host: "sub.dav.example.com", Path: "/dav/"}, true},
		{"https to http downgrade", &url.URL{Scheme: "http", Host: "dav.example.com", Path: "/dav/"}, true},
		{"same scheme and host (case-insensitive)", &url.URL{Scheme: "https", Host: "DAV.example.com", Path: "/dav/new/"}, false},
	} {
		req := &http.Request{
			URL:    tc.target,
			Header: http.Header{"Authorization": []string{"Basic YWxpY2U6c2VjcmV0"}},
		}
		if err := client.http.CheckRedirect(req, []*http.Request{viaReq}); err != nil {
			t.Fatalf("%s: CheckRedirect err: %v", tc.name, err)
		}
		if got := req.Header.Get("Authorization"); (got == "") != tc.wantClean {
			t.Fatalf("%s: Authorization=%q, wantClean=%v", tc.name, got, tc.wantClean)
		}
	}
}
