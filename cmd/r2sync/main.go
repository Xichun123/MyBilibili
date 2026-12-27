package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/updater"
)

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name        string `json:"name"`
	DownloadURL string `json:"browser_download_url"`
	Size        int64  `json:"size"`
}

type r2Client struct {
	endpoint  string
	bucket    string
	accessKey string
	secretKey string
	region    string
	http      *http.Client
}

func main() {
	var (
		repo       = flag.String("repo", envOr("GITHUB_REPOSITORY", updater.DefaultGitHubRepo), "GitHub owner/repo")
		tag        = flag.String("tag", os.Getenv("TAG"), "Release tag to sync (e.g. v0.1.4)")
		accountID  = flag.String("account-id", os.Getenv("R2_ACCOUNT_ID"), "Cloudflare account ID")
		bucket     = flag.String("bucket", os.Getenv("R2_BUCKET"), "Cloudflare R2 bucket name")
		accessKey  = flag.String("access-key", os.Getenv("R2_ACCESS_KEY_ID"), "R2 S3 access key ID")
		secretKey  = flag.String("secret-key", os.Getenv("R2_SECRET_ACCESS_KEY"), "R2 S3 secret access key")
		publicBase = flag.String("public-base", envOr("R2_PUBLIC_BASE", updater.DefaultMirrorBase), "Public base URL for synced prefix")
		prefix     = flag.String("prefix", envOr("R2_PREFIX", "mybilibili"), "Object key prefix inside bucket")
		keep       = flag.Int("keep", envIntOr("R2_KEEP_RELEASES", 5), "Number of newest release directories to retain in R2")
		assetsDir  = flag.String("assets-dir", "", "Optional local directory of already downloaded release assets")
	)
	flag.Parse()

	if err := run(context.Background(), config{
		repo:       strings.TrimSpace(*repo),
		tag:        strings.TrimSpace(*tag),
		accountID:  strings.TrimSpace(*accountID),
		bucket:     strings.TrimSpace(*bucket),
		accessKey:  strings.TrimSpace(*accessKey),
		secretKey:  strings.TrimSpace(*secretKey),
		publicBase: strings.TrimRight(strings.TrimSpace(*publicBase), "/"),
		prefix:     strings.Trim(strings.TrimSpace(*prefix), "/"),
		keep:       *keep,
		assetsDir:  strings.TrimSpace(*assetsDir),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "r2sync failed: %v\n", err)
		os.Exit(1)
	}
}

type config struct {
	repo       string
	tag        string
	accountID  string
	bucket     string
	accessKey  string
	secretKey  string
	publicBase string
	prefix     string
	keep       int
	assetsDir  string
}

