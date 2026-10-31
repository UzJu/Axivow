package kilocode

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// maxEvidenceBytes bounds a single read. Files larger than this keep a hash of
// the prefix and are marked truncated; callers must report the scan incomplete.
const maxEvidenceBytes int64 = 8 << 20

var errNotRegular = errors.New("kilocode: 路径不是普通文件")
var errDanglingSymlink = errors.New("kilocode: 符号链接目标不存在")

type fileEvidence struct {
	size      int64
	hash      string
	symlink   bool
	data      []byte
	truncated bool
}

// readEvidence opens the file once, reads at most maxEvidenceBytes+1 bytes,
// hashes that prefix and (when requested) keeps the bytes for strict JSON
// parsing. It never re-opens the file, avoiding TOCTOU between hash and parse.
func readEvidence(path string, wantData bool) (fileEvidence, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return fileEvidence{}, err
	}
	symlink := info.Mode()&os.ModeSymlink != 0
	if symlink {
		target, statErr := os.Stat(path)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return fileEvidence{symlink: true}, errDanglingSymlink
			}
			return fileEvidence{symlink: true}, statErr
		}
		info = target
	}
	if !info.Mode().IsRegular() {
		return fileEvidence{symlink: symlink}, errNotRegular
	}
	file, err := os.Open(path)
	if err != nil {
		return fileEvidence{symlink: symlink}, err
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxEvidenceBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return fileEvidence{symlink: symlink}, readErr
	}
	if closeErr != nil {
		return fileEvidence{symlink: symlink}, closeErr
	}

	evidence := fileEvidence{
		size:    int64(len(data)),
		symlink: symlink,
	}
	if int64(len(data)) > maxEvidenceBytes {
		data = data[:maxEvidenceBytes]
		evidence.truncated = true
		if info.Size() > evidence.size {
			evidence.size = info.Size()
		}
	}
	sum := sha256.Sum256(data)
	evidence.hash = hex.EncodeToString(sum[:])
	if wantData && !evidence.truncated {
		evidence.data = data
	}
	return evidence, nil
}
