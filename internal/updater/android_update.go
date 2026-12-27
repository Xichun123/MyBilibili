package updater

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/apkdelta"
)

const (
	// DefaultAppID 与 mygo.json identifier 对齐，用于绑定签名声明防止跨应用重放。
	DefaultAppID = "com.mybilibili"
	// DefaultPublicKey 与 mygo.json updates.publicKey 对齐，用于校验 Android 签名清单与补丁。
	DefaultPublicKey = "U1UAOSwmoAslWW3HzD5dsZV+rP+zV2Y+nrczJgJk7oc="
)

// ErrInstallPermissionRequired 表示设备尚未授予本应用「安装未知应用」权限，已拉起系统设置页等待授权。
var ErrInstallPermissionRequired = errors.New("需要开启「允许安装未知应用」权限，开启后返回应用将自动继续安装")

// InstallStageCallback 报告应用内下载/合包/校验各阶段文案与字节进度。
type InstallStageCallback func(stage string, downloaded, total int64)

// AndroidInstallEvent 描述 Android 原生 PackageInstaller 回传的异步安装事件。
type AndroidInstallEvent struct {
	Status  string // "pending_user_action" | "installing" | "success" | "cancelled" | "failed" | "permission_required"
	Message string
}

// AndroidInstaller 抽象 Android 原生 APK 路径获取、未知来源权限管理与 PackageInstaller 安装器。
type AndroidInstaller interface {
	SourceAPKPath() string
	CanRequestPackageInstalls() bool
	OpenInstallPermissionSettings() error
	InstallAPK(apkPath string) error
	OnInstallEvent(cb func(event AndroidInstallEvent)) io.Closer
}

type androidPreparedUpdate struct {
	svc        *Service
	target     string
	pubKey     ed25519.PublicKey
	manifest   apkdelta.Manifest
	matchedDlt *apkdelta.Delta
	sourceAPK  string
}

func (s *Service) appID() string {
	if s != nil && strings.TrimSpace(s.AppID) != "" {
		return strings.TrimSpace(s.AppID)
	}
	return DefaultAppID
}

func (s *Service) publicKeyRaw() string {
	if s != nil && strings.TrimSpace(s.PublicKey) != "" {
		return strings.TrimSpace(s.PublicKey)
	}
	return DefaultPublicKey
}

func (s *Service) updateCacheDir() string {
	if s != nil && strings.TrimSpace(s.CacheDir) != "" {
		return filepath.Join(strings.TrimSpace(s.CacheDir), "updates")
	}
	if dir, err := os.UserCacheDir(); err == nil && dir != "" {
		return filepath.Join(dir, "MyBilibili", "updates")
	}
	return filepath.Join(os.TempDir(), "mybilibili-updates")
}

// CleanupStaleAPKs 启动时清理缓存目录中版本不高于当前版本的残留 APK 与临时补丁文件。
func (s *Service) CleanupStaleAPKs() {
	if s == nil {
		return
	}
	dir := s.updateCacheDir()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cur := s.Current()
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		full := filepath.Join(dir, name)
		low := strings.ToLower(name)
		// 总是清理中断残留的临时文件与补丁文件
		if strings.HasSuffix(low, ".tmp") || strings.HasSuffix(low, ".delta") || strings.HasPrefix(name, ".apk") {
			_ = os.Remove(full)
			continue
		}
		if !strings.HasSuffix(low, ".apk") {
			continue
		}
		// 仅保留比当前版本更新的已下载 APK，其余全部清理
		ver := extractVersionFromCachedAPK(name)
		if ver == "" || cur == "" || mygo.CompareUpdateVersions(ver, cur) <= 0 {
			_ = os.Remove(full)
		}
	}
}

func extractVersionFromCachedAPK(name string) string {
	low := strings.ToLower(name)
	if !strings.HasPrefix(low, "mybilibili-") || !strings.HasSuffix(low, ".apk") {
		return ""
	}
	rest := name[len("mybilibili-") : len(name)-len(".apk")]
	if idx := strings.Index(strings.ToLower(rest), "-android"); idx >= 0 {
		rest = rest[:idx]
	}
	return NormalizeVersion(rest)
}

// SubscribeAndroidInstallEvents 注册 Android 原生安装状态回调；非 Android 或未注入安装器时返回 nil。
func (s *Service) SubscribeAndroidInstallEvents(cb func(event AndroidInstallEvent)) io.Closer {
	if s == nil || s.AndroidInstaller == nil || cb == nil {
		return nil
	}
	return s.AndroidInstaller.OnInstallEvent(cb)
}

