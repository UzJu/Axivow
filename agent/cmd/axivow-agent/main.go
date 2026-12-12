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
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	qoderadapter "github.com/UzJu/Axivow/agent/internal/adapter/qoder"
	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/bridgeipc"
	"github.com/UzJu/Axivow/agent/internal/config"
	agy "github.com/UzJu/Axivow/agent/internal/discovery/antigravity"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/helper"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

var version = "dev"

const (
	// maxHookInput 与 adapter 的 1 MiB 上限一致。main 先自行限读，便于在超限时
	// drain stdin（避免 Hermes 写入端 BrokenPipe）并按 fail_closed 选择退出码。
	maxHookInput = 1 << 20

	productHermes     = "hermes"
	productClaudeCode = "claude-code"
	managedByAxivow   = "axivow"

	// 覆盖缺口原因：核心未把输入交给 adapter 时写入 spool 的固定文案，
	// 绝不携带载荷内容。超限输入走 hook_input.go 的 D1=C 决策。
	hookGapReasonReadFailed = "读取输入失败"
)

func main() {
	// Windows 控制台按本地代码页解码；在构造任何日志/CLI 输出前完成适配，
	// 退出时恢复原代码页（重定向输出保持 UTF-8）。
	restoreConsole := platform.AttachConsoleEncoding()
	defer restoreConsole()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			if code := runHookCommand(os.Args[2:]); code != 0 {
				os.Exit(code)
			}
			return
		case "install", "uninstall":
			runManageCommand(os.Args[1], os.Args[2:])
			return
		case "system-install", "system-uninstall":
			runSystemCommand(os.Args[1], os.Args[2:])
			return
		case "enroll":
			runEnrollCommand(os.Args[2:])
			return
		case "verify":
			runVerifyCommand(os.Args[2:])
			return
		case "run":
			runDaemon(os.Args[2:])
			return
		case "helper":
			runHelperCommand(os.Args[2:])
			return
		case "control":
			runControlCommand(os.Args[2:])
			return
		case "purge":
			runPurgeCommand(os.Args[2:])
			return
		case "about", "info":
			runAboutCommand(os.Args[2:])
			return
		case "help", "--help", "-h":
			printUsage()
			return
		case "version", "--version", "-v":
			fmt.Printf("Axivow Agent %s\n", version)
			return
		case "__systemd-uninstall":
			if len(os.Args) == 2 {
				if err := app.RunSystemdUninstall(os.Stdin, os.Stdout); err == nil {
					return
				} else {
					fmt.Fprintln(os.Stderr, err)
				}
			}
			fmt.Fprintln(os.Stderr, reportLocalUninstallDenial(platform.HasMachineUninstallPrivilege(), "purge", "invalid_authorization"))
			os.Exit(1)
		case "__apply-update":
			runApplyUpdate(os.Args[2:])
			return
		}
	}
	// 兼容 `axivow-agent --config ...`；有子命令时只解析子命令后的参数。
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-") {
		runDaemon(os.Args[1:])
		return
	}
	runDaemon(nil)
}

// agentAbout is the machine-readable identity returned by `axivow-agent about`.
// It exists so an operator or AI assistant can identify what installed the
// hooks, services and state files before changing or removing anything.
type agentAbout struct {
	Product        string   `json:"product"`
	Component      string   `json:"component"`
	Version        string   `json:"version"`
	Vendor         string   `json:"vendor"`
	Homepage       string   `json:"homepage"`
	Description    string   `json:"description"`
	DataCollected  []string `json:"data_collected"`
	Configuration  string   `json:"configuration"`
	Uninstall      string   `json:"uninstall"`
	SelfProtection string   `json:"self_protection"`
}

func aboutInfo() agentAbout {
	return agentAbout{
		Product:     "Axivow",
		Component:   "axivow-agent",
		Version:     version,
		Vendor:      "Axivow",
		Homepage:    "https://axivow.io",
		Description: "Axivow 的端点安全 Agent：观察 AI Agent 会话、工具调用与本地 AI 资产，执行本地策略，并向配置的 Axivow Control Plane 上报。",
		DataCollected: []string{
			"AI 产品、Skill、MCP、插件与模型端点的发现证据（路径、版本、配置结构）",
			"运行时 Hook 与 Session 事件（Prompt、工具调用、工具结果），发送前按本地 DLP 规则脱敏",
			"端点健康、策略决策与执行结果",
		},
		Configuration:  "配置只从 --config 指定的 YAML 读取；凭证保存在权限受限的 Secret 文件中，不会打印或写入日志。",
		Uninstall:      "运行 axivow-agent uninstall 移除用户级 Hook 与插件；机器级服务需以管理员身份卸载（macOS: sudo launchctl bootout system/com.axivow.agent；Linux: sudo systemctl disable --now axivow-agent）。",
		SelfProtection: "always-on 自保护只阻止删除、覆盖或停用 Axivow 文件/服务的命令；ls、file、codesign、launchctl print、systemctl status 等只读检查不受影响。",
	}
}

func runAboutCommand(args []string) {
	fs := flag.NewFlagSet("about", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	info := aboutInfo()
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(info); err != nil {
			os.Exit(1)
		}
		return
	}
	fmt.Printf("Axivow Agent %s\n", info.Version)
	fmt.Printf("Vendor: %s (%s)\n", info.Vendor, info.Homepage)
	fmt.Printf("Purpose: %s\n", info.Description)
	fmt.Println("Data collected:")
	for _, item := range info.DataCollected {
		fmt.Printf("  - %s\n", item)
	}
	fmt.Printf("Configuration: %s\n", info.Configuration)
	fmt.Printf("Uninstall: %s\n", info.Uninstall)
	fmt.Printf("Self-protection: %s\n", info.SelfProtection)
}

