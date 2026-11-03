package rulepack

import (
	"strings"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// TestBashEgressTargets 覆盖 Bash curl/wget 的 IP、私网、userinfo 与常见 IP
// 变体。修复前这些规则只检查 WebFetch 的 tool_input.url。
func TestBashEgressTargets(t *testing.T) {
	cases := []struct {
		name  string
		rule  string
		event map[string]any
	}{
		{"bash-private-ip", RuleEgressPrivateNetwork, map[string]any{"command": `curl -s http://10.0.0.1/x`}},
		{"bash-ip-literal", RuleEgressIPLiteral, map[string]any{"command": `curl -s http://10.0.0.1/x`}},
		{"bash-metadata", RuleEgressPrivateNetwork, map[string]any{"command": `wget -qO- http://169.254.169.254/latest/meta-data/`}},
		{"bash-decimal-ip", RuleEgressPrivateNetwork, map[string]any{"command": `curl http://167772161/`}},
		{"bash-hex-ip", RuleEgressIPLiteral, map[string]any{"command": `curl http://0x0a000001/`}},
		{"bash-short-ip", RuleEgressPrivateNetwork, map[string]any{"command": `curl http://127.1/`}},
		{"bash-trailing-dot", RuleEgressPrivateNetwork, map[string]any{"command": `curl http://10.0.0.1./x`}},
		{"bash-schemeless-localhost", RuleEgressPrivateNetwork, map[string]any{"command": `curl localhost:8080/x`}},
		{"bash-userinfo-flag", RuleEgressUserinfo, map[string]any{"command": `curl -u alice:s3cret https://example.com/x`}},
		{"bash-wget-credentials", RuleEgressUserinfo, map[string]any{"command": `wget --user alice --password s3cret https://example.com/x`}},
		{"bash-url-userinfo", RuleEgressUserinfo, map[string]any{"command": `curl https://alice:s3cret@example.com/x`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result := evaluate(t, bash(tc.event["command"].(string)))
			finding, ok := findingByID(result, tc.rule)
			if !ok {
				t.Fatalf("规则 %s 未命中，findings=%+v coverage=%+v", tc.rule, result.Findings, result.Coverage)
			}
			for _, evidence := range finding.Evidence {
				if strings.Contains(evidence, "s3cret") {
					t.Fatalf("证据泄漏凭据原文: %q", evidence)
				}
			}
		})
	}
}

func TestBashEgressNegatives(t *testing.T) {
	commands := map[string]string{
		"public-https":    `curl -fsSL https://example.com/file`,
		"download-output": `curl -o out.txt https://example.com/file`,
		"grep-mentions":   `grep -r "curl" README.md | head`,
		"curl-version":    `curl --version`,
		"plain-command":   `ls -la`,
	}
	for name, command := range commands {
		t.Run(name, func(t *testing.T) {
			result := evaluate(t, bash(command))
			for _, id := range []string{RuleEgressIPLiteral, RuleEgressPrivateNetwork, RuleEgressUserinfo} {
				if finding, ok := findingByID(result, id); ok {
					t.Fatalf("规则 %s 不应命中 %q，得到 %+v", id, command, finding)
				}
			}
		})
	}
}

// TestBashEgressUnresolvableRecordsCoverage 确认存在网络工具但目标无法解析
// 时写入覆盖缺口，而不是静默当作未发生。
func TestBashEgressUnresolvableRecordsCoverage(t *testing.T) {
	cases := map[string]string{
		"malformed-url":       `curl "http://[::1"`,
		"unparseable-numeric": `curl http://999.999.999.999/x`,
	}
	for name, command := range cases {
		t.Run(name, func(t *testing.T) {
			result := evaluate(t, bash(command))
			if !hasCoverage(result, "tool_input.command") {
				t.Fatalf("无法解析的 Bash 出口目标应记录覆盖缺口: coverage=%+v", result.Coverage)
			}
		})
	}
}

// TestWebFetchEgressStillCovered 确认 WebFetch 路径没有被 Bash 提取逻辑影响。
func TestWebFetchEgressStillCovered(t *testing.T) {
	result := evaluate(t, preTool("WebFetch", map[string]any{"url": "http://10.0.0.1/x"}))
	if _, ok := findingByID(result, RuleEgressPrivateNetwork); !ok {
		t.Fatalf("WebFetch 私网目标应命中: %+v", result.Findings)
	}
	if _, ok := findingByID(result, RuleEgressIPLiteral); !ok {
		t.Fatalf("WebFetch IP 字面量应命中: %+v", result.Findings)
	}
}

// TestBashEgressUserinfoSurvivesDLPScrub 确认 Hook 路径先经过 DLP 脱敏后，
// Bash 命令中的 URL userinfo 仍能命中，且证据不包含口令原文。
func TestBashEgressUserinfoSurvivesDLPScrub(t *testing.T) {
	fields := map[string]any{
		"tool_name": "Bash",
		"tool_input": map[string]any{
			"command": "curl https://alice:s3cret@example.com/x",
		},
	}
	scrubbed := runtime.ScrubFieldsWith(runtime.DefaultDetectorSet(), fields)
	result := evaluate(t, adapter.RuntimeEvent{
		Product:         "claude-code",
		NativeEventName: "PreToolUse",
		Fields:          scrubbed.Fields,
	})
	finding, ok := findingByID(result, RuleEgressUserinfo)
	if !ok {
		t.Fatalf("脱敏后仍应识别 Bash URL userinfo，findings=%+v coverage=%+v", result.Findings, result.Coverage)
	}
	for _, evidence := range finding.Evidence {
		if strings.Contains(evidence, "s3cret") {
			t.Fatalf("证据泄漏凭据原文: %q", evidence)
		}
	}
}
