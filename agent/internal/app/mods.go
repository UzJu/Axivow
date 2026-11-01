package app

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/runtime/rulepack"
)

// ingestModsEvent scrubs a Mods observation, adds structured fields for the
// supported events, and appends it to the daemon event file, reusing the same
// spool → gRPC path as Settings Hooks. Unknown envelope fields stay in the
// scrubbed raw payload; the on-disk EventRecord schema is unchanged.
func (a *App) ingestModsEvent(name string, payload []byte) {
	parsed := modsbridge.ParseEvent(name, payload)
	fields := parsed.Envelope
	if fields == nil {
		fields = map[string]any{}
	}
	// DLP 识别规则跟随当前平台策略；策略缓存不存在时回退内置默认规则。
	// detector 在启动或 applyPolicy 时缓存，Mods 高频事件不逐条读盘；只有
	// 低频的 tool.describe 在生成漂移证据时读取当前 builtinRules 覆盖。
	detectorSet := a.modsDetectorSet()
	dlp := agentruntime.ScrubFieldsWith(detectorSet, fields)
	scrubbedRaw, _, ok := agentruntime.ScrubJSONWith(detectorSet, payload)
	coverage := append([]agentruntime.FieldCoverage{}, dlp.Coverage...)
	if !ok {
		scrubbedRaw = nil
		coverage = append(coverage, agentruntime.FieldCoverage{
			Path: "native_payload", State: agentruntime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	if !parsed.Valid {
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mods_envelope", State: agentruntime.CoverageNotCollected, Reason: "Mods 信封不是合法 JSON 对象，未提取结构化字段",
		})
	}
	structured, structuredCoverage := a.structureModsEvent(name, parsed)
	for key, value := range structured {
		dlp.Fields[key] = value
	}
	if modsbridge.IsStructuredEvent(name) {
		// 结构化事件不再把整个 payload 重复写入规范化字段；未知字段仍保留在
		// 脱敏后的原始载荷 Raw 中。参数/描述原文只通过结构摘要进入 fields。
		delete(dlp.Fields, "payload")
	}
	coverage = appendModsCoverage(coverage, structuredCoverage...)
	dlp.Fields["mods_event"] = name
	if parsed.Truncated {
		dlp.Fields["mods_envelope_truncated"] = true
		if parsed.PayloadChars > 0 {
			dlp.Fields["mods_payload_chars"] = parsed.PayloadChars
		}
	}
	if parsed.Coalesced > 0 {
		dlp.Fields["mods_coalesced"] = parsed.Coalesced
	}
	// Mods 路径只观察，不做同步改写，因此 applied 恒为 false。
	if metadata := dlp.Metadata(false); metadata != nil {
		dlp.Fields["_axivow_dlp"] = metadata
	}
	sessionID, source := a.modsSession(fields)
	if parsed.SessionID != "" {
		sessionID, source = parsed.SessionID, "native"
	}
	productID, productAdapterVersion, instanceID := "claude-code", adapterVersion, ""
	if ad, ok := a.claudeAdapter(); ok {
		d := ad.Descriptor()
		productID = string(d.ID)
		productAdapterVersion = d.Version
		home, _ := os.UserHomeDir()
		instanceID = ad.InstanceID(home)
	}
	// M5c：委派链与模型用量先写入会话状态，再让规则在 ModsAgentSpawn 上
	// 消费状态产生观察性 finding。Mods 路径不生成同步决策、不阻塞事件。
	now := time.Now()
	normalizedEvent := modsbridge.NormalizedEventName(name)
	stateFields := dlp.Fields
	if name == "agent.spawn" {
		if parent := modsParentAgent(parsed); parent != "" {
			stateFields = make(map[string]any, len(dlp.Fields)+1)
			for key, value := range dlp.Fields {
				stateFields[key] = value
			}
			stateFields["parent_agent_id"] = parent
		}
	}
	switch name {
	case "agent.spawn", "turn.complete", "session.usage":
		stateDir := a.modsBaselineDir()
		coverage = appendModsCoverage(coverage, rulepack.RecordModsEvent(stateDir, sessionID, adapter.RuntimeEvent{
			Product:         adapter.ProductID(productID),
			NativeEventName: normalizedEvent,
			Fields:          stateFields,
		}, now)...)
		if name == "agent.spawn" {
			overrides := agentruntime.LoadPolicy(a.config.PolicyCachePath()).BuiltinRules
			result := rulepack.EvaluateWithOptions(adapter.RuntimeEvent{
				Product:         adapter.ProductID(productID),
				NativeEventName: normalizedEvent,
				Fields:          stateFields,
			}, overrides, rulepack.Options{SessionID: sessionID, StateDir: stateDir, Now: now})
			coverage = appendModsCoverage(coverage, result.Coverage...)
			if findings := modsFindingsField(result.Findings); len(findings) > 0 {
				dlp.Fields["findings"] = findings
			}
		}
	}
	rec := agentruntime.EventRecord{
		EventID:         newRecordID(),
		NativeEventName: normalizedEvent,
		AgentProduct:    productID,
		AdapterVersion:  productAdapterVersion,
		Surface:         agentruntime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   source,
		OSUserID:        agentruntime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          dlp.Fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now.UTC(),
	}
	if err := agentruntime.AppendEventRecord(a.config.EventSpoolPath(), rec); err != nil {
		a.logger.Warn("写入 Mods 事件失败", "event", name, "error", err)
	}
}

// structureModsEvent 把 M4b 支持的 Mods 事件转换为稳定字段。只保存结构摘要、
// 长度、哈希与标识，不复制参数值或描述原文；字段缺失进入 coverage。
func (a *App) structureModsEvent(name string, parsed modsbridge.ParsedEvent) (map[string]any, []agentruntime.FieldCoverage) {
	if name == "tool.describe" {
		return a.structureToolDescribe(parsed)
	}
	fields, coverage := modsbridge.StructureEvent(name, parsed)
	return fields, modsBridgeCoverage(coverage)
}

// structureToolDescribe 提取 MCP 工具描述并更新端点基线，然后让 rulepack 的
// MCP 规则消费 change。该事件不经过 adapter 同步决策，finding 只作为检测
// 证据写入本事件，不生成 AxivowPolicyDecision。
func (a *App) structureToolDescribe(parsed modsbridge.ParsedEvent) (map[string]any, []agentruntime.FieldCoverage) {
	fields, rawCoverage, describe := modsbridge.ExtractToolDescribe(parsed)
	coverage := modsBridgeCoverage(rawCoverage)
	fields["hash_version"] = rulepack.MCPToolHashVersion
	if !describe.DescriptionKnown {
		fields["change"] = rulepack.MCPToolChangeNotObserved
		return fields, coverage
	}
	hash, truncated, descriptionBytes := rulepack.HashMCPToolDescription(describe.Description)
	fields["hash"] = hash
	fields["truncated"] = truncated
	fields["description_bytes"] = descriptionBytes

	stateDir := a.modsBaselineDir()
	if stateDir == "" {
		fields["change"] = rulepack.MCPToolChangeNotObserved
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mcp_tool_baseline", State: agentruntime.CoverageNotCollected, Reason: "spool 目录不可用，未建立或比较 MCP 工具描述基线",
		})
		return fields, coverage
	}
	if !describe.ServerKnown || !describe.ToolKnown {
		fields["change"] = rulepack.MCPToolChangeNotObserved
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mcp_tool_baseline", State: agentruntime.CoverageNotCollected, Reason: "server/tool 缺失，无法形成稳定的基线键",
		})
		return fields, coverage
	}
	var deferred *bool
	if describe.DeferredKnown {
		deferred = &describe.IsDeferred
	}
	baseline := rulepack.NewMCPToolBaseline(stateDir)
	observation, err := baseline.Observe(rulepack.MCPToolKey{
		Server: describe.Server,
		Tool:   describe.Tool,
		Scope:  describe.Scope,
	}, hash, truncated, descriptionBytes, deferred, time.Now())
	fields["change"] = observation.Change
	if observation.PrevHash != "" {
		fields["prev_hash"] = observation.PrevHash
	}
	if observation.FirstSeen {
		fields["first_seen"] = true
	}
	if err != nil {
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mcp_tool_baseline", State: agentruntime.CoverageNotCollected, Reason: "MCP 工具描述基线读写失败，漂移结果可能不完整",
		})
	}
	// 只在 MCP 规则消费 change；结果仅作为本事件的检测证据。
	overrides := agentruntime.LoadPolicy(a.config.PolicyCachePath()).BuiltinRules
	result := rulepack.EvaluateWithOptions(adapter.RuntimeEvent{
		Product:         adapter.ProductID("claude-code"),
		NativeEventName: rulepack.ModsToolDescribeEvent,
		Fields:          fields,
	}, overrides, rulepack.Options{})
	coverage = appendModsCoverage(coverage, result.Coverage...)
	if findings := modsFindingsField(result.Findings); len(findings) > 0 {
		fields["findings"] = findings
	}
	return fields, coverage
}

