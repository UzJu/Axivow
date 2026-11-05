package memory

import (
	"testing"
	"time"
)

func TestBuildDigestSortsAndLimitsFacets(t *testing.T) {
	first := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	last := first.Add(time.Hour)
	digest := BuildDigest(DigestInput{
		EventCount:  9,
		ByEventKind: []Facet{{Value: "tool", Count: 5}, {Value: "prompt", Count: 4}},
		ByTool:      []Facet{{Value: "Bash", Count: 3}, {Value: "Read", Count: 3}},
		Paths: []Facet{
			{Value: "/a", Count: 1}, {Value: "/b", Count: 4}, {Value: "/c", Count: 2},
			{Value: "/d", Count: 2}, {Value: "/e", Count: 1}, {Value: "/f", Count: 1},
		},
		URLHosts:        []Facet{{Value: "example.com", Count: 2}},
		KeyCounts:       map[Kind]int64{KindDeny: 1, KindSensitive: 2, KindHighRisk: 0, KindToolError: 3},
		FirstObservedAt: &first,
		LastObservedAt:  &last,
	})
	if digest.EventCount != 9 || digest.DenyCount != 1 || digest.SensitiveCount != 2 || digest.ToolErrorCount != 3 {
		t.Fatalf("digest counts = %+v", digest)
	}
	if len(digest.TopPaths) != 5 {
		t.Fatalf("top paths len = %d，期望 5", len(digest.TopPaths))
	}
	if digest.TopPaths[0].Value != "/b" || digest.TopPaths[1].Value != "/c" || digest.TopPaths[2].Value != "/d" {
		t.Fatalf("paths 排序错误: %+v", digest.TopPaths)
	}
	if digest.FirstObservedAt == nil || digest.LastObservedAt == nil {
		t.Fatalf("时间范围缺失: %+v", digest)
	}
}

func TestBuildSnapshotEmptyArraysAndP0Summary(t *testing.T) {
	snapshot := BuildSnapshot(SnapshotInput{
		SessionID: "session-1",
		HasState:  true,
		State: State{
			Status:            StatusReady,
			TotalEventCount:   3,
			CoveredEventCount: 2,
			DegradedReasons:   []string{"normalized_fields_unparsable"},
		},
		Now: time.Now(),
	})
	if snapshot.Coverage.SummaryAvailable {
		t.Fatal("P0 不应声称有摘要")
	}
	if snapshot.Coverage.SummarySource != "none" {
		t.Fatalf("summary_source = %q", snapshot.Coverage.SummarySource)
	}
	if snapshot.Keys == nil || snapshot.Recent == nil {
		t.Fatal("keys/recent 必须是非 nil 空数组")
	}
	if snapshot.Digest.ByTool == nil || snapshot.Digest.TopPaths == nil || snapshot.Digest.TopURLHosts == nil {
		t.Fatal("digest 数组必须是非 nil")
	}
	if snapshot.Coverage.EventsTotal != 3 || snapshot.Coverage.EventsSelected != 2 {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
	if len(snapshot.Coverage.MissingFields) != 1 {
		t.Fatalf("missing_fields = %+v", snapshot.Coverage.MissingFields)
	}
}

func TestBuildSnapshotPendingWithoutState(t *testing.T) {
	snapshot := BuildSnapshot(SnapshotInput{SessionID: "session-2", Now: time.Now()})
	if snapshot.Status != StatusPending {
		t.Fatalf("status = %q", snapshot.Status)
	}
	if snapshot.Coverage.EventsTotal != 0 || snapshot.Coverage.EventsPurged {
		t.Fatalf("coverage = %+v", snapshot.Coverage)
	}
}
