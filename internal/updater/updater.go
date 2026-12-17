package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/netproxy"
)

const (
	DefaultGitHubRepo = "Xichun123/MyBilibili"
	DefaultMirrorBase = "https://dl.feralnext.com/mybilibili"
	defaultAPIBase    = "https://api.github.com"
	defaultWebBase    = "https://github.com"
)

var (
	reDownloadHref = regexp.MustCompile(`href="([^"]+/releases/download/[^"]+)"`)
	reRelativeTime = regexp.MustCompile(`<relative-time[^>]*\bdatetime="([^"]+)"`)
)

// Asset 描述 GitHub Release 中的单个安装包附件。
type Asset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
	Size        int64  `json:"size"`
}

// ReleaseInfo 描述一次更新检查的完整结果。
type ReleaseInfo struct {
	CurrentVersion     string
	LatestVersion      string
	HasUpdate          bool
	CanSelfInstall     bool // true 表示可应用内验签下载并自动安装（桌面原地替换 / Android 增量合包并调起系统安装）
	NeedsSystemInstall bool // true 表示需由系统安装器接管完成（Android），不显示桌面端「立即重启应用」
	IsDelta            bool // true 表示本次应用内更新命中轻量增量补丁
	DeltaSize          int64
	NoReleaseYet       bool
	ReleaseNotes       string
	PublishedAt        time.Time
	ReleaseURL         string
	DownloadURL        string
	AssetName          string
	AssetSize          int64

	nativeUpdate  *mygo.Update
	androidUpdate *androidPreparedUpdate
	installFunc   func(ctx context.Context, progress func(downloaded, total int64)) error
}

// Install 在支持应用内自动更新的构建中下载、验签并安装新版本。
func (r *ReleaseInfo) Install(ctx context.Context, progress func(downloaded, total int64)) error {
	return r.InstallWithStage(ctx, func(_ string, downloaded, total int64) {
		if progress != nil {
			progress(downloaded, total)
		}
	})
}

// InstallWithStage 执行应用内下载、合包与安装，同时回传阶段文案（如「正在下载增量更新包」「正在合成新版本安装包」）。
func (r *ReleaseInfo) InstallWithStage(ctx context.Context, onStage InstallStageCallback) error {
	if r == nil {
		return errors.New("暂无可安装的更新")
	}
	if r.installFunc != nil {
		return r.installFunc(ctx, func(downloaded, total int64) {
			if onStage != nil {
				onStage("", downloaded, total)
			}
		})
	}
	if r.androidUpdate != nil {
		return r.androidUpdate.install(ctx, onStage)
	}
	if r.nativeUpdate != nil {
		return r.nativeUpdate.Install(ctx, func(downloaded, total int64) {
			if onStage != nil {
				onStage("", downloaded, total)
			}
		})
	}
	return errors.New("当前安装方式不支持应用内自动更新，请前往下载安装包")
}

// SetInstallFunc 仅用于测试注入自定义安装行为。
func (r *ReleaseInfo) SetInstallFunc(fn func(ctx context.Context, progress func(downloaded, total int64)) error) {
	if r != nil {
		r.installFunc = fn
	}
}

// Service 提供桌面端原生自动更新、Android 签名增量更新与直连加速 / GitHub Releases 多源检查能力。
type Service struct {
	Repo             string
	AppID            string
	PublicKey        string
	CacheDir         string
	MirrorBase       string
	APIBase          string
	WebBase          string
	FallbackVersion  string
	Client           *http.Client
	NativeEnabled    func() bool
	NativeCheck      func(ctx context.Context) (*mygo.Update, error)
	AndroidInstaller AndroidInstaller
	CurrentVersion   func() string
	GOOS             string
	GOARCH           string
}

