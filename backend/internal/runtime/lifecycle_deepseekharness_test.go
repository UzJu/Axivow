package runtime

import (
	"encoding/json"
	"testing"
	"time"
)

func harnessObservation(eventID, name, runID string, at time.Time, fields map[string]any) HarnessEventObservation {
	var normalized json.RawMessage
	if fields != nil {
		normalized, _ = json.Marshal(fields)
	}
	return HarnessEventObservation{
		EventID:         eventID,
		NativeEventName: name,
		SessionRunID:    runID,
		ObservedAt:      at,
		Normalized:      normalized,
	}
}

func TestLifecycleProjectionEndsOnlyWithDisposedFact(t *testing.T) {
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("e1", HarnessAgentCreated, "run-a", start, nil),
		harnessObservation("e2", "turn/start", "run-a", start.Add(time.Second), nil),
		harnessObservation("e3", "turn/end", "run-a", start.Add(2*time.Second), nil),
		harnessObservation("e4", HarnessAgentStatus, "run-a", start.Add(3*time.Second), map[string]any{"status": "idle"}),
	})
	if projection.Status != SessionActive {
		t.Fatalf("idle/turn end must not end the run, got %s", projection.Status)
	}
	if projection.LifecycleIncomplete {
		t.Fatal("a started run without an end is incomplete evidence, not a lifecycle gap")
	}
	if len(projection.Runs) != 1 || projection.Runs[0].EndObserved {
		t.Fatalf("expected one open run, got %+v", projection.Runs)
	}
}

func TestEndBeforeStartRemainsEnded(t *testing.T) {
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("e2", HarnessAgentDisposed, "run-a", start.Add(5*time.Second), nil),
		harnessObservation("e1", HarnessAgentCreated, "run-a", start, nil),
	})
	if projection.Status != SessionEnded {
		t.Fatalf("out-of-order start must not reopen the run, got %s", projection.Status)
	}
	if projection.EndedAt == nil || !projection.EndedAt.Equal(start.Add(5*time.Second)) {
		t.Fatalf("ended_at must be the source end fact, got %v", projection.EndedAt)
	}
}

func TestLateOldRunEndDoesNotEndResumedRun(t *testing.T) {
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", start, nil),
		harnessObservation("b1", HarnessAgentCreated, "run-b", start.Add(time.Minute), nil),
		// run A 的结束在 run B 开始之后才到达。
		harnessObservation("a2", HarnessAgentDisposed, "run-a", start.Add(2*time.Minute), nil),
	})
	if projection.Status != SessionResumed {
		t.Fatalf("a late old-run end must not end the resumed run, got %s", projection.Status)
	}
	if projection.EndedAt != nil {
		t.Fatalf("session must stay open while run-b is open, got ended_at %v", projection.EndedAt)
	}
	runs := map[string]HarnessRunProjection{}
	for _, run := range projection.Runs {
		runs[run.RunID] = run
	}
	if !runs["run-a"].EndObserved || runs["run-b"].EndObserved {
		t.Fatalf("runs must be projected independently, got %+v", projection.Runs)
	}
}

func TestMultipleOpenRunsRemainUncertain(t *testing.T) {
	start := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", start, nil),
		harnessObservation("b1", HarnessAgentCreated, "run-b", start.Add(time.Minute), nil),
	})
	if projection.Status != SessionResumed {
		t.Fatalf("expected resumed while two runs stay open, got %s", projection.Status)
	}
	if projection.LifecycleIncomplete {
		t.Fatal("two opened runs are observable facts, not missing evidence")
	}
	// 不按时间猜测 superseded：两个 run 都保持 active。
	for _, run := range projection.Runs {
		if run.Status != "active" {
			t.Fatalf("no run may be superseded by guesswork, got %+v", projection.Runs)
		}
	}
}

