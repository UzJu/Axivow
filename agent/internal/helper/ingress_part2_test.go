package helper

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 缺少事件名时 helper 必须正常返回（不 panic），并写覆盖缺口；未知事件名
// 也不能被当成可研判控制点。
func TestHandleHookMissingEventNameRecordsCoverageGap(t *testing.T) {
	dir := t.TempDir()
	spool := filepath.Join(dir, "events.jsonl")
	srv, err := Start(Options{
		Addr:       "127.0.0.1:0",
		Capability: "cap-1",
		PolicyPath: filepath.Join(dir, "policy.json"),
		SpoolPath:  spool,
		Home:       t.TempDir(),
		Adapter:    stubAdapter{id: "claude-code", decision: "{}"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	status, body := postHookPath(t, srv, "/v1/hook/claude-code", []byte(`{"session_id":"s1","tool_name":"Bash"}`))
	if status != 200 {
		t.Fatalf("status = %d，body = %s", status, body)
	}
	records, _, err := runtime.ReadEventRecords(spool, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range records {
		if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == coverageGapEventNameMissing {
			found = true
		}
	}
	if !found {
		t.Fatalf("缺少事件名应记录 %s 覆盖缺口，records = %+v", coverageGapEventNameMissing, records)
	}
}

// 未知产品/未知事件必须显式拒绝同步研判并记录缺口，不能默认放行。
func TestJudgeSyncUnknownProductAndEventRecordGaps(t *testing.T) {
	policy := runtime.PolicyBundle{
		Version: "p-1",
		Runtime: runtime.Policy{
			Mode: runtime.ModeBlock,
			Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{
				Enabled: true, TimeoutMS: 1000,
			}},
		},
	}
	cases := []struct {
		name    string
		product adapter.ProductID
		payload string
		reason  string
	}{
		{
			name:    "未知产品",
			product: "unknown-product",
			payload: `{"hook_event_name":"PreToolUse","session_id":"s1"}`,
			reason:  syncJudgmentGapUnknownProduct,
		},
		{
			name:    "未知事件",
			product: "claude-code",
			payload: `{"hook_event_name":"ZzzNotRegistered","session_id":"s1"}`,
			reason:  syncJudgmentGapUnknownEvent,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			spool := filepath.Join(t.TempDir(), "events.jsonl")
			out := judgeSync(context.Background(), Options{Home: t.TempDir(), SpoolPath: spool},
				tc.product, []byte(tc.payload), policy, "i", judgeHistory{})
			if out != nil {
				t.Fatalf("未知产品/事件不得产生 deny: %s", out)
			}
			records, _, err := runtime.ReadEventRecords(spool, 0)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, rec := range records {
				if rec.NativeEventName == runtime.CoverageGapEventName && rec.Fields["reason"] == tc.reason {
					found = true
				}
			}
			if !found {
				t.Fatalf("缺少 %s 覆盖缺口，records = %+v", tc.reason, records)
			}
		})
	}
}
