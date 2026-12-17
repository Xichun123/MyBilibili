package apkdelta

import (
	"bufio"
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

const (
	// Magic 是 MyBilibili Android APK 二进制增量补丁的文件头魔数。
	Magic = "mybili-apkdelta-1\n"

	// MaxAPKSize 限制单次合成 APK 的上限（512 MiB），防止恶意补丁撑爆磁盘。
	MaxAPKSize int64 = 512 << 20

	maxMatch = 64 << 10
)

var (
	ErrDamagedPatch    = errors.New("增量补丁已损坏或格式无效")
	ErrBaseAPKMismatch = errors.New("本机安装包与增量补丁基准不匹配")
	ErrOutputMismatch  = errors.New("合成的新安装包校验失败")
)

// Header 描述一个 APK 增量补丁的元数据与各压缩流偏移。
type Header struct {
	OldSize   int64
	NewSize   int64
	OldSHA256 [sha256.Size]byte
	NewSHA256 [sha256.Size]byte
	Blocks    uint64
	CtrlLen   uint64
	DiffLen   uint64
}

// OldSHA256Hex 返回补丁所要求旧 APK 的小写十六进制 SHA-256。
func (h Header) OldSHA256Hex() string { return hex.EncodeToString(h.OldSHA256[:]) }

// NewSHA256Hex 返回补丁目标新 APK 的小写十六进制 SHA-256。
func (h Header) NewSHA256Hex() string { return hex.EncodeToString(h.NewSHA256[:]) }

// Diff 生成可将 oldBytes 逐字节还原为 newBytes 的二进制增量补丁。
func Diff(oldBytes, newBytes []byte) ([]byte, error) {
	if int64(len(oldBytes)) > MaxAPKSize || int64(len(newBytes)) > MaxAPKSize {
		return nil, errors.New("输入文件超出增量差分上限")
	}
	oldSum := sha256.Sum256(oldBytes)
	newSum := sha256.Sum256(newBytes)

	sa := suffixArray(oldBytes)
	type block struct {
		diff, extra int
		seek        int
	}
	var blocks []block
	var diff, extra []byte
	var scan, pos, length int
	var lastScan, lastPos, lastOffset int
	for scan < len(newBytes) {
		oldScore := 0
		scan += length
		for scsc := scan; scan < len(newBytes); scan++ {
			length, pos = search(sa, oldBytes, newBytes[scan:])
			for ; scsc < scan+length; scsc++ {
				if scsc+lastOffset < len(oldBytes) && oldBytes[scsc+lastOffset] == newBytes[scsc] {
					oldScore++
				}
			}
			if length == oldScore && length != 0 || length > oldScore+8 {
				break
			}
			if scan+lastOffset < len(oldBytes) && oldBytes[scan+lastOffset] == newBytes[scan] {
				oldScore--
			}
		}
		if length == oldScore && scan != len(newBytes) {
			continue
		}

		lenF := 0
		for i, s, best := 0, 0, 0; lastScan+i < scan && lastPos+i < len(oldBytes); {
			if oldBytes[lastPos+i] == newBytes[lastScan+i] {
				s++
			}
			i++
			if s*2-i > best*2-lenF {
				best, lenF = s, i
			}
		}
		lenB := 0
		if scan < len(newBytes) {
			for i, s, best := 1, 0, 0; scan >= lastScan+i && pos >= i; i++ {
				if oldBytes[pos-i] == newBytes[scan-i] {
					s++
				}
				if s*2-i > best*2-lenB {
					best, lenB = s, i
				}
			}
		}
		if overlap := lastScan + lenF - (scan - lenB); overlap > 0 {
			s, best, lenS := 0, 0, 0
			for i := range overlap {
				if newBytes[lastScan+lenF-overlap+i] == oldBytes[lastPos+lenF-overlap+i] {
					s++
				}
				if newBytes[scan-lenB+i] == oldBytes[pos-lenB+i] {
					s--
				}
				if s > best {
					best, lenS = s, i+1
				}
			}
			lenF += lenS - overlap
			lenB -= lenS
		}

		for i := range lenF {
			diff = append(diff, newBytes[lastScan+i]-oldBytes[lastPos+i])
		}
		extra = append(extra, newBytes[lastScan+lenF:scan-lenB]...)
		b := block{lenF, scan - lenB - (lastScan + lenF), pos - lenB - (lastPos + lenF)}
		if b.diff == 0 && b.extra == 0 && len(blocks) > 0 {
			blocks[len(blocks)-1].seek += b.seek
		} else {
			blocks = append(blocks, b)
		}
		lastScan, lastPos, lastOffset = scan-lenB, pos-lenB, pos-scan
	}

	var ctrl []byte
	for _, b := range blocks {
		ctrl = binary.AppendUvarint(ctrl, uint64(b.diff))
		ctrl = binary.AppendUvarint(ctrl, uint64(b.extra))
		ctrl = binary.AppendVarint(ctrl, int64(b.seek))
	}
	ctrlC, err := deflateBytes(ctrl)
	if err != nil {
		return nil, err
	}
	diffC, err := deflateBytes(diff)
	if err != nil {
		return nil, err
	}
	extraC, err := deflateBytes(extra)
	if err != nil {
		return nil, err
	}

	var head []byte
	head = append(head, Magic...)
	head = binary.AppendUvarint(head, uint64(len(oldBytes)))
	head = binary.AppendUvarint(head, uint64(len(newBytes)))
	head = append(head, oldSum[:]...)
	head = append(head, newSum[:]...)
	head = binary.AppendUvarint(head, uint64(len(blocks)))
	head = binary.AppendUvarint(head, uint64(len(ctrlC)))
	head = binary.AppendUvarint(head, uint64(len(diffC)))

	out := make([]byte, 0, len(head)+len(ctrlC)+len(diffC)+len(extraC))
	out = append(out, head...)
	out = append(out, ctrlC...)
	out = append(out, diffC...)
	out = append(out, extraC...)
	return out, nil
}

func search(sa []int32, old, b []byte) (length, pos int) {
	b = b[:min(len(b), maxMatch)]
	lo, hi := 0, len(sa)-1
	for hi-lo >= 2 {
		mid := lo + (hi-lo)/2
		if bytes.Compare(old[sa[mid]:], b) < 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	x, y := matchLen(old[sa[lo]:], b), matchLen(old[sa[hi]:], b)
	if x > y {
		return x, int(sa[lo])
	}
	return y, int(sa[hi])
}

func matchLen(a, b []byte) int {
	n := min(len(a), len(b))
	for i := range n {
		if a[i] != b[i] {
			return i
		}
	}
	return n
}

func deflateBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(b); err != nil {
		_ = w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ReadHeader 解析并校验补丁文件头，返回 Header 与压缩流起始偏移。
func ReadHeader(patch io.ReaderAt, patchSize int64) (Header, int64, error) {
	var hdr Header
	const maxHead = len(Magic) + 5*binary.MaxVarintLen64 + 2*sha256.Size
	if patchSize < int64(len(Magic)+2*sha256.Size+5) {
		return hdr, 0, ErrDamagedPatch
	}
	bufLen := int(min(patchSize, int64(maxHead)))
	raw := make([]byte, bufLen)
	n, err := patch.ReadAt(raw, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return hdr, 0, err
	}
	raw = raw[:n]
	if !bytes.HasPrefix(raw, []byte(Magic)) {
		return hdr, 0, ErrDamagedPatch
	}
	off := len(Magic)

	oldSize, k := binary.Uvarint(raw[off:])
	if k <= 0 || oldSize > uint64(MaxAPKSize) {
		return hdr, 0, ErrDamagedPatch
	}
	off += k

	newSize, k := binary.Uvarint(raw[off:])
	if k <= 0 || newSize > uint64(MaxAPKSize) {
		return hdr, 0, ErrDamagedPatch
	}
	off += k

	if off+2*sha256.Size > len(raw) {
		return hdr, 0, ErrDamagedPatch
	}
	copy(hdr.OldSHA256[:], raw[off:off+sha256.Size])
	off += sha256.Size
	copy(hdr.NewSHA256[:], raw[off:off+sha256.Size])
	off += sha256.Size

	blocks, k := binary.Uvarint(raw[off:])
	if k <= 0 || blocks > newSize+1 {
		return hdr, 0, ErrDamagedPatch
	}
	off += k

	ctrlLen, k := binary.Uvarint(raw[off:])
	if k <= 0 {
		return hdr, 0, ErrDamagedPatch
	}
	off += k

	diffLen, k := binary.Uvarint(raw[off:])
	if k <= 0 {
		return hdr, 0, ErrDamagedPatch
	}
	off += k

	start := int64(off)
	rem := patchSize - start
	if rem < 0 || ctrlLen > uint64(rem) || diffLen > uint64(rem)-ctrlLen {
		return hdr, 0, ErrDamagedPatch
	}

	hdr.OldSize = int64(oldSize)
	hdr.NewSize = int64(newSize)
	hdr.Blocks = blocks
	hdr.CtrlLen = ctrlLen
	hdr.DiffLen = diffLen
	return hdr, start, nil
}

// Patch 以低内存流式方式将 old + patch 还原写入 w，并在写入结束时强校验输出 SHA-256 与补丁头一致。
func Patch(w io.Writer, old io.ReaderAt, oldSize int64, patch io.ReaderAt, patchSize int64) (Header, error) {
	hdr, start, err := ReadHeader(patch, patchSize)
	if err != nil {
		return Header{}, err
	}
	if oldSize != hdr.OldSize {
		return Header{}, fmt.Errorf("%w（本机大小 %d，补丁基准 %d）", ErrBaseAPKMismatch, oldSize, hdr.OldSize)
	}

	ctrlStart := start
	diffStart := ctrlStart + int64(hdr.CtrlLen)
	extraStart := diffStart + int64(hdr.DiffLen)
	extraLen := patchSize - extraStart

	ctrlFlate := flate.NewReader(io.NewSectionReader(patch, ctrlStart, int64(hdr.CtrlLen)))
	defer ctrlFlate.Close()
	diffFlate := flate.NewReader(io.NewSectionReader(patch, diffStart, int64(hdr.DiffLen)))
	defer diffFlate.Close()
	extraFlate := flate.NewReader(io.NewSectionReader(patch, extraStart, extraLen))
	defer extraFlate.Close()

	ctrl := bufio.NewReaderSize(ctrlFlate, 16<<10)
	h := sha256.New()
	out := io.MultiWriter(w, h)

	buf := make([]byte, 32<<10)
	oldBuf := make([]byte, len(buf))
	var oldPos int64
	left := hdr.NewSize

	for range hdr.Blocks {
		d, err1 := binary.ReadUvarint(ctrl)
		e, err2 := binary.ReadUvarint(ctrl)
		seek, err3 := binary.ReadVarint(ctrl)
		if err1 != nil || err2 != nil || err3 != nil || d > uint64(left) || e > uint64(left)-d {
			return Header{}, ErrDamagedPatch
		}
		left -= int64(d + e)
		for d > 0 {
			n := int(min(d, uint64(len(buf))))
			if _, err := io.ReadFull(diffFlate, buf[:n]); err != nil {
				return Header{}, ErrDamagedPatch
			}
			clear(oldBuf[:n])
			if from, to := max(oldPos, 0), min(oldPos+int64(n), oldSize); from < to {
				if _, err := old.ReadAt(oldBuf[from-oldPos:to-oldPos], from); err != nil {
					return Header{}, fmt.Errorf("读取本机旧安装包失败: %w", err)
				}
			}
			for i := range n {
				buf[i] += oldBuf[i]
			}
			if _, err := out.Write(buf[:n]); err != nil {
				return Header{}, err
			}
			oldPos += int64(n)
			d -= uint64(n)
		}
		if e > 0 {
			if n, err := io.CopyN(out, extraFlate, int64(e)); n != int64(e) {
				if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
					return Header{}, ErrDamagedPatch
				}
				return Header{}, err
			}
		}
		oldPos += seek
		if oldPos < -(1<<40) || oldPos > 1<<40 {
			return Header{}, ErrDamagedPatch
		}
	}
	if left != 0 {
		return Header{}, ErrDamagedPatch
	}
	var gotSum [sha256.Size]byte
	copy(gotSum[:], h.Sum(nil))
	if gotSum != hdr.NewSHA256 {
		return Header{}, fmt.Errorf("%w（SHA-256 不一致）", ErrOutputMismatch)
	}
	return hdr, nil
}

// PatchFile 读取 oldPath 与 patchPath，流式合成并强校验新 APK 后原子落盘至 outPath。
func PatchFile(oldPath, patchPath, outPath string) (Header, error) {
	oldFile, err := os.Open(oldPath)
	if err != nil {
		return Header{}, fmt.Errorf("打开旧安装包失败: %w", err)
	}
	defer oldFile.Close()
	oldInfo, err := oldFile.Stat()
	if err != nil {
		return Header{}, err
	}

	patchFile, err := os.Open(patchPath)
	if err != nil {
		return Header{}, fmt.Errorf("打开补丁文件失败: %w", err)
	}
	defer patchFile.Close()
	patchInfo, err := patchFile.Stat()
	if err != nil {
		return Header{}, err
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return Header{}, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(outPath), ".apkpatch-*.tmp")
	if err != nil {
		return Header{}, err
	}
	tmpPath := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = tmp.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	bw := bufio.NewWriterSize(tmp, 128<<10)
	hdr, err := Patch(bw, oldFile, oldInfo.Size(), patchFile, patchInfo.Size())
	if err != nil {
		return Header{}, err
	}
	if err := bw.Flush(); err != nil {
		return Header{}, err
	}
	if err := tmp.Close(); err != nil {
		return Header{}, err
	}
	if err := os.Rename(tmpPath, outPath); err != nil {
		return Header{}, err
	}
	success = true
	return hdr, nil
}
