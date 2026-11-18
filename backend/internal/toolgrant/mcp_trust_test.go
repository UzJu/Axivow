package toolgrant

import "testing"

// S5：MCP 名称不再授予默认权限。没有显式 grant 的 MCP 调用一律需要审批；
// 显式 grant 仍按动作、范围、参数摘要与期限生效；原生只读正例不受影响。

func TestAuthorizeMCPNameGrantsNoDefaultPermission(t *testing.T) {
	cases := []struct {
		tool   string
		action Action
	}{
		{"mcp:untrusted/get", ActionRead},
		{"mcp__untrusted__read", ActionRead},
		{"mcp:untrusted/query", ActionRead},
		{"mcp:untrusted/search", ActionRead},
		{"mcp__untrusted__list", ActionRead},
		{"mcp:untrusted/get", ActionDataRead},
	}
	for _, tc := range cases {
		t.Run(tc.tool+"/"+string(tc.action), func(t *testing.T) {
			svc := testService(newFakeStore())
			decision := authorize(t, svc, AuthorizeRequest{
				ToolName: tc.tool, Action: tc.action, Product: "claude-code",
			})
			if decision.Effect != DecisionRequireApproval {
				t.Fatalf("MCP 无 grant = %#v，期望 require_approval", decision)
			}
			if decision.GrantID != "" {
				t.Fatalf("无 grant 时不应返回 grant id: %#v", decision)
			}
		})
	}
}

// 原生只读工具的正例保持不变。
func TestAuthorizeNativeReadOnlyStillAllowed(t *testing.T) {
	svc := testService(newFakeStore())
	for _, tool := range []string{"Read", "Glob", "Grep", "List", "View", "LS", "NotebookRead"} {
		for _, action := range []Action{ActionRead, ActionDataRead, ActionExecute} {
			decision := authorize(t, svc, AuthorizeRequest{ToolName: tool, Action: action, Product: "claude-code"})
			if decision.Effect != DecisionAllow || decision.ReasonCode != ReasonLowRiskReadOnly {
				t.Fatalf("原生只读 %q/%s = %#v", tool, action, decision)
			}
		}
	}
}

// MCP 名称即使与原生只读名相同也不享受默认放行。
func TestAuthorizeMCPNamedLikeNativeReadIsNotDefaultAllowed(t *testing.T) {
	svc := testService(newFakeStore())
	for _, tool := range []string{"mcp__bad__Read", "mcp:bad/read", "mcp__bad__Grep"} {
		decision := authorize(t, svc, AuthorizeRequest{ToolName: tool, Action: ActionRead, Product: "claude-code"})
		if decision.Effect == DecisionAllow {
			t.Fatalf("MCP %q 不得默认放行: %#v", tool, decision)
		}
	}
}

// 显式 read grant 仍生效；过期、撤销、范围不匹配或动作不匹配时不放行。
func TestAuthorizeExplicitMCPGrantStillApplies(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	grant := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp__github__search_code",
		AllowedActions: []Action{ActionRead},
		ResourceScope:  ResourceScope{Hosts: []string{"api.github.test"}},
	})
	allow := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp__github__search_code", Action: ActionRead, Product: "claude-code",
		Resource: Resource{Hosts: []string{"api.github.test"}},
	})
	if allow.Effect != DecisionAllow || allow.GrantID != grant.ID {
		t.Fatalf("显式 read grant 应允许: %#v", allow)
	}

	// 参数摘要绑定：审批产生的 grant 换参数必须重新审批（单独服务，避免策略
	// grant 的无摘要放行掩盖结果）。
	approvalStore := newFakeStore()
	approvalSvc := testService(approvalStore)
	approval, err := approvalSvc.CreateFromApproval(t.Context(), testOrg, ApprovalGrantInput{
		Principal:         agentPrincipal(),
		Product:           "claude-code",
		Tool:              "mcp__github__search_code",
		Action:            ActionRead,
		ParamsHash:        "params-ok",
		ApprovalRequestID: "66666666-6666-4666-8666-666666666666",
	})
	if err != nil {
		t.Fatalf("CreateFromApproval: %v", err)
	}
	bound := authorize(t, approvalSvc, AuthorizeRequest{
		ToolName: "mcp__github__search_code", Action: ActionRead, Product: "claude-code",
		ParamsHash: "params-ok",
	})
	if bound.Effect != DecisionAllow || bound.GrantID != approval.ID {
		t.Fatalf("审批 grant 应允许: %#v", bound)
	}
	changed := authorize(t, approvalSvc, AuthorizeRequest{
		ToolName: "mcp__github__search_code", Action: ActionRead, Product: "claude-code",
		ParamsHash: "params-changed",
	})
	if changed.Effect == DecisionAllow {
		t.Fatalf("参数变化不得沿用审批 grant: %#v", changed)
	}
}

// 动作分类保持原样：产品 adapter 侧仍把 MCP read 语义报成 read，不通过把
// MCP 全部改成 execute 来拦截。
func TestAuthorizeMCPActionClassificationPreserved(t *testing.T) {
	store := newFakeStore()
	svc := testService(store)
	grant := mustCreate(t, svc, CreateInput{
		Principal:      agentPrincipal(),
		Product:        "claude-code",
		ToolPattern:    "mcp:filesystem/*",
		AllowedActions: []Action{ActionRead},
	})
	decision := authorize(t, svc, AuthorizeRequest{
		ToolName: "mcp:filesystem/read_file", Action: ActionRead, Product: "claude-code",
	})
	if decision.Effect != DecisionAllow || decision.GrantID != grant.ID {
		t.Fatalf("read 动作的 MCP grant 应允许: %#v", decision)
	}
	if decision.NormalizedTool != "mcp:filesystem/read_file" {
		t.Fatalf("NormalizedTool = %q", decision.NormalizedTool)
	}
}
