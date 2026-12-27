package updater

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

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
	for _, tc := range []struct {
		goos, goarch, wantURL string
	}{
		{"darwin", "arm64", "https://example/mac-arm64.dmg"},
		{"darwin", "amd64", "https://example/mac-amd64.dmg"},
		{"windows", "amd64", "https://example/win-amd64.exe"},
		{"windows", "arm64", "https://example/win-arm64.exe"},
		{"linux", "amd64", "https://example/linux-amd64.deb"},
		{"linux", "arm64", "https://example/linux-arm64.tar.gz"},
		{"android", "arm64", "https://example/android-arm64.apk"},
	} {
		if got := SelectAsset(assets, tc.goos, tc.goarch); got == nil || got.DownloadURL != tc.wantURL {
			t.Errorf("SelectAsset(%s/%s) = %+v, want %s", tc.goos, tc.goarch, got, tc.wantURL)
		}
	}

	linuxAppImages := []Asset{
		{Name: "mybilibili-0.1.19-linux-x86_64.AppImage", DownloadURL: "https://example/linux-x86_64.AppImage"},
		{Name: "mybilibili-0.1.19-linux-arm64.AppImage", DownloadURL: "https://example/linux-arm64.AppImage"},
		{Name: "mybilibili-0.1.19-linux-amd64.tar.gz", DownloadURL: "https://example/linux-amd64.tar.gz"},
	}
	if got := SelectAsset(linuxAppImages, "linux", "amd64"); got == nil || got.DownloadURL != "https://example/linux-x86_64.AppImage" {
		t.Errorf("SelectAsset(linux/amd64 with AppImage) = %+v", got)
	}
	if got := SelectAsset(linuxAppImages, "linux", "arm64"); got == nil || got.DownloadURL != "https://example/linux-arm64.AppImage" {
		t.Errorf("SelectAsset(linux/arm64 with AppImage) = %+v", got)
	}
}