// NewService 创建默认指向国内直连加速（失败自动回退 GitHub）的更新服务。
func NewService(fallbackVersion string) *Service {
	tr := netproxy.Transport().Clone()
	svc := &Service{
		Repo:            DefaultGitHubRepo,
		AppID:           DefaultAppID,
		PublicKey:       DefaultPublicKey,
		MirrorBase:      DefaultMirrorBase,
		APIBase:         defaultAPIBase,
		WebBase:         defaultWebBase,
		FallbackVersion: fallbackVersion,
		Client: &http.Client{
			Transport: tr,
			Timeout:   15 * time.Second,
		},
		NativeEnabled:    mygo.Updater.Enabled,
		NativeCheck:      mygo.Updater.Check,
		AndroidInstaller: defaultAndroidInstaller(),
		CurrentVersion: func() string {
			if v := NormalizeVersion(mygo.App.Version()); v != "" && v != "0.0.0" {
				return v
			}
			return NormalizeVersion(fallbackVersion)
		},
		GOOS:   runtime.GOOS,
		GOARCH: runtime.GOARCH,
	}
	if runtime.GOOS != "android" && runtime.GOOS != "ios" {
		mygo.Updater.SetSource(newMirrorUpdateSource(
			DefaultMirrorBase,
			defaultWebBase,
			DefaultGitHubRepo,
			runtime.GOOS,
			runtime.GOARCH,
			svc.userAgent(),
			nil,
		))
	}
	return svc
}

// Current 返回当前应用规范化版本号（不带 v 前缀）。
func (s *Service) Current() string {
	if s != nil && s.CurrentVersion != nil {
		if v := NormalizeVersion(s.CurrentVersion()); v != "" {
			return v
		}
	}
	if s != nil {
		return NormalizeVersion(s.FallbackVersion)
	}
	return ""
}

func (s *Service) repo() string {
	if s != nil && strings.TrimSpace(s.Repo) != "" {
		return strings.TrimSpace(s.Repo)
	}
	return DefaultGitHubRepo
}

func (s *Service) mirrorBase() string {
	if s != nil && strings.TrimSpace(s.MirrorBase) != "" {
		return strings.TrimRight(strings.TrimSpace(s.MirrorBase), "/")
	}
	// 若调用方显式指定了自定义 APIBase 或 WebBase（如离线单元测试）而未配置 MirrorBase，则不额外请求公网镜像。
	if s != nil {
		api := strings.TrimRight(strings.TrimSpace(s.APIBase), "/")
		web := strings.TrimRight(strings.TrimSpace(s.WebBase), "/")
		if (api != "" && api != defaultAPIBase) || (web != "" && web != defaultWebBase) {
			return ""
		}
	}
	return DefaultMirrorBase
}

func (s *Service) apiBase() string {
	if s != nil && strings.TrimSpace(s.APIBase) != "" {
		return strings.TrimRight(strings.TrimSpace(s.APIBase), "/")
	}
	return defaultAPIBase
}

func (s *Service) webBase() string {
	if s != nil && strings.TrimSpace(s.WebBase) != "" {
		return strings.TrimRight(strings.TrimSpace(s.WebBase), "/")
	}
	// 若调用方显式指定了自定义 APIBase（如离线单元测试）而未配置 WebBase，则不额外请求公网 github.com。
	if s != nil && strings.TrimSpace(s.APIBase) != "" && strings.TrimRight(strings.TrimSpace(s.APIBase), "/") != defaultAPIBase {
		return ""
	}
	return defaultWebBase
}

func (s *Service) userAgent() string {
	uaVer := s.Current()
	if uaVer == "" {
		uaVer = "dev"
	}
	return "MyBilibili/" + uaVer
}

func (s *Service) httpClient() *http.Client {
	if s != nil && s.Client != nil {
		return s.Client
	}
	return &http.Client{
		Transport: netproxy.Transport(),
		Timeout:   15 * time.Second,
	}
}

func (s *Service) targetPlatform() (string, string) {
	goos, goarch := runtime.GOOS, runtime.GOARCH
	if s != nil && s.GOOS != "" {
		goos = s.GOOS
	}
	if s != nil && s.GOARCH != "" {
		goarch = s.GOARCH
	}
	return goos, goarch
}

