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
	RegisterProductEvents("hermes", hermesEvents, hermesSynchronousEvents)
	RegisterProductRedactable("claude-code", "PreToolUse")
	RegisterProductRedactable("codex", "PreToolUse")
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
