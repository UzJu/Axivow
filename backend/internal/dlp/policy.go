package dlp

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Policy 文档常量。
const (
	PolicyAPIVersion = "axivow/v1"
	PolicyKind       = "RuntimePolicy"

	ModeObserve = "observe"
	ModeBlock   = "block"
)

// 产品事件目录与 agent/internal/runtime/catalog.go 的 RegisterProductEvents 逐项
// 一致。两端都会校验：任一端的未知事件都会被拒绝，因此两侧清单必须同步维护。
// 不同产品的事件名不互译，例如 Cursor 只接受官方 camelCase 名称。
var (
	claudeCodeEvents = []string{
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
	// Claude Code 的同步事件集合以 M1 契约为准：PreToolUse 之外还可在
	// PermissionRequest、ConfigChange、PostToolBatch 上阻断。其余产品各自
	// 声明自己的同步点，不继承这里的清单。
	claudeCodeSynchronousEvents = []string{
		"UserPromptSubmit", "PreToolUse", "PermissionRequest",
		"ConfigChange", "PostToolBatch",
	}

	// codexEvents 与 Agent 的 Codex 目录一致；保持官方 PascalCase。
	codexEvents = []string{
		"SessionStart", "SessionEnd", "SubagentStart", "SubagentStop",
		"PreToolUse", "PostToolUse", "PermissionRequest",
		"PreCompact", "PostCompact", "UserPromptSubmit", "Stop", "Interrupt",
	}
	codexSynchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

	// cursorEvents 与 Agent 的 Cursor 目录一致；保持官方 camelCase。
	cursorEvents = []string{
		"sessionStart", "sessionEnd", "preToolUse", "postToolUse",
		"postToolUseFailure", "subagentStart", "subagentStop",
		"beforeShellExecution", "afterShellExecution",
		"beforeMCPExecution", "afterMCPExecution",
		"beforeReadFile", "afterFileEdit", "beforeSubmitPrompt",
		"preCompact", "stop", "afterAgentResponse", "afterAgentThought",
		"beforeTabFileRead", "afterTabFileEdit", "workspaceOpen",
	}
	cursorSynchronousEvents = []string{
		"preToolUse", "subagentStart", "beforeShellExecution",
		"beforeMCPExecution", "beforeReadFile", "beforeTabFileRead",
		"beforeSubmitPrompt",
	}

	// kilocodeEvents / openclawEvents / qoderEvents 与 Agent 目录逐项一致。
	kilocodeEvents = []string{
		"plugin.loaded", "chat.message", "tool.execute.before",
		"tool.execute.after", "command.execute.before",
		"experimental.session.compacting", "event.session.created",
		"event.session.status", "event.session.error", "event.session.compacted",
		"event.permission.asked", "event.permission.replied",
		"event.file.edited", "event.file.watcher.updated", "event.command.executed",
	}
	kilocodeSynchronousEvents = []string{"tool.execute.before"}
	openclawEvents            = []string{
		"session_start", "session_end", "before_agent_run", "llm_input",
		"llm_output", "before_tool_call", "after_tool_call", "agent_end",
		"message_received", "message_sent", "before_compaction",
		"after_compaction", "subagent_spawned", "subagent_ended",
	}
	openclawSynchronousEvents = []string{"before_agent_run", "before_tool_call"}
	qoderEvents               = []string{
		"SessionStart", "SessionEnd", "UserPromptSubmit",
		"PreToolUse", "PostToolUse", "PostToolUseFailure",
		"PermissionRequest", "PermissionDenied", "Stop", "StopFailure",
		"SubagentStart", "SubagentStop", "PreCompact", "PostCompact",
		"Notification", "ConfigChange", "Elicitation", "ElicitationResult",
	}
	qoderSynchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

	// deepseekHarnessEvents 与 Agent 的 DeepSeek Harness 目录逐项一致。
	deepseekHarnessEvents = []string{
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
	deepseekHarnessSynchronousEvents = []string{"agent/pre-step", "tools/pre-execute"}

	productEvents = map[string][]string{
		"claude-code":      claudeCodeEvents,
		"codex":            codexEvents,
		"cursor":           cursorEvents,
		"kilocode":         kilocodeEvents,
		"openclaw":         openclawEvents,
		"qoder":            qoderEvents,
		"qoder-cn":         qoderEvents,
		"deepseek-harness": deepseekHarnessEvents,
	}
	productSynchronousEvents = map[string][]string{
		"claude-code":      claudeCodeSynchronousEvents,
		"codex":            codexSynchronousEvents,
		"cursor":           cursorSynchronousEvents,
		"kilocode":         kilocodeSynchronousEvents,
		"openclaw":         openclawSynchronousEvents,
		"qoder":            qoderSynchronousEvents,
		"qoder-cn":         qoderSynchronousEvents,
		"deepseek-harness": deepseekHarnessSynchronousEvents,
	}
	// productRedactableEvents 记录 Axivow 在各产品上真正能改写 payload 的事件。
	// 未登记的产品和事件不会被当作可改写控制点。
	productRedactableEvents = map[string][]string{
		"claude-code": {"PreToolUse"},
		"codex":       {"PreToolUse"},
		"cursor":      {"preToolUse"},
		"kilocode":    {"tool.execute.before", "tool.execute.after"},
		"openclaw":    {"before_tool_call"},
		"qoder":       {"PreToolUse"},
		"qoder-cn":    {"PreToolUse"},
	}
)

// KnownEventsFor 返回指定产品的事件名副本。未知产品返回 nil，由校验入口
// 明确拒绝，而不是退回其他产品的目录。
func KnownEventsFor(product string) []string {
	return copyEvents(productEvents[strings.TrimSpace(product)])
}

// synchronousEvents 是已实机验证可同步阻断/改写的控制点，与 Agent 一致。
var synchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest", "ConfigChange", "PostToolBatch"}

// KnownEvents 返回已知 Claude Code 事件名副本（兼容既有调用）。
func KnownEvents() []string {
	return KnownEventsFor("claude-code")
}

// SynchronousEvents 返回 Claude Code 同步控制点副本（兼容既有调用）。
func SynchronousEvents() []string {
	return SynchronousEventsFor("claude-code")
}

func copyEvents(events []string) []string {
	if events == nil {
		return nil
	}
	out := make([]string, len(events))
	copy(out, events)
	return out
}

// SynchronousEventsFor 返回指定产品的同步控制点副本；未知产品返回 nil。
func SynchronousEventsFor(product string) []string {
	return copyEvents(productSynchronousEvents[strings.TrimSpace(product)])
}

// normalizeProducts 去空白、去重并保持声明顺序。
func normalizeProducts(products []string) []string {
	seen := make(map[string]bool, len(products))
	out := make([]string, 0, len(products))
	for _, product := range products {
		product = strings.TrimSpace(product)
		if product == "" || seen[product] {
			continue
		}
		seen[product] = true
		out = append(out, product)
	}
	return out
}

// unknownProduct 返回首个未注册的产品名。
func unknownProduct(products []string) (string, bool) {
	for _, product := range products {
		if _, ok := productEvents[product]; !ok {
			return product, true
		}
	}
	return "", false
}

func knownEventForAnyProduct(name string) bool {
	if name == "" {
		return false
	}
	for _, events := range productEvents {
		for _, event := range events {
			if event == name {
				return true
			}
		}
	}
	return false
}

func eventIn(events []string, name string) bool {
	for _, event := range events {
		if event == name {
			return true
		}
	}
	return false
}

func synchronousEventForScope(event string, products []string) bool {
	if event == "" {
		return false
	}
	if len(products) == 0 {
		return synchronousEventForAllProducts(event)
	}
	for _, product := range products {
		if eventIn(productSynchronousEvents[product], event) {
			return true
		}
	}
	return false
}

// synchronousEventForAllProducts requires the event to be a validated
// synchronous control point for every registered product that declares it, and
// at least two products must declare it. A policy without scope.products
// applies to all products, so a product-private control point (for example
// Cursor's camelCase events) must name its products explicitly.
func synchronousEventForAllProducts(event string) bool {
	declared := 0
	for product, events := range productEvents {
		if !eventIn(events, event) {
			continue
		}
		declared++
		if !eventIn(productSynchronousEvents[product], event) {
			return false
		}
	}
	return declared > 1
}

func redactableEventForScope(event string, products []string) bool {
	if event == "" {
		return false
	}
	if len(products) == 0 {
		return redactableEventForAllProducts(event)
	}
	for _, product := range products {
		if eventIn(productRedactableEvents[product], event) {
			return true
		}
	}
	return false
}

// redactableEventForAllProducts 与同步判定对称：未限定 products 时，事件必须
// 在至少两个声明它的产品上都可改写，避免产品专有控制点被全局策略误用。
func redactableEventForAllProducts(event string) bool {
	declared := 0
	for product, events := range productEvents {
		if !eventIn(events, event) {
			continue
		}
		declared++
		if !eventIn(productRedactableEvents[product], event) {
			return false
		}
	}
	return declared > 1
}

// validRuleMode 报告规则级 mode 是否合法；空值表示继承策略模式。
func validRuleMode(mode string) bool {
	return mode == "" || mode == ModeObserve || mode == ModeBlock
}

// effectiveMode 返回规则的有效执行模式：规则显式 mode 优先，否则继承策略。
func (r Rule) effectiveMode(policyMode string) string {
	if r.Mode != "" {
		return r.Mode
	}
	return policyMode
}

// ValidateRuleEvents 校验规则事件名、动作、规则级模式与产品作用域下的同步控制点。
// products 为空表示策略适用于所有产品；未知产品被明确拒绝。
// 控制点校验按每条规则的有效模式判断：有效 block 的 deny/redact 必须落在
// 已验证的控制点；有效 observe 只记录 would_block/would_redact，可用于任意
// 已注册事件。
func ValidateRuleEvents(mode string, products []string, rules []Rule) error {
	if mode != ModeObserve && mode != ModeBlock {
		return errors.New("mode 必须是 observe 或 block")
	}
	products = normalizeProducts(products)
	if product, bad := unknownProduct(products); bad {
		return fmt.Errorf("未知产品: %s", product)
	}
	for _, r := range rules {
		if !validRuleMode(r.Mode) {
			return fmt.Errorf("规则 %s 的 mode %q 无效（只允许 observe、block 或留空继承全局）", r.ID, r.Mode)
		}
		if !knownEventForAnyProduct(r.Event) {
			return fmt.Errorf("规则 %s 引用了未知事件 %s", r.ID, r.Event)
		}
		switch r.Action {
		case ActionDeny, ActionRedact:
		default:
			return fmt.Errorf("规则 %s 的 action %q 无效", r.ID, r.Action)
		}
		if r.Priority < 0 {
			return fmt.Errorf("规则 %s 的 priority 不能为负数", r.ID)
		}
		// observe 只记录 would_*，不执行动作，因此不要求控制点；只有有效
		// 模式为 block 的规则才必须落在已验证的同步/可改写控制点。
		if r.effectiveMode(mode) != ModeBlock {
			continue
		}
		if r.Action == ActionDeny {
			if !synchronousEventForScope(r.Event, products) {
				return fmt.Errorf("规则 %s 的 deny 只能用于已验证的同步控制点；产品专有事件必须在 spec.scope.products 中显式声明", r.ID)
			}
			continue
		}
		if !redactableEventForScope(r.Event, products) {
			return fmt.Errorf("规则 %s 的改写只支持已验证的可改写控制点；产品专有事件必须在 spec.scope.products 中显式声明", r.ID)
		}
		if r.Field != "" && !strings.HasPrefix(r.Field, "tool_input") {
			return fmt.Errorf("规则 %s 的改写字段 %s 必须以 tool_input 开头", r.ID, r.Field)
		}
	}
	return nil
}

// ValidateConfig 校验敏感数据防护策略的模式、检测器引用与规则事件。
// products 对应 spec.scope.products；为空时沿用适用于所有产品的判定。
func ValidateConfig(mode string, products []string, detectors []Detector, rules []Rule) error {
	if mode != ModeObserve && mode != ModeBlock {
		return errors.New("mode 必须是 observe 或 block")
	}
	enabled := make(map[string]bool, len(detectors))
	for _, d := range detectors {
		enabled[d.Category] = d.Enabled
	}
	seenIDs := make(map[string]bool, len(rules))
	for _, r := range rules {
		if r.ID == "" {
			return errors.New("规则 id 不能为空")
		}
		if seenIDs[r.ID] {
			return fmt.Errorf("规则 id 重复: %s", r.ID)
		}
		seenIDs[r.ID] = true
		on, ok := enabled[r.Detector]
		if !ok {
			return fmt.Errorf("规则 %s 引用了不存在的检测分类 %s", r.ID, r.Detector)
		}
		if !on {
			return fmt.Errorf("规则 %s 引用的检测分类 %s 未启用", r.ID, r.Detector)
		}
	}
	return ValidateRuleEvents(mode, products, rules)
}

type renderedRule struct {
	ID       string `yaml:"id"`
	Priority int    `yaml:"priority"`
	When     struct {
		Event    string `yaml:"event"`
		Field    string `yaml:"field"`
		Detector string `yaml:"detector"`
	} `yaml:"when"`
	Then struct {
		Action      string `yaml:"action"`
		Mode        string `yaml:"mode,omitempty"`
		Replacement string `yaml:"replacement,omitempty"`
	} `yaml:"then"`
}

type renderedScope struct {
	Products []string `yaml:"products"`
}

type renderedBuiltinRule struct {
	ID      string         `yaml:"id"`
	Enabled *bool          `yaml:"enabled,omitempty"`
	Mode    string         `yaml:"mode,omitempty"`
	Params  map[string]any `yaml:"params,omitempty"`
}

type renderedPolicy struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Mode            string                `yaml:"mode"`
		Scope           *renderedScope        `yaml:"scope,omitempty"`
		FailureMode     string                `yaml:"failureMode"`
		CaptureOriginal bool                  `yaml:"captureOriginal,omitempty"`
		Detectors       []Detector            `yaml:"detectors"`
		Rules           []renderedRule        `yaml:"rules"`
		BuiltinRules    []renderedBuiltinRule `yaml:"builtinRules,omitempty"`
	} `yaml:"spec"`
}

