package main

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// defaultClientBudgetMS 是产品没有写入客户端 Hook 超时时的探针目标预算。
// 它远低于客户端允许的上限，只用于约束探针自己。
const defaultClientBudgetMS = 2000

const (
	// claudeCodeMaxClientBudgetMS 必须严格低于 Claude Code 最紧的同步 Hook
	// 超时：安装器不写每条 Hook 的 timeout，客户端按自身默认放行，
	// UserPromptSubmit 默认只有 30s。
	claudeCodeMaxClientBudgetMS = 29000
	// claudeCodePolicyMarginMS 覆盖 CLI 进程启动、helper 传输/序列化以及
	// DeriveBudgetFor 扣掉的 reserve，使策略声明的研判超时仍能完整落在预算内。
	claudeCodePolicyMarginMS = 1000
	// defaultSyncTimeoutMS 与 helper.judgeBudgetFor 在策略未声明 timeout_ms 时
	// 使用的默认值保持一致。
	defaultSyncTimeoutMS = 2000
)

// claudeCodeClientBudgetMS 推导 Claude Code 的客户端预算。安装器不写客户端
// timeout，因此显式配置的 integrations.claudecode.decision_budget_ms 优先；
// 未配置时按平台下发的同步研判超时加传输预留推导，避免策略允许的慢研判被
// 探针默认 2000ms 截断。结果始终严格低于客户端 30s 上限。
func claudeCodeClientBudgetMS(cfg *config.Config, policy runtime.PolicyBundle) int {
	ms := 0
	if cfg != nil {
		ms = cfg.Integrations.ClaudeCode.DecisionBudgetMS
	}
	if ms > 0 {
		// 显式配置按原值使用（配置校验已保证 300–29000），不被默认值抬高。
		if ms > claudeCodeMaxClientBudgetMS {
			ms = claudeCodeMaxClientBudgetMS
		}
		return ms
	}
	return claudeCodeBudgetFromPolicy(policy)
}

// claudeCodeBudgetFromPolicy aligns the probe budget with the policy's sync
// judgment timeout. Without an enabled sync policy there is nothing to wait
// for, so the conservative default stays in effect.
func claudeCodeBudgetFromPolicy(policy runtime.PolicyBundle) int {
	if policy.Runtime.Judgment == nil || !policy.Runtime.Judgment.Sync.Enabled {
		return defaultClientBudgetMS
	}
	timeout := policy.Runtime.Judgment.Sync.TimeoutMS
	if timeout <= 0 {
		timeout = defaultSyncTimeoutMS
	}
	budget := timeout + claudeCodePolicyMarginMS
	if budget > claudeCodeMaxClientBudgetMS {
		budget = claudeCodeMaxClientBudgetMS
	}
	if budget < defaultClientBudgetMS {
		budget = defaultClientBudgetMS
	}
	return budget
}

// clientBudgetMS maps a product to the timeout its AI client enforces around
// the hook command. It is the single budget root: every helper wait is derived
// from it and must stay strictly below it.
func clientBudgetMS(cfg *config.Config, id adapter.ProductID, policy runtime.PolicyBundle) int {
	if id == "claude-code" {
		// 安装器不写客户端超时：按显式配置或策略同步超时推导，并保留 30s 安全上限。
		return claudeCodeClientBudgetMS(cfg, policy)
	}
	if cfg == nil {
		return defaultClientBudgetMS
	}
	var ms int
	switch id {
	case "cline":
		// 安装器不写客户端超时：使用探针自设目标预算。
		ms = defaultClientBudgetMS
	case "codex":
		ms = cfg.Integrations.Codex.HookTimeoutSeconds * 1000
	case "cursor":
		ms = cfg.Integrations.Cursor.TimeoutSeconds() * 1000
	case "kilocode":
		ms = cfg.Integrations.Kilocode.HookTimeoutMS
	case "openclaw":
		ms = cfg.Integrations.OpenClaw.HookTimeoutSeconds * 1000
	case "qoder":
		ms = cfg.Integrations.Qoder.HookTimeoutSeconds * 1000
	case "qoder-cn":
		ms = cfg.Integrations.QoderCN.HookTimeoutSeconds * 1000
	case "workbuddy":
		ms = cfg.Integrations.WorkBuddy.HookTimeoutSeconds * 1000
	case "hermes":
		ms = cfg.Integrations.Hermes.HookTimeoutSeconds * 1000
	case "deepseek-harness":
		ms = cfg.Integrations.DeepSeekHarness.HookTimeoutSeconds * 1000
	default:
		ms = defaultClientBudgetMS
	}
	if ms <= 0 {
		ms = defaultClientBudgetMS
	}
	return ms
}

// hookBudget derives the two-layer synchronous budget. runtime.hook.* only
// tunes the derivation; it can never make the probe wait longer than the client
// unless decision_budget_ms explicitly overrides the client budget.
func hookBudget(cfg *config.Config, id adapter.ProductID, policy runtime.PolicyBundle) helper.Budget {
	clientMS := clientBudgetMS(cfg, id, policy)
	opts := helper.BudgetOptions{}
	if cfg != nil {
		if cfg.Runtime.Hook.DecisionBudgetMS > 0 {
			clientMS = cfg.Runtime.Hook.DecisionBudgetMS
		}
		opts.ObserveMS = cfg.Runtime.Hook.ObserveBudgetMS
		opts.ReserveMS = cfg.Runtime.Hook.ResponseReserveMS
	}
	return helper.DeriveBudgetFor(clientMS, opts)
}

// failClosedFor reports integrations.<product>.fail_closed. Products whose
// config has no fail_closed field are effectively false (never deny before
// reading policy).
func failClosedFor(cfg *config.Config, id adapter.ProductID) bool {
	if cfg == nil {
		return false
	}
	switch id {
	case "antigravity":
		return cfg.Integrations.Antigravity.FailClosed
	case "claude-code":
		return cfg.Integrations.ClaudeCode.FailClosed
	case "hermes":
		return cfg.Integrations.Hermes.FailClosed
	case "cursor":
		return cfg.Integrations.Cursor.FailClosed
	case "kilocode":
		return cfg.Integrations.Kilocode.FailClosed
	case "deepseek-harness":
		return cfg.Integrations.DeepSeekHarness.FailClosed
	default:
		return false
	}
}

// helperFailureOptions fills the helper process failure matrix from YAML so the
// daemon's in-process helper uses the same fail_closed/offline/PID settings as
// the Hook CLI. It only passes configuration; it never decides a failure.
func helperFailureOptions(cfg *config.Config, ids []adapter.ProductID) (map[adapter.ProductID]bool, bool, *bool) {
	failClosed := make(map[adapter.ProductID]bool, len(ids))
	if cfg == nil {
		return failClosed, false, nil
	}
	for _, id := range ids {
		failClosed[id] = failClosedFor(cfg, id)
	}
	return failClosed, cfg.Backend.Offline, cfg.Runtime.Hook.DeferPIDResolution
}
