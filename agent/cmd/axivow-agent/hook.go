package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/config"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// runHookCommand 是 AI 产品同步 Hook 的入口：读 stdin 事件、本地决策、写 stdout。
// 使用 daemon 写入的本地策略缓存；缓存缺失时回退 Observe（不改变行为）。
//
// 退出码：
//   - 0：正常完成；阻断/拒绝只通过 stdout 的 JSON 决策表达。
//   - 1：参数或运行时错误。Hermes 中 exit 1 只是告警，不阻断。
//   - 2：仅在 integrations.hermes.fail_closed 为 true 且产品为 hermes 时，用于
//     Hook 内部错误（解析失败、输入超限等），由 Hermes 阻断 pre_tool_call。
//
// fail_closed 只能来自 --config 指向的 YAML；不提供任何业务 CLI 参数。
func runHookCommand(args []string) int {
	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agentID := fs.String("agent", "claude-code", "产品 ID")
	eventNamePtr := fs.String("event", "", "原生事件名")
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	managedBy := fs.String("managed-by", "", "Hook 安装所有权标记（仅接受 axivow）")
	noHelper := fs.Bool("no-helper", false, "调用方已尝试 helper，跳过重复调用")
	if err := fs.Parse(args); err != nil {
		return 1
	}
	// Codex/Hermes 的安装命令会带 --managed-by axivow。该参数只用于标识安装器，
	// Hook 决策不依赖它；非 axivow 取值按用法错误处理，保持非阻断退出码。
	if *managedBy != "" && *managedBy != managedByAxivow {
		fmt.Fprintf(os.Stderr, "Axivow Hook：未知 --managed-by %q（仅支持 %s）\n", *managedBy, managedByAxivow)
		return 1
	}
	// 先解析产品与配置，再读取 stdin：超限输入本身无法解析，但覆盖缺口
	// （AxivowCoverageGap）必须写入 spool，不能因为提前 return 而静默丢失。
	registry := integration.DefaultAdapters()
	agentAdapter, ok := registry.Get(adapter.ProductID(*agentID))
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：未知产品 %q（已知：%v）\n", *agentID, registry.List())
		return 1
	}
	home, _ := os.UserHomeDir()
	policy := runtime.DefaultObserveBundle()
	spoolPath := ""
	stateDir := ""
	policyCachePath := ""
	var cfg *config.Config
	failClosed := false
	offline := false
	if loaded, loadErr := config.Load(*configPath); loadErr == nil {
		cfg = &loaded
		applyCursorSettings(registry, loaded)
		// DeepSeek Harness 的 profile 同时决定实例身份与安装目录，必须在
		// 计算 instanceID 之前应用。
		applyDeepSeekHarnessSettings(registry, loaded)
		policy = runtime.LoadPolicyBundle(cfg.PolicyCachePath())
		policyCachePath = cfg.PolicyCachePath()
		spoolPath = cfg.EventSpoolPath()
		// DSH 安装状态写在用户 spool 目录（默认 ~/.axivow）；Hook 门控必须用
		// 同一个目录，不能拿机器级 policy cache 目录去查用户状态。
		if spoolPath != "" {
			stateDir = filepath.Dir(spoolPath)
		}
		// fail_closed 只来自 YAML；Hermes Hook 内部错误据此升级为 exit 2。
		failClosed = cfg.Integrations.Hermes.FailClosed
		offline = cfg.Backend.Offline
	} else {
		// 配置不可读时无法确认 fail_closed 设置，保持默认 fail-open。只提示路径
		// 与后果，绝不打印配置内容。
		fmt.Fprintf(os.Stderr, "Axivow Hook：无法读取配置文件 %q，fail-closed 按 fail-open 处理：%v\n", *configPath, loadErr)
	}

	instanceID := agentAdapter.InstanceID(home)

	// 禁用、未安装或记录版本低于门槛的产品在读取 stdin 前直接退出 0：不写
	// 决策，只写覆盖缺口，避免过期 Hook 条目阻断 IDE。
	if gate, ok := agentAdapter.(integration.HookGate); ok {
		allowed, reason := gate.HookAllowed(integration.HookGateInput{
			Home:       home,
			EventName:  *eventNamePtr,
			SpoolPath:  spoolPath,
			StateDir:   stateDir,
			InstanceID: instanceID,
		})
		if !allowed {
			fmt.Fprintln(os.Stderr, "Axivow Hook：跳过（"+reason+"）")
			return 0
		}
	}

	data, err := io.ReadAll(io.LimitReader(os.Stdin, maxHookInput+1))
	if err != nil {
		// WorkBuddy 把空 stdout 当作非法 JSON；错误路径也先写合法 {} 表示无意见，
		// 该输出对 Claude Code/Codex 同样是无意见，不改变既有行为。
		_, _ = os.Stdout.WriteString("{}\n")
		recordInputGap(agentAdapter, spoolPath, instanceID, *eventNamePtr, hookGapReasonReadFailed,
			"read_hook_input_failed", "读取 hook stdin 失败，未解析事件")
		return hookFailure(os.Stderr, *agentID, failClosed, &integration.FailClosedError{Reason: "读取 Hook 输入失败"})
	}
	if len(data) > maxHookInput {
		productID := agentAdapter.Descriptor().ID
		oversizeEvent := hookEventName(*eventNamePtr, data)
		// Claude Code 的非同步（观察）事件不能整条丢弃：读完整载荷、截断超大
		// 字符串叶子后仍走观察路径，并记录覆盖缺口说明内容不完整。同步控制点
		// 维持 1 MiB + fail_closed 矩阵。
		if productID == productClaudeCode && observeOnlyEvent(string(productID), oversizeEvent) {
			if full, ok := readObservationRemainder(os.Stdin, data, maxObserveHookInput); ok {
				if truncated, ok := truncateOversizeObservation(full); ok {
					helper.RecordGapAudit(helper.Options{SpoolPath: spoolPath},
						productID, oversizeEvent, hookSessionIDForProduct(string(productID), full), instanceID,
						"hook_input_oversize_truncated",
						"hook stdin 超过 1 MiB，观察事件已截断超大字符串后上报，内容覆盖不完整")
					budget := hookBudget(cfg, productID, policy)
					return runObserveEvent(agentAdapter, truncated, spoolPath, instanceID, *noHelper, policy, budget.ObserveMS)
				}
			}
		}
		// Hermes 会把整个载荷写入 stdin；继续读完剩余字节，避免写入端 BrokenPipe。
		_, _ = io.Copy(io.Discard, os.Stdin)
		out, code := oversizeDecision(agentAdapter.Descriptor().ID, oversizeEvent, failClosedFor(cfg, agentAdapter.Descriptor().ID),
			policy, offline, spoolPath, instanceID, oversizeSessionID(data), int64(len(data)))
		_, _ = os.Stdout.Write(out)
		return code
	}

	// 记录真实 hook 进程。该写入是 O(1) 追加：冷启动不得在同步预算内枚举进程表。
	// helper 在返回响应后异步解析真正的客户端 PID。
	recordHookSessionPID(spoolPath, string(agentAdapter.Descriptor().ID), data)

	// M1 事件路由：Claude Code 的同步控制点等待 helper 决策；其余事件只观察，
	// 走批量接口且不向 stdout 写决策。其他产品保持既有的同步 Hook 语义。
	eventName := hookEventName(*eventNamePtr, data)
	budget := hookBudget(cfg, agentAdapter.Descriptor().ID, policy)
	if observeOnlyEvent(string(agentAdapter.Descriptor().ID), eventName) {
		return runObserveEvent(agentAdapter, data, spoolPath, instanceID, *noHelper, policy, budget.ObserveMS)
	}

	// Prefer the per-user helper for the synchronous decision. The budget is
	// derived from the product's own client timeout, so the probe never waits
	// longer than the client and a slow-but-healthy backend still allows.
	failureTrigger := helper.FailureHelperUnavailable
	if cfg == nil {
		// 配置不可读时 fail_closed 无法确认，失败语义按 config_unreadable 记录。
		failureTrigger = helper.FailureConfigUnreadable
	}
	if spoolPath != "" && !*noHelper {
		resp, err := helper.EvaluateBudget(helper.StatePath(spoolPath), agentAdapter.Descriptor().ID, data, budget)
		switch {
		case err == nil:
			_, _ = os.Stdout.Write(resp)
			return 0
		default:
			var statusErr *helper.StatusError
			if errors.As(err, &statusErr) {
				// helper 已应答并明确拒绝（未知产品、该产品没有同步 Hook、载荷无效）。
				// 这是确定的拒绝，不是 helper 不可用：不本地重跑、不写
				// AxivowHelperUnavailable，只把原因写 stderr 并以非阻断退出码返回。
				fmt.Fprintf(os.Stderr, "Axivow Hook：helper 明确拒绝（HTTP %d）：%s\n", statusErr.Code, statusErr.Body)
				return 1
			}
			helper.RecordUnavailable(spoolPath, string(agentAdapter.Descriptor().ID), agentAdapter.Descriptor().Version, instanceID, err)
			if cfg != nil {
				failureTrigger = helperTriggerFor(err)
			}
		}
	}
	// D1=C：helper 不可用时先读本地策略模式，observe/未显式 fail_closed 一律
	// 放行并记缺口；只有显式 fail_closed 且控制点已验证时才拒绝。
	fallback := helper.Options{
		PolicyPath:      policyCachePath,
		SpoolPath:       spoolPath,
		Home:            home,
		FailClosed:      map[adapter.ProductID]bool{agentAdapter.Descriptor().ID: failClosedFor(cfg, agentAdapter.Descriptor().ID)},
		Offline:         offline,
		FallbackTrigger: failureTrigger,
	}
	if agentAdapter.Descriptor().ID == agy.Product {
		return runAntigravityFallback(agentAdapter, fallback, data, policy, instanceID)
	}
	if deny := helper.FailClosedFallback(fallback, agentAdapter.Descriptor().ID, data, instanceID); len(deny) > 0 {
		_, _ = os.Stdout.Write(deny)
		return 0
	}
	handler, ok := integration.HookHandlerFor(agentAdapter)
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：产品 %q 未提供同步 Hook 处理\n", agentAdapter.Descriptor().ID)
		return 1
	}
	if err := handler.HandleHook(bytes.NewReader(data), os.Stdout, policy, spoolPath, instanceID); err != nil {
		// Claude Code 把非零退出码视为非阻断；已验证同步控制点在 block +
		// fail_closed 下解析失败时必须输出产品原生 deny 并以 exit 0 返回，
		// 否则策略意图会静默降级为放行。
		if deny := failClosedParseDeny(agentAdapter.Descriptor().ID, eventName,
			failClosedFor(cfg, agentAdapter.Descriptor().ID), policy); len(deny) > 0 {
			helper.RecordGapAudit(helper.Options{SpoolPath: spoolPath},
				agentAdapter.Descriptor().ID, eventName, hookSessionIDForProduct(string(agentAdapter.Descriptor().ID), data), instanceID,
				"hook_input_parse_failed", "Hook 输入无法解析，按 fail_closed 拒绝")
			_, _ = os.Stdout.Write(deny)
			return 0
		}
		return hookFailure(os.Stderr, *agentID, failClosed, err)
	}
	return 0
}