// CanResumeAndroidInstall 返回本机是否已具备未知来源应用安装权限，供回到前台时自动续装使用。
func (s *Service) CanResumeAndroidInstall() bool {
	if s == nil || s.AndroidInstaller == nil {
		return false
	}
	return s.AndroidInstaller.CanRequestPackageInstalls()
}

// checkAndroidManifest 优先拉取并验签 update-android-<arch>.json（R2 直连镜像优先、GitHub 自动回退），
// 返回 (info, true, nil) 表示成功命中签名清单；返回 (nil, false, nil) 表示远端暂无签名清单应降级至普通 Release 检查。
func (s *Service) checkAndroidManifest(ctx context.Context, current, goarch string) (*ReleaseInfo, bool, error) {
	if s.AndroidInstaller == nil {
		return nil, false, nil
	}
	pub, err := apkdelta.ParsePublicKey(s.publicKeyRaw())
	if err != nil {
		return nil, false, nil
	}

	target := "android-" + goarch
	manifest, found, err := s.fetchAndroidManifest(ctx, target)
	if err != nil {
		return nil, true, friendlyCheckError(err)
	}
	if !found || manifest == nil {
		return nil, false, nil
	}

	repo := s.repo()
	releasesURL := fmt.Sprintf("https://github.com/%s/releases", repo)
	latest := NormalizeVersion(manifest.Version)
	if latest == "" || strings.TrimSpace(manifest.URL) == "" || strings.TrimSpace(manifest.SHA256) == "" || strings.TrimSpace(manifest.Signature2) == "" {
		return nil, false, nil
	}

	// 强制校验完整 APK 声明签名，防止未签名或伪造清单进入应用内安装流程
	if err := apkdelta.VerifyFile(pub, apkdelta.FileStatement{
		App:     s.appID(),
		Kind:    apkdelta.KindAPK,
		Target:  target,
		Version: latest,
		SHA256:  manifest.SHA256,
	}, manifest.Signature2); err != nil {
		return nil, true, fmt.Errorf("更新清单签名校验失败：%w", err)
	}

	if current != "" && mygo.CompareUpdateVersions(latest, current) <= 0 {
		return &ReleaseInfo{
			CurrentVersion:     current,
			LatestVersion:      current,
			HasUpdate:          false,
			CanSelfInstall:     true,
			NeedsSystemInstall: true,
			ReleaseURL:         releasesURL,
		}, true, nil
	}

	// 检测是否存在匹配当前版本且与本机已装 APK 完全一致的增量补丁
	var matchedDelta *apkdelta.Delta
	srcAPK := strings.TrimSpace(s.AndroidInstaller.SourceAPKPath())
	if d := manifest.FindDelta(current); d != nil && d.URL != "" && d.SHA256 != "" && d.Signature2 != "" && srcAPK != "" {
		if err := apkdelta.VerifyFile(pub, apkdelta.FileStatement{
			App:     s.appID(),
			Kind:    apkdelta.KindAPKDelta,
			Target:  target,
			Version: latest,
			From:    NormalizeVersion(d.From),
			SHA256:  d.SHA256,
		}, d.Signature2); err == nil {
			if localSHA, _, err := apkdelta.SHA256File(srcAPK); err == nil && strings.EqualFold(localSHA, strings.TrimSpace(d.FromSHA256)) {
				cp := *d
				matchedDelta = &cp
			}
		}
	}

	var pubAt time.Time
	if manifest.Date != "" {
		pubAt, _ = time.Parse(time.RFC3339, manifest.Date)
	}
	assetName := filepath.Base(manifest.URL)
	if idx := strings.IndexByte(assetName, '?'); idx >= 0 {
		assetName = assetName[:idx]
	}

	info := &ReleaseInfo{
		CurrentVersion:     current,
		LatestVersion:      latest,
		HasUpdate:          true,
		CanSelfInstall:     true,
		NeedsSystemInstall: true,
		IsDelta:            matchedDelta != nil,
		ReleaseNotes:       strings.TrimSpace(manifest.Notes),
		PublishedAt:        pubAt,
		ReleaseURL:         releaseTagURL(repo, latest),
		DownloadURL:        manifest.URL,
		AssetName:          assetName,
		AssetSize:          manifest.Size,
		androidUpdate: &androidPreparedUpdate{
			svc:        s,
			target:     target,
			pubKey:     pub,
			manifest:   *manifest,
			matchedDlt: matchedDelta,
			sourceAPK:  srcAPK,
		},
	}
	if matchedDelta != nil {
		info.DeltaSize = matchedDelta.Size
	}
	return info, true, nil
}

