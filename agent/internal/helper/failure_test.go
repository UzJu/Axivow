package helper

import (
	"testing"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

func TestDecideFailureObserveNeverDenies(t *testing.T) {
	for _, trigger := range []FailureTrigger{FailureHelperUnavailable, FailureAuthorizeTimeout, FailureInputUnchecked} {
		out := DecideFailure(trigger, FailurePolicy{Observe: true, FailClosed: true, SyncEvent: true})
		if out.Deny {
			t.Fatalf("%s observe 模式不得拒绝: %+v", trigger, out)
		}
		if trigger != FailureInputUnchecked && out.GapReason != "hook_fallback_observe" {
			t.Fatalf("%s observe 缺口 = %q，期望 hook_fallback_observe", trigger, out.GapReason)
		}
	}
}

func TestDecideFailureOfflineNeverDenies(t *testing.T) {
	out := DecideFailure(FailureHelperUnavailable, FailurePolicy{FailClosed: true, Offline: true, SyncEvent: true})
	if out.Deny || out.GapReason != "offline_no_control_plane" {
		t.Fatalf("backend.offline 必须显式降级: %+v", out)
	}
}

func TestDecideFailureRequiresExplicitFailClosed(t *testing.T) {
	out := DecideFailure(FailureAuthorizeTimeout, FailurePolicy{FailClosed: false, SyncEvent: true})
	if out.Deny || out.GapReason != "tool_authorization_timeout_fail_open" {
		t.Fatalf("未显式 fail_closed 时不得拒绝: %+v", out)
	}
	out = DecideFailure(FailureHelperUnavailable, FailurePolicy{FailClosed: true, SyncEvent: false})
	if out.Deny || out.GapReason != "helper_unavailable_fail_open" {
		t.Fatalf("未验证控制点不得拒绝: %+v", out)
	}
	out = DecideFailure(FailureHelperUnavailable, FailurePolicy{FailClosed: true, SyncEvent: true})
	if !out.Deny {
		t.Fatalf("显式 fail_closed + 已验证控制点必须拒绝: %+v", out)
	}
}

func TestDecideFailureInputUnchecked(t *testing.T) {
	out := DecideFailure(FailureInputUnchecked, FailurePolicy{Observe: true, FailClosed: true, SyncEvent: true})
	if out.Deny || out.GapReason != "hook_input_unchecked" {
		t.Fatalf("observe 超限输入必须保持无意见: %+v", out)
	}
	out = DecideFailure(FailureInputUnchecked, FailurePolicy{FailClosed: true, SyncEvent: true})
	if !out.Deny {
		t.Fatalf("fail_closed 超限输入必须拒绝: %+v", out)
	}
}

func TestDecideFailureJudgeModes(t *testing.T) {
	if out := DecideFailure(FailureJudgeFailOpen, FailurePolicy{}); out.Deny || out.GapReason != "judge_failure_fail_open" {
		t.Fatalf("judge open: %+v", out)
	}
	if out := DecideFailure(FailureJudgeFailClosed, FailurePolicy{}); !out.Deny {
		t.Fatalf("judge closed 必须拒绝: %+v", out)
	}
}

func TestPolicyObserveOnMissingOrInvalid(t *testing.T) {
	if !PolicyObserve(runtime.DefaultObserveBundle()) {
		t.Fatal("默认 observe bundle 必须判定为 observe")
	}
}
