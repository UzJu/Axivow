package runtime

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"
)

func testKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, []byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

const testPolicy = "apiVersion: axivow/v1\nkind: RuntimePolicy\nspec:\n  mode: observe\n"

func TestVerifyPolicyValidSignature(t *testing.T) {
	_, priv, pubPEM := testKey(t)
	expires := time.Now().Add(time.Hour).UnixNano()
	payload := PolicySignPayload("rev-1", expires, []byte(testPolicy))
	sig := ed25519.Sign(priv, payload)
	if err := VerifyPolicy(pubPEM, "rev-1", expires, []byte(testPolicy), sig); err != nil {
		t.Fatalf("有效签名应通过: %v", err)
	}
}

func TestVerifyPolicyRejectsTampering(t *testing.T) {
	_, priv, pubPEM := testKey(t)
	expires := time.Now().Add(time.Hour).UnixNano()
	sig := ed25519.Sign(priv, PolicySignPayload("rev-1", expires, []byte(testPolicy)))
	// 篡改 YAML 或版本都必须失败。
	if err := VerifyPolicy(pubPEM, "rev-1", expires, []byte(testPolicy+"# injected\n"), sig); err == nil {
		t.Fatal("篡改 YAML 应校验失败")
	}
	if err := VerifyPolicy(pubPEM, "rev-2", expires, []byte(testPolicy), sig); err == nil {
		t.Fatal("篡改版本应校验失败")
	}
}

func TestVerifyPolicyRejectsExpiredAndMissingKey(t *testing.T) {
	_, priv, pubPEM := testKey(t)
	expired := time.Now().Add(-time.Minute).UnixNano()
	sig := ed25519.Sign(priv, PolicySignPayload("rev-1", expired, []byte(testPolicy)))
	if err := VerifyPolicy(pubPEM, "rev-1", expired, []byte(testPolicy), sig); err == nil {
		t.Fatal("过期签名应被拒绝")
	}
	if err := VerifyPolicy(nil, "rev-1", time.Now().Add(time.Hour).UnixNano(), []byte(testPolicy), sig); err == nil {
		t.Fatal("缺少公钥时应拒绝应用策略")
	}
}
