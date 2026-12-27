package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"mybilibili/internal/apkdelta"
	"mybilibili/internal/updater"
)

type config struct {
	apkPath    string
	version    string
	target     string
	appID      string
	slug       string
	repo       string
	publicKey  string
	privateKey string
	changelog  string
	outDir     string
	prevDir    string
	maxDeltas  int
	baseURL    string // 可选覆盖下载前缀（测试/镜像直链用），默认 GitHub Releases
}

type prevAPK struct {
	version string
	path    string
}

func main() {
	var (
		apkPath   = flag.String("apk", "", "Path to the newly built, release-signed APK")
		version   = flag.String("version", "", "Release version (e.g. 0.1.15); defaults to mygo.json version")
		target    = flag.String("target", "android-arm64", "Target platform identifier (e.g. android-arm64)")
		appID     = flag.String("app", "", "App identifier (e.g. com.mybilibili); defaults to mygo.json identifier")
		slug      = flag.String("slug", "mybilibili", "Artifact filename prefix")
		repo      = flag.String("repo", envOr("GITHUB_REPOSITORY", updater.DefaultGitHubRepo), "GitHub owner/repo")
		pubKey    = flag.String("public-key", "", "Expected base64 Ed25519 public key; defaults to mygo.json updates.publicKey")
		privEnv   = flag.String("private-key-env", "MYGO_UPDATER_PRIVATE_KEY", "Env var holding base64 Ed25519 private key")
		changelog = flag.String("changelog", "CHANGELOG.md", "Path to CHANGELOG.md for release notes")
		outDir    = flag.String("out-dir", "", "Output directory for .delta files and update-<target>.json (defaults to APK dir)")
		prevDir   = flag.String("prev-dir", "", "Optional local directory of previous APKs (skips GitHub lookup when set)")
		deltas    = flag.Int("deltas", 3, "Maximum number of previous versions to generate delta patches from")
		baseURL   = flag.String("base-url", "", "Optional download URL prefix (defaults to GitHub Release download URL)")
	)
	flag.Parse()

	cfg := config{
		apkPath:    strings.TrimSpace(*apkPath),
		version:    updater.NormalizeVersion(*version),
		target:     strings.TrimSpace(*target),
		appID:      strings.TrimSpace(*appID),
		slug:       strings.TrimSpace(*slug),
		repo:       strings.TrimSpace(*repo),
		publicKey:  strings.TrimSpace(*pubKey),
		privateKey: strings.TrimSpace(os.Getenv(*privEnv)),
		changelog:  strings.TrimSpace(*changelog),
		outDir:     strings.TrimSpace(*outDir),
		prevDir:    strings.TrimSpace(*prevDir),
		maxDeltas:  *deltas,
		baseURL:    strings.TrimRight(strings.TrimSpace(*baseURL), "/"),
	}
	fillDefaultsFromMyGoJSON(&cfg, "mygo.json")

	if err := run(context.Background(), cfg); err != nil {
		fmt.Fprintf(os.Stderr, "apkdelta failed: %v\n", err)
		os.Exit(1)
	}
}

