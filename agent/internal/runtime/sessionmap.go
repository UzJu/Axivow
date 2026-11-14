package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/probefactory"
)

// 产品标识与 session PID 记录一起保存。Task 8 之前写入的记录没有 Product
// 字段，按 claude-code 兼容读取。
const (
	ProductClaudeCode = "claude-code"
	ProductCodex      = "codex"
	ProductCursor     = "cursor"
	ProductQoder      = "qoder"
	ProductQoderCN    = "qoder-cn"
	ProductHermes     = "hermes"
)

// DefaultSessionProduct is the product assumed for session records written
// before SessionPID carried a product. Claude Code was the only adapter then,
// so those legacy records stay killable without being rewritten.
const DefaultSessionProduct = ProductClaudeCode

// PIDKind 描述记录指向的进程类型。
const (
	// PIDKindHook 是观察到该会话事件的短命 hook 进程。
	PIDKindHook = "hook"
	// PIDKindClient 是已解析出的长驻客户端进程。
	PIDKindClient = "client"
)

// SessionPID maps a native session id to a process that produced its hooks. The
// Kill Switch uses it to target one AI client without killing every product
// process on the endpoint: it walks PPID from the recorded hook process to the
// owning client. It is a local, user-owned observation, never a
// platform-authoritative identity.
type SessionPID struct {
	SessionID string `json:"session_id"`
	// Product is the adapter product ID that wrote the record. Records written
	// before product-aware sessions carry no value and are treated as
	// claude-code by readers.
	Product    string    `json:"product,omitempty"`
	PID        int       `json:"pid"`
	PIDKind    string    `json:"pid_kind,omitempty"`
	ObservedAt time.Time `json:"observed_at"`
	// LastResolveFailedAt is set when the hook-time PPID walk found no product
	// client. It suppresses repeated process-table scans for the same session
	// and product until it falls outside SessionPIDMaxAge.
	LastResolveFailedAt *time.Time `json:"last_resolve_failed_at,omitempty"`
}

// EffectiveProduct returns the product recorded with the observation, falling
// back to Claude Code for records written before products were tracked.
func (r SessionPID) EffectiveProduct() string {
	if product := strings.TrimSpace(r.Product); product != "" {
		return product
	}
	return ProductClaudeCode
}

// EffectivePIDKind returns the recorded PID kind, defaulting to hook for
// records written before PID kinds were tracked.
func (r SessionPID) EffectivePIDKind() string {
	if kind := strings.TrimSpace(r.PIDKind); kind != "" {
		return kind
	}
	return PIDKindHook
}

// SessionPIDMaxAge bounds how long a session PID observation stays usable for
// a Kill Switch termination.
const SessionPIDMaxAge = 10 * time.Minute

// SessionPIDMaxDepth bounds the PPID walk from a recorded hook process.
const SessionPIDMaxDepth = 8

// enumerateSessionProcesses is replaced in tests with a synthetic process table
// so unit tests never enumerate real processes. It returns an error when this
// build target has no OS probe.
var enumerateSessionProcesses = func() ([]platform.Process, error) {
	probe := probefactory.New()
	if probe == nil {
		return nil, platform.ErrUnsupported
	}
	return probe.EnumerateProcesses(context.Background())
}

