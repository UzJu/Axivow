// Package inventory 的 Skill 归档：把 Skill 目录打成确定性 tar.gz（排序路径、固定 mtime、
// 相对 POSIX 路径、不跟随 symlink），并计算 SHA-256 与文件清单。
package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// MaxSkillArchiveBytes 是默认的 Skill 归档上限（50 MiB）。超过上限时不截断，
// 返回 ErrArchiveTooLarge，由调用方把资产状态置为 too_large 并报告大小。
const MaxSkillArchiveBytes int64 = 50 << 20

// ErrArchiveTooLarge 表示 Skill 归档超过允许的大小。
var ErrArchiveTooLarge = errors.New("Skill 归档超过大小上限")

// ManifestEntry 是归档中单个文件（或链接）的清单项。
type ManifestEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode int64  `json:"mode"`
	Hash string `json:"hash"`
}

// SkillArchive 是生成的确定性归档。Manifest 为 JSON 编码的文件清单，
// 由 Backend 从归档重建，不随上传请求头发送。
type SkillArchive struct {
	Archive  []byte `json:"-"`
	SHA256   string `json:"sha256"`
	Manifest []byte `json:"manifest"`
}

// ArchiveSkill 使用默认 50 MiB 上限把 skillDir 打包为确定性 tar.gz。
func ArchiveSkill(skillDir string) (SkillArchive, error) {
	return ArchiveSkillLimit(skillDir, MaxSkillArchiveBytes)
}

// ArchiveSkillLimit 把 skillDir 打包为确定性 tar.gz，归档字节数超过 limitBytes
// 时返回 ErrArchiveTooLarge。普通文件按相对 POSIX 路径排序、固定 mtime=0、
// mode 统一 0644；symlink 作为链接项保存但不指向目录外；拒绝 .. 与绝对路径。
func ArchiveSkillLimit(skillDir string, limitBytes int64) (SkillArchive, error) {
	if limitBytes <= 0 {
		limitBytes = MaxSkillArchiveBytes
	}
	info, err := os.Stat(skillDir)
	if err != nil {
		return SkillArchive{}, err
	}
	if !info.IsDir() {
		return SkillArchive{}, errors.New("Skill 路径不是目录")
	}
	walkDir := skillDir
	if resolved, evalErr := filepath.EvalSymlinks(skillDir); evalErr == nil {
		walkDir = resolved
	}

	var entries []archiveEntry
	var walkArchive func(dir string) error
	walkArchive = func(dir string) error {
		dirEntries, readErr := os.ReadDir(dir)
		if readErr != nil {
			return readErr
		}
		for _, d := range dirEntries {
			path := filepath.Join(dir, d.Name())
			if d.IsDir() {
				if err := walkArchive(path); err != nil {
					return err
				}
				continue
			}
			rel, err := filepath.Rel(walkDir, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			if rel == "." || strings.HasPrefix(rel, "../") || strings.HasPrefix(rel, "/") {
				return errors.New("非法路径：" + rel)
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			// 只归档普通文件与 symlink；其他类型（设备、FIFO 等）跳过，避免阻塞。
			if !fi.Mode().IsRegular() && fi.Mode()&os.ModeSymlink == 0 {
				continue
			}
			entries = append(entries, archiveEntry{path: path, rel: rel, mode: fi.Mode(), size: fi.Size()})
		}
		return nil
	}
	if err := walkArchive(walkDir); err != nil {
		return SkillArchive{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })

	sink := &limitedBuffer{max: limitBytes}
	gz := gzip.NewWriter(sink)
	tw := tar.NewWriter(gz)
	manifest := make([]ManifestEntry, 0, len(entries))

	for _, e := range entries {
		if e.mode&os.ModeSymlink != 0 {
			target, err := os.Readlink(e.path)
			if err != nil {
				return SkillArchive{}, err
			}
			if filepath.IsAbs(target) || strings.HasPrefix(filepath.ToSlash(target), "../") {
				continue // 拒绝目录外链接
			}
			hdr := &tar.Header{Name: e.rel, Typeflag: tar.TypeSymlink, Linkname: target, Mode: 0o644, ModTime: tarEpoch}
			if err := tw.WriteHeader(hdr); err != nil {
				return SkillArchive{}, err
			}
			manifest = append(manifest, ManifestEntry{Path: e.rel, Size: 0, Mode: 0o644})
			continue
		}
		if err := appendArchiveFile(tw, &e); err != nil {
			return SkillArchive{}, err
		}
		manifest = append(manifest, e.manifest)
	}
	if err := tw.Close(); err != nil {
		return SkillArchive{}, err
	}
	if err := gz.Close(); err != nil {
		return SkillArchive{}, err
	}
	if int64(sink.buf.Len()) > limitBytes {
		return SkillArchive{}, fmt.Errorf("%w：上限 %d 字节", ErrArchiveTooLarge, limitBytes)
	}

	archive := sink.buf.Bytes()
	sum := sha256.Sum256(archive)
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return SkillArchive{}, err
	}
	return SkillArchive{Archive: archive, SHA256: hex.EncodeToString(sum[:]), Manifest: manifestJSON}, nil
}

// appendArchiveFile 以流式方式把普通文件写入 tar，同时计算文件哈希。
func appendArchiveFile(tw *tar.Writer, e *archiveEntry) error {
	f, err := os.Open(e.path)
	if err != nil {
		return err
	}
	defer f.Close()

	sum := sha256.New()
	hdr := &tar.Header{Name: e.rel, Mode: 0o644, Size: e.size, ModTime: tarEpoch}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	written, err := io.Copy(tw, io.TeeReader(f, sum))
	if err != nil {
		return err
	}
	if written != e.size {
		return fmt.Errorf("文件在归档过程中发生变化：%s", e.rel)
	}
	e.manifest = ManifestEntry{Path: e.rel, Size: written, Mode: 0o644, Hash: hex.EncodeToString(sum.Sum(nil))}
	return nil
}

type archiveEntry struct {
	path     string
	rel      string
	mode     fs.FileMode
	size     int64
	manifest ManifestEntry
}

// limitedBuffer 是带字节上限的写入缓冲，超过上限时返回 ErrArchiveTooLarge，
// 避免为超大 Skill 分配无限内存。
type limitedBuffer struct {
	buf bytes.Buffer
	max int64
}

func (w *limitedBuffer) Write(p []byte) (int, error) {
	if int64(w.buf.Len())+int64(len(p)) > w.max {
		return 0, fmt.Errorf("%w：上限 %d 字节", ErrArchiveTooLarge, w.max)
	}
	return w.buf.Write(p)
}

// tarEpoch 是确定性归档用的固定 mtime（Unix epoch，UTC）。
var tarEpoch = time.Unix(0, 0).UTC()
