package helper

import "github.com/UzJu/Axivow/agent/internal/runtime"

// D1=C 失败语义：helper 不可用/超时/输入异常时，行为由「该产品该事件的本地
// 策略模式 + 产品显式 fail_closed + backend.offline」唯一决定。
//
//   - 策略 mode=observe（或没有可执行策略）→ 放行 + 缺口 hook_fallback_observe。
//   - backend.offline → 放行 + 缺口 offline_no_control_plane，不伪装成已检查。
//   - 未显式 fail_closed → 放行 + 缺口，绝不在未读取策略的情况下 deny。
//   - 显式 fail_closed 且该控制点是已验证同步点 → 拒绝 + AxivowPolicyDecision。
//
// 持久阻断投影命中仍按原有规则拒绝，不经由本矩阵。

// FailureTrigger 是同步路径失败的唯一分类。reason 枚举直接写入事件字段。
type FailureTrigger string

const (
	FailureHelperUnavailable        FailureTrigger = "helper_unavailable"
	FailureAuthorizeTimeout         FailureTrigger = "tool_authorization_timeout"
	FailureAuthorizeDenied          FailureTrigger = "authorization_denied"
	FailureAuthorizeInvalidResponse FailureTrigger = "tool_authorization_invalid_response"
	FailureJudgeFailOpen            FailureTrigger = "judge_failure_fail_open"
	FailureJudgeFailClosed          FailureTrigger = "judge_failure_fail_closed"
	FailureInputUnchecked           FailureTrigger = "hook_input_unchecked"
	FailureConfigUnreadable         FailureTrigger = "config_unreadable"
	FailureOfflineMode              FailureTrigger = "offline_no_control_plane"
	FailurePersistentBlock          FailureTrigger = "persistent_block"
)

// FailurePolicy 是一次失败判定的全部输入。
type FailurePolicy struct {
	Observe    bool // policy 缺失/过期/observe/非法 → true
	FailClosed bool // integrations.<product>.fail_closed
	Offline    bool // backend.offline
	SyncEvent  bool // runtime.IsSynchronousEvent(product, event)
}

// FailureOutcome 是失败矩阵的输出。
type FailureOutcome struct {
	Deny      bool
	Reason    string
	GapReason string
	Detail    string
}

// PolicyObserve 报告本地策略是否处于 observe / 不可执行状态。helper 不可用时
// 只有 block 且 active 的策略才可能授权拒绝。
func PolicyObserve(bundle runtime.PolicyBundle) bool {
	return bundle.Runtime.Mode != runtime.ModeBlock || bundle.Runtime.Status != runtime.PolicyStatusActive
}

// DecideFailure 是纯函数：给定失败分类与策略输入，返回唯一的处置结果。
func DecideFailure(trigger FailureTrigger, p FailurePolicy) FailureOutcome {
	switch trigger {
	case FailureConfigUnreadable:
		return FailureOutcome{
			GapReason: "config_unreadable",
			Detail:    "配置不可读，fail_closed 无法确认，按 fail-open 记录缺口",
		}
	case FailureInputUnchecked:
		if p.Observe || p.Offline || !p.FailClosed || !p.SyncEvent {
			return FailureOutcome{
				GapReason: "hook_input_unchecked",
				Detail:    "输入超限或已截断，本次未检查",
			}
		}
		return FailureOutcome{
			Deny:      true,
			Reason:    "hook input exceeds 1 MiB limit; blocked because fail_closed is enabled",
			GapReason: "hook_input_unchecked",
			Detail:    "输入超限，按 fail_closed 拒绝",
		}
	case FailureJudgeFailOpen, FailureJudgeFailClosed:
		// 研判失败同样受 D1=C 约束：observe/offline 下绝不拒绝；shadow 由
		// 调用方并入 Observe。只有 enforce 状态下 failure_mode=closed 才拒绝。
		if p.Observe {
			return FailureOutcome{
				GapReason: "judge_failure_fail_open",
				Detail:    "observe/shadow 模式，研判不可用不改变行为",
			}
		}
		if p.Offline {
			return FailureOutcome{
				GapReason: "offline_no_control_plane",
				Detail:    "backend.offline：无控制面，未执行 AI 研判",
			}
		}
		if trigger == FailureJudgeFailClosed {
			return FailureOutcome{Deny: true, Reason: "contextual judgment unavailable (fail closed)"}
		}
		return FailureOutcome{
			GapReason: "judge_failure_fail_open",
			Detail:    "研判不可用，failure_mode=open，放行并记录缺口",
		}
	case FailureAuthorizeDenied:
		return FailureOutcome{Deny: true, Reason: "tool authorization denied"}
	case FailureAuthorizeInvalidResponse:
		if p.Observe {
			return FailureOutcome{
				GapReason: "hook_fallback_observe",
				Detail:    "策略为 observe 或没有可执行策略，授权响应异常不改变行为",
			}
		}
		if p.Offline {
			return FailureOutcome{
				GapReason: "offline_no_control_plane",
				Detail:    "backend.offline：无控制面，未取得授权判定，行为不变",
			}
		}
		if !p.FailClosed || !p.SyncEvent {
			return FailureOutcome{
				GapReason: trigger.String() + "_fail_open",
				Detail:    "未显式 fail_closed 或控制点未验证，放行并记录缺口",
			}
		}
		return FailureOutcome{
			Deny:      true,
			Reason:    "tool authorization invalid response (fail closed)",
			GapReason: FailureAuthorizeInvalidResponse.String(),
			Detail:    "后端返回未知 effect，按 fail_closed 拒绝",
		}
	case FailurePersistentBlock:
		return FailureOutcome{Deny: true, Reason: "persistent_block"}
	case FailureHelperUnavailable, FailureAuthorizeTimeout:
		if p.Observe {
			return FailureOutcome{
				GapReason: "hook_fallback_observe",
				Detail:    "策略为 observe 或没有可执行策略，helper 不可用不改变行为",
			}
		}
		if p.Offline {
			return FailureOutcome{
				GapReason: "offline_no_control_plane",
				Detail:    "backend.offline：无控制面，未取得授权/研判，行为不变",
			}
		}
		if !p.FailClosed || !p.SyncEvent {
			return FailureOutcome{
				GapReason: trigger.String() + "_fail_open",
				Detail:    "未显式 fail_closed 或控制点未验证，放行并记录缺口",
			}
		}
		return FailureOutcome{
			Deny:      true,
			Reason:    "tool authorization unavailable (fail closed)",
			GapReason: trigger.String(),
			Detail:    "显式 fail_closed 且控制点已验证，拒绝本次动作",
		}
	default:
		return FailureOutcome{GapReason: "unknown_failure", Detail: "未知失败分类，未改变行为"}
	}
}

// String 让 FailureTrigger 直接作为 reason 字段写入。
func (t FailureTrigger) String() string { return string(t) }
