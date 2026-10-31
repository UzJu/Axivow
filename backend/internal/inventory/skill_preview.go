package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"sort"
	"strings"
	"unicode/utf8"
)

// SkillPreviewFile is one text file inside the immutable Skill archive.
// Binary entries are listed by size and never inlined.
type SkillPreviewFile struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Content   string `json:"content,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

// SkillPreview is the read-only console view of a Skill archive.
type SkillPreview struct {
	Files     []SkillPreviewFile `json:"files"`
	Truncated bool               `json:"truncated"`
}

const (
	maxPreviewFile  = 256 << 10
	maxPreviewTotal = 2 << 20
	maxPreviewFiles = 200
)

// BuildSkillPreview extracts bounded, UTF-8 text files from a verified Skill
// tar.gz. It never writes to disk and skips unsafe paths.
func BuildSkillPreview(archive []byte) (SkillPreview, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return SkillPreview{}, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	preview := SkillPreview{Files: []SkillPreviewFile{}}
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return SkillPreview{}, err
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if len(preview.Files) >= maxPreviewFiles {
			preview.Truncated = true
			break
		}
		entry := SkillPreviewFile{Path: name, Size: hdr.Size}
		data, err := io.ReadAll(io.LimitReader(tr, maxPreviewFile+1))
		if err != nil {
			return SkillPreview{}, err
		}
		if int64(len(data)) > maxPreviewFile {
			data = data[:maxPreviewFile]
			entry.Truncated = true
		}
		if utf8.Valid(data) {
			entry.Content = string(data)
		} else {
			entry.Binary = true
		}
		total += int64(len(data))
		if total > maxPreviewTotal {
			preview.Truncated = true
			preview.Files = append(preview.Files, entry)
			break
		}
		preview.Files = append(preview.Files, entry)
	}
	sort.Slice(preview.Files, func(i, j int) bool {
		return preview.Files[i].Path < preview.Files[j].Path
	})
	return preview, nil
}
