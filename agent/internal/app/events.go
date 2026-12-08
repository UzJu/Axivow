package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// appendLocalEvent persists a probe/Mods event to the local event file when no
// Control Plane client exists.
func (a *App) appendLocalEvent(ev *agentv1.RuntimeEvent) {
	if ev == nil {
		return
	}
	fields := map[string]any{}
	if ev.NormalizedFields != nil {
		fields = ev.NormalizedFields.AsMap()
	}
	rec := agentruntime.EventRecord{
		EventID:             ev.EventId,
		NativeEventName:     ev.NativeEventName,
		AgentProduct:        ev.AgentProduct,
		ProductVersion:      ev.ProductVersion,
		AdapterVersion:      ev.AdapterVersion,
		Surface:             ev.Surface,
		NativeSessionID:     ev.NativeSessionId,
		SessionSource:       ev.SessionIdSource,
		SessionRunID:        ev.SessionRunId,
		NativeAgentID:       ev.NativeAgentId,
		NativeToolID:        ev.NativeToolId,
		NativeSchemaVersion: ev.NativeSchemaVersion,
		OSUserID:            ev.OsUserId,
		AgentInstanceID:     ev.AgentInstanceId,
		Fields:              fields,
		Raw:                 ev.NativePayloadJson,
		ObservedAt:          time.Unix(0, ev.ObservedAtUnixNano).UTC(),
	}
	if err := agentruntime.AppendEventRecord(a.config.EventSpoolPath(), rec); err != nil {
		a.logger.Warn("写入离线事件失败", "event", ev.NativeEventName, "error", err)
	}
}

// spoolGapWindow 限频同一路径的读取拒绝/回收阻塞覆盖缺口与日志。
const spoolGapWindow = 5 * time.Minute

// eventLoop tails every configured hook event file (the daemon's own file and
// each user's spool matched by state.event_spool_glob) and forwards records to
// the control stream. Per-file offsets are kept in memory; after a restart the
// files are replayed and the Backend's (installation_id,event_id) unique index
// makes the replay idempotent.
func (a *App) eventLoop(ctx context.Context, client *transport.Client) {
	cursors := map[string]agentruntime.EventCursor{}
	var prevCoverage coverageCounters
	reportedUnclean := false
	reportedMigrated := false
	rejectedAt := map[string]time.Time{}
	reclaimAt := map[string]time.Time{}
	a.logEventSpoolConfig()
	ticker := time.NewTicker(time.Duration(a.config.Runtime.EventPollSeconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, path := range a.eventSpoolPaths() {
				read := agentruntime.ReadEventBatch
				fallback := strings.TrimSuffix(filepath.Base(path), ".1") == agentruntime.UninstallDenialFile && filepath.Dir(path) != filepath.Clean(a.config.IdentityDirPath())
				if fallback {
					read = agentruntime.ReadUninstallDenialFallback
				}
				batch, err := read(path, cursors[path], a.config.State.EventReadWindowBytes)
				if err != nil {
					// 符号链接/非普通文件/属主不符不得按路径继续读取。
					if errors.Is(err, agentruntime.ErrUnsafeSpool) {
						a.reportSpoolGap(client, rejectedAt, path, "event_spool_rejected", err)
					} else {
						a.logger.Warn("读取事件缓冲失败", "path", path, "error", err)
					}
					continue
				}
				if batch == nil {
					delete(cursors, path)
					continue
				}
				if err := a.enqueueEventBatch(client, path, batch); err != nil {
					a.logger.Warn("转存事件失败，保留源游标等待重试", "path", path, "error", err)
					continue
				}
				cursors[path] = batch.Cursor()
				if fallback {
					continue
				}
				if cleared, err := batch.Reclaim(path, a.config.State.EventFileMaxBytes); err != nil {
					switch {
					case errors.Is(err, agentruntime.ErrReclaimBlocked):
						// 只读挂载/权限不足：不能静默当成功，限频记录并上报缺口。
						a.reportSpoolGap(client, reclaimAt, path, "spool_reclaim_blocked", err)
					case errors.Is(err, agentruntime.ErrUnsafeSpool):
						a.reportSpoolGap(client, rejectedAt, path, "event_spool_rejected", err)
					default:
						a.logger.Warn("清理事件缓冲失败", "path", path, "error", err)
					}
				} else if cleared {
					delete(cursors, path)
				}
			}
			// 所有覆盖缺口（容量淘汰、损坏、写失败、掉电窗口、越界 ACK、
			// 迁移）都按增量分类上报，不能静默丢弃。入队失败时保留上一快照，
			// 下一周期重试，避免把未送达的缺口当成已上报。
			st := client.QueueStats()
			cur := coverageCountersFromStats(st)
			delta, nonzero := coverageDelta(prevCoverage, cur)
			uncleanDelta := st.Unclean && !reportedUnclean
			if nonzero || uncleanDelta {
				ev := coverageGapEvent(delta, st, uncleanDelta, a.config.State.SpoolSyncIntervalMS)
				if ev == nil {
					prevCoverage = cur
				} else if err := client.Enqueue(ev); err != nil {
					a.logger.Warn("覆盖缺口入队失败，下一周期重试", "error", err)
				} else {
					prevCoverage = cur
					reportedUnclean = reportedUnclean || uncleanDelta
				}
			} else {
				prevCoverage = cur
			}
			if st.Migrated && !reportedMigrated {
				if ev := coverageMigrationEvent(st); ev != nil {
					if err := client.Enqueue(ev); err != nil {
						a.logger.Warn("迁移覆盖缺口入队失败，下一周期重试", "error", err)
					} else {
						reportedMigrated = true
					}
				} else {
					reportedMigrated = true
				}
			}
		}
	}
}

