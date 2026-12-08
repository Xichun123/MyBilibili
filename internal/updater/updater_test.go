package updater

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.0.3", "0.0.2", 1},
		{"v0.0.3", "0.0.2", 1},
		{"0.0.2", "v0.0.2", 0},
		{"0.0.2", "0.0.3", -1},
		{"0.1.0", "0.0.9", 1},
		{"1.0.0", "1.0.0-beta.1", 1},
		{"1.0.0-beta.10", "1.0.0-beta.2", 1},
		{"1.0.0-beta.2", "1.0.0-beta.2", 0},
		{"1.2.0+build.1", "1.2.0", 0},
	}
	for _, tc := range cases {
		got := CompareVersions(tc.a, tc.b)
		if (got > 0) != (tc.want > 0) || (got < 0) != (tc.want < 0) || (got == 0) != (tc.want == 0) {
			t.Errorf("CompareVersions(%q, %q) = %d, want sign %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestSelectAsset(t *testing.T) {
	assets := []Asset{
		{Name: "update-darwin-arm64.json", DownloadURL: "https://example/update.json"},
		{Name: "mybilibili-0.0.3-arm64.dmg", DownloadURL: "https://example/mac-arm64.dmg"},
		{Name: "mybilibili-0.0.3-amd64.dmg", DownloadURL: "https://example/mac-amd64.dmg"},
		{Name: "mybilibili-0.0.3-setup-amd64.exe", DownloadURL: "https://example/win-amd64.exe"},
		{Name: "mybilibili-0.0.3-setup-arm64.exe", DownloadURL: "https://example/win-arm64.exe"},
		{Name: "mybilibili-0.0.3-linux-amd64.deb", DownloadURL: "https://example/linux-amd64.deb"},
		{Name: "mybilibili-0.0.3-linux-arm64.tar.gz", DownloadURL: "https://example/linux-arm64.tar.gz"},
		{Name: "mybilibili-0.0.3-android-arm64.apk", DownloadURL: "https://example/android-arm64.apk"},
	}

	tests := []struct {
		goos, goarch string
		wantURL      string
	}{
		{"darwin", "arm64", "https://example/mac-arm64.dmg"},
		{"darwin", "amd64", "https://example/mac-amd64.dmg"},
		{"windows", "amd64", "https://example/win-amd64.exe"},
		{"windows", "arm64", "https://example/win-arm64.exe"},
		{"linux", "amd64", "https://example/linux-amd64.deb"},
		{"linux", "arm64", "https://example/linux-arm64.tar.gz"},
		{"android", "arm64", "https://example/android-arm64.apk"},
	}
	for _, tc := range tests {
		got := SelectAsset(assets, tc.goos, tc.goarch)
		if got == nil || got.DownloadURL != tc.wantURL {
			t.Errorf("SelectAsset(%s/%s) = %+v, want %s", tc.goos, tc.goarch, got, tc.wantURL)
		}
	}
}

func TestCheckGitHubRelease(t *testing.T) {
	pub := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/Xichun123/MyBilibili/releases/latest" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName:     "v0.0.3",
			Body:        "- 新增应用内检查更新\n- 状态栏迷你播控卡片",
			HTMLURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.3",
			PublishedAt: pub,
			Assets: []Asset{
				{Name: "mybilibili-0.0.3-android-arm64.apk", DownloadURL: "https://dl.example/app.apk", Size: 24 << 20},
				{Name: "mybilibili-0.0.3-arm64.dmg", DownloadURL: "https://dl.example/app.dmg", Size: 15 << 20},
			},
		})
	}))
	defer srv.Close()

	svc := &Service{
		Repo:           DefaultGitHubRepo,
		APIBase:        srv.URL,
		Client:         srv.Client(),
		NativeEnabled:  func() bool { return false },
		CurrentVersion: func() string { return "0.0.2" },
		GOOS:           "android",
		GOARCH:         "arm64",
	}

	info, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion != "0.0.3" || info.CurrentVersion != "0.0.2" {
		t.Fatalf("unexpected version result: %+v", info)
	}
	if info.CanSelfInstall {
		t.Fatalf("expected CanSelfInstall=false for Android GitHub track")
	}
	if info.DownloadURL != "https://dl.example/app.apk" || info.AssetName != "mybilibili-0.0.3-android-arm64.apk" {
		t.Fatalf("unexpected matched asset: %+v", info)
	}
	if info.ReleaseNotes == "" {
		t.Fatalf("expected release notes populated")
	}

	// 当前已是最新版本时 HasUpdate 应为 false
	svc.CurrentVersion = func() string { return "0.0.3" }
	info2, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check up-to-date failed: %v", err)
	}
	if info2.HasUpdate {
		t.Fatalf("expected HasUpdate=false when already on 0.0.3, got %+v", info2)
	}
}