// RenderPolicyYAML 生成规范化策略 YAML：2 空格缩进、检测器按分类排序、规则保持顺序。
// products 对应 spec.scope.products；为空时不渲染 scope（适用于所有产品）。
func RenderPolicyYAML(name, mode string, products []string, detectors []Detector, rules []Rule) (string, error) {
	return RenderPolicyYAMLWithCapture(name, mode, products, detectors, rules, false)
}

// RenderPolicyYAMLWithCapture 与 RenderPolicyYAML 相同，并声明是否让 Agent
// 保存并上报命中原文样本。不写入内置规则覆盖（沿用默认值）。
func RenderPolicyYAMLWithCapture(name, mode string, products []string, detectors []Detector, rules []Rule, captureOriginal bool) (string, error) {
	return RenderPolicyYAMLWithBuiltins(name, mode, products, detectors, rules, nil, captureOriginal)
}

// RenderPolicyYAMLWithBuiltins 生成规范化策略 YAML，并写入内置规则覆盖。
// 与默认值等价的覆盖会被规范化丢弃；未知 ID、非法 mode、未实现规则的启用
// 或 block 会直接返回错误。
func RenderPolicyYAMLWithBuiltins(name, mode string, products []string, detectors []Detector, rules []Rule, builtinRules []BuiltinRuleOverride, captureOriginal bool) (string, error) {
	if mode != ModeObserve && mode != ModeBlock {
		return "", errors.New("mode 必须是 observe 或 block")
	}
	if err := ValidateDetectors(detectors); err != nil {
		return "", err
	}
	products = normalizeProducts(products)
	if err := ValidateConfig(mode, products, detectors, rules); err != nil {
		return "", err
	}
	normalizedBuiltinRules, err := NormalizeBuiltinRuleOverrides(builtinRules)
	if err != nil {
		return "", err
	}

	sorted := make([]Detector, len(detectors))
	copy(sorted, detectors)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Category < sorted[j].Category })

	var doc renderedPolicy
	doc.APIVersion = PolicyAPIVersion
	doc.Kind = PolicyKind
	doc.Metadata.Name = name
	doc.Spec.Mode = mode
	if len(products) > 0 {
		doc.Spec.Scope = &renderedScope{Products: products}
	}
	doc.Spec.FailureMode = "open"
	doc.Spec.CaptureOriginal = captureOriginal
	doc.Spec.Detectors = sorted
	doc.Spec.Rules = make([]renderedRule, 0, len(rules))
	for _, r := range rules {
		var rr renderedRule
		rr.ID = r.ID
		rr.Priority = r.Priority
		rr.When.Event = r.Event
		rr.When.Field = r.Field
		rr.When.Detector = r.Detector
		rr.Then.Action = r.Action
		rr.Then.Mode = r.Mode
		rr.Then.Replacement = r.Replacement
		doc.Spec.Rules = append(doc.Spec.Rules, rr)
	}
	if len(normalizedBuiltinRules) > 0 {
		doc.Spec.BuiltinRules = make([]renderedBuiltinRule, 0, len(normalizedBuiltinRules))
		for _, override := range normalizedBuiltinRules {
			doc.Spec.BuiltinRules = append(doc.Spec.BuiltinRules, renderedBuiltinRule{
				ID:      override.ID,
				Enabled: override.Enabled,
				Mode:    override.Mode,
				Params:  override.Params,
			})
		}
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("编码策略 YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("编码策略 YAML: %w", err)
	}
	return buf.String(), nil
}

