// Cursor Hook 的同步处理：读取 stdin、DLP、策略决策、跨作用域去重与 spool 记录。
// 契约见 docs/architecture/cursor-adapter-hooks.md §5.4/§6。
//
// 解析与 normalize 在 hook.go，stdout 决策输出在 output.go；本文件负责把一次
// Hook 调用串起来，并保证未检查的内容不会上报。

package cursor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/procinspect"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// productPIDEnumerator 提供进程枚举器；测试可注入合成进程链，生产路径始终
// 使用当前平台枚举器。
var productPIDEnumerator = procinspect.DefaultEnumerator

const (
	// maxHookInput 限制 Hook 输入大小（契约 §6：超过 1 MiB 丢弃并记录覆盖缺口）。
	maxHookInput = 1 << 20

	gapReasonOversize    = "载荷超过 1 MiB，已丢弃"
	gapReasonUnparseable = "载荷无法解析，已丢弃"

	coverageGapEventName    = "AxivowCoverageGap"
	policyDecisionEventName = "AxivowPolicyDecision"
	dlpMetadataField        = "_axivow_dlp"

	// 去重文件与 spool 同目录；同一原生事件被用户级/项目级/企业级 Hook 重复
	// 触发时只记录一次，TTL 后再出现则视为新事件。
	dedupeFileName    = "cursor-dedupe.jsonl"
	dedupeLockWait    = 250 * time.Millisecond
	dedupeLockStale   = 5 * time.Second
	dedupeLockRetry   = 5 * time.Millisecond
	maxDedupeEntries  = 256
	dedupeKeyHashSize = 32
)

// dedupeTTL 是去重窗口。定义为变量，测试可在不等待 10 秒的情况下验证过期行为。
var dedupeTTL = 10 * time.Second

// dedupeEntry 是 cursor-dedupe.jsonl 的一行。
type dedupeEntry struct {
	Key        string    `json:"key"`
	ObservedAt time.Time `json:"observed_at"`
}

// RuntimeOptions 携带由 Agent YAML 控制、影响同步决策输出的运行时开关。
// 零值等价于默认行为（允许 preToolUse 改写）；调用方必须显式传入配置值。
type RuntimeOptions struct {
	// RedactAllowUpdatedInput 对应
	// integrations.cursor.redact_allow_updated_input。false 时 redact 不得输出
	// allow+updated_input，必须降级为 deny。
	RedactAllowUpdatedInput bool
	// StatePath 是 Axivow 自有的 cursor-integration.json。处理事件成功后在该
	// 文件记录 last_hook_event_at；为空时不写。
	StatePath string
}

// hookEventEvidenceInterval 限制 last_hook_event_at 的落盘频率，避免每个 Hook
// 事件都抢状态锁；首次事件总是写入，因此 pending_review 能及时转为 supported。
const hookEventEvidenceInterval = time.Minute

// HandleHook 读取一个 Cursor Hook 事件、本地评估策略、向 stdout 写决策，并把
// 脱敏事件与策略决定追加到 spoolPath（为空时不写）。保留旧签名，默认允许
// preToolUse 自动改写。
//
// 顺序遵循契约：限读 1 MiB → 剥离 BOM → 解析（失败写覆盖缺口）→ normalize →
// DLP → Decide → 去重 → 记录 → 输出决策。去重命中时跳过 spool 写入，但 stdout
// 决策照常输出；解析失败或超限时 stdout 保持为空，不把未检查内容上报。
func HandleHook(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string) error {
	return HandleHookWithOptions(stdin, stdout, p, spoolPath, agentInstanceID, RuntimeOptions{RedactAllowUpdatedInput: true})
}

