package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/policy"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

const samplePolicyYAML = `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: redact-outbound-secrets
spec:
  mode: observe
`

func TestPolicyPublishAndRollback(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	pol, err := store.CreatePolicy(ctx, orgID, "redact-outbound-secrets", policy.CategoryRuntime)
	if err != nil {
		t.Fatalf("CreatePolicy: %v", err)
	}
	if pol.Status != policy.StatusDraft {
		t.Fatalf("初始状态 = %q，期望 draft", pol.Status)
	}
	if pol.Category != policy.CategoryRuntime {
		t.Fatalf("默认分类 = %q，期望 runtime", pol.Category)
	}
	byCategory, err := store.GetPolicyByCategory(ctx, orgID, policy.CategoryRuntime)
	if err != nil {
		t.Fatalf("GetPolicyByCategory: %v", err)
	}
	if byCategory.ID != pol.ID {
		t.Fatalf("按分类查询返回 %s，期望 %s", byCategory.ID, pol.ID)
	}
	if _, err := store.GetPolicyByCategory(ctx, orgID, policy.CategorySensitiveData); !errors.Is(err, policy.ErrNotFound) {
		t.Fatalf("不存在的分类应返回 ErrNotFound，实际 %v", err)
	}

	rev, err := store.UpsertRevision(ctx, orgID, pol.ID, 1, samplePolicyYAML, "hash-1")
	if err != nil {
		t.Fatalf("UpsertRevision: %v", err)
	}
	if rev.Revision != 1 {
		t.Fatalf("revision = %d，期望 1", rev.Revision)
	}
	if _, ok, err := store.PublishedRevision(ctx, orgID, pol.ID); err != nil || ok {
		t.Fatalf("未发布时 PublishedRevision = ok %v, err %v", ok, err)
	}

	published, err := store.PublishRevision(ctx, orgID, pol.ID, 1, policy.ModeObserve)
	if err != nil {
		t.Fatalf("PublishRevision: %v", err)
	}
	if published.Status != policy.StatusObservePublished || published.Mode != policy.ModeObserve {
		t.Fatalf("发布后状态 = %q / 模式 = %q", published.Status, published.Mode)
	}
	publishedRevision, ok, err := store.PublishedRevision(ctx, orgID, pol.ID)
	if err != nil || !ok || publishedRevision.Revision != 1 {
		t.Fatalf("PublishedRevision = %+v, ok %v, err %v", publishedRevision, ok, err)
	}

	rollback, err := store.Rollback(ctx, orgID, pol.ID, 1)
	if err != nil {
		t.Fatalf("Rollback: %v", err)
	}
	if rollback.Revision != 2 {
		t.Fatalf("回滚生成 revision = %d，期望 2", rollback.Revision)
	}
	if rollback.PolicyYAML != samplePolicyYAML {
		t.Fatal("回滚版本未复制目标版本的 YAML")
	}
	// Rollback only creates revision 2; it is not published until an explicit
	// publish step, so agents still receive revision 1.
	stillPublished, ok, err := store.PublishedRevision(ctx, orgID, pol.ID)
	if err != nil || !ok || stillPublished.Revision != 1 {
		t.Fatalf("回滚后 PublishedRevision = %+v, ok %v, err %v", stillPublished, ok, err)
	}
}

func TestControlActionIdempotency(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	action := runtime.Action{
		Type:           "kill_switch",
		TargetType:     "endpoint",
		TargetID:       "00000000-0000-4000-8000-00000000000a",
		Status:         runtime.ActionRequested,
		Reason:         "test",
		IdempotencyKey: "key-1",
	}
	if _, err := store.CreateAction(ctx, orgID, action); err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	// A duplicate idempotency key must be refused.
	if _, err := store.CreateAction(ctx, orgID, action); err == nil {
		t.Fatal("重复幂等键应被拒绝")
	}

	actions, _, err := store.ListActions(ctx, orgID, runtime.ActionListFilter{Limit: 100})
	if err != nil {
		t.Fatalf("ListActions: %v", err)
	}
	if len(actions) != 1 {
		t.Fatalf("动作数 = %d，期望 1", len(actions))
	}
}