func TestCheckNativeTrackWithNotesEnrichmentAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v0.0.4",
			Body:    "GitHub Release Notes for 0.0.4",
			HTMLURL: "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.4",
			Assets: []Asset{
				{Name: "mybilibili-0.0.4-arm64.dmg", DownloadURL: "https://dl.example/004.dmg"},
			},
		})
	}))
	defer srv.Close()

	t.Run("NativeUpdateEnrichesNotes", func(t *testing.T) {
		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        srv.URL,
			Client:         srv.Client(),
			NativeEnabled:  func() bool { return true },
			CurrentVersion: func() string { return "0.0.2" },
			NativeCheck: func(context.Context) (*mygo.Update, error) {
				return &mygo.Update{Version: "0.0.4"}, nil
			},
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check native failed: %v", err)
		}
		if !info.HasUpdate || !info.CanSelfInstall || info.LatestVersion != "0.0.4" {
			t.Fatalf("unexpected native info: %+v", info)
		}
		if info.ReleaseNotes != "GitHub Release Notes for 0.0.4" {
			t.Fatalf("expected enriched release notes, got %q", info.ReleaseNotes)
		}
	})

	t.Run("NativeManifest404FallsBackToGitHub", func(t *testing.T) {
		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        srv.URL,
			Client:         srv.Client(),
			NativeEnabled:  func() bool { return true },
			CurrentVersion: func() string { return "0.0.2" },
			GOOS:           "darwin",
			GOARCH:         "arm64",
			NativeCheck: func(context.Context) (*mygo.Update, error) {
				return nil, errors.New("mygo: checking for updates: GET update-darwin-arm64.json: 404 Not Found")
			},
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check fallback failed: %v", err)
		}
		if !info.HasUpdate || info.CanSelfInstall || info.DownloadURL != "https://dl.example/004.dmg" {
			t.Fatalf("unexpected fallback info: %+v", info)
		}
	})
}

func TestCheckGitHubNoReleaseYet(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()
	svc := &Service{
		APIBase:        srv.URL,
		Client:         srv.Client(),
		NativeEnabled:  func() bool { return false },
		CurrentVersion: func() string { return "0.0.2" },
	}
	info, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("expected nil error on 404 no release, got %v", err)
	}
	if info.HasUpdate || !info.NoReleaseYet {
		t.Fatalf("expected NoReleaseYet=true, got %+v", info)
	}
}

