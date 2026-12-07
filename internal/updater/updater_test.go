package updater

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
		{Name: "mybilibili-0.0.3-ios-arm64-unsigned.ipa", DownloadURL: "https://example/ios-arm64-unsigned.ipa"},
		{Name: "mybilibili-0.0.3-ios-arm64.ipa", DownloadURL: "https://example/ios-arm64.ipa"},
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
		{"ios", "arm64", "https://example/ios-arm64.ipa"},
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
