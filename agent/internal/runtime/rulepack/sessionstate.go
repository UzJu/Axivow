package rulepack

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// 会话状态文件放在 spool 目录，按 session ID 保存污点与事件计数。文件只存
// 时间戳和计数，不保存事件原文、路径或命令内容。
const (
	sessionStateFileName = "rulepack-session.json"
	// maxSessionStates 限制状态文件会话数；超过时按 last_seen 淘汰最旧会话。
	maxSessionStates = 64
	// eventWindow 是资源计数窗口。
	eventWindow = 60 * time.Second
	// maxEventSamples 限制单会话事件时间戳样本数（上限对应最大
	// maxEventsPerMinute=10000，保留 10001 条以判断是否超限）。
	maxEventSamples = maxMaxEventsPerMinute + 1
	// maxTaintRetention 是污点时间戳的最长保留时间（ttlSeconds 上限）。
	maxTaintRetention = maxTaintTTLSeconds * time.Second
	// maxDelegationSeen 限制单会话保存的委派父子边数量，避免状态文件被
	// 无限委派链撑大；超出时保留最近的关系。
	maxDelegationSeen = 64
	// maxDelegationIDLength 限制写入状态文件的 Agent ID 长度（不可信输入）。
	maxDelegationIDLength = 128
	// readonlyIntentRetention 是只读/分析意图的最长保留时间；与污点状态
	// 一样按会话内时间戳保留，过期后不再据此判断目标漂移。
	readonlyIntentRetention = maxTaintRetention
)

// delegationEdge 是一条已观察到的父→子委派关系。只保存有界 ID，不保存事件
// 原文；状态文件用于重建会话委派树并判断深度与环。
type delegationEdge struct {
	Parent string `json:"parent"`
	Child  string `json:"child"`
}

// sessionState 是单个会话的状态。时间为 Unix 纳秒；0 表示未设置。
type sessionState struct {
	LastSeen         int64            `json:"last_seen"`
	SecretAccessAt   int64            `json:"secret_access_at,omitempty"`
	UntrustedAt      int64            `json:"untrusted_at,omitempty"`
	ReadonlyIntentAt int64            `json:"readonly_intent_at,omitempty"`
	DelegationDepth  int              `json:"delegation_depth,omitempty"`
	DelegationSeen   []delegationEdge `json:"delegation_seen,omitempty"`
	UsageTokens      int64            `json:"usage_tokens,omitempty"`
	UsageCostUSD     float64          `json:"usage_cost_usd,omitempty"`
	// UsageObserved 区分“已观察到 0 用量”和“从未采集到用量”；缺失数据不能
	// 当作 0 用量通过预算检查。
	UsageObserved bool `json:"usage_observed,omitempty"`
	// UsageMessageIDs 记录已累计用量的原生消息身份。同一条消息被重投时不能
	// 重复计入预算；只保留有界窗口内的 ID，不保存正文。
	UsageMessageIDs []string `json:"usage_message_ids,omitempty"`
	EventTimes      []int64  `json:"event_times,omitempty"`
}

type sessionStateFile struct {
	Sessions map[string]*sessionState `json:"sessions"`
}

// sessionStore 是一次 Hook 评估内的会话状态缓存。读取一次、内存修改、结束时
// 原子写回，避免同一事件内多次读写。
type sessionStore struct {
	path     string
	sessions map[string]*sessionState
	dirty    bool
}

// loadSessionStore 读取 spool 目录下的会话状态文件。文件缺失按空状态处理；
// 文件损坏返回错误，由调用方记录覆盖缺口，不静默视为“无污点”。
func loadSessionStore(dir string) (*sessionStore, error) {
	path := filepath.Join(dir, sessionStateFileName)
	store := &sessionStore{path: path, sessions: map[string]*sessionState{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return nil, err
	}
	var file sessionStateFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("会话状态文件无法解析: %w", err)
	}
	for id, state := range file.Sessions {
		if state == nil || id == "" {
			continue
		}
		store.sessions[id] = state
	}
	return store, nil
}

// ensure 返回会话状态并更新 last_seen。
func (s *sessionStore) ensure(sessionID string, now time.Time) *sessionState {
	state, ok := s.sessions[sessionID]
	if !ok {
		state = &sessionState{}
		s.sessions[sessionID] = state
	}
	state.LastSeen = now.UnixNano()
	s.dirty = true
	return state
}

// markSecretAccess 记录敏感读取时间。
func (s *sessionStore) markSecretAccess(sessionID string, now time.Time) {
	state := s.ensure(sessionID, now)
	state.SecretAccessAt = now.UnixNano()
}

// markUntrusted 记录不可信内容导入时间（仅时间，不存原文）。
func (s *sessionStore) markUntrusted(sessionID string, now time.Time) {
	state := s.ensure(sessionID, now)
	state.UntrustedAt = now.UnixNano()
}

// markReadonlyIntent 记录会话出现只读/分析意图的时间（仅时间，不存 prompt
// 原文）。后续 PreToolUse 的写/删/push/外发动作据此做启发式目标漂移判定。
func (s *sessionStore) markReadonlyIntent(sessionID string, now time.Time) {
	state := s.ensure(sessionID, now)
	state.ReadonlyIntentAt = now.UnixNano()
}

