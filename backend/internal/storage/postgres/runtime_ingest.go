package postgres

import (
	"context"
	"encoding/json"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

const harnessProduct = "deepseek-harness"

// 观察时间防御边界：Agent 时钟错误、缺失时间戳或恶意值不得把会话
// started_at/last_event_at 拖到 2000 年前或遥远的未来。
const observedAtFutureSlack = 5 * time.Minute

var observedAtFloor = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

// clampObservedAt 把缺失/越界的观察时间替换为接收时间。
func clampObservedAt(t, now time.Time) time.Time {
	if t.IsZero() || t.Before(observedAtFloor) || t.After(now.Add(observedAtFutureSlack)) {
		return now
	}
	return t
}

// IngestEvents 按固定顺序处理一个批次：
//  1. OS 探针证据写入独立的 endpoint_probe_events 有界表并裁剪到最近 N 条，
//     不再进入 runtime_events 热查询路径，也不参与 Session/研判派生；
//  2. 其余事件按块多行插入唯一行，冲突事件不推进任何 Session/run/策略状态；
//  3. 按复合 Session 键分组排序，每个会话只创建/锁定一次，再批量回填
//     session_id；
//  4. DeepSeek Harness 用已去重事件重算 run 与摘要；其他产品保持原有
//     生命周期解释；
//  5. 提交后才由调用方发送 ACK。
func (s *Store) IngestEvents(ctx context.Context, orgID string, events []runtime.Event) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)

	// Async adjudication is an organization-level switch. Read it once per
	// batch so a disabled organization enqueues no continuous judgment jobs.
	judgmentEnabled, err := judgmentAsyncEnabled(ctx, tx, orgID)
	if err != nil {
		return 0, err
	}
	// Organization settings are read once per batch so memory, summary and
	// content policy changes take effect without restarting API or Worker.
	settings, err := s.judgmentSettingsTx(ctx, tx, orgID)
	if err != nil {
		return 0, err
	}
	memoryEnabled := settings.SessionMemory.Enabled
	// Summaries contain excerpts; metadata_only must not enqueue a model call
	// that would receive content or produce an empty index.
	summaryEnabled := settings.SessionMemory.Summary.Enabled &&
		strings.EqualFold(settings.DataPolicy, "redacted_excerpt")

	// OS 探针证据是高频点位观察，写入独立有界表；它不推进 Session，也不进入
	// 研判/策略派生，因此与通用运行时事件分流处理。
	var probeEvents []runtime.Event
	regularEvents := make([]runtime.Event, 0, len(events))
	for _, e := range events {
		if isProbeEvent(e) {
			probeEvents = append(probeEvents, e)
			continue
		}
		regularEvents = append(regularEvents, e)
	}
	insertedProbes, err := insertEndpointProbeEventsBatch(ctx, tx, orgID, probeEvents)
	if err != nil {
		return 0, err
	}
	if err := pruneEndpointProbeEvents(ctx, tx, orgID, probeEventGroups(probeEvents), endpointProbeEventsKeep); err != nil {
		return 0, err
	}

	// Events are inserted in chunks with one multi-row statement each. Asset
	// links are resolved in input order first; links resolved earlier in the
	// batch are reused for decision events that reference them, matching the
	// previous per-event ordering where the target row was already inserted.
	accepted := make([]runtime.Event, 0, len(regularEvents))
	acceptedLinks := make(map[string]assetLink, len(regularEvents))
	for start := 0; start < len(regularEvents); start += eventInsertChunkSize {
		end := start + eventInsertChunkSize
		if end > len(regularEvents) {
			end = len(regularEvents)
		}
		chunk := regularEvents[start:end]
		pendingLinks := make(map[string]assetLink, len(chunk))
		for i := range chunk {
			// 资产关联在事件写入前解析；解析失败只记日志并留空（未知），不阻断
			// 整批事件。Agent 上报的资产必须属于当前组织才会被采用。
			link := s.resolveIngestAssetLink(ctx, tx, orgID, chunk[i], pendingLinks, acceptedLinks)
			pendingLinks[eventKey(chunk[i].InstallationID, chunk[i].EventID)] = link
			chunk[i].AssetID = link.AssetID
			chunk[i].AssetVersionID = link.AssetVersionID
			chunk[i].AssetLinkSource = link.Source
		}

		inserted, err := insertRuntimeEventsBatch(ctx, tx, orgID, chunk)
		if err != nil {
			return 0, err
		}
		seen := make(map[string]struct{}, len(inserted))
		for i := range chunk {
			key := eventKey(chunk[i].InstallationID, chunk[i].EventID)
			if _, ok := inserted[key]; !ok {
				continue
			}
			// 同批次内重复键只保留第一条，与逐事件 ON CONFLICT 语义一致。
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			acceptedLinks[key] = pendingLinks[key]
			accepted = append(accepted, chunk[i])
		}
	}

	// 并发批次以相同顺序创建/锁定 Session 行，避免交叉死锁。
	sort.SliceStable(accepted, func(i, j int) bool {
		return eventOrderKey(accepted[i]) < eventOrderKey(accepted[j])
	})

	// 无原生 Session 或无产品归属的弱探针事件不创建会话；若弱探针事件能
	// 唯一匹配到已有真实会话，则在下方绑定到该会话，否则保持未绑定。
	weakProbeEvents := make([]runtime.Event, 0)
	for _, e := range accepted {
		if err := recordLocalUninstallDenial(ctx, tx, orgID, e); err != nil {
			return 0, err
		}
		if e.NativeSessionID != "" {
			if isWeakProbeSessionEvent(e) {
				weakProbeEvents = append(weakProbeEvents, e)
			}
			continue
		}
		s.recordDecision(ctx, tx, orgID, nil, e)
		if err := s.recordIngestDerivations(ctx, tx, orgID, e, "", judgmentEnabled); err != nil {
			return 0, err
		}
	}

	// Accepted session events are grouped by the agent_sessions conflict key so
	// each session row is upserted once per batch with the aggregate time range.
	groups := make([]*sessionIngestGroup, 0)
	groupByKey := make(map[string]*sessionIngestGroup)
	for _, e := range accepted {
		if e.NativeSessionID == "" || isWeakProbeSessionEvent(e) {
			continue
		}
		key := ingestSessionKey(e)
		group, ok := groupByKey[key]
		if !ok {
			group = &sessionIngestGroup{sample: e, first: e.ObservedAt, last: e.ObservedAt}
			groupByKey[key] = group
			groups = append(groups, group)
		}
		group.events = append(group.events, e)
		if e.ObservedAt.Before(group.first) {
			group.first = e.ObservedAt
		}
		if e.ObservedAt.After(group.last) {
			group.last = e.ObservedAt
		}
	}

	continuousJobs := make([]continuousJudgmentEntry, 0)
	harnessSessions := map[string]bool{}
	memoryEventsBySession := map[string][]runtime.Event{}
	sessionIDByEvent := make(map[string]string, len(accepted))
	for _, group := range groups {
		sessionID, err := ensureSession(ctx, tx, orgID, group.sample, group.first, group.last)
		if err != nil {
			return 0, err
		}
		group.sessionID = sessionID
		if err := bindEventSessionIDsBatch(ctx, tx, orgID, sessionID, group.events); err != nil {
			return 0, err
		}
		for _, e := range group.events {
			sessionIDByEvent[eventKey(e.InstallationID, e.EventID)] = sessionID
		}
		for _, e := range group.events {
			if e.AgentProduct == harnessProduct {
				harnessSessions[sessionID] = true
			} else if err := applyLegacyLifecycle(ctx, tx, sessionID, e); err != nil {
				return 0, err
			}
			s.recordDecision(ctx, tx, orgID, &sessionID, e)
			if err := s.recordIngestDerivationsCollect(ctx, tx, orgID, e, sessionID, judgmentEnabled, &continuousJobs); err != nil {
				return 0, err
			}
			if memoryEnabled {
				memoryEventsBySession[sessionID] = append(memoryEventsBySession[sessionID], e)
			}
		}
	}

	// 弱关联探针事件仅绑定到已存在的真实会话，绝不新建未归属/未知入口会话。
	if len(weakProbeEvents) > 0 {
		weakBound := make(map[string][]runtime.Event)
		for _, e := range weakProbeEvents {
			sessionID, ok, err := findExistingSessionForEvent(ctx, tx, orgID, e)
			if err != nil {
				return 0, err
			}
			if !ok {
				s.recordDecision(ctx, tx, orgID, nil, e)
				if err := s.recordIngestDerivationsCollect(ctx, tx, orgID, e, "", judgmentEnabled, &continuousJobs); err != nil {
					return 0, err
				}
				continue
			}
			weakBound[sessionID] = append(weakBound[sessionID], e)
		}
		for sessionID, boundEvents := range weakBound {
			if err := bindEventSessionIDsBatch(ctx, tx, orgID, sessionID, boundEvents); err != nil {
				return 0, err
			}
			for _, e := range boundEvents {
				s.recordDecision(ctx, tx, orgID, &sessionID, e)
				if err := s.recordIngestDerivationsCollect(ctx, tx, orgID, e, sessionID, judgmentEnabled, &continuousJobs); err != nil {
					return 0, err
				}
				if memoryEnabled {
					memoryEventsBySession[sessionID] = append(memoryEventsBySession[sessionID], e)
				}
			}
		}
	}

	// Continuous session judgments are ordinary derived work; enqueue them in
	// bulk after the per-event execution-evidence derivation above.
	if err := insertContinuousJudgmentJobsBatch(ctx, tx, orgID, continuousJobs, string(judgment.TriggerSessionEvent)); err != nil {
		return 0, err
	}

	for sessionID, events := range memoryEventsBySession {
		s.recordSessionMemoryBatch(ctx, tx, orgID, sessionID, events, settings.DataPolicy)
		if summaryEnabled && len(events) > 0 {
			s.enqueueSummaryJobBestEffort(ctx, tx, orgID, sessionID, events[len(events)-1])
		}
	}

	for sessionID := range harnessSessions {
		if err := applyHarnessProjection(ctx, tx, orgID, sessionID); err != nil {
			return 0, err
		}
	}

	// 读模型投影与事件写入在同一事务内完成：页面只读投影表，原始
	// runtime_events 仅作为 Trace/Detection 的证据日志。
	if err := s.applyIngestProjections(ctx, tx, ingestProjectionInput{
		orgID:            orgID,
		events:           accepted,
		sessionIDByEvent: sessionIDByEvent,
	}); err != nil {
		return 0, err
	}

	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return len(accepted) + len(insertedProbes), nil
}

