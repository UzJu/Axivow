package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// sessionPIDLockFile serializes session-record read-modify-write transactions
// across processes (flock on Unix, LockFileEx on Windows). Enumeration runs
// outside this lock, so only short file operations are serialized; a single
// hidden lock file avoids leaving one lock file per historical session.
const sessionPIDLockFile = ".write.lock"

// withSessionPIDLock serializes the full read-modify-write transaction for one
// session across processes. A separate lock file avoids locking the record
// itself so atomic rename can replace it.
func withSessionPIDLock(spoolPath, sessionID string, fn func() error) error {
	dir := filepath.Join(filepath.Dir(spoolPath), "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(dir, sessionPIDLockFile), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := lockFile(lock); err != nil {
		_ = lock.Close()
		return err
	}
	defer func() {
		_ = unlockFile(lock)
		_ = lock.Close()
	}()
	return fn()
}

var sessionPIDWriteMu sync.Mutex

// writeSessionPID atomically writes one session record (0600). Callers hold the
// per-session inter-process lock; writes are also serialized in-process and
// retried briefly on transient replace failures (Windows can reject renaming
// over a record another process is reading).
func writeSessionPID(spoolPath string, rec SessionPID) error {
	if spoolPath == "" || rec.SessionID == "" || rec.PID <= 0 {
		return nil
	}
	dir := filepath.Join(filepath.Dir(spoolPath), "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o600)
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	sessionPIDWriteMu.Lock()
	defer sessionPIDWriteMu.Unlock()
	target := filepath.Join(dir, sessionFileName(rec.SessionID))
	if err := os.Rename(tmpName, target); err == nil {
		return nil
	} else {
		for attempt := 0; attempt < 20; attempt++ {
			time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
			if retryErr := os.Rename(tmpName, target); retryErr == nil {
				return nil
			}
		}
		return err
	}
}

func parseSessionPID(data []byte, sessionID string) (SessionPID, bool) {
	var rec SessionPID
	if json.Unmarshal(data, &rec) != nil || rec.SessionID == "" || rec.PID <= 0 ||
		(sessionID != "" && rec.SessionID != sessionID) {
		return rec, false
	}
	rec.Product = normalizeSessionProduct(rec.Product)
	if rec.HookPID == 0 && rec.ClientPID == 0 {
		switch rec.EffectivePIDKind() {
		case PIDKindClient:
			rec.ClientPID = rec.PID
		case PIDKindHook:
			rec.HookPID = rec.PID
		}
	}
	return rec, true
}

// ListSessionPIDs reads every readable session record in <baseDir>/sessions.
func ListSessionPIDs(baseDir string) []SessionPID {
	entries, err := os.ReadDir(filepath.Join(baseDir, "sessions"))
	if err != nil {
		return nil
	}
	records := make([]SessionPID, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(baseDir, "sessions", entry.Name()))
		if err != nil {
			continue
		}
		if rec, ok := parseSessionPID(data, ""); ok {
			records = append(records, rec)
		}
	}
	return records
}

type sessionDirItem struct {
	path string
	mod  time.Time
}

// CleanupSessionRecords 按 ObservedAt 删除过期或超出上限的会话记录；失败计数由调用方上报。
func CleanupSessionRecords(baseDir string, now time.Time, maxAge time.Duration, maxPerUser int) (removed, failed int) {
	if baseDir == "" {
		return 0, 0
	}
	dir := filepath.Join(baseDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, 0
		}
		return 0, 1
	}
	keep := make([]sessionDirItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, statErr := entry.Info()
		if statErr != nil {
			failed++
			continue
		}
		var rec SessionPID
		if data, readErr := os.ReadFile(path); readErr == nil &&
			json.Unmarshal(data, &rec) == nil && !rec.ObservedAt.IsZero() &&
			maxAge > 0 && now.Sub(rec.ObservedAt) > maxAge {
			if os.Remove(path) == nil {
				removed++
				continue
			}
			failed++
			continue
		}
		keep = append(keep, sessionDirItem{path: path, mod: info.ModTime()})
	}
	if maxPerUser <= 0 || len(keep) <= maxPerUser {
		return removed, failed
	}
	sort.Slice(keep, func(i, j int) bool {
		if keep[i].mod.Equal(keep[j].mod) {
			return keep[i].path < keep[j].path
		}
		return keep[i].mod.Before(keep[j].mod)
	})
	for _, it := range keep[:len(keep)-maxPerUser] {
		if os.Remove(it.path) == nil {
			removed++
		} else {
			failed++
		}
	}
	return removed, failed
}

// ListSessionPIDsWindow filters by mtime and parses at most maxFiles newest records.
func ListSessionPIDsWindow(baseDir string, now time.Time, window time.Duration, maxFiles int) []SessionPID {
	if baseDir == "" {
		return nil
	}
	dir := filepath.Join(baseDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	items := make([]sessionDirItem, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || (window > 0 && now.Sub(info.ModTime()) > window) {
			continue
		}
		items = append(items, sessionDirItem{path: filepath.Join(dir, entry.Name()), mod: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].mod.Equal(items[j].mod) {
			return items[i].path < items[j].path
		}
		return items[i].mod.After(items[j].mod)
	})
	if maxFiles > 0 && len(items) > maxFiles {
		items = items[:maxFiles]
	}
	records := make([]SessionPID, 0, len(items))
	for _, it := range items {
		data, readErr := os.ReadFile(it.path)
		if readErr != nil {
			continue
		}
		if rec, ok := parseSessionPID(data, ""); ok {
			records = append(records, rec)
		}
	}
	return records
}

// LoadSessionPID reads a session→PID record from one user's .axivow directory.
func LoadSessionPID(userDir, sessionID string) (SessionPID, error) {
	var rec SessionPID
	data, err := os.ReadFile(filepath.Join(userDir, "sessions", sessionFileName(sessionID)))
	if err != nil {
		return rec, err
	}
	if rec, ok := parseSessionPID(data, sessionID); ok {
		return rec, nil
	}
	if json.Unmarshal(data, &rec) == nil && rec.SessionID != sessionID {
		return rec, os.ErrNotExist
	}
	return rec, os.ErrInvalid
}
