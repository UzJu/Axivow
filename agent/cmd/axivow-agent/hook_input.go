package main

import (
	"bytes"
	"fmt"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// oversizeDecision applies the D1=C failure matrix to a hook stdin payload
// larger than 1 MiB. It never silently pretends the input was checked:
//
//   - fail_closed + block policy + verified sync control point → product-native
//     deny + AxivowPolicyDecision (exit 0);
//   - otherwise → "{}" (valid no-op JSON for WorkBuddy/Claude/Codex) + explicit
//     AxivowCoverageGap (exit 1).
//
// sessionID is extracted from the readable prefix so one session's oversize
// denial never suppresses another session's.
func oversizeDecision(product adapter.ProductID, eventName string, failClosed bool, policy runtime.PolicyBundle,
	offline bool, spoolPath, instanceID, sessionID string, n int64) ([]byte, int) {
	outcome := helper.DecideFailure(helper.FailureInputUnchecked, helper.FailurePolicy{
		Observe:    helper.PolicyObserve(policy),
		FailClosed: failClosed,
		Offline:    offline,
		SyncEvent:  eventName != "" && runtime.IsSynchronousEvent(string(product), eventName),
	})
	if outcome.Deny && eventName != "" {
		if deny := helper.NativeDeny(product, eventName, outcome.Reason); len(deny) > 0 {
			target := "hook_input_unchecked:" + string(product) + ":" + eventName + ":" + sessionID
			if sessionID == "" {
				target += ":" + instanceID
			}
			helper.RecordDecisionAudit(helper.Options{SpoolPath: spoolPath}, helper.DecisionAudit{
				Product:       product,
				EventName:     eventName,
				SessionID:     sessionID,
				InstanceID:    instanceID,
				Reason:        outcome.Reason,
				PolicyVersion: policy.Version,
				Trigger:       helper.FailureInputUnchecked,
			}, target)
			return deny, 0
		}
	}
	helper.RecordGapAudit(helper.Options{SpoolPath: spoolPath}, product, eventName, sessionID, instanceID,
		"hook_input_unchecked", fmt.Sprintf("hook stdin 超过 1 MiB 上限（%d 字节），本次未检查", n))
	return []byte("{}\n"), 1
}

// oversizeSessionID extracts a native session id from the readable prefix of an
// oversize payload. It never parses the full payload and never returns a value
// longer than the prefix scan.
func oversizeSessionID(data []byte) string {
	for _, key := range []string{"session_id", "sessionId", "taskId", "conversation_id", "run_id"} {
		needle := []byte(`"` + key + `"`)
		idx := bytes.Index(data, needle)
		if idx < 0 {
			continue
		}
		rest := data[idx+len(needle):]
		i := 0
		for i < len(rest) && isJSONSpace(rest[i]) {
			i++
		}
		if i >= len(rest) || rest[i] != ':' {
			continue
		}
		i++
		for i < len(rest) && isJSONSpace(rest[i]) {
			i++
		}
		if i >= len(rest) || rest[i] != '"' {
			continue
		}
		i++
		start := i
		for i < len(rest) && rest[i] != '"' {
			i++
		}
		if i > start && i <= len(rest) {
			return string(rest[start:i])
		}
	}
	return ""
}

func isJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
