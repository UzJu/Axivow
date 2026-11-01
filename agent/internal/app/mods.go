package app

import (
	"bytes"
	"encoding/json"
	"os"
	"time"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// ingestModsEvent scrubs a Mods observation and appends it to the daemon event
// file, reusing the same spool → gRPC path as Settings Hooks.
func (a *App) ingestModsEvent(name string, payload []byte) {
	fields := map[string]any{}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		fields = map[string]any{}
	}
	// 识别规则跟随当前平台策略；策略缓存不存在时回退内置默认规则。策略在
	// 启动或 applyPolicy 时解析一次，高频 Mods 事件不再逐条读盘。
	detectorSet := a.modsDetectorSet()
	dlp := agentruntime.ScrubFieldsWith(detectorSet, fields)
	scrubbedRaw, _, parsed := agentruntime.ScrubJSONWith(detectorSet, payload)
	coverage := append([]agentruntime.FieldCoverage{}, dlp.Coverage...)
	if !parsed {
		scrubbedRaw = nil
		coverage = append(coverage, agentruntime.FieldCoverage{
			Path: "native_payload", State: agentruntime.CoverageNotCollected, Reason: "原始载荷无法解析，已丢弃以杜绝凭证泄漏",
		})
	}
	// Mods 路径只观察，不做同步改写，因此 applied 恒为 false。
	if metadata := dlp.Metadata(false); metadata != nil {
		dlp.Fields["_axivow_dlp"] = metadata
	}
	sessionID, source := a.modsSession(fields)
	productID, productAdapterVersion, instanceID := "claude-code", adapterVersion, ""
	if ad, ok := a.claudeAdapter(); ok {
		d := ad.Descriptor()
		productID = string(d.ID)
		productAdapterVersion = d.Version
		home, _ := os.UserHomeDir()
		instanceID = ad.InstanceID(home)
	}
	rec := agentruntime.EventRecord{
		EventID:         newRecordID(),
		NativeEventName: name,
		AgentProduct:    productID,
		AdapterVersion:  productAdapterVersion,
		Surface:         agentruntime.DetectSurface(),
		NativeSessionID: sessionID,
		SessionSource:   source,
		OSUserID:        agentruntime.OSUserID(),
		AgentInstanceID: instanceID,
		Fields:          dlp.Fields,
		Raw:             scrubbedRaw,
		Coverage:        coverage,
		ObservedAt:      time.Now().UTC(),
	}
	if err := agentruntime.AppendEventRecord(a.config.EventSpoolPath(), rec); err != nil {
		a.logger.Warn("写入 Mods 事件失败", "event", name, "error", err)
	}
}

// modsDetectorSet returns the cached detector set for endpoint DLP. The first
// call loads the policy cache; applyPolicy refreshes it when the control plane
// delivers a new signed policy.
func (a *App) modsDetectorSet() agentruntime.DetectorSet {
	a.modsPolicyMu.RLock()
	if a.modsDetectorsReady {
		set := a.modsDetectors
		a.modsPolicyMu.RUnlock()
		return set
	}
	a.modsPolicyMu.RUnlock()

	set := agentruntime.LoadPolicy(a.config.PolicyCachePath()).DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
	return set
}

// cacheDetectors stores the detector set derived from a freshly applied policy.
func (a *App) cacheDetectors(policy agentruntime.Policy) {
	set := policy.DetectorSet()
	a.modsPolicyMu.Lock()
	a.modsDetectors = set
	a.modsDetectorsReady = true
	a.modsPolicyMu.Unlock()
}

// modsSession prefers the native session id carried by the Mods payload and
// falls back to a daemon-scoped synthetic id that never merges real sessions.
func (a *App) modsSession(fields map[string]any) (string, string) {
	for _, key := range []string{"sessionId", "session_id", "sessionID"} {
		if v, ok := fields[key].(string); ok && v != "" {
			return v, "native"
		}
	}
	if sess, ok := fields["session"].(map[string]any); ok {
		if v, ok := sess["id"].(string); ok && v != "" {
			return v, "native"
		}
	}
	return a.modsSynthID, "synthetic"
}
