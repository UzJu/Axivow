package spool

import "testing"

func TestMetaCorruptionDoesNotFailOpen(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	m := metaV2{Version: 2, NextSequence: 4, AckThrough: 2, Clean: true}
	if err := saveMetaAtomic(fs, "/q", m); err != nil {
		t.Fatal(err)
	}
	if err := fs.WriteFileForTest(metaPath("/q"), []byte("{not-json")); err != nil {
		t.Fatal(err)
	}
	got, ok, err := loadMeta(fs, "/q")
	if err != nil {
		t.Fatalf("损坏不得返回错误: %v", err)
	}
	if ok {
		t.Fatal("损坏 meta 应返回 ok=false 由调用方重建")
	}
	if got.Clean {
		t.Fatal("损坏 meta 必须视为非正常关闭")
	}
}

func TestMetaCRCDetectsBitFlip(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	if err := saveMetaAtomic(fs, "/q", metaV2{Version: 2, NextSequence: 9, Clean: true}); err != nil {
		t.Fatal(err)
	}
	raw := fs.RawForTest(metaPath("/q"))
	raw[len(raw)-1] ^= 0xff
	_ = fs.WriteFileForTest(metaPath("/q"), raw)
	if _, ok, _ := loadMeta(fs, "/q"); ok {
		t.Fatal("CRC 不符应判定 meta 不可用")
	}
}

func TestMetaMissingMeansFreshCleanQueue(t *testing.T) {
	fs := newFaultFS()
	_ = fs.MkdirAll("/q", 0o700)
	m, ok, err := loadMeta(fs, "/q")
	if err != nil || ok {
		t.Fatalf("缺失 meta: ok=%v err=%v", ok, err)
	}
	if !m.Clean {
		t.Fatal("首次启动不得视为非正常关闭")
	}
}