func modsBridgeCoverage(items []modsbridge.Coverage) []agentruntime.FieldCoverage {
	if len(items) == 0 {
		return nil
	}
	out := make([]agentruntime.FieldCoverage, 0, len(items))
	for _, item := range items {
		out = append(out, agentruntime.FieldCoverage{
			Path:   item.Path,
			State:  agentruntime.CoverageState(item.State),
			Reason: item.Reason,
		})
	}
	return out
}

// modsFindingsField 把 rulepack 命中记录为检测证据。Mods 事件不经过 adapter
// 同步决策，因此 action 固定为 detected，并显式标注 enforcement。
func modsFindingsField(findings []rulepack.Finding) []map[string]any {
	out := make([]map[string]any, 0, len(findings))
	for _, finding := range findings {
		entry := map[string]any{
			"rule_id":       finding.RuleID,
			"category":      string(finding.Category),
			"severity":      finding.Severity,
			"mode":          string(finding.Mode),
			"control_point": finding.ControlPoint,
			"action":        "detected",
			"enforcement":   "observation_only",
			"reason":        finding.Reason,
		}
		if evidence := compactModsEvidence(finding.Evidence); len(evidence) > 0 {
			entry["evidence"] = evidence
		}
		out = append(out, entry)
	}
	return out
}

