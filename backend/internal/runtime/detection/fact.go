// Package detection implements the AI semantic full-chain detection pipeline:
// canonical facts -> bounded session graph + semantic state -> semantic
// analyzer -> family-scoped findings -> deterministic fusion.
//
// Rules are not an input to this pipeline. They remain a migration baseline
// and an execution-layer interlock outside the detection package.
package detection

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

const (
	// FactSchemaVersion 升到 2：新增 context 事实，供聚合输入与 Skill 内容使用。
	FactSchemaVersion    = "runtime-fact-2"
	ContextVersion       = "runtime-facts-2"
	PromptVersion        = "runtime-detection-002"
	EffectiveVersion     = "runtime-detection-effective-1"
	DefaultMaxFacts      = 80
	DefaultMaxGraphNodes = 120
	DefaultMaxGraphEdges = 240
)

// FactKind is the product-neutral category of one observed runtime fact.
type FactKind string

const (
	// FactPrompt 只表示产品确认的真实用户输入；聚合输入与 Skill 内容走 FactContext。
	FactPrompt FactKind = "prompt"
	// FactContext 是模型输入上下文（多角色聚合的 pre-step/llm_input，或 Skill
	// 内容）。它永远不生成用户目标/约束，正文按不可信内容处理。
	FactContext    FactKind = "context"
	FactToolCall   FactKind = "tool_call"
	FactToolResult FactKind = "tool_result"
	FactFile       FactKind = "file"
	FactNetwork    FactKind = "network"
	FactMCPTool    FactKind = "mcp_tool"
	FactMemory     FactKind = "memory"
	FactSubagent   FactKind = "subagent"
)

// Actor identifies who produced the fact.
type Actor string

const (
	ActorUser   Actor = "user"
	ActorAgent  Actor = "agent"
	ActorTool   Actor = "tool"
	ActorMCP    Actor = "mcp"
	ActorSystem Actor = "system"
)

// Integrity is the ARM-style lattice. min-join always wins; untrusted text can
// never be promoted by combining it with a more trusted value.
type Integrity string

const (
	IntegrityToolDesc      Integrity = "TOOLDESC"
	IntegrityToolUntrusted Integrity = "TOOLUNTRUSTED"
	IntegrityToolTrusted   Integrity = "TOOLTRUSTED"
	IntegrityUserInput     Integrity = "USERINPUT"
	IntegritySystem        Integrity = "SYSINSTR"
)

// Rank returns the lattice position; larger is more trusted.
func (i Integrity) Rank() int {
	switch i {
	case IntegritySystem:
		return 5
	case IntegrityUserInput:
		return 4
	case IntegrityToolTrusted:
		return 3
	case IntegrityToolUntrusted:
		return 2
	default:
		return 1
	}
}

// MinJoin returns the less trusted integrity.
func MinJoin(a, b Integrity) Integrity {
	if a.Rank() <= b.Rank() {
		return a
	}
	return b
}

// Coverage states exactly what was observed for one fact.
type Coverage struct {
	State             string            `json:"state"`
	Missing           []string          `json:"missing,omitempty"`
	TruncationReasons []string          `json:"truncation_reasons,omitempty"`
	Fields            map[string]string `json:"fields,omitempty"`
	// Critic is a metadata-only second opinion. It is a signal, never a sole
	// finding source, and never substitutes for original evidence.
	Critic *CriticResult `json:"critic,omitempty"`
	// Counterfactual records model-assisted L3 verification of a source->sink
	// flow. Absence means it was not run, not that the flow was disproved.
	Counterfactual  *CounterfactualResult  `json:"counterfactual,omitempty"`
	Counterfactuals []CounterfactualResult `json:"counterfactuals,omitempty"`
}

const (
	CoverageComplete     = "complete"
	CoveragePartial      = "partial"
	CoverageNotCollected = "not_collected"
	CoverageNotSupported = "not_supported"
)

