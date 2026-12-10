package judgment

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// The queue no longer freezes shadow=true, so failure rows persisted before a
// product plan is resolved must still carry the organization's async shadow
// switch.
func TestWorkerFailureJudgmentKeepsAsyncShadow(t *testing.T) {
	store := &fakeJudgmentStore{job: Job{
		ID: "job-1", OrganizationID: "org-1", TriggerKind: TriggerSessionEvent,
	}}
	runner := &Runner{Store: store, Config: Config{ShadowEnabled: true}}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved=%d", len(store.saved))
	}
	if !store.saved[0].Shadow || store.saved[0].Status != StatusFailed {
		t.Fatalf("失败研判必须保留异步影子标记: %+v", store.saved[0])
	}
}

// Once the alert is resolved, a shadow detection plan marks failure rows
// shadow even when the async switch is off.
func TestWorkerFailureJudgmentHonorsPlanShadow(t *testing.T) {
	store := &fakeJudgmentStore{
		job: Job{ID: "job-1", OrganizationID: "org-1", AlertID: "a1", SessionID: "s1",
			TriggerKind: TriggerSessionEvent},
		alerts:    map[string]runtime.Alert{"a1": {Scope: runtime.AlertScope{AgentProduct: "claude-code"}}},
		eventsErr: errors.New("db down"),
	}
	runner := &Runner{Store: store, Config: Config{}}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 || store.saved[0].Status != StatusFailed {
		t.Fatalf("saved=%+v", store.saved)
	}
	if !store.saved[0].Shadow {
		t.Fatalf("影子计划必须传导到失败研判: %+v", store.saved[0])
	}
}

// Disabling async detection stops pending automatic jobs instead of letting
// them keep analyzing and publishing alerts.
func TestWorkerSkipsPendingJobsWhenAsyncDisabled(t *testing.T) {
	store := &fakeJudgmentStore{job: Job{
		ID: "job-1", OrganizationID: "org-1", SessionID: "s1", TriggerKind: TriggerSessionEvent,
	}}
	runner := &Runner{Store: store, Config: Config{AsyncEnabled: false, ShadowEnabled: true}, orgSettingsLoaded: true}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved=%d", len(store.saved))
	}
	got := store.saved[0]
	if got.Status != StatusSkipped || got.ErrorCode != "async_disabled" {
		t.Fatalf("异步关闭后应跳过在途任务: %+v", got)
	}
	if !strings.Contains(got.Rationale, "异步检测已关闭") || !got.Shadow {
		t.Fatalf("跳过原因与影子标记不正确: %+v", got)
	}
}

// A manual re-judge (policy_decision) is an explicit administrator action and
// still runs while async detection is off.
func TestWorkerRunsManualRejudgeWhenAsyncDisabled(t *testing.T) {
	store := &fakeJudgmentStore{job: Job{
		ID: "job-1", OrganizationID: "org-1", TriggerKind: TriggerPolicyDecision,
	}}
	runner := &Runner{Store: store, Config: Config{AsyncEnabled: false}, orgSettingsLoaded: true}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved=%d", len(store.saved))
	}
	if got := store.saved[0]; got.Status != StatusFailed || got.ErrorCode != "session_unavailable" {
		t.Fatalf("手工重判不应被异步开关跳过: %+v", got)
	}
}

// The asynchronous worker has no response path to the Agent: a judgment saved
// there must never carry an enforceable block.
func TestAsyncJudgmentNeverEnforces(t *testing.T) {
	blocked := AsyncJudgmentNeverEnforces(Judgment{
		Enforceable: true, EffectiveAction: string(EffectiveBlock), SemanticsVersion: SemanticsVersion,
	})
	if blocked.Enforceable || blocked.EffectiveAction != string(EffectiveReview) {
		t.Fatalf("异步 block 必须降为不可执行的 review: %+v", blocked)
	}
	allowed := AsyncJudgmentNeverEnforces(Judgment{
		Enforceable: true, EffectiveAction: string(EffectiveAllow), SemanticsVersion: SemanticsVersion,
	})
	if allowed.Enforceable || allowed.EffectiveAction != string(EffectiveAllow) {
		t.Fatalf("异步 allow 只应清除 enforceable: %+v", allowed)
	}
}
