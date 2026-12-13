package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	// maintenanceCleanupFailedReason is the AxivowCoverageGap reason used when a
	// cleanup could not remove everything it should have. It is never a safe
	// result: the caller must treat it as an unconfirmed cleanup.
	maintenanceCleanupFailedReason = "maintenance_cleanup_failed"
	// maintenanceDefaultInterval is used before config defaults are applied (for
	// example in unit tests constructing a bare App).
	maintenanceDefaultInterval = 10 * time.Minute
	// Session record defaults mirror state.session_record_* when unset.
	maintenanceDefaultSessionTTL        = 24 * time.Hour
	maintenanceDefaultSessionMaxPerUser = 1024
	maintenanceSkillUploadCacheName     = "skill-upload-cache.json"
	maintenanceSkillUploadCacheTTL      = 30 * 24 * time.Hour
	maintenanceSkillUploadMaxEntries    = 4096
)

// cleanupStats reports one cleaner's outcome. Failed > 0 must be reported as a
// coverage gap by the caller, never silently dropped.
type cleanupStats struct {
	Removed int
	Failed  int
}

func (s *cleanupStats) add(other cleanupStats) {
	s.Removed += other.Removed
	s.Failed += other.Failed
}

// runMaintenance 启动先清理一次，之后按 runtime.maintenance_interval_seconds
// 周期执行。它不阻塞任何事件路径；调用方用 go a.runMaintenance(ctx)。
func (a *App) runMaintenance(ctx context.Context) {
	a.cleanupOnce(ctx)
	interval := time.Duration(a.config.Runtime.MaintenanceIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = maintenanceDefaultInterval
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.cleanupOnce(ctx)
		}
	}
}

// cleanupOnce runs every bounded-structure cleaner once and reports failures.
// It returns the aggregate counters so callers/tests can assert bounds without
// parsing logs.
func (a *App) cleanupOnce(ctx context.Context) cleanupStats {
	var total cleanupStats
	if ctx != nil && ctx.Err() != nil {
		return total
	}
	now := time.Now().UTC()
	ttl := time.Duration(a.config.State.SessionRecordTTLHours) * time.Hour
	if ttl <= 0 {
		ttl = maintenanceDefaultSessionTTL
	}
	maxPerUser := a.config.State.SessionRecordMaxPerUser
	if maxPerUser <= 0 {
		maxPerUser = maintenanceDefaultSessionMaxPerUser
	}
	for _, dir := range a.sessionCleanupDirs() {
		if ctx != nil && ctx.Err() != nil {
			return total
		}
		st := a.cleanupSessionDir(dir, now, ttl, maxPerUser)
		total.add(st)
		a.reportCleanupFailure("session_records", dir, st)
	}

	a.pruneRunMap(now)

	if a.egressManager != nil {
		// DNS 缓存过期/超量淘汰，返回删除条数；该方法不返回错误。
		total.Removed += a.egressManager.PurgeResolvedCache(now)
	}

	cachePath := a.skillUploadCachePath()
	if st := cleanupSkillUploadCache(cachePath, now, maintenanceSkillUploadCacheTTL, maintenanceSkillUploadMaxEntries); st != (cleanupStats{}) {
		total.add(st)
		a.reportCleanupFailure("skill_upload_cache", cachePath, st)
	}
	return total
}

// sessionCleanupDirs 只返回 daemon 自己有写权限的会话目录：事件 spool 所在目录。
// Linux 主服务以 systemd ProtectHome=read-only 运行，用户 ~/.axivow 目录不可写，
// 用户会话记录的清理由 per-user helper 负责。daemon 不再枚举用户 home，避免每轮
// 清理对只读目录执行删除（EROFS）并如实上报成覆盖缺口。spool 未配置时返回空。
func (a *App) sessionCleanupDirs() []string {
	spool := a.config.EventSpoolPath()
	if spool == "" {
		return nil
	}
	return []string{filepath.Dir(spool)}
}

// cleanupSessionRecords prunes one base directory's sessions/ records.
// Replaceable in tests: Windows temp files cannot be made undeletable the way
// Unix permissions can, so the failure-reporting path needs a deterministic seam.
var cleanupSessionRecords = agentruntime.CleanupSessionRecords

