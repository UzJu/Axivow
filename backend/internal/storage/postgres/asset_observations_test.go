package postgres

import (
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestObservationCursorRoundTrip(t *testing.T) {
	want := observationCursor{
		LastSeenAt: time.Date(2026, 11, 15, 10, 20, 30, 123456789, time.UTC),
		ID:         "11111111-2222-3333-4444-555555555555",
	}
	token := encodeObservationCursor(want)
	got, err := decodeObservationCursor(token)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !got.LastSeenAt.Equal(want.LastSeenAt) {
		t.Fatalf("last_seen = %v, 期望 %v", got.LastSeenAt, want.LastSeenAt)
	}
	if got.ID != want.ID {
		t.Fatalf("id = %q, 期望 %q", got.ID, want.ID)
	}
}

func TestObservationCursorRejectsMalformedTokens(t *testing.T) {
	encode := func(raw string) string {
		return base64.RawURLEncoding.EncodeToString([]byte(raw))
	}
	cases := map[string]string{
		"非 base64": "!!!not-base64!!!",
		"缺少分隔符":    encode("2026-11-15T10:20:30Z"),
		"时间非法":     encode("yesterday|11111111-2222-3333-4444-555555555555"),
		"id 非法":    encode("2026-11-15T10:20:30Z|not-a-uuid"),
		"id 为空":    encode("2026-11-15T10:20:30Z|"),
	}
	for name, token := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := decodeObservationCursor(token)
			if !errors.Is(err, inventory.ErrInvalidCursor) {
				t.Fatalf("err = %v, 期望 ErrInvalidCursor", err)
			}
		})
	}
}
