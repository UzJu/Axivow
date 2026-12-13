package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// hasCoverage 判断事件是否声明了指定字段缺口。
func hasCoverage(ev *agentv1.RuntimeEvent, path, reason string) bool {
	for _, c := range ev.GetFieldCoverage() {
		if c.GetFieldPath() == path && c.GetReason() == reason {
			return true
		}
	}
	return false
}

// TestToProtoEventNormalizesInvalidObservedAt 断言缺失/越界的观察时间改用接收
// 时间并声明覆盖缺口，避免后端会话起点被拖到异常值。
func TestToProtoEventNormalizesInvalidObservedAt(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	floor := time.Date(1999, 12, 31, 0, 0, 0, 0, time.UTC)
	future := time.Now().Add(24 * time.Hour)
	for _, observed := range []time.Time{{}, floor, future} {
		ev := a.toProtoEvent(agentruntime.EventRecord{
			EventID: "evt-time", NativeEventName: "PreToolUse", AgentProduct: "codex",
			ObservedAt: observed,
		})
		if got := time.Unix(0, ev.ObservedAtUnixNano); time.Since(got) > time.Minute {
			t.Fatalf("异常观察时间未被替换: %v", got)
		}
		if !hasCoverage(ev, "observed_at", "observed_at_replaced") {
			t.Fatalf("未声明 observed_at 覆盖缺口: %+v", ev.GetFieldCoverage())
		}
	}
	valid := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-ok", NativeEventName: "PreToolUse", AgentProduct: "codex", ObservedAt: valid,
	})
	if ev.ObservedAtUnixNano != valid.UnixNano() {
		t.Fatalf("合法观察时间被改写: %d", ev.ObservedAtUnixNano)
	}
	if hasCoverage(ev, "observed_at", "observed_at_replaced") {
		t.Fatal("合法观察时间不应声明缺口")
	}
}

// TestToProtoEventGeneratesStableIDForMissingEventID 断言 event_id 缺失时生成
// 基于内容的稳定 ID（重放可去重），并声明缺口。
func TestToProtoEventGeneratesStableIDForMissingEventID(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	rec := agentruntime.EventRecord{
		NativeEventName: "PreToolUse", AgentProduct: "codex",
		ObservedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
	first := a.toProtoEvent(rec)
	second := a.toProtoEvent(rec)
	if first.EventId == "" || first.EventId != second.EventId {
		t.Fatalf("缺失 event_id 未生成稳定 ID: %q vs %q", first.EventId, second.EventId)
	}
	if !hasCoverage(first, "event_id", "event_id_missing") {
		t.Fatalf("未声明 event_id 覆盖缺口: %+v", first.GetFieldCoverage())
	}
	kept := a.toProtoEvent(agentruntime.EventRecord{EventID: "evt-keep", NativeEventName: "x"})
	if kept.EventId != "evt-keep" {
		t.Fatalf("已有 event_id 被改写: %q", kept.EventId)
	}
}

// TestSpoolGapEventHidesPlainPath 断言读取拒绝/回收阻塞缺口只带路径哈希。
func TestSpoolGapEventHidesPlainPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	ev := spoolGapEvent(path, "spool_reclaim_blocked", true)
	if ev == nil {
		t.Fatal("应生成覆盖缺口事件")
	}
	fields := ev.NormalizedFields.AsMap()
	if fields["reason"] != "spool_reclaim_blocked" {
		t.Fatalf("reason=%v", fields["reason"])
	}
	if _, ok := fields["path_hash"]; !ok {
		t.Fatal("缺少 path_hash")
	}
	if _, ok := fields["path"]; ok {
		t.Fatal("不得包含明文路径")
	}
	if ev.OsUserId == "" {
		t.Fatal("用户级 spool 缺口应携带 OS 用户，供后端归属会话")
	}
	machine := spoolGapEvent(filepath.Join(t.TempDir(), "events.jsonl"), "spool_reclaim_blocked", false)
	if machine == nil || machine.OsUserId != "" {
		t.Fatalf("机器级缺口不得带 OS 用户: %+v", machine)
	}
}