func (s *Store) enqueueSummaryJobBestEffort(ctx context.Context, tx pgx.Tx, orgID, sessionID string, last runtime.Event) {
	if _, err := tx.Exec(ctx, "SAVEPOINT summary_job"); err != nil {
		slog.Warn("创建摘要任务保存点失败", "session_id", sessionID, "error", err)
		return
	}
	observed := last.ObservedAt
	if err := s.EnqueueSummaryJobTx(ctx, tx, orgID, sessionID, memory.SummaryKindSegment, last.Sequence, &observed); err != nil {
		if _, rbErr := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT summary_job"); rbErr != nil {
			slog.Warn("回滚摘要任务保存点失败", "session_id", sessionID, "error", rbErr)
		}
		slog.Warn("摘要任务入队失败，已跳过且未阻断事件摄入", "session_id", sessionID, "error", err)
		return
	}
	if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT summary_job"); err != nil {
		slog.Warn("释放摘要任务保存点失败", "session_id", sessionID, "error", err)
	}
}

// sessionIngestGroup carries one session's accepted events and aggregate time
// range so the session row is upserted once per ingest batch.
type sessionIngestGroup struct {
	sample    runtime.Event
	sessionID string
	events    []runtime.Event
	first     time.Time
	last      time.Time
}

// isWeakProbeSessionEvent reports whether an event lacks product attribution
// or is a synthetic OS-probe weak association that must not create a new
// agent_sessions row on its own.
func isWeakProbeSessionEvent(e runtime.Event) bool {
	return strings.TrimSpace(e.AgentProduct) == "" ||
		(e.Surface == "os-probe" && e.SessionIDSource == "synthetic")
}