func (s *Service) fetchAndroidManifest(ctx context.Context, target string) (*apkdelta.Manifest, bool, error) {
	manifestName := fmt.Sprintf("update-%s.json", target)
	var urls []string
	if base := s.mirrorBase(); base != "" {
		urls = append(urls, base+"/"+manifestName)
	}
	if web := s.webBase(); web != "" && s.repo() != "" {
		urls = append(urls, fmt.Sprintf("%s/%s/releases/latest/download/%s", web, s.repo(), manifestName))
	}
	if len(urls) == 0 {
		return nil, false, nil
	}

	var lastErr error
	allNotFound := true
	for i, u := range urls {
		reqCtx := ctx
		var cancel context.CancelFunc
		if i < len(urls)-1 {
			reqCtx, cancel = withSubTimeout(ctx, 8*time.Second)
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, u, nil)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			allNotFound = false
			lastErr = err
			continue
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", s.userAgent())
		resp, err := s.httpClient().Do(req)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			allNotFound = false
			lastErr = err
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if cancel != nil {
			cancel()
		}
		if resp.StatusCode == http.StatusNotFound {
			lastErr = fmt.Errorf("GET %s: 404 Not Found", u)
			continue
		}
		allNotFound = false
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
			continue
		}
		if readErr != nil {
			lastErr = readErr
			continue
		}
		var m apkdelta.Manifest
		if err := json.Unmarshal(body, &m); err != nil {
			lastErr = fmt.Errorf("解析 Android 更新清单失败: %w", err)
			continue
		}
		return &m, true, nil
	}
	if allNotFound {
		return nil, false, nil
	}
	return nil, false, lastErr
}

// install 执行 Android 端增量下载 -> 验签 -> 流式合包 -> SHA-256 与 Ed25519 校验 -> 自动回退完整包 -> 调起原生安装。
func (a *androidPreparedUpdate) install(ctx context.Context, onStage InstallStageCallback) error {
	report := func(stage string, done, total int64) {
		if onStage != nil {
			onStage(stage, done, total)
		}
	}
	if a == nil || a.svc == nil || a.svc.AndroidInstaller == nil {
		return errors.New("当前环境不支持 Android 应用内安装")
	}

	cacheDir := a.svc.updateCacheDir()
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return fmt.Errorf("准备更新缓存目录失败: %w", err)
	}
	ver := NormalizeVersion(a.manifest.Version)
	stagedAPK := filepath.Join(cacheDir, fmt.Sprintf("mybilibili-%s-%s.apk", ver, a.target))

	// 1. 若本地已有通过完整校验的同版本 APK（例如权限设置页返回或上次取消安装后重试），直接复用，零重复下载。
	if !a.verifyStagedAPK(stagedAPK) {
		var builtFromDelta bool
		if a.matchedDlt != nil && a.sourceAPK != "" {
			if err := a.downloadAndApplyDelta(ctx, cacheDir, stagedAPK, report); err == nil && a.verifyStagedAPK(stagedAPK) {
				builtFromDelta = true
			} else if ctx.Err() != nil {
				return ctx.Err()
			}
		}
		if !builtFromDelta {
			if err := a.downloadFullAPK(ctx, stagedAPK, report); err != nil {
				return err
			}
			if !a.verifyStagedAPK(stagedAPK) {
				_ = os.Remove(stagedAPK)
				return errors.New("完整安装包校验失败，请稍后重试")
			}
		}
	}

	_ = os.Chmod(stagedAPK, 0o600)

	// 2. 检查「允许安装未知应用」权限；未授权时打开系统设置页并返回明确错误以便回到前台自动续装。
	if !a.svc.AndroidInstaller.CanRequestPackageInstalls() {
		report("等待开启安装权限…", 1, 1)
		_ = a.svc.AndroidInstaller.OpenInstallPermissionSettings()
		return ErrInstallPermissionRequired
	}

	// 3. 通过 PackageInstaller 提交安装会话。
	report("正在拉起系统安装…", 1, 1)
	if err := a.svc.AndroidInstaller.InstallAPK(stagedAPK); err != nil {
		return fmt.Errorf("启动系统安装器失败：%w", err)
	}
	return nil
}

func (a *androidPreparedUpdate) verifyStagedAPK(path string) bool {
	gotSHA, gotSize, err := apkdelta.SHA256File(path)
	if err != nil {
		return false
	}
	if a.manifest.Size > 0 && gotSize != a.manifest.Size {
		return false
	}
	if !strings.EqualFold(gotSHA, strings.TrimSpace(a.manifest.SHA256)) {
		return false
	}
	return apkdelta.VerifyFile(a.pubKey, apkdelta.FileStatement{
		App:     a.svc.appID(),
		Kind:    apkdelta.KindAPK,
		Target:  a.target,
		Version: NormalizeVersion(a.manifest.Version),
		SHA256:  gotSHA,
	}, a.manifest.Signature2) == nil
}