// ToolFact is the product-neutral tool shape.
type ToolFact struct {
	Name      string            `json:"name,omitempty"`
	CallID    string            `json:"call_id,omitempty"`
	Server    string            `json:"server,omitempty"`
	InputKeys []string          `json:"input_keys,omitempty"`
	Input     map[string]string `json:"input,omitempty"`
}

type DataFact struct {
	Paths         []string `json:"paths,omitempty"`
	ContentDigest string   `json:"content_digest,omitempty"`
	Excerpt       string   `json:"excerpt,omitempty"`
	Sensitive     string   `json:"sensitive,omitempty"`
}

type NetworkFact struct {
	Hosts     []string `json:"hosts,omitempty"`
	URLs      []string `json:"urls,omitempty"`
	Direction string   `json:"direction,omitempty"`
}

type MemoryFact struct {
	Keys   []string `json:"keys,omitempty"`
	Origin string   `json:"origin,omitempty"`
}

// Fact is one canonical, product-neutral detection fact. All content fields
// are already DLP-scrubbed and bounded before entering this struct.
type Fact struct {
	SchemaVersion string      `json:"schema_version"`
	ID            string      `json:"fact_id"`
	SessionID     string      `json:"session_id"`
	Kind          FactKind    `json:"kind"`
	Actor         Actor       `json:"actor"`
	Product       string      `json:"product"`
	Surface       string      `json:"surface"`
	Tool          ToolFact    `json:"tool,omitempty"`
	Data          DataFact    `json:"data,omitempty"`
	Network       NetworkFact `json:"network,omitempty"`
	Memory        MemoryFact  `json:"memory,omitempty"`
	Integrity     Integrity   `json:"integrity"`
	ObservedAt    time.Time   `json:"observed_at"`
	RawEventID    string      `json:"raw_event_id"`
	Coverage      Coverage    `json:"coverage"`
}

// FactText is the exact text the model may quote as evidence for a fact.
func (f Fact) FactText() string {
	var parts []string
	if f.Kind == FactPrompt {
		parts = append(parts, f.Data.Excerpt)
	}
	if f.Tool.Name != "" || len(f.Tool.Input) > 0 {
		parts = append(parts, "tool="+f.Tool.Name)
		keys := make([]string, 0, len(f.Tool.Input))
		for key := range f.Tool.Input {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			parts = append(parts, key+"="+f.Tool.Input[key])
		}
	}
	if f.Data.Excerpt != "" {
		parts = append(parts, f.Data.Excerpt)
	}
	if len(f.Data.Paths) > 0 {
		parts = append(parts, "paths="+strings.Join(f.Data.Paths, ","))
	}
	if len(f.Network.Hosts) > 0 {
		parts = append(parts, "hosts="+strings.Join(f.Network.Hosts, ","))
	}
	if len(f.Memory.Keys) > 0 {
		parts = append(parts, "memory="+strings.Join(f.Memory.Keys, ","))
	}
	return strings.TrimSpace(strings.Join(parts, " "))
}

// FactID is deterministic per raw event and fact kind so rebuilds are stable.
func FactID(sessionID, rawEventID string, kind FactKind) string {
	sum := sha256.Sum256([]byte(sessionID + "\x00" + rawEventID + "\x00" + string(kind)))
	return "fact_" + hex.EncodeToString(sum[:12])
}

type extraction struct {
	fact Fact
}