// Check 检查 GitHub 最新版本：
//   - 若当前为已启用签名自更新的桌面发布包，优先走 MyGo 原生验签清单检查（支持原地下载与重启更新）；
//   - 若为 Android、开发构建、系统包管理器安装，或线上最新发布尚未附带清单，则平滑回退至 GitHub Releases API，
//     匹配当前平台安装包直链供一键下载。
func (s *Service) Check(ctx context.Context) (*ReleaseInfo, error) {
	current := s.Current()
	repo := s.repo()
	releasesURL := fmt.Sprintf("https://github.com/%s/releases", repo)

	if s.NativeEnabled != nil && s.NativeCheck != nil && s.NativeEnabled() {
		up, err := s.NativeCheck(ctx)
		if err == nil {
			if up == nil {
				return &ReleaseInfo{
					CurrentVersion: current,
					LatestVersion:  current,
					HasUpdate:      false,
					CanSelfInstall: true,
					ReleaseURL:     releasesURL,
				}, nil
			}
			latest := NormalizeVersion(up.Version)
			info := &ReleaseInfo{
				CurrentVersion: current,
				LatestVersion:  latest,
				HasUpdate:      true,
				CanSelfInstall: true,
				ReleaseNotes:   strings.TrimSpace(up.Notes),
				PublishedAt:    up.Date,
				ReleaseURL:     releaseTagURL(repo, latest),
				DownloadURL:    releaseTagURL(repo, latest),
				nativeUpdate:   up,
			}
			// 若更新清单未内置更新日志，优先从直连镜像 latest.json 补拉说明，失败再短超时尝试 GitHub API（均不影响主流程）。
			if info.ReleaseNotes == "" {
				noteCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
				var gh *githubRelease
				if s.mirrorBase() != "" {
					if mRel, mErr := s.fetchLatestMirrorRelease(noteCtx); mErr == nil && mRel != nil && NormalizeVersion(mRel.TagName) == latest {
						gh = mRel
					}
				}
				if gh == nil {
					if apiRel, apiErr := s.fetchLatestGitHubReleaseAPI(noteCtx); apiErr == nil && apiRel != nil && NormalizeVersion(apiRel.TagName) == latest {
						gh = apiRel
					}
				}
				if gh != nil {
					if strings.TrimSpace(gh.Body) != "" {
						info.ReleaseNotes = strings.TrimSpace(gh.Body)
					}
					if gh.HTMLURL != "" {
						info.ReleaseURL = gh.HTMLURL
					}
				}
				cancel()
			}
			return info, nil
		}
		// 若原生清单接口返回 404（例如仓库最新 Release 尚未含 update-*.json），自动降级到 GitHub Releases API。
		if !errors.Is(err, mygo.ErrUpdatesDisabled) && !isManifestNotFound(err) {
			return nil, friendlyCheckError(err)
		}
	}

	goos, goarch := s.targetPlatform()
	if goos == "android" {
		if info, handled, err := s.checkAndroidManifest(ctx, current, goarch); handled {
			return info, err
		}
	}

	return s.checkGitHubRelease(ctx, current)
}

type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []Asset   `json:"assets"`
}

