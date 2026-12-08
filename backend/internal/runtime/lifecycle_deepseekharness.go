package runtime

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// DeepSeek Harness 生命周期事件名。语义来自上游 Session/Agent 事件签名，
// 见 docs/architecture/deepseek-harness-session-observability.md §3.2。
const (
	HarnessAgentCreated    = "agent/created"
	HarnessAgentDisposed   = "agent/disposed"
	HarnessAgentStatus     = "agent/status"
	HarnessSessionCreated  = "session/created"
	HarnessSessionDisposed = "session/disposed"

	// harnessRunEndAgentDisposed / harnessRunEndStoreDetached 是 run 结束的
	// 来源事实，写入 session_runs.reason；缺失结束不补造任何一个。
	harnessRunEndAgentDisposed = "agent_disposed"
	harnessRunEndStoreDetached = "store_detached"
	harnessRunEndPartial       = "partial"
)

// HarnessEventObservation 是生命周期投影的输入：只含关联与来源时间，
// 不读取消息正文。
type HarnessEventObservation struct {
	EventID         string
	NativeEventName string
	SessionRunID    string
	// SourceSeq 是插件运行实例内单调序号，用于同 run 内还原因果次序；
	// 0 表示来源未提供。
	SourceSeq  int64
	ObservedAt time.Time
	Normalized json.RawMessage
}

// HarnessRunProjection 是一个 run 的来源事实摘要。Active 表示尚未观察到
// 结束；结束先到、开始后到时仍保持 Ended。
type HarnessRunProjection struct {
	RunID         string
	Status        string // "active" / "ended"
	Reason        string
	StartedAt     time.Time
	EndedAt       *time.Time
	StartObserved bool
	EndObserved   bool
	Incomplete    bool
}

// HarnessSessionProjection 是从已去重事件推导的 Session 摘要。
type HarnessSessionProjection struct {
	Status      SessionStatus
	StartedAt   time.Time
	EndedAt     *time.Time
	LastEventAt time.Time
	// Cwd 取最近一次非空值；空值不覆盖已有工作区。
	Cwd  string
	Runs []HarnessRunProjection
	// LifecycleIncomplete 表示存在缺开始、未归属 run 或冲突的生命周期证据。
	LifecycleIncomplete bool
}

// ProjectHarnessLifecycle 依据来源事件重算 Session/run 状态。规则：
// idle/turn/step 不结束 run；结束先到不重开；重复开始不重开已结束 run；
// 旧 run 的迟到结束只更新旧 run；多个未闭合 run 不按时间猜测 superseded。
func ProjectHarnessLifecycle(observations []HarnessEventObservation) HarnessSessionProjection {
	projection := HarnessSessionProjection{Status: SessionActive}
	if len(observations) == 0 {
		return projection
	}
	ordered := append([]HarnessEventObservation(nil), observations...)
	sort.SliceStable(ordered, func(i, j int) bool {
		left, right := ordered[i], ordered[j]
		// 同 run 内以 source_seq 还原因果次序；毫秒时间相同或到达乱序时
		// 不再依赖随机 event_id。
		if left.SessionRunID != "" && left.SessionRunID == right.SessionRunID &&
			left.SourceSeq > 0 && right.SourceSeq > 0 && left.SourceSeq != right.SourceSeq {
			return left.SourceSeq < right.SourceSeq
		}
		if !left.ObservedAt.Equal(right.ObservedAt) {
			return left.ObservedAt.Before(right.ObservedAt)
		}
		return left.EventID < right.EventID
	})

	runs := map[string]*HarnessRunProjection{}
	var order []string
	run := func(id string) *HarnessRunProjection {
		if existing, ok := runs[id]; ok {
			return existing
		}
		r := &HarnessRunProjection{RunID: id, Status: "active", Incomplete: true}
		runs[id] = r
		order = append(order, id)
		return r
	}

	var cwdAt time.Time
	for _, observation := range ordered {
		if projection.StartedAt.IsZero() || observation.ObservedAt.Before(projection.StartedAt) {
			projection.StartedAt = observation.ObservedAt
		}
		if observation.ObservedAt.After(projection.LastEventAt) {
			projection.LastEventAt = observation.ObservedAt
		}
		if cwd := harnessCwd(observation.Normalized); cwd != "" && !observation.ObservedAt.Before(cwdAt) {
			projection.Cwd = cwd
			cwdAt = observation.ObservedAt
		}
		if harnessAmbiguousAgents(observation.Normalized) {
			projection.LifecycleIncomplete = true
		}
		runID := observation.SessionRunID
		switch observation.NativeEventName {
		case HarnessAgentCreated:
			if runID == "" {
				projection.LifecycleIncomplete = true
				continue
			}
			r := run(runID)
			r.StartObserved = true
			// 开始事实已到，先前由中间事件造成的 partial 缺口被解释掉。
			r.Incomplete = false
			if r.Reason == harnessRunEndPartial {
				r.Reason = ""
			}
			if r.StartedAt.IsZero() || observation.ObservedAt.Before(r.StartedAt) {
				r.StartedAt = observation.ObservedAt
			}
		case HarnessAgentDisposed:
			if runID == "" {
				projection.LifecycleIncomplete = true
				continue
			}
			endHarnessRun(run(runID), observation.ObservedAt, harnessRunEndAgentDisposed)
		case HarnessSessionDisposed:
			if runID == "" {
				// 无法归属到某个挂载上下文的释放事实：保留为缺口，
				// 不用它结束任何 run。
				projection.LifecycleIncomplete = true
				continue
			}
			endHarnessRun(run(runID), observation.ObservedAt, harnessRunEndStoreDetached)
		default:
			if runID == "" {
				if harnessLifecycleEvent(observation.NativeEventName) {
					projection.LifecycleIncomplete = true
				}
				continue
			}
			// 先看到中间事件说明缺失开始；partial run 不伪造 agent/created。
			r := run(runID)
			if r.StartedAt.IsZero() || observation.ObservedAt.Before(r.StartedAt) {
				r.StartedAt = observation.ObservedAt
			}
			if !r.StartObserved {
				r.Reason = harnessRunEndPartial
				if harnessStartNotObserved(observation.Normalized) {
					r.Incomplete = true
				}
			}
		}
	}

	for _, id := range order {
		r := runs[id]
		if r.StartedAt.IsZero() {
			r.StartedAt = projection.StartedAt
		}
		if r.EndObserved {
			r.Status = "ended"
		} else {
			// 未观察到结束表示结束未知，不等于生命周期证据缺失。
			r.Status = "active"
		}
		if !r.StartObserved {
			projection.LifecycleIncomplete = true
		}
		projection.Runs = append(projection.Runs, *r)
	}

	switch {
	case len(projection.Runs) == 0:
		// 只有点事件、没有 run 证据：会话可见，但结束未知。
		projection.Status = SessionActive
		projection.LifecycleIncomplete = true
	case harnessAllRunsEnded(projection.Runs) && !projection.LifecycleIncomplete:
		projection.Status = SessionEnded
		projection.EndedAt = harnessLatestEnd(projection.Runs)
	case harnessAllRunsEnded(projection.Runs):
		// 所有 run 都有结束事实，但仍有未归属的生命周期证据：保留
		// “结束未知”，不能显示成 ended。
		projection.Status = SessionActive
		projection.EndedAt = nil
	case len(projection.Runs) > 1:
		projection.Status = SessionResumed
	default:
		projection.Status = SessionActive
	}
	return projection
}