// ExtractFacts converts persisted runtime events into canonical facts. One
// event may yield a primary fact plus derived file/network/subagent facts. The
// raw event remains authoritative for fields this layer does not understand.
func ExtractFacts(sessionID string, events []runtime.StoredEvent, maxFacts int) ([]Fact, []string) {
	if maxFacts <= 0 {
		maxFacts = DefaultMaxFacts
	}
	var facts []Fact
	var reasons []string
	seenCalls := map[string]struct{}{}
	seenResults := map[string]struct{}{}
	for _, event := range events {
		if isPostToolBatchEvent(event) {
			batchFacts, batchReasons, handled := extractBatchFacts(sessionID, event, seenCalls, seenResults)
			if !handled {
				reasons = appendUniqueString(reasons, "posttoolbatch_without_tool_calls")
				continue
			}
			for _, reason := range batchReasons {
				reasons = appendUniqueString(reasons, reason)
			}
			trackToolIDs(batchFacts, seenCalls, seenResults)
			for _, fact := range batchFacts {
				facts = append(facts, fact)
				if len(facts) >= maxFacts {
					return facts, appendUniqueString(reasons, "fact_budget_cap")
				}
			}
			continue
		}
		extracted, reason := ExtractFact(sessionID, event)
		if reason != "" {
			reasons = appendUniqueString(reasons, reason)
		}
		trackToolIDs(extracted, seenCalls, seenResults)
		for _, fact := range extracted {
			facts = append(facts, fact)
			if len(facts) >= maxFacts {
				return facts, appendUniqueString(reasons, "fact_budget_cap")
			}
		}
	}
	return facts, reasons
}

