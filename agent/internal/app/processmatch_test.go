package app

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestProcessMatcherForQoder(t *testing.T) {
	cases := []struct {
		product string
		proc    platform.Process
		want    bool
	}{
		{agentruntime.ProductQoder, platform.Process{Name: "qoder"}, true},
		{agentruntime.ProductQoder, platform.Process{Name: "qodercli"}, true},
		{agentruntime.ProductQoder, platform.Process{Name: "qodercn"}, true},
		{agentruntime.ProductQoderCN, platform.Process{Name: "qoderclicn"}, true},
		{agentruntime.ProductQoderCN, platform.Process{Executable: "/Users/kye/.local/bin/qoder"}, true},
		{agentruntime.ProductQoder, platform.Process{Name: "codex"}, false},
		{agentruntime.ProductQoder, platform.Process{Name: "claude"}, false},
		{agentruntime.ProductCodex, platform.Process{Name: "qodercli"}, false},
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
	if ProcessMatcherFor("unknown") == nil {
		t.Fatal("未知产品也应返回非 nil 的永不匹配 matcher")
	}
	if ProcessMatcherFor("unknown")(platform.Process{Name: "qoder"}) {
		t.Fatal("未知产品不应匹配任何进程")
	}
}