// findExistingSessionForEvent resolves an existing attributed session on the
// same endpoint and native_session_id so weak OS-probe events attach to real
// sessions without creating unattributed phantom rows.
func findExistingSessionForEvent(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event) (string, bool, error) {
	rows, err := tx.Query(ctx, `
SELECT id::text
FROM agent_sessions
WHERE organization_id = $1
  AND endpoint_id = $2
  AND native_session_id = $3
  AND agent_product <> ''
  AND ($4 = '' OR agent_product = $4)
LIMIT 2`, orgID, e.EndpointID, e.NativeSessionID, strings.TrimSpace(e.AgentProduct))
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var matched string
	count := 0
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", false, err
		}
		matched = id
		count++
	}
	if err := rows.Err(); err != nil {
		return "", false, err
	}
	return matched, count == 1, nil
}

// ingestSessionKey mirrors the agent_sessions unique key.
func ingestSessionKey(e runtime.Event) string {
	return e.EndpointID + "\x00" + e.OSUserID + "\x00" + e.AgentInstanceID + "\x00" +
		e.AgentProduct + "\x00" + e.NativeSessionID
}

// resolveIngestAssetLink resolves an asset link, reusing links already resolved
// earlier in the same batch for decision events that reference them. Events
// that cannot match any asset skip the per-event savepoint entirely.
func (s *Store) resolveIngestAssetLink(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, pending, accepted map[string]assetLink) assetLink {
	direct := eventNeedsDirectAssetLookup(e)
	targetID := decisionTargetEventID(e.NormalizedJSON)
	if !direct && targetID != "" {
		key := eventKey(e.InstallationID, targetID)
		if link, ok := pending[key]; ok {
			return inheritedAssetLink(link)
		}
		if link, ok := accepted[key]; ok {
			return inheritedAssetLink(link)
		}
	}
	if !direct && targetID == "" {
		return assetLink{Source: runtime.AssetLinkSourceNone}
	}
	return s.resolveEventAssetLink(ctx, tx, orgID, e)
}