func (s *Service) checkGitHubRelease(ctx context.Context, current string) (*ReleaseInfo, error) {
	repo := s.repo()
	releasesURL := fmt.Sprintf("https://github.com/%s/releases", repo)

	rel, err := s.fetchLatestRelease(ctx, current)
	if err != nil {
		if errors.Is(err, errNoReleaseFound) {
			return &ReleaseInfo{
				CurrentVersion: current,
				LatestVersion:  current,
				HasUpdate:      false,
				NoReleaseYet:   true,
				ReleaseURL:     releasesURL,
			}, nil
		}
		return nil, err
	}

	latest := NormalizeVersion(rel.TagName)
	if latest == "" {
		latest = NormalizeVersion(rel.Name)
	}
	hasUpdate := latest != "" && CompareVersions(latest, current) > 0
	relURL := rel.HTMLURL
	if relURL == "" {
		relURL = releaseTagURL(repo, latest)
	}

	goos, goarch := s.targetPlatform()
	asset := SelectAsset(rel.Assets, goos, goarch)
	dlURL := relURL
	var assetName string
	var assetSize int64
	if asset != nil && asset.DownloadURL != "" {
		dlURL = asset.DownloadURL
		assetName = asset.Name
		assetSize = asset.Size
	}

	return &ReleaseInfo{
		CurrentVersion: current,
		LatestVersion:  latest,
		HasUpdate:      hasUpdate,
		CanSelfInstall: false,
		ReleaseNotes:   strings.TrimSpace(rel.Body),
		PublishedAt:    rel.PublishedAt,
		ReleaseURL:     relURL,
		DownloadURL:    dlURL,
		AssetName:      assetName,
		AssetSize:      assetSize,
	}, nil
}

var errNoReleaseFound = errors.New("no release found")

// fetchLatestRelease 优先走国内直连镜像（Cloudflare R2 自定义域名 latest.json），
// 失败时无缝回退至不受 api.github.com 匿名每小时 60 次限额约束的 github.com Web 入口：
//  1. 直连镜像成功时单次请求即可拿到完整更新日志、精确文件大小与直连安装包地址；
//  2. 若镜像暂不可用，回退至 github.com/<repo>/releases/latest（已是最新时零 API 调用）；
//  3. 检测到新版本时短超时尝试 REST API 补全，限流或异常时无缝回退解析 expanded_assets。
func (s *Service) fetchLatestRelease(ctx context.Context, current string) (*githubRelease, error) {
	if s.mirrorBase() != "" && ctx.Err() == nil {
		mCtx, cancel := withSubTimeout(ctx, 8*time.Second)
		mRel, mErr := s.fetchLatestMirrorRelease(mCtx)
		cancel()
		if mErr == nil && mRel != nil && (NormalizeVersion(mRel.TagName) != "" || NormalizeVersion(mRel.Name) != "") {
			return mRel, nil
		}
	}

	if s.webBase() == "" {
		return s.fetchLatestGitHubReleaseAPI(ctx)
	}

	tag, htmlURL, webErr := s.fetchLatestReleaseTagWeb(ctx)
	if webErr != nil {
		if errors.Is(webErr, errNoReleaseFound) {
			return nil, errNoReleaseFound
		}
		// Web 入口不可用时尝试回退至 REST API
		if ctx.Err() == nil {
			if apiRel, apiErr := s.fetchLatestGitHubReleaseAPI(ctx); apiErr == nil {
				return apiRel, nil
			}
		}
		return nil, webErr
	}

	latest := NormalizeVersion(tag)
	if latest != "" && current != "" && CompareVersions(latest, current) <= 0 {
		return &githubRelease{
			TagName: tag,
			HTMLURL: htmlURL,
		}, nil
	}

	// 发现新版本：优先短超时尝试 REST API 补全更新日志与精确附件大小，失败不影响主流程。
	if ctx.Err() == nil {
		enrichCtx, cancel := withSubTimeout(ctx, 5*time.Second)
		apiRel, apiErr := s.fetchLatestGitHubReleaseAPI(enrichCtx)
		cancel()
		if apiErr == nil && apiRel != nil && (latest == "" || NormalizeVersion(apiRel.TagName) == latest) {
			if apiRel.HTMLURL == "" {
				apiRel.HTMLURL = htmlURL
			}
			return apiRel, nil
		}
	}

	assets, pubAt, _ := s.fetchWebReleaseAssets(ctx, tag)
	return &githubRelease{
		TagName:     tag,
		HTMLURL:     htmlURL,
		PublishedAt: pubAt,
		Assets:      assets,
	}, nil
}

func withSubTimeout(ctx context.Context, maxDur time.Duration) (context.Context, context.CancelFunc) {
	dur := maxDur
	if dl, ok := ctx.Deadline(); ok {
		rem := time.Until(dl)
		if rem <= 0 {
			return ctx, func() {}
		}
		if half := rem / 2; half < dur {
			dur = half
		}
	}
	return context.WithTimeout(ctx, dur)
}