// TestToProtoEventMapsNativeIDs 断言 spool 记录里的原生产品 ID 会映射到
// RuntimeEvent 的 native_agent_id / native_tool_id / native_schema_version，
// 不在 proto 转换中丢失。
func TestToProtoEventMapsNativeIDs(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:             "evt-1",
		NativeEventName:     "PreToolUse",
		AgentProduct:        "codex",
		AdapterVersion:      "0.1.0",
		Surface:             "cli",
		NativeSessionID:     "sess-1",
		SessionSource:       "native",
		NativeAgentID:       "agent-1",
		NativeToolID:        "call-1",
		NativeSchemaVersion: "schema-1",
		Fields:              map[string]any{"tool_name": "Bash"},
	})
	if ev.NativeAgentId != "agent-1" || ev.NativeToolId != "call-1" {
		t.Fatalf("native agent/tool id = %q/%q", ev.NativeAgentId, ev.NativeToolId)
	}
	if ev.NativeSchemaVersion != "schema-1" {
		t.Fatalf("native schema version = %q", ev.NativeSchemaVersion)
	}
	if ev.NativeSessionId != "sess-1" || ev.SessionIdSource != "native" {
		t.Fatalf("session = %q/%q", ev.NativeSessionId, ev.SessionIdSource)
	}
	if ev.AgentProduct != "codex" {
		t.Fatalf("agent product = %q", ev.AgentProduct)
	}
}

// TestTaskStartCreatesRun 断言 Cline 的 TaskStart 开启新 run：同一会话后续事件
// 复用该 run，新的 TaskStart 再开新 run；TaskComplete 不自行新建 run。
func TestTaskStartCreatesRun(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	start := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-start", NativeEventName: "TaskStart",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if start.SessionRunId == "" {
		t.Fatal("TaskStart 必须创建 run")
	}
	next := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-next", NativeEventName: "PreToolUse",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if next.SessionRunId != start.SessionRunId {
		t.Fatalf("同一会话应复用 run：%q != %q", next.SessionRunId, start.SessionRunId)
	}
	restart := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-restart", NativeEventName: "TaskStart",
		AgentProduct: "cline", NativeSessionID: "task-1", SessionSource: "native",
	})
	if restart.SessionRunId == start.SessionRunId {
		t.Fatal("新的 TaskStart 必须开启新 run")
	}
	complete := a.toProtoEvent(agentruntime.EventRecord{
		EventID: "evt-complete", NativeEventName: "TaskComplete",
		AgentProduct: "cline", NativeSessionID: "task-2", SessionSource: "native",
	})
	if complete.SessionRunId != "" {
		t.Fatalf("TaskComplete 不应自行新建 run: %q", complete.SessionRunId)
	}
}

// TestToProtoEventLeavesUnknownNativeIDsEmpty 断言产品未提供的原生 ID 保持为空，
// 不伪造值。
func TestToProtoEventLeavesUnknownNativeIDsEmpty(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	ev := a.toProtoEvent(agentruntime.EventRecord{
		EventID:         "evt-2",
		NativeEventName: "SessionStart",
		AgentProduct:    "codex",
		Surface:         "cli",
	})
	if ev.NativeAgentId != "" || ev.NativeToolId != "" || ev.NativeSchemaVersion != "" {
		t.Fatalf("未提供的 native id 应为空: %q/%q/%q",
			ev.NativeAgentId, ev.NativeToolId, ev.NativeSchemaVersion)
	}
}

// TestEventReadGapEventClassifiesReasons 断言读取阶段的每一类丢弃都会生成
// AxivowCoverageGap，且 reason 与计数一致；空统计不产生事件。
func TestEventReadGapEventClassifiesReasons(t *testing.T) {
	cases := []struct {
		name  string
		stats agentruntime.EventReadStats
		want  string
	}{
		{"window", agentruntime.EventReadStats{WindowSkippedBytes: 4096}, "event_file_read_window_skipped"},
		{"oversize", agentruntime.EventReadStats{OversizeLines: 1, OversizeBytes: 2048}, "event_file_oversize_line"},
		{"malformed", agentruntime.EventReadStats{MalformedLines: 2, MalformedBytes: 40}, "event_file_malformed_line"},
		{"stale", agentruntime.EventReadStats{StalePartialBytes: 17}, "event_file_stale_partial"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := eventReadGapEvent(filepath.Join(t.TempDir(), "events.jsonl"), tc.stats, true)
			if ev == nil {
				t.Fatal("非空缺口统计必须生成覆盖缺口事件")
			}
			if ev.NativeEventName != "AxivowCoverageGap" {
				t.Fatalf("native_event_name = %q", ev.NativeEventName)
			}
			fields := ev.NormalizedFields.AsMap()
			if fields["reason"] != tc.want {
				t.Fatalf("reason = %v，期望 %s", fields["reason"], tc.want)
			}
			if got, _ := fields["bytes_skipped"].(float64); int64(got) != tc.stats.SkippedBytes() {
				t.Fatalf("bytes_skipped = %v，期望 %d", fields["bytes_skipped"], tc.stats.SkippedBytes())
			}
			if _, ok := fields["path_hash"]; !ok {
				t.Fatal("缺口事件应带 path_hash 而不是明文路径")
			}
			if _, ok := fields["path"]; ok {
				t.Fatal("缺口事件不得包含明文路径")
			}
		})
	}
	if ev := eventReadGapEvent("x", agentruntime.EventReadStats{}, true); ev != nil {
		t.Fatal("空统计不应产生缺口事件")
	}
}

