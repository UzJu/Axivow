package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"sort"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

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
	offsets := map[string]int64{}
	reportedDropped := 0
	ticker := time.NewTicker(time.Duration(a.config.Runtime.EventPollSeconds) * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			for _, path := range a.eventSpoolPaths() {
				records, newOffset, err := agentruntime.ReadEventRecords(path, offsets[path])
				if err != nil {
					a.logger.Warn("读取事件缓冲失败", "path", path, "error", err)
					continue
				}
				offsets[path] = newOffset
				for _, rec := range records {
					if ev := a.toProtoEvent(rec); ev != nil {
						client.Enqueue(ev)
					}
				}
				if truncated, err := agentruntime.TruncateEventFileFullyRead(path, a.config.State.EventFileMaxBytes, newOffset); err != nil {
					a.logger.Warn("截断事件缓冲失败", "path", path, "error", err)
				} else if truncated {
					offsets[path] = 0
				}
			}
			// 队列淘汰必须上报为覆盖缺口，不能静默丢弃。
			if dropped := client.Dropped(); dropped > reportedDropped {
				reportedDropped = dropped
				client.Enqueue(&agentv1.RuntimeEvent{
					EventId:         newCoverageEventID(),
					Surface:         "cli",
					NativeEventName: "AxivowCoverageGap",
					// 队列容量缺口是端点点位事件，不归属任何 AI 产品。
					NormalizedFields: func() *structpb.Struct {
						st, _ := structpb.NewStruct(map[string]any{"events_dropped": dropped, "reason": "spool_capacity"})
						return st
					}(),
					ObservedAtUnixNano: time.Now().UTC().UnixNano(),
				})
			}
		}
	}
}

// eventSpoolPaths returns the deduplicated set of existing event files to tail.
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
	add(a.config.EventSpoolPath())
	if glob := a.config.State.EventSpoolGlob; glob != "" {
		if matches, err := filepath.Glob(glob); err == nil {
			for _, m := range matches {
				add(m)
			}
		}
	}
	sort.Strings(paths)
	return paths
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
		agentInstance = a.installationID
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
