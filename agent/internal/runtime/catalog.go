package runtime

import (
	"sort"
	"strings"
	"sync"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// eventCatalog 是按产品注册的事件目录：哪些原生事件可被策略引用，以及哪些
// 事件是已验证的同步阻断点。
type eventCatalog struct {
	events      map[string]bool
	synchronous map[string]bool
}

var (
	catalogMu sync.RWMutex
	catalogs  = map[string]eventCatalog{}
	// redactable 记录各产品上 Axivow 能真正改写 payload 的事件；未注册的产品
	// 和事件一律不改写，也不声称已改写。
	redactable = map[string]map[string]bool{}
	// noRedactionProducts 记录契约上无法改写 payload 的产品。未限定
	// scope.products 的 redact 校验会跳过这些产品，但运行时仍返回不可改写。
	noRedactionProducts = map[string]bool{}
)

// claudeCodeEvents 来源于 Claude Code Settings Hook 事件目录
// （agent/internal/adapter/claudecode 的 managedEvents）。
var claudeCodeEvents = []string{
	"SessionStart", "Setup", "InstructionsLoaded",
	"UserPromptSubmit", "UserPromptExpansion", "MessageDisplay",
	"PreToolUse", "PermissionRequest", "PostToolUse",
	"PostToolUseFailure", "PostToolBatch", "PermissionDenied",
	"Notification", "SubagentStart", "SubagentStop",
	"TaskCreated", "TaskCompleted", "Stop",
	"StopFailure", "TeammateIdle", "ConfigChange",
	"CwdChanged", "DirectoryAdded", "FileChanged",
	"WorktreeCreate", "WorktreeRemove", "PreCompact",
	"PostCompact", "PreModelSwitch", "PostModelSwitch",
	"SessionEnd", "Elicitation", "ElicitationResult",
}

// claudeCodeSynchronousEvents 是已实机验证可同步阻断/改写的控制点。
// M1 契约把 PermissionRequest、ConfigChange、PostToolBatch 纳入同步阻断；
// 只有 PreToolUse 可改写（updatedInput）。
var claudeCodeSynchronousEvents = []string{
	"UserPromptSubmit", "PreToolUse", "PermissionRequest", "ConfigChange", "PostToolBatch",
}

// codexEvents 是 Codex 官方文档列出的 12 个 hook 事件，事件名保持官方
// PascalCase；契约见 docs/architecture/codex-adapter-hooks.md §2。
// PreModelRequest/PostModelRequest 是 experimental 且未文档化，只出现在能力表，
// 不注册到事件目录，策略引用它们会得到明确的未知事件解析错误。
var codexEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
	"PreToolUse", "PostToolUse", "PermissionRequest",
	"PreCompact", "PostCompact", "UserPromptSubmit", "Stop", "Interrupt",
}

// codexSynchronousEvents 是 Codex 上已验证可同步阻断的控制点。
var codexSynchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

// cursorEvents 是 Cursor Agent Hooks 官方文档列出的 21 个事件，事件名保持官方
// camelCase；契约见 docs/architecture/cursor-adapter-hooks.md §2。不同产品的
// 事件名不互译：Cursor 目录不接受其他产品的 PascalCase 名称，策略引用未知事件
// 会得到明确的解析错误。
var cursorEvents = []string{
	"sessionStart", "sessionEnd", "preToolUse", "postToolUse",
	"postToolUseFailure", "subagentStart", "subagentStop",
	"beforeShellExecution", "afterShellExecution",
	"beforeMCPExecution", "afterMCPExecution",
	"beforeReadFile", "afterFileEdit", "beforeSubmitPrompt",
	"preCompact", "stop", "afterAgentResponse", "afterAgentThought",
	"beforeTabFileRead", "afterTabFileEdit", "workspaceOpen",
}

// cursorSynchronousEvents 是 Cursor 契约确认的 7 个同步控制点；其余 14 个事件
// 只 Observe。其中只有 preToolUse 支持 updated_input 改写。
var cursorSynchronousEvents = []string{
	"preToolUse", "subagentStart", "beforeShellExecution",
	"beforeMCPExecution", "beforeReadFile", "beforeTabFileRead",
	"beforeSubmitPrompt",
}

// kilocodeEvents 是 Kilo Code 插件 API 中 Axivow 注册的事件，注册名与
// docs/architecture/kilocode-adapter-hooks.md §5 逐字一致。permission.ask 自
// 7.3.0 起运行时无触发点，不注册；未列出的 experimental/流式事件同样不注册。
var kilocodeEvents = []string{
	"plugin.loaded",
	"chat.message",
	"tool.execute.before",
	"tool.execute.after",
	"command.execute.before",
	"experimental.session.compacting",
	"event.session.created",
	"event.session.status",
	"event.session.error",
	"event.session.compacted",
	"event.permission.asked",
	"event.permission.replied",
	"event.file.edited",
	"event.file.watcher.updated",
	"event.command.executed",
}

