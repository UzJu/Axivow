package main

import (
	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
)

// defaultClientBudgetMS 是产品没有写入客户端 Hook 超时时的探针目标预算。
// 它远低于客户端允许的上限，只用于约束探针自己。
const defaultClientBudgetMS = 2000

// clientBudgetMS maps a product to the timeout its AI client enforces around
// the hook command. It is the single budget root: every helper wait is derived
// from it and must stay strictly below it.
func clientBudgetMS(cfg *config.Config, id adapter.ProductID) int {
	if cfg == nil {
		return defaultClientBudgetMS
	}
	var ms int
	switch id {
	case "claude-code", "cline":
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

// hookBudget derives the three-layer synchronous budget. runtime.hook.* only
// tunes the derivation; it can never make the probe wait longer than the client
// unless decision_budget_ms explicitly overrides the client budget.
func hookBudget(cfg *config.Config, id adapter.ProductID) helper.Budget {
	clientMS := clientBudgetMS(cfg, id)
	opts := helper.BudgetOptions{}
	if cfg != nil {
		if cfg.Runtime.Hook.DecisionBudgetMS > 0 {
			clientMS = cfg.Runtime.Hook.DecisionBudgetMS
		}
		opts.AuthorizeMaxMS = cfg.Runtime.Hook.AuthorizeMaxMS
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
	case "hermes":
		return cfg.Integrations.Hermes.FailClosed
	case "cursor":
		return cfg.Integrations.Cursor.FailClosed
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