// logEventSpoolConfig 在启动时告警 glob 配置缺失或无效，避免用户级事件
// 静默不被采集。
func (a *App) logEventSpoolConfig() {
	glob := a.config.State.EventSpoolGlob
	if glob == "" {
		a.logger.Warn("未配置 state.event_spool_glob，仅采集守护进程自身事件文件")
		return
	}
	matches, err := filepath.Glob(glob)
	if err != nil {
		a.logger.Warn("state.event_spool_glob 无效，用户级事件文件不会被采集", "glob", glob, "error", err)
		return
	}
	if len(matches) == 0 {
		a.logger.Warn("state.event_spool_glob 当前无匹配文件，用户级事件文件暂不可采集", "glob", glob)
	}
}

// reportSpoolGap 对同一路径限频记录日志并上报一次覆盖缺口，然后跳过该文件。
func (a *App) reportSpoolGap(client *transport.Client, seen map[string]time.Time, path, reason string, cause error) {
	now := time.Now()
	if last, ok := seen[path]; ok && now.Sub(last) < spoolGapWindow {
		return
	}
	seen[path] = now
	a.logger.Warn("事件缓冲被拒绝或不可回收，已跳过并上报覆盖缺口",
		"path", path, "reason", reason, "error", cause)
	if ev := spoolGapEvent(path, reason); ev != nil {
		if err := client.Enqueue(ev); err != nil {
			a.logger.Warn("覆盖缺口入队失败", "reason", reason, "error", err)
		}
	}
}

// spoolGapEvent 构造读取拒绝/回收阻塞的覆盖缺口事件（只带路径哈希）。
func spoolGapEvent(path, reason string) *agentv1.RuntimeEvent {
	normalized, err := structpb.NewStruct(map[string]any{
		"reason":    reason,
		"path_hash": platform.HashPath(path),
	})
	if err != nil {
		return nil
	}
	return &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
}

// eventSpoolPaths returns the deduplicated set of existing event files to tail.
// 每个事件文件按「上一段 → 活动段」的顺序返回，保证上报顺序与写者轮转一致。
func (a *App) eventSpoolPaths() []string {
	seen := map[string]bool{}
	var paths []string
	add := func(p string) {
		if p == "" || seen[p] {
			return
		}
		seen[p] = true
		paths = append(paths, p)
	}
	addBase := func(p string) {
		p = strings.TrimSuffix(p, ".1")
		add(p + ".1")
		add(p)
	}
	addBase(a.config.EventSpoolPath())
	if dir := a.config.IdentityDirPath(); dir != "" {
		addBase(filepath.Join(dir, agentruntime.UninstallDenialFile))
	}
	// Older deployments may lack event_spool_glob. Discover only the
	// uninstall-denial fallback under the standard installation homes.
	for _, home := range platform.DefaultHomes() {
		addBase(filepath.Join(home, ".axivow", agentruntime.UninstallDenialFile))
	}

	if glob := a.config.State.EventSpoolGlob; glob != "" {
		if matches, err := filepath.Glob(glob); err == nil {
			for _, m := range matches {
				addBase(m)
			}
		}
		if matches, err := filepath.Glob(filepath.Join(filepath.Dir(glob), agentruntime.UninstallDenialFile+"*")); err == nil {
			for _, path := range matches {
				base := strings.TrimSuffix(path, ".1")
				if filepath.Base(base) == agentruntime.UninstallDenialFile {
					addBase(base)
				}
			}
		}
	}
	return paths
}