// TestCursorForPathFollowsRotatedSegment 断言活动段轮转为 .1 后，守护进程
// 沿用同一 inode 的已读偏移，不再把整段重新读取/上传。
func TestCursorForPathFollowsRotatedSegment(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "events.jsonl")
	rec := agentruntime.EventRecord{
		EventID: "e1", NativeEventName: "PreToolUse",
		ObservedAt: time.Now().UTC(),
	}
	if err := agentruntime.AppendEventRecord(base, rec); err != nil {
		t.Fatal(err)
	}
	batch, err := agentruntime.ReadEventBatch(base, agentruntime.EventCursor{}, 0)
	if err != nil || batch == nil || len(batch.Records) != 1 {
		t.Fatalf("初始读取 = %+v, %v", batch, err)
	}
	rotated := base + agentruntime.EventSegmentSuffix
	if err := os.Rename(base, rotated); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(base, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cursors := map[string]agentruntime.EventCursor{base: batch.Cursor()}
	got := cursorForPath(cursors, rotated)
	info, err := os.Stat(rotated)
	if err != nil {
		t.Fatal(err)
	}
	if !got.SameFile(info) {
		t.Fatal("游标未迁移到轮转段")
	}
	if got.Offset() != batch.Cursor().Offset() {
		t.Fatalf("迁移偏移 = %d，期望 %d", got.Offset(), batch.Cursor().Offset())
	}
	next, err := agentruntime.ReadEventBatch(rotated, got, 0)
	if err != nil || next == nil {
		t.Fatalf("读取轮转段 = %+v, %v", next, err)
	}
	if len(next.Records) != 0 {
		t.Fatalf("轮转段被重复读取 %d 条", len(next.Records))
	}
}

// TestToProtoEventCarriesVerifiedLaunchImage 断言已验证的 Claude 进程镜像与
// 版本来源随事件上报：后端安装版本证据按 _axivow_claude_launch_image 与
// _axivow_product_version_source 两个 normalized 字段聚合，缺失会让证据链断掉。
func TestToProtoEventCarriesVerifiedLaunchImage(t *testing.T) {
	a := &App{installationID: "inst-1", runByID: map[string]string{}}
	observed := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	rec := agentruntime.EventRecord{
		EventID: "evt-launch", NativeEventName: "SessionStart", AgentProduct: "claude-code",
		ObservedAt: observed, VersionSource: "claude-hook-tool-transcript",
		LaunchImage: &agentruntime.LaunchImage{
			InstanceID: "claude-launch-abc", Path: "/opt/claude/versions/2.1.337/2.1.337",
			Source: "claude-linux-proc-exe", ObservedAt: observed, ReleaseHint: "2.1.337",
			SHA256: "deadbeef", Size: 123,
		},
	}
	fields := a.toProtoEvent(rec).GetNormalizedFields().AsMap()
	launch, ok := fields["_axivow_claude_launch_image"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 _axivow_claude_launch_image: %+v", fields)
	}
	if launch["instance_id"] != "claude-launch-abc" || launch["release_hint"] != "2.1.337" || launch["sha256"] != "deadbeef" {
		t.Fatalf("进程镜像元数据不完整: %+v", launch)
	}
	if fields["_axivow_product_version_source"] != "claude-hook-tool-transcript" {
		t.Fatalf("缺少 _axivow_product_version_source: %+v", fields)
	}

	// 未经验证的来源或非 Claude 产品不得携带镜像证据。
	for _, bad := range []agentruntime.EventRecord{
		{EventID: "evt-x", NativeEventName: "SessionStart", AgentProduct: "claude-code", ObservedAt: observed,
			LaunchImage: &agentruntime.LaunchImage{InstanceID: "x", Path: "/x", Source: "spoofed", ObservedAt: observed}},
		{EventID: "evt-y", NativeEventName: "SessionStart", AgentProduct: "codex", ObservedAt: observed,
			LaunchImage: &agentruntime.LaunchImage{InstanceID: "y", Path: "/y", Source: "claude-linux-proc-exe", ObservedAt: observed}},
	} {
		got := a.toProtoEvent(bad).GetNormalizedFields().AsMap()
		if _, exists := got["_axivow_claude_launch_image"]; exists {
			t.Fatalf("不应上报进程镜像: %+v", got)
		}
	}
}
