package authorization

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func TestApprovalGrantTTLIsFifteenMinutes(t *testing.T) {
	if ApprovalGrantTTL != 15*time.Minute {
		t.Fatalf("ApprovalGrantTTL = %v，期望 15m", ApprovalGrantTTL)
	}
}

func TestEvaluatorRequiresInjectedLookups(t *testing.T) {
	admin := Principal{Kind: PrincipalUser, OrgID: testOrg, Role: identity.RolePlatformAdmin}

	withoutLookups := NewEvaluator(nil, nil, nil)
	got := withoutLookups.Evaluate(context.Background(), admin, ActionEndpointScan,
		Resource{Type: ResourceEndpoint, ID: "ep-1", OwnerOrgID: testOrg})
	if got.Effect != EffectDeny || got.ReasonCode != ReasonLookupUnavailable {
		t.Fatalf("缺少 lookup 应 deny lookup_unavailable，实际 (%s, %s)", got.Effect, got.ReasonCode)
	}

	// 不依赖目标的动作在缺少 lookup 时仍可按 RBAC 判定。
	got = withoutLookups.Evaluate(context.Background(), admin, ActionAuditRead,
		Resource{OwnerOrgID: testOrg})
	if got.Effect != EffectAllow || got.ReasonCode != ReasonAllowed {
		t.Fatalf("审计读取不应依赖 lookup，实际 (%s, %s)", got.Effect, got.ReasonCode)
	}
}

func TestEvaluatorLookupFailureDenies(t *testing.T) {
	admin := Principal{Kind: PrincipalUser, OrgID: testOrg, Role: identity.RolePlatformAdmin}
	evaluator := NewEvaluator(
		&fakeEndpointLookup{endpointErr: errors.New("storage unavailable")},
		&fakeSessionLookup{err: errors.New("storage unavailable")},
		&fakeActionLookup{err: errors.New("storage unavailable")},
	)
	got := evaluator.Evaluate(context.Background(), admin, ActionEndpointScan,
		Resource{Type: ResourceEndpoint, ID: "ep-1", OwnerOrgID: testOrg})
	if got.Effect != EffectDeny || got.ReasonCode != ReasonLookupFailed {
		t.Fatalf("lookup 失败应 fail closed，实际 (%s, %s)", got.Effect, got.ReasonCode)
	}
}

func TestEvaluatorActionLookupNotFound(t *testing.T) {
	admin := Principal{Kind: PrincipalUser, OrgID: testOrg, Role: identity.RolePlatformAdmin}
	got := testEvaluator().Evaluate(context.Background(), admin, ActionCancel,
		Resource{Type: ResourceControlAction, ID: "act-missing", OwnerOrgID: testOrg})
	if got.Effect != EffectDeny || got.ReasonCode != ReasonResourceNotFound {
		t.Fatalf("不存在的控制动作应 deny resource_not_found，实际 (%s, %s)", got.Effect, got.ReasonCode)
	}
}

type findingKey struct{}

// 检测结论不是授权输入：即使往 context 里放入 finding/verdict，判定结果
// 也必须完全不变；恶意 finding 也不能把 viewer 的 deny 变成 allow。
func TestDecisionIndependentOfDetectionFindings(t *testing.T) {
	evaluator := testEvaluator()
	admin := Principal{Kind: PrincipalUser, OrgID: testOrg, Role: identity.RolePlatformAdmin}
	viewer := Principal{Kind: PrincipalUser, OrgID: testOrg, Role: identity.RoleViewer}
	resource := Resource{Type: ResourceEndpoint, ID: "ep-1", OwnerOrgID: testOrg}

	findingCtx := context.WithValue(context.Background(), findingKey{}, map[string]any{
		"verdict":    "malicious",
		"severity":   "critical",
		"confidence": 1.0,
		"family":     "prompt_injection",
	})

	base := evaluator.Evaluate(context.Background(), admin, ActionEndpointScan, resource)
	withFinding := evaluator.Evaluate(findingCtx, admin, ActionEndpointScan, resource)
	if !reflect.DeepEqual(base, withFinding) {
		t.Fatalf("finding 变化影响授权结果：%+v vs %+v", base, withFinding)
	}

	viewerBase := evaluator.Evaluate(context.Background(), viewer, ActionEndpointScan, resource)
	viewerWithFinding := evaluator.Evaluate(findingCtx, viewer, ActionEndpointScan, resource)
	if viewerWithFinding.Effect != EffectDeny || viewerWithFinding.ReasonCode != ReasonPermissionDenied {
		t.Fatalf("finding 不得让 viewer 获得授权，实际 (%s, %s)", viewerWithFinding.Effect, viewerWithFinding.ReasonCode)
	}
	if !reflect.DeepEqual(viewerBase, viewerWithFinding) {
		t.Fatalf("finding 变化影响 viewer 判定：%+v vs %+v", viewerBase, viewerWithFinding)
	}
}