func (a *androidPreparedUpdate) downloadAndApplyDelta(ctx context.Context, cacheDir, stagedAPK string, report func(string, int64, int64)) error {
	d := a.matchedDlt
	deltaPath := filepath.Join(cacheDir, fmt.Sprintf("patch-%s-to-%s.delta", NormalizeVersion(d.From), NormalizeVersion(a.manifest.Version)))
	defer os.Remove(deltaPath)

	gotSHA, err := a.downloadWithFallback(ctx, d.URL, d.Size, deltaPath, "正在下载增量更新包", report)
	if err != nil {
		return err
	}
	if !strings.EqualFold(gotSHA, strings.TrimSpace(d.SHA256)) {
		return errors.New("增量补丁摘要不匹配")
	}
	if err := apkdelta.VerifyFile(a.pubKey, apkdelta.FileStatement{
		App:     a.svc.appID(),
		Kind:    apkdelta.KindAPKDelta,
		Target:  a.target,
		Version: NormalizeVersion(a.manifest.Version),
		From:    NormalizeVersion(d.From),
		SHA256:  gotSHA,
	}, d.Signature2); err != nil {
		return err
	}

	report("正在合成新版本安装包…", d.Size, d.Size)
	hdr, err := apkdelta.PatchFile(a.sourceAPK, deltaPath, stagedAPK)
	if err != nil {
		return err
	}
	if !strings.EqualFold(hdr.NewSHA256Hex(), strings.TrimSpace(a.manifest.SHA256)) {
		_ = os.Remove(stagedAPK)
		return apkdelta.ErrOutputMismatch
	}
	return nil
}

func (a *androidPreparedUpdate) downloadFullAPK(ctx context.Context, stagedAPK string, report func(string, int64, int64)) error {
	label := "正在下载完整安装包"
	if a.matchedDlt != nil {
		label = "正在回退下载完整安装包"
	}
	gotSHA, err := a.downloadWithFallback(ctx, a.manifest.URL, a.manifest.Size, stagedAPK, label, report)
	if err != nil {
		return err
	}
	if !strings.EqualFold(gotSHA, strings.TrimSpace(a.manifest.SHA256)) {
		_ = os.Remove(stagedAPK)
		return errors.New("安装包 SHA-256 校验失败")
	}
	return nil
}

func (a *androidPreparedUpdate) downloadWithFallback(ctx context.Context, rawURL string, expectedSize int64, dstPath, stageLabel string, report func(string, int64, int64)) (string, error) {
	urls := mirrorCandidateURLs(rawURL, a.svc.mirrorBase(), a.svc.webBase(), a.svc.repo())
	if len(urls) == 0 {
		return "", errors.New("未找到可用的更新下载地址")
	}

	// 下载大文件不能受限于检查更新用的 15s Client.Timeout，使用继承代理传输且无总超时的客户端（由 ctx 控制生命周期）。
	dlClient := a.svc.downloadHTTPClient()
	var lastErr error
	for _, targetURL := range urls {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		shaHex, err := downloadToFileWithHash(ctx, dlClient, targetURL, a.svc.userAgent(), expectedSize, dstPath, stageLabel, report)
		if err == nil {
			return shaHex, nil
		}
		lastErr = err
	}
	return "", lastErr
}

func (s *Service) downloadHTTPClient() *http.Client {
	if s != nil && s.Client != nil {
		cp := *s.Client
		cp.Timeout = 0
		return &cp
	}
	return &http.Client{
		Transport: s.httpClient().Transport,
	}
}

func downloadToFileWithHash(ctx context.Context, cli *http.Client, targetURL, userAgent string, expectedSize int64, dstPath, stageLabel string, report func(string, int64, int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return "", err
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("下载失败（HTTP %d）", resp.StatusCode)
	}
	total := expectedSize
	if resp.ContentLength > 0 {
		total = resp.ContentLength
	}

	tmp, err := os.CreateTemp(filepath.Dir(dstPath), ".apkdl-*.tmp")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	h := sha256.New()
	mw := io.MultiWriter(tmp, h)
	buf := make([]byte, 64<<10)
	var downloaded int64
	report(stageLabel, 0, total)
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, wErr := mw.Write(buf[:n]); wErr != nil {
				return "", wErr
			}
			downloaded += int64(n)
			report(stageLabel, downloaded, total)
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return "", readErr
		}
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return "", err
	}
	ok = true
	return hex.EncodeToString(h.Sum(nil)), nil
}
