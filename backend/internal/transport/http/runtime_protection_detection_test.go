package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/policy"
)

// TestRuntimeProtectionDetectionMetadata 验证运行时防护 GET 与 PUT 的
// builtin_rules 都透传 detection，且 detection 不写入策略 YAML。
func TestRuntimeProtectionDetectionMetadata(t *testing.T) {
	s := &server{policies: &fakeSensitivePolicyStore{}}
	resp := getRuntimeProtection(t, s)
	if len(resp.BuiltinRules) != 20 {
		t.Fatalf("GET builtin_rules 数量 = %d，期望 20", len(resp.BuiltinRules))
	}
	assertDetectionPresent(t, "GET", resp.BuiltinRules)
	index := builtinRuleIndex(resp.BuiltinRules)
	hidden := index["rt.injection.hidden_unicode"].Detection
	hiddenText := strings.Join(hidden.Signals, "\n")
	if hidden.Method != dlp.DetectionMethodDeterministic ||
		!strings.Contains(hiddenText, "U+200B") || !strings.Contains(hiddenText, "U+202E") {
		t.Fatalf("hidden_unicode detection 不完整: %+v", hidden)
	}
	role := index["rt.injection.role_marker"].Detection
	roleText := strings.Join(role.Signals, "\n")
	if role.Method != dlp.DetectionMethodDeterministic ||
		!strings.Contains(roleText, "ignore/disregard") || !strings.Contains(roleText, "忽略") ||
		!strings.Contains(roleText, "越狱模式") {
		t.Fatalf("role_marker detection 不完整: %+v", role)
	}
	classifier := index[dlp.RuleInjectionClassifier].Detection
	classifierText := strings.Join(classifier.Signals, "\n")
	if classifier.Method != dlp.DetectionMethodHeuristic ||
		!strings.Contains(classifierText, "0.60") || !strings.Contains(classifierText, "0.6") {
		t.Fatalf("classifier detection 不完整: %+v", classifier)
	}

	const body = `{"mode":"observe","builtin_rules":[
		{"id":"rt.command.privilege","enabled":false}
	]}`
	store := &fakeSensitivePolicyStore{pol: policy.Policy{
		ID: "p1", Name: runtimePolicyName, Category: policy.CategoryRuntime, Mode: policy.ModeObserve,
	}}
	s = &server{policies: store}
	rec := httptest.NewRecorder()
	s.handleSaveRuntimeProtection(rec, runtimeProtectionRequest(http.MethodPut, body))
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var saveResp runtimeProtectionSaveResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("解析 PUT 响应: %v", err)
	}
	if len(saveResp.BuiltinRules) != 20 {
		t.Fatalf("PUT builtin_rules 数量 = %d，期望 20", len(saveResp.BuiltinRules))
	}
	assertDetectionPresent(t, "PUT", saveResp.BuiltinRules)

	for _, forbidden := range []string{"detection", "signals", "limitations", "guidance", "attack_principle", "不是神经网络"} {
		if strings.Contains(store.saved.PolicyYAML, forbidden) {
			t.Fatalf("策略 YAML 不应写入 detection 内容 %q:\n%s", forbidden, store.saved.PolicyYAML)
		}
	}
}

func assertDetectionPresent(t *testing.T, source string, states []dlp.BuiltinRuleState) {
	t.Helper()
	for _, state := range states {
		if state.Guidance.AttackPrinciple == "" || len(state.Guidance.AttackMethods) == 0 || state.Guidance.DefenseMechanism == "" {
			t.Fatalf("%s 规则 %s 缺少后端原理说明", source, state.ID)
		}
		if state.Detection.Method != dlp.DetectionMethodDeterministic &&
			state.Detection.Method != dlp.DetectionMethodHeuristic {
			t.Fatalf("%s 规则 %s detection.method = %q", source, state.ID, state.Detection.Method)
		}
		if len(state.Detection.Signals) == 0 || len(state.Detection.Limitations) == 0 {
			t.Fatalf("%s 规则 %s detection 缺少 signals/limitations: %+v", source, state.ID, state.Detection)
		}
	}
}
