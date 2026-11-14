package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
)

const (
	// MaxArtifactBytes 是升级包压缩文件的大小上限（256 MiB）。
	MaxArtifactBytes int64 = 256 << 20

	// MaxBinaryBytes 是解包后可执行文件的大小上限（256 MiB）。
	MaxBinaryBytes int64 = 256 << 20
)

// errAgentBinaryNotFound 表示归档中没有 Agent 可执行文件。
var errAgentBinaryNotFound = errors.New("归档中未找到 Agent 可执行文件")

// ExtractAgentBinary 从发布归档（unix 用 .tar.gz，windows 用 .zip）中
// 取出 Agent 可执行文件。归档和解包结果都受 256 MiB 上限约束，
// 只返回第一个匹配的二进制。
func ExtractAgentBinary(archive []byte, osName string) ([]byte, error) {
	if int64(len(archive)) > MaxArtifactBytes {
		return nil, fmt.Errorf("升级包大小 %d 超过上限 %d", len(archive), MaxArtifactBytes)
	}
	if osName == "windows" {
		return extractZip(archive)
	}
	return extractTarGz(archive)
}

func extractTarGz(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil, errAgentBinaryNotFound
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if matchesAgentBinary(path.Base(hdr.Name), false) {
			return readBounded(tr, MaxBinaryBytes)
		}
	}
}

func extractZip(archive []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if !matchesAgentBinary(path.Base(f.Name), true) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		return readBounded(rc, MaxBinaryBytes)
	}
	return nil, errAgentBinaryNotFound
}

// ExtractAgentBinaryFile 从磁盘上的发布归档流式解出 Agent 可执行文件并写入
// dstPath。归档和结果都受大小上限约束，内存只占副本缓冲区（约 32 KiB），
// 不随工件大小线性增长。失败时删除可能残留的半截目标文件。
//
// unix 归档为 .tar.gz，windows 归档为 .zip；匹配规则与 ExtractAgentBinary 一致，
// 只取第一个匹配项。
func ExtractAgentBinaryFile(archivePath, dstPath, goos string) error {
	f, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("打开升级包: %w", err)
	}
	defer f.Close()
	if goos == "windows" {
		return extractZipFile(f, dstPath)
	}
	return extractTarGzFile(f, dstPath)
}

func extractTarGzFile(archive io.Reader, dstPath string) error {
	gz, err := gzip.NewReader(archive)
	if err != nil {
		return fmt.Errorf("升级包不是 gzip: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return errAgentBinaryNotFound
		}
		if err != nil {
			return fmt.Errorf("读取升级包: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if matchesAgentBinary(path.Base(hdr.Name), false) {
			return writeBoundedFile(dstPath, tr, MaxBinaryBytes)
		}
	}
}

func extractZipFile(f *os.File, dstPath string) error {
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("读取升级包大小: %w", err)
	}
	if info.Size() > MaxArtifactBytes {
		return fmt.Errorf("升级包大小 %d 超过上限 %d", info.Size(), MaxArtifactBytes)
	}
	zr, err := zip.NewReader(f, info.Size())
	if err != nil {
		return fmt.Errorf("升级包不是 zip: %w", err)
	}
	for _, zf := range zr.File {
		if !matchesAgentBinary(path.Base(zf.Name), true) {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		err = writeBoundedFile(dstPath, rc, MaxBinaryBytes)
		closeErr := rc.Close()
		if err != nil {
			return err
		}
		return closeErr
	}
	return errAgentBinaryNotFound
}

// writeBoundedFile 把 r 写入 dst，超过 limit 字节时报错并删除半截文件。
func writeBoundedFile(dst string, r io.Reader, limit int64) error {
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(r, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(dst)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(dst)
		return closeErr
	}
	if written > limit {
		_ = os.Remove(dst)
		return fmt.Errorf("可执行文件超过 %d 字节上限", limit)
	}
	return nil
}

// matchesAgentBinary 判断归档条目是否为 Agent 可执行文件。保留既有的前缀
// 匹配（发布包文件名包含版本/平台后缀），windows 额外要求 .exe。
func matchesAgentBinary(base string, windows bool) bool {
	if !strings.HasPrefix(base, "axivow-agent") {
		return false
	}
	if windows {
		return strings.HasSuffix(base, ".exe")
	}
	return true
}

// readBounded 读取 r，超过 limit 字节时报错而不是静默截断。
func readBounded(r io.Reader, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("可执行文件超过 %d 字节上限", limit)
	}
	return b, nil
}
