package app

import (
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/mcptools"
	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// ingestModsEvent scrubs a Mods observation, adds structured fields for the
// supported events, and appends it to the daemon event file, reusing the same
// spool → gRPC path as Settings Hooks. Unknown envelope fields stay in the
// scrubbed raw payload; the on-disk EventRecord schema is unchanged.
func (a *App) ingestModsEvent(name string, payload []byte) {
	started := time.Now()
	parsed := modsbridge.ParseEvent(name, payload)
	fields := parsed.Envelope
	if fields == nil {
		fields = map[string]any{}
	}
	// classic.<Event> 的 e 与 Settings Hook stdin 相同。把工具字段提升到
	// 顶层，才能和 Go Hook 路径一样按 tool_use_id 关联工具结果；提升发生在
	// DLP 之前，值仍会按当前策略脱敏。
	classic := modsbridge.IsClassicFallbackEvent(name)
	if classic {
		for key, value := range classicHookFields(parsed.Payload) {
			fields[key] = value
		}
	}
	normalizedEvent := modsbridge.NormalizedEventName(name)
	// Mods tool.call 载荷携带原生 tool_use_id，提升为事件级原生工具 ID：
	// 后端会话投影按 ID 合并 Hook/Mods 的同一次调用，检测链路也用它关联
	// 工具结果。其他事件没有该字段时保持为空，不猜测工具身份。
	nativeToolID := classicToolID(parsed.Payload)
	if classic {
		// 事件语义就是对应的 Settings Hook 事件；去掉 classic. 前缀让 Trace
		// Profile、告警关联与前端结果匹配使用同一事件名。原始来源仍保留在
		// fields["mods_event"] 与脱敏后的 Raw 中。
		normalizedEvent = strings.TrimPrefix(name, "classic.")
	}
	// DLP 识别规则跟随当前平台策略；策略缓存不存在时回退内置默认规则。
	// detector 在启动或 applyPolicy 时缓存，Mods 高频事件不逐条读盘。
	// fields 与 raw 共享一份 ScanMemo：内容重叠的字符串只扫描一次，二者合计
	// 受同一扫描预算约束；同步策略决定仍只使用脱敏后的字段。
	detectorSet := a.modsDetectorSet()
	memo := agentruntime.NewScanMemo()
	dlp := agentruntime.ScrubFieldsWithMemo(detectorSet, memo, fields)
	scrubbedRaw, _, ok := agentruntime.ScrubJSONWithMemo(detectorSet, memo, payload)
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
	productID, productAdapterVersion := "claude-code", adapterVersion
	if ad, ok := a.claudeAdapter(); ok {
		d := ad.Descriptor()
		productID = string(d.ID)
		productAdapterVersion = d.Version
	}
	// Claude Code 的 Mods 插件以用户身份运行，守护进程以 root/LocalSystem
	// 运行。身份必须取自插件在 Claude Code 进程内观察到的 home/uid，否则同一
	// native session 的 Hook 与 Mods 事件会在后端被拆成不同 agent_session。
	// 身份缺失时记录覆盖缺口，不用守护进程身份静默补齐。
	osUserID, instanceID, identitySource, identityCoverage := a.modsIdentity(parsed)
	coverage = appendModsCoverage(coverage, identityCoverage...)
	dlp.Fields[modsIdentitySourceField] = identitySource
	// Mods 路径只观察，不生成同步决策、不阻塞事件。会话用量与委派事件只作为
	// 普通观测事件写入 spool，由 Backend 的 AI 研判路径消费。
	now := time.Now().UTC()
	rec := agentruntime.EventRecord{
		EventID:         newRecordID(),
		NativeEventName: normalizedEvent,
		AgentProduct:    productID,
		AdapterVersion:  productAdapterVersion,
		Surface:         agentruntime.DetectSurface(),
		NativeSessionID: sessionID,
		NativeToolID:    nativeToolID,
		SessionSource:   source,
		OSUserID:        osUserID,
		AgentInstanceID: instanceID,
		Fields:          dlp.Fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now.UTC(),
	}
	if err := agentruntime.AppendEventRecord(a.config.EventSpoolPath(), rec); err != nil {
		a.logger.Warn("写入 Mods 事件失败", "event", name, "error", err)
	}
	// 单 worker 顺序消费：事件耗时直接决定队列深度，超过 100ms 记录告警供
	// 运维判断是否需要扩容（升级路径见 W3 计划设计 e）。
	if elapsed := time.Since(started); elapsed > 100*time.Millisecond {
		a.logger.Warn("Mods 事件处理耗时偏高", "event", name,
			"elapsed_ms", elapsed.Milliseconds(), "payload_bytes", len(payload))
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

// structureToolDescribe 提取 MCP 工具描述并更新端点基线。该事件不经过 adapter
// 同步决策，change 只作为检测证据写入本事件。
func (a *App) structureToolDescribe(parsed modsbridge.ParsedEvent) (map[string]any, []agentruntime.FieldCoverage) {
	fields, rawCoverage, describe := modsbridge.ExtractToolDescribe(parsed)
	coverage := modsBridgeCoverage(rawCoverage)
	fields["hash_version"] = mcptools.MCPToolHashVersion
	if !describe.DescriptionKnown {
		fields["change"] = mcptools.MCPToolChangeNotObserved
		return fields, coverage
	}
	hash, truncated, descriptionBytes := mcptools.HashMCPToolDescription(describe.Description)
	fields["hash"] = hash
	fields["truncated"] = truncated
	fields["description_bytes"] = descriptionBytes

	stateDir := a.modsBaselineDir()
	if stateDir == "" {
		fields["change"] = mcptools.MCPToolChangeNotObserved
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mcp_tool_baseline", State: agentruntime.CoverageNotCollected, Reason: "spool 目录不可用，未建立或比较 MCP 工具描述基线",
		})
		return fields, coverage
	}
	if !describe.ServerKnown || !describe.ToolKnown {
		fields["change"] = mcptools.MCPToolChangeNotObserved
		coverage = appendModsCoverage(coverage, agentruntime.FieldCoverage{
			Path: "mcp_tool_baseline", State: agentruntime.CoverageNotCollected, Reason: "server/tool 缺失，无法形成稳定的基线键",
		})
		return fields, coverage
	}
	var deferred *bool
	if describe.DeferredKnown {
		deferred = &describe.IsDeferred
	}
	baseline := mcptools.NewMCPToolBaseline(stateDir)
	observation, err := baseline.Observe(mcptools.MCPToolKey{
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

// flushModsBaselines 立即持久化尚未落盘的 MCP 工具基线观测计数。
func (a *App) flushModsBaselines() error {
	dir := a.modsBaselineDir()
	if dir == "" {
		return nil
	}
	return mcptools.FlushMCPToolBaseline(dir)
}

// closeModsBaselines 在关闭路径刷写并释放该端点的基线缓存。
func (a *App) closeModsBaselines() error {
	dir := a.modsBaselineDir()
	if dir == "" {
		return nil
	}
	return mcptools.CloseMCPToolBaseline(dir)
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

	set := agentruntime.LoadPolicyBundle(a.config.PolicyCachePath()).Sensitive.DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
	return set
}

// cacheDetectors stores the detector set derived from a freshly applied policy
// bundle. DLP detectors live only in the sensitive section.
func (a *App) cacheDetectors(bundle agentruntime.PolicyBundle) {
	set := bundle.Sensitive.DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
}

// classicHookFields 把 classic.<Event> 载荷中的用户消息与工具字段提升到规范化
// 字段。classic 事件的载荷与 Settings Hook stdin 相同，提升后 Mods 回退路径与
// Go Hook 路径使用同一字段名，告警才能按 tool_use_id 找到 PostToolUse /
// PostToolUseFailure，后端也能从 classic.UserPromptSubmit 投影用户消息。只提升
// 已知字段；未知字段仍保留在脱敏后的原始载荷中，prompt.* 结构化事件仍只保留
// 摘要，不因本次提升改变正文策略。
func classicHookFields(payload map[string]any) map[string]any {
	keys := []string{
		"prompt", "prompt_id",
		"tool_name", "tool_use_id", "tool_input", "tool_response", "tool_calls",
		"error", "duration_ms", "mcp_server", "cwd",
		// Stop/SubagentStop 的最终助手文本与 MessageDisplay 的正文；classic
		// 回退只有提升到规范化字段，后端才能按助手输出分析。
		"last_assistant_message", "text_delta",
		// FileChanged / InstructionsLoaded 的文件证据。
		"file_path", "memory_type",
	}
	fields := make(map[string]any, len(keys)+1)
	for _, key := range keys {
		value, ok := payload[key]
		if !ok || value == nil {
			continue
		}
		if text, isString := value.(string); isString && strings.TrimSpace(text) == "" {
			continue
		}
		fields[key] = value
	}
	if interrupt, ok := payload["is_interrupt"].(bool); ok {
		fields["is_interrupt"] = interrupt
	}
	return fields
}

// classicToolID 读取 classic 载荷里的 tool_use_id；缺失或类型不符时返回空串，
// 不猜测工具身份。
func classicToolID(payload map[string]any) string {
	id, _ := payload["tool_use_id"].(string)
	return strings.TrimSpace(id)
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
