package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// defaultSessionProduct 是历史记录缺少 product 字段时的兼容产品。旧版本只记录
// Claude Code 的 PID，因此没有产品维度的记录只能按 claude-code 解释。
const defaultSessionProduct = "claude-code"

// SessionPID maps a native session id to the product process that produced its
// hooks. The Kill Switch uses it to target one session without killing every
// process of that product on the endpoint. It is a local, user-owned
// observation, never a platform-authoritative identity.
type SessionPID struct {
	SessionID  string    `json:"session_id"`
	Product    string    `json:"product,omitempty"`
	PID        int       `json:"pid"`
	ObservedAt time.Time `json:"observed_at"`
}

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// RecordSessionPID writes <spool dir>/sessions/<hash>.json atomically (0600).
// product 为空时按 claude-code 记录，与历史记录语义一致。
func RecordSessionPID(spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
	}
	if product == "" {
		product = defaultSessionProduct
	}
	dir := filepath.Join(filepath.Dir(spoolPath), "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(SessionPID{SessionID: sessionID, Product: product, PID: pid, ObservedAt: time.Now().UTC()})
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
	if rec.Product == "" {
		rec.Product = defaultSessionProduct
	}
	return rec, nil
}
