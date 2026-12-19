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
		user: user,
		pass: pass,
		dirs: map[string]bool{
			"/":    true,
			"/dav": true,
		},
		files: make(map[string][]byte),
		etags: make(map[string]string),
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

	switch r.Method {
	case "PROPFIND":
		if f.dirs[clean] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<multistatus/>`))
			return
		}
		if _, ok := f.files[clean]; ok {
			f.mu.Unlock()
			w.WriteHeader(http.StatusMultiStatus)
			return
		}
		f.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	case "MKCOL":
		if f.dirs[clean] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		parent := path.Dir(clean)
		if !f.dirs[parent] {
			f.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			return
		}
		f.dirs[clean] = true
		f.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		data, ok := f.files[clean]
		etag := f.etags[clean]
		hook := f.onAfterGet
		f.mu.Unlock()
		if !ok {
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
		parent := path.Dir(clean)
		if !f.dirs[parent] {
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
		if r.Header.Get("If-None-Match") == "*" && exists {
			f.put412Count++
			f.mu.Unlock()
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if want := strings.TrimSpace(r.Header.Get("If-Match")); want != "" && want != curETag {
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
	_ = storeMac.SetTrackMetaOverride(trackA, library.TrackMetaOverride{
		Title:  "夜曲",
		Artist: "周杰伦",
		Source: "manual",
	})

	// Mac 首次同步（自动逐级 MKCOL /dav/apps 与 /dav/apps/MyBilibili 并上传）
	res1, err := client.Sync(context.Background(), storeMac)
	if err != nil {
		t.Fatalf("Mac first sync: %v", err)
	}
	if res1.RemoteFound || res1.Playlists != 1 || res1.Favorites != 1 || res1.TrackMetaOverrides != 1 {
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
	if !res2.RemoteFound || res2.Playlists != 1 || res2.Favorites != 2 || res2.TrackMetaOverrides != 1 || res2.LyricOffsets != 1 {
		t.Fatalf("unexpected res2: %+v", res2)
	}
	if !strings.Contains(res2.Summary("双向同步"), "自定义歌名 1 条") {
		t.Fatalf("expected summary to report custom track meta count, got %q", res2.Summary("双向同步"))
	}
	if !storeAndroid.IsFavorite(trackA.Key()) || !storeAndroid.IsFavorite(trackB.Key()) {
		t.Fatalf("Android missing merged favorites")
	}
	if storeAndroid.LyricOffset(trackA.Key()) != 1.5 {
		t.Fatalf("Android missing synced lyric offset, got %v", storeAndroid.LyricOffset(trackA.Key()))
	}
	if gotMeta, ok := storeAndroid.TrackMetaOverrideForTrack(trackA); !ok || gotMeta.Title != "夜曲" || gotMeta.Artist != "周杰伦" {
		t.Fatalf("Android missing synced track meta override, got ok=%v meta=%+v", ok, gotMeta)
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

func TestWebDAVConcurrentETagConflictAutoRemergeNoOverwrite(t *testing.T) {
	fake, srv := newFakeWebDAVServer("alice", "secret")
	defer srv.Close()

	cfg := library.WebDAVConfig{
		Enabled:   true,
		Endpoint:  srv.URL + "/dav/",
		Username:  "alice",
		Password:  "secret",
		RemoteDir: "/MyBilibili",
	}
	client, err := NewClient(cfg)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}

	tmp := t.TempDir()
	storeMac, err := library.Open(filepath.Join(tmp, "mac.json"))
	if err != nil {
		t.Fatalf("open mac: %v", err)
	}
	storeAndroid, err := library.Open(filepath.Join(tmp, "android.json"))
	if err != nil {
		t.Fatalf("open android: %v", err)
	}

	trackA := bilibili.Track{BVID: "BV1BASE", CID: 1, Title: "初始曲"}
	trackB := bilibili.Track{BVID: "BV1MAC", CID: 2, Title: "Mac 新加"}
	trackC := bilibili.Track{BVID: "BV1AND", CID: 3, Title: "Android 新加"}

	// 1. 初始状态：Mac 建歌单含 A，双端先同步对齐
	pl, err := storeMac.CreatePlaylist("共享歌单", []bilibili.Track{trackA})
	if err != nil {
		t.Fatalf("CreatePlaylist: %v", err)
	}
	if _, err := client.Sync(context.Background(), storeMac); err != nil {
		t.Fatalf("mac initial sync: %v", err)
	}
	if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
		t.Fatalf("android initial sync: %v", err)
	}

	// 2. 离线并发修改同一歌单：Mac 加 B，Android 加 C
	time.Sleep(5 * time.Millisecond)
	if err := storeMac.AddTrackToPlaylist(pl.ID, trackB); err != nil {
		t.Fatalf("mac add B: %v", err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := storeAndroid.AddTrackToPlaylist(pl.ID, trackC); err != nil {
		t.Fatalf("android add C: %v", err)
	}

	// 3. 在 Android 执行 Sync 刚刚 GET 完旧 ETag 后，抢先让 Mac 完成 Sync 写入新 ETag，
	// 验证 Android 的第一次 PUT 命中 412 后自动重新拉取、无损合并 [A, B, C] 并成功回传
	injected := false
	fake.mu.Lock()
	fake.onAfterGet = func(cleanPath string) {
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
		t.Fatalf("android sync with concurrent 412 failed: %v", err)
	}

	fake.mu.Lock()
	got412 := fake.put412Count
	putsBeforeNoop := fake.putCount
	fake.mu.Unlock()
	if got412 != 1 {
		t.Fatalf("expected exactly 1 ETag 412 conflict retry, got %d", got412)
	}

	// Android 应同时拥有 A、B、C 三首歌
	andPls := storeAndroid.Playlists()
	if len(andPls) != 1 || len(andPls[0].Tracks) != 3 {
		t.Fatalf("expected Android playlist to contain all 3 tracks [A, B, C], got %+v", andPls)
	}

	// Mac 再次同步：应拉回完整 [A, B, C]，且因为合并结果已与云端等价，不再发起冗余 PUT
	if _, err := client.Sync(context.Background(), storeMac); err != nil {
		t.Fatalf("mac catch-up sync: %v", err)
	}
	macPls := storeMac.Playlists()
	if len(macPls) != 1 || len(macPls[0].Tracks) != 3 {
		t.Fatalf("expected Mac playlist to contain all 3 tracks [A, B, C], got %+v", macPls)
	}
	fake.mu.Lock()
	putsAfterNoop := fake.putCount
	fake.mu.Unlock()
	if putsAfterNoop != putsBeforeNoop {
		t.Fatalf("expected Mac catch-up sync to skip redundant PUT, puts changed from %d to %d", putsBeforeNoop, putsAfterNoop)
	}
}

func TestWebDAVConditionalPutFallbackDetectsConcurrentWrite(t *testing.T) {
	t.Run("If-Match 501 fallback detects ETag change", func(t *testing.T) {
		fake, srv := newFakeWebDAVServer("alice", "secret")
		defer srv.Close()
		fake.rejectCondPutStatus = http.StatusNotImplemented

		client, err := NewClient(library.WebDAVConfig{
			Enabled:   true,
			Endpoint:  srv.URL + "/dav/",
			Username:  "alice",
			Password:  "secret",
			RemoteDir: "/MyBilibili",
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		tmp := t.TempDir()
		storeMac, _ := library.Open(filepath.Join(tmp, "mac.json"))
		storeAndroid, _ := library.Open(filepath.Join(tmp, "android.json"))

		trackA := bilibili.Track{BVID: "BV1A", CID: 1, Title: "A"}
		trackB := bilibili.Track{BVID: "BV1B", CID: 2, Title: "B"}
		trackC := bilibili.Track{BVID: "BV1C", CID: 3, Title: "C"}

		pl, _ := storeMac.CreatePlaylist("共享", []bilibili.Track{trackA})
		if _, err := client.Sync(context.Background(), storeMac); err != nil {
			t.Fatalf("mac init sync: %v", err)
		}
		if _, err := client.Sync(context.Background(), storeAndroid); err != nil {
			t.Fatalf("android init sync: %v", err)
		}

		time.Sleep(5 * time.Millisecond)
		_ = storeMac.AddTrackToPlaylist(pl.ID, trackB)
		time.Sleep(5 * time.Millisecond)
		_ = storeAndroid.AddTrackToPlaylist(pl.ID, trackC)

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
		pls := storeAndroid.Playlists()
		if len(pls) != 1 || len(pls[0].Tracks) != 3 {
			t.Fatalf("expected merged 3 tracks [A,B,C] without overwrite, got %+v", pls)
		}
	})

	t.Run("If-None-Match 400 fallback detects newly created remote", func(t *testing.T) {
		fake, srv := newFakeWebDAVServer("alice", "secret")
		defer srv.Close()
		fake.rejectCondPutStatus = http.StatusBadRequest

		client, err := NewClient(library.WebDAVConfig{
			Enabled:   true,
			Endpoint:  srv.URL + "/dav/",
			Username:  "alice",
			Password:  "secret",
			RemoteDir: "/MyBilibili",
		})
		if err != nil {
			t.Fatalf("NewClient: %v", err)
		}

		tmp := t.TempDir()
		storeMac, _ := library.Open(filepath.Join(tmp, "mac.json"))
		storeAndroid, _ := library.Open(filepath.Join(tmp, "android.json"))

		trackMac := bilibili.Track{BVID: "BV1MAC", CID: 1, Title: "Mac 喜欢"}
		trackAnd := bilibili.Track{BVID: "BV1AND", CID: 2, Title: "Android 喜欢"}
		_, _ = storeMac.ToggleFavorite(trackMac)
		_, _ = storeAndroid.ToggleFavorite(trackAnd)

		// 在 Android 首次 GET 返回 404 后、条件 PUT (If-None-Match: *) 发出前，让 Mac 抢先创建远端备份。
		// 借助自定义 Transport 拦截首次 404 响应注入并发写入。
		baseRT := client.http.Transport
		injected := false
		client.http.Transport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp, err := baseRT.RoundTrip(req)
			if err == nil && req.Method == http.MethodGet && resp.StatusCode == http.StatusNotFound && !injected {
				injected = true
				macClient, _ := NewClient(library.WebDAVConfig{
					Enabled:   true,
					Endpoint:  srv.URL + "/dav/",
					Username:  "alice",
					Password:  "secret",
					RemoteDir: "/MyBilibili",
				})
				if _, sErr := macClient.Sync(context.Background(), storeMac); sErr != nil {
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
	// 1. 端到端验证：跨主机（不同 host:port）重定向必须剥离 Authorization，同源重定向保留 Authorization。
	var gotCrossAuth string
	crossTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCrossAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusMultiStatus)
	}))
	defer crossTarget.Close()

	var gotSameAuth string
	originSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cross/":
			http.Redirect(w, r, crossTarget.URL+"/steal", http.StatusFound)
		case "/same/":
			http.Redirect(w, r, "/same-final/", http.StatusMovedPermanently)
		case "/same-final/":
			gotSameAuth = r.Header.Get("Authorization")
			w.WriteHeader(http.StatusMultiStatus)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer originSrv.Close()

	crossClient, err := NewClient(library.WebDAVConfig{
		Endpoint: originSrv.URL + "/cross",
		Username: "alice",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient cross: %v", err)
	}
	if err := crossClient.TestConnection(context.Background()); err != nil {
		t.Fatalf("cross TestConnection: %v", err)
	}
	if gotCrossAuth != "" {
		t.Fatalf("expected Authorization stripped on cross-host redirect, got %q", gotCrossAuth)
	}

	sameClient, err := NewClient(library.WebDAVConfig{
		Endpoint: originSrv.URL + "/same",
		Username: "alice",
		Password: "secret",
	})
	if err != nil {
		t.Fatalf("NewClient same: %v", err)
	}
	if err := sameClient.TestConnection(context.Background()); err != nil {
		t.Fatalf("same TestConnection: %v", err)
	}
	if gotSameAuth == "" {
		t.Fatalf("expected Authorization preserved on same-origin redirect")
	}

	// 2. 直接验证 CheckRedirect：同域子域跳转与 https -> http 降级均必须剥离 Authorization。
	viaReq := &http.Request{
		URL:    &url.URL{Scheme: "https", Host: "dav.example.com", Path: "/dav/"},
		Header: http.Header{"Authorization": []string{"Basic YWxpY2U6c2VjcmV0"}},
	}
	for _, tc := range []struct {
		name      string
		target    *url.URL
		wantClean bool
	}{
		{
			name:      "subdomain redirect",
			target:    &url.URL{Scheme: "https", Host: "sub.dav.example.com", Path: "/dav/"},
			wantClean: true,
		},
		{
			name:      "https to http downgrade",
			target:    &url.URL{Scheme: "http", Host: "dav.example.com", Path: "/dav/"},
			wantClean: true,
		},
		{
			name:      "same scheme and host (case-insensitive)",
			target:    &url.URL{Scheme: "https", Host: "DAV.example.com", Path: "/dav/new/"},
			wantClean: false,
		},
	} {
		req := &http.Request{
			URL:    tc.target,
			Header: http.Header{"Authorization": []string{"Basic YWxpY2U6c2VjcmV0"}},
		}
		if err := sameClient.http.CheckRedirect(req, []*http.Request{viaReq}); err != nil {
			t.Fatalf("%s: CheckRedirect err: %v", tc.name, err)
		}
		got := req.Header.Get("Authorization")
		if tc.wantClean && got != "" {
			t.Fatalf("%s: expected Authorization stripped, got %q", tc.name, got)
		}
		if !tc.wantClean && got == "" {
			t.Fatalf("%s: expected Authorization preserved", tc.name)
		}
	}
}
