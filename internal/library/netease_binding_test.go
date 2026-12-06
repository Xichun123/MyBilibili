package library

import (
	"path/filepath"
	"testing"
	"time"
)

func TestNetEaseBindingPersistenceAndWebDAVMerge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	const key = "BV1xx411c7mD:12345"
	if _, ok := st.NetEaseBinding(key); ok {
		t.Fatalf("expected no initial binding")
	}
	want := NetEaseBinding{SongID: "186016", Title: "晴天", Artist: "周杰伦"}
	if err := st.SetNetEaseBinding(key, want); err != nil {
		t.Fatalf("SetNetEaseBinding: %v", err)
	}

	reloaded, err := Open(path)
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	got, ok := reloaded.NetEaseBinding(key)
	if !ok || got != want {
		t.Fatalf("reloaded binding = (%+v, %v), want (%+v, true)", got, ok, want)
	}

	// Verify WebDAV LWW merge favors newer remote binding and preserves distinct local binding.
	tOld := time.Date(2026, 12, 6, 1, 0, 0, 0, time.UTC)
	tNew := time.Date(2026, 12, 6, 2, 0, 0, 0, time.UTC)
	local := SyncPayload{
		UpdatedAt: tOld,
		NetEaseBindings: map[string]NetEaseBinding{
			key:           want,
			"BV_LOCAL:11": {SongID: "999", Title: "稻香", Artist: "周杰伦"},
		},
		NetEaseBindingUpdated: map[string]time.Time{
			key:           tOld,
			"BV_LOCAL:11": tOld,
		},
	}
	remote := SyncPayload{
		UpdatedAt: tNew,
		NetEaseBindings: map[string]NetEaseBinding{
			key: {SongID: "418603077", Title: "晴天 (Live)", Artist: "周杰伦"},
		},
		NetEaseBindingUpdated: map[string]time.Time{
			key: tNew,
		},
	}
	merged := MergeSyncPayloads(local, remote)
	if merged.NetEaseBindings[key].SongID != "418603077" {
		t.Fatalf("expected newer remote binding to win, got %+v", merged.NetEaseBindings[key])
	}
	if merged.NetEaseBindings["BV_LOCAL:11"].SongID != "999" {
		t.Fatalf("expected non-conflicting local binding preserved, got %+v", merged.NetEaseBindings["BV_LOCAL:11"])
	}
	if SyncPayloadsEqual(local, merged) {
		t.Fatalf("SyncPayloadsEqual must detect NetEaseBindings difference")
	}

	// Clearing a binding persists removal.
	if err := reloaded.SetNetEaseBinding(key, NetEaseBinding{}); err != nil {
		t.Fatalf("clear binding: %v", err)
	}
	if _, ok := reloaded.NetEaseBinding(key); ok {
		t.Fatalf("expected cleared binding to be absent")
	}
}