// TestPublishedPolicyBundle 验证 runtime 与 sensitive_data 各自发布后组合成
// 一个 bundle，未发布分类使用默认 section，且任一分类发布都会改变 bundle
// version。该用例使用共享测试库，必须串行运行。
func TestPublishedPolicyBundle(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	// 模拟迁移前已存在、从未保存运行时研判设置的组织：异步与影子关闭。
	// 新组织默认异步开启，但本用例验证旧组织的发布契约。
	legacy := judgment.DefaultSettings()
	legacy.AsyncEnabled = false
	legacy.ShadowEnabled = false
	if _, err := store.SaveJudgmentSettings(ctx, orgID, legacy); err != nil {
		t.Fatalf("SaveJudgmentSettings(legacy): %v", err)
	}

	// 两个分类都未发布：ok=false。
	if _, _, ok, err := store.PublishedPolicyBundle(ctx, orgID); err != nil || ok {
		t.Fatalf("未发布时 bundle = ok %v, err %v，期望 ok=false", ok, err)
	}

	runtimePolicy, err := store.CreatePolicy(ctx, orgID, "运行时防护", policy.CategoryRuntime)
	if err != nil {
		t.Fatalf("CreatePolicy(runtime): %v", err)
	}
	runtimeYAML := samplePolicyYAML
	if _, err := store.UpsertRevision(ctx, orgID, runtimePolicy.ID, 1, runtimeYAML, "runtime-hash-1"); err != nil {
		t.Fatalf("UpsertRevision(runtime): %v", err)
	}
	if _, err := store.PublishRevision(ctx, orgID, runtimePolicy.ID, 1, policy.ModeObserve); err != nil {
		t.Fatalf("PublishRevision(runtime): %v", err)
	}

	// 只有 runtime 发布：sensitive 使用默认 section。
	yamlText, version, ok, err := store.PublishedPolicyBundle(ctx, orgID)
	if err != nil || !ok {
		t.Fatalf("PublishedPolicyBundle = ok %v, err %v", ok, err)
	}
	// The version carries an optional short content hash so overwriting a
	// revision still triggers redelivery; both forms are valid.
	if version != "bundle-1-none" && !strings.HasPrefix(version, "bundle-1-none-") {
		t.Fatalf("version = %q，期望 bundle-1-none 或 bundle-1-none-<hash>", version)
	}
	bundle, err := dlp.ParsePolicyBundle(yamlText)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Mode != dlp.ModeObserve {
		t.Fatalf("runtime section must be rule-free = %+v", bundle.Runtime)
	}
	if bundle.Sensitive.Mode != dlp.ModeObserve || len(bundle.Sensitive.Detectors) != 0 ||
		len(bundle.Sensitive.Rules) != 0 || bundle.Sensitive.CaptureOriginal {
		t.Fatalf("未发布的 sensitive section 应为默认值: %+v", bundle.Sensitive)
	}

	sensitivePolicy, err := store.CreatePolicy(ctx, orgID, "敏感信息防护", policy.CategorySensitiveData)
	if err != nil {
		t.Fatalf("CreatePolicy(sensitive): %v", err)
	}
	sensitiveYAML, err := dlp.RenderPolicyYAMLWithCapture("敏感信息防护", dlp.ModeBlock, []string{"claude-code"},
		[]dlp.Detector{{Category: "pii.email", Pattern: `[a-z]+@[a-z]+\.[a-z]+`, Validator: dlp.ValidatorNone, Enabled: true}},
		[]dlp.Rule{{ID: "rule-1", Priority: 100, Event: "PreToolUse", Field: "tool_input", Detector: "pii.email", Action: dlp.ActionDeny}},
		true)
	if err != nil {
		t.Fatalf("RenderPolicyYAMLWithCapture: %v", err)
	}
	if _, err := store.UpsertRevision(ctx, orgID, sensitivePolicy.ID, 1, sensitiveYAML, "sensitive-hash-1"); err != nil {
		t.Fatalf("UpsertRevision(sensitive): %v", err)
	}
	if _, err := store.PublishRevision(ctx, orgID, sensitivePolicy.ID, 1, policy.ModeBlock); err != nil {
		t.Fatalf("PublishRevision(sensitive): %v", err)
	}

	// 两个分类都发布：bundle 同时包含两个 section，mode 独立。
	yamlText, version, ok, err = store.PublishedPolicyBundle(ctx, orgID)
	if err != nil || !ok {
		t.Fatalf("PublishedPolicyBundle = ok %v, err %v", ok, err)
	}
	if version != "bundle-1-1" && !strings.HasPrefix(version, "bundle-1-1-") {
		t.Fatalf("version = %q，期望 bundle-1-1 或 bundle-1-1-<hash>", version)
	}
	bundle, err = dlp.ParsePolicyBundle(yamlText)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Mode != dlp.ModeObserve || bundle.Sensitive.Mode != dlp.ModeBlock {
		t.Fatalf("runtime/sensitive mode = %q/%q，期望 observe/block", bundle.Runtime.Mode, bundle.Sensitive.Mode)
	}
	if len(bundle.Sensitive.Detectors) != 1 || len(bundle.Sensitive.Rules) != 0 || !bundle.Sensitive.CaptureOriginal {
		t.Fatalf("sensitive section = %+v", bundle.Sensitive)
	}

	// runtime 发布新 revision 后 bundle version 必须变化，sensitive 不受影响。
	runtimeYAML2 := `apiVersion: axivow/v1
kind: RuntimePolicy
metadata:
  name: 运行时防护
spec:
  mode: block
`
	if _, err := store.UpsertRevision(ctx, orgID, runtimePolicy.ID, 2, runtimeYAML2, "runtime-hash-2"); err != nil {
		t.Fatalf("UpsertRevision(runtime rev2): %v", err)
	}
	if _, err := store.PublishRevision(ctx, orgID, runtimePolicy.ID, 2, policy.ModeBlock); err != nil {
		t.Fatalf("PublishRevision(runtime rev2): %v", err)
	}
	_, version, ok, err = store.PublishedPolicyBundle(ctx, orgID)
	if err != nil || !ok {
		t.Fatalf("PublishedPolicyBundle after republish = ok %v, err %v", ok, err)
	}
	if version != "bundle-2-1" && !strings.HasPrefix(version, "bundle-2-1-") {
		t.Fatalf("runtime 重新发布后 version = %q，期望 bundle-2-1 或 bundle-2-1-<hash>", version)
	}

	// 旧单策略读取保留，用于兼容。
	if _, _, ok, err := store.PublishedPolicy(ctx, orgID); err != nil || !ok {
		t.Fatalf("PublishedPolicy 兼容读取 = ok %v, err %v", ok, err)
	}
}

