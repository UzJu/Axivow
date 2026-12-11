package judgment

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// 连续会话研判没有既有告警时，新建告警的 control_point 必须从触发事件回填；
// Agent 信封只携带 native_event_name，不能因此落库为空。
func TestContinuousJudgmentBackfillsControlPointFromTriggerEvent(t *testing.T) {
	store := &fakeJudgmentStore{
		job: Job{
			ID: "job-1", OrganizationID: "org-1", SessionID: "s1",
			EventID: "e1", TriggerKind: TriggerSessionEvent,
		},
		session: runtime.Session{
			ID: "s1", EndpointID: "ep-1", NativeSessionID: "native-1",
			AgentProduct: "claude-code",
		},
		current: runtime.StoredEvent{
			EventID: "e1", NativeEventName: "PostToolUse",
			Normalized: json.RawMessage(`{"tool_name":"Bash","tool_use_id":"toolu_1"}`),
		},
	}
	runner := &Runner{Store: store, Config: Config{}}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved=%d", len(store.saved))
	}
	if got := store.saved[0].ControlPoint; got != "PostToolUse" {
		t.Fatalf("ControlPoint = %q，期望触发事件原生名 PostToolUse", got)
	}
}

// 已有告警的研判继续使用告警自身的 control_point，不能被触发事件覆盖。
func TestExistingAlertJudgmentKeepsAlertControlPoint(t *testing.T) {
	store := &fakeJudgmentStore{
		job: Job{
			ID: "job-1", OrganizationID: "org-1", SessionID: "s1",
			AlertID: "a1", EventID: "e1", TriggerKind: TriggerSessionEvent,
		},
		alerts: map[string]runtime.Alert{
			"a1": {ID: "a1", ControlPoint: "PreToolUse", Scope: runtime.AlertScope{AgentProduct: "claude-code"}},
		},
		current: runtime.StoredEvent{EventID: "e1", NativeEventName: "PostToolUse"},
	}
	runner := &Runner{Store: store, Config: Config{}}

	processed, err := runner.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved=%d", len(store.saved))
	}
	if got := store.saved[0].ControlPoint; got != "PreToolUse" {
		t.Fatalf("ControlPoint = %q，期望保留既有告警的 PreToolUse", got)
	}
}

func TestControlPointForEvent(t *testing.T) {
	cases := []struct {
		name  string
		event runtime.StoredEvent
		want  string
	}{
		{
			name:  "native event name fallback",
			event: runtime.StoredEvent{NativeEventName: "UserPromptSubmit"},
			want:  "UserPromptSubmit",
		},
		{
			name: "normalized control point wins",
			event: runtime.StoredEvent{
				NativeEventName: "AxivowPolicyDecision",
				Normalized:      json.RawMessage(`{"control_point":"PreToolUse"}`),
			},
			want: "PreToolUse",
		},
		{
			name:  "empty event stays unreported",
			event: runtime.StoredEvent{},
			want:  "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := controlPointForEvent(tc.event); got != tc.want {
				t.Fatalf("controlPointForEvent = %q，期望 %q", got, tc.want)
			}
		})
	}

	long := runtime.StoredEvent{NativeEventName: strings.Repeat("x", 200)}
	if got := controlPointForEvent(long); len([]rune(got)) != 128 {
		t.Fatalf("控制点长度 = %d，期望截断到 128", len([]rune(got)))
	}
}
