package claudecode

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// maxManifestFiles 限制单个 Skill/插件目录清单的文件数。
	maxManifestFiles = 200
	// maxManifestFileBytes 限制参与清单哈希的单个文件大小；二进制与超限文件
	// 只记录路径与大小，不读取内容。
	maxManifestFileBytes int64 = 1 << 20
	// maxManifestTotalBytes 限制单个清单读取的文本总量。
	maxManifestTotalBytes int64 = 8 << 20
	// maxRecordedSkippedFiles 限制跳过文件证据列表长度；计数仍然完整。
	maxRecordedSkippedFiles = 50
)

// attachDirectoryManifest 为 Skill/插件资产计算目录清单：每个文件的相对路径、
// 大小与 SHA-256，以及清单整体哈希。二进制与超限文件不读取内容，只记录跳过
// 原因；清单被截断时明确标记，不能据此推断文件未变化。
func attachDirectoryManifest(a *inventory.Asset, root string) bool {
	entries, complete := directoryManifest(root)
	if a.Metadata == nil {
		a.Metadata = map[string]any{}
	}
	a.Metadata["manifest_version"] = "dir-manifest-v1"
	a.Metadata["manifest_root"] = root
	if len(entries.files) > 0 {
		a.Metadata["manifest_files"] = entries.files
	}
	a.Metadata["manifest_file_count"] = len(entries.files)
	a.Metadata["manifest_hash"] = entries.hash
	a.Metadata["manifest_complete"] = entries.complete && complete
	if entries.skippedBinary > 0 {
		a.Metadata["manifest_skipped_binary"] = entries.skippedBinary
	}
	if entries.skippedOversized > 0 {
		a.Metadata["manifest_skipped_oversized"] = entries.skippedOversized
	}
	if entries.skippedOther > 0 {
		a.Metadata["manifest_skipped_other"] = entries.skippedOther
	}
	if len(entries.skipped) > 0 {
		a.Metadata["manifest_skipped_files"] = entries.skipped
	}
	if !entries.complete {
		a.Metadata["manifest_truncated"] = true
	}
	if entries.reason != "" {
		a.Metadata["manifest_reason"] = entries.reason
	}
	return complete
}

type manifestEntry struct {
	rel  string
	size int64
	hash string
}

type manifestResult struct {
	files            []map[string]any
	skipped          []map[string]any
	hash             string
	complete         bool
	skippedBinary    int
	skippedOversized int
	skippedOther     int
	reason           string
}

// knownBinaryExtensions 使常见二进制资源在读取前就被跳过；未知扩展名仍会在
// 有界读取后用 NUL/UTF-8 检查兜底。
var knownBinaryExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true,
	".ico": true, ".bmp": true, ".pdf": true, ".zip": true, ".gz": true,
	".tgz": true, ".bz2": true, ".xz": true, ".7z": true, ".tar": true,
	".exe": true, ".dll": true, ".so": true, ".dylib": true, ".bin": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".mp3": true,
	".mp4": true, ".mov": true, ".wasm": true, ".class": true, ".jar": true,
	".pyc": true, ".o": true, ".a": true,
}

// directoryManifest 有界遍历目录并计算清单。符号链接目录不跟随；
// node_modules/.git/cache 跳过，避免把依赖树当成组件内容。
func directoryManifest(root string) (manifestResult, bool) {
	result := manifestResult{complete: true}
	info, err := os.Stat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return result, true
		}
		result.complete = false
		result.reason = "读取目录清单失败：" + err.Error()
		return result, false
	}
	if !info.IsDir() {
		result.complete = false
		result.reason = "清单路径不是目录"
		return result, false
	}
	walkRoot := root
	if resolved, evalErr := filepath.EvalSymlinks(root); evalErr == nil {
		walkRoot = resolved
	}

	complete := true
	var total int64
	var processed int
	var collected []manifestEntry
	recordSkipped := func(path string, size int64, reason string) {
		if len(result.skipped) >= maxRecordedSkippedFiles {
			return
		}
		rel, relErr := filepath.Rel(walkRoot, path)
		if relErr != nil {
			return
		}
		result.skipped = append(result.skipped, map[string]any{
			"path":   filepath.ToSlash(rel),
			"size":   size,
			"reason": reason,
		})
	}
	var walk func(dir string) bool
	walk = func(dir string) bool {
		dirEntries, readErr := os.ReadDir(dir)
		if readErr != nil {
			complete = false
			return true
		}
		for _, d := range dirEntries {
			path := filepath.Join(dir, d.Name())
			if d.IsDir() {
				switch d.Name() {
				case "node_modules", ".git", "cache":
					continue
				}
				if !walk(path) {
					return false
				}
				continue
			}
			if len(collected) >= maxManifestFiles || processed >= maxManifestFiles {
				result.complete = false
				result.reason = "目录文件数超过清单上限"
				return false
			}
			processed++
			fileInfo, infoErr := d.Info()
			if infoErr != nil {
				result.skippedOther++
				complete = false
				continue
			}
			if !fileInfo.Mode().IsRegular() {
				result.skippedOther++
				recordSkipped(path, fileInfo.Size(), "not_regular")
				continue
			}
			if fileInfo.Size() > maxManifestFileBytes || total+fileInfo.Size() > maxManifestTotalBytes {
				result.skippedOversized++
				recordSkipped(path, fileInfo.Size(), "oversized")
				continue
			}
			// 常见二进制资源不读取内容；扩展名未知的文件读取后有界检查。
			if knownBinaryExtensions[strings.ToLower(filepath.Ext(path))] {
				result.skippedBinary++
				recordSkipped(path, fileInfo.Size(), "binary")
				continue
			}
			data, readErr := fsread.ReadFileLimit(path, maxManifestFileBytes)
			if readErr != nil {
				if readErr == fsread.ErrTooLarge {
					result.skippedOversized++
					recordSkipped(path, fileInfo.Size(), "oversized")
				} else {
					result.skippedOther++
					complete = false
				}
				continue
			}
			if isBinaryContent(data) {
				result.skippedBinary++
				recordSkipped(path, fileInfo.Size(), "binary")
				continue
			}
			rel, relErr := filepath.Rel(walkRoot, path)
			if relErr != nil {
				result.skippedOther++
				complete = false
				continue
			}
			total += int64(len(data))
			collected = append(collected, manifestEntry{
				rel:  filepath.ToSlash(rel),
				size: int64(len(data)),
				hash: hashBytes(data),
			})
		}
		return true
	}
	walk(walkRoot)

	sort.Slice(collected, func(i, j int) bool { return collected[i].rel < collected[j].rel })
	if len(collected) > 0 {
		result.files = make([]map[string]any, 0, len(collected))
	}
	var canonical strings.Builder
	for _, entry := range collected {
		result.files = append(result.files, map[string]any{
			"path":   entry.rel,
			"size":   entry.size,
			"sha256": entry.hash,
		})
		canonical.WriteString(entry.rel)
		canonical.WriteByte(0)
		canonical.WriteString(entry.hash)
		canonical.WriteByte('\n')
	}
	result.hash = hashBytes([]byte(canonical.String()))
	if !complete {
		result.complete = false
	}
	return result, complete
}

// isBinaryContent 用 NUL 字节与 UTF-8 有效性判断二进制内容；二进制文件不参与
// 文本清单哈希，避免把构建产物或资源文件当作可读内容。
func isBinaryContent(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}
