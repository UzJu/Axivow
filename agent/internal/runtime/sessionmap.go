package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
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
	dir := filepath.Join(baseDir, "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, sessionFileName(sessionID))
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
