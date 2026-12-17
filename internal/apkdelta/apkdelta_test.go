package apkdelta

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDiffPatchRoundTripAndCorruptionDetection(t *testing.T) {
	// 构造含大量共享未压缩段落 + 局部位移修改的拟真二进制负载
	oldData := make([]byte, 256<<10)
	for i := range oldData {
		oldData[i] = byte((i*31 + i/17) & 0xff)
	}
	newData := make([]byte, 0, len(oldData)+4096)
	newData = append(newData, oldData[:40<<10]...)
	newData = append(newData, bytes.Repeat([]byte("PATCH_INSERT_BLOCK"), 64)...)
	// 模拟指令偏移 +3 的局部改写
	mid := append([]byte(nil), oldData[40<<10:180<<10]...)
	for i := 0; i < len(mid); i += 4096 {
		mid[i] += 3
	}
	newData = append(newData, mid...)
	newData = append(newData, oldData[180<<10:]...)
	newData = append(newData, []byte("APK_SIG_TAIL_V2")...)

	patch, err := Diff(oldData, newData)
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if len(patch) >= len(newData)/4 {
		t.Fatalf("expected compact delta patch, got %d bytes vs %d bytes new", len(patch), len(newData))
	}

	var out bytes.Buffer
	hdr, err := Patch(&out, bytes.NewReader(oldData), int64(len(oldData)), bytes.NewReader(patch), int64(len(patch)))
	if err != nil {
		t.Fatalf("Patch: %v", err)
	}
	if !bytes.Equal(out.Bytes(), newData) {
		t.Fatalf("patched bytes differ from expected newData")
	}
	wantNewSum := sha256.Sum256(newData)
	if hdr.NewSHA256 != wantNewSum || hdr.NewSize != int64(len(newData)) {
		t.Fatalf("unexpected header metadata: %+v", hdr)
	}

	// 1. 损坏补丁正文或校验头必须报错
	badPatch := append([]byte(nil), patch...)
	badPatch[len(badPatch)/2] ^= 0xff
	var badOut bytes.Buffer
	if _, err := Patch(&badOut, bytes.NewReader(oldData), int64(len(oldData)), bytes.NewReader(badPatch), int64(len(badPatch))); err == nil {
		t.Fatalf("expected error on corrupted patch body")
	}
	badMagic := append([]byte(nil), patch...)
	badMagic[0] ^= 0xff
	if _, err := Patch(&badOut, bytes.NewReader(oldData), int64(len(oldData)), bytes.NewReader(badMagic), int64(len(badMagic))); !errors.Is(err, ErrDamagedPatch) {
		t.Fatalf("expected ErrDamagedPatch on corrupted magic, got %v", err)
	}
	// 篡改头部 NewSHA256 必须触发 ErrOutputMismatch
	badNewHash := append([]byte(nil), patch...)
	idx := bytes.Index(badNewHash, wantNewSum[:])
	if idx < 0 {
		t.Fatalf("new sha256 not found in patch header")
	}
	badNewHash[idx] ^= 0xff
	if _, err := Patch(&badOut, bytes.NewReader(oldData), int64(len(oldData)), bytes.NewReader(badNewHash), int64(len(badNewHash))); !errors.Is(err, ErrOutputMismatch) {
		t.Fatalf("expected ErrOutputMismatch on corrupted header new sha256, got %v", err)
	}

	// 2. 本机旧 APK 被改动（长度相同但字节不同）必须触发输出 SHA-256 校验失败
	wrongOld := append([]byte(nil), oldData...)
	wrongOld[100] ^= 0x55
	var wrongOut bytes.Buffer
	if _, err := Patch(&wrongOut, bytes.NewReader(wrongOld), int64(len(wrongOld)), bytes.NewReader(patch), int64(len(patch))); !errors.Is(err, ErrOutputMismatch) {
		t.Fatalf("expected ErrOutputMismatch for wrong old content, got %v", err)
	}

	// 3. 旧 APK 长度不一致必须立即报 ErrBaseAPKMismatch
	if _, err := Patch(&wrongOut, bytes.NewReader(oldData[:1024]), 1024, bytes.NewReader(patch), int64(len(patch))); !errors.Is(err, ErrBaseAPKMismatch) {
		t.Fatalf("expected ErrBaseAPKMismatch for wrong old size, got %v", err)
	}

	// 4. PatchFile 原子落盘验证
	dir := t.TempDir()
	oldPath := filepath.Join(dir, "old.apk")
	patchPath := filepath.Join(dir, "a.delta")
	outPath := filepath.Join(dir, "sub", "new.apk")
	if err := os.WriteFile(oldPath, oldData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(patchPath, patch, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := PatchFile(oldPath, patchPath, outPath); err != nil {
		t.Fatalf("PatchFile: %v", err)
	}
	gotSum, gotSize, err := SHA256File(outPath)
	if err != nil {
		t.Fatalf("SHA256File: %v", err)
	}
	if gotSize != int64(len(newData)) || gotSum != hex.EncodeToString(wantNewSum[:]) {
		t.Fatalf("PatchFile output mismatch: size=%d sum=%s", gotSize, gotSum)
	}
}

func TestSignAndVerifyFileStatement(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pubB64 := base64.StdEncoding.EncodeToString(pub)
	privB64 := base64.StdEncoding.EncodeToString(priv)

	parsedPub, err := ParsePublicKey(pubB64)
	if err != nil {
		t.Fatalf("ParsePublicKey: %v", err)
	}
	parsedPriv, err := ParsePrivateKey(privB64)
	if err != nil {
		t.Fatalf("ParsePrivateKey: %v", err)
	}

	stmt := FileStatement{
		App:     "com.mybilibili",
		Kind:    KindAPKDelta,
		Target:  "android-arm64",
		Version: "0.1.15",
		From:    "0.1.14",
		SHA256:  "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	sig := SignFile(parsedPriv, stmt)
	if err := VerifyFile(parsedPub, stmt, sig); err != nil {
		t.Fatalf("VerifyFile valid: %v", err)
	}

	// 篡改任一绑定字段（版本/来源/类型/摘要）都必须验签失败
	tampered := stmt
	tampered.Version = "0.1.16"
	if err := VerifyFile(parsedPub, tampered, sig); err == nil {
		t.Fatalf("expected verification failure when version tampered")
	}
	tampered = stmt
	tampered.Kind = KindAPK
	if err := VerifyFile(parsedPub, tampered, sig); err == nil {
		t.Fatalf("expected verification failure when kind tampered")
	}
}
