//go:build !windows

package update

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// streamOfferFor 按归档摘要构造未签名 offer（签名由上层 VerifyOffer 负责，
// ApplyStream 只消费已验证的字段）。
func streamOfferFor(version string, archive []byte) Offer {
	sum := sha256.Sum256(archive)
	return Offer{
		JobID:          "job-" + version,
		Version:        version,
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		ArtifactSHA256: hex.EncodeToString(sum[:]),
	}
}

// TestApplyStreamVerifiesDigestAndWritesBinary 验证流式路径完成摘要校验、
// 解包、自检与原子替换，并清理临时 artifact。
func TestApplyStreamVerifiesDigestAndWritesBinary(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	newBinary := []byte("#!/bin/sh\necho 'Axivow Agent 9.9.9'\n")
	archive := buildTarGz(t, "axivow-agent-9.9.9-"+runtime.GOOS+"-"+runtime.GOARCH, newBinary)

	inst := NewInstaller(exe)
	res, err := inst.ApplyStream(streamOfferFor("9.9.9", archive), bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		t.Fatalf("ApplyStream: %v (stage=%s)", err, res.Stage)
	}
	if res.Stage != StageApplied || !res.Pending {
		t.Fatalf("结果=%+v，期望 applied/pending", res)
	}
	if res.PreviousVersion != "0.1.0" {
		t.Fatalf("PreviousVersion=%q", res.PreviousVersion)
	}
	if got := readFile(t, exe); !bytes.Equal(got, newBinary) {
		t.Fatalf("可执行文件内容=%q", got)
	}
	requireNotExist(t, exe+".artifact")
	requireNotExist(t, inst.newPath())
}

// TestApplyStreamRejectsDigestMismatch 验证摘要不匹配时拒绝并清理临时文件。
func TestApplyStreamRejectsDigestMismatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	oldScript := writeScript(t, exe, "0.1.0", 0)
	newBinary := []byte("#!/bin/sh\necho 'Axivow Agent 9.9.9'\n")
	archive := buildTarGz(t, "axivow-agent", newBinary)
	o := streamOfferFor("9.9.9", archive)
	o.ArtifactSHA256 = strings.Repeat("0", sha256.Size*2)

	_, err := NewInstaller(exe).ApplyStream(o, bytes.NewReader(archive), int64(len(archive)))
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyDigest {
		t.Fatalf("错误阶段=%v，期望 verify_digest", err)
	}
	requireNotExist(t, exe+".artifact")
	if got := readFile(t, exe); !bytes.Equal(got, oldScript) {
		t.Fatal("校验失败后旧可执行文件应保持不变")
	}
}

// TestApplyStreamRejectsDeclaredSizeMismatch 验证声明的长度必须与实际流一致。
func TestApplyStreamRejectsDeclaredSizeMismatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	archive := buildTarGz(t, "axivow-agent", []byte("#!/bin/sh\necho 'Axivow Agent 9.9.9'\n"))

	_, err := NewInstaller(exe).ApplyStream(streamOfferFor("9.9.9", archive), bytes.NewReader(archive), int64(len(archive)-1))
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyDigest {
		t.Fatalf("错误阶段=%v，期望 verify_digest", err)
	}
	requireNotExist(t, exe+".artifact")
}

// TestApplyStreamAllocStaysBounded 用 32 MiB 归档验证从文件流式解包时单次
// 分配 ≤ 2 MiB（旧实现会 io.ReadAll 整个二进制）。
func TestApplyStreamAllocStaysBounded(t *testing.T) {
	payload := bytes.Repeat([]byte("x"), 32<<20)
	archive := buildTarGz(t, "axivow-agent", payload)
	dir := t.TempDir()
	src := filepath.Join(dir, "artifact.tgz")
	if err := os.WriteFile(src, archive, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "axivow-agent.new")
	res := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = os.Remove(dst)
			if err := ExtractAgentBinaryFile(src, dst, "linux"); err != nil {
				b.Fatal(err)
			}
		}
	})
	if got := res.AllocedBytesPerOp(); got > 2<<20 {
		t.Fatalf("流式解包分配 %d 字节，超过 2 MiB", got)
	} else {
		t.Logf("流式解包 B/op = %d", got)
	}
}

// TestApplyStreamDownloadAllocStaysBounded 用 256 MiB 稀疏文件验证流式下载
// （io.Copy + 边写边算 SHA-256）不把工件读入内存。
func TestApplyStreamDownloadAllocStaysBounded(t *testing.T) {
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "artifact.bin")
	src, err := os.Create(srcPath)
	if err != nil {
		t.Fatal(err)
	}
	const size = 256 << 20
	if err := src.Truncate(size); err != nil {
		src.Close()
		t.Fatal(err)
	}
	if err := src.Close(); err != nil {
		t.Fatal(err)
	}

	const maxAlloc = 2 << 20
	want, err := zeroDigest(size)
	if err != nil {
		t.Fatal(err)
	}
	alloc := totalAllocDelta(t, func() {
		in, err := os.Open(srcPath)
		if err != nil {
			t.Fatal(err)
		}
		defer in.Close()
		dst := filepath.Join(dir, "download.tmp")
		sum, n, err := copyHashLimit(dst, in, MaxArtifactBytes)
		if err != nil {
			t.Fatalf("copyHashLimit: %v", err)
		}
		if n != size {
			t.Fatalf("复制 %d 字节，期望 %d", n, size)
		}
		// 256 MiB 零字节的 SHA-256 必须一致，证明校验是边写边算而非二次读取。
		if hex.EncodeToString(sum) != want {
			t.Fatalf("摘要=%x，期望 %s", sum, want)
		}
		_ = os.Remove(dst)
	})
	if alloc > maxAlloc {
		t.Fatalf("流式下载分配 %d 字节，超过 %d", alloc, maxAlloc)
	} else {
		t.Logf("流式下载 256 MiB 总分配 = %d 字节", alloc)
	}
}

// TestExtractAgentBinaryFileStreamsBinary 验证从文件流式解包写出完整二进制，
// 并清掉同目录下不存在目标的报错路径。
func TestExtractAgentBinaryFileStreamsBinary(t *testing.T) {
	dir := t.TempDir()
	archivePath := filepath.Join(dir, "artifact.tgz")
	payload := bytes.Repeat([]byte("y"), 4096)
	if err := os.WriteFile(archivePath, buildTarGz(t, "axivow-agent", payload), 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "out")
	if err := ExtractAgentBinaryFile(archivePath, dst, "linux"); err != nil {
		t.Fatalf("正常大小应成功: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("解包内容长度=%d err=%v", len(got), err)
	}

	missing := filepath.Join(dir, "empty.tgz")
	if err := os.WriteFile(missing, buildTarGz(t, "other-file", payload), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := ExtractAgentBinaryFile(missing, filepath.Join(dir, "absent"), "linux"); err == nil {
		t.Fatal("归档中没有 Agent 二进制时应失败")
	}
}

// totalAllocDelta 返回 fn 执行期间的累计分配字节数。
func totalAllocDelta(t *testing.T, fn func()) uint64 {
	t.Helper()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// zeroDigest 返回 size 个零字节的 SHA-256。
func zeroDigest(size int64) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(zeroReader{}, size)); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
