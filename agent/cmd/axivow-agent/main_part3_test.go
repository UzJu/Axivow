package main

import (
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 策略超时再大也只能压到 29s 安全上限，内部等待仍受 helper 的 15s 上限约束。
func TestHookBudgetClaudeCodeCapsPolicyTimeout(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", syncPolicy(60000))
	if b.ClientMS != claudeCodeMaxClientBudgetMS {
		t.Fatalf("ClientMS=%d，期望安全上限 %d", b.ClientMS, claudeCodeMaxClientBudgetMS)
	}
	if b.WaitMS > helper.MaxWaitMS {
		t.Fatalf("WaitMS=%d 超过 helper 等待上限 %d", b.WaitMS, helper.MaxWaitMS)
	}
	if b.WaitMS >= b.ClientMS {
		t.Fatalf("WaitMS=%d 必须小于客户端预算 %d", b.WaitMS, b.ClientMS)
	}
}

// 显式 integrations.claudecode.decision_budget_ms 优先于策略推导，且不影响其他产品。
func TestHookBudgetClaudeCodeExplicitDecisionBudget(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 8000
	b := hookBudget(cfg, "claude-code", syncPolicy(15000))
	if b.ClientMS != 8000 {
		t.Fatalf("ClientMS=%d，期望显式 8000", b.ClientMS)
	}
	if b.WaitMS >= 8000 {
		t.Fatalf("WaitMS=%d 必须小于显式预算 8000", b.WaitMS)
	}
	if b.JudgeMS < 7000 {
		t.Fatalf("JudgeMS=%d 未覆盖显式预算内的研判", b.JudgeMS)
	}
	// 显式小预算必须按原值生效，不被默认 2000ms 抬高。
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 500
	if small := hookBudget(cfg, "claude-code", runtime.PolicyBundle{}); small.ClientMS != 500 {
		t.Fatalf("显式 500ms 预算被改为 %d", small.ClientMS)
	}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 8000
	plain := &config.Config{}
	if got, want := hookBudget(cfg, "kilocode", syncPolicy(15000)), hookBudget(plain, "kilocode", runtime.PolicyBundle{}); got != want {
		t.Fatalf("kilocode 预算受 Claude Code 字段影响: got %+v want %+v", got, want)
	}
}

// 同步研判未启用时保持保守默认预算，不因策略文件存在而延长等待。
func TestHookBudgetClaudeCodeDefaultsWithoutSync(t *testing.T) {
	b := hookBudget(&config.Config{}, "claude-code", runtime.PolicyBundle{
		Runtime: runtime.Policy{Judgment: &runtime.JudgmentPolicy{Sync: runtime.JudgmentSync{TimeoutMS: 15000}}},
	})
	if b.ClientMS != defaultClientBudgetMS {
		t.Fatalf("ClientMS=%d，同步未启用时期望默认 %d", b.ClientMS, defaultClientBudgetMS)
	}
	if b.WaitMS >= defaultClientBudgetMS {
		t.Fatalf("WaitMS=%d 必须小于默认预算", b.WaitMS)
	}
}

// runtime.hook.decision_budget_ms 仍是所有产品（含 Claude Code）的最终覆盖。
func TestHookBudgetGlobalOverrideBeatsClaudeCodeField(t *testing.T) {
	cfg := &config.Config{}
	cfg.Integrations.ClaudeCode.DecisionBudgetMS = 16000
	cfg.Runtime.Hook.DecisionBudgetMS = 1000
	b := hookBudget(cfg, "claude-code", syncPolicy(15000))
	if b.ClientMS != 1000 {
		t.Fatalf("ClientMS=%d，全局 decision_budget_ms 必须优先", b.ClientMS)
	}
}

// TestHookEventNameFallsBackToPayload 覆盖 --event 缺失时的路由来源。
func TestHookEventNameFallsBackToPayload(t *testing.T) {
	payload := []byte(`{"hook_event_name":"PostToolUse","session_id":"s1"}`)
	if got := hookEventName("", payload); got != "PostToolUse" {
		t.Fatalf("payload 事件名 = %q，期望 PostToolUse", got)
	}
	if got := hookEventName("PreToolUse", payload); got != "PreToolUse" {
		t.Fatalf("flag 事件名 = %q，期望 PreToolUse", got)
	}
	if got := hookEventName("", []byte("not json")); got != "" {
		t.Fatalf("不可解析载荷应返回空事件名，得到 %q", got)
	}
}

// TestHelperServerOptionsCarryJudgmentRiskLimits 验证 helper 的 risk 上限来自
// YAML，而不是 helper 内部默认值。
func TestHelperServerOptionsCarryJudgmentRiskLimits(t *testing.T) {
	cfg := config.Config{}
	cfg.Runtime.JudgmentRiskMaxSessions = 64
	cfg.Runtime.JudgmentRiskTTLHours = 12

	opts := helperServerOptions(cfg, helper.State{Capability: "cap"}, "/home/u", nil, nil, nil, false, nil)
	if opts.RiskMaxSessions != 64 {
		t.Fatalf("RiskMaxSessions = %d, want 64", opts.RiskMaxSessions)
	}
	if opts.RiskTTL != 12*time.Hour {
		t.Fatalf("RiskTTL = %v, want 12h", opts.RiskTTL)
	}
	if opts.Capability != "cap" {
		t.Fatalf("Capability = %q", opts.Capability)
	}
}

// TestManageInstallSkipsMissingProduct 验证 install 遇到未安装的产品 CLI
// （exit 127）时只跳过，不计入失败/退出码。
func TestManageInstallSkipsMissingProduct(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 127")
	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Skipf("无法在本机构造 exit 127 错误: %v", err)
	}
	agentAdapter, ok := integration.DefaultAdapters().Get("openclaw")
	if !ok {
		t.Fatal("未注册 openclaw adapter")
	}
	if got := reportManageError("install", agentAdapter, "/home/u", exitErr); got != 0 {
		t.Fatalf("未安装产品不应计入失败，得到 %d", got)
	}
	// 其他安装错误仍然计数。
	if got := reportManageError("install", agentAdapter, "/home/u", errors.New("boom")); got != 1 {
		t.Fatalf("真实安装错误应计入失败，得到 %d", got)
	}
	// uninstall 保持原行为：即使产品不存在也按失败汇总。
	if got := reportManageError("uninstall", agentAdapter, "/home/u", exitErr); got != 1 {
		t.Fatalf("uninstall 不应复用 install 的跳过规则，得到 %d", got)
	}
}

