package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"mybilibili/internal/apkdelta"
)

func TestRunGeneratesSignedManifestAndVerifiedDelta(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	privB64 := base64.StdEncoding.EncodeToString(priv)

	dir := t.TempDir()
	prevDir := filepath.Join(dir, "prev")
	outDir := filepath.Join(dir, "out")
	if err := os.MkdirAll(prevDir, 0o755); err != nil {
		t.Fatal(err)
	}

	basePayload := make([]byte, 128<<10)
	for i := range basePayload {
		basePayload[i] = byte((i*13 + i/7) & 0xff)
	}
	newPayload := append([]byte(nil), basePayload...)
	copy(newPayload[32<<10:], []byte("NEW_RELEASE_ANDROID_PAYLOAD_V0115"))
	newPayload = append(newPayload, []byte("END_MARKER")...)

	oldAPK := filepath.Join(prevDir, "mybilibili-0.1.14-android-arm64.apk")
	newAPK := filepath.Join(outDir, "mybilibili-0.1.15-android-arm64.apk")
	changelogPath := filepath.Join(dir, "CHANGELOG.md")
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oldAPK, basePayload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newAPK, newPayload, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(changelogPath, []byte("# Changelog\n\n## 0.1.15\n- 安卓支持应用内增量更新\n\n## 0.1.14\n- 旧版本\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	err = run(context.Background(), config{
		apkPath:    newAPK,
		version:    "0.1.15",
		target:     "android-arm64",
		appID:      "com.mybilibili",
		slug:       "mybilibili",
		repo:       "Xichun123/MyBilibili",
		publicKey:  pubB64,
		privateKey: privB64,
		changelog:  changelogPath,
		outDir:     outDir,
		prevDir:    prevDir,
		maxDeltas:  3,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	manifestBytes, err := os.ReadFile(filepath.Join(outDir, "update-android-arm64.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var m apkdelta.Manifest
	if err := json.Unmarshal(manifestBytes, &m); err != nil {
		t.Fatalf("unmarshal manifest: %v", err)
	}
	if m.Version != "0.1.15" || m.Notes != "- 安卓支持应用内增量更新" {
		t.Fatalf("unexpected manifest version/notes: %+v", m)
	}
	if err := apkdelta.VerifyFile(pub, apkdelta.FileStatement{
		App:     "com.mybilibili",
		Kind:    apkdelta.KindAPK,
		Target:  "android-arm64",
		Version: m.Version,
		SHA256:  m.SHA256,
	}, m.Signature2); err != nil {
		t.Fatalf("verify full apk signature: %v", err)
	}
	if len(m.Deltas) != 1 || m.Deltas[0].From != "0.1.14" {
		t.Fatalf("expected 1 delta from 0.1.14, got %+v", m.Deltas)
	}
	d := m.Deltas[0]
	if err := apkdelta.VerifyFile(pub, apkdelta.FileStatement{
		App:     "com.mybilibili",
		Kind:    apkdelta.KindAPKDelta,
		Target:  "android-arm64",
		Version: m.Version,
		From:    d.From,
		SHA256:  d.SHA256,
	}, d.Signature2); err != nil {
		t.Fatalf("verify delta signature: %v", err)
	}

	deltaFile := filepath.Join(outDir, "mybilibili-0.1.14-to-0.1.15-android-arm64.delta")
	rebuilt := filepath.Join(dir, "rebuilt.apk")
	if _, err := apkdelta.PatchFile(oldAPK, deltaFile, rebuilt); err != nil {
		t.Fatalf("PatchFile: %v", err)
	}
	got, err := os.ReadFile(rebuilt)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, newPayload) {
		t.Fatalf("rebuilt APK bytes mismatch")
	}
}