// inheritedAssetLink mirrors the decision-target branch of
// resolveEventAssetLinkInTx: only a unique resolved asset is inherited, and the
// source is recorded as backend-derived.
func inheritedAssetLink(link assetLink) assetLink {
	if link.AssetID == "" {
		return assetLink{Source: runtime.AssetLinkSourceNone}
	}
	return assetLink{AssetID: link.AssetID, AssetVersionID: link.AssetVersionID, Source: runtime.AssetLinkSourceBackend}
}

// eventNeedsDirectAssetLookup reports whether the event can match an asset
// without consulting a referenced decision target.
func eventNeedsDirectAssetLookup(e runtime.Event) bool {
	if strings.TrimSpace(e.AssetID) != "" {
		return true
	}
	fields, ok := parseEventToolFields(e.NormalizedJSON)
	if !ok {
		return false
	}
	if fields.ToolName == "Skill" && fields.Skill != "" {
		return true
	}
	_, _, mcp := parseMCPToolName(fields.ToolName)
	return mcp
}

// recordIngestDerivations 在同一事务内写入策略决定的执行证据与持续研判任务。
// 仅对本次真正新写入的事件调用，重复上报的批次不会重复计数；scope 同时
// 携带内部 Session UUID，供前端 trace 路由直接跳转。规则命中不再创建告警，
// 持续会话任务使用独立的 trigger_kind。
func (s *Store) recordIngestDerivations(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, runtimeSessionID string, judgmentEnabled bool) error {
	return s.recordIngestDerivationsCollect(ctx, tx, orgID, e, runtimeSessionID, judgmentEnabled, nil)
}

