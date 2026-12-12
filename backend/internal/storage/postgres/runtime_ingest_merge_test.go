package postgres

import "testing"

// A SessionEnd deep job and a later continuous event must merge into the deep
// job; a continuous batch must never supersede a pending deep job.
func TestMergeJudgmentEntriesKeepsDeepTrigger(t *testing.T) {
	entries := []continuousJudgmentEntry{
		{EventID: "e1", SessionID: "s1", TriggerKind: "session_event"},
		{EventID: "e2", SessionID: "s1", TriggerKind: "session_end"},
		{EventID: "e3", SessionID: "s2", TriggerKind: "session_event"},
	}
	merged, all, deep := mergeJudgmentEntries(entries, "session_event")
	if len(merged) != 2 {
		t.Fatalf("merged=%+v", merged)
	}
	bySession := map[string]continuousJudgmentEntry{}
	for _, entry := range merged {
		bySession[entry.SessionID] = entry
	}
	if bySession["s1"].TriggerKind != "session_end" || bySession["s1"].EventID != "e2" {
		t.Fatalf("deep 任务必须胜过连续任务: %+v", bySession["s1"])
	}
	if bySession["s2"].TriggerKind != "session_event" {
		t.Fatalf("连续任务不得被改写: %+v", bySession["s2"])
	}
	if len(all) != 2 {
		t.Fatalf("allSessions=%v", all)
	}
	if len(deep) != 1 || deep[0] != "s1" {
		t.Fatalf("deepSessions=%v", deep)
	}
}

// Even when the continuous event arrives last within one batch, the deep entry
// still wins: arrival order must not decide which session analysis runs.
func TestMergeJudgmentEntriesDeepWinsRegardlessOfOrder(t *testing.T) {
	entries := []continuousJudgmentEntry{
		{EventID: "e2", SessionID: "s1", TriggerKind: "session_end"},
		{EventID: "e1", SessionID: "s1", TriggerKind: "session_event"},
	}
	merged, _, deep := mergeJudgmentEntries(entries, "")
	if len(merged) != 1 || merged[0].TriggerKind != "session_end" {
		t.Fatalf("merged=%+v", merged)
	}
	if len(deep) != 1 || deep[0] != "s1" {
		t.Fatalf("deepSessions=%v", deep)
	}
}
