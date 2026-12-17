package main

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestRewriteManifestURLs(t *testing.T) {
	raw := []byte(`{
  "version": "0.1.4",
  "date": "2026-12-08T06:20:56Z",
  "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.4/mybilibili-0.1.4-darwin-arm64.tar.gz",
  "size": 7740193,
  "signature": "sig-full",
  "deltas": [
    {
      "from": "0.1.3",
      "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.4/mybilibili-0.1.3-to-0.1.4-darwin-arm64.delta",
      "size": 584868,
      "signature": "sig-delta"
    }
  ],
  "previous": [
    {
      "version": "0.1.3",
      "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.3-darwin-arm64.tar.gz",
      "size": 7730527,
      "signature": "sig-prev"
    }
  ]
}`)

	out, err := rewriteManifestURLs(raw, "Xichun123/MyBilibili", "https://dl.feralnext.com/mybilibili")
	if err != nil {
		t.Fatalf("rewriteManifestURLs: %v", err)
	}
	var doc struct {
		URL       string `json:"url"`
		Signature string `json:"signature"`
		Deltas    []struct {
			URL       string `json:"url"`
			Signature string `json:"signature"`
		} `json:"deltas"`
		Previous []struct {
			URL string `json:"url"`
		} `json:"previous"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("unmarshal rewritten: %v", err)
	}
	wantFull := "https://dl.feralnext.com/mybilibili/v0.1.4/mybilibili-0.1.4-darwin-arm64.tar.gz"
	wantDelta := "https://dl.feralnext.com/mybilibili/v0.1.4/mybilibili-0.1.3-to-0.1.4-darwin-arm64.delta"
	if doc.URL != wantFull || doc.Signature != "sig-full" {
		t.Fatalf("unexpected rewritten url/sig: %+v", doc)
	}
	if len(doc.Deltas) != 1 || doc.Deltas[0].URL != wantDelta || doc.Deltas[0].Signature != "sig-delta" {
		t.Fatalf("unexpected rewritten deltas: %+v", doc.Deltas)
	}
	if len(doc.Previous) != 1 || doc.Previous[0].URL != "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.3/mybilibili-0.1.3-darwin-arm64.tar.gz" {
		t.Fatalf("expected previous url untouched, got %+v", doc.Previous)
	}
}

func TestSelectTagsToPrune(t *testing.T) {
	tags := []string{"v0.1.0", "v0.1.4", "v0.1.2", "v0.1.5", "v0.1.1", "v0.1.3", "v0.0.9"}
	kept, prune := selectTagsToPrune(tags, "v0.1.5", 5)
	wantKept := []string{"v0.1.5", "v0.1.4", "v0.1.3", "v0.1.2", "v0.1.1"}
	wantPrune := []string{"v0.1.0", "v0.0.9"}
	if !reflect.DeepEqual(kept, wantKept) {
		t.Fatalf("kept = %v, want %v", kept, wantKept)
	}
	if !reflect.DeepEqual(prune, wantPrune) {
		t.Fatalf("prune = %v, want %v", prune, wantPrune)
	}
}

func TestBuildLatestJSON(t *testing.T) {
	rel := &ghRelease{
		TagName:     "v0.1.4",
		Name:        "v0.1.4",
		Body:        "notes",
		HTMLURL:     "https://github.com/Xichun123/MyBilibili/releases/tag/v0.1.4",
		PublishedAt: time.Date(2026, 12, 8, 6, 22, 56, 0, time.UTC),
		Assets: []ghAsset{
			{Name: "mybilibili-0.1.4-android-arm64.apk", Size: 22123456},
		},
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

func TestRewriteAndroidManifestURLsPreservesIntegrityFields(t *testing.T) {
	raw := []byte(`{
  "version": "0.1.15",
  "notes": "- 安卓增量更新",
  "date": "2026-12-17T12:00:00Z",
  "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.15/mybilibili-0.1.15-android-arm64.apk",
  "size": 23496111,
  "sha256": "aaa111",
  "signature2": "sig-apk",
  "deltas": [
    {
      "from": "0.1.14",
      "from_sha256": "bbb222",
      "url": "https://github.com/Xichun123/MyBilibili/releases/download/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta",
      "size": 3602988,
      "sha256": "ccc333",
      "signature2": "sig-delta"
    }
  ]
}`)
	out, err := rewriteManifestURLs(raw, "Xichun123/MyBilibili", "https://dl.feralnext.com/mybilibili")
	if err != nil {
		t.Fatalf("rewriteManifestURLs: %v", err)
	}
	var doc struct {
		URL        string `json:"url"`
		SHA256     string `json:"sha256"`
		Signature2 string `json:"signature2"`
		Deltas     []struct {
			From       string `json:"from"`
			FromSHA256 string `json:"from_sha256"`
			URL        string `json:"url"`
			SHA256     string `json:"sha256"`
			Signature2 string `json:"signature2"`
		} `json:"deltas"`
	}
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	wantFull := "https://dl.feralnext.com/mybilibili/v0.1.15/mybilibili-0.1.15-android-arm64.apk"
	wantDelta := "https://dl.feralnext.com/mybilibili/v0.1.15/mybilibili-0.1.14-to-0.1.15-android-arm64.delta"
	if doc.URL != wantFull || doc.SHA256 != "aaa111" || doc.Signature2 != "sig-apk" {
		t.Fatalf("unexpected rewritten android manifest: %+v", doc)
	}
	if len(doc.Deltas) != 1 || doc.Deltas[0].URL != wantDelta || doc.Deltas[0].FromSHA256 != "bbb222" || doc.Deltas[0].SHA256 != "ccc333" || doc.Deltas[0].Signature2 != "sig-delta" {
		t.Fatalf("unexpected rewritten android delta: %+v", doc.Deltas)
	}
}
