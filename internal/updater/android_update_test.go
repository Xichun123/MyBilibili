package updater

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"mybilibili/internal/apkdelta"
)

type fakeAndroidInstaller struct {
	sourcePath        string
	canInstall        bool
	openedSettings    int
	installedPaths    []string
	installErr        error
	onInstallCallback func(AndroidInstallEvent)
}

func (f *fakeAndroidInstaller) SourceAPKPath() string           { return f.sourcePath }
func (f *fakeAndroidInstaller) CanRequestPackageInstalls() bool { return f.canInstall }
func (f *fakeAndroidInstaller) OpenInstallPermissionSettings() error {
	f.openedSettings++
	return nil
}
func (f *fakeAndroidInstaller) InstallAPK(apkPath string) error {
	f.installedPaths = append(f.installedPaths, apkPath)
	return f.installErr
}
func (f *fakeAndroidInstaller) OnInstallEvent(cb func(event AndroidInstallEvent)) io.Closer {
	f.onInstallCallback = cb
	return io.NopCloser(bytes.NewReader(nil))
}

func makeSignedAndroidFixture(t *testing.T, fromVer, toVer string) (pubB64 string, oldAPK, newAPK, deltaBytes []byte, manifest apkdelta.Manifest) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 = base64.StdEncoding.EncodeToString(pub)

	oldAPK = make([]byte, 160<<10)
	for i := range oldAPK {
		oldAPK[i] = byte((i*29 + i/11) & 0xff)
	}
	newAPK = append([]byte(nil), oldAPK...)
	copy(newAPK[48<<10:], []byte("MYBILIBILI_ANDROID_NEW_PAYLOAD_V0115"))
	newAPK = append(newAPK, []byte("APK_SIGNING_BLOCK_TAIL")...)

	deltaBytes, err = apkdelta.Diff(oldAPK, newAPK)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}

	oldSum := sha256.Sum256(oldAPK)
	newSum := sha256.Sum256(newAPK)
	dltSum := sha256.Sum256(deltaBytes)
	oldHex := hex.EncodeToString(oldSum[:])
	newHex := hex.EncodeToString(newSum[:])
	dltHex := hex.EncodeToString(dltSum[:])

	manifest = apkdelta.Manifest{
		Version: toVer,
		Notes:   "- 安卓增量更新上线",
		Date:    "2026-12-17T12:00:00Z",
		Size:    int64(len(newAPK)),
		SHA256:  newHex,
		Signature2: apkdelta.SignFile(priv, apkdelta.FileStatement{
			App:     DefaultAppID,
			Kind:    apkdelta.KindAPK,
			Target:  "android-arm64",
			Version: toVer,
			SHA256:  newHex,
		}),
		Deltas: []apkdelta.Delta{
			{
				From:       fromVer,
				FromSHA256: oldHex,
				Size:       int64(len(deltaBytes)),
				SHA256:     dltHex,
				Signature2: apkdelta.SignFile(priv, apkdelta.FileStatement{
					App:     DefaultAppID,
					Kind:    apkdelta.KindAPKDelta,
					Target:  "android-arm64",
					Version: toVer,
					From:    fromVer,
					SHA256:  dltHex,
				}),
			},
		},
	}
	return pubB64, oldAPK, newAPK, deltaBytes, manifest
}