func TestCheckNativeTrackWithNotesEnrichmentAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(githubRelease{
			TagName: "v0.0.4",
			Body:    "GitHub Release Notes for 0.0.4",
			HTMLURL: "https://github.com/Xichun123/MyBilibili/releases/tag/v0.0.4",
			Assets:  []Asset{{Name: "mybilibili-0.0.4-arm64.dmg", DownloadURL: "https://dl.example/004.dmg"}},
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
			NativeCheck:    func(context.Context) (*mygo.Update, error) { return &mygo.Update{Version: "0.0.4"}, nil },
		}
		info, err := svc.Check(context.Background())
		if err != nil {
			t.Fatalf("Check native failed: %v", err)
		}
		if !info.HasUpdate || !info.CanSelfInstall || info.LatestVersion != "0.0.4" || info.ReleaseNotes != "GitHub Release Notes for 0.0.4" {
			t.Fatalf("unexpected native info: %+v", info)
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

func TestCheckReleaseFallbackChain(t *testing.T) {
	newAndroidSvc := func(mirrorURL, apiURL, webURL, curVer string, client *http.Client) *Service {
		return &Service{
			Repo:           DefaultGitHubRepo,
			MirrorBase:     mirrorURL,
			APIBase:        apiURL,
			WebBase:        webURL,
			Client:         client,
			NativeEnabled:  func() bool { return false },
			CurrentVersion: func() string { return curVer },
			GOOS:           "android",
			GOARCH:         "arm64",
		}
	}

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
				Body:        "- 国内直连加速源",
				HTMLURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.5",
				PublishedAt: time.Date(2026, 12, 8, 7, 0, 0, 0, time.UTC),
				Assets: []Asset{{
					Name:        "mybilibili-0.1.5-android-arm64.apk",
					DownloadURL: "https://dl.feralnext.com/mybilibili/v0.1.5/mybilibili-0.1.5-android-arm64.apk",
					Size:        22 << 20,
				}},
			})
		}))
		defer mirrorSrv.Close()

		info, err := newAndroidSvc(mirrorSrv.URL, ghSrv.URL, ghSrv.URL, "0.1.4", mirrorSrv.Client()).Check(context.Background())
		if err != nil {
			t.Fatalf("Check via mirror failed: %v", err)
		}
		wantDL := "https://dl.feralnext.com/mybilibili/v0.1.5/mybilibili-0.1.5-android-arm64.apk"
		if !info.HasUpdate || info.LatestVersion != "0.1.5" || info.DownloadURL != wantDL || info.ReleaseNotes != "- 国内直连加速源" {
			t.Fatalf("unexpected mirror info: %+v", info)
		}
		if ghHits.Load() != 0 {
			t.Fatalf("expected 0 GitHub requests when mirror succeeds, got %d", ghHits.Load())
		}
	})

	t.Run("MirrorFailAndAPIRateLimitedFallsBackToWebExpandedAssets", func(t *testing.T) {
		mirrorSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}))
		defer mirrorSrv.Close()

		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/Xichun123/MyBilibili/releases/latest":
				http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.5", http.StatusFound)
			case "/Xichun123/MyBilibili/releases/tag/v0.1.5":
				w.Header().Set("Content-Type", "text/html")
				_, _ = w.Write([]byte(`<html>Release v0.1.5</html>`))
			case "/Xichun123/MyBilibili/releases/expanded_assets/v0.1.5":
				_, _ = w.Write([]byte(`<ul>
					<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.5/update-darwin-arm64.json">manifest</a></li>
					<li><a href="/Xichun123/MyBilibili/releases/download/v0.1.5/mybilibili-0.1.5-android-arm64.apk">apk</a>
						<relative-time datetime="2026-12-08T06:07:25Z">2026-12-08</relative-time>
					</li>
				</ul>`))
			default:
				http.NotFound(w, r)
			}
		}))
		defer webSrv.Close()

		info, err := newAndroidSvc(mirrorSrv.URL, apiSrv.URL, webSrv.URL, "0.1.4", webSrv.Client()).Check(context.Background())
		if err != nil {
			t.Fatalf("fallback check failed: %v", err)
		}
		wantDL := webSrv.URL + "/Xichun123/MyBilibili/releases/download/v0.1.5/mybilibili-0.1.5-android-arm64.apk"
		if !info.HasUpdate || info.LatestVersion != "0.1.5" || info.DownloadURL != wantDL {
			t.Fatalf("unexpected fallback info: %+v", info)
		}
		if info.PublishedAt.UTC().Format(time.RFC3339) != "2026-12-08T06:07:25Z" {
			t.Fatalf("unexpected PublishedAt: %v", info.PublishedAt)
		}
	})

	t.Run("WebUpToDateAndNoReleaseSkipAPI", func(t *testing.T) {
		var apiHits atomic.Int32
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			apiHits.Add(1)
			w.WriteHeader(http.StatusForbidden)
		}))
		defer apiSrv.Close()

		noRelease := false
		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/Xichun123/MyBilibili/releases/latest" {
				if noRelease {
					http.Redirect(w, r, "/Xichun123/MyBilibili/releases", http.StatusFound)
				} else {
					http.Redirect(w, r, "/Xichun123/MyBilibili/releases/tag/v0.1.3", http.StatusFound)
				}
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if noRelease {
				_, _ = w.Write([]byte(`{"payload":{"releasesIndexRoute":{}}}`))
				return
			}
			_, _ = w.Write([]byte(`{"tag_name":"v0.1.3"}`))
		}))
		defer webSrv.Close()

		info, err := newAndroidSvc("", apiSrv.URL, webSrv.URL, "0.1.3", webSrv.Client()).Check(context.Background())
		if err != nil || info.HasUpdate || info.LatestVersion != "0.1.3" {
			t.Fatalf("unexpected up-to-date result: info=%+v err=%v", info, err)
		}

		noRelease = true
		info2, err := newAndroidSvc("", apiSrv.URL, webSrv.URL, "0.1.3", webSrv.Client()).Check(context.Background())
		if err != nil || info2.HasUpdate || !info2.NoReleaseYet {
			t.Fatalf("unexpected no-release result: info=%+v err=%v", info2, err)
		}
		if apiHits.Load() != 0 {
			t.Fatalf("expected 0 API hits, got %d", apiHits.Load())
		}
	})

	t.Run("WebErrorFallsBackToAPIAndHandles404", func(t *testing.T) {
		notFound := false
		apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if notFound {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(githubRelease{
				TagName: "v0.1.3",
				Body:    "- API 补全说明",
				HTMLURL: "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.3",
				Assets:  []Asset{{Name: "mybilibili-0.1.3-android-arm64.apk", DownloadURL: "https://dl.example/from-api.apk", Size: 21 << 20}},
			})
		}))
		defer apiSrv.Close()

		webSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer webSrv.Close()

		info, err := newAndroidSvc("", apiSrv.URL, webSrv.URL, "0.1.2", apiSrv.Client()).Check(context.Background())
		if err != nil || !info.HasUpdate || info.DownloadURL != "https://dl.example/from-api.apk" || info.ReleaseNotes != "- API 补全说明" {
			t.Fatalf("unexpected API fallback info=%+v err=%v", info, err)
		}

		notFound = true
		info2, err := newAndroidSvc("", apiSrv.URL, "", "0.1.2", apiSrv.Client()).Check(context.Background())
		if err != nil || info2.HasUpdate || !info2.NoReleaseYet {
			t.Fatalf("expected NoReleaseYet on API 404, got info=%+v err=%v", info2, err)
		}
	})
}

func TestMirrorUpdateSourceManifestAndOpenFallback(t *testing.T) {
	var mirrorManifestFail, mirrorOpenFail atomic.Bool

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

	if got := readAll(src.Manifest(context.Background(), false)); got != `{"source":"mirror"}` {
		t.Fatalf("Manifest primary = %q", got)
	}
	if got := readAll(src.Open(context.Background(), ghSrv.URL+"/Xichun123/MyBilibili/releases/download/v0.1.5/app.delta")); got != "mirror-delta-bytes" {
		t.Fatalf("Open primary = %q", got)
	}

	mirrorManifestFail.Store(true)
	mirrorOpenFail.Store(true)
	if got := readAll(src.Manifest(context.Background(), false)); got != `{"source":"github"}` {
		t.Fatalf("Manifest fallback = %q", got)
	}
	if got := readAll(src.Open(context.Background(), mirrorSrv.URL+"/v0.1.5/app.delta")); got != "github-delta-bytes" {
		t.Fatalf("Open fallback = %q", got)
	}
}
