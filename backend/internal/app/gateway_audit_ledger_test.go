package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/audit"
	"github.com/UzJu/Axivow/backend/internal/gateway/admin"
	gatewayaudit "github.com/UzJu/Axivow/backend/internal/gateway/audit"
)

type fakeGatewayLedger struct {
	orgIDs  []string
	entries []audit.Entry
	err     error
}

func (f *fakeGatewayLedger) AppendAuditEvent(_ context.Context, orgID string, e audit.Entry) (audit.Entry, error) {
	f.orgIDs = append(f.orgIDs, orgID)
	f.entries = append(f.entries, e)
	return e, f.err
}

func TestGatewayLedgerAppenderMapsControlEvents(t *testing.T) {
	ledger := &fakeGatewayLedger{}
	appender := newGatewayLedgerAppender(ledger, "org-1")
	now := time.Now().UTC()

	events := []admin.ControlAuditEvent{
		{Event: gatewayaudit.Event{Action: admin.ActionKeyCreate, KeyID: "k1", AppID: "app1", Decision: "allow", OccurredAt: now}, Outcome: admin.ControlOutcomeSucceeded},
		{Event: gatewayaudit.Event{Action: admin.ActionKeyDisable, KeyID: "k1", Decision: "deny"}, Outcome: admin.ControlOutcomeDenied, Reason: "unknown_key"},
		{Event: gatewayaudit.Event{Action: admin.ActionPolicyPublish, Decision: "allow"}, Outcome: admin.ControlOutcomeSucceeded, Version: "7"},
		{Event: gatewayaudit.Event{Action: admin.ActionPolicyRollback, Decision: "allow"}, Outcome: admin.ControlOutcomeSucceeded, Version: "8", SourceRevisionID: 3},
		{Event: gatewayaudit.Event{Action: admin.ActionRequestLogRead, RequestID: "req-1", Decision: "allow"}, Outcome: admin.ControlOutcomeSucceeded},
		{Event: gatewayaudit.Event{Action: admin.ActionTraceContentRead, RequestID: "t1", Decision: "allow"}, Outcome: admin.ControlOutcomeSucceeded},
	}
	for _, ev := range events {
		if err := appender(context.Background(), ev); err != nil {
			t.Fatalf("append %s: %v", ev.Event.Action, err)
		}
	}
	if len(ledger.entries) != len(events) {
		t.Fatalf("ledger 条目 = %d, 期望 %d", len(ledger.entries), len(events))
	}
	for i, orgID := range ledger.orgIDs {
		if orgID != "org-1" {
			t.Fatalf("第 %d 条 orgID = %q", i, orgID)
		}
	}

	create := ledger.entries[0]
	if create.Source != audit.SourceSystem || create.ActorType != "system" || create.ActorID != "system" {
		t.Fatalf("来源/actor 映射错误: %+v", create)
	}
	if create.Action != admin.ActionKeyCreate || create.Outcome != audit.OutcomeSucceeded {
		t.Fatalf("key create action/outcome = %q/%q", create.Action, create.Outcome)
	}
	if create.TargetType != "gateway_key" || create.TargetID != "k1" {
		t.Fatalf("key create target = %q/%q", create.TargetType, create.TargetID)
	}
	if create.Payload["app_id"] != "app1" {
		t.Fatalf("key create payload = %+v", create.Payload)
	}
	if !create.OccurredAt.Equal(now) {
		t.Fatalf("occurred_at = %v, 期望 %v", create.OccurredAt, now)
	}

	disable := ledger.entries[1]
	if disable.Outcome != audit.OutcomeDenied || disable.Reason != "unknown_key" {
		t.Fatalf("key disable outcome/reason = %q/%q", disable.Outcome, disable.Reason)
	}
	if disable.Payload["reason"] != "unknown_key" {
		t.Fatalf("key disable payload = %+v", disable.Payload)
	}

	publish := ledger.entries[2]
	if publish.TargetType != "gateway_policy_revision" || publish.TargetID != "7" {
		t.Fatalf("publish target = %q/%q", publish.TargetType, publish.TargetID)
	}
	if publish.Payload["version"] != "7" {
		t.Fatalf("publish payload = %+v", publish.Payload)
	}

	rollback := ledger.entries[3]
	if rollback.TargetType != "gateway_policy_revision" || rollback.TargetID != "3" {
		t.Fatalf("rollback target = %q/%q", rollback.TargetType, rollback.TargetID)
	}
	if rollback.Payload["source_revision_id"] != 3 || rollback.Payload["version"] != "8" {
		t.Fatalf("rollback payload = %+v", rollback.Payload)
	}

	requestLog := ledger.entries[4]
	if requestLog.TargetType != "gateway_request_log" || requestLog.TargetID != "req-1" || requestLog.RequestID != "req-1" {
		t.Fatalf("request log read 映射错误: %+v", requestLog)
	}
	traceContent := ledger.entries[5]
	if traceContent.TargetType != "gateway_trace_content" || traceContent.TargetID != "t1" {
		t.Fatalf("trace content read 映射错误: %+v", traceContent)
	}
}

func TestGatewayLedgerAppenderUsesEventActor(t *testing.T) {
	ledger := &fakeGatewayLedger{}
	appender := newGatewayLedgerAppender(ledger, "org-1")

	userEvent := admin.ControlAuditEvent{
		Event: gatewayaudit.Event{
			Action: admin.ActionKeyCreate, KeyID: "k1",
			ActorType: admin.ActorKindUser, ActorID: "u-1", ActorName: "alice",
		},
		Outcome: admin.ControlOutcomeSucceeded,
	}
	serviceEvent := admin.ControlAuditEvent{
		Event:   gatewayaudit.Event{Action: admin.ActionKeyDisable, KeyID: "k1"},
		Outcome: admin.ControlOutcomeSucceeded,
	}
	for _, ev := range []admin.ControlAuditEvent{userEvent, serviceEvent} {
		if err := appender(context.Background(), ev); err != nil {
			t.Fatalf("append %s: %v", ev.Event.Action, err)
		}
	}

	user := ledger.entries[0]
	if user.ActorType != "user" || user.ActorID != "u-1" {
		t.Fatalf("用户事件 actor = %q/%q", user.ActorType, user.ActorID)
	}
	if user.ActorSnapshot["username"] != "alice" {
		t.Fatalf("用户事件 actor_snapshot = %+v", user.ActorSnapshot)
	}
	if user.Source != audit.SourceSystem {
		t.Fatalf("source = %q，应保持 system", user.Source)
	}

	system := ledger.entries[1]
	if system.ActorType != "system" || system.ActorID != "system" {
		t.Fatalf("缺失 actor 事件 = %q/%q，期望 system/system", system.ActorType, system.ActorID)
	}
	if len(system.ActorSnapshot) != 0 {
		t.Fatalf("system 事件不应有 actor_snapshot: %+v", system.ActorSnapshot)
	}
}

func TestGatewayLedgerAppenderReturnsLedgerError(t *testing.T) {
	ledger := &fakeGatewayLedger{err: errors.New("ledger down")}
	appender := newGatewayLedgerAppender(ledger, "org-1")
	err := appender(context.Background(), admin.ControlAuditEvent{
		Event:   gatewayaudit.Event{Action: admin.ActionPolicyPublish},
		Outcome: admin.ControlOutcomeSucceeded,
		Version: "1",
	})
	if !errors.Is(err, ledger.err) {
		t.Fatalf("appender 应返回 ledger 错误，得到 %v", err)
	}
}
