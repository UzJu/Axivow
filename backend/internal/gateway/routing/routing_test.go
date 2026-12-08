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

func TestMatchLongestPathAcrossRoutes(t *testing.T) {
	r, err := New([]Route{
		{Hosts: []string{"*.example.com"}, Paths: []string{"/v1"}, Provider: "wild-short"},
		{Hosts: []string{"api.example.com"}, Paths: []string{"/v1/chat", "/v1/chat/completions"}, Provider: "exact-long"},
		{Hosts: []string{"api.example.com"}, Paths: []string{"/v1/chat/completions/stream"}, Provider: "longest"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct{ path, provider string }{
		{"/v1", "wild-short"},
		{"/v1/models", "wild-short"},
		{"/v1/chat", "exact-long"},
		{"/v1/chat/completions", "exact-long"},
		{"/v1/chat/completions/stream", "longest"},
		{"/v1/chat/completions/stream/extra", "longest"},
	}
	for _, c := range cases {
		got, ok := r.Match("api.example.com", c.path)
		if !ok || got.Provider != c.provider {
			t.Errorf("%s: got (%v,%v), want %s", c.path, got.Provider, ok, c.provider)
		}
	}
}

// TestMatchTieKeepsConfiguredOrder pins the pre-index behavior: on equal path
// lengths the earliest configured route wins, even when that route was found
// through a wildcard host while a later route uses the exact host.
func TestMatchTieKeepsConfiguredOrder(t *testing.T) {
	wildFirst, err := New([]Route{
		{Hosts: []string{"*.example.com"}, Paths: []string{"/v1"}, Provider: "wild"},
		{Hosts: []string{"api.example.com"}, Paths: []string{"/v1"}, Provider: "exact"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := wildFirst.Match("api.example.com", "/v1"); !ok || got.Provider != "wild" {
		t.Fatalf("wildcard configured first must win ties: %+v", got)
	}

	exactFirst, err := New([]Route{
		{Hosts: []string{"api.example.com"}, Paths: []string{"/v1"}, Provider: "exact"},
		{Hosts: []string{"*.example.com"}, Paths: []string{"/v1"}, Provider: "wild"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := exactFirst.Match("api.example.com", "/v1"); !ok || got.Provider != "exact" {
		t.Fatalf("exact route configured first must win ties: %+v", got)
	}
}

func TestMatchHostNormalization(t *testing.T) {
	r, err := New([]Route{
		{Hosts: []string{" API.Example.COM:443 ", "multi.example.com"}, Paths: []string{"/v1"}, Provider: "p"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, host := range []string{
		"api.example.com",
		"API.EXAMPLE.COM",
		"api.example.com:8443",
		"api.example.com.",
		" multi.example.com ",
	} {
		if got, ok := r.Match(host, "/v1"); !ok || got.Provider != "p" {
			t.Errorf("host %q did not match: %+v", host, got)
		}
	}
	if _, ok := r.Match("api.example.com", "/v2"); ok {
		t.Error("unexpected path match")
	}
}

func TestMatchWildcardBoundaries(t *testing.T) {
	r, err := New([]Route{
		{Hosts: []string{"*.example.com"}, Paths: []string{"/v1"}, Provider: "wild"},
		{Hosts: []string{"exact.example.com", "*.other.com"}, Paths: []string{"/v1/multi"}, Provider: "multi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		host, path, provider string
		ok                   bool
	}{
		{"llm.example.com", "/v1", "wild", true},
		{"a.b.example.com", "/v1", "wild", true},
		{"example.com", "/v1", "", false},
		{"badexample.com", "/v1", "", false},
		{"exact.example.com", "/v1/multi", "multi", true},
		{"svc.other.com", "/v1/multi", "multi", true},
		{"other.com", "/v1/multi", "", false},
	}
	for _, c := range cases {
		got, ok := r.Match(c.host, c.path)
		if ok != c.ok || (ok && got.Provider != c.provider) {
			t.Errorf("%s %s: got (%v,%v), want (%v,%s)", c.host, c.path, got.Provider, ok, c.ok, c.provider)
		}
	}
}

func TestMatchPathBoundaries(t *testing.T) {
	r, err := New([]Route{
		{Hosts: []string{"gw.local"}, Paths: []string{"/v1/", "/chat"}, Provider: "p"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path string
		ok   bool
	}{
		{"/v1", true},
		{"/v1/", true},
		{"/v1/models", true},
		{"/v1x", false},
		{"/chat", true},
		{"/chatroom", false},
	}
	for _, c := range cases {
		if _, ok := r.Match("gw.local", c.path); ok != c.ok {
			t.Errorf("%s: match=%v want %v", c.path, ok, c.ok)
		}
	}
}

func TestMatchPreservesRouteFields(t *testing.T) {
	in := Route{
		Hosts:            []string{"gw.local"},
		Paths:            []string{"/v1"},
		Protocol:         "anthropic",
		Provider:         "prov",
		StreamingProfile: "profile-a",
		AuthMode:         AuthModePassthrough,
	}
	r, err := New([]Route{in})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := r.Match("gw.local", "/v1/messages")
	if !ok {
		t.Fatal("expected match")
	}
	if got.Protocol != in.Protocol || got.Provider != in.Provider ||
		got.StreamingProfile != in.StreamingProfile || got.EffectiveAuthMode() != AuthModePassthrough {
		t.Fatalf("route fields changed: %+v", got)
	}
}

func TestMatchNilRouter(t *testing.T) {
	var r *Router
	if _, ok := r.Match("gw.local", "/v1"); ok {
		t.Fatal("nil router must not match")
	}
}

func TestEffectiveID(t *testing.T) {
	base := Route{
		Hosts:            []string{"GW.local:8443", "api.example.com"},
		Paths:            []string{"/v1/messages/", "/v1/chat"},
		Protocol:         "anthropic",
		Provider:         "deepseek",
		StreamingProfile: "experience",
		AuthMode:         AuthModePassthrough,
	}
	a := base.EffectiveID()
	b := base.EffectiveID()
	if a == "" || a != b {
		t.Fatalf("EffectiveID must be stable: %q vs %q", a, b)
	}
	if len(a) > 64 {
		t.Fatalf("EffectiveID too long: %q", a)
	}
	// Host and path order do not change identity.
	reordered := base
	reordered.Hosts = []string{"api.example.com", "gw.local"}
	reordered.Paths = []string{"/v1/chat", "/v1/messages"}
	if got := reordered.EffectiveID(); got != a {
		t.Fatalf("reordered route id = %q, want %q", got, a)
	}
	// Editing the route changes the derived identity.
	edited := base
	edited.Provider = "other"
	if got := edited.EffectiveID(); got == a {
		t.Fatal("edited route must get a different id")
	}
	// An explicit id always wins.
	explicit := base
	explicit.ID = "route-deepseek"
	if got := explicit.EffectiveID(); got != "route-deepseek" {
		t.Fatalf("explicit id = %q", got)
	}
}

func TestRouteIDValidation(t *testing.T) {
	if _, err := New([]Route{{
		ID: "bad id", Hosts: []string{"a"}, Paths: []string{"/v1"}, Provider: "p",
	}}); err == nil {
		t.Fatal("id with a space must be rejected")
	}
	if _, err := New([]Route{{
		ID: "rt_0123456789abcdef", Hosts: []string{"a"}, Paths: []string{"/v1"}, Provider: "p",
	}}); err != nil {
		t.Fatalf("valid id rejected: %v", err)
	}
}
