package antigravity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

const (
	cliCacheName = "cli-versions.json"
	cliCacheAge  = 24 * time.Hour
	maxCLISize   = 512 << 20
)

type cliIdentity struct {
	Path  string `json:"binary_path"`
	Hash  string `json:"binary_sha256"`
	Mtime int64  `json:"binary_mtime_unix"`
}

type cliVersion struct {
	Product string `json:"product"`
	Surface string `json:"surface"`
	cliIdentity
	Version     string    `json:"version"`
	CollectedAt time.Time `json:"collected_at"`
}

// RefreshCLIVersion only probes the login user's installation. Service discovery
// consumes the resulting evidence through readCLIVersion and never probes.
func RefreshCLIVersion(ctx context.Context) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return refreshCLIVersion(ctx, home, execpaths.Privileged(), probeCLI)
}

func refreshCLIVersion(ctx context.Context, home string, privileged bool, probe func(context.Context, string, string) string) error {
	if privileged {
		return errors.New("antigravity: CLI refresh requires the unprivileged login user")
	}
	current, err := os.UserHomeDir()
	if err != nil || !samePath(home, current) {
		return errors.New("antigravity: CLI refresh requires the current user's home")
	}
	for _, candidate := range userCLIPaths(home) {
		path, _ := execpaths.CanonicalFile(candidate.Path)
		if path == "" || !localPath(path) {
			continue
		}
		identity, err := cliFingerprint(ctx, path)
		if err != nil {
			return err
		}
		version := probe(ctx, home, path)
		if version == "" {
			return errors.New("antigravity: CLI version probe failed")
		}
		after, err := cliFingerprint(ctx, path)
		if err != nil || after != identity {
			return errors.New("antigravity: CLI binary changed during version collection")
		}
		return writeCLIVersion(home, cliVersion{
			Product: Product, Surface: "cli", cliIdentity: identity,
			Version: version, CollectedAt: time.Now().UTC(),
		})
	}
	return nil
}

func localPath(path string) bool {
	return filepath.IsAbs(path) && !strings.HasPrefix(path, `\\`) &&
		!strings.Contains(strings.TrimPrefix(path, filepath.VolumeName(path)), ":")
}

func cliFingerprint(ctx context.Context, path string) (cliIdentity, error) {
	if err := ctx.Err(); err != nil {
		return cliIdentity{}, err
	}
	if !localPath(path) {
		return cliIdentity{}, errors.New("antigravity: invalid CLI path")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return cliIdentity{}, err
	}
	defer root.Close()
	f, info, err := openCLIEvidence(root, filepath.Base(path), maxCLISize)
	if err != nil {
		return cliIdentity{}, err
	}
	defer f.Close()
	if runtime.GOOS == "windows" {
		var magic [2]byte
		if !strings.EqualFold(filepath.Ext(path), ".exe") {
			return cliIdentity{}, errors.New("antigravity: expected a Windows executable")
		}
		if _, err := f.ReadAt(magic[:], 0); err != nil || string(magic[:]) != "MZ" {
			return cliIdentity{}, errors.New("antigravity: invalid Windows executable header")
		}
	} else if info.Mode().Perm()&0111 == 0 {
		return cliIdentity{}, errors.New("antigravity: CLI is not executable")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(f, maxCLISize+1))
	after, statErr := root.Lstat(filepath.Base(path))
	if err != nil || statErr != nil || n != info.Size() || n > maxCLISize ||
		!os.SameFile(info, after) || after.Size() != n || !info.ModTime().Equal(after.ModTime()) {
		return cliIdentity{}, errors.New("antigravity: could not fingerprint a stable CLI binary")
	}
	return cliIdentity{Path: path, Hash: hex.EncodeToString(hash.Sum(nil)), Mtime: info.ModTime().Unix()}, nil
}

func openCLIEvidence(root *os.Root, path string, limit int64) (*os.File, os.FileInfo, error) {
	info, err := root.Lstat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, errors.New("antigravity: expected a bounded regular file")
	}
	f, err := root.OpenFile(path, os.O_RDONLY|nonblockRead, 0)
	if err != nil {
		return nil, nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() > limit {
		f.Close()
		return nil, nil, errors.New("antigravity: evidence changed during open")
	}
	return f, opened, nil
}

func readCLIVersion(ctx context.Context, home, path string, now time.Time) (string, string) {
	root, err := os.OpenRoot(home)
	if err != nil {
		return "", "user_helper_cache_unreadable"
	}
	defer root.Close()
	dir, err := root.Lstat(".axivow")
	if errors.Is(err, os.ErrNotExist) {
		return "", "user_helper_cache_missing"
	}
	if err != nil || !dir.IsDir() {
		return "", "user_helper_cache_unreadable"
	}
	const limit = 16 << 10
	f, info, err := openCLIEvidence(root, filepath.Join(".axivow", cliCacheName), limit)
	if errors.Is(err, os.ErrNotExist) {
		return "", "user_helper_cache_missing"
	}
	if err != nil {
		return "", "user_helper_cache_unreadable"
	}
	defer f.Close()
	if runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return "", "user_helper_cache_not_private"
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	var record cliVersion
	if err != nil || len(data) > limit || json.Unmarshal(data, &record) != nil ||
		record.Product != Product || record.Surface != "cli" || agentruntime.VersionText(record.Version) == "" {
		return "", "user_helper_cache_invalid"
	}
	if now.Before(record.CollectedAt) || now.Sub(record.CollectedAt) > cliCacheAge {
		return "", "user_helper_cache_expired"
	}
	if !localPath(record.Path) || filepath.Clean(record.Path) != record.Path || !samePath(path, record.Path) {
		return "", "user_helper_path_mismatch"
	}
	identity, err := cliFingerprint(ctx, path)
	if err != nil || identity.Hash != record.Hash || identity.Mtime != record.Mtime {
		return "", "user_helper_binary_mismatch"
	}
	return record.Version, ""
}

func writeCLIVersion(home string, record cliVersion) error {
	dir := filepath.Join(home, ".axivow")
	if err := os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return errors.New("antigravity: invalid user state directory")
	}
	file, err := os.CreateTemp(dir, ".cli-versions-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := platform.SecureCurrentUserFile(file.Name()); err != nil {
		return err
	}
	if err := json.NewEncoder(file).Encode(record); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(dir, cliCacheName))
}
