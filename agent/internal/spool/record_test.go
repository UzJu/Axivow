package spool

import (
	"bytes"
	"encoding/binary"
	"errors"
	"syscall"
	"testing"
)

func TestDecodeRecordShortBodyDoesNotPanic(t *testing.T) {
	aead := testAEAD(t)
	for length := 0; length < minRecordBody; length++ {
		header := make([]byte, recordHeaderSize)
		binary.BigEndian.PutUint64(header[0:8], 1)
		binary.BigEndian.PutUint32(header[8:12], uint32(length))
		if _, err := decodeRecord(aead, header, bytes.Repeat([]byte{0}, length)); err == nil {
			t.Fatalf("length=%d 应返回损坏错误", length)
		}
	}
	// 伪造超大长度也不得 panic。
	header := make([]byte, recordHeaderSize)
	binary.BigEndian.PutUint64(header[0:8], 1)
	binary.BigEndian.PutUint32(header[8:12], maxRecordBody+1)
	if _, err := decodeRecord(aead, header, make([]byte, minRecordBody)); err == nil {
		t.Fatal("超大长度应返回损坏错误")
	}
}

func TestDecodeRecordRejectsTamperedHeader(t *testing.T) {
	aead := testAEAD(t)
	rec, err := encodeRecord(aead, 7, []byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	rec[7] ^= 0xff // 篡改 seq 低字节
	if _, err := decodeRecord(aead, rec[:recordHeaderSize], rec[recordHeaderSize:]); err == nil {
		t.Fatal("篡改头部必须被 AAD 拒绝")
	}
}

func TestDecodeRecordRejectsLegacyWithoutAAD(t *testing.T) {
	aead := testAEAD(t)
	nonce := bytes.Repeat([]byte{1}, aead.NonceSize())
	body := append(append([]byte{}, nonce...), aead.Seal(nil, nonce, []byte("legacy"), nil)...)
	header := make([]byte, recordHeaderSize)
	binary.BigEndian.PutUint64(header[0:8], 3)
	binary.BigEndian.PutUint32(header[8:12], uint32(len(body)))
	if _, err := decodeRecord(aead, header, body); !errors.Is(err, ErrRecordCorrupt) {
		t.Fatalf("AAD=nil 的旧帧不得作为普通恢复路径被接受: %v", err)
	}
}

func TestEncodeRecordRejectsNilAndOversize(t *testing.T) {
	aead := testAEAD(t)
	if _, err := encodeRecord(aead, 1, nil); !errors.Is(err, ErrRecordEmpty) {
		t.Fatalf("nil payload 应报错，实际 %v", err)
	}
	if _, err := encodeRecord(aead, 1, make([]byte, maxRecordBody)); !errors.Is(err, ErrRecordTooLarge) {
		t.Fatalf("超限 payload 应报错，实际 %v", err)
	}
}

func TestSegmentAppendShortWriteRollsBack(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	path := segmentPath("/q", 1)
	w, err := newSegmentWriter(fs, path)
	if err != nil {
		t.Fatal(err)
	}
	fs.failNextWrite(path, 9, syscall.ENOSPC)
	if err := w.append(bytes.Repeat([]byte("a"), 100)); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err=%v", err)
	}
	if size, _, _ := fs.Stat(path); size != 0 {
		t.Fatalf("短写必须回滚到 0，实际 %d", size)
	}
	if err := w.append(bytes.Repeat([]byte("b"), 100)); err != nil {
		t.Fatalf("恢复后 append: %v", err)
	}
	if size, _, _ := fs.Stat(path); size != 100 {
		t.Fatalf("size=%d", size)
	}
	_ = w.close()
}

func TestScanSegmentStopsAtTornTail(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	aead := testAEAD(t)
	path := segmentPath("/q", 1)
	var buf []byte
	for seq := uint64(1); seq <= 3; seq++ {
		rec, err := encodeRecord(aead, seq, []byte("payload"))
		if err != nil {
			t.Fatal(err)
		}
		buf = append(buf, rec...)
	}
	buf = append(buf, []byte{0, 0, 0, 0, 0, 0, 0}...) // 7 字节残片
	if err := fs.WriteFileForTest(path, buf); err != nil {
		t.Fatal(err)
	}
	seg, lastGood, err := scanSegment(fs, path, 1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(seg.records) != 3 || seg.lastSeq != 3 {
		t.Fatalf("应识别 3 条完整记录: %+v", seg)
	}
	if size, _, _ := fs.Stat(path); size != lastGood {
		t.Fatalf("残尾未截断: size=%d lastGood=%d", size, lastGood)
	}
}

func TestScanSegmentRejectsSeqJumpAndRegression(t *testing.T) {
	aead := testAEAD(t)
	frames := func(seqs ...uint64) []byte {
		var buf []byte
		for _, seq := range seqs {
			rec, err := encodeRecord(aead, seq, []byte("p"))
			if err != nil {
				t.Fatal(err)
			}
			buf = append(buf, rec...)
		}
		return buf
	}
	cases := map[string]struct {
		seqs []uint64
		want int
	}{
		"前跳":   {[]uint64{1, 3, 4}, 1},
		"回退":   {[]uint64{1, 5, 3}, 1},
		"高位翻转": {[]uint64{1, 1 << 62, 3}, 1},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			fs := newFaultFS()
			_ = fs.MkdirAll("/q", 0o700)
			path := segmentPath("/q", tc.seqs[0])
			if err := fs.WriteFileForTest(path, frames(tc.seqs...)); err != nil {
				t.Fatal(err)
			}
			seg, _, err := scanSegment(fs, path, tc.seqs[0], false)
			if err != nil {
				t.Fatal(err)
			}
			if len(seg.records) != tc.want {
				t.Fatalf("记录数=%d，期望 %d: %+v", len(seg.records), tc.want, seg.records)
			}
			if seg.lastSeq != tc.seqs[tc.want-1] {
				t.Fatalf("lastSeq=%d，期望 %d", seg.lastSeq, tc.seqs[tc.want-1])
			}
		})
	}
}