func printUsage() {
	fmt.Print(`Axivow Agent - 端点安全 Agent

用法:
  axivow-agent <命令> [选项]

命令:
  about [--json]   输出产品身份、数据处理说明与卸载指引
  version          输出版本
  run              运行 Agent 守护进程（--config PATH）
  install          安装用户级产品集成
  uninstall        移除用户级产品集成
  system-install   安装系统级集成（需要 root）
  system-uninstall 移除系统级集成（需要 root）
  enroll           注册端点
  verify           验证本地身份与连通性
  helper           运行每用户 helper
  control          发送控制命令
  purge            清理本地 Agent 状态
  hook             处理产品 Hook 事件（内部使用）

对 Axivow 文件和服务的只读检查不受限制；自保护只阻止删除、覆盖或停用。
`)
}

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
						productID, oversizeEvent, hookSessionID(full), instanceID,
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
				agentAdapter.Descriptor().ID, eventName, hookSessionID(data), instanceID,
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

// runObserveEvent forwards one Claude Code observation event to the helper
// batch endpoint. It never waits for or writes a decision: stdout stays empty.
// When the helper is unavailable, local evaluation still appends the event to
// the spool, but its output is discarded so no decision is fabricated.
func runObserveEvent(agentAdapter integration.Adapter, data []byte, spoolPath, instanceID string, noHelper bool, policy runtime.PolicyBundle, observeMS int) int {
	product := agentAdapter.Descriptor().ID
	if observeMS <= 0 {
		observeMS = 200
	}
	observeTimeout := time.Duration(observeMS) * time.Millisecond
	var launch *runtime.LaunchImage
	if spoolPath != "" {
		launch = claudecode.ObserveLaunchImage(data)
	}
	if spoolPath != "" && !noHelper {
		resp, err := helper.PostClaudeObservation(helper.StatePath(spoolPath), data, observeTimeout, launch)
		switch {
		case err == nil:
			if len(resp.Rejected) > 0 {
				// 观察事件不得阻断客户端；拒绝原因只写 stderr，不含载荷原文。
				fmt.Fprintf(os.Stderr, "Axivow Hook：helper 拒绝 %d 个观察事件：%s\n", len(resp.Rejected), resp.Rejected[0].Error)
			}
			return 0
		default:
			var statusErr *helper.StatusError
			if errors.As(err, &statusErr) {
				// helper 已应答并明确拒绝（无效载荷、未知产品等）：不本地重跑。
				fmt.Fprintf(os.Stderr, "Axivow Hook：helper 明确拒绝观察事件（HTTP %d）：%s\n", statusErr.Code, statusErr.Body)
				return 1
			}
			if !errors.Is(err, helper.ErrInvalidBatchPayload) {
				helper.RecordUnavailable(spoolPath, string(product), agentAdapter.Descriptor().Version, instanceID, err)
			}
		}
	}
	_, ok := integration.HookHandlerFor(agentAdapter)
	if !ok {
		fmt.Fprintf(os.Stderr, "Axivow Hook：产品 %q 未提供 Hook 处理\n", product)
		return 1
	}
	// 本地回退只写 spool：观察事件的决策不得出现在 stdout。
	if err := claudecode.HandleHookWithImage(bytes.NewReader(data), io.Discard, policy, spoolPath, instanceID, launch); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：", err)
		return 1
	}
	return 0
}

// recordHookSessionPID records the current hook process for its native session
// so the Kill Switch can resolve the owning AI client from the process tree.
// It runs in the hook process itself, before the decision is delegated to the
// per-user helper. Failures are ignored: session bookkeeping must never change
// a hook's decision or exit code.
func recordHookSessionPID(spoolPath, product string, payload []byte) {
	if spoolPath == "" || product == "" {
		return
	}
	sessionID := hookSessionID(payload)
	if sessionID == "" {
		return
	}
	_ = runtime.RecordHookSessionPID(spoolPath, sessionID, product, os.Getpid())
}

// hookSessionID extracts the native session id from a hook payload. All
// supported products use "session_id"; payloads without it are ignored.
func hookSessionID(payload []byte) string {
	var probe struct {
		SessionID      string `json:"session_id"`
		ConversationID string `json:"conversationId"`
	}
	if err := json.Unmarshal(payload, &probe); err != nil {
		return ""
	}
	return strings.TrimSpace(cmp.Or(probe.SessionID, probe.ConversationID))
}

// recordInputGap 在核心未能把输入交给 adapter（stdin 读取失败）时记录覆盖缺口。
// 实现了 HookGapRecorder 的产品（如 Hermes）自己写缺口记录；其余产品沿用
// runtime.RecordCoverageGap，保持既有覆盖声明。记录写入失败不影响退出码。
func recordInputGap(agentAdapter integration.Adapter, spoolPath, instanceID, eventName, gapReason, coverageReason, coverageDetail string) {
	if spoolPath == "" {
		return
	}
	if recorder, ok := agentAdapter.(integration.HookGapRecorder); ok {
		_ = recorder.RecordHookGap(spoolPath, instanceID, eventName, gapReason)
		return
	}
	if err := runtime.RecordCoverageGap(spoolPath, string(agentAdapter.Descriptor().ID),
		agentAdapter.Descriptor().Version, instanceID, coverageReason, coverageDetail); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Hook：写入覆盖缺口失败", err)
	}
}

// hookFailure 打印简短错误并返回退出码。stderr 只写简短原因，绝不写载荷或
// 配置内容。
func hookFailure(w io.Writer, agentID string, failClosed bool, err error) int {
	code := hookExitCode(agentID, failClosed, err)
	var failClosedErr *integration.FailClosedError
	if code == 2 && errors.As(err, &failClosedErr) {
		fmt.Fprintln(w, "Axivow Hook：", failClosedErr.Reason)
		return code
	}
	fmt.Fprintln(w, "Axivow Hook：", err)
	return code
}

