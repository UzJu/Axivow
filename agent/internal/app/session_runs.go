package app

import agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"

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
		instance = a.installationID
	}
	key := rec.AgentProduct + "\x00" + osUser + "\x00" + instance + "\x00" + rec.NativeSessionID

	a.runMu.Lock()
	defer a.runMu.Unlock()
	if opensRun(rec.NativeEventName) {
		a.runByID[key] = "run-" + newRunID()
	}
	return a.runByID[key]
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
