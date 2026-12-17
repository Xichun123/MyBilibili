package webdav

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"mybilibili/internal/bilibili"
	"mybilibili/internal/diag"
	"mybilibili/internal/library"
)

func newInMemoryWebDAVClient(t *testing.T, fs *fakeWebDAVServer, rt http.RoundTripper) *Client {
	t.Helper()
	cli, err := NewClient(library.WebDAVConfig{
		Endpoint:  "https://dav.mem.invalid/dav",
		Username:  fs.user,
		Password:  fs.pass,
		RemoteDir: "/MyBilibili",
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	if rt == nil {
		rt = roundTripFunc(func(r *http.Request) (*http.Response, error) {
			rec := httptest.NewRecorder()
			fs.serveHTTP(rec, r)
			return rec.Result(), nil
		})
	}
	cli.http.Transport = rt
	return cli
}

func newMemFakeWebDAVServer(user, pass string) *fakeWebDAVServer {
	return &fakeWebDAVServer{
		user: user,
		pass: pass,
		dirs: map[string]bool{
			"/":              true,
			"/dav":           true,
			"/dav/MyBilibili": true,
		},
		files: make(map[string][]byte),
		etags: make(map[string]string),
	}
}

func TestSyncTestWebDAVRepeated412ConflictsAndExhaustion(t *testing.T) {
	var logBuf bytes.Buffer
	diag.InitWriter(&logBuf)
	t.Cleanup(diag.Reset)

	synctest.Test(t, func(t *testing.T) {
		fs := newMemFakeWebDAVServer("alice", "ultra-secret-webdav-pass")
		cli := newInMemoryWebDAVClient(t, fs, nil)

		store, err := library.Open(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatalf("Open store: %v", err)
		}
		localTrack := bilibili.Track{BVID: "BV1LOCAL0001", CID: 1, Title: "本机收藏", Artist: "A", Duration: 180}
		if _, err := store.ToggleFavorite(localTrack); err != nil {
			t.Fatalf("ToggleFavorite local: %v", err)
		}

		// 远端初始有 1 首曲目
		seedRemote := library.SyncPayload{
			UpdatedAt: time.Now().UTC(),
			Favorites: []bilibili.Track{{BVID: "BV1REM000000", CID: 10, Title: "云端初始曲", Artist: "R", Duration: 200}},
		}
		seedRaw, _ := json.Marshal(seedRemote)
		fs.files["/dav/MyBilibili/mybilibili-sync.json"] = seedRaw
		fs.etags["/dav/MyBilibili/mybilibili-sync.json"] = `"v0"`

		// 前 3 次 GET 后分别注入另一端抢写（新增曲目 + 推进 ETag），迫使前 3 次条件 PUT 均遇 412，第 4 次成功收敛。
		var raceCount atomic.Int32
		fs.onAfterGet = func(cleanPath string) {
			n := raceCount.Add(1)
			if n > 3 {
				return
			}
			fs.mu.Lock()
			defer fs.mu.Unlock()
			var cur library.SyncPayload
			_ = json.Unmarshal(fs.files[cleanPath], &cur)
			tr := bilibili.Track{
				BVID:     "BV1RACE0000" + string(rune('0'+n)),
				CID:      int64(100 + n),
				Title:    "并发抢写曲",
				Artist:   "Peer",
				Duration: 190,
			}
			cur.Favorites = append(cur.Favorites, tr)
			if cur.FavoriteUpdated == nil {
				cur.FavoriteUpdated = make(map[string]time.Time)
			}
			cur.FavoriteUpdated[tr.Key()] = time.Now().UTC().Add(time.Duration(n) * time.Second)
			raw, _ := json.Marshal(cur)
			fs.files[cleanPath] = raw
			fs.etags[cleanPath] = `"race-` + string(rune('0'+n)) + `"`
		}

		res, err := cli.Sync(context.Background(), store)
		if err != nil {
			t.Fatalf("expected Sync to converge on 4th attempt after 3x412, got err: %v", err)
		}
		if fs.put412Count != 3 {
			t.Fatalf("expected exactly 3 HTTP 412 retries, got %d", fs.put412Count)
		}
		// 本机 1 首 + 云端初始 1 首 + 3 次抢写 3 首 = 5 首全部无损保留
		if res.Favorites != 5 || len(store.Favorites()) != 5 {
			t.Fatalf("expected all 5 tracks merged without loss, res=%d store=%d", res.Favorites, len(store.Favorites()))
		}

		// 验证连续 4 次全部 412 时准确中止并报错（不无限循环）
		store2, err := library.Open(filepath.Join(t.TempDir(), "state2.json"))
		if err != nil {
			t.Fatalf("Open store2: %v", err)
		}
		_, _ = store2.ToggleFavorite(bilibili.Track{BVID: "BV1EXH000001", CID: 99, Title: "触发耗尽", Artist: "X", Duration: 150})
		var seq atomic.Int32
		fs.onAfterGet = func(cleanPath string) {
			n := seq.Add(1)
			fs.mu.Lock()
			fs.etags[cleanPath] = `"exhaust-` + string(rune('0'+n)) + `"`
			fs.mu.Unlock()
		}
		if _, err := cli.Sync(context.Background(), store2); err == nil {
			t.Fatalf("expected Sync to abort after maxSyncAttempts consecutive 412 conflicts")
		}
	})

	logs := logBuf.String()
	if strings.Contains(logs, "ultra-secret-webdav-pass") {
		t.Fatalf("WebDAV password leaked in diagnostic logs: %s", logs)
	}
	for _, want := range []string{"sync_conflict_retry", "sync_completed", "sync_conflict_exhausted"} {
		if !strings.Contains(logs, want) {
			t.Fatalf("expected %q in diagnostic logs, got:\n%s", want, logs)
		}
	}
}

func TestSyncTestWebDAVSlowTimeoutAndRecovery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		fs := newMemFakeWebDAVServer("bob", "secret-bob")
		var mu sync.Mutex
		stall := true

		rt := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			mu.Lock()
			shouldStall := stall
			mu.Unlock()
			if shouldStall {
				// 阻塞直至 http.Client 25s 超时触发（在 synctest 虚拟时钟下瞬间推进，不消耗真实时间）
				<-r.Context().Done()
				return nil, r.Context().Err()
			}
			rec := httptest.NewRecorder()
			fs.serveHTTP(rec, r)
			return rec.Result(), nil
		})
		cli := newInMemoryWebDAVClient(t, fs, rt)

		store, err := library.Open(filepath.Join(t.TempDir(), "state.json"))
		if err != nil {
			t.Fatalf("Open store: %v", err)
		}
		tr := bilibili.Track{BVID: "BV1TIMEOUT01", CID: 7, Title: "超时恢复测试", Artist: "Bob", Duration: 200}
		if _, err := store.ToggleFavorite(tr); err != nil {
			t.Fatalf("ToggleFavorite: %v", err)
		}

		// 第一次同步触发 25s HTTP 超时，且不得破坏本地收藏或误写 LastSyncAt
		if _, err := cli.Sync(context.Background(), store); err == nil {
			t.Fatalf("expected timeout error when WebDAV stalls")
		}
		if !store.IsFavorite(tr.Key()) {
			t.Fatalf("local favorite must survive timed-out sync")
		}
		if !store.WebDAVConfig().LastSyncAt.IsZero() {
			t.Fatalf("expected LastSyncAt untouched after failed sync")
		}

		// 恢复网络后重试，应成功将本地曲库同步到远端
		mu.Lock()
		stall = false
		mu.Unlock()

		res, err := cli.Sync(context.Background(), store)
		if err != nil {
			t.Fatalf("expected recovery sync to succeed, got err: %v", err)
		}
		if res.Favorites != 1 || store.WebDAVConfig().LastSyncAt.IsZero() {
			t.Fatalf("unexpected recovery sync result: %+v", res)
		}
	})
}