// hookExitCode 是纯退出码决策：只有 Hermes 且 fail_closed 开启时，
// FailClosedError 才升级为 exit 2（阻断 pre_tool_call）；其他内部错误保持
// exit 1，不把普通故障伪装成阻断。
func hookExitCode(agentID string, failClosed bool, err error) int {
	var failClosedErr *integration.FailClosedError
	if agentID == productHermes && failClosed && errors.As(err, &failClosedErr) {
		return 2
	}
	return 1
}

// runHelperCommand runs the per-user helper: it optionally refreshes product
// integrations, then serves synchronous hook decisions over loopback.
func runHelperCommand(args []string) {
	if len(args) == 1 && args[0] == "refresh-cli-versions" {
		if err := agy.RefreshCLIVersion(context.Background()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	fs := flag.NewFlagSet("helper", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	ensure := fs.Bool("ensure-integration", false, "启动时安装/修复当前用户的 AI 产品集成（默认全部已知产品）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：", err)
		os.Exit(2)
	}
	// 计划任务/LaunchAgent 与手动启动可能同时拉起 helper；后者静默退出，
	// 避免两个进程争抢同一份 helper.json。锁不可用不应阻断 Hook 决策。
	lockPath := filepath.Join(filepath.Dir(*configPath), "helper.lock")
	release, locked, lockErr := helper.AcquireSingleInstance(lockPath)
	if lockErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：单实例锁不可用：", lockErr)
	} else if !locked {
		fmt.Println("Axivow Helper 已在运行，本实例退出")
		return
	} else {
		defer release()
	}
	registry := integration.DefaultAdapters()
	applyCursorSettings(registry, cfg)
	applyDeepSeekHarnessSettings(registry, cfg)
	integration.ConfigureCodex(registry, cfg.Integrations.Codex.Scope)
	home, _ := os.UserHomeDir()
	statePath := helper.StatePath(cfg.EventSpoolPath())
	state, err := helper.LoadOrCreateState(statePath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：读取状态失败：", err)
		os.Exit(1)
	}
	adapters := map[adapter.ProductID]integration.Adapter{}
	var defaultAdapter integration.Adapter
	for _, id := range registry.List() {
		if agentAdapter, ok := registry.Get(id); ok {
			adapters[id] = agentAdapter
			if defaultAdapter == nil {
				defaultAdapter = agentAdapter
			}
		}
	}
	if claude, ok := registry.Get("claude-code"); ok {
		// 未带产品标识的旧请求按 Claude Code 处理，保持现有行为。
		defaultAdapter = claude
	}
	failClosedMap, offline, deferPID := helperFailureOptions(&cfg, registry.List())
	srv, err := helper.Start(helperServerOptions(cfg, state, home, defaultAdapter, adapters, failClosedMap, offline, deferPID))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：启动失败：", err)
		os.Exit(1)
	}
	defer srv.Close()
	state.URL = srv.URL()
	if err := helper.SaveState(statePath, state); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Helper：写入状态失败：", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go refreshUserCLIVersions(ctx)
	// ProtectHome=read-only 下 daemon 不能写用户 home；helper 以用户身份从
	// /run/axivow/<uid>.json 读取并写入自己的 ~/.axivow。启动时立即同步，
	// 之后轮询 daemon 轮换 capability 后的状态变化。
	go bridgeipc.SyncLoop(ctx, home, 10*time.Second, func(err error) {
		fmt.Fprintln(os.Stderr, "Axivow Helper：同步 bridge 状态失败：", err)
	})
	startUserSpoolReclaim(ctx, cfg)
	startUserSessionRecordsCleanup(ctx, cfg)
	fmt.Printf("Axivow Helper 已启动：%s\n", srv.URL())
	if *ensure {
		// Integration repair runs after the server is ready: a slow or
		// permission-blocked product install (for example macOS TCC gating a
		// user data directory) must not keep hooks on the local fallback path.
		// The pass repeats every integrations.ensure_interval_seconds so a
		// product the user installs later is picked up without restarting the
		// helper. It exits with ctx on SIGTERM/SIGINT.
		go runUserIntegrationEnsure(ctx, cfg, registry, agents, *all, home, *configPath)
	}
	<-ctx.Done()
}