func TestAndroidDeltaHappyPathAndPermissionResume(t *testing.T) {
	pubB64, oldAPK, newAPK, deltaBytes, manifest := makeSignedAndroidFixture(t, "0.1.14", "0.1.15")

	var deltaHits, fullHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update-android-arm64.json":
			m := manifest
			m.URL = srv.URL + "/v0.1.15/mybilibili-0.1.15-android-arm64.apk"
			m.Deltas = append([]apkdelta.Delta(nil), manifest.Deltas...)
			m.Deltas[0].URL = srv.URL + "/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta"
			_ = json.NewEncoder(w).Encode(m)
		case "/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta":
			deltaHits.Add(1)
			_, _ = w.Write(deltaBytes)
		case "/v0.1.15/mybilibili-0.1.15-android-arm64.apk":
			fullHits.Add(1)
			_, _ = w.Write(newAPK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	installedAPK := filepath.Join(tmp, "base.apk")
	if err := os.WriteFile(installedAPK, oldAPK, 0o644); err != nil {
		t.Fatal(err)
	}

	fake := &fakeAndroidInstaller{
		sourcePath: installedAPK,
		canInstall: false, // 首次模拟未授予未知来源安装权限
	}
	svc := &Service{
		Repo:             "Xichun123/MyBilibili",
		AppID:            DefaultAppID,
		PublicKey:        pubB64,
		CacheDir:         filepath.Join(tmp, "cache"),
		MirrorBase:       srv.URL,
		WebBase:          srv.URL,
		APIBase:          srv.URL,
		FallbackVersion:  "0.1.14",
		GOOS:             "android",
		GOARCH:           "arm64",
		AndroidInstaller: fake,
	}

	info, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.HasUpdate || !info.CanSelfInstall || !info.NeedsSystemInstall || !info.IsDelta {
		t.Fatalf("unexpected android release info: %+v", info)
	}
	if info.DeltaSize != int64(len(deltaBytes)) || info.AssetSize != int64(len(newAPK)) {
		t.Fatalf("unexpected sizes: delta=%d full=%d", info.DeltaSize, info.AssetSize)
	}

	// 首次安装：应只拉取增量补丁、完成本地合包，然后因缺少权限拉起设置页并返回 ErrInstallPermissionRequired
	err = info.InstallWithStage(context.Background(), nil)
	if !errors.Is(err, ErrInstallPermissionRequired) {
		t.Fatalf("expected ErrInstallPermissionRequired, got %v", err)
	}
	if deltaHits.Load() != 1 || fullHits.Load() != 0 {
		t.Fatalf("expected delta=1 full=0, got delta=%d full=%d", deltaHits.Load(), fullHits.Load())
	}
	if fake.openedSettings != 1 || len(fake.installedPaths) != 0 {
		t.Fatalf("expected settings opened once and 0 installs, got settings=%d installs=%d", fake.openedSettings, len(fake.installedPaths))
	}

	// 用户授权后返回应用重试安装：应零次网络请求直接复用已验签的合包结果并调起 InstallAPK
	fake.canInstall = true
	if err := info.InstallWithStage(context.Background(), nil); err != nil {
		t.Fatalf("second InstallWithStage after permission grant: %v", err)
	}
	if deltaHits.Load() != 1 || fullHits.Load() != 0 {
		t.Fatalf("expected zero re-download on resume, got delta=%d full=%d", deltaHits.Load(), fullHits.Load())
	}
	if len(fake.installedPaths) != 1 {
		t.Fatalf("expected 1 InstallAPK call, got %d", len(fake.installedPaths))
	}
	gotBytes, err := os.ReadFile(fake.installedPaths[0])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotBytes, newAPK) {
		t.Fatalf("staged APK bytes do not match expected newAPK")
	}
}

