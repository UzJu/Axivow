package egress

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"
)

func TestAuthorizeDefaultsDeny(t *testing.T) {
	e := NewEngine(nil)
	if _, err := e.Authorize(context.Background(), "example.com", 443); !errors.Is(err, ErrDenied) {
		t.Fatalf("空策略必须拒绝，实际 %v", err)
	}
}

func TestAuthorizeRejectsPrivateResolution(t *testing.T) {
	e := NewEngine([]Policy{{Name: "test", Rules: []Rule{{Host: "internal.example", Port: 443, Action: "allow"}}}})
	e.resolve = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("169.254.169.254")}, nil
	}
	if _, err := e.Authorize(context.Background(), "internal.example", 443); !errors.Is(err, ErrDenied) {
		t.Fatalf("元数据地址必须拒绝，实际 %v", err)
	}
}

func TestAuthorizeAllowsPublicHost(t *testing.T) {
	e := NewEngine([]Policy{{Name: "test", Rules: []Rule{{Host: "*.example.com", Port: 443, Action: "allow"}}}})
	e.resolve = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	if _, err := e.Authorize(context.Background(), "api.example.com", 443); err != nil {
		t.Fatalf("公开地址应允许: %v", err)
	}
}

type staticSource struct {
	rules []Rule
	err   error
}

func (s staticSource) Resolve(context.Context, string) ([]Rule, error) {
	return s.rules, s.err
}

func TestAuthorizeForUsesSandboxPolicy(t *testing.T) {
	e := NewEngine(nil)
	e.resolve = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("93.184.216.34")}, nil
	}
	e.SetSource(staticSource{rules: []Rule{{Host: "pypi.org", Port: 443, Action: "allow"}}})
	if _, err := e.AuthorizeFor(context.Background(), "sb-1", "pypi.org", 443); err != nil {
		t.Fatalf("沙箱策略应允许: %v", err)
	}
	if _, err := e.AuthorizeFor(context.Background(), "sb-1", "evil.example", 443); !errors.Is(err, ErrDenied) {
		t.Fatalf("策略外目标必须拒绝: %v", err)
	}
	if _, err := e.AuthorizeFor(context.Background(), "", "pypi.org", 443); !errors.Is(err, ErrDenied) {
		t.Fatalf("动态模式缺少沙箱身份必须拒绝: %v", err)
	}
}

func TestAuthorizeForDeniesWhenSourceFails(t *testing.T) {
	e := NewEngine(nil)
	e.SetSource(staticSource{err: errors.New("manager unavailable")})
	if _, err := e.AuthorizeFor(context.Background(), "sb-1", "pypi.org", 443); !errors.Is(err, ErrDenied) {
		t.Fatalf("策略源失败必须拒绝: %v", err)
	}
}

func TestProxySandboxIDFromAuthorization(t *testing.T) {
	r, _ := http.NewRequest(http.MethodGet, "http://example.com", nil)
	r.Header.Set("Proxy-Authorization", "Basic c2ItMTp4")
	if got := proxySandboxID(r); got != "sb-1" {
		t.Fatalf("sandbox id = %q", got)
	}
}
