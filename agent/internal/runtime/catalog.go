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
var claudeCodeSynchronousEvents = []string{"UserPromptSubmit", "PreToolUse"}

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
	RegisterProductRedactable("claude-code", "PreToolUse")
	RegisterProductRedactable("codex", "PreToolUse")
	RegisterProductRedactable("cursor", "preToolUse")
	RegisterProductRedactable("kilocode", "tool.execute.before", "tool.execute.after")
	RegisterProductRedactable("openclaw", "before_tool_call")
	RegisterProductRedactable("qoder", "PreToolUse")
	RegisterProductRedactable("qoder-cn", "PreToolUse")
	RegisterProductRedactable("workbuddy", "PreToolUse")
	RegisterProductRedactable("hermes", "pre_tool_call")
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

// synchronousEventForAllProducts requires the event to be a validated
// synchronous control point for every registered product that exposes it.
// A policy without scope.products applies to all products, so a
// product-specific control point must name its products explicitly instead of
// relying on this fallback. Products whose catalog does not contain the event
// can never emit it and therefore cannot weaken the deny safety check; a
// product that does expose the event but did not verify it as synchronous
// still rejects the policy. 返回 false 表示没有任何产品暴露该事件。
//
// R11：只按“暴露该事件的已注册产品”判定，新增产品使用不重叠的事件名时
// 不会让既有产品间的未限定策略失效。
func synchronousEventForAllProducts(name string) bool {
	if name == "" {
		return false
	}
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	exposed := false
	for _, catalog := range catalogs {
		if !catalog.events[name] {
			continue
		}
		exposed = true
		if !catalog.synchronous[name] {
			return false
		}
	}
	return exposed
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

// redactableEventForAllProducts requires the event to be rewriteable for every
// registered product that exposes it。与同步判定对称：未限定 products 的策略
// 适用于所有产品，产品专属的可改写控制点必须显式写 products；不暴露该事件的
// 产品不会收到它，不参与判定。返回 false 表示没有任何产品暴露该事件。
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
	exposed := false
	for product, catalog := range catalogs {
		if !catalog.events[name] {
			continue
		}
		exposed = true
		if !redactable[product][name] {
			return false
		}
	}
	return exposed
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
