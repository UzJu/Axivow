package httptransport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

var expectedProductSupportProducts = []string{
	"claude-code",
	"codex",
	"cursor",
	"kilocode",
	"cline",
	"hermes",
	"openclaw",
	"qoder",
	"qoder-cn",
	"workbuddy",
	"deepseek-harness",
}

func checkProductSupportStates(t *testing.T, states []dlp.BuiltinRuleState) {
	t.Helper()
	if len(states) != 20 {
		t.Fatalf("builtin_rules 数量 = %d，期望 20", len(states))
	}
	for _, state := range states {
		if len(state.ProductSupport) != len(expectedProductSupportProducts) {
			t.Fatalf("规则 %s 的 product_support 数量 = %d，期望 %d", state.ID, len(state.ProductSupport), len(expectedProductSupportProducts))
		}
		for i, item := range state.ProductSupport {
			if item.Product != expectedProductSupportProducts[i] {
				t.Fatalf("规则 %s 产品顺序 = %q，期望 %q", state.ID, item.Product, expectedProductSupportProducts[i])
			}
			switch item.Status {
			case dlp.ProductSupportBlock, dlp.ProductSupportObserve, dlp.ProductSupportUnsupported, dlp.ProductSupportUnknown:
			default:
				t.Fatalf("规则 %s 产品 %s 状态 %q 无效", state.ID, item.Product, item.Status)
			}
			if item.ControlPoints == nil {
				t.Fatalf("规则 %s 产品 %s 的 control_points 不能为 null", state.ID, item.Product)
			}
			if item.Status != dlp.ProductSupportBlock && item.Reason == "" {
				t.Fatalf("规则 %s 产品 %s 状态 %q 缺少原因", state.ID, item.Product, item.Status)
			}
		}
	}
}

// TestSensitiveProtectionProductSupportWireShape 验证 GET 与 PUT 响应都携带
// product_support，且不改动规则 mode 语义。
func TestSensitiveProtectionProductSupportWireShape(t *testing.T) {
	store := &fakeSensitivePolicyStore{}
	s := &server{policies: store}

	// GET：未创建策略时也返回完整矩阵。
	rec := httptest.NewRecorder()
	s.handleGetSensitiveProtection(rec, sensitiveProtectionRequest(http.MethodGet, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET status = %d，期望 200: %s", rec.Code, rec.Body.String())
	}
	var raw struct {
		BuiltinRules []map[string]any `json:"builtin_rules"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("解析 GET JSON: %v", err)
	}
	if len(raw.BuiltinRules) != 20 {
		t.Fatalf("GET builtin_rules 数量 = %d，期望 20", len(raw.BuiltinRules))
	}
	for _, rule := range raw.BuiltinRules {
		items, ok := rule["product_support"].([]any)
		if !ok {
			t.Fatalf("GET 规则 %v 的 product_support 不是数组", rule["id"])
		}
		if len(items) != len(expectedProductSupportProducts) {
			t.Fatalf("GET 规则 %v 的 product_support 数量 = %d", rule["id"], len(items))
		}
	}

	// PUT：保存后响应同样返回矩阵；全局 mode/覆盖语义不变。
	const body = `{"mode":"observe","detectors":[],"rules":[],"builtin_rules":[
		{"id":"rt.command.privilege","enabled":false},
		{"id":"rt.command.download_exec","mode":"block"}
	]}`
	putRec := httptest.NewRecorder()
	s.handleSaveSensitiveProtection(putRec, sensitiveProtectionRequest(http.MethodPut, body))
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT status = %d，期望 200: %s", putRec.Code, putRec.Body.String())
	}
	var saveResp sensitiveProtectionSaveResponse
	if err := json.Unmarshal(putRec.Body.Bytes(), &saveResp); err != nil {
		t.Fatalf("解析 PUT JSON: %v", err)
	}
	checkProductSupportStates(t, saveResp.BuiltinRules)
	index := builtinRuleIndex(saveResp.BuiltinRules)
	privilege := index["rt.command.privilege"]
	if privilege.Enabled || privilege.Mode != dlp.ModeObserve || privilege.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("PUT 后 privilege 状态 = %+v，期望禁用且 mode 仍为 observe", privilege)
	}
	download := index["rt.command.download_exec"]
	if download.Mode != dlp.ModeBlock || download.Source != dlp.BuiltinRuleSourcePolicy {
		t.Fatalf("PUT 后 download_exec 状态 = %+v，期望 block 覆盖", download)
	}
	// product_support 不随规则 mode 变化：download_exec 只有已完成阻断验证的
	// claude-code 与 codex 标 block，其余产品不得冒充 block。
	for _, item := range download.ProductSupport {
		switch item.Product {
		case "claude-code", "codex":
			if item.Status != dlp.ProductSupportBlock {
				t.Fatalf("download_exec 产品 %s 状态 = %q，期望 block", item.Product, item.Status)
			}
		default:
			if item.Status == dlp.ProductSupportBlock {
				t.Fatalf("download_exec 产品 %s 未实机验证却标为 block", item.Product)
			}
			if item.Status != dlp.ProductSupportUnknown {
				t.Fatalf("download_exec 产品 %s 状态 = %q，期望 unknown", item.Product, item.Status)
			}
		}
	}

	// 保存的 YAML 不包含 product_support（纯展示），mode 语义不变。
	if strings.Contains(store.saved.PolicyYAML, "product_support") {
		t.Fatal("策略 YAML 不应包含 product_support")
	}
	mode, _, _, _, _, err := dlp.ParsePolicyConfigWithBuiltins(store.saved.PolicyYAML)
	if err != nil {
		t.Fatalf("解析保存的 YAML: %v", err)
	}
	if mode != dlp.ModeObserve {
		t.Fatalf("保存 mode = %q，期望 observe", mode)
	}
}