func refreshUserCLIVersions(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := agy.RefreshCLIVersion(ctx); err != nil && ctx.Err() == nil {
			fmt.Fprintln(os.Stderr, "Axivow Helper:", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// helperServerOptions maps the YAML runtime limits into the helper server.
// Judgment risk bounds come from runtime.judgment_risk_* so a user's risk
// file cannot grow without the operator-set limits.
func helperServerOptions(
	cfg config.Config,
	state helper.State,
	home string,
	defaultAdapter integration.Adapter,
	adapters map[adapter.ProductID]integration.Adapter,
	failClosed map[adapter.ProductID]bool,
	offline bool,
	deferPID *bool,
) helper.Options {
	return helper.Options{
		Addr:               "127.0.0.1:0",
		Capability:         state.Capability,
		PolicyPath:         cfg.PolicyCachePath(),
		SpoolPath:          cfg.EventSpoolPath(),
		Home:               home,
		Adapter:            defaultAdapter,
		Adapters:           adapters,
		FailClosed:         failClosed,
		Offline:            offline,
		DeferPIDResolution: deferPID,
		RiskMaxSessions:    cfg.Runtime.JudgmentRiskMaxSessions,
		RiskTTL:            time.Duration(cfg.Runtime.JudgmentRiskTTLHours) * time.Hour,
	}
}

// installAdapterWithOwnership runs one per-home install and restores ownership
// of the Axivow-managed files afterwards. Ownership failures are returned
// separately: they must be reported, but must not turn a successful install
// into a product failure or stop other products.
func installAdapterWithOwnership(agentAdapter integration.Adapter, opts integration.InstallOptions, paths integration.InstallPaths) ([]error, error) {
	ownership := integration.NewInstallOwnership(opts.Home)
	managed := integration.ManagedInstallPaths(agentAdapter, opts, paths)
	ownership.Capture(managed...)
	// Axivow-exclusive trees (Claude Mods plugin dir) are chowned recursively;
	// shared product directories are never walked.
	for _, root := range integration.RecursiveOwnershipPaths(agentAdapter, opts) {
		ownership.CaptureTree(root)
	}
	if err := agentAdapter.Install(opts); err != nil {
		return nil, err
	}
	// The adapter may have created additional files (for example Cline hook
	// scripts or an install outcome); refresh the managed list before restoring.
	managed = integration.ManagedInstallPaths(agentAdapter, opts, paths)
	return ownership.Restore(managed...), nil
}

// agentList accepts repeated --agent flags and comma-separated values.
type agentList []string

func (a *agentList) String() string { return strings.Join(*a, ",") }

func (a *agentList) Set(value string) error {
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			*a = append(*a, part)
		}
	}
	return nil
}

// selectedAdapters resolves --agent/--all. No selector means every known
// product, matching install/uninstall/purge defaults.
func selectedAdapters(registry *integration.Registry, agents agentList, all bool) ([]integration.Adapter, error) {
	if all || len(agents) == 0 {
		out := make([]integration.Adapter, 0, len(registry.List()))
		for _, id := range registry.List() {
			if agentAdapter, ok := registry.Get(id); ok {
				out = append(out, agentAdapter)
			}
		}
		return out, nil
	}
	seen := map[adapter.ProductID]bool{}
	var out []integration.Adapter
	for _, name := range agents {
		id := adapter.ProductID(name)
		if seen[id] {
			continue
		}
		agentAdapter, ok := registry.Get(id)
		if !ok {
			return nil, fmt.Errorf("未知产品 %q（已知：%v）", name, registry.List())
		}
		seen[id] = true
		out = append(out, agentAdapter)
	}
	return out, nil
}

// shouldInstall reports whether an install pass should touch this adapter.
// integrations.<product>.enabled=false skips that product's installation only;
// uninstall always runs so disabling an integration never leaves Axivow entries
// behind. When the configuration could not be loaded (cfg == nil) the enabled
// flag cannot be confirmed, so products with an install switch are skipped.
func shouldInstall(install bool, cfg *config.Config, agentAdapter integration.Adapter) bool {
	if !install {
		return true
	}
	if cfg == nil {
		switch agentAdapter.Descriptor().ID {
		case adapter.ProductID("codex"),
			adapter.ProductID("kilocode"),
			adapter.ProductID("workbuddy"),
			adapter.ProductID("qoder"),
			adapter.ProductID("qoder-cn"),
			adapter.ProductID("hermes"),
			adapter.ProductID("antigravity"),
			adapter.ProductID("deepseek-harness"):
			return false
		default:
			return true
		}
	}
	switch agentAdapter.Descriptor().ID {
	case adapter.ProductID("codex"):
		return cfg.Integrations.Codex.IsEnabled()
	case adapter.ProductID("kilocode"):
		return cfg.Integrations.Kilocode.IsEnabled()
	case adapter.ProductID("workbuddy"):
		return cfg.Integrations.WorkBuddy.IsEnabled()
	case adapter.ProductID("qoder"):
		return cfg.Integrations.Qoder.IsEnabled()
	case adapter.ProductID("qoder-cn"):
		return cfg.Integrations.QoderCN.IsEnabled()
	case adapter.ProductID("hermes"):
		// Hermes shell hooks 是显式 opt-in：enabled 默认 false。
		return cfg.Integrations.Hermes.IsEnabled()
	case adapter.ProductID("antigravity"):
		return cfg.Integrations.Antigravity.Enabled
	case adapter.ProductID("cline"):
		return cfg.Integrations.Cline.IsEnabled()
	case adapter.ProductID("deepseek-harness"):
		// DeepSeek Harness bundle 安装是显式 opt-in：enabled 默认 false。
		return cfg.Integrations.DeepSeekHarness.IsEnabled()
	default:
		return true
	}
}

// qoderConfigDir returns the YAML config_dir override for a Qoder variant.
func qoderConfigDir(cfg *config.Config, id adapter.ProductID) string {
	if cfg == nil {
		return ""
	}
	switch id {
	case adapter.ProductID("qoder"):
		return cfg.Integrations.Qoder.ConfigDir
	case adapter.ProductID("qoder-cn"):
		return cfg.Integrations.QoderCN.ConfigDir
	default:
		return ""
	}
}

// isQoderAdapter reports whether the adapter is one of the Qoder variants,
// which are installed separately for every real user home.
func isQoderAdapter(a integration.Adapter) bool {
	id := a.Descriptor().ID
	return id == adapter.ProductID("qoder") || id == adapter.ProductID("qoder-cn")
}

// adapterPathsFor resolves product paths, applying the Qoder config_dir
// override when configured.
func adapterPathsFor(a integration.Adapter, cfg *config.Config, home, stateDir string) integration.InstallPaths {
	paths := a.Paths(home, stateDir)
	if override := qoderConfigDir(cfg, a.Descriptor().ID); override != "" {
		paths.SettingsPath = qoderadapter.SettingsPath(override)
		paths.ProductStatePath = qoderadapter.StatePath(override)
	}
	return paths
}

// manageHomesFor returns the homes an install/uninstall pass should touch.
// Qoder variants are per-user integrations: a machine service installs them
// for every real user home enumerated by discovery.user_homes_glob. An
// explicit settings override targets only the current home.
func manageHomesFor(a integration.Adapter, cfg *config.Config, home string, explicitSettings bool) []string {
	if !isQoderAdapter(a) || explicitSettings || cfg == nil {
		return []string{home}
	}
	homes := app.DiscoveryHomes(cfg)
	if len(homes) == 0 {
		return []string{home}
	}
	return homes
}

// skipInstallReason reports why an install pass must skip this adapter, or ""
// when it may proceed. When the configuration could not be loaded (cfg == nil)
// the enabled flag cannot be confirmed, so products with an install switch are
// skipped; WorkBuddy additionally requires the validated 1–120 hook timeout,
// so a failed config load must not write timeout 0.
func skipInstallReason(cfg *config.Config, agentAdapter integration.Adapter) string {
	if cfg == nil {
		switch agentAdapter.Descriptor().ID {
		case adapter.ProductID("workbuddy"):
			return "configuration not loaded; cannot validate integrations.workbuddy.hook_timeout_seconds (1-120)"
		case adapter.ProductID("codex"),
			adapter.ProductID("kilocode"),
			adapter.ProductID("qoder"),
			adapter.ProductID("qoder-cn"),
			adapter.ProductID("hermes"),
			adapter.ProductID("antigravity"),
			adapter.ProductID("deepseek-harness"):
			return fmt.Sprintf("configuration not loaded; cannot confirm integrations.%s.enabled", integrationConfigKey(agentAdapter.Descriptor().ID))
		default:
			return ""
		}
	}
	if !shouldInstall(true, cfg, agentAdapter) {
		return fmt.Sprintf("disabled in configuration (integrations.%s.enabled=false)", integrationConfigKey(agentAdapter.Descriptor().ID))
	}
	return ""
}

// integrationConfigKey maps a product ID to its YAML key where they differ.
func integrationConfigKey(id adapter.ProductID) string {
	switch id {
	case adapter.ProductID("qoder-cn"):
		return "qoder_cn"
	case adapter.ProductID("deepseek-harness"):
		return "deepseek_harness"
	default:
		return string(id)
	}
}

// hookTimeouts returns the per-product handler timeouts. Each product reads its
// own configuration block. WorkBuddy needs a validated 1–120 value, so callers
// must skip its install when cfg is nil (see skipInstallReason).
func hookTimeouts(cfg *config.Config, id adapter.ProductID) (normal, short int) {
	if cfg == nil {
		return 0, 0
	}
	switch id {
	case adapter.ProductID("codex"):
		return cfg.Integrations.Codex.HookTimeoutSeconds, cfg.Integrations.Codex.HookTimeoutShortSeconds
	case adapter.ProductID("workbuddy"):
		return cfg.Integrations.WorkBuddy.HookTimeoutSeconds, 0
	default:
		return 0, 0
	}
}

// installOptionsFor assembles per-adapter install inputs. Product-specific
// budgets stay in the adapter's own config block; other adapters ignore them.
func installOptionsFor(agentAdapter integration.Adapter, cfg *config.Config, home, exe, configPath string, paths integration.InstallPaths) integration.InstallOptions {
	opts := integration.InstallOptions{
		Home:             home,
		ExePath:          exe,
		AxivowConfigPath: configPath,
		SettingsPath:     paths.SettingsPath,
		ProductStatePath: paths.ProductStatePath,
	}
	if cfg != nil {
		// 需要 shell hooks 的产品（Hermes）只从 YAML 读取安装设置；其余产品
		// 忽略该字段。
		opts.Hooks = integration.HookSettings{
			Enabled:        cfg.Integrations.Hermes.Enabled,
			TimeoutSeconds: cfg.Integrations.Hermes.HookTimeoutSeconds,
			FailClosed:     cfg.Integrations.Hermes.FailClosed,
		}
	}
	switch agentAdapter.Descriptor().ID {
	case adapter.ProductID("antigravity"):
		opts.Hooks = integration.HookSettings{}
		if cfg != nil {
			opts.Hooks.Enabled = cfg.Integrations.Antigravity.Enabled
		}
	case adapter.ProductID("codex"):
		opts.HookTimeoutSeconds, opts.HookTimeoutShortSeconds = hookTimeouts(cfg, adapter.ProductID("codex"))
		if cfg != nil {
			opts.CodexScope = cfg.Integrations.Codex.Scope
		}
	case adapter.ProductID("openclaw"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.OpenClaw.HookTimeoutSeconds
			opts.MaxObserveInflight = cfg.Integrations.OpenClaw.MaxObserveInflight
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	case adapter.ProductID("kilocode"):
		if cfg != nil {
			// helper.json 与事件 spool 同目录；它不等同于策略缓存目录。
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	case adapter.ProductID("qoder"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.Qoder.HookTimeoutSeconds
		}
	case adapter.ProductID("qoder-cn"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.QoderCN.HookTimeoutSeconds
		}
	case adapter.ProductID("workbuddy"):
		if cfg != nil {
			opts.HookTimeoutSeconds = cfg.Integrations.WorkBuddy.HookTimeoutSeconds
		}
	case adapter.ProductID("cursor"):
		if cfg != nil {
			opts.Workspaces = cfg.CursorProjectRoots()
		}
	case adapter.ProductID("cline"):
		if cfg != nil {
			opts.InstallScope = cfg.Integrations.Cline.InstallScope
			opts.WorkspaceRoots = cfg.Integrations.Cline.WorkspaceRoots
			opts.ManageHooksEnabled = cfg.Integrations.Cline.ManageHooksEnabled
		}
	case adapter.ProductID("deepseek-harness"):
		if cfg != nil {
			opts.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
			opts.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
			opts.HookTimeoutSeconds = cfg.Integrations.DeepSeekHarness.HookTimeoutSeconds
			opts.MaxObserveInflight = cfg.Integrations.DeepSeekHarness.MaxObserveInflight
			opts.PluginFailClosed = cfg.Integrations.DeepSeekHarness.FailClosed
			opts.HelperStatePath = helper.StatePath(cfg.EventSpoolPath())
		}
	}
	return opts
}

// managedUserHome 决定产品集成写入哪个用户。安装脚本用 dscl/getent 得到真实
// home 并把 --config 指到该用户的 ~/.axivow/agent.yaml；sudo 有时不会改掉进程
// HOME，继续用 os.UserHomeDir 会把 Hook 写到 root。配置或路径位于 .axivow
// 下时以它为准，机器级配置才回退进程 home。自定义 spool 仍决定状态目录。
func managedUserHome(configPath string, cfg *config.Config, processHome string) (home, stateDir string) {
	if processHome == "" {
		processHome = string(filepath.Separator)
	}
	home = processHome
	stateDir = filepath.Join(home, ".axivow")
	if user, dir, ok := homeFromAxivowDir(filepath.Dir(configPath)); ok {
		home, stateDir = user, dir
	}
	if cfg == nil {
		return home, stateDir
	}
	spool := strings.TrimSpace(cfg.EventSpoolPath())
	if spool == "" {
		return home, stateDir
	}
	dir := filepath.Dir(spool)
	stateDir = dir
	if user, _, ok := homeFromAxivowDir(dir); ok {
		home = user
	}
	return home, stateDir
}

func homeFromAxivowDir(dir string) (home, stateDir string, ok bool) {
	if filepath.Base(dir) != ".axivow" {
		return "", "", false
	}
	parent := filepath.Dir(dir)
	if parent == "" || parent == dir || parent == "." {
		return "", "", false
	}
	return parent, dir, true
}

// runManageCommand 安装/卸载各 AI 产品的 Axivow 接入组件（默认全部已知产品）。
func runManageCommand(cmd string, args []string) {
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	configFlag := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	modsState := fs.String("mods-state", "", "产品状态文件覆盖路径（Claude Code Mods bridge；仅 install 使用）")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	allUsers := fs.Bool("all-users", false, "以机器服务身份为所有已检测用户安装/修复集成（需要 root/管理员）")
	ifDue := fs.Bool("if-due", false, "配合 --all-users：未到 integrations.user_repair_interval_seconds 时直接退出")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if cmd == "uninstall" {
		if err := checkLocalUninstall(cmd); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	exePath, err := filepath.Abs(exe)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(1)
	}
	processHome, _ := os.UserHomeDir()
	configPath := *configFlag
	if configPath == "" {
		configPath = "configs/agent.yaml"
	}
	configAbs, absErr := filepath.Abs(configPath)
	if absErr != nil {
		fmt.Fprintln(os.Stderr, "Axivow：", absErr)
		os.Exit(1)
	}
	// User-level integrations keep their installation state beside the user's
	// own hook state (~/.axivow), never in the root-owned shared directory:
	// install/uninstall run as the user, so the shared policy-cache directory
	// is not writable and capabilities read the per-user copy.
	// 先加载配置，再按配置路径决定用户 home。sudo 可能把进程 HOME 留在
	// root，不能用它覆盖安装脚本已经解析出的用户目录。
	var cfg *config.Config
	if loaded, err := config.Load(configPath); err == nil {
		cfg = &loaded
	} else if cmd == "install" {
		// 配置不可读时无法确认 opt-in；安装按未启用处理，绝不猜测并改写产品配置。
		fmt.Fprintf(os.Stderr, "Axivow: cannot read config %q; integrations are treated as disabled: %v\n", configPath, err)
	}
	home, stateDir := managedUserHome(configAbs, cfg, processHome)
	registry := integration.DefaultAdapters()
	if cfg != nil {
		applyCursorSettings(registry, *cfg)
		applyDeepSeekHarnessSettings(registry, *cfg)
		integration.ConfigureCodex(registry, cfg.Integrations.Codex.Scope)
	}
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	if *allUsers {
		if cmd != "install" {
			fmt.Fprintln(os.Stderr, "Axivow: --all-users 只用于 install")
			os.Exit(2)
		}
		if *settings != "" || *modsState != "" {
			fmt.Fprintln(os.Stderr, "Axivow: --all-users 不能与 --settings/--mods-state 单用户覆盖同时使用")
			os.Exit(2)
		}
		runAllUsersInstall(cfg, selected, exePath, *ifDue)
		return
	}
	if *ifDue {
		fmt.Fprintln(os.Stderr, "Axivow: --if-due 只能与 --all-users 一起使用")
		os.Exit(2)
	}
	failures := 0
	for _, agentAdapter := range selected {
		if cmd == "install" {
			if reason := skipInstallReason(cfg, agentAdapter); reason != "" {
				printInstallOutcome(agentAdapter.Descriptor().DisplayName, integration.InstallOutcome{
					Status: integration.InstallStatusSkipped,
					Reason: reason,
				})
				continue
			}
		}
		homes := manageHomesFor(agentAdapter, cfg, home, *settings != "")
		for _, targetHome := range homes {
			paths := adapterPathsFor(agentAdapter, cfg, targetHome, stateDir)
			if *settings != "" {
				paths.SettingsPath = *settings
			}
			if *modsState != "" && string(agentAdapter.Descriptor().ID) == productClaudeCode {
				// 只覆盖 Claude Code 的 Mods 状态文件；其他产品的状态路径必须
				// 保持 adapter 默认，否则会把 OpenClaw 等状态写进 mods-bridge.json。
				paths.ProductStatePath = *modsState
			}
			var ownershipFixes []error
			if cmd == "install" {
				ownershipFixes, err = installAdapterWithOwnership(
					agentAdapter,
					installOptionsFor(agentAdapter, cfg, targetHome, exePath, configAbs, paths),
					paths,
				)
			} else {
				options := integration.UninstallOptions{
					Home:             targetHome,
					ExePath:          exePath,
					AxivowConfigPath: configAbs,
					SettingsPath:     paths.SettingsPath,
					ProductStatePath: paths.ProductStatePath,
				}
				if cfg != nil {
					options.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
					options.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
					options.CodexScope = cfg.Integrations.Codex.Scope
				}
				err = agentAdapter.Uninstall(options)
			}
			if err != nil {
				failures += reportManageError(cmd, agentAdapter, targetHome, err)
				continue
			}
			// chown 失败不阻断其他产品，但必须如实计入安装报告。
			for _, fix := range ownershipFixes {
				failures++
				fmt.Fprintf(os.Stderr, "Axivow: %s installed, but restoring file ownership failed (%s): %v\n", agentAdapter.Descriptor().ID, targetHome, fix)
			}
			if cmd == "install" {
				if reporter, ok := agentAdapter.(integration.InstallOutcomeReporter); ok {
					printInstallOutcome(agentAdapter.Descriptor().DisplayName, reporter.LastInstallOutcome())
					continue
				}
				outcome := integration.InstallOutcome{Status: integration.InstallStatusInstalled}
				if paths.SettingsPath != "" {
					outcome.Paths = []string{paths.SettingsPath}
				}
				printInstallOutcome(agentAdapter.Descriptor().DisplayName, outcome)
				continue
			}
			if paths.SettingsPath != "" {
				fmt.Printf("  ok    %-20s uninstalled (%s)\n", installDisplayName(agentAdapter.Descriptor().DisplayName), paths.SettingsPath)
			} else {
				fmt.Printf("  ok    %-20s uninstalled\n", installDisplayName(agentAdapter.Descriptor().DisplayName))
			}
		}
	}
	if cmd == "install" {
		// 记录 Axivow 管理标记：purge 只在该标记存在时删除用户自己的 agent.yaml。
		ids := make([]string, 0, len(selected))
		for _, agentAdapter := range selected {
			ids = append(ids, string(agentAdapter.Descriptor().ID))
		}
		if err := app.WriteUserStateMarker(stateDir, ids); err != nil {
			fmt.Fprintln(os.Stderr, "Axivow: failed to write the user management marker:", err)
		}
	}
	if failures > 0 {
		os.Exit(1)
	}
}

// reportManageError classifies one per-product install/uninstall error and
// returns the failure increment. A missing product CLI/config during install
// (for example OpenClaw is not installed) is a skip, not a failure: install
// --all must not exit non-zero on a machine without that product.
func reportManageError(cmd string, agentAdapter integration.Adapter, targetHome string, err error) int {
	name := installDisplayName(agentAdapter.Descriptor().DisplayName)
	if cmd == "install" {
		switch {
		case integration.IsMissingProductError(err):
			printInstallOutcome(name, integration.InstallOutcome{Status: integration.InstallStatusSkipped, Reason: "not installed"})
			return 0
		case integration.IsUnsupportedProductError(err):
			printInstallOutcome(name, integration.InstallOutcome{Status: integration.InstallStatusSkipped, Reason: "unsupported version or configuration"})
			return 0
		}
	}
	if cmd == "install" {
		fmt.Fprintf(os.Stderr, "  fail  %-20s %v\n", name, err)
	} else {
		fmt.Fprintf(os.Stderr, "  fail  %-20s uninstall %s: %v\n", name, targetHome, err)
	}
	return 1
}

// runEnrollCommand 执行一次性注册：从 stdin 读注册码，换取 Agent Bearer 令牌并保存。
func runEnrollCommand(args []string) {
	fs := flag.NewFlagSet("enroll", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", "", "身份材料目录（默认使用配置中的 state.identity_dir）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	dir := *identityDir
	if dir == "" {
		dir = cfg.IdentityDirPath()
	}
	code, err := io.ReadAll(io.LimitReader(os.Stdin, 4096))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: failed to read the enrollment code:", err)
		os.Exit(1)
	}
	codeStr := strings.TrimSpace(string(code))
	if codeStr == "" {
		fmt.Fprintln(os.Stderr, "Axivow: provide the one-time enrollment code on stdin")
		os.Exit(2)
	}
	hostname := platform.Hostname()
	identity, err := enrollment.Run(context.Background(), cfg.Backend.Endpoint, codeStr, version, hostname, dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: enrollment failed:", err)
		os.Exit(1)
	}
	fmt.Printf("Enrollment succeeded: endpoint_id=%s installation_id=%s\n", identity.EndpointID, identity.InstallationID)
}

// runVerifyCommand 用本机保存的 Agent Bearer 令牌调用无副作用的
// GET /api/v1/agent/auth-check。安装脚本在检测到既有身份时先运行本命令，
// 只有控制面明确接受令牌才跳过注册；401 或其他失败返回非零退出码。
func runVerifyCommand(args []string) {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	identityDir := fs.String("identity-dir", "", "身份材料目录（默认使用配置中的 state.identity_dir）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	dir := *identityDir
	if dir == "" {
		dir = cfg.IdentityDirPath()
	}
	id, err := enrollment.LoadIdentity(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: failed to read local identity:", err)
		os.Exit(1)
	}
	if err := verifyAgentToken(context.Background(), cfg.Backend.Endpoint, id.AgentToken); err != nil {
		fmt.Fprintln(os.Stderr, "Axivow: agent token verification failed:", err)
		os.Exit(1)
	}
	fmt.Println("Agent token is valid.")
}

func verifyAgentToken(ctx context.Context, backendURL, token string) error {
	url := strings.TrimRight(backendURL, "/") + "/api/v1/agent/auth-check"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := enrollment.NewHTTPClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	switch resp.StatusCode {
	case http.StatusNoContent:
		return nil
	case http.StatusUnauthorized:
		return errors.New("control plane rejected the token (401)")
	default:
		return fmt.Errorf("control plane returned HTTP %d", resp.StatusCode)
	}
}

// runPurgeCommand performs a complete, Axivow-owned uninstall. It runs the
// same app.Purge implementation as remote uninstall: stop service → restore
// network → remove helper units and product integrations → delete white-listed
// user files → delete machine state → delete binary. A corrupt or missing
// cleanup configuration uses default paths when it cannot be read.
func runPurgeCommand(args []string) {
	fs := flag.NewFlagSet("purge", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径（不可读时按默认路径卸载）")
	settings := fs.String("settings", "", "产品配置文件覆盖路径（Claude Code 为 settings.json）")
	stateDirFlag := fs.String("state-dir", "", "机器级状态目录（配置不可读时用于恢复 DNS/代理/hosts 状态）")
	dryRun := fs.Bool("dry-run", false, "只打印将删除的内容，不实际删除")
	// The download wrapper uses this compatibility marker so older CLIs fail closed.
	fs.Bool("require-password", false, "require the password-capable purge entry point")
	var agents agentList
	fs.Var(&agents, "agent", "只处理指定产品（可重复或逗号分隔；默认全部）")
	all := fs.Bool("all", false, "处理全部已知产品")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if !*dryRun {
		if err := checkLocalUninstall("purge"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	exe, _ := os.Executable()
	configAbs, _ := filepath.Abs(*configPath)
	opts := app.PurgeOptions{ConfigPath: configAbs, ExePath: exe, DryRun: *dryRun}

	registry := integration.DefaultAdapters()
	var cfg *config.Config
	if loaded, err := config.Load(*configPath); err == nil {
		cfg = &loaded
		applyCursorSettings(registry, loaded)
		applyDeepSeekHarnessSettings(registry, loaded)
		opts.StateDir = filepath.Dir(loaded.PolicyCachePath())
		opts.IdentityDir = loaded.IdentityDirPath()
		opts.PolicyCache = loaded.PolicyCachePath()
		opts.EventSpool = loaded.EventSpoolPath()
		opts.Homes = app.DiscoveryHomes(&loaded)
	} else {
		fmt.Fprintf(os.Stderr, "Axivow：配置不可读，使用默认路径卸载：%v\n", err)
	}
	if *stateDirFlag != "" {
		// 显式 --state-dir 优先于配置推导，用于配置损坏时恢复网络状态。
		opts.StateDir = *stateDirFlag
	}
	selected, err := selectedAdapters(registry, agents, *all)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow:", err)
		os.Exit(2)
	}
	if len(opts.Homes) == 0 {
		opts.Homes = platform.DefaultHomes()
	}
	// 产品集成撤销与本地 purge 共用同一循环；每个 home 的失败只影响该用户。
	opts.UninstallAdapters = func(targetHome string) error {
		var errs []error
		applied := false
		stateDir := filepath.Join(targetHome, ".axivow")
		for _, agentAdapter := range selected {
			paths := adapterPathsFor(agentAdapter, cfg, targetHome, stateDir)
			if *settings != "" {
				paths.SettingsPath = *settings
			}
			options := integration.UninstallOptions{
				Home:             targetHome,
				ExePath:          exe,
				AxivowConfigPath: filepath.Join(targetHome, ".axivow", "agent.yaml"),
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
			}
			if cfg != nil {
				options.ProductProfile = cfg.Integrations.DeepSeekHarness.Profile
				options.ProductBinaryPath = cfg.Integrations.DeepSeekHarness.BinaryPath
			}
			if err := agentAdapter.Uninstall(options); err != nil {
				// 某个产品 CLI 不存在不等于整个 home 卸载失败：其他产品（例如
				// 文件式 Hook）已经清理成功，不能被合并错误掩盖。
				if integration.IsMissingProductError(err) {
					continue
				}
				errs = append(errs, fmt.Errorf("%s: %w", agentAdapter.Descriptor().ID, err))
				continue
			}
			applied = true
		}
		if len(errs) > 0 {
			return errors.Join(errs...)
		}
		if !applied {
			return integration.ErrProductNotInstalled
		}
		return nil
	}
	report := app.Purge(context.Background(), opts)
	report.Print(os.Stdout)
	if report.Failures() > 0 {
		os.Exit(1)
	}
	if report.Deferred() > 0 {
		os.Exit(3)
	}
}

func runDaemon(args []string) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("加载 YAML 配置失败", "error", err)
		os.Exit(2)
	}
	// SCM 会丢弃服务进程的 stdout；服务模式下同时写入策略缓存目录旁的
	// agent.log。文件打开失败只退回 stdout，不阻止服务启动。
	if isWindowsServiceMode() {
		if serviceLogger, closeLog, logErr := newServiceLogger(cfg); logErr == nil {
			logger = serviceLogger
			defer closeLog()
		} else {
			logger.Warn("服务日志文件不可写，退回标准输出", "error", logErr)
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	run := func(ctx context.Context) error {
		return app.New(logger, version, cfg, *configPath).Run(ctx)
	}
	if served, err := runWindowsService(serviceName, logger, run); served {
		if err != nil {
			logger.Error("Windows 服务退出", "error", err)
			os.Exit(1)
		}
		return
	}
	if err := run(ctx); err != nil {
		logger.Error("Agent 退出", "error", err)
		os.Exit(1)
	}
}
