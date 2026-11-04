package runtime

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// SSE 续传游标。它只描述“已经看到哪一条”，不携带正文；组织边界始终来自
// 认证主体，游标里的 session 必须与请求的 Session 一致。
//
// 排序键是 (observed_at, sequence, runtime_events.id)：observed_at + sequence
// 可能重复（不同安装的 sequence 独立），最后用数据库主键做稳定全序。主键只
// 用于排序，从不冒充原生 event_id。
const (
	SessionCursorVersion = 1
	maxCursorLength      = 512
)

// SessionCursor is one position in a session's stable event order.
type SessionCursor struct {
	Version int   `json:"v"`
	Session string `json:"s"`
	At      int64 `json:"t"` // observed_at, unix nanoseconds
	Seq     int64 `json:"q"`
	ID      string `json:"i"` // runtime_events.id
}

// ErrInvalidCursor reports a malformed, foreign-session or out-of-range cursor.
var ErrInvalidCursor = errors.New("无效的会话游标")

// ErrCursorExpired reports a well-formed cursor whose anchor row no longer
// exists (retention cleanup). Callers must fall back to a full re-query instead
// of silently continuing.
var ErrCursorExpired = errors.New("会话游标锚点已清理")

// EncodeSessionCursor serializes a cursor into a bounded base64url token.
func EncodeSessionCursor(sessionID string, observedAt time.Time, sequence int64, storageID string) (string, error) {
	if sessionID == "" || !validStorageID(storageID) || sequence < 0 {
		return "", ErrInvalidCursor
	}
	payload, err := json.Marshal(SessionCursor{
		Version: SessionCursorVersion,
		Session: sessionID,
		At:      observedAt.UTC().UnixNano(),
		Seq:     sequence,
		ID:      storageID,
	})
	if err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(payload)
	if len(token) > maxCursorLength {
		return "", ErrInvalidCursor
	}
	return token, nil
}

// DecodeSessionCursor parses a token and enforces the requested Session.
func DecodeSessionCursor(token, sessionID string) (SessionCursor, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > maxCursorLength {
		return SessionCursor{}, ErrInvalidCursor
	}
	payload, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return SessionCursor{}, ErrInvalidCursor
	}
	var cursor SessionCursor
	if err := json.Unmarshal(payload, &cursor); err != nil {
		return SessionCursor{}, ErrInvalidCursor
	}
	if cursor.Version != SessionCursorVersion || cursor.Session == "" || cursor.Session != sessionID {
		return SessionCursor{}, ErrInvalidCursor
	}
	if cursor.At < 0 || cursor.Seq < 0 || !validStorageID(cursor.ID) {
		return SessionCursor{}, ErrInvalidCursor
	}
	return cursor, nil
}

// validStorageID checks the runtime_events primary key shape. The value is
// cast to uuid in SQL; rejecting other shapes here keeps a forged cursor from
// turning into a query error.
func validStorageID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return false
			}
		default:
			if !(r >= '0' && r <= '9') && !(r >= 'a' && r <= 'f') && !(r >= 'A' && r <= 'F') {
				return false
			}
		}
	}
	return true
}

// Time returns the cursor timestamp.
func (c SessionCursor) Time() time.Time {
	return time.Unix(0, c.At).UTC()
}
