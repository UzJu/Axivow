//go:build linux

package linux

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

func TestWatchLimitExceeded(t *testing.T) {
	if watchLimitExceeded(4095, 4096) {
		t.Fatal("未达上限不应报告")
	}
	if !watchLimitExceeded(4096, 4096) {
		t.Fatal("达到上限应报告")
	}
	if !watchLimitExceeded(5000, 4096) {
		t.Fatal("超过上限应报告")
	}
}

func TestAddDirReportsWatchLimit(t *testing.T) {
	w := &inotifyWatcher{fd: -1, watches: make(map[int32]string, maxWatches)}
	for i := 0; i < maxWatches; i++ {
		w.watches[int32(i)] = "/tmp/ignored"
	}
	if err := w.addDir("/tmp/new-dir"); !errors.Is(err, errWatchLimit) {
		t.Fatalf("达到 maxWatches 时应返回 errWatchLimit，实际 %v", err)
	}
}

func TestReportWatchGapThrottlesButKeepsCount(t *testing.T) {
	var reports []platform.CoverageReport
	w := &inotifyWatcher{onCoverage: func(r platform.CoverageReport) { reports = append(reports, r) }}
	now := time.Now().UTC()
	w.reportWatchGap(now, errWatchLimit)
	if len(reports) != 1 {
		t.Fatalf("首次缺口应立即上报，实际 %d 次", len(reports))
	}
	reason := reports[0].Fields[0].Reason
	if !strings.Contains(reason, "1 个新目录未覆盖") || reports[0].Fields[0].State != platform.CoverageNotObserved {
		t.Fatalf("缺口内容不符: %+v", reports[0])
	}
	// 节流窗口内继续累计，不立即上报。
	w.reportWatchGap(now.Add(100*time.Millisecond), errors.New("no space"))
	if len(reports) != 1 {
		t.Fatalf("节流窗口内不应重复上报，实际 %d 次", len(reports))
	}
	// 越过窗口后一次性上报累计数量。
	w.reportWatchGap(now.Add(2*coverageReportInterval), nil)
	if len(reports) != 2 {
		t.Fatalf("越过节流窗口应上报，实际 %d 次", len(reports))
	}
	if got := reports[1].Fields[0].Reason; !strings.Contains(got, "2 个新目录未覆盖") {
		t.Fatalf("累计计数不符: %q", got)
	}
}
