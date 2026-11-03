package redact

import "testing"

func TestTokenDeterministicWithinSession(t *testing.T) {
	tk := NewTokenizer([]byte("master"))
	a := tk.Token("s1", "phone", "13800138000")
	b := tk.Token("s1", "phone", "13800138000")
	if a != b {
		t.Fatalf("%s != %s", a, b)
	}
}

func TestTokenIsolatedAcrossSessions(t *testing.T) {
	tk := NewTokenizer([]byte("master"))
	if tk.Token("s1", "phone", "13800138000") == tk.Token("s2", "phone", "13800138000") {
		t.Fatal("sessions must not share tokens")
	}
}

func TestTokenShape(t *testing.T) {
	tk := NewTokenizer([]byte("master"))
	tok := tk.Token("s1", "phone", "13800138000")
	if !tk.Verify("s1", "phone", tok) {
		t.Fatalf("token shape rejected: %s", tok)
	}
}