func run(ctx context.Context, cfg config) error {
	if cfg.repo == "" || cfg.tag == "" {
		return errors.New("missing -repo or -tag")
	}
	if cfg.accountID == "" || cfg.bucket == "" || cfg.accessKey == "" || cfg.secretKey == "" {
		return errors.New("missing R2 credentials (R2_ACCOUNT_ID, R2_BUCKET, R2_ACCESS_KEY_ID, R2_SECRET_ACCESS_KEY)")
	}
	if cfg.publicBase == "" {
		return errors.New("missing -public-base")
	}
	if cfg.keep < 1 {
		cfg.keep = 1
	}

	rel, err := fetchGHReleaseMetadata(ctx, cfg.repo, cfg.tag)
	if err != nil {
		return fmt.Errorf("fetch release metadata: %w", err)
	}

	workDir := cfg.assetsDir
	if workDir == "" {
		tmp, err := os.MkdirTemp("", "mybilibili-r2sync-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		workDir = tmp
		fmt.Printf("Downloading %d assets for %s from %s...\n", len(rel.Assets), cfg.tag, cfg.repo)
		if err := downloadGHAssets(ctx, cfg.repo, cfg.tag, workDir); err != nil {
			return fmt.Errorf("download release assets: %w", err)
		}
	}

	cli := &r2Client{
		endpoint:  fmt.Sprintf("https://%s.r2.cloudflarestorage.com", cfg.accountID),
		bucket:    cfg.bucket,
		accessKey: cfg.accessKey,
		secretKey: cfg.secretKey,
		region:    "auto",
		http: &http.Client{
			Timeout: 5 * time.Minute,
		},
	}

	entries, err := os.ReadDir(workDir)
	if err != nil {
		return err
	}

	var regularFiles []string
	var manifestFiles []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if isUpdateManifest(name) {
			manifestFiles = append(manifestFiles, name)
		} else {
			regularFiles = append(regularFiles, name)
		}
	}
	sort.Strings(regularFiles)
	sort.Strings(manifestFiles)

	keyJoin := func(parts ...string) string {
		clean := make([]string, 0, len(parts)+1)
		if cfg.prefix != "" {
			clean = append(clean, cfg.prefix)
		}
		for _, p := range parts {
			p = strings.Trim(p, "/")
			if p != "" {
				clean = append(clean, p)
			}
		}
		return strings.Join(clean, "/")
	}

	// 1. 并发上传全部安装包、归档与增量补丁（先传文件再更新清单，避免出现悬空指针）
	var totalBytes atomic.Int64
	if err := uploadConcurrent(ctx, regularFiles, 6, func(name string) error {
		localPath := filepath.Join(workDir, name)
		data, err := os.ReadFile(localPath)
		if err != nil {
			return err
		}
		key := keyJoin(cfg.tag, name)
		if err := cli.putObject(ctx, key, data, contentTypeFor(name), "public, max-age=31536000, immutable"); err != nil {
			return fmt.Errorf("upload %s: %w", key, err)
		}
		totalBytes.Add(int64(len(data)))
		return nil
	}); err != nil {
		return err
	}

	// 2. 重写桌面更新清单中的下载地址指向 R2 公开域名，上传至版本目录与根目录最新清单
	for _, name := range manifestFiles {
		raw, err := os.ReadFile(filepath.Join(workDir, name))
		if err != nil {
			return err
		}
		rewritten, err := rewriteManifestURLs(raw, cfg.repo, cfg.publicBase)
		if err != nil {
			return fmt.Errorf("rewrite manifest %s: %w", name, err)
		}
		verKey := keyJoin(cfg.tag, name)
		if err := cli.putObject(ctx, verKey, rewritten, "application/json; charset=utf-8", "public, max-age=3600"); err != nil {
			return fmt.Errorf("upload %s: %w", verKey, err)
		}
		latestKey := keyJoin(name)
		if err := cli.putObject(ctx, latestKey, rewritten, "application/json; charset=utf-8", "no-cache"); err != nil {
			return fmt.Errorf("upload %s: %w", latestKey, err)
		}
	}

	// 3. 生成并上传 latest.json（供 Android 端与桌面端非原生更新通道直连检查）
	latestJSON, err := buildLatestJSON(rel, cfg.publicBase)
	if err != nil {
		return fmt.Errorf("build latest.json: %w", err)
	}
	latestMetaKey := keyJoin("latest.json")
	if err := cli.putObject(ctx, latestMetaKey, latestJSON, "application/json; charset=utf-8", "no-cache"); err != nil {
		return fmt.Errorf("upload %s: %w", latestMetaKey, err)
	}

	fmt.Printf("Uploaded %d assets + %d manifests + latest.json for %s (%.1f MB) to %s\n",
		len(regularFiles), len(manifestFiles), cfg.tag, float64(totalBytes.Load())/(1024*1024), cfg.publicBase)

	// 4. 仅保留最近 N 个版本目录，自动清理更早历史版本以长期控制 R2 免费额度占用
	deleted, kept, err := pruneOldReleases(ctx, cli, cfg.prefix, cfg.tag, cfg.keep)
	if err != nil {
		return fmt.Errorf("prune old releases: %w", err)
	}
	fmt.Printf("Retention check complete: kept %v, deleted %d old object(s)\n", kept, deleted)
	return nil
}

func isUpdateManifest(name string) bool {
	return strings.HasPrefix(name, "update-") && strings.HasSuffix(name, ".json")
}

func contentTypeFor(name string) string {
	low := strings.ToLower(name)
	switch {
	case strings.HasSuffix(low, ".json"):
		return "application/json; charset=utf-8"
	case strings.HasSuffix(low, ".apk"):
		return "application/vnd.android.package-archive"
	case strings.HasSuffix(low, ".dmg"):
		return "application/x-apple-diskimage"
	case strings.HasSuffix(low, ".exe"):
		return "application/vnd.microsoft.portable-executable"
	case strings.HasSuffix(low, ".deb"):
		return "application/vnd.debian.binary-package"
	case strings.HasSuffix(low, ".rpm"):
		return "application/x-rpm"
	case strings.HasSuffix(low, ".tar.gz"), strings.HasSuffix(low, ".tgz"):
		return "application/gzip"
	default:
		return "application/octet-stream"
	}
}

