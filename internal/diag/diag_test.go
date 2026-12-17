package diag

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeSensitiveFieldsAndURLs(t *testing.T) {
	var buf bytes.Buffer
	InitWriter(&buf)
	t.Cleanup(Reset)

	Logger("webdav").Warn("sync_failed",
		"endpoint", "https://alice:super-secret-pass@dav.example.com/MyBilibili?token=abc123&sign=xyz999&keep=1",
		"password", "my-raw-password",
		"cookie", "SESSDATA=raw-cookie",
		"member_secret", "sec_12345",
		"code", "AB23CD",
	)

	raw := buf.String()
	for _, leaked := range []string{"super-secret-pass", "my-raw-password", "raw-cookie", "sec_12345", "abc123", "xyz999"} {
		if strings.Contains(raw, leaked) {
			t.Fatalf("expected sensitive value %q redacted from log: %s", leaked, raw)
		}
	}

	var entry map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(raw)), &entry); err != nil {
		t.Fatalf("expected valid JSON log line, got %q: %v", raw, err)
	}
	if entry["component"] != "webdav" || entry["code"] != "AB23CD" {
		t.Fatalf("unexpected non-sensitive fields: %+v", entry)
	}
	if entry["password"] != redactedValue || entry["cookie"] != redactedValue || entry["member_secret"] != redactedValue {
		t.Fatalf("expected sensitive keys replaced with %s: %+v", redactedValue, entry)
	}
	ep, _ := entry["endpoint"].(string)
	if !strings.Contains(ep, "dav.example.com/MyBilibili") || !strings.Contains(ep, "keep=1") {
		t.Fatalf("expected host/path/safe query preserved in redacted URL, got %q", ep)
	}
}

func TestRotatingFileRollsOverOnMaxBytes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "diagnostics.log")
	if err := InitFile(path, 256); err != nil {
		t.Fatalf("InitFile: %v", err)
	}
	t.Cleanup(func() { _ = Close() })

	if LogPath() != path {
		t.Fatalf("LogPath() = %q, want %q", LogPath(), path)
	}
	log := Logger("test")
	for range 12 {
		log.Info("event_line", "detail", strings.Repeat("x", 48))
	}
	if err := Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected active log file present: %v", err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("expected rotated backup log file .1 present: %v", err)
	}
}
