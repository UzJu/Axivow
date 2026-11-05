package identity

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"path/filepath"
	"testing"
)

// TestPolicySignerKeyIDFingerprintsPinnedPublicKey pins the v3 key_id contract:
// lowercase hex SHA-256 over the raw Ed25519 public key bytes, which the Agent
// recomputes from the public key delivered at enrollment.
func TestPolicySignerKeyIDFingerprintsPinnedPublicKey(t *testing.T) {
	keyFile := filepath.Join(t.TempDir(), "policy-signing.pem")
	signer, created, err := LoadOrCreatePolicySigner(keyFile)
	if err != nil {
		t.Fatalf("LoadOrCreatePolicySigner: %v", err)
	}
	if !created {
		t.Fatal("首次加载应生成新密钥")
	}
	block, _ := pem.Decode(signer.PublicKeyPEM())
	if block == nil {
		t.Fatal("公钥 PEM 无效")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("解析公钥: %v", err)
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		t.Fatal("公钥必须是 ed25519")
	}
	sum := sha256.Sum256(pub)
	want := hex.EncodeToString(sum[:])
	if got := signer.KeyID(); got != want {
		t.Fatalf("KeyID = %q, want %q", got, want)
	}

	reloaded, created, err := LoadOrCreatePolicySigner(keyFile)
	if err != nil {
		t.Fatalf("重新加载: %v", err)
	}
	if created {
		t.Fatal("已有密钥时不应重新生成")
	}
	if reloaded.KeyID() != want {
		t.Fatalf("重新加载后 KeyID = %q, want %q", reloaded.KeyID(), want)
	}
}