// normalizeSessionProduct keeps empty or whitespace-only products on the
// Claude Code compatibility path instead of producing a record no matcher can
// resolve.
func normalizeSessionProduct(product string) string {
	if strings.TrimSpace(product) == "" {
		return DefaultSessionProduct
	}
	return product
}

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// RecordSessionPID writes <spool dir>/sessions/<hash>.json atomically (0600).
// product names the AI product that produced the hook and kind says whether pid
// is the hook process itself or an already resolved client process.
//
// Hooks are short-lived, so a hook record written with kind hook is resolved at
// write time: the process table is walked from pid towards its ancestors and,
// when a product client is found, the client PID is stored with kind client.
// That keeps the Kill Switch usable after the hook process has exited. When a
// fresh client record already exists for the same product, no enumeration
// happens at all.
func RecordSessionPID(spoolPath, sessionID, product string, pid int, kind string) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	rec := SessionPID{
		SessionID:  sessionID,
		Product:    product,
		PID:        pid,
		PIDKind:    kind,
		ObservedAt: time.Now().UTC(),
	}
	rec.Product = rec.EffectiveProduct()
	rec.PIDKind = rec.EffectivePIDKind()
	baseDir := filepath.Dir(spoolPath)
	if rec.PIDKind == PIDKindHook {
		existing, existingErr := LoadSessionPID(baseDir, sessionID)
		if existingErr == nil && existing.EffectiveProduct() == rec.Product {
			if existing.EffectivePIDKind() == PIDKindClient && time.Since(existing.ObservedAt) <= SessionPIDMaxAge {
				// 已有新鲜的客户端记录：同一会话的后续事件不再扫描进程表。
				return nil
			}
			// 负缓存：近期解析失败过就不再重复扫描；Hook 预算只有 1–3 秒，
			// 每次事件跑一遍进程表会挤占客户端的同步决策时间。
			if existing.LastResolveFailedAt != nil && time.Since(*existing.LastResolveFailedAt) <= SessionPIDMaxAge {
				return nil
			}
		}
		if procs, err := enumerateSessionProcesses(); err == nil {
			if client, ok := ResolveProductProcess(procs, pid, rec.Product, SessionPIDMaxDepth); ok && client.PID > 0 {
				rec.PID = client.PID
				rec.PIDKind = PIDKindClient
			}
		}
		if rec.PIDKind == PIDKindHook {
			failedAt := time.Now().UTC()
			rec.LastResolveFailedAt = &failedAt
		}
	}
	return writeSessionPID(spoolPath, rec)
}

// RecordHookSessionPID records the hook process for a session without walking
// the process table. It is O(1) so the short-lived Hook process never spends
// its synchronous decision budget enumerating processes. The helper resolves
// the owning client in the background after it has answered.
func RecordHookSessionPID(spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	rec := SessionPID{
		SessionID:  sessionID,
		Product:    normalizeSessionProduct(product),
		PID:        pid,
		PIDKind:    PIDKindHook,
		ObservedAt: time.Now().UTC(),
	}
	return writeSessionPID(spoolPath, rec)
}

// ResolveSessionClientPID walks the process table from the recorded hook PID to
// the owning AI client. Callers use it off the synchronous decision path.
func ResolveSessionClientPID(spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContext(context.Background(), spoolPath, sessionID, product)
}

// ResolveSessionClientPIDContext is ResolveSessionClientPID bounded by ctx. A
// canceled context aborts without rewriting the session record.
func ResolveSessionClientPIDContext(ctx context.Context, spoolPath, sessionID, product string) error {
	return ResolveSessionClientPIDContextFrom(ctx, spoolPath, sessionID, product, 0)
}

// ResolveSessionClientPIDContextFrom walks the process table from an explicit
// hook PID. The helper captures that PID before an adapter rewrites the record
// with its own process, so the walk still starts from the real hook process.
func ResolveSessionClientPIDContextFrom(ctx context.Context, spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	baseDir := filepath.Dir(spoolPath)
	rec := SessionPID{SessionID: sessionID, Product: normalizeSessionProduct(product), ObservedAt: time.Now().UTC()}
	if pid > 0 {
		rec.PID = pid
		rec.PIDKind = PIDKindHook
	} else if existing, err := LoadSessionPID(baseDir, sessionID); err == nil {
		if existing.EffectivePIDKind() == PIDKindClient && time.Since(existing.ObservedAt) <= SessionPIDMaxAge {
			return nil
		}
		if existing.LastResolveFailedAt != nil && time.Since(*existing.LastResolveFailedAt) <= SessionPIDMaxAge {
			return nil
		}
		rec.PID = existing.PID
		rec.PIDKind = existing.EffectivePIDKind()
	}
	if rec.PID <= 0 {
		return nil
	}
	procs, enumErr := enumerateSessionProcesses()
	if err := ctx.Err(); err != nil {
		return err
	}
	if enumErr == nil {
		if client, ok := ResolveProductProcess(procs, rec.PID, rec.Product, SessionPIDMaxDepth); ok && client.PID > 0 {
			rec.PID = client.PID
			rec.PIDKind = PIDKindClient
		}
	}
	if rec.PIDKind == PIDKindHook {
		failedAt := time.Now().UTC()
		rec.LastResolveFailedAt = &failedAt
	}
	return writeSessionPID(spoolPath, rec)
}