// eventReadGapEvent 上报一次读取阶段未产出记录的数据：窗口跳过、超长行、
// 坏 JSON 行和过期残行都必须可见，不能静默丢弃。
func eventReadGapEvent(path string, stats agentruntime.EventReadStats) *agentv1.RuntimeEvent {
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
	return &agentv1.RuntimeEvent{
		EventId:            newCoverageEventID(),
		Surface:            "cli",
		NativeEventName:    "AxivowCoverageGap",
		NormalizedFields:   normalized,
		ObservedAtUnixNano: time.Now().UTC().UnixNano(),
	}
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

// AssetLinkSource values the Agent reports for events it links itself. The
// Backend also uses "backend" and "none" during its own resolution; the Agent
// only states what it can determine from local discovery.
const (
	assetLinkSourceAgent     = "agent"
	assetLinkSourceAmbiguous = "ambiguous"
)

// skillAssetLink resolves a Skill tool call to a locally discovered asset.
// Only a unique (product, name) match is linked. Several distinct candidates
// are reported as ambiguous without choosing one; no match leaves both fields
// empty so the Backend can resolve from its own observations.
func (a *App) skillAssetLink(rec agentruntime.EventRecord) (assetID, linkSource string) {
	skill := skillNameFromEventFields(rec.Fields)
	if skill == "" || rec.AgentProduct == "" {
		return "", ""
	}
	id, ambiguous := a.assetIndex.lookupSkill(rec.AgentProduct, skill)
	if id != "" {
		return id, assetLinkSourceAgent
	}
	if ambiguous {
		return "", assetLinkSourceAmbiguous
	}
	return "", ""
}

// skillNameFromEventFields returns tool_input.skill when the record is a Skill
// tool call. Hook records decode JSON into map[string]any; in-process callers
// may still hold a raw JSON value or bytes.
func skillNameFromEventFields(fields map[string]any) string {
	if fields == nil {
		return ""
	}
	if toolName, _ := fields["tool_name"].(string); toolName != "Skill" {
		return ""
	}
	switch input := fields["tool_input"].(type) {
	case map[string]any:
		skill, _ := input["skill"].(string)
		return skill
	case json.RawMessage:
		return skillNameFromJSONObject(input)
	case []byte:
		return skillNameFromJSONObject(input)
	default:
		return ""
	}
}

func skillNameFromJSONObject(data []byte) string {
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return ""
	}
	skill, _ := obj["skill"].(string)
	return skill
}

func (a *App) toProtoEvent(rec agentruntime.EventRecord) *agentv1.RuntimeEvent {
	// Older spool records used the Axivow plugin version or install-time bridge metadata.
	switch rec.AgentProduct {
	case "kilocode", "openclaw":
		rec.ProductVersion, rec.VersionSource = "", ""
	case "deepseek-harness":
		if rec.VersionSource != "dsh-runtime-manifest" {
			rec.ProductVersion, rec.VersionSource = "", ""
		}
	}
	fields, err := structpb.NewStruct(rec.Fields)
	if err != nil {
		fields = nil
	}
	if fields != nil {
		delete(fields.Fields, "_axivow_product_version_source")
		delete(fields.Fields, "_axivow_claude_launch_image")
	}
	if rec.VersionSource != "" && rec.ProductVersion != "" {
		if fields == nil {
			fields = &structpb.Struct{Fields: make(map[string]*structpb.Value)}
		}
		fields.Fields["_axivow_product_version_source"] = structpb.NewStringValue(rec.VersionSource)
	}
	if image := rec.LaunchImage; rec.AgentProduct == "claude-code" && image != nil && (image.Source == "claude-windows-mapped-image" || image.Source == "claude-linux-proc-exe" || image.Source == "claude-macos-proc-image") {
		if fields == nil {
			fields = &structpb.Struct{Fields: make(map[string]*structpb.Value)}
		}
		metadata := map[string]any{
			"instance_id": image.InstanceID, "path": image.Path, "source": image.Source,
			"observed_at": image.ObservedAt.UTC().Format(time.RFC3339Nano),
		}
		if image.ReleaseHint != "" {
			metadata["release_hint"], metadata["sha256"], metadata["size"] = image.ReleaseHint, image.SHA256, image.Size
		}
		if launch, err := structpb.NewStruct(metadata); err == nil {
			fields.Fields["_axivow_claude_launch_image"] = structpb.NewStructValue(launch)
		}
	}
	osUser := rec.OSUserID
	if osUser == "" {
		osUser = agentruntime.OSUserID()
	}
	agentInstance := rec.AgentInstanceID
	if agentInstance == "" {
		agentInstance = a.currentInstallationID()
	}
	// event_id 缺失时生成基于内容的稳定 ID，保证重放去重；同时声明缺口。
	eventID := rec.EventID
	coverage := rec.Coverage
	if eventID == "" {
		eventID = stableEventID(rec)
		coverage = appendCoverage(coverage, "event_id", "event_id_missing")
	}
	// 缺失或越界的观察时间会让后端会话起点被拖到异常值：改用它接收时间，
	// 并在事件上声明覆盖缺口。
	observed := rec.ObservedAt
	now := time.Now().UTC()
	if normalized, ok := normalizeObservedAt(observed, now); !ok {
		observed = normalized
		coverage = appendCoverage(coverage, "observed_at", "observed_at_replaced")
	}
	assetID, assetLinkSource := a.skillAssetLink(rec)
	return &agentv1.RuntimeEvent{
		EventId:             eventID,
		AgentProduct:        rec.AgentProduct,
		ProductVersion:      rec.ProductVersion,
		AdapterVersion:      rec.AdapterVersion,
		Surface:             rec.Surface,
		NativeEventName:     rec.NativeEventName,
		NativeSessionId:     rec.NativeSessionID,
		SessionIdSource:     rec.SessionSource,
		NativeAgentId:       rec.NativeAgentID,
		NativeToolId:        rec.NativeToolID,
		NativeSchemaVersion: rec.NativeSchemaVersion,
		SessionRunId:        a.currentRun(rec),
		OsUserId:            osUser,
		AgentInstanceId:     agentInstance,
		NormalizedFields:    fields,
		NativePayloadJson:   rec.Raw,
		FieldCoverage:       toProtoCoverage(coverage),
		ObservedAtUnixNano:  observed.UnixNano(),
		AssetId:             assetID,
		AssetLinkSource:     assetLinkSource,
	}
}