// recordIngestDerivationsCollect optionally defers continuous session-event
// jobs into continuous, so IngestEvents can enqueue them with bulk statements.
// A nil collector keeps the original per-event behavior.
func (s *Store) recordIngestDerivationsCollect(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, runtimeSessionID string, judgmentEnabled bool, continuous *[]continuousJudgmentEntry) error {
	if err := recordAntigravityDenial(ctx, tx, orgID, runtimeSessionID, e); err != nil {
		return err
	}
	// Always-on self-protection denials raise a runtime alert independent of
	// the AI judgment settings: the endpoint already enforced the decision and
	// the alert is the control-plane record of that tampering attempt.
	if err := s.recordSelfProtectionAlert(ctx, tx, orgID, runtimeSessionID, e); err != nil {
		return err
	}
	if err := recordAlertExecution(ctx, tx, orgID, e); err != nil {
		return err
	}
	if !judgmentEnabled {
		return nil
	}
	if deepJudgmentEvents[e.NativeEventName] && runtimeSessionID != "" {
		entry := continuousJudgmentEntry{EventID: e.EventID, SessionID: runtimeSessionID, TriggerKind: string(judgment.TriggerSessionEnd)}
		if continuous != nil {
			*continuous = append(*continuous, entry)
			return nil
		}
		return insertContinuousJudgmentJobsBatch(ctx, tx, orgID, []continuousJudgmentEntry{entry}, string(judgment.TriggerSessionEvent))
	}
	if continuous != nil {
		if runtimeSessionID == "" || e.NativeEventName == decisionEventName || !continuousJudgmentEvents[e.NativeEventName] {
			return nil
		}
		*continuous = append(*continuous, continuousJudgmentEntry{EventID: e.EventID, SessionID: runtimeSessionID})
		return nil
	}
	return enqueueContinuousJudgmentJob(ctx, tx, orgID, e, runtimeSessionID)
}

// eventOrderKey 让同一 Session 的事件相邻，并按复合键排序，保证并发批次
// 以一致顺序取得行锁。
func eventOrderKey(e runtime.Event) string {
	return e.EndpointID + "\x00" + e.OSUserID + "\x00" + e.AgentInstanceID + "\x00" +
		e.AgentProduct + "\x00" + e.NativeSessionID + "\x00" +
		e.ObservedAt.UTC().Format(time.RFC3339Nano) + "\x00" + e.EventID
}

// ensureSession 只负责取得会话行并推进时间范围，不解释生命周期；生命周期
// 由 Harness 投影或旧产品规则决定。一个批次内同一 Session 只调用一次，
// startedAt/lastEventAt 取该组事件的最小/最大观察时间。
func ensureSession(ctx context.Context, tx pgx.Tx, orgID string, e runtime.Event, startedAt, lastEventAt time.Time) (string, error) {
	now := time.Now()
	startedAt = clampObservedAt(startedAt, now)
	lastEventAt = clampObservedAt(lastEventAt, now)
	if lastEventAt.Before(startedAt) {
		startedAt = lastEventAt
	}
	var sessionID string
	err := tx.QueryRow(ctx, `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id, session_id_source, status, started_at, last_event_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'active', $8, $9)
ON CONFLICT (endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
DO UPDATE SET
  last_event_at = GREATEST(COALESCE(agent_sessions.last_event_at, EXCLUDED.last_event_at), EXCLUDED.last_event_at),
  started_at = LEAST(agent_sessions.started_at, EXCLUDED.started_at)
RETURNING id`,
		orgID, e.EndpointID, e.OSUserID, e.AgentInstanceID, e.AgentProduct,
		e.NativeSessionID, sessionSource(e.SessionIDSource), startedAt, lastEventAt).Scan(&sessionID)
	return sessionID, err
}

// applyLegacyLifecycle 保留非 Harness 产品的既有语义：SessionEnd 结束会话，
// 新 run 覆盖仍打开的旧 run。Harness 不使用这些规则。
func applyLegacyLifecycle(ctx context.Context, tx pgx.Tx, sessionID string, e runtime.Event) error {
	if e.NativeEventName == "SessionEnd" {
		if _, err := tx.Exec(ctx, `
UPDATE agent_sessions SET status = 'ended', ended_at = COALESCE(ended_at, now())
WHERE id = $1`, sessionID); err != nil {
			return err
		}
	}
	if e.SessionRunID == "" {
		return nil
	}
	return upsertLegacySessionRun(ctx, tx, sessionID, e)
}

// upsertLegacySessionRun records a run boundary and closes runs when the session
// ends. A new run id supersedes older still-open runs for the same session.
func upsertLegacySessionRun(ctx context.Context, tx pgx.Tx, sessionID string, e runtime.Event) error {
	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM session_runs WHERE session_id = $1 AND run_id = $2)`,
		sessionID, e.SessionRunID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		if _, err := tx.Exec(ctx, `