func TestAndroidDeltaCorruptedFallsBackToFullAPK(t *testing.T) {
	pubB64, oldAPK, newAPK, deltaBytes, manifest := makeSignedAndroidFixture(t, "0.1.14", "0.1.15")

	var deltaHits, fullHits atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update-android-arm64.json":
			m := manifest
			m.URL = srv.URL + "/v0.1.15/mybilibili-0.1.15-android-arm64.apk"
			m.Deltas = append([]apkdelta.Delta(nil), manifest.Deltas...)
			m.Deltas[0].URL = srv.URL + "/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta"
			_ = json.NewEncoder(w).Encode(m)
		case "/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta":
			deltaHits.Add(1)
			corrupted := append([]byte(nil), deltaBytes...)
			corrupted[len(corrupted)/2] ^= 0xff
			_, _ = w.Write(corrupted)
		case "/v0.1.15/mybilibili-0.1.15-android-arm64.apk":
			fullHits.Add(1)
			_, _ = w.Write(newAPK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	tmp := t.TempDir()
	installedAPK := filepath.Join(tmp, "base.apk")
	if err := os.WriteFile(installedAPK, oldAPK, 0o644); err != nil {
		t.Fatal(err)
	}

	fake := &fakeAndroidInstaller{sourcePath: installedAPK, canInstall: true}
	svc := &Service{
		Repo:             "Xichun123/MyBilibili",
		AppID:            DefaultAppID,
		PublicKey:        pubB64,
		CacheDir:         filepath.Join(tmp, "cache"),
		MirrorBase:       srv.URL,
		WebBase:          srv.URL,
		APIBase:          srv.URL,
		FallbackVersion:  "0.1.14",
		GOOS:             "android",
		GOARCH:           "arm64",
		AndroidInstaller: fake,
	}

	info, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !info.IsDelta {
		t.Fatalf("expected IsDelta=true before download")
	}
	if err := info.InstallWithStage(context.Background(), nil); err != nil {
		t.Fatalf("expected seamless fallback to full APK, got err=%v", err)
	}
	if deltaHits.Load() < 1 || fullHits.Load() != 1 || len(fake.installedPaths) != 1 {
		t.Fatalf("unexpected fallback counts: delta=%d full=%d installs=%d", deltaHits.Load(), fullHits.Load(), len(fake.installedPaths))
	}
	got, err := os.ReadFile(fake.installedPaths[0])
	if err != nil || !bytes.Equal(got, newAPK) {
		t.Fatalf("fallback APK mismatch")
	}
}

func TestAndroidManifestRejectsInvalidSignatureAndFallsBackOn404(t *testing.T) {
	pubB64, oldAPK, _, _, manifest := makeSignedAndroidFixture(t, "0.1.14", "0.1.15")
	tmp := t.TempDir()
	installedAPK := filepath.Join(tmp, "base.apk")
	if err := os.WriteFile(installedAPK, oldAPK, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 篡改清单签名必须拒绝
	badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := manifest
		m.URL = "https://example.com/fake.apk"
		m.Signature2 = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
		_ = json.NewEncoder(w).Encode(m)
	}))
	defer badSrv.Close()

	svcBad := &Service{
		Repo:             "Xichun123/MyBilibili",
		AppID:            DefaultAppID,
		PublicKey:        pubB64,
		MirrorBase:       badSrv.URL,
		WebBase:          badSrv.URL,
		APIBase:          badSrv.URL,
		FallbackVersion:  "0.1.14",
		GOOS:             "android",
		GOARCH:           "arm64",
		AndroidInstaller: &fakeAndroidInstaller{sourcePath: installedAPK, canInstall: true},
	}
	if _, err := svcBad.Check(context.Background()); err == nil {
		t.Fatalf("expected signature verification error for forged manifest")
	}

	// 2. 远端尚无 update-android-arm64.json（404）时平滑降级到普通 Release 浏览器下载
	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest.json":
			_, _ = w.Write([]byte(`{
				"tag_name": "v0.1.15",
				"body": "notes",
				"html_url": "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.15",
				"assets": [{"name": "mybilibili-0.1.15-android-arm64.apk", "browser_download_url": "https://dl.example.com/a.apk", "size": 22000000}]
			}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv404.Close()

	svc404 := &Service{
		Repo:             "Xichun123/MyBilibili",
		AppID:            DefaultAppID,
		PublicKey:        pubB64,
		MirrorBase:       srv404.URL,
		WebBase:          srv404.URL,
		APIBase:          srv404.URL,
		FallbackVersion:  "0.1.14",
		GOOS:             "android",
		GOARCH:           "arm64",
		AndroidInstaller: &fakeAndroidInstaller{sourcePath: installedAPK, canInstall: true},
	}
	info, err := svc404.Check(context.Background())
	if err != nil {
		t.Fatalf("Check 404 fallback: %v", err)
	}
	if !info.HasUpdate || info.CanSelfInstall || info.DownloadURL != "https://dl.example.com/a.apk" {
		t.Fatalf("unexpected 404 fallback info: %+v", info)
	}
}

func TestCleanupStaleAPKs(t *testing.T) {
	tmp := t.TempDir()
	updDir := filepath.Join(tmp, "updates")
	if err := os.MkdirAll(updDir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := []string{
		"mybilibili-0.1.13-android-arm64.apk",
		"mybilibili-0.1.14-android-arm64.apk",
		"mybilibili-0.1.15-android-arm64.apk",
		"patch-0.1.14-to-0.1.15.delta",
		".apkdl-123.tmp",
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(updDir, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	svc := &Service{CacheDir: tmp, FallbackVersion: "0.1.14"}
	svc.CleanupStaleAPKs()

	for _, removed := range []string{
		"mybilibili-0.1.13-android-arm64.apk",
		"mybilibili-0.1.14-android-arm64.apk",
		"patch-0.1.14-to-0.1.15.delta",
		".apkdl-123.tmp",
	} {
		if _, err := os.Stat(filepath.Join(updDir, removed)); !os.IsNotExist(err) {
			t.Fatalf("expected %s to be cleaned up", removed)
		}
	}
	if _, err := os.Stat(filepath.Join(updDir, "mybilibili-0.1.15-android-arm64.apk")); err != nil {
		t.Fatalf("expected newer staged APK 0.1.15 to be kept: %v", err)
	}
}

func TestDefaultPublicKeyMatchesMyGoJSON(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "mygo.json"))
	if err != nil {
		t.Fatalf("read mygo.json: %v", err)
	}
	var cfg struct {
		Identifier string `json:"identifier"`
		Updates    struct {
			PublicKey string `json:"publicKey"`
		} `json:"updates"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Identifier != DefaultAppID {
		t.Fatalf("DefaultAppID=%q != mygo.json identifier=%q", DefaultAppID, cfg.Identifier)
	}
	if cfg.Updates.PublicKey != DefaultPublicKey {
		t.Fatalf("DefaultPublicKey=%q != mygo.json publicKey=%q", DefaultPublicKey, cfg.Updates.PublicKey)
	}
}