func runAntigravityFallback(agentAdapter integration.Adapter, opts helper.Options, payload []byte, policy runtime.PolicyBundle, instanceID string) int {
	handler, ok := integration.HookHandlerFor(agentAdapter)
	if !ok {
		return 1
	}
	var out bytes.Buffer
	if err := handler.HandleHook(bytes.NewReader(payload), &out, policy, opts.SpoolPath, instanceID); err != nil {
		return hookFailure(os.Stderr, agy.Product, opts.FailClosed[agy.Product], err)
	}
	var response struct {
		Decision string `json:"decision"`
	}
	raw := out.Bytes()
	if json.Unmarshal(raw, &response) == nil && response.Decision == "allow" {
		if deny := helper.FailClosedFallback(opts, agy.Product, payload, instanceID); len(deny) > 0 {
			raw = deny
		}
	}
	if _, err := os.Stdout.Write(raw); err != nil {
		return 1
	}
	return 0
}

// hookEventName resolves the native event for routing. The installer passes it
// via --event; when that is missing (manual invocation) the payload's
// hook_event_name is used. An unknown name keeps the synchronous path so a
// malformed payload still follows the existing error handling.
func hookEventName(flagValue string, payload []byte) string {
	if name := strings.TrimSpace(flagValue); name != "" {
		return name
	}
	var probe struct {
		HookEventName        string `json:"hook_event_name"`
		AntigravityEventName string `json:"hookEventName"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return ""
	}
	return strings.TrimSpace(cmp.Or(probe.HookEventName, probe.AntigravityEventName))
}

// observeOnlyEvent reports whether the event must use the asynchronous
// observation path. M1 applies the split to Claude Code only; other products
// keep their existing synchronous hook semantics until their contracts are
// updated. An empty event name keeps the synchronous path.
func observeOnlyEvent(product, event string) bool {
	if product != productClaudeCode || event == "" {
		return false
	}
	return !runtime.IsSynchronousEvent(product, event)
}

// helperTriggerFor classifies a helper transport failure. Timeouts use the
// authorization-timeout trigger; other transport failures are "helper
// unavailable". Both follow the same D1=C matrix.
func helperTriggerFor(err error) helper.FailureTrigger {
	if err == nil {
		return helper.FailureHelperUnavailable
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return helper.FailureAuthorizeTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return helper.FailureAuthorizeTimeout
	}
	return helper.FailureHelperUnavailable
}
