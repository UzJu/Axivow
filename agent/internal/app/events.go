package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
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
					a.logger.Warn("读取事件缓冲失败", "path", path, "error", err)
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
					a.logger.Warn("清理事件缓冲失败", "path", path, "error", err)
				} else if cleared {
					delete(cursors, path)
				}
			}
			// 所有覆盖缺口（容量淘汰、损坏、写失败、掉电窗口、越界 ACK、
			// 迁移）都按增量分类上报，不能静默丢弃。
			st := client.QueueStats()
			cur := coverageCountersFromStats(st)
			delta, nonzero := coverageDelta(prevCoverage, cur)
			prevCoverage = cur
			uncleanDelta := st.Unclean && !reportedUnclean
			if nonzero || uncleanDelta {
				if ev := coverageGapEvent(delta, st, uncleanDelta, a.config.State.SpoolSyncIntervalMS); ev != nil {
					client.Enqueue(ev)
				}
			}
			reportedUnclean = reportedUnclean || uncleanDelta
			if st.Migrated && !reportedMigrated {
				reportedMigrated = true
				if ev := coverageMigrationEvent(st); ev != nil {
					client.Enqueue(ev)
				}
			}
		}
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
	assetID, assetLinkSource := a.skillAssetLink(rec)
	return &agentv1.RuntimeEvent{
		EventId:             rec.EventID,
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
		FieldCoverage:       toProtoCoverage(rec.Coverage),
		ObservedAtUnixNano:  rec.ObservedAt.UnixNano(),
		AssetId:             assetID,
		AssetLinkSource:     assetLinkSource,
	}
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
