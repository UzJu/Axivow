package inventorywire

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

var ErrInvalidText = errors.New("inventory contains invalid text")

func ValidText(values ...string) bool {
	for _, value := range values {
		if strings.IndexByte(value, 0) >= 0 || !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

// MetadataJSON validates JSONB text as encoded by Go. Consume escaped
// backslashes so a literal string containing six ASCII characters is valid.
func MetadataJSON(metadata map[string]any) ([]byte, error) {
	data, err := json.Marshal(metadata)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(data); i++ {
		if data[i] == '\\' {
			if strings.HasPrefix(string(data[i:min(len(data), i+6)]), "\\u0000") {
				return nil, ErrInvalidText
			}
			i++
		}
	}
	return data, nil
}