// kilocodeSynchronousEvents 是 Kilo 上已验证可同步阻断的控制点。
// tool.execute.before 的 throw 会阻止单次工具调用；permission.ask 不可用。
var kilocodeSynchronousEvents = []string{"tool.execute.before"}

// openclawEvents 是 OpenClaw typed plugin hooks 的 P0 事件目录，事件名保持
// OpenClaw 原生 snake_case；契约见 docs/architecture/openclaw-adapter-hooks.md §3。
var openclawEvents = []string{
	"session_start", "session_end",
	"before_agent_run", "llm_input", "llm_output",
	"before_tool_call", "after_tool_call", "agent_end",
	"message_received", "message_sent",
	"before_compaction", "after_compaction",
	"subagent_spawned", "subagent_ended",
}

// openclawSynchronousEvents 是 OpenClaw 上已实机验证可同步阻断的控制点。
var openclawSynchronousEvents = []string{"before_agent_run", "before_tool_call"}

// qoderEvents 是 Qoder CLI 契约事件目录中的 18 个事件，国际版与国内版共用。
var qoderEvents = []string{
	"SessionStart", "SessionEnd",
	"UserPromptSubmit",
	"PreToolUse", "PostToolUse", "PostToolUseFailure",
	"PermissionRequest", "PermissionDenied",
	"Stop", "StopFailure",
	"SubagentStart", "SubagentStop",
	"PreCompact", "PostCompact",
	"Notification", "ConfigChange",
	"Elicitation", "ElicitationResult",
}

// qoderSynchronousEvents 是 Qoder 上已验证可同步阻断的控制点。
var qoderSynchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

// workbuddyEvents 是首版注册的官方事件（契约 §2）。
var workbuddyEvents = []string{
	"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
	"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest",
	"Notification", "Stop", "PreCompact", "PostCompact",
}

// workbuddySynchronousEvents 只有官方文档与社区实测都确认可同步阻断的控制点。
var workbuddySynchronousEvents = []string{"PreToolUse", "UserPromptSubmit"}

// hermesEvents 是 Hermes shell hook 可见的 11 个事件。API/transform/stream/
// gateway/approval/kanban 事件不在 Hook 表面上暴露，不注册到事件目录。
var hermesEvents = []string{
	"pre_tool_call", "post_tool_call", "pre_llm_call", "post_llm_call",
	"on_session_start", "on_session_end", "on_session_finalize", "on_session_reset",
	"subagent_start", "subagent_stop", "pre_verify",
}

// hermesSynchronousEvents 是 Hermes 上已验证可同步阻断/改写的控制点。
var hermesSynchronousEvents = []string{"pre_tool_call"}

