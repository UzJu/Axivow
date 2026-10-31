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
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// ManifestEntry 是归档中单个文件（或链接）的清单项。
type ManifestEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode int64  `json:"mode"`
	Hash string `json:"hash"`
}

// SkillArchive 是生成的确定性归档。
type SkillArchive struct {
	Archive  []byte `json:"-"`
	SHA256   string `json:"sha256"`
	Manifest []byte `json:"manifest"`
}

// ArchiveSkill 把 skillDir 打包为确定性 tar.gz。普通文件按相对 POSIX 路径排序、固定
// mtime=0、mode 统一 0644；symlink 作为链接项保存但不指向目录外；拒绝 .. 与绝对路径。
func ArchiveSkill(skillDir string) (SkillArchive, error) {
	info, err := os.Stat(skillDir)
	if err != nil {
		return SkillArchive{}, err
	}
	if !info.IsDir() {
		return SkillArchive{}, errors.New("Skill 路径不是目录")
	}

	var entries []archiveEntry
	if err := filepath.WalkDir(skillDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(skillDir, path)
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
		entries = append(entries, archiveEntry{path: path, rel: rel, mode: fi.Mode()})
		return nil
	}); err != nil {
		return SkillArchive{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].rel < entries[j].rel })

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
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
		data, err := os.ReadFile(e.path)
		if err != nil {
			return SkillArchive{}, err
		}
		sum := sha256.Sum256(data)
		hdr := &tar.Header{Name: e.rel, Mode: 0o644, Size: int64(len(data)), ModTime: tarEpoch}
		if err := tw.WriteHeader(hdr); err != nil {
			return SkillArchive{}, err
		}
		if _, err := tw.Write(data); err != nil {
			return SkillArchive{}, err
		}
		manifest = append(manifest, ManifestEntry{Path: e.rel, Size: int64(len(data)), Mode: 0o644, Hash: hex.EncodeToString(sum[:])})
	}
	if err := tw.Close(); err != nil {
		return SkillArchive{}, err
	}
	if err := gz.Close(); err != nil {
		return SkillArchive{}, err
	}

	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		return SkillArchive{}, err
	}
	return SkillArchive{Archive: archive, SHA256: hex.EncodeToString(sum[:]), Manifest: manifestJSON}, nil
}

type archiveEntry struct {
	path string
	rel  string
	mode fs.FileMode
}

// tarEpoch 是确定性归档用的固定 mtime（Unix epoch，UTC）。
var tarEpoch = time.Unix(0, 0).UTC()