// recordDelegation 记录一条父→子委派关系并更新会话最大委派深度。重复的同一
// 父子边不重复保存；超出 maxDelegationSeen 时保留最近的关系。调用方负责在
// parent/child 缺失时记录覆盖缺口而不是调用本方法。
func (s *sessionStore) recordDelegation(sessionID, parent, child string, now time.Time) {
	state := s.ensure(sessionID, now)
	edge := delegationEdge{Parent: parent, Child: child}
	for _, existing := range state.DelegationSeen {
		if existing == edge {
			return
		}
	}
	state.DelegationSeen = append(state.DelegationSeen, edge)
	if len(state.DelegationSeen) > maxDelegationSeen {
		state.DelegationSeen = state.DelegationSeen[len(state.DelegationSeen)-maxDelegationSeen:]
	}
	if depth, _ := delegationDepth(child, state.DelegationSeen); depth > state.DelegationDepth {
		state.DelegationDepth = depth
	}
}

// addUsage 累加会话模型用量。只有事件确实提供了可识别的 token 或成本字段时
// 调用；缺失数据不能当作 0 计入。
func (s *sessionStore) addUsage(sessionID string, tokens int64, costUSD float64, now time.Time) {
	state := s.ensure(sessionID, now)
	state.UsageObserved = true
	state.UsageTokens += tokens
	state.UsageCostUSD += costUSD
}

// maxUsageMessageIDs 限制去重窗口；超出时淘汰最旧的已知消息身份。
const maxUsageMessageIDs = 128

// addUsageOnce 只在消息身份首次出现时累计用量，返回是否计入。调用方必须在
// 消息身份缺失时记录覆盖缺口，而不是累计一个无法去重的数值。
func (s *sessionStore) addUsageOnce(sessionID, messageID string, tokens int64, costUSD float64, now time.Time) bool {
	if messageID == "" {
		return false
	}
	state := s.ensure(sessionID, now)
	for _, seen := range state.UsageMessageIDs {
		if seen == messageID {
			return false
		}
	}
	state.UsageMessageIDs = append(state.UsageMessageIDs, messageID)
	if len(state.UsageMessageIDs) > maxUsageMessageIDs {
		state.UsageMessageIDs = state.UsageMessageIDs[len(state.UsageMessageIDs)-maxUsageMessageIDs:]
	}
	state.UsageObserved = true
	state.UsageTokens += tokens
	state.UsageCostUSD += costUSD
	return true
}

// observeEvent 记录一次事件并返回最近 60 秒（含本次）的事件数。
func (s *sessionStore) observeEvent(sessionID string, now time.Time) int {
	state := s.ensure(sessionID, now)
	cutoff := now.Add(-eventWindow).UnixNano()
	kept := state.EventTimes[:0]
	for _, ts := range state.EventTimes {
		if ts > cutoff {
			kept = append(kept, ts)
		}
	}
	kept = append(kept, now.UnixNano())
	if len(kept) > maxEventSamples {
		kept = kept[len(kept)-maxEventSamples:]
	}
	state.EventTimes = kept
	return len(kept)
}

// activeWithin 判断时间戳是否在 TTL 内；0 表示未设置。
func activeWithin(timestamp int64, now time.Time, ttl time.Duration) bool {
	if timestamp <= 0 {
		return false
	}
	return now.Sub(time.Unix(0, timestamp)) <= ttl
}

// save 原子写回状态文件（临时文件 + rename）。超过 maxSessionStates 时按
// last_seen 淘汰最旧会话；过期污点与事件窗口外的样本一并清理，保持文件有界。
func (s *sessionStore) save(now time.Time) error {
	if !s.dirty {
		return nil
	}
	s.prune(now)
	data, err := json.Marshal(sessionStateFile{Sessions: s.sessions})
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, ".rulepack-session-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, s.path)
}

// prune 清理过期时间戳并把会话数限制在 maxSessionStates。
func (s *sessionStore) prune(now time.Time) {
	eventCutoff := now.Add(-eventWindow).UnixNano()
	taintCutoff := now.Add(-maxTaintRetention).UnixNano()
	for id, state := range s.sessions {
		if state.SecretAccessAt > 0 && state.SecretAccessAt < taintCutoff {
			state.SecretAccessAt = 0
		}
		if state.UntrustedAt > 0 && state.UntrustedAt < taintCutoff {
			state.UntrustedAt = 0
		}
		if state.ReadonlyIntentAt > 0 && state.ReadonlyIntentAt < taintCutoff {
			state.ReadonlyIntentAt = 0
		}
		kept := state.EventTimes[:0]
		for _, ts := range state.EventTimes {
			if ts > eventCutoff {
				kept = append(kept, ts)
			}
		}
		state.EventTimes = kept
		if state.SecretAccessAt == 0 && state.UntrustedAt == 0 && state.ReadonlyIntentAt == 0 &&
			len(state.DelegationSeen) == 0 && !state.UsageObserved &&
			len(state.EventTimes) == 0 && now.Sub(time.Unix(0, state.LastSeen)) > maxTaintRetention {
			delete(s.sessions, id)
		}
	}
	if len(s.sessions) <= maxSessionStates {
		return
	}
	ids := make([]string, 0, len(s.sessions))
	for id := range s.sessions {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		return s.sessions[ids[i]].LastSeen < s.sessions[ids[j]].LastSeen
	})
	for _, id := range ids[:len(ids)-maxSessionStates] {
		delete(s.sessions, id)
	}
}

// sessionState 返回会话状态副本，供检测器读取而不持有指针。
func (s *sessionStore) state(sessionID string) sessionState {
	if state, ok := s.sessions[sessionID]; ok && state != nil {
		copied := *state
		copied.EventTimes = append([]int64(nil), state.EventTimes...)
		copied.DelegationSeen = append([]delegationEdge(nil), state.DelegationSeen...)
		return copied
	}
	return sessionState{}
}
