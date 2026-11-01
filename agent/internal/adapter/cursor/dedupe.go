// Cursor Hook 的跨来源去重：同一原生事件被用户级/项目级/企业级 Hook 重复触发时，
// 在写 spool 前按事件身份合并；去重文件与 spool 同目录，带文件锁与 TTL。
// 去重只影响事件记录，不影响每个进程各自输出的决策（见 event.go）。
package cursor

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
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

// dedupeKey 用原生事件身份构造去重键：conversation_id、generation_id、
// hook_event_name、tool_use_id/tool_call_id。缺少工具 ID 的事件（21 个事件里
// 大多数如此）必须并入载荷判别字段与并行子代理/回复正文的规范化哈希，否则同一
// generation 内的不同操作会被合并；workspaceOpen 等没有会话/生成 ID 的事件再用
// 合成会话键与稳定字段拼装，避免把不同工作区的事件合并。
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
			subagentDiscriminatorHash(e),
		)
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:dedupeKeyHashSize])
}

// subagentDiscriminatorHash 并入没有工具 ID 的并行事件判别字段：并行
// subagentStart/subagentStop 与同 generation 内多次 afterAgentResponse 只能靠
// 这些字段区分，否则会被去重静默丢弃。
func subagentDiscriminatorHash(e HookEvent) string {
	parts := []string{e.SubagentID, e.Task, e.Summary, e.Text, e.Prompt}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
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
