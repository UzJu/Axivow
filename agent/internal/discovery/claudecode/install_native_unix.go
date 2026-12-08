//go:build linux || darwin

package claudecode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/inventory"
	"golang.org/x/sys/unix"
)

var nativeReleaseName = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

func discoverNativeClaude(ctx context.Context, home, scope string) ([]inventory.Asset, bool) {
	if !filepath.IsAbs(home) {
		return nil, true
	}
	canonicalHome, err := filepath.EvalSymlinks(home)
	if err != nil {
		return nil, os.IsNotExist(err)
	}
	dir, err := filepath.EvalSymlinks(filepath.Join(home, ".local", "share", "claude", "versions"))
	if err != nil {
		return nil, os.IsNotExist(err)
	}
	rel, err := filepath.Rel(canonicalHome, dir)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, false
	}
	homeRoot, err := os.OpenRoot(canonicalHome)
	if err != nil {
		return nil, false
	}
	defer homeRoot.Close()
	store, err := homeRoot.OpenRoot(rel)
	if err != nil {
		return nil, false
	}
	defer store.Close()
	entries, err := fs.ReadDir(store.FS(), ".")
	if err != nil {
		return nil, false
	}
	var assets []inventory.Asset
	complete := true
	for _, entry := range entries {
		if ctx.Err() != nil {
			return assets, false
		}
		if !nativeReleaseName.MatchString(entry.Name()) || entry.IsDir() {
			continue
		}
		path, digest, size, err := nativeClaudeFile(ctx, store, filepath.Join(dir, entry.Name()))
		if err != nil {
			complete = false
			continue
		}
		// The layout supplies a lookup hint; only the backend can confirm identity
		// and version from the digest and vendor signature.
		a := newAgentAsset(scope, "claude:native:"+path+":"+entry.Name())
		a.SourcePath = path
		a.Metadata = map[string]any{
			"surface": "cli", "canonical_install_path": path, "install_path": path,
			"identity_source":            "unverified-claude-native-layout",
			"claude_native_release_hint": entry.Name(), "claude_native_sha256": digest, "claude_native_size": size,
		}
		assets = append(assets, a)
	}
	return assets, complete
}

const maxNativeClaudeSize = 1 << 30

func nativeClaudeFile(ctx context.Context, store *os.Root, path string) (canonical, digest string, size int64, err error) {
	canonical, err = filepath.EvalSymlinks(path)
	if err != nil {
		return
	}
	// A service scanning another user must not hash an arbitrary symlink target.
	if filepath.Dir(canonical) != filepath.Dir(path) {
		return "", "", 0, os.ErrInvalid
	}
	name := filepath.Base(canonical)
	before, err := store.Lstat(name)
	if err != nil {
		return "", "", 0, err
	}
	if !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > maxNativeClaudeSize {
		return "", "", 0, os.ErrInvalid
	}
	f, err := store.OpenFile(name, os.O_RDONLY|unix.O_NONBLOCK, 0)
	if err != nil {
		return "", "", 0, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !sameClaudeFile(before, opened) {
		return "", "", 0, os.ErrInvalid
	}
	h := sha256.New()
	size, err = io.Copy(h, io.LimitReader(claudeHashReader{ctx, f}, before.Size()+1))
	if err != nil {
		return "", "", 0, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != resolved || size != before.Size() {
		return "", "", 0, os.ErrInvalid
	}
	after, err := os.Lstat(resolved)
	if err != nil || !sameClaudeFile(before, after) {
		return "", "", 0, os.ErrInvalid
	}
	return canonical, hex.EncodeToString(h.Sum(nil)), size, nil
}

func sameClaudeFile(before, after os.FileInfo) bool {
	return after.Mode().IsRegular() && os.SameFile(before, after) && before.ModTime().Equal(after.ModTime()) && before.Size() == after.Size()
}

type claudeHashReader struct {
	ctx context.Context
	r   io.Reader
}

func (r claudeHashReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}