func rewriteManifestURLs(raw []byte, repo, publicBase string) ([]byte, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	ghPrefix := fmt.Sprintf("https://github.com/%s/releases/download/", repo)
	mirrorPrefix := strings.TrimRight(publicBase, "/") + "/"

	rewriteStr := func(v any) any {
		s, ok := v.(string)
		if !ok {
			return v
		}
		if strings.HasPrefix(s, ghPrefix) {
			return mirrorPrefix + strings.TrimPrefix(s, ghPrefix)
		}
		return s
	}

	if u, ok := doc["url"]; ok {
		doc["url"] = rewriteStr(u)
	}
	if appImg, ok := doc["appImage"].(map[string]any); ok {
		if u, ok := appImg["url"]; ok {
			appImg["url"] = rewriteStr(u)
		}
	}
	if deltas, ok := doc["deltas"].([]any); ok {
		for _, item := range deltas {
			if m, ok := item.(map[string]any); ok {
				if u, ok := m["url"]; ok {
					m["url"] = rewriteStr(u)
				}
			}
		}
	}

	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

func buildLatestJSON(rel *ghRelease, publicBase string) ([]byte, error) {
	base := strings.TrimRight(publicBase, "/")
	out := ghRelease{
		TagName:     rel.TagName,
		Name:        rel.Name,
		Body:        rel.Body,
		HTMLURL:     rel.HTMLURL,
		PublishedAt: rel.PublishedAt,
		Assets:      make([]ghAsset, 0, len(rel.Assets)),
	}
	for _, a := range rel.Assets {
		out.Assets = append(out.Assets, ghAsset{
			Name:        a.Name,
			DownloadURL: fmt.Sprintf("%s/%s/%s", base, url.PathEscape(rel.TagName), url.PathEscape(a.Name)),
			Size:        a.Size,
		})
	}
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func pruneOldReleases(ctx context.Context, cli *r2Client, prefix, currentTag string, keep int) (int, []string, error) {
	listPrefix := ""
	if prefix != "" {
		listPrefix = strings.Trim(prefix, "/") + "/"
	}
	keys, err := cli.listObjects(ctx, listPrefix)
	if err != nil {
		return 0, nil, err
	}

	byTag := make(map[string][]string)
	for _, k := range keys {
		rel := strings.TrimPrefix(k, listPrefix)
		slash := strings.IndexByte(rel, '/')
		if slash <= 0 {
			continue
		}
		dir := rel[:slash]
		if !isReleaseTagDir(dir) {
			continue
		}
		byTag[dir] = append(byTag[dir], k)
	}

	tags := make([]string, 0, len(byTag))
	for t := range byTag {
		tags = append(tags, t)
	}
	kept, toDelete := selectTagsToPrune(tags, currentTag, keep)
	if len(toDelete) == 0 {
		return 0, kept, nil
	}

	var delKeys []string
	for _, t := range toDelete {
		delKeys = append(delKeys, byTag[t]...)
	}
	if err := uploadConcurrent(ctx, delKeys, 8, func(key string) error {
		return cli.deleteObject(ctx, key)
	}); err != nil {
		return 0, kept, err
	}
	return len(delKeys), kept, nil
}

func isReleaseTagDir(name string) bool {
	if len(name) < 2 || (name[0] != 'v' && name[0] != 'V') {
		return false
	}
	return name[1] >= '0' && name[1] <= '9'
}

func selectTagsToPrune(tags []string, currentTag string, keep int) (kept []string, prune []string) {
	if keep < 1 {
		keep = 1
	}
	sorted := append([]string(nil), tags...)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i] == currentTag {
			return true
		}
		if sorted[j] == currentTag {
			return false
		}
		cmp := mygo.CompareUpdateVersions(updater.NormalizeVersion(sorted[i]), updater.NormalizeVersion(sorted[j]))
		if cmp != 0 {
			return cmp > 0
		}
		return sorted[i] > sorted[j]
	})
	if len(sorted) <= keep {
		return sorted, nil
	}
	return sorted[:keep], sorted[keep:]
}

func fetchGHReleaseMetadata(ctx context.Context, repo, tag string) (*ghRelease, error) {
	cmd := exec.CommandContext(ctx, "gh", "api", fmt.Sprintf("repos/%s/releases/tags/%s", repo, tag))
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("gh api: %w: %s", err, strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, err
	}
	var rel ghRelease
	if err := json.Unmarshal(out, &rel); err != nil {
		return nil, err
	}
	return &rel, nil
}

func downloadGHAssets(ctx context.Context, repo, tag, dir string) error {
	cmd := exec.CommandContext(ctx, "gh", "release", "download", tag, "--repo", repo, "--dir", dir, "--clobber")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func uploadConcurrent(ctx context.Context, items []string, workers int, fn func(string) error) error {
	if len(items) == 0 {
		return nil
	}
	if workers < 1 {
		workers = 1
	}
	ch := make(chan string)
	errCh := make(chan error, 1)
	var wg sync.WaitGroup
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range ch {
				if ctx.Err() != nil {
					return
				}
				if err := fn(item); err != nil {
					select {
					case errCh <- err:
					default:
					}
					cancel()
					return
				}
			}
		}()
	}

	for _, item := range items {
		select {
		case <-ctx.Done():
		case ch <- item:
		}
	}
	close(ch)
	wg.Wait()

	select {
	case err := <-errCh:
		return err
	default:
		return nil
	}
}

