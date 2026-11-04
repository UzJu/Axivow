package routing

import "testing"

func TestMatch(t *testing.T) {
	r, err := New([]Route{
		{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1/chat"}, Protocol: "openai", Provider: "openai"},
		{Hosts: []string{"api.openai.com"}, Paths: []string{"/v1/chat/completions"}, Protocol: "openai", Provider: "openai-long"},
		{Hosts: []string{"*.example.com"}, Paths: []string{"/v1/messages"}, Protocol: "anthropic", Provider: "internal"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		host, path, provider string
		ok                   bool
	}{
		{"api.openai.com:443", "/v1/chat/completions", "openai-long", true},
		{"API.OPENAI.COM", "/v1/chat", "openai", true},
		{"api.openai.com", "/v1/chatx", "", false},
		{"llm.example.com", "/v1/messages", "internal", true},
		{"example.com", "/v1/messages", "", false},
		{"unknown", "/v1/chat", "", false},
	}
	for _, c := range cases {
		got, ok := r.Match(c.host, c.path)
		if ok != c.ok || (ok && got.Provider != c.provider) {
			t.Errorf("%s %s: got (%v,%v), want (%v,%s)", c.host, c.path, got.Provider, ok, c.ok, c.provider)
		}
	}
}

func TestNewRejectsInvalidRoute(t *testing.T) {
	if _, err := New([]Route{{Hosts: []string{"a"}, Paths: []string{"bad"}}}); err == nil {
		t.Fatal("want error for path without /")
	}
	if _, err := New([]Route{{Hosts: []string{"*"}, Paths: []string{"/v1"}}}); err == nil {
		t.Fatal("want error for unsupported wildcard")
	}
}

func TestAuthModeValidation(t *testing.T) {
	if _, err := New([]Route{{Hosts: []string{"a"}, Paths: []string{"/v1"}, Provider: "p", AuthMode: "bogus"}}); err == nil {
		t.Fatal("invalid authMode must be rejected")
	}
	r, err := New([]Route{{Hosts: []string{"a"}, Paths: []string{"/v1"}, Provider: "p"}})
	if err != nil {
		t.Fatal(err)
	}
	route, ok := r.Match("a", "/v1")
	if !ok || route.EffectiveAuthMode() != AuthModeVirtual {
		t.Fatalf("default mode = %+v", route)
	}
}
