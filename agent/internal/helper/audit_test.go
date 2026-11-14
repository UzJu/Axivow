package helper

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestDenyDecisionIsWrittenOncePerTarget(t *testing.T) {
	opts, recs := auditTestOptions(t)
	audit := DecisionAudit{Product: "claude-code", EventName: "PreToolUse", SessionID: "s1",
		InstanceID: "inst", Reason: "tool authorization denied", Trigger: FailureAuthorizeDenied}
	recordDenyDecision(opts, audit, bashPayload)
	recordDenyDecision(opts, audit, bashPayload)
	got := filterName(recs(), "AxivowPolicyDecision")
	if len(got) != 1 {
		t.Fatalf("同一目标只允许一条决策记录，实际 %d", len(got))
	}
	fields := got[0].Fields
	if fields["action"] != "denied" || fields["execution_status"] != "enforced" {
		t.Fatalf("Claude Code deny 字段错误: %+v", fields)
	}
	if fields["failure_trigger"] != "authorization_denied" {
		t.Fatalf("failure_trigger 缺失: %+v", fields)
	}
}

func TestGapStormIsAggregated(t *testing.T) {
	opts, recs := auditTestOptions(t)
	base := time.Unix(1700000000, 0)
	auditNow = func() time.Time { return base }
	defer func() { auditNow = time.Now }()
	for i := 0; i < 50; i++ {
		recordDegradedGap(opts, "claude-code", "PreToolUse", "s1", "inst", "judge_failure_fail_open", "x")
	}
	auditNow = func() time.Time { return base.Add(11 * time.Second) }
	recordDegradedGap(opts, "claude-code", "PreToolUse", "s1", "inst", "judge_failure_fail_open", "x")
	gaps := filterName(recs(), "AxivowCoverageGap")
	if len(gaps) != 2 {
		t.Fatalf("10s 窗口应聚合为 2 条（首条 + 窗口结束），实际 %d", len(gaps))
	}
	if got := gaps[1].Fields["suppressed_count"]; got != float64(49) && got != 49 {
		t.Fatalf("suppressed_count=%v 期望 49", got)
	}
}

func TestRecordGapAuditIsExported(t *testing.T) {
	opts, recs := auditTestOptions(t)
	RecordGapAudit(opts, adapter.ProductID("claude-code"), "PreToolUse", "s1", "inst", "hook_input_unchecked", "x")
	if got := filterName(recs(), runtime.CoverageGapEventName); len(got) != 1 {
		t.Fatalf("导出的缺口写入必须落盘，实际 %d", len(got))
	}
}

var _ = adapter.ProductID("claude-code")

// auditTestOptions 提供临时 spool 与策略路径，recs 每次读取当前 spool 记录。
func auditTestOptions(t *testing.T) (Options, func() []runtime.EventRecord) {
	t.Helper()
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	opts := Options{PolicyPath: filepath.Join(dir, "policy.json"), SpoolPath: spool}
	return opts, func() []runtime.EventRecord {
		recs, _, err := runtime.ReadEventRecords(spool, 0)
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
}

func filterName(recs []runtime.EventRecord, name string) []runtime.EventRecord {
	out := make([]runtime.EventRecord, 0, len(recs))
	for _, rec := range recs {
		if rec.NativeEventName == name {
			out = append(out, rec)
		}
	}
	return out
}