// writeSessionPID atomically writes one session record (0600).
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
	path := filepath.Join(dir, sessionFileName(rec.SessionID))
	tmp, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ListSessionPIDs reads every readable session record in <baseDir>/sessions.
// It is used for weak OS-evidence association (client PID + observation time
// window) and never returns an error: unreadable, malformed and mismatched
// records are skipped. Records are local observations, not authoritative
// identity.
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
		var rec SessionPID
		if err := json.Unmarshal(data, &rec); err != nil {
			continue
		}
		if rec.SessionID == "" || rec.PID <= 0 {
			continue
		}
		rec.Product = normalizeSessionProduct(rec.Product)
		records = append(records, rec)
	}
	return records
}

// CleanupSessionRecords 删除超过 maxAge（按 ObservedAt）或超出 maxPerUser
// 的会话记录。清理顺序：先删过期记录；仍超限时按文件 mtime 从旧到新删除，
// 即保留最近写入的记录（LRU）。无法读取/删除的条目计入 failed，由调用方
// 上报覆盖缺口，绝不静默当作清理成功。
//
// 目录不存在或 sessions 子目录缺失不算失败；其他 ReadDir 错误按一次失败
// 返回，让维护循环能够观测到权限/IO 问题。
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
	type item struct {
		path string
		mod  time.Time
	}
	keep := make([]item, 0, len(entries))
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
		if data, readErr := os.ReadFile(path); readErr == nil {
			if json.Unmarshal(data, &rec) == nil && !rec.ObservedAt.IsZero() && maxAge > 0 && now.Sub(rec.ObservedAt) > maxAge {
				if os.Remove(path) == nil {
					removed++
					continue
				}
				failed++
				continue
			}
		}
		keep = append(keep, item{path: path, mod: info.ModTime()})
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

// ListSessionPIDsWindow 先 stat 按 mtime 过滤掉早于 window 的文件，再按
// mtime 从新到旧最多读取 maxFiles 个，避免每 5 秒对每用户目录做全量
// ReadFile+Unmarshal。记录内容仍按 SessionID/PID 校验，损坏条目跳过。
//
// window <= 0 表示不按时间过滤；maxFiles <= 0 表示不限制读取数量。
func ListSessionPIDsWindow(baseDir string, now time.Time, window time.Duration, maxFiles int) []SessionPID {
	if baseDir == "" {
		return nil
	}
	dir := filepath.Join(baseDir, "sessions")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	type item struct {
		name string
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil {
			continue
		}
		if window > 0 && now.Sub(info.ModTime()) > window {
			// 只 stat 不读取：过期记录由 CleanupSessionRecords 删除。
			continue
		}
		items = append(items, item{name: entry.Name(), mod: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].mod.Equal(items[j].mod) {
			return items[i].name < items[j].name
		}
		return items[i].mod.After(items[j].mod)
	})
	if maxFiles > 0 && len(items) > maxFiles {
		items = items[:maxFiles]
	}
	records := make([]SessionPID, 0, len(items))
	for _, it := range items {
		data, readErr := os.ReadFile(filepath.Join(dir, it.name))
		if readErr != nil {
			continue
		}
		var rec SessionPID
		if json.Unmarshal(data, &rec) != nil || rec.SessionID == "" || rec.PID <= 0 {
			continue
		}
		rec.Product = normalizeSessionProduct(rec.Product)
		records = append(records, rec)
	}
	return records
}

// LoadSessionPID reads a session→PID record from one user's .axivow directory.
// 历史记录没有 product 字段时按 claude-code 解释，不视为未知产品。
func LoadSessionPID(userDir, sessionID string) (SessionPID, error) {
	var rec SessionPID
	data, err := os.ReadFile(filepath.Join(userDir, "sessions", sessionFileName(sessionID)))
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		return rec, err
	}
	if rec.SessionID != sessionID {
		return rec, os.ErrNotExist
	}
	// 兼容历史记录：没有 product 的记录由 Claude Code adapter 写入。
	rec.Product = normalizeSessionProduct(rec.Product)
	return rec, nil
}
