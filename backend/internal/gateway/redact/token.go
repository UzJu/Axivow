// Package redact provides deterministic session-scoped placeholder tokens.
package redact

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type Tokenizer struct {
	master []byte
}

func NewTokenizer(master []byte) *Tokenizer { return &Tokenizer{master: master} }

func (t *Tokenizer) sessionKey(sessionID string) []byte {
	mac := hmac.New(sha256.New, t.master)
	mac.Write([]byte(sessionID))
	return mac.Sum(nil)
}

// Token returns [[ENTITY_xxxxxxxx]] deterministically for a session.
func (t *Tokenizer) Token(sessionID, entityType, value string) string {
	mac := hmac.New(sha256.New, t.sessionKey(sessionID))
	mac.Write([]byte(entityType))
	mac.Write([]byte{0})
	mac.Write([]byte(norm.NFKC.String(value)))
	sum := mac.Sum(nil)
	enc := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum)[:8]
	return fmt.Sprintf("[[%s_%s]]", strings.ToUpper(entityType), strings.ToLower(enc))
}

func (t *Tokenizer) Verify(sessionID, entityType, token string) bool {
	if !strings.HasPrefix(token, "[[") || !strings.HasSuffix(token, "]]") {
		return false
	}
	inner := strings.TrimSuffix(strings.TrimPrefix(token, "[["), "]]")
	parts := strings.SplitN(inner, "_", 2)
	if len(parts) != 2 {
		return false
	}
	if !strings.EqualFold(parts[0], entityType) || len(parts[1]) != 8 {
		return false
	}
	// The value is unknown at verification; this only validates shape. Full
	// verification is done by looking up the token in the session map.
	return true
}
