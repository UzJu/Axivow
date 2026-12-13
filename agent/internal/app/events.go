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
	cursorWarnAt := map[string]time.Time{}
	cursorMarks := map[string]spoolCursorMark{}
	delegated := map[string]bool{}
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
				batch, err := read(path, cursorForPath(cursors, path), a.config.State.EventReadWindowBytes)
				if err != nil {
					// 符号链接/非普通文件/属主不符不得按路径继续读取。
					if errors.Is(err, agentruntime.ErrUnsafeSpool) {
						a.reportSpoolGap(client, rejectedAt, path, "event_spool_rejected", !a.daemonSpool(path), err)
					} else {
						a.logger.Warn("读取事件缓冲失败", "path", path, "error", err)
					}
					continue
				}
				if batch == nil {
					delete(cursors, path)
					delete(cursorMarks, path)
					if !a.daemonSpool(path) && (delegated[path] || platform.UserSpoolReclaimByHelper()) {
						if err := agentruntime.RemoveReclaimCursor(a.machineStateDir(), path); err != nil {
							if last, ok := cursorWarnAt[path]; !ok || time.Since(last) >= spoolGapWindow {
								cursorWarnAt[path] = time.Now()
								a.logger.Warn("删除事件 spool 回收游标失败", "path", path, "error", err)
							}
						}
					}
					delete(delegated, path)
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
				own := a.daemonSpool(path)
				if !own && (delegated[path] || platform.UserSpoolReclaimByHelper()) {
					// Linux 主服务按 ProtectHome=read-only 预委托；其他平台若
					// 守护进程回收被挂载/权限阻止，也在下面自动切换到这里。
					a.writeSpoolCursor(path, batch.Cursor(), cursorMarks, cursorWarnAt)
					continue
				}
				if cleared, err := batch.Reclaim(path, a.config.State.EventFileMaxBytes); err != nil {
					switch {
					case !own && errors.Is(err, agentruntime.ErrReclaimBlocked):
						// 用户 spool 不可写时改由用户身份运行的 helper 回收；
						// 这是预期回退，不按覆盖缺口上报。
						delegated[path] = true
						a.logger.Info("用户事件 spool 不可写，改由 per-user helper 回收", "path", path)
						a.writeSpoolCursor(path, batch.Cursor(), cursorMarks, cursorWarnAt)
					case errors.Is(err, agentruntime.ErrReclaimBlocked):
						// 守护进程自己的 spool 位于可写 state 目录；仍被拒绝
						// 说明挂载/权限异常，限频记录并上报缺口。
						a.reportSpoolGap(client, reclaimAt, path, "spool_reclaim_blocked", false, err)
					case errors.Is(err, agentruntime.ErrUnsafeSpool):
						a.reportSpoolGap(client, rejectedAt, path, "event_spool_rejected", false, err)
					default:
						a.logger.Warn("清理事件缓冲失败", "path", path, "error", err)
					}
				} else if cleared {
					delete(cursors, path)
					delete(cursorMarks, path)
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

// claudeLaunchVerifiedSources 是允许进入 _axivow_claude_launch_image 的
// 已验证进程镜像来源；未知来源不得冒充产品身份证据。
var claudeLaunchVerifiedSources = map[string]bool{
	"claude-windows-mapped-image": true,
	"claude-linux-proc-exe":       true,
	"claude-macos-proc-image":     true,
}

func (a *App) toProtoEvent(rec agentruntime.EventRecord) *agentv1.RuntimeEvent {
	fields, err := structpb.NewStruct(rec.Fields)
	if err != nil {
		fields = nil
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
	// 版本来源与已验证的进程镜像必须作为 Axivow 自有元数据随事件上报：
	// 后端的安装版本证据按这两个 normalized 字段（_axivow_ 前缀）聚合。
	if rec.VersionSource != "" {
		if fields == nil {
			fields = &structpb.Struct{Fields: make(map[string]*structpb.Value)}
		}
		fields.Fields["_axivow_product_version_source"] = structpb.NewStringValue(rec.VersionSource)
	}
	if image := rec.LaunchImage; rec.AgentProduct == "claude-code" && image != nil && claudeLaunchVerifiedSources[image.Source] {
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
		case agentruntime.CoverageTruncated:
			// The wire enum has no TRUNCATED value yet; a truncated field was not
			// fully collected. Keep the reason so the backend still sees the gap.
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
	if ev := eventReadGapEvent(path, batch.Stats, !a.daemonSpool(path)); ev != nil {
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