type parsedPolicy struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Spec       struct {
		Mode  string `yaml:"mode"`
		Scope struct {
			Products []string `yaml:"products"`
		} `yaml:"scope"`
		Detectors []Detector `yaml:"detectors"`
		Rules     []struct {
			ID       string `yaml:"id"`
			Priority int    `yaml:"priority"`
			When     struct {
				Event    string `yaml:"event"`
				Field    string `yaml:"field"`
				Detector string `yaml:"detector"`
			} `yaml:"when"`
			Then struct {
				Action      string `yaml:"action"`
				Mode        string `yaml:"mode"`
				Replacement string `yaml:"replacement"`
			} `yaml:"then"`
		} `yaml:"rules"`
		BuiltinRules []struct {
			ID      string         `yaml:"id"`
			Enabled *bool          `yaml:"enabled"`
			Mode    string         `yaml:"mode"`
			Params  map[string]any `yaml:"params"`
		} `yaml:"builtinRules"`
	} `yaml:"spec"`
}

// ParsePolicyConfig 还原已存储的敏感数据防护策略，供 GET 与回滚校验使用。
// 内置规则覆盖会被完整校验，但不返回；需要读取覆盖时使用
// ParsePolicyConfigWithBuiltins。旧策略没有 builtinRules 时返回空覆盖。
func ParsePolicyConfig(yamlText string) (mode string, products []string, detectors []Detector, rules []Rule, err error) {
	mode, products, detectors, rules, _, err = ParsePolicyConfigWithBuiltins(yamlText)
	return mode, products, detectors, rules, err
}

