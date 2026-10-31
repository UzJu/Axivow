package assessment

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
)

// ScanArchive runs the static scanner over every regular file in a Skill
// tar.gz. It never executes archive contents.
func ScanArchive(contentHash string, archive []byte) ([]Finding, error) {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var findings []Finding
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return findings, err
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		name := path.Clean("/" + hdr.Name)[1:] // 去掉前导 /，禁止穿越
		if name == "" || name == "." {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, 4<<20))
		if err != nil {
			return findings, err
		}
		findings = append(findings, ScanFile(contentHash, name, data)...)
	}
	return findings, nil
}
