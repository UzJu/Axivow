package app

import (
	"crypto/rand"
	"encoding/hex"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// spoolGapWindow 限频同一路径的读取拒绝/回收阻塞覆盖缺口与日志。
const spoolGapWindow = 5 * time.Minute

// reportSpoolGap 对同一路径限频记录日志并上报一次覆盖缺口，然后跳过该文件。
func (a *App) reportSpoolGap(client *transport.Client, seen map[string]time.Time, path, reason string, attributeOwner bool, cause error) {
	now := time.Now()
	if last, ok := seen[path]; ok && now.Sub(last) < spoolGapWindow {
		return
	}
	seen[path] = now
	a.logger.Warn("事件缓冲被拒绝或不可回收，已跳过并上报覆盖缺口",
		"path", path, "reason", reason, "error", cause)
	if ev := spoolGapEvent(path, reason, attributeOwner); ev != nil {
		if err := client.Enqueue(ev); err != nil {
			a.logger.Warn("覆盖缺口入队失败", "reason", reason, "error", err)
		}
	}
}

// spoolGapEvent 构造读取拒绝/回收阻塞的覆盖缺口事件（只带路径哈希）。
func spoolGapEvent(path, reason string, attributeOwner bool) *agentv1.RuntimeEvent {
	normalized, err := structpb.NewStruct(map[string]any{
		"reason":    reason,
		"path_hash": platform.HashPath(path),
	})
	if err != nil {
		return nil
	}
	event := &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
	// 用户 spool 的缺口归属到该用户；读不到属主时保持空值，按机器级处理。
	if attributeOwner {
		if owner, ok := pathOwnerOSUserID(path); ok {
			event.OsUserId = owner
		}
	}
	return event
}

// eventReadGapEvent 上报一次读取阶段未产出记录的数据：窗口跳过、超长行、
// 坏 JSON 行和过期残行都必须可见，不能静默丢弃。
func eventReadGapEvent(path string, stats agentruntime.EventReadStats, attributeOwner bool) *agentv1.RuntimeEvent {
	if stats.Empty() {
		return nil
	}
	normalized, err := structpb.NewStruct(map[string]any{
		"reason":               eventReadGapReason(stats),
		"path_hash":            platform.HashPath(path),
		"bytes_skipped":        stats.SkippedBytes(),
		"window_skipped_bytes": stats.WindowSkippedBytes,
		"lines_oversize":       stats.OversizeLines,
		"bytes_oversize":       stats.OversizeBytes,
		"lines_malformed":      stats.MalformedLines,
		"bytes_malformed":      stats.MalformedBytes,
		"stale_partial_bytes":  stats.StalePartialBytes,
	})
	if err != nil {
		return nil
	}
	event := &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
	if attributeOwner {
		if owner, ok := pathOwnerOSUserID(path); ok {
			event.OsUserId = owner
		}
	}
	return event
}

// eventReadGapReason 取首个非零类别，保证 reason 与计数一致。
func eventReadGapReason(stats agentruntime.EventReadStats) string {
	switch {
	case stats.WindowSkippedBytes > 0:
		return "event_file_read_window_skipped"
	case stats.OversizeLines > 0:
		return "event_file_oversize_line"
	case stats.MalformedLines > 0:
		return "event_file_malformed_line"
	default:
		return "event_file_stale_partial"
	}
}

func newCoverageEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "gap-" + hex.EncodeToString(b)
}
