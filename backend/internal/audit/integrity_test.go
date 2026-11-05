package audit

import (
	"testing"
	"time"
)

func TestIntegrityMonitorStartsUnknownAfterRestart(t *testing.T) {
	monitor := NewIntegrityMonitor()
	status := monitor.IntegrityStatus()
	if status.State != IntegrityUnknown {
		t.Fatalf("初始 state = %q，期望 unknown", status.State)
	}
	if status.LastCheckedAt != nil || status.LastOK != nil {
		t.Fatalf("unknown 不应伪造历史: %#v", status)
	}
	if status.Organizations != 0 || status.FailureSeq != 0 || status.FailureReason != "" {
		t.Fatalf("unknown 计数应为空: %#v", status)
	}
}

func TestIntegrityMonitorRecordsSuccess(t *testing.T) {
	monitor := NewIntegrityMonitor()
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	monitor.RecordCheck(at, 2, 6, nil)

	status := monitor.IntegrityStatus()
	if status.State != IntegrityOK || status.LastOK == nil || !*status.LastOK {
		t.Fatalf("成功状态 = %#v", status)
	}
	if status.LastCheckedAt == nil || !status.LastCheckedAt.Equal(at) {
		t.Fatalf("last_checked_at = %v", status.LastCheckedAt)
	}
	if status.Organizations != 2 || status.CheckedEntries != 6 || status.FailedOrganizations != 0 {
		t.Fatalf("成功计数 = %#v", status)
	}
}

func TestIntegrityMonitorRecordsFirstFailure(t *testing.T) {
	monitor := NewIntegrityMonitor()
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	monitor.RecordCheck(at, 3, 12, []IntegrityFailure{
		{OrganizationID: "org-a", Seq: 41, Reason: VerifyReasonHashMismatch},
		{OrganizationID: "org-b", Seq: 9, Reason: VerifyReasonSeqGap},
		{OrganizationID: "org-a", Seq: 42, Reason: VerifyReasonSeqGap},
	})

	status := monitor.IntegrityStatus()
	if status.State != IntegrityFailed || status.LastOK == nil || *status.LastOK {
		t.Fatalf("失败状态 = %#v", status)
	}
	if status.FailureSeq != 41 || status.FailureReason != VerifyReasonHashMismatch ||
		status.FailureOrganizationID != "org-a" {
		t.Fatalf("首个失败 = %#v", status)
	}
	if status.FailedOrganizations != 2 {
		t.Fatalf("failed_organizations = %d，期望 2（去重）", status.FailedOrganizations)
	}

	// A later clean sweep must clear the previous failure details.
	monitor.RecordCheck(at.Add(time.Minute), 3, 0, nil)
	status = monitor.IntegrityStatus()
	if status.State != IntegrityOK || status.FailureSeq != 0 || status.FailureReason != "" {
		t.Fatalf("成功巡检后仍保留旧失败: %#v", status)
	}
}

func TestIntegrityStatusIsACopy(t *testing.T) {
	monitor := NewIntegrityMonitor()
	at := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	monitor.RecordCheck(at, 1, 1, nil)
	status := monitor.IntegrityStatus()
	*status.LastOK = false
	*status.LastCheckedAt = at.Add(time.Hour)

	again := monitor.IntegrityStatus()
	if !*again.LastOK || !again.LastCheckedAt.Equal(at) {
		t.Fatalf("返回值修改影响了内部状态: %#v", again)
	}
}
