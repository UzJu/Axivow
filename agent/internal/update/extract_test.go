package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

func TestExtractAgentBinaryFromTarGz(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	payload := []byte("#!/bin/sh\necho fake\n")
	if err := tw.WriteHeader(&tar.Header{Name: "axivow-agent-0.2.0-darwin-arm64", Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractAgentBinary(buf.Bytes(), "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("提取内容不一致")
	}
}

func TestExtractAgentBinaryMissing(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "README", Mode: 0o644, Size: 0}); err != nil {
		t.Fatal(err)
	}
	_ = tw.Close()
	_ = gz.Close()
	if _, err := ExtractAgentBinary(buf.Bytes(), "linux"); err == nil {
		t.Fatal("缺少二进制应报错")
	}
}

// TestReadBoundedRejectsOversize 验证超过上限时返回错误而不是静默截断。
func TestReadBoundedRejectsOversize(t *testing.T) {
	if _, err := readBounded(strings.NewReader("abcde"), 4); err == nil {
		t.Fatal("超过上限应报错")
	}
	got, err := readBounded(strings.NewReader("abcd"), 4)
	if err != nil {
		t.Fatalf("恰好等于上限应通过: %v", err)
	}
	if string(got) != "abcd" {
		t.Fatalf("读取内容=%q", got)
	}
}
