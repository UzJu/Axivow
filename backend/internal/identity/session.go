package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
)

// NewSessionToken returns a 32-byte random session token and its irreversible
// SHA-256 hash. Only the hash is persisted; the raw token is returned to the
// caller exactly once for the Set-Cookie header.
func NewSessionToken() (token, hash string, err error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", "", err
	}
	token = hex.EncodeToString(buf)
	return token, HashToken(token), nil
}

// HashToken returns the SHA-256 hex digest used as the session storage key.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// NewCSRFToken returns a random token for CSRF protection. The raw value is
// returned to the client; the persisted session stores its SHA-256 hash.
func NewCSRFToken() (token, hash string, err error) {
	return NewSessionToken()
}