// HandleHookWithOptions 是 HandleHook 的可配置版本，把配置中的改写开关一路
// 传到决策输出与事件记录。
func HandleHookWithOptions(stdin io.Reader, stdout io.Writer, p runtime.Policy, spoolPath, agentInstanceID string, opts RuntimeOptions) error {
	data, err := io.ReadAll(io.LimitReader(stdin, maxHookInput+1))
	if err != nil {
		return err
	}
	if len(data) > maxHookInput {
		err := errors.New("Cursor Hook 输入超过 1 MiB 上限")
		recordCoverageGap(spoolPath, gapReasonOversize, err, agentInstanceID)
		return err
	}
	event, err := parseHookEvent(data)
	if err != nil {
		// 未检查的载荷不能作为事件上报；只记录覆盖缺口。
		recordCoverageGap(spoolPath, gapReasonUnparseable, err, agentInstanceID)
		return err
	}

	normalized := normalize(event)
	dlp := runtime.ScrubFieldsWithFor(p.DetectorSet(), productID, normalized.Fields)
	normalized.Fields = dlp.Fields
	decision := runtime.Decide(p, normalized, dlp.Matches)
	var redacted json.RawMessage
	if decision.Action == runtime.ActionRedact && event.HookEventName == eventPreToolUse {
		redacted = redactedToolInput(normalized.Fields["tool_input"], decision.Replacement)
	}
	if spoolPath != "" {
		fresh, claimErr := claimEvent(spoolPath, dedupeKey(event))
		// 去重是抑制重复记录的最佳努力手段：锁或写入失败时宁可重复记录，也不
		// 让一条真实事件静默消失。
		if claimErr != nil || fresh {
			recordHookEvents(spoolPath, event, data, p, dlp, decision, redacted, agentInstanceID, opts)
		}
	}
	// 事件已被成功解析并处理：记录运行证据，供 hook:runtime 从 pending_review
	// 转为 supported。证据写失败只影响能力状态，不影响本次决策或 Hook 退出码。
	recordHookEventAt(opts.StatePath)
	return writeDecisionWithOptions(stdout, event, decision, redacted, opts.RedactAllowUpdatedInput)
}

// recordHookEventAt 在状态锁内更新 last_hook_event_at。状态文件缺失或损坏时
// 保持原样（不创建、不覆盖安装记录）；同一分钟内不重复落盘。
func recordHookEventAt(statePath string) {
	if statePath == "" {
		return
	}
	now := time.Now().UTC()
	_ = UpdateIntegrationState(statePath, func(state *IntegrationState) bool {
		if state.LastHookEventAt != nil && now.Sub(*state.LastHookEventAt) < hookEventEvidenceInterval {
			return false
		}
		state.LastHookEventAt = &now
		return true
	})
}

// dedupeKey 用原生事件身份构造去重键：conversation_id、generation_id、
// hook_event_name、tool_use_id/tool_call_id。缺少工具 ID 的事件（21 个事件里
// 大多数如此）必须并入载荷判别字段，否则同一 generation 内的不同操作会被合并；
// workspaceOpen 等没有会话/生成 ID 的事件再用合成会话键与稳定字段拼装，避免把
// 不同工作区的事件合并。
func dedupeKey(e HookEvent) string {
	parts := []string{
		e.ConversationID,
		e.GenerationID,
		e.HookEventName,
		e.ToolUseID,
		e.ToolCallID,
	}
	if e.ConversationID == "" && e.GenerationID == "" {
		sessionID, _ := sessionIdentity(e)
		parts = append(parts,
			sessionID, e.Cwd, e.FilePath,
			strings.Join(e.WorkspaceRoots, ","), e.ToolName, e.Command,
		)
	}
	if e.ToolUseID == "" && e.ToolCallID == "" {
		parts = append(parts,
			e.Command, e.FilePath, e.ToolName, toolInputHash(e.ToolInput),
		)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:dedupeKeyHashSize])
}

// toolInputHash 对 tool_input 做规范化哈希：解析为通用值后重新编码（对象键
// 有序），避免 JSON 空白或键顺序差异把同一操作拆成两条。空值返回空串；无法
// 解析的载荷退回原文哈希，保守地保留区分能力。
func toolInputHash(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var value any
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	if err := dec.Decode(&value); err != nil {
		sum := sha256.Sum256(trimmed)
		return hex.EncodeToString(sum[:])
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		sum := sha256.Sum256(trimmed)
		return hex.EncodeToString(sum[:])
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:])
}

