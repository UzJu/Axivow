package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// 产品标识与 session PID 记录一起保存。Task 8 之前写入的记录没有 Product
// 字段，按 claude-code 兼容读取。
const (
	ProductClaudeCode = "claude-code"
	ProductCodex      = "codex"
	ProductQoder      = "qoder"
	ProductQoderCN    = "qoder-cn"
)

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

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// RecordSessionPID writes <spool dir>/sessions/<hash>.json atomically (0600).
// product names the AI product that produced the hook and kind says whether pid
// is the hook process itself or an already resolved client process.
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
	dir := filepath.Join(filepath.Dir(spoolPath), "sessions")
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

// LoadSessionPID reads a session→PID record from one user's .axivow directory.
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
	return rec, nil
}