func (s *Service) fetchLatestReleaseTagWeb(ctx context.Context) (string, string, error) {
	webBase := s.webBase()
	endpoint := fmt.Sprintf("%s/%s/releases/latest", webBase, s.repo())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", "", fmt.Errorf("构造检查更新请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.userAgent())

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return "", "", friendlyCheckError(err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", "", errNoReleaseFound
	case http.StatusForbidden, http.StatusTooManyRequests:
		return "", "", errors.New("GitHub 访问受限，请稍后再试")
	default:
		return "", "", fmt.Errorf("检查更新失败（GitHub 返回 %d）", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil {
		return "", "", fmt.Errorf("读取 GitHub 发布信息失败: %w", err)
	}

	var payload struct {
		TagName string `json:"tag_name"`
	}
	_ = json.Unmarshal(body, &payload)
	tag := strings.TrimSpace(payload.TagName)

	var finalPath string
	if resp.Request != nil && resp.Request.URL != nil {
		finalPath = resp.Request.URL.Path
	}
	if tag == "" && finalPath != "" {
		tag = extractTagFromReleasePath(finalPath)
	}
	if tag == "" {
		if isReleasesIndexPath(finalPath) {
			return "", "", errNoReleaseFound
		}
		return "", "", errors.New("无法识别 GitHub 最新发布版本")
	}

	htmlURL := fmt.Sprintf("%s/%s/releases/tag/%s", webBase, s.repo(), url.PathEscape(tag))
	return tag, htmlURL, nil
}

func (s *Service) fetchWebReleaseAssets(ctx context.Context, tag string) ([]Asset, time.Time, error) {
	webBase := s.webBase()
	if webBase == "" || strings.TrimSpace(tag) == "" {
		return nil, time.Time{}, nil
	}
	endpoint := fmt.Sprintf("%s/%s/releases/expanded_assets/%s", webBase, s.repo(), url.PathEscape(tag))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, time.Time{}, err
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", s.userAgent())

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, time.Time{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, time.Time{}, fmt.Errorf("expanded_assets status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, time.Time{}, err
	}
	assets, pubAt := parseExpandedAssetsHTML(webBase, string(body))
	return assets, pubAt, nil
}

func parseExpandedAssetsHTML(webBase, htmlBody string) ([]Asset, time.Time) {
	baseURL, err := url.Parse(webBase)
	if err != nil {
		return nil, time.Time{}
	}
	matches := reDownloadHref.FindAllStringSubmatch(htmlBody, -1)
	seen := make(map[string]struct{}, len(matches))
	assets := make([]Asset, 0, len(matches))
	for _, m := range matches {
		rawHref := strings.TrimSpace(html.UnescapeString(m[1]))
		if rawHref == "" {
			continue
		}
		ref, err := url.Parse(rawHref)
		if err != nil {
			continue
		}
		resolved := baseURL.ResolveReference(ref)
		dlURL := resolved.String()
		if _, dup := seen[dlURL]; dup {
			continue
		}
		base := path.Base(resolved.Path)
		if base == "" || base == "." || base == "/" {
			continue
		}
		name, err := url.PathUnescape(base)
		if err != nil || name == "" {
			name = base
		}
		seen[dlURL] = struct{}{}
		assets = append(assets, Asset{
			Name:        name,
			DownloadURL: dlURL,
		})
	}

	var pubAt time.Time
	if m := reRelativeTime.FindStringSubmatch(htmlBody); len(m) > 1 {
		if t, err := time.Parse(time.RFC3339, strings.TrimSpace(m[1])); err == nil {
			pubAt = t
		}
	}
	return assets, pubAt
}

func extractTagFromReleasePath(urlPath string) string {
	const marker = "/releases/tag/"
	idx := strings.Index(urlPath, marker)
	if idx < 0 {
		return ""
	}
	rest := strings.Trim(urlPath[idx+len(marker):], "/")
	if rest == "" {
		return ""
	}
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		rest = rest[:slash]
	}
	if unescaped, err := url.PathUnescape(rest); err == nil {
		rest = unescaped
	}
	return strings.TrimSpace(rest)
}

func isReleasesIndexPath(urlPath string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(urlPath), "/")
	return strings.HasSuffix(trimmed, "/releases")
}

