// Package uninstallauth defines the signed response to one interactive invocation.
package uninstallauth

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"time"
)

const Route = "/api/v1/agent/local-uninstall-authorization"
const Lifetime = 30 * time.Second

func ValidOperation(op string) bool { return op == "purge" || op == "uninstall" }

func ValidDenialReason(reason string) bool {
	switch reason {
	case "os_admin_required", "authorization_unavailable", "credentials_missing", "cancelled", "credentials_denied", "invalid_authorization":
		return true
	}
	return false
}

func ValidNonce(nonce string) bool {
	b, err := hex.DecodeString(nonce)
	return err == nil && len(b) == 32
}

func TokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

type Target struct {
	Organization string `json:"organization"`
	Installation string `json:"installation"`
	TokenHash    string `json:"token_hash"`
	Operation    string `json:"operation"`
	Nonce        string `json:"nonce"`
}

type Request struct {
	Target
	Username string `json:"username"`
	Password string `json:"password"`
}

type Grant struct {
	Target
	Endpoint  string `json:"endpoint"`
	Expires   int64  `json:"expires"`
	Signature []byte `json:"signature"`
}

func (g Grant) Payload() []byte {
	g.Signature = nil
	body, _ := json.Marshal(g)
	return append([]byte("axivow-local-uninstall-v1\n"), body...)
}

// Verify accepts only this invocation's challenge. The caller never persists
// or accepts a grant from arguments, and uses a fresh random nonce on every run.
func (g Grant) Verify(target Target, publicKey []byte, now time.Time) bool {
	expiry := time.Unix(g.Expires, 0)
	if g.Target != target || g.Endpoint == "" || !expiry.After(now) || expiry.After(now.Add(Lifetime)) {
		return false
	}
	block, _ := pem.Decode(publicKey)
	if block == nil {
		return false
	}
	value, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return false
	}
	key, ok := value.(ed25519.PublicKey)
	return ok && ed25519.Verify(key, g.Payload(), g.Signature)
}
