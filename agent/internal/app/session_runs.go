package app

import (
	"sort"
	"strconv"
	"strings"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// defaultRunMapMaxEntries is used when runtime.run_map_max_entries is unset
// (for example in unit tests constructing a bare App).
const defaultRunMapMaxEntries = 4096

// runValueSeparator splits the stored run id from its last-seen timestamp.
// 运行身份映射在 app.go 中声明为 map[string]string；为了在不修改该文件的
// 前提下维持 LRU 所需的新鲜度，值里同时保存 lastSeen。读取方一律通过
// decodeRunValue 取出真正的 run id。
const runValueSeparator = "\x00"

func encodeRunValue(runID string, at time.Time) string {
	if at.IsZero() {
		return runID
	}
	return runID + runValueSeparator + strconv.FormatInt(at.UTC().UnixNano(), 10)
}

func decodeRunValue(value string) (string, time.Time) {
	idx := strings.Index(value, runValueSeparator)
	if idx < 0 {
		// 旧值或测试直接写入的纯 run id：时间未知，淘汰时按最旧处理。
		return value, time.Time{}
	}
	nanos, err := strconv.ParseInt(value[idx+len(runValueSeparator):], 10, 64)
	if err != nil {
		return value[:idx], time.Time{}
	}
	return value[:idx], time.Unix(0, nanos).UTC()
}

// currentRun 返回事件应携带的 run 身份。来源显式给出 SessionRunID 时永远
// 优先，绝不被通用回退覆盖；只有旧产品（Claude/Codex/Cline 等）才用
// SessionStart/PreCompact/TaskStart 规则推断 run。
//
// 回退键包含产品、OS 用户、实例与原生 Session ID：两个产品或两个实例
// 恰好使用相同 Session ID 时不得共享 run。
func (a *App) currentRun(rec agentruntime.EventRecord) string {
	if rec.SessionRunID != "" {
		return rec.SessionRunID
	}
	if rec.NativeSessionID == "" {
		return ""
	}
	osUser := rec.OSUserID
	if osUser == "" {
		osUser = agentruntime.OSUserID()
	}
	instance := rec.AgentInstanceID
	if instance == "" {
		instance = a.currentInstallationID()
	}
	key := rec.AgentProduct + "\x00" + osUser + "\x00" + instance + "\x00" + rec.NativeSessionID

	legacyKey := key
	if rec.AgentProduct == "claude-code" && rec.LaunchImage != nil && rec.LaunchImage.InstanceID != "" {
		key += "\x00" + rec.LaunchImage.InstanceID
	}

	a.runMu.Lock()
	defer a.runMu.Unlock()
	if a.runByID == nil {
		a.runByID = map[string]string{}
	}
	now := time.Now().UTC()
	if opensRun(rec.NativeEventName) {
		value := encodeRunValue("run-"+newRunID(), now)
		a.runByID[key] = value
		a.runByID[legacyKey] = value
	} else if value, ok := a.runByID[key]; ok {
		// 刷新 lastSeen，让 LRU 淘汰真正最久未出现的会话。
		runID, _ := decodeRunValue(value)
		a.runByID[key] = encodeRunValue(runID, now)
	}
	a.pruneRunMapLocked(now)
	runID, _ := decodeRunValue(a.runByID[key])
	return runID
}

// pruneRunMap bounds runByID to runtime.run_map_max_entries. It is also called
// by the maintenance loop.
func (a *App) pruneRunMap(now time.Time) {
	a.runMu.Lock()
	defer a.runMu.Unlock()
	a.pruneRunMapLocked(now)
}

// pruneRunMapLocked evicts the least recently seen entries when the map grows
// past its limit. Caller must hold runMu.
func (a *App) pruneRunMapLocked(now time.Time) {
	max := a.config.Runtime.RunMapMaxEntries
	if max <= 0 {
		max = defaultRunMapMaxEntries
	}
	if len(a.runByID) <= max {
		return
	}
	type ranked struct {
		key string
		at  time.Time
	}
	items := make([]ranked, 0, len(a.runByID))
	for key, value := range a.runByID {
		_, at := decodeRunValue(value)
		items = append(items, ranked{key: key, at: at})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].at.Equal(items[j].at) {
			return items[i].key < items[j].key
		}
		return items[i].at.Before(items[j].at)
	})
	// 一次淘汰到 90%，避免每条事件都做全表排序。
	target := max - max/10
	if target < 1 {
		target = 1
	}
	for _, it := range items[:len(items)-target] {
		delete(a.runByID, it.key)
	}
}

// opensRun 只有旧产品的“新 run 开始”事件才开启新 run。idle、turn/end、
// step/end 以及 Harness 的任何事件都不走这里。
func opensRun(eventName string) bool {
	switch eventName {
	case "SessionStart", "PreCompact", "TaskStart":
		return true
	}
	return false
}