func TestCheckWebFirstUpToDateSkipsAPI(t *testing.T) {
	var apiHits atomic.Int32
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiHits.Add(1)
		w.WriteHeader(http.StatusForbidden)
	}))
	defer apiSrv.Close()

	webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Xichun123/MyBilibili/releases/latest":
			http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.3", http.StatusFound)
		case "/Xichun123/MyBilibili/releases/tag/v0.1.3":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_, _ = w.Write([]byte(`{"id":473302775,"tag_name":"v0.1.3"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer webSrv.Close()

	svc := &Service{
		Repo:           DefaultGitHubRepo,
		APIBase:        apiSrv.URL,
		WebBase:        webSrv.URL,
		Client:         webSrv.Client(),
		NativeEnabled:  func() bool { return false },
		CurrentVersion: func() string { return "0.1.3" },
		GOOS:           "android",
		GOARCH:         "arm64",
	}

	info, err := svc.Check(context.Background())
	if err != nil {
		t.Fatalf("Check up-to-date failed: %v", err)
	}
	if info.HasUpdate || info.LatestVersion != "0.1.3" {
		t.Fatalf("unexpected up-to-date info: %+v", info)
	}
	if apiHits.Load() != 0 {
		t.Fatalf("expected 0 api.github.com calls when already up-to-date, got %d", apiHits.Load())
	}
}

func TestCheckWebFallbackWhenAPIRateLimited(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("API_%d", status), func(t *testing.T) {
			apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
			}))
			defer apiSrv.Close()

			webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/Xichun123/MyBilibili/releases/latest":
					http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.3", http.StatusFound)
				case "/Xichun123/MyBilibili/releases/tag/v0.1.3":
					w.Header().Set("Content-Type", "application/json; charset=utf-8")
					_, _ = w.Write([]byte(`{"id":473302775,"tag_name":"v0.1.3"}`))
				case "/Xichun123/MyBilibili/releases/expanded_assets/v0.1.3":
					w.Header().Set("Content-Type", "text/html; charset=utf-8")
					_, _ = w.Write([]byte(`<ul>
						<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.2-to-0.1.3-darwin-arm64.delta">delta</a></li>
						<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.3/update-darwin-arm64.json">manifest</a></li>
						<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.3-arm64.dmg">dmg</a></li>
						<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.3-android-arm64.apk">apk</a>
							<relative-time datetime="2026-12-08T06:07:25Z">2026-12-08T06:07:25Z</relative-time>
						</li>
					</ul>`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer webSrv.Close()

			svc := &Service{
				Repo:           DefaultGitHubRepo,
				APIBase:        apiSrv.URL,
				WebBase:        webSrv.URL,
				Client:         webSrv.Client(),
				NativeEnabled:  func() bool { return false },
				CurrentVersion: func() string { return "0.1.2" },
				GOOS:           "android",
				GOARCH:         "arm64",
			}

			info, err := svc.Check(context.Background())
			if err != nil {
				t.Fatalf("Check failed under API %d: %v", status, err)
			}
			if !info.HasUpdate || info.LatestVersion != "0.1.3" {
				t.Fatalf("unexpected version info: %+v", info)
			}
			wantDL := webSrv.URL + "/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.3-android-arm64.apk"
			if info.AssetName != "mybilibili-0.1.3-android-arm64.apk" || info.DownloadURL != wantDL {
				t.Fatalf("unexpected matched asset: name=%q url=%q want=%q", info.AssetName, info.DownloadURL, wantDL)
			}
			if info.PublishedAt.UTC().Format(time.RFC3339) != "2026-12-08T06:07:25Z" {
				t.Fatalf("unexpected PublishedAt: %v", info.PublishedAt)
			}
		})
	}
}

func TestCheckWebRedirectHTMLOnlyAndNoReleaseYet(t *testing.T) {
	t.Run("HTMLOnlyRedirectExtractsTag", func(t *testing.T) {
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/Xichun123/MyBilibili/releases/latest":
				http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.2.0", http.StatusFound)
			case "/Xichun123/MyBilibili/releases/tag/v0.2.0":
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(`<html><body>Release v0.2.0</body></html>`))
			case "/Xichun123/MyBilibili/releases/expanded_assets/v0.2.0":
				_, _ = w.Write([]byte(`<a href="/Xichun123/MyBilibili/releases/download/v0.2.0/mybilibili-0.2.0-android-arm64.apk">apk</a>`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer webSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        apiSrv.URL,
			WebBase:        webSrv.URL,
			Client:         webSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.3" },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if !info.HasUpdate || info.LatestVersion != "0.2.0" || info.AssetName != "mybilibili-0.2.0-android-arm64.apk" {
			t.Fatalf("unexpected info: %+v", info)
		}
	})

	t.Run("WebNoReleaseRedirect", func(t *testing.T) {
		var apiHits atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiHits.Add(1)
			w.WriteHeader(http.StatusForbidden)
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/Xichun123/MyBilibili/releases/latest":
				http.Redirect(w, r, "/Xichun123/MyBilibili/releases", http.StatusFound)
			case "/Xichun123/MyBilibili/releases":
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"payload":{"releasesIndexRoute":{}}}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer webSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        apiSrv.URL,
			WebBase:        webSrv.URL,
			Client:         webSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.3" },
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("expected nil error on no release yet, got %v", err)
		}
		if info.HasUpdate || !info.NoReleaseYet {
			t.Fatalf("expected NoReleaseYet=true, got %+v", info)
		}
		if apiHits.Load() != 0 {
			t.Fatalf("expected 0 API hits when web already indicates no releases, got %d", apiHits.Load())
		}
	})
}

func TestCheckWebEnrichesFromAPIAndReverseFallback(t *testing.T) {
	t.Run("EnrichesNotesAndSizeFromAPI", func(t *testing.T) {
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.3",
				Body:    "- 完整更新说明",
				HTMLURL: "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.3",
				Assets: []Asset{
					{Name: "mybilibili-0.1.3-android-arm64.apk", DownloadURL: "https://dl.example/app.apk", Size: 21 << 20},
				},
			})
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/Xichun123/MyBilibili/releases/latest":
				http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.3", http.StatusFound)
			case "/Xichun123/MyBilibili/releases/tag/v0.1.3":
				_, _ = w.Write([]byte(`{"tag_name":"v0.1.3"}`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer webSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        apiSrv.URL,
			WebBase:        webSrv.URL,
			Client:         webSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.2" },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check failed: %v", err)
		}
		if info.ReleaseNotes != "- 完整更新说明" || info.AssetSize != 21<<20 || info.DownloadURL != "https://dl.example/app.apk" {
			t.Fatalf("expected API enrichment, got %+v", info)
		}
	})

	t.Run("Web500FallsBackToAPI", func(t *testing.T) {
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.3",
				HTMLURL: "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.3",
				Assets: []Asset{
					{Name: "mybilibili-0.1.3-android-arm64.apk", DownloadURL: "https://dl.example/from-api.apk"},
				},
			})
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer webSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			APIBase:        apiSrv.URL,
			WebBase:        webSrv.URL,
			Client:         webSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.2" },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check fallback failed: %v", err)
		}
		if !info.HasUpdate || info.DownloadURL != "https://dl.example/from-api.apk" {
			t.Fatalf("unexpected fallback info: %+v", info)
		}
	})
}

func TestLiveCheckWebFallbackWhenAPIRateLimited(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live GitHub Web fallback verification")
	}
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer apiSrv.Close()

	svc := NewService("0.0.1")
	svc.MirrorBase = ""
	svc.APIBase = apiSrv.URL
	svc.WebBase = defaultWebBase
	svc.NativeEnabled = func() bool { return false }
	svc.CurrentVersion = func() string { return "0.0.1" }
	svc.GOOS = "android"
	svc.GOARCH = "arm64"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := svc.Check(ctx)
	if err != nil {
		t.Fatalf("live web fallback check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion == "" {
		t.Fatalf("expected live update detected, got %+v", info)
	}
	if !strings.HasSuffix(info.AssetName, ".apk") || !strings.Contains(info.DownloadURL, "/releases/download/") {
		t.Fatalf("expected live APK asset matched, got name=%q url=%q", info.AssetName, info.DownloadURL)
	}
	t.Logf("Live Web fallback OK: latest=%s asset=%s url=%s published=%s", info.LatestVersion, info.AssetName, info.DownloadURL, info.PublishedAt.Format(time.RFC3339))
}

func TestLiveCheckMirrorDirect(t *testing.T) {
	if os.Getenv("MYBILI_LIVE") != "1" {
		t.Skip("set MYBILI_LIVE=1 to run live R2 mirror verification")
	}
	brokenGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer brokenGH.Close()

	svc := NewService("0.0.1")
	svc.MirrorBase = DefaultMirrorBase
	svc.APIBase = brokenGH.URL
	svc.WebBase = brokenGH.URL
	svc.NativeEnabled = func() bool { return false }
	svc.CurrentVersion = func() string { return "0.0.1" }
	svc.GOOS = "android"
	svc.GOARCH = "arm64"

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := svc.Check(ctx)
	if err != nil {
		t.Fatalf("live R2 mirror check failed: %v", err)
	}
	if !info.HasUpdate || info.LatestVersion == "" {
		t.Fatalf("expected live mirror update detected, got %+v", info)
	}
	if !strings.HasPrefix(info.DownloadURL, DefaultMirrorBase+"/") || !strings.HasSuffix(info.AssetName, ".apk") {
		t.Fatalf("expected direct mirror APK URL, got name=%q url=%q", info.AssetName, info.DownloadURL)
	}

	// 同时验证桌面端原生清单从 R2 直连读取成功
	src := newMirrorUpdateSource(DefaultMirrorBase, brokenGH.URL, DefaultGitHubRepo, "darwin", "arm64", "MyBilibili/live-test", nil)
	rc, err := src.Manifest(ctx, false)
	if err != nil {
		t.Fatalf("live desktop mirror manifest failed: %v", err)
	}
	defer rc.Close()
	body, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	if !strings.Contains(string(body), DefaultMirrorBase+"/") {
		t.Fatalf("expected rewritten mirror URL inside desktop manifest, got %s", string(body))
	}
	t.Logf("Live R2 mirror OK: latest=%s apk=%s size=%d", info.LatestVersion, info.DownloadURL, info.AssetSize)
}

func TestCheckMirrorFirstAndGitHubFallback(t *testing.T) {
	t.Run("MirrorSuccessSkipsGitHub", func(t *testing.T) {
		var ghHits atomic.Int32
		ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ghHits.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer ghSrv.Close()

		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/latest.json" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName:     "v0.1.5",
				Body:        "- 国内直连加速源测试",
				HTMLURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.5",
				PublishedAt: time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC),
				Assets: []Asset{
					{
						Name:        "mybilibili-0.1.5-android-arm64.apk",
						DownloadURL: "https://dl.feralnext.com/mybilibili/v0.1.5/mybilibili-0.1.5-android-arm64.apk",
						Size:        22 << 20,
					},
				},
			})
		}))
		defer mirrorSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			MirrorBase:     mirrorSrv.URL,
			APIBase:        ghSrv.URL,
			WebBase:        ghSrv.URL,
			Client:         mirrorSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.4" },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check via mirror failed: %v", err)
		}
		if !info.HasUpdate || info.LatestVersion != "0.1.5" {
			t.Fatalf("unexpected mirror info: %+v", info)
		}
		wantDL := "https://dl.feralnext.com/mybilibili/v0.1.5/mybilibili-0.1.5-android-arm64.apk"
		if info.DownloadURL != wantDL || info.AssetSize != 22<<20 || info.ReleaseNotes != "- 国内直连加速源测试" {
			t.Fatalf("unexpected mirror asset/notes: %+v", info)
		}
		if ghHits.Load() != 0 {
			t.Fatalf("expected 0 GitHub requests when mirror succeeds, got %d", ghHits.Load())
		}
	})

	t.Run("Mirror500FallsBackToGitHubWeb", func(t *testing.T) {
		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer mirrorSrv.Close()

		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/Xichun123/MyBilibili/releases/latest":
				http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.5", http.StatusFound)
			case "/Xichun123/MyBilibili/releases/tag/v0.1.5":
				_, _ = w.Write([]byte(`{"tag_name":"v0.1.5"}`))
			case "/Xichun123/MyBilibili/releases/expanded_assets/v0.1.5":
				_, _ = w.Write([]byte(`<a href="/Xichun123/MyBilibili/releases/download/v0.1.5/mybilibili-0.1.5-android-arm64.apk">apk</a>`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer webSrv.Close()

		svc := &Service{
			Repo:           DefaultGitHubRepo,
			MirrorBase:     mirrorSrv.URL,
			APIBase:        apiSrv.URL,
			WebBase:        webSrv.URL,
			Client:         webSrv.Client(),
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return "0.1.4" },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("fallback check failed: %v", err)
		}
		wantDL := webSrv.URL + "/Xichun123/MyBilibili/releases/download/v0.1.5/mybilibili-0.1.5-android-arm64.apk"
		if !info.HasUpdate || info.DownloadURL != wantDL {
			t.Fatalf("unexpected fallback info: %+v", info)
		}
	})
}

func TestMirrorUpdateSourceManifestAndOpenFallback(t *testing.T) {
	var mirrorManifestFail atomic.Bool
	var mirrorOpenFail atomic.Bool

	mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/update-darwin-arm64.json":
			if mirrorManifestFail.Load() {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			_, _ = w.Write([]byte(`{"source":"mirror"}`))
		case "/v0.1.5/app.delta":
			if mirrorOpenFail.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write([]byte("mirror-delta-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mirrorSrv.Close()

	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/Xichun123/MyBilibili/releases/latest/download/update-darwin-arm64.json":
			_, _ = w.Write([]byte(`{"source":"github"}`))
		case "/Xichun123/MyBilibili/releases/download/v0.1.5/app.delta":
			_, _ = w.Write([]byte("github-delta-bytes"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ghSrv.Close()

	src := newMirrorUpdateSource(mirrorSrv.URL, ghSrv.URL, DefaultGitHubRepo, "darwin", "arm64", "MyBilibili/test", mirrorSrv.Client())

	readAll := func(rc io.ReadCloser, err error) string {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		defer rc.Close()
		b, err := io.ReadAll(rc)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		return string(b)
	}

	// 1. 镜像正常时优先走镜像清单与镜像下载
	if got := readAll(src.Manifest(context.Background(), false)); got != `{"source":"mirror"}` {
		t.Fatalf("Manifest primary = %q", got)
	}
	if got := readAll(src.Open(context.Background(), ghSrv.URL+"/Xichun123/MyBilibili/releases/download/v0.1.5/app.delta")); got != "mirror-delta-bytes" {
		t.Fatalf("Open primary (from github url) = %q", got)
	}

	// 2. 镜像失败时自动回退 GitHub 清单与 GitHub 下载
	mirrorManifestFail.Store(true)
	mirrorOpenFail.Store(true)
	if got := readAll(src.Manifest(context.Background(), false)); got != `{"source":"github"}` {
		t.Fatalf("Manifest fallback = %q", got)
	}
	if got := readAll(src.Open(context.Background(), mirrorSrv.URL+"/v0.1.5/app.delta")); got != "github-delta-bytes" {
		t.Fatalf("Open fallback (from mirror url) = %q", got)
	}
}
