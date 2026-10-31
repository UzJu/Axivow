package inventory

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
)

// SkillManifestEntry is one file in a Skill archive manifest.
type SkillManifestEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mode int64  `json:"mode"`
	Hash string `json:"hash,omitempty"`
	Link string `json:"link,omitempty"`
}

const (
	maxManifestFile  = 4 << 20
	maxManifestTotal = 64 << 20
)

// BuildArchiveManifest derives a deterministic file manifest from a Skill
// tar.gz. The server recomputes it from the verified archive, so the agent
// does not need a separate manifest upload.
func BuildArchiveManifest(archive []byte) ([]byte, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var entries []SkillManifestEntry
	var total int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(hdr.Name, "./")
		if name == "" || strings.Contains(name, "..") || strings.HasPrefix(name, "/") {
			continue
		}
		switch hdr.Typeflag {
		case tar.TypeSymlink:
			if strings.HasPrefix(hdr.Linkname, "/") || strings.Contains(hdr.Linkname, "..") {
				continue
			}
			entries = append(entries, SkillManifestEntry{Path: name, Mode: int64(hdr.Mode & 0o7777), Link: hdr.Linkname})
		case tar.TypeReg:
			if hdr.Size > maxManifestFile {
				continue
			}
			total += hdr.Size
			if total > maxManifestTotal {
				return nil, errors.New("归档超出清单扫描上限")
			}
			data, err := io.ReadAll(io.LimitReader(tr, maxManifestFile))
			if err != nil {
				return nil, err
			}
			sum := sha256.Sum256(data)
			entries = append(entries, SkillManifestEntry{
				Path: name, Size: hdr.Size, Mode: int64(hdr.Mode & 0o7777), Hash: hex.EncodeToString(sum[:]),
			})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return json.Marshal(entries)
}