// TestPublishedPolicyBundleOnlyAsyncIncludesJudgment 验证只开启异步研判时仍会
// 下发 judgment section：sync.enabled 保持 false（不改变同步模型语义），但
// 组织设置的风险阈值随 bundle 下发，供端点按异步结果本地拦截。
func TestPublishedPolicyBundleOnlyAsyncIncludesJudgment(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")

	settings := judgment.DefaultSettings()
	settings.Enabled = false
	settings.AsyncEnabled = true
	settings.RiskBlockThreshold = 70
	if _, err := store.SaveJudgmentSettings(ctx, orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}

	// 两个策略分类都未发布，但异步研判已配置：仍要生成 bundle。
	yamlText, version, ok, err := store.PublishedPolicyBundle(ctx, orgID)
	if err != nil || !ok {
		t.Fatalf("仅异步研判时 bundle = ok %v, err %v，期望 ok=true", ok, err)
	}
	if !strings.Contains(version, "-on-") {
		t.Fatalf("version = %q，期望包含研判设置标记", version)
	}
	bundle, err := dlp.ParsePolicyBundle(yamlText)
	if err != nil {
		t.Fatalf("ParsePolicyBundle: %v", err)
	}
	if bundle.Runtime.Judgment == nil {
		t.Fatal("仅开启异步研判时 bundle 必须包含 judgment section")
	}
	if bundle.Runtime.Judgment.Sync.Enabled {
		t.Fatal("同步研判关闭时 sync.enabled 必须为 false")
	}
	if bundle.Runtime.Judgment.Sync.RiskBlockThreshold != 70 {
		t.Fatalf("risk_block_threshold = %v，期望 70", bundle.Runtime.Judgment.Sync.RiskBlockThreshold)
	}
	if bundle.Runtime.Mode != dlp.ModeObserve || bundle.Sensitive.Mode != dlp.ModeObserve {
		t.Fatalf("未发布分类应使用默认 observe section: %+v / %+v", bundle.Runtime, bundle.Sensitive)
	}
}
