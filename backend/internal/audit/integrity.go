// AuditIntegrityWorker 定期验证各组织审计链的最近一段。完整性状态只保存在
// 进程内存中：进程重启后从 unknown 开始，不伪造历史结论。它只表达“最近
// 一次巡检结果”，不等于外部 WORM 锚定，也不能证明数据库超级用户无法重写
// 整条链。

package audit

import (
	"sync"
	"time"
)

// IntegrityState 是巡检状态。
type IntegrityState string

const (
	// IntegrityUnknown 表示本进程尚未完成一次巡检（包括刚重启）。
	IntegrityUnknown IntegrityState = "unknown"
	// IntegrityOK 表示最近一次巡检中所有组织均通过。
	IntegrityOK IntegrityState = "ok"
	// IntegrityFailed 表示最近一次巡检至少有一个组织失败或巡检本身失败。
	IntegrityFailed IntegrityState = "failed"
)

// IntegrityNote 说明状态的重置语义，响应中随状态一起返回。
const IntegrityNote = "进程重启后状态重置为 unknown，不保留历史；仅表示本进程最近一次巡检结果"

// IntegrityFailure 是单个组织（或巡检本身）的失败信息。OrganizationID 为
// 空表示巡检无法列出组织。
type IntegrityFailure struct {
	OrganizationID string `json:"organization_id,omitempty"`
	Seq            int64  `json:"seq,omitempty"`
	Reason         string `json:"reason"`
}

// IntegrityStatus 是对外暴露的巡检状态。LastCheckedAt 与 LastOK 在未知
// 状态下为 null；failure_* 只来自最近一次巡检的首个失败。
type IntegrityStatus struct {
	State                 IntegrityState `json:"state"`
	LastCheckedAt         *time.Time     `json:"last_checked_at"`
	LastOK                *bool          `json:"last_ok"`
	Organizations         int            `json:"organizations"`
	FailedOrganizations   int            `json:"failed_organizations"`
	CheckedEntries        int64          `json:"checked_entries"`
	FailureSeq            int64          `json:"failure_seq,omitempty"`
	FailureReason         string         `json:"failure_reason,omitempty"`
	FailureOrganizationID string         `json:"failure_organization_id,omitempty"`
	Note                  string         `json:"note"`
}

// IntegrityReporter 由 HTTP 层消费；IntegrityMonitor 是默认实现。
type IntegrityReporter interface {
	IntegrityStatus() IntegrityStatus
}

// IntegrityMonitor 是并发安全的巡检状态。零值可用，但 NewIntegrityMonitor
// 会显式把状态初始化为 unknown。
type IntegrityMonitor struct {
	mu     sync.RWMutex
	status IntegrityStatus
}

// NewIntegrityMonitor 返回初始状态为 unknown 的监控器。
func NewIntegrityMonitor() *IntegrityMonitor {
	return &IntegrityMonitor{status: IntegrityStatus{State: IntegrityUnknown, Note: IntegrityNote}}
}

// IntegrityStatus 返回状态快照。指针字段被复制，调用方修改返回值不会影响
// 监控器内部状态。
func (m *IntegrityMonitor) IntegrityStatus() IntegrityStatus {
	if m == nil {
		return IntegrityStatus{State: IntegrityUnknown, Note: IntegrityNote}
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	status := m.status
	if status.State == "" {
		status.State = IntegrityUnknown
		status.Note = IntegrityNote
	}
	if status.LastCheckedAt != nil {
		at := *status.LastCheckedAt
		status.LastCheckedAt = &at
	}
	if status.LastOK != nil {
		ok := *status.LastOK
		status.LastOK = &ok
	}
	return status
}

// RecordCheck 记录一次完整巡检结果。failures 为空表示全部通过；非空表示
// 失败，首个失败会写入 failure_seq/failure_reason。FailedOrganizations 只
// 统计有组织 ID 的唯一失败组织，巡检级失败不计数。
func (m *IntegrityMonitor) RecordCheck(at time.Time, organizations int, checkedEntries int64, failures []IntegrityFailure) {
	if m == nil {
		return
	}
	at = at.UTC()
	ok := len(failures) == 0
	status := IntegrityStatus{
		State:          IntegrityUnknown,
		LastCheckedAt:  &at,
		LastOK:         &ok,
		Organizations:  organizations,
		CheckedEntries: checkedEntries,
		Note:           IntegrityNote,
	}
	if ok {
		status.State = IntegrityOK
	} else {
		status.State = IntegrityFailed
		seen := map[string]struct{}{}
		for _, failure := range failures {
			if failure.OrganizationID != "" {
				seen[failure.OrganizationID] = struct{}{}
			}
		}
		status.FailedOrganizations = len(seen)
		first := failures[0]
		status.FailureSeq = first.Seq
		status.FailureReason = first.Reason
		status.FailureOrganizationID = first.OrganizationID
	}
	m.mu.Lock()
	m.status = status
	m.mu.Unlock()
}