// cleanupSessionDir prunes one base directory's sessions/ records.
func (a *App) cleanupSessionDir(dir string, now time.Time, ttl time.Duration, maxPerUser int) cleanupStats {
	removed, failed := cleanupSessionRecords(dir, now, ttl, maxPerUser)
	return cleanupStats{Removed: removed, Failed: failed}
}

// skillUploadCachePath is where the discovery loop persists its incremental
// upload cache (next to the policy cache). Empty when the state directory is
// not configured.
func (a *App) skillUploadCachePath() string {
	if a.config.PolicyCachePath() == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(a.config.PolicyCachePath()), maintenanceSkillUploadCacheName)
}

// cleanupSkillUploadCache prunes expired entries and enforces maxEntries on the
// on-disk incremental upload cache. A missing cache is not a failure. The
// schema mirrors skill-upload-cache.json: {"entries": {"<key>": {...}}}.
func cleanupSkillUploadCache(path string, now time.Time, ttl time.Duration, maxEntries int) cleanupStats {
	var st cleanupStats
	if path == "" {
		return st
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st
		}
		st.Failed++
		return st
	}
	var file maintenanceSkillUploadCacheFile
	if json.Unmarshal(data, &file) != nil || file.Entries == nil {
		// 损坏缓存由发现循环下次保存自愈；这里没有可清理的条目。
		return st
	}
	kept := make(map[string]maintenanceSkillUploadEntry, len(file.Entries))
	for key, entry := range file.Entries {
		if ttl > 0 && (entry.UpdatedAt.IsZero() || now.Sub(entry.UpdatedAt) > ttl) {
			st.Removed++
			continue
		}
		kept[key] = entry
	}
	if maxEntries > 0 && len(kept) > maxEntries {
		type ranked struct {
			key string
			at  time.Time
		}
		items := make([]ranked, 0, len(kept))
		for key, entry := range kept {
			items = append(items, ranked{key: key, at: entry.UpdatedAt})
		}
		sort.Slice(items, func(i, j int) bool {
			if items[i].at.Equal(items[j].at) {
				return items[i].key < items[j].key
			}
			return items[i].at.Before(items[j].at)
		})
		for _, it := range items[:len(items)-maxEntries] {
			delete(kept, it.key)
			st.Removed++
		}
	}
	if st.Removed == 0 {
		return st
	}
	file.Entries = kept
	out, err := json.Marshal(file)
	if err != nil {
		st.Removed = 0
		st.Failed++
		return st
	}
	if err := writeFileAtomically(path, out, 0o600); err != nil {
		// 删除未落盘：按失败上报，避免声称已完成清理。
		st.Removed = 0
		st.Failed++
	}
	return st
}

type maintenanceSkillUploadEntry struct {
	Fingerprint   string    `json:"fingerprint"`
	ArchiveSHA256 string    `json:"archive_sha256"`
	State         string    `json:"state"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type maintenanceSkillUploadCacheFile struct {
	Entries map[string]maintenanceSkillUploadEntry `json:"entries"`
}

// writeFileAtomically writes data to path via a temp file and rename.
func writeFileAtomically(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".maintenance-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// reportCleanupFailure logs and reports a failed cleanup as a coverage gap.
// Failures are never silent: with a control-plane client the gap goes straight
// to the outbox, otherwise it is appended to the local event spool.
func (a *App) reportCleanupFailure(cleaner, scope string, st cleanupStats) {
	if st.Failed <= 0 {
		return
	}
	if a.logger != nil {
		a.logger.Warn("维护清理存在失败", "cleaner", cleaner, "removed", st.Removed, "failed", st.Failed)
	}
	ev := maintenanceGapEvent(cleaner, scope, st)
	if ev == nil {
		return
	}
	if a.client != nil {
		a.client.Enqueue(ev)
		return
	}
	a.appendLocalEvent(ev)
}

// maintenanceGapEvent builds the AxivowCoverageGap for a failed cleanup. Only
// counts and a hashed scope leave the process; no session content is included.
func maintenanceGapEvent(cleaner, scope string, st cleanupStats) *agentv1.RuntimeEvent {
	fields := map[string]any{
		"reason":  maintenanceCleanupFailedReason,
		"cleaner": cleaner,
		"removed": st.Removed,
		"failed":  st.Failed,
	}
	if scope != "" {
		fields["scope_hash"] = platform.HashPath(scope)
	}
	normalized, err := structpb.NewStruct(fields)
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