func (s *Service) fetchLatestMirrorRelease(ctx context.Context) (*githubRelease, error) {
	base := s.mirrorBase()
	if base == "" {
		return nil, errors.New("mirror base not configured")
	}
	endpoint := base + "/latest.json"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.userAgent())

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mirror status %d", resp.StatusCode)
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

// mirrorUpdateSource 为桌面端 mygo.Updater 提供「自有域名 R2 直连优先 + GitHub 自动回退」数据源，
// 签名校验仍由 mygo.Updater 使用编译内嵌的 Ed25519 公钥强制执行。
type mirrorUpdateSource struct {
	mirrorBase string
	webBase    string
	repo       string
	goos       string
	goarch     string
	userAgent  string
	client     *http.Client
}

func newMirrorUpdateSource(mirrorBase, webBase, repo, goos, goarch, userAgent string, client *http.Client) *mirrorUpdateSource {
	if client == nil {
		tr := netproxy.Transport().Clone()
		tr.ResponseHeaderTimeout = 15 * time.Second
		client = &http.Client{Transport: tr}
	}
	return &mirrorUpdateSource{
		mirrorBase: strings.TrimRight(strings.TrimSpace(mirrorBase), "/"),
		webBase:    strings.TrimRight(strings.TrimSpace(webBase), "/"),
		repo:       strings.TrimSpace(repo),
		goos:       goos,
		goarch:     goarch,
		userAgent:  userAgent,
		client:     client,
	}
}

func (m *mirrorUpdateSource) Manifest(ctx context.Context, prereleases bool) (io.ReadCloser, error) {
	manifestName := fmt.Sprintf("update-%s-%s.json", m.goos, m.goarch)
	var urls []string
	if !prereleases && m.mirrorBase != "" {
		urls = append(urls, m.mirrorBase+"/"+manifestName)
	}
	if m.webBase != "" && m.repo != "" {
		urls = append(urls, fmt.Sprintf("%s/%s/releases/latest/download/%s", m.webBase, m.repo, manifestName))
	}
	return m.openCandidates(ctx, urls, 8*time.Second)
}

func (m *mirrorUpdateSource) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	urls := mirrorCandidateURLs(rawURL, m.mirrorBase, m.webBase, m.repo)
	return m.openCandidates(ctx, urls, 0)
}

func (m *mirrorUpdateSource) openCandidates(ctx context.Context, urls []string, primaryTimeout time.Duration) (io.ReadCloser, error) {
	if len(urls) == 0 {
		return nil, errors.New("未配置可用的更新源地址")
	}
	var lastErr error
	for i, target := range urls {
		reqCtx := ctx
		var cancel context.CancelFunc
		// 存在备用地址时为首个地址设定较短首包超时，避免单源卡死耗尽整体预算。
		if i < len(urls)-1 && primaryTimeout > 0 {
			reqCtx, cancel = withSubTimeout(ctx, primaryTimeout)
		}
		req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target, nil)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		if m.userAgent != "" {
			req.Header.Set("User-Agent", m.userAgent)
		}
		resp, err := m.client.Do(req)
		if err != nil {
			if cancel != nil {
				cancel()
			}
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if cancel != nil {
				return &cancelOnCloseReadCloser{ReadCloser: resp.Body, cancel: cancel}, nil
			}
			return resp.Body, nil
		}
		resp.Body.Close()
		if cancel != nil {
			cancel()
		}
		lastErr = fmt.Errorf("GET %s: %s", target, resp.Status)
	}
	return nil, lastErr
}

