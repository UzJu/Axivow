package assessment

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"unicode/utf8"
)

var ErrUnsupportedContent = errors.New("Skill 包含尚不支持扫描的二进制或非 UTF-8 文件")

const (
	MaxScanFileBytes  = 4 << 20
	MaxScanTotalBytes = 32 << 20
	MaxScanEntries    = 2048
)

// ScanArchive is all-or-error: incomplete/unsupported content must never be
// reported as a completed clean scan. It does not extract or execute files.
func ReadArchive(archive []byte) (map[string][]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, errors.New("无效 Skill gzip 归档")
	}
	defer gz.Close()
	// Bound decompression including headers, padding and ignored metadata.
	bounded := &io.LimitedReader{R: gz, N: MaxScanTotalBytes + (4 << 20) + 1}
	tr := tar.NewReader(bounded)
	filesByPath := map[string][]byte{}
	seen := map[string]bool{}
	var total int64
	files := 0
	for entries := 0; ; entries++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("Skill tar 归档读取失败或超过展开上限")
		}
		if entries >= MaxScanEntries {
			return nil, errors.New("Skill 归档条目过多")
		}
		name, err := scanArchivePath(hdr.Name)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, errors.New("Skill 归档存在重复路径")
		}
		seen[name] = true
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			return nil, errors.New("Skill 归档包含不支持的链接或特殊文件")
		}
		if hdr.Size < 0 || hdr.Size > MaxScanFileBytes {
			return nil, errors.New("Skill 单文件超过静态扫描上限")
		}
		total += hdr.Size
		if total > MaxScanTotalBytes {
			return nil, errors.New("Skill 文件总大小超过静态扫描上限")
		}
		data, err := io.ReadAll(tr)
		if err != nil || int64(len(data)) != hdr.Size {
			return nil, errors.New("Skill 文件内容不完整")
		}
		if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
			return nil, ErrUnsupportedContent
		}
		files++
		filesByPath[name] = data
	}
	// Read through the gzip trailer to validate CRC and reject oversized trailing
	// data; a truncated tar must not hide a corrupt gzip stream.
	tail := make([]byte, 32<<10)
	for {
		n, err := bounded.Read(tail)
		for _, b := range tail[:n] {
			if b != 0 {
				return nil, errors.New("Skill tar 结束后包含未扫描数据")
			}
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("Skill gzip 校验失败")
		}
	}
	if bounded.N <= 0 {
		return nil, errors.New("Skill 归档展开大小超过上限")
	}
	if files == 0 {
		return nil, errors.New("Skill 归档没有可扫描文件")
	}
	return filesByPath, nil
}

func scanArchivePath(raw string) (string, error) {
	if raw == "" || strings.ContainsAny(raw, "\\\x00:") || path.IsAbs(raw) {
		return "", errors.New("Skill 归档路径非法")
	}
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			return "", errors.New("Skill 归档路径包含穿越段")
		}
	}
	name := path.Clean(raw)
	if name == "." {
		return "", fmt.Errorf("Skill 归档路径为空")
	}
	return name, nil
}

// ScanArchive validates the complete archive before emitting findings.
func ScanArchive(contentHash string, archive []byte) ([]Finding, error) {
	files, err := ReadArchive(archive)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	var findings []Finding
	for _, name := range paths {
		findings = append(findings, ScanFile(contentHash, name, files[name])...)
	}
	return findings, nil
}