// claimEvent 在 dedupeTTL 内对同一去重键只放行一次。去重文件与 spool 同目录，
// 独占 lock 文件串行化并发 Hook 进程；条目数有界，过期条目在每次写入时清理。
func claimEvent(spoolPath, key string) (bool, error) {
	if spoolPath == "" || key == "" {
		return true, nil
	}
	dir := filepath.Dir(spoolPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	path := filepath.Join(dir, dedupeFileName)
	release, err := acquireFileLock(path + ".lock")
	if err != nil {
		return false, err
	}
	defer release()

	entries, err := readDedupeEntries(path)
	if err != nil {
		return false, err
	}
	now := time.Now().UTC()
	kept := make([]dedupeEntry, 0, len(entries)+1)
	seen := false
	for _, entry := range entries {
		if now.Sub(entry.ObservedAt) > dedupeTTL {
			continue
		}
		if entry.Key == key {
			seen = true
		}
		kept = append(kept, entry)
	}
	if !seen {
		kept = append(kept, dedupeEntry{Key: key, ObservedAt: now})
		if len(kept) > maxDedupeEntries {
			kept = kept[len(kept)-maxDedupeEntries:]
		}
	}
	// 命中时也回写，顺带清理过期条目，避免文件无限增长。
	if err := writeDedupeEntries(path, kept); err != nil {
		return false, err
	}
	return !seen, nil
}

// acquireFileLock 用 O_EXCL 独占创建 lock 文件，跨平台可用；去重文件与集成
// 状态文件的读-改-写共用。超时返回错误，由调用方决定记录还是不记录；陈旧锁
// （进程崩溃遗留）超过 5 秒会被清理。
func acquireFileLock(path string) (func(), error) {
	deadline := time.Now().Add(dedupeLockWait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return func() { _ = os.Remove(path) }, nil
		}
		if !os.IsExist(err) {
			return nil, err
		}
		// 先检查 deadline，避免陈旧锁清理分支 continue 后绕过超时判断形成忙循环。
		if time.Now().After(deadline) {
			return nil, errors.New("Cursor 去重锁等待超时")
		}
		if info, statErr := os.Stat(path); statErr == nil && time.Since(info.ModTime()) > dedupeLockStale {
			_ = os.Remove(path)
			continue
		}
		time.Sleep(dedupeLockRetry)
	}
}