type cancelOnCloseReadCloser struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnCloseReadCloser) Close() error {
	err := c.ReadCloser.Close()
	if c.cancel != nil {
		c.cancel()
	}
	return err
}

func mirrorCandidateURLs(rawURL, mirrorBase, webBase, repo string) []string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil
	}
	mirrorPrefix := strings.TrimRight(strings.TrimSpace(mirrorBase), "/") + "/"
	ghPrefix := fmt.Sprintf("%s/%s/releases/download/", strings.TrimRight(strings.TrimSpace(webBase), "/"), strings.TrimSpace(repo))

	if mirrorBase != "" && strings.HasPrefix(rawURL, mirrorPrefix) {
		rel := strings.TrimPrefix(rawURL, mirrorPrefix)
		if webBase != "" && repo != "" && rel != "" {
			return []string{rawURL, ghPrefix + rel}
		}
		return []string{rawURL}
	}
	if webBase != "" && repo != "" && strings.HasPrefix(rawURL, ghPrefix) {
		rel := strings.TrimPrefix(rawURL, ghPrefix)
		if mirrorBase != "" && rel != "" {
			return []string{mirrorPrefix + rel, rawURL}
		}
		return []string{rawURL}
	}
	return []string{rawURL}
}

func (s *Service) fetchLatestGitHubReleaseAPI(ctx context.Context) (*githubRelease, error) {
	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", s.apiBase(), s.repo())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("构造检查更新请求失败: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", s.userAgent())

	resp, err := s.httpClient().Do(req)
	if err != nil {
		return nil, friendlyCheckError(err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return nil, errNoReleaseFound
	case http.StatusForbidden, http.StatusTooManyRequests:
		return nil, errors.New("GitHub 接口访问受限，请稍后再试")
	default:
		return nil, fmt.Errorf("检查更新失败（GitHub 返回 %d）", resp.StatusCode)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析 GitHub 发布信息失败: %w", err)
	}
	return &rel, nil
}

func releaseTagURL(repo, version string) string {
	v := NormalizeVersion(version)
	if v == "" {
		return fmt.Sprintf("https://github.com/%s/releases", repo)
	}
	return fmt.Sprintf("https://github.com/%s/releases/tag/v%s", repo, v)
}

func isManifestNotFound(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "404") || strings.Contains(strings.ToLower(msg), "not found")
}

func friendlyCheckError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("连接 GitHub 超时，请检查网络或代理设置")
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("已取消检查更新")
	}
	msg := err.Error()
	if strings.Contains(msg, "403") || strings.Contains(msg, "429") {
		return errors.New("GitHub 接口访问受限，请稍后再试")
	}
	return fmt.Errorf("检查更新失败：%s", msg)
}

// NormalizeVersion 去掉首尾空白及前缀 v/V，返回规范化语义版本字符串。
func NormalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	return strings.TrimSpace(v)
}

// CompareVersions 按语义版本规则比较 a 与 b（返回 >0 表示 a 更新，<0 表示 a 更旧，0 表示相等）。
func CompareVersions(a, b string) int {
	na := parseSemver(a)
	nb := parseSemver(b)
	maxLen := max(len(na.core), len(nb.core))
	for i := range maxLen {
		va, vb := 0, 0
		if i < len(na.core) {
			va = na.core[i]
		}
		if i < len(nb.core) {
			vb = nb.core[i]
		}
		if va != vb {
			if va > vb {
				return 1
			}
			return -1
		}
	}
	// 无预发布标识（正式版）高于带预发布标识（如 1.0.0 > 1.0.0-beta.1）
	if na.pre == "" && nb.pre == "" {
		return 0
	}
	if na.pre == "" {
		return 1
	}
	if nb.pre == "" {
		return -1
	}
	return comparePrerelease(na.pre, nb.pre)
}

type semver struct {
	core []int
	pre  string
}

func parseSemver(raw string) semver {
	s := NormalizeVersion(raw)
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	core := make([]int, 0, len(parts))
	for _, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil {
			n = 0
		}
		core = append(core, n)
	}
	return semver{core: core, pre: pre}
}

