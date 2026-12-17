package apkdelta

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	KindAPK      = "apk"
	KindAPKDelta = "apkdelta"
)

// Manifest 描述一个 Android 平台目标（如 android-arm64）的签名更新清单，
// JSON 顶层 url 与 deltas[].url 字段与 cmd/r2sync 的清单重写逻辑完全对齐。
type Manifest struct {
	Version    string  `json:"version"`
	Notes      string  `json:"notes,omitempty"`
	Date       string  `json:"date,omitempty"`
	URL        string  `json:"url"`
	Size       int64   `json:"size"`
	SHA256     string  `json:"sha256"`
	Signature2 string  `json:"signature2"`
	Deltas     []Delta `json:"deltas,omitempty"`
}

// Delta 描述从旧版本 From 到清单目标版本的 APK 二进制增量补丁。
type Delta struct {
	From       string `json:"from"`
	FromSHA256 string `json:"from_sha256"`
	URL        string `json:"url"`
	Size       int64  `json:"size"`
	SHA256     string `json:"sha256"`
	Signature2 string `json:"signature2"`
}

// FindDelta 返回与旧版本号匹配的增量补丁（若存在）。
func (m *Manifest) FindDelta(fromVersion string) *Delta {
	if m == nil {
		return nil
	}
	want := strings.TrimPrefix(strings.TrimSpace(fromVersion), "v")
	want = strings.TrimPrefix(want, "V")
	for i := range m.Deltas {
		cur := strings.TrimPrefix(strings.TrimSpace(m.Deltas[i].From), "v")
		cur = strings.TrimPrefix(cur, "V")
		if cur != "" && cur == want {
			return &m.Deltas[i]
		}
	}
	return nil
}

// FileStatement 绑定应用标识、文件类型、平台、版本号与 SHA-256，防止跨应用、跨平台或降级重放。
type FileStatement struct {
	App     string
	Kind    string // KindAPK 或 KindAPKDelta
	Target  string // 例如 android-arm64
	Version string
	From    string // 仅增量补丁填写源版本号
	SHA256  string // 小写十六进制 SHA-256
}

// Bytes 返回供 Ed25519 签名与验签的规范化明文载荷。
func (f FileStatement) Bytes() []byte {
	return fmt.Appendf(nil,
		"mybili-android-update-1\napp %s\nkind %s\ntarget %s\nversion %s\nfrom %s\nsha256 %s\n",
		strings.TrimSpace(f.App),
		strings.TrimSpace(f.Kind),
		strings.TrimSpace(f.Target),
		strings.TrimSpace(f.Version),
		strings.TrimSpace(f.From),
		strings.ToLower(strings.TrimSpace(f.SHA256)),
	)
}

// ParsePublicKey 解析 Base64 编码的 32 字节 Ed25519 公钥（与 mygo.json updates.publicKey 同格式）。
func ParsePublicKey(raw string) (ed25519.PublicKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("无效的更新公钥")
	}
	return ed25519.PublicKey(b), nil
}

// ParsePrivateKey 解析 Base64 编码的 64 字节 Ed25519 私钥（与 MYGO_UPDATER_PRIVATE_KEY 同格式）。
func ParsePrivateKey(raw string) (ed25519.PrivateKey, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil || len(b) != ed25519.PrivateKeySize {
		return nil, errors.New("无效的更新私钥")
	}
	return ed25519.PrivateKey(b), nil
}

// SignFile 使用 Ed25519 私钥对文件声明签名并返回 Base64 字符串。
func SignFile(key ed25519.PrivateKey, stmt FileStatement) string {
	return base64.StdEncoding.EncodeToString(ed25519.Sign(key, stmt.Bytes()))
}

// VerifyFile 使用 Ed25519 公钥校验文件声明签名。
func VerifyFile(key ed25519.PublicKey, stmt FileStatement, signatureB64 string) error {
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signatureB64))
	if err != nil || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, stmt.Bytes(), sig) {
		return fmt.Errorf("更新文件（%s %s）未通过应用公钥签名校验", stmt.Kind, stmt.Version)
	}
	return nil
}

// SHA256File 以流式方式计算本地文件的 SHA-256（小写十六进制）与字节大小。
func SHA256File(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}