func readDedupeEntries(path string) ([]dedupeEntry, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	lines := strings.Split(string(data), "\n")
	entries := make([]dedupeEntry, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry dedupeEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry.Key == "" {
			// 去重是辅助机制：损坏的行跳过，不影响 Hook 的正常决策。
			continue
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func writeDedupeEntries(path string, entries []dedupeEntry) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".cursor-dedupe-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			tmp.Close()
			return err
		}
		if _, err := tmp.Write(append(line, '\n')); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// recordHookEvents 把一个观测事件和（命中规则时的）策略决定写入 spool。
// 传入字段必须是 DLP 脱敏后的结果；原始载荷只以脱敏形式记录。
func recordHookEvents(spoolPath string, e HookEvent, raw []byte, p runtime.Policy, dlp runtime.DLPResult, d runtime.Decision, redacted json.RawMessage, agentInstanceID string, opts RuntimeOptions) {
	if agentInstanceID == "" {
		agentInstanceID = CursorInstanceID("")
	}
	emitted := emittedDecisionWithOptions(e, d, redacted, opts.RedactAllowUpdatedInput)
	now := time.Now().UTC()
	fields := make(map[string]any, len(dlp.Fields)+1)
	for key, value := range dlp.Fields {
		fields[key] = value
	}
	if metadata := dlp.Metadata(emitted.Action == runtime.ActionRedact); metadata != nil {
		fields[dlpMetadataField] = metadata
	}
	coverage := append([]runtime.FieldCoverage{}, dlp.Coverage...)

	// Raw 必须来自原始 stdin 字节：重新 marshal HookEvent 会丢失 Extra 等未声明
	// 字段。ScrubJSONWith 与 claudecode/codex 使用同一 DLP 入口；BOM 在解析前
	// 已剥离，这里同样剥离后再脱敏。
	scrubbedRaw, _, ok := runtime.ScrubJSONWith(p.DetectorSet(), bytes.TrimPrefix(raw, utf8BOM))
	if !ok {
		coverage = append(coverage, runtime.FieldCoverage{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	sessionID, sessionSource := sessionIdentity(e)
	// 记录解析到的产品进程（而不是 Hook 进程自身），供按会话的 Kill Switch
	// 按产品+PID 校验；未解析到时不写记录，会话级 kill 会明确报告无可终止进程。
	if pid, ok := procinspect.ResolveProductPID(productID, os.Getpid(), productPIDEnumerator()); ok {
		_ = runtime.RecordSessionPID(spoolPath, sessionID, productID, pid)
	}

	toolID := e.ToolUseID
	if toolID == "" {
		toolID = e.ToolCallID
	}
	obs := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: e.HookEventName,
		NativeAgentID:   e.SubagentID,
		NativeToolID:    toolID,
		AgentProduct:    productID,
		ProductVersion:  e.CursorVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields:          fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      now,
	}
	_ = runtime.AppendEventRecord(spoolPath, obs)
	if emitted.RuleID == "" {
		return
	}
	action, execStatus := runtime.DecisionLabelsFor(productID, emitted)
	dec := runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: policyDecisionEventName,
		AgentProduct:    productID,
		ProductVersion:  e.CursorVersion,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		NativeSessionID: sessionID,
		SessionSource:   sessionSource,
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"action":           action,
			"rule_id":          emitted.RuleID,
			"policy_version":   p.Version,
			"control_point":    e.HookEventName,
			"reason":           emitted.Reason,
			"execution_status": execStatus,
			"target_event_id":  obs.EventID,
			"detected":         categoriesOf(dlp),
		},
		ObservedAt: now,
	}
	_ = runtime.AppendEventRecord(spoolPath, dec)
}

// recordCoverageGap 记录一条无法审查输入的覆盖缺口。只写错误概述，不写原始
// 载荷；spoolPath 为空时不记录。
func recordCoverageGap(spoolPath, reason string, cause error, agentInstanceID string) {
	recordCoverageGapFor(spoolPath, coverageGapEventName, reason, errSummary(cause), agentInstanceID)
}

// RecordGateCoverageGap 记录同步门禁在读取载荷前拒绝执行的原因。native_event_name
// 来自 CLI 的 --event 参数，事件本身没有被解析或检查，因此只写覆盖缺口。
func RecordGateCoverageGap(spoolPath, eventName, reason, agentInstanceID string) {
	if strings.TrimSpace(eventName) == "" {
		eventName = coverageGapEventName
	}
	recordCoverageGapFor(spoolPath, eventName, reason, reason, agentInstanceID)
}

func recordCoverageGapFor(spoolPath, eventName, reason, detail, agentInstanceID string) {
	if spoolPath == "" {
		return
	}
	if agentInstanceID == "" {
		agentInstanceID = CursorInstanceID("")
	}
	_ = runtime.AppendEventRecord(spoolPath, runtime.EventRecord{
		EventID:         newEventID(),
		NativeEventName: eventName,
		AgentProduct:    productID,
		AdapterVersion:  adapterVersion,
		Surface:         runtime.DetectSurfaceFor(productID),
		OSUserID:        runtime.OSUserID(),
		AgentInstanceID: agentInstanceID,
		Fields: map[string]any{
			"reason": reason,
			"detail": detail,
		},
		Coverage: []runtime.FieldCoverage{{
			Path: "native_payload", State: runtime.CoverageNotCollected, Reason: reason,
		}},
		ObservedAt: time.Now().UTC(),
	})
}

// errSummary 把错误压缩成单行概述，避免 detail 携带原始载荷或换行。
func errSummary(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if i := strings.IndexByte(msg, '\n'); i >= 0 {
		msg = msg[:i]
	}
	const maxRunes = 200
	if runes := []rune(msg); len(runes) > maxRunes {
		msg = string(runes[:maxRunes])
	}
	return msg
}

func categoriesOf(dlp runtime.DLPResult) []string {
	out := make([]string, 0, len(dlp.Detections))
	for _, detection := range dlp.Detections {
		out = append(out, detection.Category)
	}
	return out
}

func newEventID() string {
	return randomHex() + randomHex()
}