func fillDefaultsFromMyGoJSON(cfg *config, path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var doc struct {
		Identifier string `json:"identifier"`
		Version    string `json:"version"`
		Updates    struct {
			PublicKey string `json:"publicKey"`
			GitHub    string `json:"github"`
		} `json:"updates"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return
	}
	if cfg.version == "" {
		cfg.version = updater.NormalizeVersion(doc.Version)
	}
	if cfg.appID == "" {
		cfg.appID = strings.TrimSpace(doc.Identifier)
	}
	if cfg.publicKey == "" {
		cfg.publicKey = strings.TrimSpace(doc.Updates.PublicKey)
	}
	if cfg.repo == "" && doc.Updates.GitHub != "" {
		cfg.repo = strings.TrimSpace(doc.Updates.GitHub)
	}
}

func run(ctx context.Context, cfg config) error {
	if cfg.apkPath == "" {
		return errors.New("missing -apk path")
	}
	if cfg.version == "" {
		return errors.New("missing -version")
	}
	if cfg.target == "" {
		return errors.New("missing -target")
	}
	if cfg.appID == "" {
		cfg.appID = "com.mybilibili"
	}
	if cfg.slug == "" {
		cfg.slug = "mybilibili"
	}
	if cfg.outDir == "" {
		cfg.outDir = filepath.Dir(cfg.apkPath)
	}
	if cfg.privateKey == "" {
		return errors.New("missing Ed25519 private key (set MYGO_UPDATER_PRIVATE_KEY)")
	}
	priv, err := apkdelta.ParsePrivateKey(cfg.privateKey)
	if err != nil {
		return err
	}
	if cfg.publicKey != "" {
		pub, err := apkdelta.ParsePublicKey(cfg.publicKey)
		if err != nil {
			return err
		}
		derived, ok := priv.Public().(ed25519.PublicKey)
		if !ok || !bytes.Equal(pub, derived) {
			return errors.New("MYGO_UPDATER_PRIVATE_KEY does not match updates.publicKey")
		}
	}

	newBytes, err := os.ReadFile(cfg.apkPath)
	if err != nil {
		return fmt.Errorf("read new apk: %w", err)
	}
	if len(newBytes) == 0 {
		return errors.New("new apk is empty")
	}
	newSumArr := sha256.Sum256(newBytes)
	newSHA := hex.EncodeToString(newSumArr[:])
	newSize := int64(len(newBytes))

	if err := os.MkdirAll(cfg.outDir, 0o755); err != nil {
		return err
	}

	apkName := filepath.Base(cfg.apkPath)
	notes := extractChangelogSection(cfg.changelog, cfg.version)
	fullURL := assetDownloadURL(cfg, apkName)
	fullSig := apkdelta.SignFile(priv, apkdelta.FileStatement{
		App:     cfg.appID,
		Kind:    apkdelta.KindAPK,
		Target:  cfg.target,
		Version: cfg.version,
		SHA256:  newSHA,
	})

	manifest := apkdelta.Manifest{
		Version:    cfg.version,
		Notes:      notes,
		Date:       time.Now().UTC().Format(time.RFC3339),
		URL:        fullURL,
		Size:       newSize,
		SHA256:     newSHA,
		Signature2: fullSig,
	}

	if cfg.maxDeltas > 0 {
		tmpDir, err := os.MkdirTemp("", "mybilibili-apkdelta-*")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmpDir)

		var prevs []prevAPK
		if cfg.prevDir != "" {
			prevs, err = discoverLocalPrevAPKs(cfg.prevDir, cfg.version, cfg.target, cfg.maxDeltas)
		} else {
			prevs, err = fetchGitHubPrevAPKs(ctx, cfg.repo, cfg.version, cfg.target, cfg.maxDeltas, tmpDir)
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: could not fetch previous APKs for deltas: %v\n", err)
		}

		for _, prev := range prevs {
			t0 := time.Now()
			oldBytes, err := os.ReadFile(prev.path)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: skip delta from %s: read old apk: %v\n", prev.version, err)
				continue
			}
			oldSumArr := sha256.Sum256(oldBytes)
			oldSHA := hex.EncodeToString(oldSumArr[:])

			deltaBytes, err := apkdelta.Diff(oldBytes, newBytes)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: skip delta from %s: diff: %v\n", prev.version, err)
				continue
			}
			// 仅当补丁明显小于完整包（< 85%）时才发布
			if int64(len(deltaBytes)) >= (newSize*85)/100 {
				fmt.Printf("Skip delta %s -> %s (%d bytes is not smaller than 85%% of %d bytes)\n",
					prev.version, cfg.version, len(deltaBytes), newSize)
				continue
			}

			deltaName := fmt.Sprintf("%s-%s-to-%s-%s.delta", cfg.slug, prev.version, cfg.version, cfg.target)
			deltaPath := filepath.Join(cfg.outDir, deltaName)
			if err := os.WriteFile(deltaPath, deltaBytes, 0o644); err != nil {
				return fmt.Errorf("write delta %s: %w", deltaName, err)
			}

			// 现场流式自检：确保该补丁能逐字节无损还原出完整新版 APK
			verifyPath := filepath.Join(tmpDir, "verify-"+prev.version+".apk")
			hdr, err := apkdelta.PatchFile(prev.path, deltaPath, verifyPath)
			_ = os.Remove(verifyPath)
			if err != nil || hdr.NewSHA256Hex() != newSHA {
				_ = os.Remove(deltaPath)
				return fmt.Errorf("self-verify delta %s -> %s failed: %v", prev.version, cfg.version, err)
			}

			deltaSumArr := sha256.Sum256(deltaBytes)
			deltaSHA := hex.EncodeToString(deltaSumArr[:])
			deltaSig := apkdelta.SignFile(priv, apkdelta.FileStatement{
				App:     cfg.appID,
				Kind:    apkdelta.KindAPKDelta,
				Target:  cfg.target,
				Version: cfg.version,
				From:    prev.version,
				SHA256:  deltaSHA,
			})

			manifest.Deltas = append(manifest.Deltas, apkdelta.Delta{
				From:       prev.version,
				FromSHA256: oldSHA,
				URL:        assetDownloadURL(cfg, deltaName),
				Size:       int64(len(deltaBytes)),
				SHA256:     deltaSHA,
				Signature2: deltaSig,
			})
			fmt.Printf("Generated & verified %s: %.2f MB -> %.2f MB (saved %.1f%%, %v)\n",
				deltaName,
				float64(newSize)/(1024*1024),
				float64(len(deltaBytes))/(1024*1024),
				(1-float64(len(deltaBytes))/float64(newSize))*100,
				time.Since(t0).Round(time.Millisecond),
			)
		}
	}

	manifestName := fmt.Sprintf("update-%s.json", cfg.target)
	manifestPath := filepath.Join(cfg.outDir, manifestName)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(manifestPath, append(data, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("Wrote signed Android manifest %s (version=%s, deltas=%d)\n", manifestPath, manifest.Version, len(manifest.Deltas))
	return nil
}

func assetDownloadURL(cfg config, name string) string {
	if cfg.baseURL != "" {
		return fmt.Sprintf("%s/%s", cfg.baseURL, url.PathEscape(name))
	}
	return fmt.Sprintf("https://github.com/%s/releases/download/v%s/%s", cfg.repo, url.PathEscape(cfg.version), url.PathEscape(name))
}

var reAPKVersion = regexp.MustCompile(`(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)`)

func discoverLocalPrevAPKs(dir, currentVer, target string, maxDeltas int) ([]prevAPK, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var found []prevAPK
	seen := make(map[string]struct{})
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		low := strings.ToLower(name)
		if !strings.HasSuffix(low, ".apk") {
			continue
		}
		if target != "" && strings.Contains(low, "android-") && !strings.Contains(low, strings.ToLower(target)) {
			continue
		}
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if target != "" {
			if idx := strings.Index(strings.ToLower(stem), "-"+strings.ToLower(target)); idx >= 0 {
				stem = stem[:idx]
			}
		}
		m := reAPKVersion.FindStringSubmatch(stem)
		if len(m) < 2 {
			continue
		}
		ver := updater.NormalizeVersion(m[1])
		if ver == "" || mygo.CompareUpdateVersions(ver, currentVer) >= 0 {
			continue
		}
		if _, dup := seen[ver]; dup {
			continue
		}
		seen[ver] = struct{}{}
		found = append(found, prevAPK{
			version: ver,
			path:    filepath.Join(dir, name),
		})
	}
	sort.Slice(found, func(i, j int) bool {
		return mygo.CompareUpdateVersions(found[i].version, found[j].version) > 0
	})
	if len(found) > maxDeltas {
		found = found[:maxDeltas]
	}
	return found, nil
}

type ghReleaseLite struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name        string `json:"name"`
		DownloadURL string `json:"browser_download_url"`
		Size        int64  `json:"size"`
	} `json:"assets"`
}

func fetchGitHubPrevAPKs(ctx context.Context, repo, currentVer, target string, maxDeltas int, workDir string) ([]prevAPK, error) {
	if repo == "" {
		return nil, errors.New("missing github repo")
	}
	cmd := exec.CommandContext(ctx, "gh", "api", fmt.Sprintf("repos/%s/releases?per_page=15", repo))
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("gh api releases: %w", err)
	}
	var releases []ghReleaseLite
	if err := json.Unmarshal(out, &releases); err != nil {
		return nil, err
	}

	type candidate struct {
		ver       string
		tag       string
		assetName string
		dlURL     string
	}
	var cands []candidate
	for _, r := range releases {
		if r.Draft || r.Prerelease {
			continue
		}
		ver := updater.NormalizeVersion(r.TagName)
		if ver == "" || mygo.CompareUpdateVersions(ver, currentVer) >= 0 {
			continue
		}
		for _, a := range r.Assets {
			low := strings.ToLower(a.Name)
			if !strings.HasSuffix(low, ".apk") {
				continue
			}
			if target != "" && !strings.Contains(low, strings.ToLower(target)) {
				continue
			}
			cands = append(cands, candidate{
				ver:       ver,
				tag:       r.TagName,
				assetName: a.Name,
				dlURL:     a.DownloadURL,
			})
			break
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		return mygo.CompareUpdateVersions(cands[i].ver, cands[j].ver) > 0
	})
	if len(cands) > maxDeltas {
		cands = cands[:maxDeltas]
	}

	var prevs []prevAPK
	httpCli := &http.Client{Timeout: 3 * time.Minute}
	for _, c := range cands {
		dst := filepath.Join(workDir, fmt.Sprintf("prev-%s-%s.apk", c.ver, target))
		dlCmd := exec.CommandContext(ctx, "gh", "release", "download", c.tag, "--repo", repo, "--pattern", c.assetName, "--output", dst, "--clobber")
		if err := dlCmd.Run(); err != nil {
			// gh 失败时退回直连下载
			if err2 := downloadFile(ctx, httpCli, c.dlURL, dst); err2 != nil {
				fmt.Fprintf(os.Stderr, "warning: download previous APK %s failed: %v / %v\n", c.tag, err, err2)
				continue
			}
		}
		prevs = append(prevs, prevAPK{version: c.ver, path: dst})
	}
	return prevs, nil
}

func downloadFile(ctx context.Context, cli *http.Client, rawURL, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(f, resp.Body)
	return err
}

func extractChangelogSection(path, version string) string {
	if path == "" || version == "" {
		return ""
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	ver := updater.NormalizeVersion(version)
	lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	inSec := false
	var buf []string
	for _, line := range lines {
		if strings.HasPrefix(line, "## ") {
			if inSec {
				break
			}
			rest := strings.TrimSpace(line[3:])
			fields := strings.Fields(rest)
			head := ""
			if len(fields) > 0 {
				head = fields[0]
			}
			if strings.HasPrefix(head, "[") {
				head = strings.SplitN(head[1:], "]", 2)[0]
			}
			if updater.NormalizeVersion(head) == ver {
				inSec = true
				continue
			}
		} else if inSec {
			buf = append(buf, line)
		}
	}
	return strings.TrimSpace(strings.Join(buf, "\n"))
}

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}
