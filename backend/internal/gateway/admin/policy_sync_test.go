package admin

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
	"github.com/UzJu/Axivow/backend/internal/gateway/routing"
)

func policySyncSource(detectors []dlp.Detector, rules []inspect.Rule) func(context.Context) ([]dlp.Detector, []inspect.Rule, error) {
	return func(context.Context) ([]dlp.Detector, []inspect.Rule, error) {
		return detectors, rules, nil
	}
}

// TestSyncPolicyMarksDirtyOnlyOnChange 覆盖敏感策略发布后的网关同步：规则没变
// 时不应制造待发布状态；规则变化（例如观察改拦截）必须标记待发布，供控制台
// 提示操作员发布新的签名 Bundle。
func TestSyncPolicyMarksDirtyOnlyOnChange(t *testing.T) {
	detectors := []dlp.Detector{{
		Category: "cloud.aws_access_key", Name: "AWS access key",
		Pattern: `AKIA[0-9A-Z]{16}`, Validator: "none", Enabled: true,
	}}
	alertRules := []inspect.Rule{{
		ID: "cloud.aws_access_key-request", Detector: "cloud.aws_access_key",
		Direction: "request", Action: "alert", Mode: "observe",
	}}
	s := New([]byte("server-secret"))
	s.SetPolicySource(policySyncSource(detectors, alertRules))
	if err := s.LoadPolicy(context.Background()); err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}
	if s.PublishStatus(context.Background()).Dirty {
		t.Fatal("启动加载且没有已持久化 Bundle 时不应标记待发布")
	}
	if err := s.SyncPolicy(context.Background()); err != nil {
		t.Fatalf("SyncPolicy: %v", err)
	}
	if s.PublishStatus(context.Background()).Dirty {
		t.Fatal("规则未变化时策略发布后不应标记待发布")
	}

	blockRules := []inspect.Rule{{
		ID: "cloud.aws_access_key-request", Detector: "cloud.aws_access_key",
		Direction: "request", Action: "block",
	}}
	s.SetPolicySource(policySyncSource(detectors, blockRules))
	if err := s.SyncPolicy(context.Background()); err != nil {
		t.Fatalf("SyncPolicy: %v", err)
	}
	if !s.PublishStatus(context.Background()).Dirty {
		t.Fatal("规则变化后必须标记待发布，否则控制台会显示旧 Bundle 仍是最新")
	}
}

// TestPublishRefreshesPolicySnapshot 覆盖 Key 创建/禁用触发的自动发布：平台策略
// 在进程启动后变化时，发布必须重新读取策略源并签出当前规则，而不是启动快照。
func TestPublishRefreshesPolicySnapshot(t *testing.T) {
	sig := newCountingSigner(t)
	detectors := []dlp.Detector{{
		Category: "cloud.aws_access_key", Name: "AWS access key",
		Pattern: `AKIA[0-9A-Z]{16}`, Validator: "none", Enabled: true,
	}}
	alertRules := []inspect.Rule{{
		ID: "cloud.aws_access_key-request", Detector: "cloud.aws_access_key",
		Direction: "request", Action: "alert", Mode: "observe",
	}}
	s := New([]byte("server-secret"))
	s.SetPolicySource(policySyncSource(detectors, alertRules))
	if err := s.LoadPolicy(context.Background()); err != nil {
		t.Fatalf("LoadPolicy: %v", err)
	}

	blockRules := []inspect.Rule{{
		ID: "cloud.aws_access_key-request", Detector: "cloud.aws_access_key",
		Direction: "request", Action: "block",
	}}
	s.SetPolicySource(policySyncSource(detectors, blockRules))
	rev, err := s.publishRevision(context.Background(), sig)
	if err != nil {
		t.Fatalf("publishRevision: %v", err)
	}
	bundle, err := policy.Parse(rev.Raw)
	if err != nil {
		t.Fatalf("解析已签名 Bundle: %v", err)
	}
	if len(bundle.Rules) != 1 || bundle.Rules[0].Action != "block" {
		t.Fatalf("Bundle 规则 = %+v，期望发布时刷新后的 block 规则", bundle.Rules)
	}
	if s.PublishStatus(context.Background()).Dirty {
		t.Fatal("完成发布后不应保留待发布状态")
	}
}

func TestPolicySnapshotDiffers(t *testing.T) {
	detectors := []dlp.Detector{{Category: "cloud.aws_access_key", Pattern: "AKIA"}}
	rules := []inspect.Rule{{ID: "r1", Detector: "cloud.aws_access_key", Direction: "request", Action: "alert"}}
	persisted := &policy.Bundle{Detectors: detectors, Rules: rules}

	if policySnapshotDiffers(nil, detectors, rules) {
		t.Fatal("没有已持久化 Bundle 不算漂移")
	}
	if policySnapshotDiffers(persisted, detectors, rules) {
		t.Fatal("规则一致时不算漂移")
	}
	changed := []inspect.Rule{{ID: "r1", Detector: "cloud.aws_access_key", Direction: "request", Action: "block"}}
	if !policySnapshotDiffers(persisted, detectors, changed) {
		t.Fatal("规则变化必须识别为漂移")
	}
	if !policySnapshotDiffers(persisted, []dlp.Detector{{Category: "other"}}, rules) {
		t.Fatal("检测器变化必须识别为漂移")
	}
}

// TestPublishReportsStrictStreamingConstraint 证明 block 规则与非严格缓冲路由
// 冲突时，发布接口返回可执行的原因，而不是笼统的 publish_failed。
func TestPublishReportsStrictStreamingConstraint(t *testing.T) {
	s := New([]byte("server-secret"))
	detectors, rules := blockRuleConfig()
	if err := s.SetConfig([]routing.Route{{
		Hosts: []string{"api.openai.com"}, Paths: []string{"/v1"}, Provider: "openai",
		StreamingProfile: "experience",
	}}, nil, detectors, rules); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	h := s.Handler(newCountingSigner(t))
	rec := serve(t, h, http.MethodPost, "/api/v1/gateway/policy/publish", "")
	if rec.Code != http.StatusConflict {
		t.Fatalf("publish status = %d，期望 409: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "strict streamingProfile") {
		t.Fatalf("publish body 缺少可执行原因: %s", rec.Body.String())
	}
}
