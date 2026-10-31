package runtime

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// SessionPID maps a native session id to the AI Agent process that produced its
// hooks. The Kill Switch uses it to target one session without killing every
// process of that product on the endpoint. It is a local, user-owned
// observation, never a platform-authoritative identity.
type SessionPID struct {
	SessionID string `json:"session_id"`
	// Product is the adapter product ID that wrote the record. Records written
	// before product-aware sessions carry no value and are treated as
	// claude-code by readers.
	Product    string    `json:"product,omitempty"`
	PID        int       `json:"pid"`
	ObservedAt time.Time `json:"observed_at"`
}

func sessionFileName(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:8]) + ".json"
}

// RecordSessionPID writes <spool dir>/sessions/<hash>.json atomically (0600).
func RecordSessionPID(spoolPath, sessionID, product string, pid int) error {
	if spoolPath == "" || sessionID == "" || pid <= 0 {
		return nil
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
