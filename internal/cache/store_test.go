package cache

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mybilibili/internal/bilibili"
)

func TestChunkCacheSelfHealAndLRUEviction(t *testing.T) {
	dir := t.TempDir()
	mgr, err := Open(dir, 200*1024) // 200 KB 上限方便测淘汰
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	// 直接设置精确小上限用于单测验证 LRU 行为
	mgr.mu.Lock()
	mgr.maxBytes = 200 * 1024
	mgr.mu.Unlock()

	chunkA := bytes.Repeat([]byte("A"), 128*1024)
	chunkB := bytes.Repeat([]byte("B"), 128*1024)

	mgr.WriteChunk("BV1AAA:1", 0, 256*1024, chunkA)
	time.Sleep(15 * time.Millisecond)

	// 验证正常读取
	got, total, ok := mgr.ReadChunk("BV1AAA:1", 0, len(chunkA))
	if !ok || total != 256*1024 || len(got) != len(chunkA) {
		t.Fatalf("expected cache hit, ok=%v total=%d len=%d", ok, total, len(got))
	}

	// 验证坏块自愈：若期望长度与磁盘不符，自动删除并返回未命中
	if _, _, ok := mgr.ReadChunk("BV1AAA:1", 0, len(chunkA)+10); ok {
		t.Fatalf("expected corrupted chunk rejected")
	}
	if _, err := os.Stat(filepath.Join(mgr.chunkDir("BV1AAA:1"), "0.bin")); !os.IsNotExist(err) {
		t.Fatalf("expected corrupted chunk deleted from disk")
	}

	// 重新写入旧曲目 A，再写入新曲目 B 触发超限淘汰（256KB > 200KB）
	mgr.WriteChunk("BV1AAA:1", 0, 256*1024, chunkA)
	time.Sleep(25 * time.Millisecond)
	mgr.WriteChunk("BV1BBB:2", 0, 256*1024, chunkB)
	mgr.EvictIfNeeded()

	// 最旧的 BV1AAA:1 应被淘汰，最新的 BV1BBB:2 保留
	if _, _, ok := mgr.ReadChunk("BV1AAA:1", 0, len(chunkA)); ok {
		t.Fatalf("expected oldest track evicted by LRU")
	}
	if _, _, ok := mgr.ReadChunk("BV1BBB:2", 0, len(chunkB)); !ok {
		t.Fatalf("expected newest track retained after LRU")
	}
}

func TestPinnedDownloadSurvivesClearTemp(t *testing.T) {
	payload := bytes.Repeat([]byte("M4SDATA!"), 8192) // 64 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != bilibili.DefaultReferer {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	mgr, err := Open(t.TempDir(), 64*1024)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	tr := bilibili.Track{BVID: "BV1PIN123456", CID: 99, Title: "离线测试曲", Artist: "测试歌手", Duration: 120}
	item, err := mgr.DownloadPinned(context.Background(), srv.Client(), tr, bilibili.AudioStream{
		QualityLabel: "192K 高品质",
		URLs:         []string{srv.URL},
	}, nil)
	if err != nil {
		t.Fatalf("DownloadPinned: %v", err)
	}
	if item.SizeBytes != int64(len(payload)) || !mgr.IsPinned(tr.Key()) {
		t.Fatalf("unexpected pinned item: %+v", item)
	}

	// 清空临时缓存绝不影响已固定下载的曲目
	if err := mgr.ClearTemp(); err != nil {
		t.Fatalf("ClearTemp: %v", err)
	}
	f, meta, ok := mgr.OpenPinned(tr.Key())
	if !ok || f == nil || meta.Track.Title != "离线测试曲" {
		t.Fatalf("expected pinned track readable after ClearTemp")
	}
	f.Close()

	// 确认离线目录无残留 .tmp 文件
	pinnedEntries, err := os.ReadDir(filepath.Join(mgr.rootDir, "pinned"))
	if err != nil {
		t.Fatalf("ReadDir pinned: %v", err)
	}
	for _, e := range pinnedEntries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file in pinned dir: %s", e.Name())
		}
	}
}

func TestConcurrentChunkMetaAtomicWrites(t *testing.T) {
	mgr, err := Open(t.TempDir(), 64*1024*1024)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const trackKey = "BV1ATOM123456:1"
	chunk := bytes.Repeat([]byte("Z"), 16*1024)
	mgr.WriteChunk(trackKey, 0, int64(len(chunk)*4), chunk)

	var wg sync.WaitGroup
	errCh := make(chan string, 32)
	for g := range 6 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 25 {
				mgr.WriteChunk(trackKey, int64(i%4), int64(len(chunk)*4), chunk)
				got, total, ok := mgr.ReadChunk(trackKey, 0, len(chunk))
				if !ok || total != int64(len(chunk)*4) || len(got) != len(chunk) {
					errCh <- "concurrent ReadChunk observed corrupt/missing meta or chunk"
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errCh)
	for msg := range errCh {
		t.Fatal(msg)
	}

	entries, err := os.ReadDir(mgr.chunkDir(trackKey))
	if err != nil {
		t.Fatalf("ReadDir chunkDir: %v", err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("unexpected leftover temp file in chunk dir: %s", e.Name())
		}
	}
}
