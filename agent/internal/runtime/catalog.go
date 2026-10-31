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

// codexEvents 是已知的 Codex hook 事件名。Codex 的 hooks 运行时在首期未接入，
// 因此这里只让策略解析不误拒绝 Codex 事件；不声明任何同步阻断点。
var codexEvents = []string{
	"SessionStart", "SessionEnd", "UserPromptSubmit", "PreToolUse",
	"PostToolUse", "PostToolUseFailure", "PermissionRequest",
	"Notification", "Stop", "SubagentStart", "SubagentStop",
	"PreCompact", "PostCompact", "ConfigChange", "FileChanged",
	"TurnStart", "TurnEnd", "ToolCall", "ToolResult",
}

func init() {
	RegisterProductEvents("claude-code", claudeCodeEvents, claudeCodeSynchronousEvents)
	RegisterProductEvents("codex", codexEvents, nil)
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

// redactableEventForProduct reports whether Axivow can actually rewrite the
// event payload. Only Claude Code PreToolUse (updatedInput) is validated.
func redactableEventForProduct(product, name string) bool {
	return product == "claude-code" && name == "PreToolUse"
}

func synchronousEventForScope(event string, products []string) bool {
	if event == "" {
		return false
	}
	if len(products) == 0 {
		return synchronousEventForAnyProduct(event)
	}
	for _, product := range products {
		if synchronousEventForProduct(product, event) {
			return true
		}
	}
	return false
}

func synchronousEventForAnyProduct(name string) bool {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	for _, catalog := range catalogs {
		if catalog.synchronous[name] {
			return true
		}
	}
	return false
}

func redactableEventForScope(event string, products []string) bool {
	if len(products) == 0 {
		return redactableEventForProduct("claude-code", event)
	}
	for _, product := range products {
		if redactableEventForProduct(product, event) {
			return true
		}
	}
	return false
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
