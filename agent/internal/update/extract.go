package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// MaxArtifactBytes 是升级包压缩文件的大小上限（256 MiB）。
	MaxArtifactBytes int64 = 256 << 20

	// MaxBinaryBytes 是解包后可执行文件的大小上限（256 MiB）。
	MaxBinaryBytes int64 = 256 << 20
)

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
			return nil, errors.New("归档中未找到 Agent 可执行文件")
		}
		if err != nil {
			return nil, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		base := hdr.Name
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		if strings.HasPrefix(base, "axivow-agent") {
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
		base := f.Name
		if i := strings.LastIndex(base, "/"); i >= 0 {
			base = base[i+1:]
		}
		if strings.HasPrefix(base, "axivow-agent") && strings.HasSuffix(base, ".exe") {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return readBounded(rc, MaxBinaryBytes)
		}
	}
	return nil, errors.New("归档中未找到 Agent 可执行文件")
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