func TestManagedUserHomeFollowsConfigNotProcessHome(t *testing.T) {
	user := filepath.Join(string(filepath.Separator), "Users", "kye")
	axivowDir := filepath.Join(user, ".axivow")
	cfg := &config.Config{}
	cfg.State.EventSpoolFile = filepath.Join(axivowDir, "events.jsonl")
	home, stateDir := managedUserHome(filepath.Join(axivowDir, "agent.yaml"), cfg, string(filepath.Separator))
	if home != user || stateDir != axivowDir {
		t.Fatalf("home=%q stateDir=%q，配置里的用户目录应覆盖进程 HOME", home, stateDir)
	}

	home, stateDir = managedUserHome(filepath.Join(axivowDir, "agent.yaml"), nil, string(filepath.Separator))
	if home != user || stateDir != axivowDir {
		t.Fatalf("配置不可读时 home=%q stateDir=%q，仍应按 --config 路径定位用户", home, stateDir)
	}

	machine := filepath.Join(string(filepath.Separator), "etc", "axivow", "agent.yaml")
	home, stateDir = managedUserHome(machine, nil, user)
	if home != user || stateDir != axivowDir {
		t.Fatalf("机器配置应回退进程 home，得到 home=%q stateDir=%q", home, stateDir)
	}
}