func endHarnessRun(r *HarnessRunProjection, at time.Time, reason string) {
	// 首个结束事实生效；重复或迟到的结束不改变已记录的结束时间。
	if r.EndObserved {
		return
	}
	r.EndObserved = true
	r.Status = "ended"
	if r.Reason == "" || r.Reason == harnessRunEndPartial {
		r.Reason = reason
	}
	end := at
	r.EndedAt = &end
}

func harnessAllRunsEnded(runs []HarnessRunProjection) bool {
	for _, r := range runs {
		if !r.EndObserved {
			return false
		}
	}
	return len(runs) > 0
}

func harnessLatestEnd(runs []HarnessRunProjection) *time.Time {
	var latest *time.Time
	for _, r := range runs {
		if r.EndedAt == nil {
			continue
		}
		if latest == nil || r.EndedAt.After(*latest) {
			value := *r.EndedAt
			latest = &value
		}
	}
	return latest
}

// harnessLifecycleEvent 报告该事件是否携带生命周期含义。普通会话内容
// （消息、turn、工具）不构成生命周期缺口。
func harnessLifecycleEvent(name string) bool {
	switch name {
	case HarnessAgentCreated, HarnessAgentDisposed, HarnessSessionCreated, HarnessSessionDisposed, HarnessAgentStatus:
		return true
	}
	return false
}

// harnessStartNotObserved 读取插件明确声明的“未观察到开始”；字段缺失表示
// 未声明，不等于完整，也不等于缺口。
func harnessStartNotObserved(normalized json.RawMessage) bool {
	var fields struct {
		StartObserved *bool `json:"start_observed"`
	}
	if len(normalized) == 0 || json.Unmarshal(normalized, &fields) != nil {
		return false
	}
	return fields.StartObserved != nil && !*fields.StartObserved
}

// harnessCwd 只接受已脱敏、非空的 cwd；空值不得覆盖已有值。
func harnessCwd(normalized json.RawMessage) string {
	var fields struct {
		Cwd string `json:"cwd"`
	}
	if len(normalized) == 0 || json.Unmarshal(normalized, &fields) != nil {
		return ""
	}
	return strings.TrimSpace(fields.Cwd)
}

// harnessAmbiguousAgents 报告一个 Session 同时存在多个未释放 Agent：此时不
// 猜归属，保留会话可见并标记缺口。
func harnessAmbiguousAgents(normalized json.RawMessage) bool {
	var fields struct {
		Ambiguous bool `json:"ambiguous_live_agents"`
	}
	if len(normalized) == 0 || json.Unmarshal(normalized, &fields) != nil {
		return false
	}
	return fields.Ambiguous
}
