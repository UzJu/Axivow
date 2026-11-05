package conversation

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// ErrInvalidCursor marks an unparseable or malformed opaque cursor.
var ErrInvalidCursor = errors.New("conversation: invalid cursor")

const cursorSeparator = "|"

// EncodeCursor encodes an event timeline position (observed_at, sequence) as an
// opaque cursor. The cursor is the last event included in the page; the next
// page starts strictly after it.
func EncodeCursor(observedAt time.Time, sequence int64) string {
	raw := observedAt.UTC().Format(time.RFC3339Nano) + cursorSeparator + strconv.FormatInt(sequence, 10)
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor parses a cursor produced by EncodeCursor.
func DecodeCursor(cursor string) (time.Time, int64, error) {
	if cursor == "" {
		return time.Time{}, 0, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: base64", ErrInvalidCursor)
	}
	parts := strings.SplitN(string(decoded), cursorSeparator, 2)
	if len(parts) != 2 {
		return time.Time{}, 0, fmt.Errorf("%w: shape", ErrInvalidCursor)
	}
	observedAt, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("%w: timestamp", ErrInvalidCursor)
	}
	sequence, err := strconv.ParseInt(parts[1], 10, 64)
	if err != nil || sequence < 0 {
		return time.Time{}, 0, fmt.Errorf("%w: sequence", ErrInvalidCursor)
	}
	return observedAt, sequence, nil
}