// observedAtFutureSlack 允许端点时钟少量超前；超过即视为异常。
const observedAtFutureSlack = 5 * time.Minute

// observedAtFloor 是可接受的最早观察时间（2000-01-01）。
var observedAtFloor = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// normalizeObservedAt 返回可用观察时间与是否原本有效。缺失、早于 2000 或
// 晚于 now+5m 的时间统一改用接收时间。
func normalizeObservedAt(t, now time.Time) (time.Time, bool) {
	if t.IsZero() || t.Before(observedAtFloor) || t.After(now.Add(observedAtFutureSlack)) {
		return now, false
	}
	return t, true
}

// appendCoverage 追加一条不覆盖记录原声明的字段覆盖缺口。
func appendCoverage(coverage []agentruntime.FieldCoverage, path, reason string) []agentruntime.FieldCoverage {
	out := make([]agentruntime.FieldCoverage, 0, len(coverage)+1)
	out = append(out, coverage...)
	return append(out, agentruntime.FieldCoverage{
		Path: path, State: agentruntime.CoverageNotCollected, Reason: reason,
	})
}

// stableEventID 生成基于事件内容的稳定 ID：同一 spool 记录重放得到同一 ID，
// 供后端 (installation_id,event_id) 唯一索引去重。
func stableEventID(rec agentruntime.EventRecord) string {
	h := sha256.New()
	for _, part := range []string{
		rec.AgentProduct, rec.NativeEventName, rec.NativeSessionID,
		rec.NativeToolID, rec.SessionRunID,
		rec.ObservedAt.UTC().Format(time.RFC3339Nano),
	} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	if raw, err := json.Marshal(rec.Fields); err == nil {
		h.Write(raw)
	}
	h.Write(rec.Raw)
	return "evt-" + hex.EncodeToString(h.Sum(nil)[:16])
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func newRecordID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// toProtoCoverage maps field coverage states onto the wire enum.
func toProtoCoverage(coverage []agentruntime.FieldCoverage) []*agentv1.FieldCoverage {
	out := make([]*agentv1.FieldCoverage, 0, len(coverage))
	for _, c := range coverage {
		state := agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN
		switch c.State {
		case agentruntime.CoverageObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED
		case agentruntime.CoverageNotObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED
		case agentruntime.CoverageNotCollected:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED
		}
		out = append(out, &agentv1.FieldCoverage{FieldPath: c.Path, State: state, Reason: c.Reason})
	}
	return out
}

// enqueueEventBatch commits the source cursor only after the destination is durable.
// A partial failure replays the batch; backend event IDs deduplicate retries.
func (a *App) enqueueEventBatch(client *transport.Client, path string, batch *agentruntime.EventBatch) error {
	if len(batch.Records) == 0 && batch.Stats.Empty() {
		return nil
	}
	if ev := eventReadGapEvent(path, batch.Stats); ev != nil {
		if err := client.Enqueue(ev); err != nil {
			return err
		}
	}
	for _, rec := range batch.Records {
		if ev := a.toProtoEvent(rec); ev != nil {
			if err := client.Enqueue(ev); err != nil {
				return err
			}
		}
	}
	return client.SyncSpool()
}