func TestSessionCreatedFromFirstMessageWithoutStart(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("m1", "user/message", "run-a", at, map[string]any{
			"start_observed":       false,
			"lifecycle_incomplete": true,
		}),
	})
	if projection.Status != SessionActive {
		t.Fatalf("a session seen only through a message stays active, got %s", projection.Status)
	}
	if !projection.LifecycleIncomplete {
		t.Fatal("a partial run must be marked incomplete")
	}
	if len(projection.Runs) != 1 || projection.Runs[0].StartObserved {
		t.Fatalf("partial run must not fabricate a start, got %+v", projection.Runs)
	}
	if projection.Runs[0].Reason != harnessRunEndPartial {
		t.Fatalf("partial run reason = %q", projection.Runs[0].Reason)
	}
}

func TestDuplicateLifecycleEventIsIdempotent(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	events := []HarnessEventObservation{
		harnessObservation("e1", HarnessAgentCreated, "run-a", at, nil),
		harnessObservation("e2", HarnessAgentDisposed, "run-a", at.Add(time.Minute), nil),
	}
	once := ProjectHarnessLifecycle(events)
	twice := ProjectHarnessLifecycle(append(append([]HarnessEventObservation(nil), events...), events...))
	if once.Status != SessionEnded || twice.Status != SessionEnded {
		t.Fatalf("repeated lifecycle facts must stay ended: %s / %s", once.Status, twice.Status)
	}
	if !once.EndedAt.Equal(*twice.EndedAt) {
		t.Fatalf("a repeated end must not move ended_at: %v vs %v", once.EndedAt, twice.EndedAt)
	}
}

func TestStoreDetachedClosesOnlyItsRun(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", at, nil),
		harnessObservation("b1", HarnessAgentCreated, "run-b", at.Add(time.Minute), nil),
		harnessObservation("b2", HarnessSessionDisposed, "run-b", at.Add(2*time.Minute), nil),
	})
	if projection.Status != SessionResumed {
		t.Fatalf("closing one mounted context must not end the session, got %s", projection.Status)
	}
	for _, run := range projection.Runs {
		switch run.RunID {
		case "run-a":
			if run.EndObserved {
				t.Fatal("run-a must stay open")
			}
		case "run-b":
			if !run.EndObserved || run.Reason != harnessRunEndStoreDetached {
				t.Fatalf("run-b must end with store_detached reason, got %+v", run)
			}
		}
	}
}

func TestUnattributedEvidencePreventsEnded(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", at, nil),
		harnessObservation("a2", HarnessAgentDisposed, "run-a", at.Add(time.Minute), nil),
		// 未归属的生命周期证据：所有 run 都结束了，仍不能显示 ended。
		harnessObservation("x1", HarnessSessionDisposed, "", at.Add(2*time.Minute), nil),
	})
	if projection.Status == SessionEnded {
		t.Fatal("unattributed lifecycle evidence must keep the end unknown")
	}
	if projection.EndedAt != nil {
		t.Fatalf("ended_at must stay nil while evidence is incomplete: %v", projection.EndedAt)
	}
	if !projection.LifecycleIncomplete {
		t.Fatal("unattributed evidence must be reported")
	}
}

func TestCwdFilledFromLatestNonEmpty(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", at, map[string]any{"cwd": "/first"}),
		harnessObservation("a2", "user/message", "run-a", at.Add(time.Minute), map[string]any{"cwd": ""}),
		harnessObservation("a3", "user/message", "run-a", at.Add(2*time.Minute), map[string]any{"cwd": "/second"}),
	})
	if projection.Cwd != "/second" {
		t.Fatalf("cwd = %q, want the latest non-empty value", projection.Cwd)
	}
}

func TestUnattributedSessionDisposedIsGapNotEnd(t *testing.T) {
	at := time.Date(2026, 11, 1, 10, 0, 0, 0, time.UTC)
	projection := ProjectHarnessLifecycle([]HarnessEventObservation{
		harnessObservation("a1", HarnessAgentCreated, "run-a", at, nil),
		harnessObservation("x1", HarnessSessionDisposed, "", at.Add(time.Minute), nil),
	})
	if projection.Status != SessionActive {
		t.Fatalf("an unattributable dispose must not end a run, got %s", projection.Status)
	}
	if !projection.LifecycleIncomplete {
		t.Fatal("unattributed lifecycle evidence must be reported as a gap")
	}
}
