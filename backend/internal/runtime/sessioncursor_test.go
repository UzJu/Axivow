package runtime

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestSessionCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 11, 3, 10, 0, 0, 123456789, time.UTC)
	token, err := EncodeSessionCursor("session-1", at, 42, "00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatalf("EncodeSessionCursor: %v", err)
	}
	if len(token) > maxCursorLength {
		t.Fatalf("token too long: %d", len(token))
	}
	cursor, err := DecodeSessionCursor(token, "session-1")
	if err != nil {
		t.Fatalf("DecodeSessionCursor: %v", err)
	}
	if cursor.Seq != 42 || !cursor.Time().Equal(at) || cursor.ID == "" {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestSessionCursorRejectsForeignOrMalformed(t *testing.T) {
	token, err := EncodeSessionCursor("session-1", time.Now(), 1, "00000000-0000-4000-8000-000000000002")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeSessionCursor(token, "session-2"); err != ErrInvalidCursor {
		t.Fatalf("foreign session err = %v", err)
	}
	for _, bad := range []string{"", "not-base64!", strings.Repeat("a", maxCursorLength+1)} {
		if _, err := DecodeSessionCursor(bad, "session-1"); err != ErrInvalidCursor {
			t.Fatalf("decode(%q) err = %v", bad, err)
		}
	}
	// 版本不符同样拒绝。
	raw := base64.RawURLEncoding.EncodeToString([]byte(`{"v":9,"s":"session-1","t":1,"q":1,"i":"x"}`))
	if _, err := DecodeSessionCursor(raw, "session-1"); err != ErrInvalidCursor {
		t.Fatalf("version mismatch err = %v", err)
	}
}

func TestSessionCursorRequiresIdentity(t *testing.T) {
	if _, err := EncodeSessionCursor("", time.Now(), 1, "00000000-0000-4000-8000-000000000002"); err != ErrInvalidCursor {
		t.Fatalf("empty session err = %v", err)
	}
	if _, err := EncodeSessionCursor("s", time.Now(), 1, ""); err != ErrInvalidCursor {
		t.Fatalf("empty id err = %v", err)
	}
	if _, err := EncodeSessionCursor("s", time.Now(), -1, "00000000-0000-4000-8000-000000000002"); err != ErrInvalidCursor {
		t.Fatalf("negative sequence err = %v", err)
	}
}
