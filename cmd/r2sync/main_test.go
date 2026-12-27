package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestRewriteManifestURLs(t *testing.T) {
	const (
		repo   = "Xichun123/MyBilibili"
		mirror = "https://dl.feralnext.com/mybilibili"
	)

	// 覆盖主包 url、Linux appImage、增量 deltas、保留 previous 不改写以及 sha256/signature2 完整性字段。
	raw := []byte(`{
  "version": "0.1.19",
  "date": "2026-12-26T16:00:00Z",
  "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.19/mybilibili-0.1.19-linux-amd64.tar.gz",
  "size": 12000000,
  "sha256": "aaa111",
  "signature": "sig-full",
  "signature2": "sig2-full",
  "appImage": {
    "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.19/mybilibili-0.1.19-linux-x86_64.AppImage",
    "size": 12500000,
    "signature": "sig-appimage",
    "signature2": "sig2-appimage"
  },
  "deltas": [
    {
      "from": "0.1.18",
      "from_sha256": "bbb222",
      "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.19/mybilibili-0.1.18-to-0.1.19-linux-amd64.delta",
      "size": 800000,
      "sha256": "ccc333",
      "signature": "sig-delta",
      "signature2": "sig2-delta"
    }
  ],
  "previous": [
    {
      "version": "0.1.18",
      "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.18/mybilibili-0.1.18-linux-amd64.tar.gz"
    }
  ]
}`)

	out, err := rewriteManifestURLs(raw, repo, mirror)
	if err != nil {
		t.Fatalf("rewriteManifestURLs: %v", err)
	}
	var doc struct {
		URL        string `json:"url"`
		SHA256     string `json:"sha256"`
		Signature  string `json:"signature"`
		Signature2 string `json:"signature2"`
		AppImage   struct {
			URL        string `json:"url"`
			Size       int64  `json:"size"`
			Signature  string `json:"signature"`
			Signature2 string `json:"signature2"`
		} `json:"appImage"`
		Deltas []struct {
			FromSHA256 string `json:"from_sha256"`
			URL        string `json:"url"`
			SHA256     string `json:"sha256"`
			Signature  string `json:"signature"`
			Signature2 string `json:"signature2"`
		} `json:"deltas"`
		Previous []struct {
			URL string `json:"url"`
		} `json:"previous"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal rewritten: %v", err)
	}
	if doc.URL != mirror+"/v0.1.19/mybilibili-0.1.19-linux-amd64.tar.gz" || doc.SHA256 != "aaa111" || doc.Signature != "sig-full" || doc.Signature2 != "sig2-full" {
		t.Fatalf("unexpected rewritten top-level fields: %+v", doc)
	}
	if doc.AppImage.URL != mirror+"/v0.1.19/mybilibili-0.1.19-linux-x86_64.AppImage" || doc.AppImage.Size != 12500000 || doc.AppImage.Signature2 != "sig2-appimage" {
		t.Fatalf("unexpected rewritten appImage: %+v", doc.AppImage)
	}
	if len(doc.Deltas) != 1 || doc.Deltas[0].URL != mirror+"/v0.1.19/mybilibili-0.1.18-to-0.1.19-linux-amd64.delta" ||
		doc.Deltas[0].FromSHA256 != "bbb222" || doc.Deltas[0].SHA256 != "ccc333" || doc.Deltas[0].Signature2 != "sig2-delta" {
		t.Fatalf("unexpected rewritten deltas: %+v", doc.Deltas)
	}
	if len(doc.Previous) != 1 || doc.Previous[0].URL != "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.18/mybilibili-0.1.18-linux-amd64.tar.gz" {
		t.Fatalf("expected previous url untouched, got %+v", doc.Previous)
	}
}

func TestSelectTagsToPrune(t *testing.T) {
	tags := []string{"v0.1.0", "v0.1.4", "v0.1.2", "v0.1.5", "v0.1.1", "v0.1.3", "v0.0.9"}
	kept, prune := selectTagsToPrune(tags, "v0.1.5", 5)
	if !reflect.DeepEqual(kept, []string{"v0.1.5", "v0.1.4", "v0.1.3", "v0.1.2", "v0.1.1"}) {
		t.Fatalf("kept = %v", kept)
	}
	if !reflect.DeepEqual(prune, []string{"v0.1.0", "v0.0.9"}) {
		t.Fatalf("prune = %v", prune)
	}
}

func TestBuildLatestJSON(t *testing.T) {
	rel := &ghRelease{
		TagName:     "v0.1.4",
		Name:        "v0.1.4",
		Body:        "notes",
		HTMLURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.4",
		PublishedAt: time.Date(2026, 12, 8, 6, 22, 56, 0, time.UTC),
		Assets:      []ghAsset{{Name: "mybilibili-0.1.4-android-arm64.apk", Size: 22123456}},
	}
	b, err := buildLatestJSON(rel, "https://dl.feralnext.com/mybilibili")
	if err != nil {
		t.Fatalf("buildLatestJSON: %v", err)
	}
	var got ghRelease
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatalf("unmarshal latest.json: %v", err)
	}
	wantURL := "https://dl.feralnext.com/mybilibili/v0.1.4/mybilibili-0.1.4-android-arm64.apk"
	if got.TagName != "v0.1.4" || len(got.Assets) != 1 || got.Assets[0].DownloadURL != wantURL {
		t.Fatalf("unexpected latest.json: %+v", got)
	}
}