func (c *r2Client) putObject(ctx context.Context, key string, body []byte, contentType, cacheControl string) error {
	payloadHash := sha256Hex(body)
	targetURL := fmt.Sprintf("%s/%s/%s", c.endpoint, url.PathEscape(c.bucket), escapeS3Key(key))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.ContentLength = int64(len(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if cacheControl != "" {
		req.Header.Set("Cache-Control", cacheControl)
	}
	c.signV4(req, payloadHash)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("PUT %s: HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

func (c *r2Client) deleteObject(ctx context.Context, key string) error {
	payloadHash := sha256Hex(nil)
	targetURL := fmt.Sprintf("%s/%s/%s", c.endpoint, url.PathEscape(c.bucket), escapeS3Key(key))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, targetURL, nil)
	if err != nil {
		return err
	}
	c.signV4(req, payloadHash)

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("DELETE %s: HTTP %d: %s", key, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}

type listBucketResult struct {
	IsTruncated           bool   `xml:"IsTruncated"`
	NextContinuationToken string `xml:"NextContinuationToken"`
	Contents              []struct {
		Key string `xml:"Key"`
	} `xml:"Contents"`
}

func (c *r2Client) listObjects(ctx context.Context, prefix string) ([]string, error) {
	var all []string
	var token string
	for {
		q := url.Values{}
		q.Set("list-type", "2")
		if prefix != "" {
			q.Set("prefix", prefix)
		}
		if token != "" {
			q.Set("continuation-token", token)
		}
		targetURL := fmt.Sprintf("%s/%s?%s", c.endpoint, url.PathEscape(c.bucket), q.Encode())
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
		if err != nil {
			return nil, err
		}
		c.signV4(req, sha256Hex(nil))

		resp, err := c.http.Do(req)
		if err != nil {
			return nil, err
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("LIST prefix=%q: HTTP %d: %s", prefix, resp.StatusCode, strings.TrimSpace(string(body)))
		}
		var parsed listBucketResult
		if err := xml.Unmarshal(body, &parsed); err != nil {
			return nil, fmt.Errorf("parse list xml: %w", err)
		}
		for _, item := range parsed.Contents {
			all = append(all, item.Key)
		}
		if !parsed.IsTruncated || parsed.NextContinuationToken == "" {
			break
		}
		token = parsed.NextContinuationToken
	}
	return all, nil
}

func (c *r2Client) signV4(req *http.Request, payloadHash string) {
	now := time.Now().UTC()
	amzDate := now.Format("20060102T150405Z")
	dateStamp := now.Format("20060102")
	service := "s3"

	req.Header.Set("Host", req.URL.Host)
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", payloadHash)

	canonicalURI := req.URL.EscapedPath()
	if canonicalURI == "" {
		canonicalURI = "/"
	}
	canonicalQuery := canonicalQueryString(req.URL.Query())
	canonicalHeaders := fmt.Sprintf("host:%s\nx-amz-content-sha256:%s\nx-amz-date:%s\n",
		req.URL.Host, payloadHash, amzDate)
	signedHeaders := "host;x-amz-content-sha256;x-amz-date"

	canonicalRequest := strings.Join([]string{
		req.Method,
		canonicalURI,
		canonicalQuery,
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")

	credentialScope := fmt.Sprintf("%s/%s/%s/aws4_request", dateStamp, c.region, service)
	stringToSign := strings.Join([]string{
		"AWS4-HMAC-SHA256",
		amzDate,
		credentialScope,
		sha256Hex([]byte(canonicalRequest)),
	}, "\n")

	kDate := hmacSHA256([]byte("AWS4"+c.secretKey), dateStamp)
	kRegion := hmacSHA256(kDate, c.region)
	kService := hmacSHA256(kRegion, service)
	kSigning := hmacSHA256(kService, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))

	authHeader := fmt.Sprintf("AWS4-HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		c.accessKey, credentialScope, signedHeaders, signature)
	req.Header.Set("Authorization", authHeader)
}

func canonicalQueryString(q url.Values) string {
	if len(q) == 0 {
		return ""
	}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		vals := append([]string(nil), q[k]...)
		sort.Strings(vals)
		for _, v := range vals {
			parts = append(parts, awsEncode(k)+"="+awsEncode(v))
		}
	}
	return strings.Join(parts, "&")
}

func escapeS3Key(key string) string {
	segs := strings.Split(strings.TrimLeft(key, "/"), "/")
	for i, s := range segs {
		segs[i] = awsEncode(s)
	}
	return strings.Join(segs, "/")
}

func awsEncode(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, data string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(data))
	return mac.Sum(nil)
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func envIntOr(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