func comparePrerelease(a, b string) int {
	pa := strings.Split(a, ".")
	pb := strings.Split(b, ".")
	n := min(len(pa), len(pb))
	for i := range n {
		if pa[i] == pb[i] {
			continue
		}
		ia, ea := strconv.Atoi(pa[i])
		ib, eb := strconv.Atoi(pb[i])
		switch {
		case ea == nil && eb == nil:
			if ia > ib {
				return 1
			}
			return -1
		case ea == nil:
			return -1
		case eb == nil:
			return 1
		default:
			if pa[i] > pb[i] {
				return 1
			}
			return -1
		}
	}
	if len(pa) == len(pb) {
		return 0
	}
	if len(pa) > len(pb) {
		return 1
	}
	return -1
}

// SelectAsset 根据目标系统与架构从 GitHub Release 附件列表中挑选最匹配的安装包。
func SelectAsset(assets []Asset, goos, goarch string) *Asset {
	bestIdx := -1
	bestScore := 0
	for i, a := range assets {
		score := scoreAsset(a.Name, goos, goarch)
		if score > bestScore {
			bestScore = score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil
	}
	cp := assets[bestIdx]
	return &cp
}

func scoreAsset(name, goos, goarch string) int {
	low := strings.ToLower(name)
	// 跳过更新清单、校验和与增量补丁
	if strings.HasSuffix(low, ".json") || strings.HasSuffix(low, ".delta") ||
		strings.Contains(low, "sha256") || strings.HasSuffix(low, ".sh") || strings.HasSuffix(low, ".ps1") {
		return 0
	}

	archMatch := matchArch(low, goarch)
	switch goos {
	case "android":
		if !strings.HasSuffix(low, ".apk") {
			return 0
		}
		if archMatch {
			return 100
		}
		return 70
	case "darwin":
		if strings.HasSuffix(low, ".dmg") {
			if archMatch {
				return 100
			}
			if strings.Contains(low, "universal") {
				return 90
			}
			if !hasExplicitOtherArch(low, goarch) {
				return 70
			}
			return 0
		}
		if strings.HasSuffix(low, ".tar.gz") && strings.Contains(low, "darwin") && archMatch {
			return 60
		}
	case "windows":
		if strings.HasSuffix(low, ".exe") {
			base := 80
			if strings.Contains(low, "setup") {
				base = 90
			}
			if archMatch {
				return base + 10
			}
			if !hasExplicitOtherArch(low, goarch) {
				return base - 10
			}
			return 0
		}
	case "linux":
		if strings.Contains(low, "darwin") || strings.Contains(low, "windows") || strings.Contains(low, "android") {
			return 0
		}
		switch {
		case strings.HasSuffix(low, ".deb"):
			if archMatch {
				return 100
			}
			if !hasExplicitOtherArch(low, goarch) {
				return 65
			}
		case strings.HasSuffix(low, ".tar.gz"):
			if archMatch {
				return 90
			}
			if !hasExplicitOtherArch(low, goarch) {
				return 60
			}
		case strings.HasSuffix(low, ".rpm"):
			if archMatch {
				return 80
			}
		}
	}
	return 0
}

func matchArch(low, goarch string) bool {
	switch goarch {
	case "arm64":
		return strings.Contains(low, "arm64") || strings.Contains(low, "aarch64")
	case "amd64":
		return strings.Contains(low, "amd64") || strings.Contains(low, "x86_64") || strings.Contains(low, "x64")
	default:
		return strings.Contains(low, goarch)
	}
}

func hasExplicitOtherArch(low, goarch string) bool {
	switch goarch {
	case "arm64":
		return strings.Contains(low, "amd64") || strings.Contains(low, "x86_64") || strings.Contains(low, "x64")
	case "amd64":
		return strings.Contains(low, "arm64") || strings.Contains(low, "aarch64")
	default:
		return false
	}
}
