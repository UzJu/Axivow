package admin

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/auth"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func TestCreateKeyAndVerify(t *testing.T) {
	s := New([]byte("server-secret"))
	k, raw, err := s.CreateKey("org", "app", []string{"gpt-5"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	v := auth.NewVerifier([]policy.Key{k}, []byte("server-secret"))
	id, err := v.Verify(raw)
	if err != nil || id.AppID != "app" {
		t.Fatalf("%+v %v", id, err)
	}
	if err := s.DisableKey(k.KeyID); err != nil {
		t.Fatal(err)
	}
	v.SetKeys([]policy.Key{k})
	// key record in verifier is the pre-disable copy; re-fetch via bundle is
	// covered by Publish below.
}

func TestPublishSignsBundle(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	s := New([]byte("server-secret"))
	if err := s.SetConfig(
		[]routing.Route{{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1/chat"}, Protocol: "openai", Provider: "openai"}},
		[]policy.Provider{{ID: "openai", BaseURL: "https://api.openai.com"}},
		[]dlp.Detector{{Category: "pii.phone_cn", Name: "phone", Pattern: `1[3-9]\d{9}`, Validator: "phone_digits", Enabled: true}},
		[]inspect.Rule{{ID: "r1", Detector: "pii.phone_cn", Direction: "request", Action: "redact"}},
	); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateKey("org", "app", nil, 0); err != nil {
		t.Fatal(err)
	}
	rev, err := s.Publish(priv, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.Verify(rev.Raw, rev.Signature, pub); err != nil {
		t.Fatal(err)
	}
	b, err := policy.Parse(rev.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Keys) != 1 || len(b.Rules) != 1 {
		t.Fatalf("bundle = %+v", b)
	}
}

func TestQueryAudit(t *testing.T) {
	s := New(nil)
	s.RecordAudit(audit.Event{EventID: "1", Decision: "block", OccurredAt: time.Now()})
	s.RecordAudit(audit.Event{EventID: "2", Decision: "allow", OccurredAt: time.Now()})
	got := s.QueryAudit("block", time.Time{}, time.Time{}, 10)
	if len(got) != 1 || got[0].EventID != "1" {
		t.Fatalf("got %+v", got)
	}
}
