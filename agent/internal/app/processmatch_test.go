package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestProcessMatcherFor(t *testing.T) {
	cases := []struct {
		product string
		proc    platform.Process
		want    bool
	}{
		{"claude-code", platform.Process{Name: "claude"}, true},
		{"claude-code", platform.Process{Executable: "/usr/local/bin/claude"}, true},
		{"claude-code", platform.Process{Name: "qodercli"}, false},
		{"codex", platform.Process{Name: "codex"}, true},
		{"codex", platform.Process{Name: "claude"}, false},
		{"qoder", platform.Process{Name: "qoder"}, true},
		{"qoder", platform.Process{Name: "qodercli"}, true},
		{"qoder", platform.Process{Name: "qodercn"}, true},
		{"qoder-cn", platform.Process{Name: "qoderclicn"}, true},
		{"qoder-cn", platform.Process{Name: "qoder"}, true},
		{"qoder", platform.Process{Name: "codex"}, false},
		{"qoder", platform.Process{Name: "claude"}, false},
	}
	for _, tc := range cases {
		matcher := ProcessMatcherFor(tc.product)
		if matcher == nil {
			t.Fatalf("%s 缺少 matcher", tc.product)
		}
		if got := matcher(tc.proc); got != tc.want {
			t.Fatalf("ProcessMatcherFor(%q)(%q) = %v，期望 %v", tc.product, tc.proc.Name, got, tc.want)
		}
	}
	if ProcessMatcherFor("unknown") != nil {
		t.Fatal("未知产品应返回 nil matcher")
	}
}

func TestIsManagedAgentProcessCoversProducts(t *testing.T) {
	for _, name := range []string{"claude", "codex", "qodercli", "qodercn"} {
		if !isManagedAgentProcess(platform.Process{Name: name}) {
			t.Fatalf("端点级 Kill Switch 应覆盖 %s", name)
		}
	}
	if isManagedAgentProcess(platform.Process{Name: "vim"}) {
		t.Fatal("不应匹配无关进程")
	}
}
