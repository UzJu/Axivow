package rulepack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

const policyHeader = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: test
spec:
  mode: observe
  rules: []
`

func parsePolicy(t *testing.T, extraSpec string) (runtime.Policy, error) {
	t.Helper()
	doc := policyHeader
	if extraSpec != "" {
		doc += extraSpec + "\n"
	}
	return runtime.ParsePolicyYAML([]byte(doc), "rev-1")
}

func TestParsePolicyWithoutBuiltinRulesIsBackwardCompatible(t *testing.T) {
	p, err := parsePolicy(t, "")
	if err != nil {
		t.Fatalf("旧策略（无 builtinRules）应解析成功: %v", err)
	}
	if len(p.BuiltinRules) != 0 {
		t.Fatalf("旧策略不应产生内置规则覆盖: %+v", p.BuiltinRules)
	}
}

func TestParsePolicyWithBuiltinRules(t *testing.T) {
	p, err := parsePolicy(t, `  builtinRules:
    - id: rt.command.download_exec
      enabled: true
      mode: block
    - id: rt.command.privilege
`)
	if err != nil {
		t.Fatalf("builtinRules 应解析成功: %v", err)
	}
	if len(p.BuiltinRules) != 2 {
		t.Fatalf("覆盖数 = %d，期望 2", len(p.BuiltinRules))
	}
	first := p.BuiltinRules[0]
	if first.ID != RuleDownloadExec || !first.IsEnabled() || first.Mode != "block" {
		t.Fatalf("第一条覆盖 = %+v", first)
	}
	second := p.BuiltinRules[1]
	if second.ID != RulePrivilege || !second.IsEnabled() || second.Mode != "" {
		t.Fatalf("缺省 enabled 应为 true、mode 应为空: %+v", second)
	}
}

func TestParsePolicyRejectsUnknownBuiltinRuleID(t *testing.T) {
	_, err := parsePolicy(t, `  builtinRules:
    - id: rt.command.does_not_exist
`)
	if err == nil || !strings.Contains(err.Error(), "未知内置规则") {
		t.Fatalf("未知 ID 应被拒绝，得到 %v", err)
	}
}

func TestParsePolicyRejectsInvalidBuiltinRuleMode(t *testing.T) {
	_, err := parsePolicy(t, `  builtinRules:
    - id: rt.command.download_exec
      mode: enforce
`)
	if err == nil || !strings.Contains(err.Error(), "mode") {
		t.Fatalf("非法 mode 应被拒绝，得到 %v", err)
	}
}

func TestParsePolicyRejectsDuplicateBuiltinRules(t *testing.T) {
	_, err := parsePolicy(t, `  builtinRules:
    - id: rt.command.download_exec
    - id: rt.command.download_exec
`)
	if err == nil || !strings.Contains(err.Error(), "重复") {
		t.Fatalf("重复 ID 应被拒绝，得到 %v", err)
	}
}

func TestParsePolicyAllowsBuiltinBlockForCodex(t *testing.T) {
	p, err := runtime.ParsePolicyYAML([]byte(`apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: ["codex"]
  rules: []
  builtinRules:
    - id: rt.command.download_exec
      mode: block
`), "rev-1")
	if err != nil {
		t.Fatalf("codex 的 PreToolUse 是已验证同步点，block 应被接受: %v", err)
	}
	if p.BuiltinRules[0].Mode != "block" {
		t.Fatalf("mode = %q, want block", p.BuiltinRules[0].Mode)
	}
}

func TestParsePolicyRejectsBuiltinBlockForUnsupportedProduct(t *testing.T) {
	_, err := runtime.ParsePolicyYAML([]byte(`apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: ["cursor"]
  rules: []
  builtinRules:
    - id: rt.command.download_exec
      mode: block
`), "rev-1")
	if err == nil || !strings.Contains(err.Error(), "同步控制点") {
		t.Fatalf("cursor 没有 PreToolUse 同步点，block 应被拒绝，得到 %v", err)
	}
}

func TestParsePolicyAllowsDisabledBuiltinBlockOutsideClaudeCode(t *testing.T) {
	// 关闭的规则不存在执行点，保留配置便于切换作用域时复用。
	p, err := runtime.ParsePolicyYAML([]byte(`apiVersion: axivow/v1
kind: RuntimePolicy
spec:
  mode: observe
  scope:
    products: ["codex"]
  rules: []
  builtinRules:
    - id: rt.command.download_exec
      enabled: false
      mode: block
`), "rev-1")
	if err != nil {
		t.Fatalf("enabled=false 的 block 覆盖应被接受: %v", err)
	}
	if p.BuiltinRules[0].IsEnabled() {
		t.Fatal("enabled=false 未保留")
	}
}

func TestPolicyCacheRoundTripsBuiltinRules(t *testing.T) {
	p, err := parsePolicy(t, `  builtinRules:
    - id: rt.egress.userinfo
      mode: block
`)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "policy.json")
	if err := runtime.SavePolicy(path, p); err != nil {
		t.Fatalf("SavePolicy: %v", err)
	}
	loaded := runtime.LoadPolicy(path)
	if len(loaded.BuiltinRules) != 1 {
		t.Fatalf("缓存往返后覆盖丢失: %+v", loaded.BuiltinRules)
	}
	if loaded.BuiltinRules[0].ID != RuleEgressUserinfo || loaded.BuiltinRules[0].Mode != "block" {
		t.Fatalf("缓存往返后覆盖变化: %+v", loaded.BuiltinRules[0])
	}
}

func TestOldPolicyCacheWithoutBuiltinRulesLoads(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "policy.json")
	old := `{"version":"rev-0","mode":"observe","rules":[],"failure_mode":"open"}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := runtime.LoadPolicy(path)
	if len(loaded.BuiltinRules) != 0 {
		t.Fatalf("旧缓存不应产生覆盖: %+v", loaded.BuiltinRules)
	}
}
