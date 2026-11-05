package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// The command journal makes control commands idempotent across retries and
// restarts. It is keyed by (command_id, nonce) and stores the ActionResult that
// was reported, so a duplicate returns the historical result instead of
// executing a second time.
const (
	commandJournalFileName   = "command-journal.json"
	commandJournalVersion    = 1
	commandJournalTTL        = 7 * 24 * time.Hour
	commandJournalMaxEntries = 1000
	commandJournalDirMode    = 0o700
	commandJournalFileMode   = 0o600
)

// commandJournalMu serializes the read-modify-write cycle for journal files in
// this process. Commands are low-frequency; a single lock keeps concurrent
// control streams from losing entries.
var commandJournalMu sync.Mutex

// commandJournalFile is the on-disk document. Entries are kept oldest-first so
// pruning can drop from the front.
type commandJournalFile struct {
	Version int                   `json:"version"`
	Entries []commandJournalEntry `json:"entries"`
}

// commandJournalEntry records one authenticated command result. Result is the
// protojson encoding of the full ActionResult so a replay returns exactly what
// was reported, including evidence.
type commandJournalEntry struct {
	CommandID  string          `json:"command_id"`
	Nonce      string          `json:"nonce"`
	ReceivedAt time.Time       `json:"received_at"`
	Status     string          `json:"status"`
	Reason     string          `json:"reason"`
	Result     json.RawMessage `json:"result"`
}

// commandJournal persists results under the Agent identity directory.
type commandJournal struct {
	path       string
	ttl        time.Duration
	maxEntries int
}

func newCommandJournal(path string) *commandJournal {
	return &commandJournal{
		path:       path,
		ttl:        commandJournalTTL,
		maxEntries: commandJournalMaxEntries,
	}
}

// commandJournal resolves the journal path from the identity directory. An
// unconfigured identity directory is an error: without a persistent journal the
// Agent cannot guarantee replay protection, so the caller fails closed.
func (a *App) commandJournal() (*commandJournal, error) {
	dir := strings.TrimSpace(a.config.IdentityDirPath())
	if dir == "" {
		return nil, errors.New("未配置身份目录")
	}
	return newCommandJournal(filepath.Join(dir, commandJournalFileName)), nil
}

// lookup returns the recorded result for (commandID, nonce). A damaged or
// unreadable journal returns an error so the caller rejects the command instead
// of silently resetting and re-executing it.
func (j *commandJournal) lookup(commandID, nonce string) (*agentv1.ActionResult, bool, error) {
	if j == nil {
		return nil, false, errors.New("命令日志未初始化")
	}
	commandJournalMu.Lock()
	defer commandJournalMu.Unlock()

	file, err := j.loadLocked(time.Now().UTC())
	if err != nil {
		return nil, false, err
	}
	for i := range file.Entries {
		entry := &file.Entries[i]
		if entry.CommandID != commandID || entry.Nonce != nonce {
			continue
		}
		var result agentv1.ActionResult
		if err := protojson.Unmarshal(entry.Result, &result); err != nil {
			return nil, false, fmt.Errorf("命令日志条目 %s 损坏: %w", commandID, err)
		}
		return &result, true, nil
	}
	return nil, false, nil
}

// record appends (or replaces) the result for (commandID, nonce) and persists
// the journal atomically. A corrupt existing journal is never overwritten.
func (j *commandJournal) record(commandID, nonce string, result *agentv1.ActionResult) error {
	if j == nil {
		return errors.New("命令日志未初始化")
	}
	if result == nil {
		return errors.New("命令结果为空")
	}
	commandJournalMu.Lock()
	defer commandJournalMu.Unlock()

	now := time.Now().UTC()
	file, err := j.loadLocked(now)
	if err != nil {
		return err
	}
	data, err := protojson.Marshal(result)
	if err != nil {
		return fmt.Errorf("序列化命令结果: %w", err)
	}
	entry := commandJournalEntry{
		CommandID:  commandID,
		Nonce:      nonce,
		ReceivedAt: now,
		Status:     result.Status.String(),
		Reason:     result.Reason,
		Result:     data,
	}
	replaced := false
	for i := range file.Entries {
		if file.Entries[i].CommandID == commandID && file.Entries[i].Nonce == nonce {
			// Keep the first receipt time so TTL measures from first execution.
			entry.ReceivedAt = file.Entries[i].ReceivedAt
			file.Entries[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		file.Entries = append(file.Entries, entry)
	}
	file.Entries = j.prune(file.Entries, now)
	return j.saveLocked(file)
}

// loadLocked reads and validates the journal. Missing files are an empty
// journal; malformed content is an error so commands fail closed.
func (j *commandJournal) loadLocked(now time.Time) (*commandJournalFile, error) {
	data, err := os.ReadFile(j.path)
	if errors.Is(err, os.ErrNotExist) {
		return &commandJournalFile{Version: commandJournalVersion}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("读取命令日志: %w", err)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("命令日志为空")
	}
	var file commandJournalFile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("命令日志损坏: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("命令日志损坏: 存在多余内容")
	}
	if file.Version != commandJournalVersion {
		return nil, fmt.Errorf("不支持的命令日志版本 %d", file.Version)
	}
	for i := range file.Entries {
		entry := &file.Entries[i]
		if strings.TrimSpace(entry.CommandID) == "" {
			return nil, errors.New("命令日志条目缺少 command_id")
		}
		if entry.ReceivedAt.IsZero() {
			return nil, fmt.Errorf("命令日志条目 %s 缺少 received_at", entry.CommandID)
		}
		if len(entry.Result) == 0 {
			return nil, fmt.Errorf("命令日志条目 %s 缺少结果", entry.CommandID)
		}
		var result agentv1.ActionResult
		if err := protojson.Unmarshal(entry.Result, &result); err != nil {
			return nil, fmt.Errorf("命令日志条目 %s 损坏: %w", entry.CommandID, err)
		}
	}
	file.Entries = j.prune(file.Entries, now)
	return &file, nil
}

// prune drops entries older than the TTL and keeps only the newest maxEntries.
func (j *commandJournal) prune(entries []commandJournalEntry, now time.Time) []commandJournalEntry {
	kept := make([]commandJournalEntry, 0, len(entries))
	for _, entry := range entries {
		if now.Sub(entry.ReceivedAt) > j.ttl {
			continue
		}
		kept = append(kept, entry)
	}
	if j.maxEntries > 0 && len(kept) > j.maxEntries {
		sort.SliceStable(kept, func(a, b int) bool {
			return kept[a].ReceivedAt.Before(kept[b].ReceivedAt)
		})
		kept = kept[len(kept)-j.maxEntries:]
	}
	return kept
}

// saveLocked atomically replaces the journal file with 0600 permissions.
func (j *commandJournal) saveLocked(file *commandJournalFile) error {
	data, err := json.Marshal(file)
	if err != nil {
		return fmt.Errorf("序列化命令日志: %w", err)
	}
	dir := filepath.Dir(j.path)
	if err := os.MkdirAll(dir, commandJournalDirMode); err != nil {
		return fmt.Errorf("创建命令日志目录: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".command-journal-*")
	if err != nil {
		return fmt.Errorf("创建命令日志临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(commandJournalFileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, j.path); err != nil {
		return fmt.Errorf("替换命令日志: %w", err)
	}
	return nil
}