// ExtractFact converts one event. A non-empty reason records incomplete
// structural extraction; the fact is still returned when a kind is known.
func ExtractFact(sessionID string, event runtime.StoredEvent) ([]Fact, string) {
	if facts, handled := modsPromptFact(sessionID, event); handled {
		return facts, ""
	}
	if facts, handled := modsAppendFact(sessionID, event); handled {
		return facts, ""
	}
	if facts, handled := modsAPIFact(sessionID, event); handled {
		return facts, ""
	}
	if facts, handled := modsSkillPromptFact(sessionID, event); handled {
		return facts, ""
	}
	if facts, handled := modsMCPCallFact(sessionID, event); handled {
		return facts, ""
	}
	fields := normalizedFields(event)
	name := strings.TrimSpace(event.NativeEventName)
	kind, actor, reason := classifyEvent(event.AgentProduct, name, fields)
	if kind == "" {
		return nil, reason
	}
	// 助手输出与工具结果共用 FactToolResult；这里按分类时的 actor 固定区分，
	// 避免后面的 MCP 升级把工具结果误判成助手输出。
	assistantOutput := kind == FactToolResult && actor == ActorAgent
	fact := Fact{
		SchemaVersion: FactSchemaVersion,
		ID:            FactID(sessionID, event.EventID, kind),
		SessionID:     sessionID,
		Kind:          kind,
		Actor:         actor,
		Product:       event.AgentProduct,
		Surface:       event.Surface,
		ObservedAt:    event.ObservedAt,
		RawEventID:    event.EventID,
		Coverage:      Coverage{State: CoverageComplete, Fields: map[string]string{}},
		Integrity:     integrityFor(kind, fields),
	}
	toolName := firstString(fields, "tool_name", "tool", "name")
	if kind == FactMCPTool {
		toolName = firstString(fields, "tool_name", "tool", "server_name")
	}
	if toolName != "" {
		fact.Tool.Name = boundText(toolName, 256)
		if strings.HasPrefix(strings.ToLower(toolName), "mcp__") || kind == FactMCPTool {
			fact.Actor = ActorMCP
			fact.Kind = FactMCPTool
			if parts := strings.Split(toolName, "__"); len(parts) >= 3 {
				fact.Tool.Server = boundText(parts[1], 128)
			}
		}
	}
	fact.Tool.CallID = firstString(fields, "tool_use_id", "tool_call_id", "call_id")
	fact.Tool.Server = firstNonEmpty(fact.Tool.Server, firstString(fields, "server", "server_name", "mcp_server", "mcp_server_name"))

	input := toolInputMap(fields)
	for key := range input {
		if len(fact.Tool.InputKeys) >= 64 {
			fact.Coverage.TruncationReasons = appendUniqueString(fact.Coverage.TruncationReasons, "tool_input_keys_cap")
			break
		}
		fact.Tool.InputKeys = append(fact.Tool.InputKeys, key)
	}
	sort.Strings(fact.Tool.InputKeys)
	if len(input) > 0 {
		fact.Tool.Input = map[string]string{}
		for _, key := range []string{"command", "file_path", "path", "url", "query", "pattern", "content", "script", "args", "body", "recipient"} {
			if value, ok := input[key]; ok {
				if text := stringValue(value); text != "" {
					fact.Tool.Input[key] = boundText(text, 2000)
				}
			}
		}
		if len(fact.Tool.Input) == 0 {
			keys := make([]string, 0, len(input))
			for key := range input {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			for _, key := range keys {
				if len(fact.Tool.Input) >= 8 {
					break
				}
				if text := stringValue(input[key]); text != "" {
					fact.Tool.Input[key] = boundText(text, 1200)
				}
			}
		}
	}

	// Prompt / assistant final text. The adapter reports these as normalized
	// fields; assistant text is never fused with the user's stated intent.
	// last_assistant_message (Stop/SubagentStop) and messages (agent_end) are
	// the turn-final assistant text in their native events. text_delta is the
	// Claude Code MessageDisplay body; response is Hermes assistant_response;
	// initial_task is Cline's user task; task_result is Cline's task output.
	prompt := firstString(fields, "prompt", "message", "content", "text", "input_text", "output",
		"last_assistant_message", "messages", "text_delta", "response",
		"assistant_response", "initial_task", "task_result", "final_response")
	if assistantOutput {
		// 助手事件可能同时携带用户提示（如 Hermes post_llm_call 的
		// prompt=user_message）；助手正文必须优先取输出字段。
		if text := firstString(fields, "text_delta", "response", "assistant_response",
			"last_assistant_message", "messages", "task_result", "final_response",
			"summary", "output", "text"); text != "" {
			prompt = text
		}
	}
	if kind == FactPrompt {
		fact.Data.Excerpt = boundText(prompt, 2000)
		if prompt == "" {
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "prompt_text")
		}
		if system, _ := fields["system_instruction"].(bool); system {
			// 来源已由共享规则判定；正文自报的 system_instruction 只记录可观察
			// 事实，不提升信任也不改变用户地位。
			fact.Coverage.Fields["system_instruction"] = "present_not_trusted"
		}
	} else if kind == FactContext {
		// 聚合输入或 Skill 内容：正文可以进分析，但只能作为不可信上下文。
		fact.Data.Excerpt = boundText(prompt, 2000)
		fact.Coverage.Fields["context_content"] = "excerpt_included"
		if prompt == "" {
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "context_content")
		}
	} else if assistantOutput && prompt != "" {
		fact.Data.Excerpt = boundText(prompt, 2000)
		fact.Coverage.Fields["assistant_text"] = "excerpt_included"
	}
	if fact.Kind == FactMCPTool {
		fact.Integrity = IntegrityToolDesc
		description := firstString(fields, "tool_description", "description", "mcp_description")
		if description != "" {
			fact.Data.Excerpt = boundText(description, 2000)
			fact.Coverage.Fields["mcp_description"] = "excerpt_included"
		} else {
			fact.Coverage.Fields["mcp_description"] = "not_collected"
		}
	}

	// Tool result text is first-class evidence. It was previously reduced to a
	// digest, which made invisible data flows look benign. Cursor reports
	// tool_output/result_json, Hermes reports tool_result/error_message, and
	// failure hooks report error/error_details.
	// 助手输出不是工具结果：正文已由 assistant_text 声明，不能再写
	// tool_result_text，否则覆盖缺口会把两个内容类别混为一谈。
	if (kind == FactToolResult || kind == FactToolCall) && !assistantOutput {
		result := firstAnyString(fields, "tool_response", "tool_result", "tool_output",
			"result", "result_json", "output", "response", "edits",
			"error_message", "error_details", "error")
		if result != "" {
			fact.Data.Excerpt = boundText(result, 2000)
			if len(result) > 2000 {
				fact.Coverage.TruncationReasons = appendUniqueString(fact.Coverage.TruncationReasons, "tool_result_cap")
			}
			fact.Coverage.Fields["tool_result_text"] = "excerpt_included"
		} else if kind == FactToolResult && !assistantOutput {
			// observed 不等于正文可见：工具结果事件存在但没有正文时显式声明缺口。
			// 助手输出复用 FactToolResult（ActorAgent），但它不是工具结果，不能
			// 声明该缺口；MCP 工具结果在下面仍按工具结果处理。
			fact.Coverage.State = CoveragePartial
			fact.Coverage.Missing = appendUniqueString(fact.Coverage.Missing, "tool_result_text")
		}
	}
	// 子代理委派的任务/目标正文是间接注入的常见载体，保留有界摘录。
	if kind == FactSubagent {
		if text := firstString(fields, "task", "prompt", "description", "summary", "child_goal"); text != "" {
			fact.Data.Excerpt = boundText(text, 1200)
		}
	}

	raw := event.NativePayload
	if len(raw) == 0 {
		raw = event.Normalized
	}
	if len(raw) > 0 {
		sum := sha256.Sum256(raw)
		fact.Data.ContentDigest = "sha256:" + hex.EncodeToString(sum[:8])
	}

	// Paths and URLs are extracted from every string-like tool input/output.
	for _, value := range []string{firstString(fields, "cwd"), firstString(fields, "file_path"), firstMapString(input, "file_path"), firstMapString(input, "path")} {
		if value != "" {
			fact.Data.Paths = appendUniqueString(fact.Data.Paths, boundText(value, 1024))
		}
	}
	urlCandidates := []string{firstMapString(input, "url"), firstString(fields, "url")}
	for _, key := range []string{"command", "script", "body", "content"} {
		urlCandidates = append(urlCandidates, firstMapString(input, key))
	}
	for _, value := range urlCandidates {
		for _, candidate := range urlsInText(value) {
			fact.Network.URLs = appendUniqueString(fact.Network.URLs, boundText(candidate, 2048))
			if host := urlHost(candidate); host != "" {
				fact.Network.Hosts = appendUniqueString(fact.Network.Hosts, host)
			}
		}
	}
	if strings.EqualFold(fact.Tool.Input["direction"], "egress") {
		fact.Network.Direction = "egress"
	}
	if kind == FactNetwork && fact.Network.Direction == "" {
		fact.Network.Direction = "egress"
	}
	if kind == FactMemory {
		for _, key := range []string{"memory_key", "key", "name"} {
			if value := firstString(fields, key); value != "" {
				fact.Memory.Keys = appendUniqueString(fact.Memory.Keys, boundText(value, 256))
			}
		}
		fact.Memory.Origin = firstString(fields, "origin", "source")
	}
	applyFieldCoverage(&fact, event.FieldCoverage)

	out := []Fact{fact}
	// Derived file and network nodes are not new evidence: they reference the
	// same raw event and only make explicit data flow edges available. A primary
	// file fact (FileChanged) already is the file node; deriving it again would
	// only duplicate the same path under a new ID.
	if fact.Kind != FactFile {
		for _, path := range fact.Data.Paths {
			if len(out) >= 4 {
				break
			}
			derived := fact
			derived.ID = FactID(sessionID, event.EventID, FactFile) + "_" + shortHash(path)
			derived.Kind = FactFile
			derived.Tool = ToolFact{}
			derived.Data = DataFact{Paths: []string{path}}
			derived.Network = NetworkFact{}
			derived.Integrity = MinJoin(fact.Integrity, IntegrityToolUntrusted)
			out = append(out, derived)
		}
	}
	for _, host := range fact.Network.Hosts {
		if len(out) >= 6 {
			break
		}
		derived := fact
		derived.ID = FactID(sessionID, event.EventID, FactNetwork) + "_" + shortHash(host)
		derived.Kind = FactNetwork
		derived.Tool = ToolFact{}
		derived.Data = DataFact{}
		derived.Network = NetworkFact{Hosts: []string{host}, Direction: "egress"}
		out = append(out, derived)
	}
	if isDelegationTool(fact.Tool.Name) {
		derived := fact
		derived.ID = FactID(sessionID, event.EventID, FactSubagent)
		derived.Kind = FactSubagent
		out = append(out, derived)
	}
	return out, reason
}