// clineEvents 是 Cline 文件式 hook 在 4.1.26 实际接线的 6 个事件，事件名保持
// 扩展契约的 PascalCase；契约见 docs/architecture/cline-adapter-hooks.md §3.1。
// TaskResume/Notification/PreCompact 只有类型/proto/模板，未接线，不注册。
var clineEvents = []string{"TaskStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "TaskComplete", "TaskCancel"}

// clineSynchronousEvents 是 Cline 上已验证可同步阻断的控制点。
// PostToolUse 只能事后终止整轮，TaskComplete/TaskCancel 输出被忽略。
var clineSynchronousEvents = []string{"PreToolUse", "UserPromptSubmit", "TaskStart"}

// deepseekHarnessEvents 是 DeepSeek Harness 0.2.2-alpha.2 源码核对基线的
// 事件目录：持久会话事件保留上游名称（turn/start、tool/call…），拦截点保留
// Cordis 事件名。契约见 docs/architecture/deepseek-harness-adapter-hooks.md §3。
var deepseekHarnessEvents = []string{
	"session/created", "session/disposed",
	"agent/created", "agent/disposed", "agent/status",
	"turn/start", "turn/end",
	"step/start", "step/end",
	"user/message", "assistant/message",
	"tool/call", "tool/result",
	"agent/pre-step",
	"tools/pre-execute",
	"AxivowToolOutcome",
	"AxivowControlResult",
}

// deepseekHarnessSynchronousEvents 是瀑布式拦截点：agent/pre-step 可在进入
// 下一步前拒绝；tools/pre-execute 由插件用单调 guard 执行最终拒绝。
var deepseekHarnessSynchronousEvents = []string{"agent/pre-step", "tools/pre-execute"}

func init() {
	RegisterProductEvents("claude-code", claudeCodeEvents, claudeCodeSynchronousEvents)
	RegisterProductEvents("codex", codexEvents, codexSynchronousEvents)
	RegisterProductEvents("cursor", cursorEvents, cursorSynchronousEvents)
	RegisterProductEvents("kilocode", kilocodeEvents, kilocodeSynchronousEvents)
	RegisterProductEvents("openclaw", openclawEvents, openclawSynchronousEvents)
	RegisterProductEvents("qoder", qoderEvents, qoderSynchronousEvents)
	RegisterProductEvents("qoder-cn", qoderEvents, qoderSynchronousEvents)
	RegisterProductEvents("workbuddy", workbuddyEvents, workbuddySynchronousEvents)
	RegisterProductEvents("hermes", hermesEvents, hermesSynchronousEvents)
	RegisterProductEvents("cline", clineEvents, clineSynchronousEvents)
	RegisterProductEvents("deepseek-harness", deepseekHarnessEvents, deepseekHarnessSynchronousEvents)
	RegisterProductRedactable("claude-code", "PreToolUse")
	RegisterProductRedactable("codex", "PreToolUse")
	RegisterProductRedactable("cursor", "preToolUse")
	RegisterProductRedactable("kilocode", "tool.execute.before", "tool.execute.after")
	RegisterProductRedactable("openclaw", "before_tool_call")
	RegisterProductRedactable("qoder", "PreToolUse")
	RegisterProductRedactable("qoder-cn", "PreToolUse")
	RegisterProductRedactable("workbuddy", "PreToolUse")
	RegisterProductRedactable("hermes", "pre_tool_call")
	// Cline 文件式 hook 不能改写入参（契约 §2、§5.3），不注册可改写事件。
	DeclareProductNoRedaction("cline")
	// DeepSeek Harness 的工具参数在策略前已解析、冻结并写入日志，
	// PreToolDecision 不提供改写通道（契约 §4.2），因此不注册可改写事件。
	DeclareProductNoRedaction("deepseek-harness")
}

// RegisterProductEvents registers or replaces a product's event catalog. Adding
// a product never enables another product's event or synchronous control point.
func RegisterProductEvents(product string, events, synchronous []string) {
	product = strings.TrimSpace(product)
	if product == "" {
		return
	}
	catalog := eventCatalog{events: make(map[string]bool, len(events)), synchronous: make(map[string]bool, len(synchronous))}
	for _, event := range events {
		if event = strings.TrimSpace(event); event != "" {
			catalog.events[event] = true
		}
	}
	for _, event := range synchronous {
		if _, ok := catalog.events[event]; ok {
			catalog.synchronous[event] = true
		}
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	catalogs[product] = catalog
}

// RegisteredEventsFor 返回某产品已注册事件名的排序副本。未注册的产品返回
// nil。调用方修改返回值不会影响事件目录；该函数只读，不改变注册状态。
func RegisteredEventsFor(product string) []string {
	product = strings.TrimSpace(product)
	if product == "" {
		return nil
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	catalog, ok := catalogs[product]
	if !ok {
		return nil
	}
	names := make([]string, 0, len(catalog.events))
	for name := range catalog.events {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// knownEventForAnyProduct 判断事件是否在任一已注册产品的事件目录中。
func knownEventForAnyProduct(name string) bool {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	for _, catalog := range catalogs {
		if catalog.events[name] {
			return true
		}
	}
	return false
}

// synchronousEventForProduct reports whether the event is a validated
// synchronous control point for that product. Unknown products and unverified
// events are never treated as blockable.
func synchronousEventForProduct(product, name string) bool {
	if product == "" || name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	catalog, ok := catalogs[product]
	return ok && catalog.synchronous[name]
}

// IsSynchronousEvent reports whether the event is a validated synchronous
// control point for the product. The hook entry point uses it to route an
// event to /v1/hook (decision required) or /v1/events (observation only).
// Unknown products and events are never synchronous.
func IsSynchronousEvent(product, name string) bool {
	return synchronousEventForProduct(product, name)
}

// AnySynchronousEvent reports whether at least one registered product treats
// the event as a validated synchronous control point. It is used for builtin
// rules that are not scoped to a single product: a block is publishable when
// some applicable product can actually enforce it, while products that cannot
// still report would_block at runtime.
func AnySynchronousEvent(name string) bool {
	if name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	for _, catalog := range catalogs {
		if catalog.synchronous[name] {
			return true
		}
	}
	return false
}

// RegisterProductRedactable registers or replaces the events whose payload
// Axivow can actually rewrite for a product. Registering an event for one
// product never enables it for another product.
//
// 调用方必须先通过 RegisterProductEvents 声明该事件；redactable 与
// catalog.events 的一致性由注册顺序保证，这里不做交叉校验，避免初始化期
// 产生隐式的注册顺序依赖。
func RegisterProductRedactable(product string, events ...string) {
	product = strings.TrimSpace(product)
	if product == "" {
		return
	}
	set := make(map[string]bool, len(events))
	for _, event := range events {
		if event = strings.TrimSpace(event); event != "" {
			set[event] = true
		}
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	redactable[product] = set
}

// redactableEventForProduct reports whether Axivow can actually rewrite the
// event payload for that product. Unregistered products and events are never
// reported as rewriteable.
func redactableEventForProduct(product, name string) bool {
	if product == "" || name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	return redactable[product][name]
}

// DeclareProductNoRedaction 声明该产品无法改写 payload。供策略校验使用：
// 未限定 scope.products 的 redact 规则会跳过这些产品，避免把“产品不支持改写”
// 误判成整条通用策略非法；运行时仍按 redactableEventForProduct 返回不可改写，
// 不会因此声称已脱敏。显式把产品写进 scope.products 的 redact 仍然会被拒绝。
func DeclareProductNoRedaction(product string) {
	product = strings.TrimSpace(product)
	if product == "" {
		return
	}
	catalogMu.Lock()
	defer catalogMu.Unlock()
	noRedactionProducts[product] = true
}

func synchronousEventForScope(event string, products []string) bool {
	if event == "" {
		return false
	}
	if len(products) == 0 {
		return synchronousEventForAllProducts(event)
	}
	for _, product := range products {
		if synchronousEventForProduct(product, event) {
			return true
		}
	}
	return false
}

// synchronousEventForAllProducts 判定未限定 scope.products 的策略能否使用该事件
// 作为同步控制点。规则：只看暴露了该事件的产品；这些产品必须全部把事件标记为
// 同步点（暴露但未验证为同步 → 拒绝），且至少有两个产品共同声明，否则该事件
// 实际只属于单一产品，必须显式写 scope.products。这样新增事件集合不相交的产品
// 不会破坏既有共享策略，也不会让产品专属控制点被无 scope 策略误用。
func synchronousEventForAllProducts(name string) bool {
	if name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	declaring := 0
	for _, catalog := range catalogs {
		if !catalog.events[name] {
			continue
		}
		declaring++
		if !catalog.synchronous[name] {
			return false
		}
	}
	return declaring >= 2
}

func redactableEventForScope(event string, products []string) bool {
	if event == "" {
		return false
	}
	if len(products) == 0 {
		return redactableEventForAllProducts(event)
	}
	for _, product := range products {
		if redactableEventForProduct(product, event) {
			return true
		}
	}
	return false
}

// redactableEventForAllProducts 与同步判定对称：只看暴露了该事件的产品；这些
// 产品必须全部可改写（暴露但未验证可改写 → 拒绝），且至少有两个产品共同声明，
// 否则该事件实际只属于单一产品，必须显式写 scope.products。契约上无法改写
// payload 的产品（noRedactionProducts，如 Cline 文件式 hook）不参与计数与判定：
// 它们暴露事件但永远不会执行改写，运行时仍返回不可改写。
func redactableEventForAllProducts(name string) bool {
	if name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	if len(redactable) == 0 {
		// 没有任何产品声明可改写事件时，未限定 products 的改写策略无法成立。
		return false
	}
	declaring := 0
	for product, catalog := range catalogs {
		if !catalog.events[name] {
			continue
		}
		if noRedactionProducts[product] {
			continue
		}
		declaring++
		if !redactable[product][name] {
			return false
		}
	}
	return declaring >= 2
}

// policyAppliesToProduct 执行 spec.scope.products：空表示适用于所有产品；
// 非空时只评估该产品的事件。
func policyAppliesToProduct(p Policy, product adapter.ProductID) bool {
	if len(p.Products) == 0 {
		return true
	}
	for _, scoped := range p.Products {
		if scoped == string(product) {
			return true
		}
	}
	return false
}

// normalizeProducts 去除空白、去重并排序，保证策略缓存与比较稳定。
func normalizeProducts(products []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(products))
	for _, product := range products {
		product = strings.TrimSpace(product)
		if product == "" || seen[product] {
			continue
		}
		seen[product] = true
		out = append(out, product)
	}
	sort.Strings(out)
	return out
}
