package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
)

func hash(secret, value string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(value))
	return hex.EncodeToString(mac.Sum(nil))
}

func TestVerify(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "k1", TenantID: "org", AppID: "app", SecretHash: hash(secret, "s3cr3t")},
	}, []byte(secret))
	id, err := v.Verify("Bearer axg_k1_s3cr3t")
	if err != nil || id.AppID != "app" {
		t.Fatalf("%+v %v", id, err)
	}
}

func TestVerifyRejects(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier([]policy.Key{
		{KeyID: "disabled", SecretHash: hash(secret, "s"), Disabled: true},
		{KeyID: "expired", SecretHash: hash(secret, "s"), ExpiresAt: time.Now().Add(-time.Hour)},
	}, []byte(secret))
	for _, raw := range []string{"", "bad", "axg_missing_s", "axg_disabled_s", "axg_expired_s", "axg_k1_wrong"} {
		if _, err := v.Verify(raw); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
}

func TestSetKeys(t *testing.T) {
	secret := "server-secret"
	v := NewVerifier(nil, []byte(secret))
	v.SetKeys([]policy.Key{{KeyID: "k2", SecretHash: hash(secret, "s")}})
	if _, err := v.Verify("axg_k2_s"); err != nil {
		t.Fatal(err)
	}
}