func compactModsEvidence(evidence []string) []string {
	if len(evidence) == 0 {
		return nil
	}
	limit := len(evidence)
	if limit > 5 {
		limit = 5
	}
	out := make([]string, 0, limit)
	for _, item := range evidence[:limit] {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > 240 {
			item = item[:240]
		}
		out = append(out, item)
	}
	return out
}

func appendModsCoverage(base []agentruntime.FieldCoverage, extra ...agentruntime.FieldCoverage) []agentruntime.FieldCoverage {
	for _, item := range extra {
		duplicate := false
		for _, existing := range base {
			if existing.Path == item.Path && existing.State == item.State && existing.Reason == item.Reason {
				duplicate = true
				break
			}
		}
		if !duplicate {
			base = append(base, item)
		}
	}
	return base
}

func (a *App) modsBaselineDir() string {
	spool := strings.TrimSpace(a.config.EventSpoolPath())
	if spool == "" {
		return ""
	}
	return filepath.Dir(spool)
}

// modsDetectorSet returns the cached detector set for endpoint DLP. The first
// call loads the policy cache; applyPolicy refreshes it when the control plane
// delivers a new signed policy.
func (a *App) modsDetectorSet() agentruntime.DetectorSet {
	a.modsPolicyMu.RLock()
	if a.modsDetectorsReady {
		set := a.modsDetectors
		a.modsPolicyMu.RUnlock()
		return set
	}
	a.modsPolicyMu.RUnlock()

	set := agentruntime.LoadPolicy(a.config.PolicyCachePath()).DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
	return set
}

// cacheDetectors stores the detector set derived from a freshly applied policy.
func (a *App) cacheDetectors(policy agentruntime.Policy) {
	set := policy.DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
}

// modsSession prefers the native session id carried by the Mods payload and
// falls back to a daemon-scoped synthetic id that never merges real sessions.
func (a *App) modsSession(fields map[string]any) (string, string) {
	for _, key := range []string{"sessionId", "session_id", "sessionID"} {
		if v, ok := fields[key].(string); ok && v != "" {
			return v, "native"
		}
	}
	if sess, ok := fields["session"].(map[string]any); ok {
		if v, ok := sess["id"].(string); ok && v != "" {
			return v, "native"
		}
	}
	return a.modsSynthID, "synthetic"
}

// modsParentIDKeys 是 agent.spawn 载荷中可能携带父 Agent 的字段名。M4b 的
// 结构化字段只保留 agent_id/type/name/model，父关系只用于 rulepack 会话
// 状态，不写入事件记录。
var modsParentIDKeys = []string{"parent", "parentAgentId", "parent_agent_id", "parentId", "parentID"}

// modsParentAgent 从 agent.spawn 的 payload 或信封中提取父 Agent ID。父关系
// 可能是字符串，也可能是包含 id 的对象；缺失时返回空字符串，由 rulepack
// 记录覆盖缺口，绝不猜测。
func modsParentAgent(parsed modsbridge.ParsedEvent) string {
	if parent := parentIDFromFields(parsed.Payload); parent != "" {
		return parent
	}
	return parentIDFromFields(parsed.Envelope)
}

func parentIDFromFields(fields map[string]any) string {
	for _, key := range modsParentIDKeys {
		value, ok := fields[key]
		if !ok {
			continue
		}
		switch typed := value.(type) {
		case string:
			if id := boundedAgentID(typed); id != "" {
				return id
			}
		case map[string]any:
			for _, idKey := range []string{"agentId", "agent_id", "id"} {
				if text, ok := typed[idKey].(string); ok {
					if id := boundedAgentID(text); id != "" {
						return id
					}
				}
			}
		}
	}
	return ""
}

// boundedAgentID 收敛不可信 Agent ID 的长度，避免超长字符串进入会话状态。
func boundedAgentID(id string) string {
	id = strings.TrimSpace(id)
	const limit = 128
	if len(id) > limit {
		id = id[:limit]
	}
	return id
}