// ParsePolicyConfigWithBuiltins 与 ParsePolicyConfig 相同，并返回
// spec.builtinRules 覆盖。未知规则 ID、重复覆盖、非法 mode、未实现规则的
// 启用或 block 都会使解析失败。
func ParsePolicyConfigWithBuiltins(yamlText string) (mode string, products []string, detectors []Detector, rules []Rule, builtinRules []BuiltinRuleOverride, err error) {
	var doc parsedPolicy
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return "", nil, nil, nil, nil, fmt.Errorf("解析策略 YAML: %w", err)
	}
	if doc.APIVersion != PolicyAPIVersion {
		return "", nil, nil, nil, nil, fmt.Errorf("apiVersion 必须是 %s", PolicyAPIVersion)
	}
	if doc.Kind != PolicyKind {
		return "", nil, nil, nil, nil, fmt.Errorf("kind 必须是 %s", PolicyKind)
	}
	rules = make([]Rule, 0, len(doc.Spec.Rules))
	for _, r := range doc.Spec.Rules {
		// 旧策略没有规则级 mode，解析为空表示继承 spec.mode。
		if !validRuleMode(r.Then.Mode) {
			return "", nil, nil, nil, nil, fmt.Errorf("规则 %s 的 mode %q 无效（只允许 observe、block 或留空继承全局）", r.ID, r.Then.Mode)
		}
		rules = append(rules, Rule{
			ID:          r.ID,
			Priority:    r.Priority,
			Event:       r.When.Event,
			Field:       r.When.Field,
			Detector:    r.When.Detector,
			Action:      r.Then.Action,
			Mode:        r.Then.Mode,
			Replacement: r.Then.Replacement,
		})
	}
	builtinRules = make([]BuiltinRuleOverride, 0, len(doc.Spec.BuiltinRules))
	for _, override := range doc.Spec.BuiltinRules {
		builtinRules = append(builtinRules, BuiltinRuleOverride{
			ID:      override.ID,
			Enabled: override.Enabled,
			Mode:    override.Mode,
			Params:  override.Params,
		})
	}
	// 校验并按规则 schema 规范化 params（未知键、类型、范围与 block 前置
	// 条件都会在这里拒绝）。规范化后的 params 与渲染器输出一致。
	builtinRules, err = canonicalizeBuiltinRuleOverrides(builtinRules)
	if err != nil {
		return "", nil, nil, nil, nil, err
	}
	if len(builtinRules) == 0 {
		builtinRules = nil
	}
	if doc.Spec.Detectors == nil {
		detectors = []Detector{}
	} else {
		detectors = doc.Spec.Detectors
	}
	return doc.Spec.Mode, doc.Spec.Scope.Products, detectors, rules, builtinRules, nil
}
