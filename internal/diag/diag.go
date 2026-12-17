package diag

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// DefaultMaxBytes 单个诊断日志文件上限（2 MiB），超限自动滚动保留 1 份历史文件。
	DefaultMaxBytes int64 = 2 << 20
	redactedValue         = "[REDACTED]"
)

var (
	stateMu    sync.Mutex
	activeFile *rotatingFile
	logPath    string
	rootLogger atomic.Pointer[slog.Logger]
)

func init() {
	rootLogger.Store(slog.New(slog.DiscardHandler))
}

// DefaultLogPath 返回默认诊断日志路径；若设置了 MYBILI_LOG_PATH 则优先采用。
func DefaultLogPath() string {
	if custom := strings.TrimSpace(os.Getenv("MYBILI_LOG_PATH")); custom != "" {
		return custom
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "MyBilibili", "diagnostics.log")
}

// LogPath 返回当前已启用的诊断日志文件路径（未启用文件日志时为空）。
func LogPath() string {
	stateMu.Lock()
	defer stateMu.Unlock()
	return logPath
}

// InitFile 初始化自动滚动的脱敏 JSON 结构化日志文件（权限 0600）。
func InitFile(path string, maxBytes int64) error {
	if strings.TrimSpace(path) == "" {
		path = DefaultLogPath()
	}
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	rf, err := newRotatingFile(path, maxBytes)
	if err != nil {
		return err
	}

	stateMu.Lock()
	old := activeFile
	activeFile = rf
	logPath = path
	rootLogger.Store(newSanitizedLogger(rf))
	stateMu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	return nil
}

// InitWriter 将脱敏 JSON 结构化日志输出到指定 io.Writer（适用于服务端 stderr 或测试采集）。
func InitWriter(w io.Writer) {
	if w == nil {
		Reset()
		return
	}
	stateMu.Lock()
	old := activeFile
	activeFile = nil
	logPath = ""
	rootLogger.Store(newSanitizedLogger(w))
	stateMu.Unlock()

	if old != nil {
		_ = old.Close()
	}
}

// Reset 重置为静默丢弃日志（用于测试清理）。
func Reset() {
	stateMu.Lock()
	old := activeFile
	activeFile = nil
	logPath = ""
	rootLogger.Store(slog.New(slog.DiscardHandler))
	stateMu.Unlock()

	if old != nil {
		_ = old.Close()
	}
}

// Close 关闭当前打开的诊断日志文件。
func Close() error {
	stateMu.Lock()
	old := activeFile
	activeFile = nil
	logPath = ""
	rootLogger.Store(slog.New(slog.DiscardHandler))
	stateMu.Unlock()

	if old != nil {
		return old.Close()
	}
	return nil
}

// Logger 返回带模块标识的脱敏结构化日志记录器。
func Logger(component string) *slog.Logger {
	base := rootLogger.Load()
	if base == nil {
		return slog.New(slog.DiscardHandler)
	}
	if component == "" {
		return base
	}
	return base.With(slog.String("component", component))
}

func newSanitizedLogger(w io.Writer) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       slog.LevelInfo,
		ReplaceAttr: sanitizeAttr,
	})
	return slog.New(h)
}

func sanitizeAttr(_ []string, a slog.Attr) slog.Attr {
	if isSensitiveKey(a.Key) {
		return slog.String(a.Key, redactedValue)
	}
	if a.Value.Kind() == slog.KindString {
		s := a.Value.String()
		if looksLikeURL(s) {
			return slog.String(a.Key, RedactURL(s))
		}
	}
	return a
}

func isSensitiveKey(key string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	for _, pat := range []string{
		"cookie", "password", "passwd", "secret", "token",
		"sessdata", "bili_jct", "authorization", "credential", "private_key",
	} {
		if strings.Contains(k, pat) {
			return true
		}
	}
	return false
}

func looksLikeURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(lower, "ws://") ||
		strings.HasPrefix(lower, "wss://")
}

// RedactURL 剥离 URL 中的用户名密码与敏感查询参数，仅保留用于排障的主机与路径信息。
func RedactURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return redactedValue
	}
	u.User = nil
	if u.RawQuery != "" {
		q := u.Query()
		changed := false
		for k := range q {
			kl := strings.ToLower(k)
			if isSensitiveKey(kl) || kl == "sign" || kl == "auth" || kl == "auth_key" || kl == "e" || kl == "trid" || kl == "os" || kl == "upsig" || kl == "uparams" {
				q.Set(k, redactedValue)
				changed = true
			}
		}
		if changed {
			u.RawQuery = q.Encode()
		}
	}
	return u.String()
}

// rotatingFile 是一个线程安全、按字节大小自动滚动的本地日志文件写入器。
type rotatingFile struct {
	mu       sync.Mutex
	path     string
	maxBytes int64
	f        *os.File
	size     int64
}

func newRotatingFile(path string, maxBytes int64) (*rotatingFile, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	var size int64
	if st, err := f.Stat(); err == nil {
		size = st.Size()
	}
	return &rotatingFile{
		path:     path,
		maxBytes: maxBytes,
		f:        f,
		size:     size,
	}, nil
}

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return 0, os.ErrClosed
	}
	if r.maxBytes > 0 && r.size+int64(len(p)) > r.maxBytes && r.size > 0 {
		_ = r.rotateLocked()
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *rotatingFile) rotateLocked() error {
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
	_ = os.Rename(r.path, r.path+".1")
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	r.f = f
	r.size = 0
	return nil
}

func (r *rotatingFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

// Enabled 辅助判断日志级别是否启用（静默模式下为 false）。
func Enabled(ctx context.Context, level slog.Level) bool {
	return Logger("").Enabled(ctx, level)
}
