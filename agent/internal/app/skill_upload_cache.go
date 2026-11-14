package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// maxFingerprintEntries bounds one Skill directory fingerprint walk. Larger
	// directories are never cached (see truncatedFingerprintPrefix): a partial
	// hash must not hide a real content change.
	maxFingerprintEntries = 2048
	// truncatedFingerprintPrefix marks a fingerprint that hit the entry cap.
	truncatedFingerprintPrefix = "truncated:"
	// skillCacheStateUploaded 表示该指纹对应的归档已被 Backend 确认。
	skillCacheStateUploaded = "uploaded"
	// skillCacheStateTooLarge 表示归档/Backend 已确认超过大小上限。
	skillCacheStateTooLarge = "too_large"
	// homeCacheState marks an aggregated per-home fingerprint entry.
	homeCacheState = "home"
	skillCacheKey  = "skill:"
	homeCacheKey   = "home:"
	// skillUploadCacheReadLimit 上限用于拒绝非本进程写出的超大缓存文件。
	skillUploadCacheReadLimit = 8 << 20
)

// skillUploadCache is the local "already confirmed" record for Skill archives.
// It reuses the schema owned by maintenance.go so the periodic cleaner and the
// discovery loop share one bounded file (skill-upload-cache.json).
type skillUploadCache struct {
	mu         sync.Mutex
	path       string
	maxEntries int
	entries    map[string]maintenanceSkillUploadEntry
	dirty      bool
	now        func() time.Time
}

// loadSkillUploadCache reads the bounded cache. A missing, oversized or corrupt
// file is an empty cache (the next Save rewrites it); only read errors return
// an error.
func loadSkillUploadCache(path string, maxEntries int) (*skillUploadCache, error) {
	c := &skillUploadCache{
		path:       path,
		maxEntries: maxEntries,
		entries:    map[string]maintenanceSkillUploadEntry{},
		now:        time.Now,
	}
	if path == "" {
		return c, nil
	}
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Size() > skillUploadCacheReadLimit {
		return c, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	var file maintenanceSkillUploadCacheFile
	if err := json.Unmarshal(data, &file); err != nil {
		return c, nil
	}
	now := c.now()
	for key, entry := range file.Entries {
		if entry.UpdatedAt.IsZero() {
			continue
		}
		if now.Sub(entry.UpdatedAt) <= maintenanceSkillUploadCacheTTL {
			c.entries[key] = entry
		}
	}
	return c, nil
}

// Lookup returns the cached entry only when its fingerprint still matches.
func (c *skillUploadCache) Lookup(key, fingerprint string) (maintenanceSkillUploadEntry, bool) {
	if c == nil {
		return maintenanceSkillUploadEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok || entry.Fingerprint != fingerprint {
		return maintenanceSkillUploadEntry{}, false
	}
	return entry, true
}

// Record stores a confirmed state. It must only be called after the archive was
// uploaded (or rejected as too large); failures are never recorded as success.
func (c *skillUploadCache) Record(key, fingerprint, archiveSHA, state string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = maintenanceSkillUploadEntry{
		Fingerprint:   fingerprint,
		ArchiveSHA256: archiveSHA,
		State:         state,
		UpdatedAt:     c.now(),
	}
	c.dirty = true
}

// Len reports the number of in-memory entries.
func (c *skillUploadCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// Save atomically persists the cache, evicting the oldest entries over the cap.
func (c *skillUploadCache) Save() error {
	if c == nil || c.path == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.dirty {
		return nil
	}
	if c.maxEntries > 0 && len(c.entries) > c.maxEntries {
		type ranked struct {
			key string
			at  time.Time
		}
		items := make([]ranked, 0, len(c.entries))
		for key, entry := range c.entries {
			items = append(items, ranked{key: key, at: entry.UpdatedAt})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].at.Equal(items[j].at) {
				return items[i].key < items[j].key
			}
			return items[i].at.Before(items[j].at)
		})
		kept := make(map[string]maintenanceSkillUploadEntry, c.maxEntries)
		for _, item := range items[len(items)-c.maxEntries:] {
			kept[item.key] = c.entries[item.key]
		}
		c.entries = kept
	}
	data, err := json.Marshal(maintenanceSkillUploadCacheFile{Entries: c.entries})
	if err != nil {
		return err
	}
	if err := writeFileAtomically(c.path, data, 0o600); err != nil {
		return err
	}
	c.dirty = false
	return nil
}

// skillDirFingerprint hashes the directory's relative file list, sizes and
// mtimes. It never reads file contents and stops after maxFingerprintEntries;
// a truncated result carries a prefix that callers must not cache.
func skillDirFingerprint(dir string) (string, error) {
	h := sha256.New()
	entries := 0
	truncated := false
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path == dir {
				return nil
			}
			switch d.Name() {
			case "node_modules", ".git", "cache":
				return filepath.SkipDir
			}
			return nil
		}
		entries++
		if entries > maxFingerprintEntries {
			truncated = true
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	if err != nil {
		return "", err
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if truncated {
		return truncatedFingerprintPrefix + sum, nil
	}
	return sum, nil
}

func isTruncatedFingerprint(fingerprint string) bool {
	return strings.HasPrefix(fingerprint, truncatedFingerprintPrefix)
}

// skillHomeFingerprint aggregates the per-skill fingerprints of one home. It is
// the "unchanged home" fast path: the same value means every cacheable skill
// directory under that home is unchanged.
func skillHomeFingerprint(home string, parts []string) string {
	sorted := append([]string(nil), parts...)
	sort.Strings(sorted)
	h := sha256.New()
	fmt.Fprintf(h, "home\x00%s\x00", filepath.Clean(home))
	for _, part := range sorted {
		fmt.Fprintf(h, "%s\n", part)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func skillAssetCacheKey(asset inventory.Asset) string {
	if asset.AssetID != "" {
		return skillCacheKey + asset.AgentProduct + "\x00" + asset.AssetID
	}
	return skillCacheKey + "path:" + shortHash(filepath.Dir(asset.SourcePath))
}

func skillHomeCacheKey(home string) string {
	return homeCacheKey + shortHash(filepath.Clean(home))
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:16])
}

// homeForPath returns the longest discovered home containing path, or "".
func homeForPath(path string, homes []string) string {
	path = filepath.Clean(path)
	best := ""
	for _, home := range homes {
		home = filepath.Clean(home)
		if path != home && !strings.HasPrefix(path, home+string(filepath.Separator)) {
			continue
		}
		if len(home) > len(best) {
			best = home
		}
	}
	return best
}

// isTerminalSkillState reports whether a cached state is a confirmed result.
func isTerminalSkillState(state string) bool {
	return state == skillCacheStateUploaded || state == skillCacheStateTooLarge
}

// applyCachedSkillEntry backfills an asset from a confirmed cache entry. It
// returns false for non-terminal states, which must be re-uploaded.
func applyCachedSkillEntry(asset *inventory.Asset, entry maintenanceSkillUploadEntry) bool {
	switch entry.State {
	case skillCacheStateUploaded:
		asset.ContentHash = entry.ArchiveSHA256
		asset.ContentState = skillCacheStateUploaded
		asset.Version = shortArchiveVersion(entry.ArchiveSHA256)
		return true
	case skillCacheStateTooLarge:
		markSkillTooLarge(asset)
		return true
	default:
		return false
	}
}

func markSkillTooLarge(asset *inventory.Asset) {
	asset.ContentHash = ""
	asset.ContentState = skillCacheStateTooLarge
	asset.Version = ""
}

func shortArchiveVersion(hash string) string {
	if len(hash) <= 12 {
		return hash
	}
	return hash[:12]
}