UPDATE session_runs SET ended_at = $2, status = 'superseded'
WHERE session_id = $1 AND ended_at IS NULL`,
			sessionID, e.ObservedAt); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
INSERT INTO session_runs (organization_id, session_id, run_id, started_at, status)
VALUES ((SELECT organization_id FROM agent_sessions WHERE id = $1), $1, $2, $3, 'active')
ON CONFLICT (session_id, run_id)
DO UPDATE SET started_at = LEAST(session_runs.started_at, EXCLUDED.started_at)`,
		sessionID, e.SessionRunID, e.ObservedAt); err != nil {
		return err
	}
	if e.NativeEventName == "SessionEnd" {
		if _, err := tx.Exec(ctx, `
UPDATE session_runs SET ended_at = $2, status = 'ended'
WHERE session_id = $1 AND ended_at IS NULL`, sessionID, e.ObservedAt); err != nil {
			return err
		}
	}
	return nil
}

// applyHarnessProjection 读取该 Session 已去重的事件元数据（不读正文），
// 用纯函数重算 run 与 Session 摘要后写回。
func applyHarnessProjection(ctx context.Context, tx pgx.Tx, orgID, sessionID string) error {
	rows, err := tx.Query(ctx, `
SELECT event_id, native_event_name, COALESCE(session_run_id, ''), COALESCE(normalized_fields, '{}'::jsonb), observed_at
FROM runtime_events
WHERE organization_id = $1 AND session_id = $2 AND agent_product = $3
ORDER BY observed_at ASC, event_id ASC`, orgID, sessionID, harnessProduct)
	if err != nil {
		return err
	}
	observations := make([]runtime.HarnessEventObservation, 0, 32)
	for rows.Next() {
		var observation runtime.HarnessEventObservation
		var normalized []byte
		if err := rows.Scan(&observation.EventID, &observation.NativeEventName, &observation.SessionRunID, &normalized, &observation.ObservedAt); err != nil {
			rows.Close()
			return err
		}
		observation.Normalized = normalized
		observation.SourceSeq = storedSourceSeq(normalized)
		observations = append(observations, observation)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	projection := runtime.ProjectHarnessLifecycle(observations)
	if _, err := tx.Exec(ctx, `
UPDATE agent_sessions SET
  status = $2,
  started_at = CASE WHEN $3::timestamptz IS NULL THEN started_at ELSE LEAST(started_at, $3) END,
  last_event_at = GREATEST(COALESCE(last_event_at, $4), $4),
  -- ended_at 只由来源事实决定：恢复产生新 run 后必须清回未知，
  -- 不能让旧结束时间继续挂在 resumed 会话上。
  ended_at = $5,
  -- cwd 只做非空补齐，空值不覆盖已有工作区。
  cwd = COALESCE(NULLIF(cwd, ''), NULLIF($6, ''), cwd)
WHERE organization_id = $1 AND id = $7`,
		orgID, string(projection.Status), nullTime(projection.StartedAt), nullTime(projection.LastEventAt), projection.EndedAt, projection.Cwd, sessionID); err != nil {
		return err
	}
	for _, run := range projection.Runs {
		if _, err := tx.Exec(ctx, `
INSERT INTO session_runs (organization_id, session_id, run_id, started_at, ended_at, status, reason)
VALUES ($1, $2, $3, $4, $5, $6, NULLIF($7, ''))
ON CONFLICT (session_id, run_id) DO UPDATE SET
  started_at = LEAST(session_runs.started_at, EXCLUDED.started_at),
  ended_at = COALESCE(session_runs.ended_at, EXCLUDED.ended_at),
  status = CASE WHEN session_runs.ended_at IS NOT NULL THEN session_runs.status ELSE EXCLUDED.status END,
  -- 投影是权威结果：开始被观察到后必须清掉先前的 partial。
  reason = EXCLUDED.reason`,
			orgID, sessionID, run.RunID, run.StartedAt, run.EndedAt, run.Status, run.Reason); err != nil {
			return err
		}
	}
	return nil
}

// storedSourceSeq 读取标准化字段里的 source_seq；缺失或非法返回 0，
// 表示来源未提供，排序退回时间。
func storedSourceSeq(normalized []byte) int64 {
	if len(normalized) == 0 {
		return 0
	}
	var fields struct {
		SourceSeq json.Number `json:"source_seq"`
	}
	if err := json.Unmarshal(normalized, &fields); err != nil || fields.SourceSeq == "" {
		return 0
	}
	value, err := fields.SourceSeq.Int64()
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func nullTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}
