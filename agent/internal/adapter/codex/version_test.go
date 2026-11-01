package codex

import (
	"strings"
	"testing"
)

func TestSupportsHooksVersionGate(t *testing.T) {
	cases := []struct {
		version string
		want    bool
	}{
		{"0.123.0", false},
		{"0.114.0", false},
		{"0.124.0", true},
		{"0.124.0-beta.1", true},
		{"0.141.0", true},
		{"1.0.0", true},
		{"", false},
		{"not-a-version", false},
	}
	for _, tc := range cases {
		if got := SupportsHooks(tc.version); got != tc.want {
			t.Fatalf("SupportsHooks(%q) = %v，期望 %v", tc.version, got, tc.want)
		}
	}
}

func TestCheckHookVersionErrors(t *testing.T) {
	if err := CheckHookVersion("0.141.0", ""); err != nil {
		t.Fatalf("达标版本应通过: %v", err)
	}

	err := CheckHookVersion("", "未在 PATH 或用户目录中发现 Codex CLI")
	if err == nil {
		t.Fatal("无法探测版本应返回错误")
	}
	for _, want := range []string{"无法确认", "未在 PATH"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("无法探测版本错误 = %v，缺少 %q", err, want)
		}
	}

	err = CheckHookVersion("0.123.0", "")
	if err == nil {
		t.Fatal("低版本应返回错误")
	}
	for _, want := range []string{"0.123.0", "0.124.0"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("低版本错误 = %v，缺少 %q", err, want)
		}
	}
}
