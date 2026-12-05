package postgres

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

const sessionMetaOrgA = "00000000-0000-4000-8000-0000000000e1"

type sessionMetaFixture struct {
	store    *Store
	ctx      context.Context
	orgID    string
	endpoint inventory.Endpoint
}

func newSessionMetaFixture(t *testing.T) sessionMetaFixture {
	t.Helper()
	store := newTestStore(t)
	ctx := context.Background()
	bootstrapOrg(ctx, t, store, sessionMetaOrgA, "org-session-meta", "admin")
	endpoint, err := store.CreateEndpoint(ctx, sessionMetaOrgA, inventory.Endpoint{
		Hostname: "host-session-meta", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}
	return sessionMetaFixture{store: store, ctx: ctx, orgID: sessionMetaOrgA, endpoint: endpoint}
}

func sessionMetaEvent(endpointID, installationID, eventID string, seq int64, native, name string,
	at time.Time, normalized map[string]string) runtime.Event {
	var raw []byte
	if normalized != nil {
		raw, _ = json.Marshal(normalized)
	}
	return runtime.Event{
		InstallationID: installationID, EndpointID: endpointID, EventID: eventID, Sequence: seq,
		AgentProduct: "claude-code", Surface: "cli", NativeEventName: name,
		NormalizedJSON: raw, ObservedAt: at, NativeSessionID: native,
		OSUserID: "501", AgentInstanceID: "inst-meta", SessionIDSource: "native",
	}
}

func sessionMetaSessionID(t *testing.T, store *Store, orgID, native string) string {
	t.Helper()
	var id string
	if err := store.pool.QueryRow(context.Background(), `
SELECT id::text FROM agent_sessions
WHERE organization_id = $1 AND native_session_id = $2`, orgID, native).Scan(&id); err != nil {
		t.Fatalf("查询会话 %s: %v", native, err)
	}
	return id
}

func storedSessionMeta(t *testing.T, store *Store, sessionID string) (string, *time.Time, int) {
	t.Helper()
	var prompt string
	var at *time.Time
	var risk int
	if err := store.pool.QueryRow(context.Background(), `
SELECT first_prompt, first_prompt_at, risk_score FROM agent_sessions WHERE id = $1`,
		sessionID).Scan(&prompt, &at, &risk); err != nil {
		t.Fatalf("读取会话读模型 %s: %v", sessionID, err)
	}
	return prompt, at, risk
}

// TestProjectSessionMetaKeepsEarliestPromptAcrossBatches covers out-of-order
// arrival: a later prompt is ingested first and an earlier one in the next
// batch must still win.
func TestProjectSessionMetaKeepsEarliestPromptAcrossBatches(t *testing.T) {
	f := newSessionMetaFixture(t)
	base := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-late", 9, "sess-earliest",
			"UserPromptSubmit", base.Add(5*time.Minute), map[string]string{"prompt": "later prompt"}),
	}); err != nil {
		t.Fatalf("IngestEvents 第一批: %v", err)
	}
	sessionID := sessionMetaSessionID(t, f.store, f.orgID, "sess-earliest")

	// The second batch carries an older observed_at but arrives after the first.
	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-middle", 3, "sess-earliest",
			"UserPromptSubmit", base.Add(3*time.Minute), map[string]string{"prompt": "middle prompt"}),
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-earliest", 1, "sess-earliest",
			"UserPromptSubmit", base.Add(time.Minute), map[string]string{"prompt": "  earliest\n prompt  "}),
	}); err != nil {
		t.Fatalf("IngestEvents 第二批: %v", err)
	}

	prompt, at, _ := storedSessionMeta(t, f.store, sessionID)
	if prompt != "  earliest\n prompt  " {
		t.Fatalf("first_prompt = %q，期望保留最早事件的原始 prompt", prompt)
	}
	if at == nil || !at.Equal(base.Add(time.Minute)) {
		t.Fatalf("first_prompt_at = %v，期望最早观察时间 %v", at, base.Add(time.Minute))
	}

	titles, err := f.store.SessionTitles(f.ctx, f.orgID, []string{sessionID})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	title, ok := titles[sessionID]
	if !ok || title.Text != "earliest prompt" || !title.PromptAt.Equal(base.Add(time.Minute)) {
		t.Fatalf("title = %+v, ok=%v，期望最早 prompt 摘要", title, ok)
	}
}

// TestProjectSessionMetaSkipsEmptyPrompt covers empty, absent and non-prompt
// events: they must not create a title or a first_prompt_at.
func TestProjectSessionMetaSkipsEmptyPrompt(t *testing.T) {
	f := newSessionMetaFixture(t)
	base := time.Date(2026, 12, 2, 13, 0, 0, 0, time.UTC)

	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-empty", 1, "sess-empty",
			"UserPromptSubmit", base, map[string]string{"prompt": ""}),
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-chars", 2, "sess-empty",
			"ModsPromptSubmit", base.Add(time.Minute), map[string]string{"prompt_chars": "5"}),
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "meta-tool", 3, "sess-empty",
			"PreToolUse", base.Add(2*time.Minute), nil),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	sessionID := sessionMetaSessionID(t, f.store, f.orgID, "sess-empty")

	prompt, at, _ := storedSessionMeta(t, f.store, sessionID)
	if prompt != "" || at != nil {
		t.Fatalf("空 prompt 不应固化: prompt=%q at=%v", prompt, at)
	}
	titles, err := f.store.SessionTitles(f.ctx, f.orgID, []string{sessionID})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if _, ok := titles[sessionID]; ok {
		t.Fatalf("空 prompt 会话不应有标题: %+v", titles[sessionID])
	}
}

// TestProjectSessionMetaIsOrganizationScoped verifies the same native session
// id in two organizations keeps separate prompts and never leaks across the
// SessionTitles organization boundary.
func TestProjectSessionMetaIsOrganizationScoped(t *testing.T) {
	f := newSessionMetaFixture(t)
	orgB := "00000000-0000-4000-8000-0000000000e2"
	bootstrapOrg(f.ctx, t, f.store, orgB, "org-session-meta-b", "admin-b")
	endpointB, err := f.store.CreateEndpoint(f.ctx, orgB, inventory.Endpoint{
		Hostname: "host-session-meta-b", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}
	base := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)

	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{
		sessionMetaEvent(f.endpoint.ID, "inst-meta-a", "meta-a", 1, "shared-session",
			"UserPromptSubmit", base, map[string]string{"prompt": "org a prompt"}),
	}); err != nil {
		t.Fatalf("IngestEvents A: %v", err)
	}
	if _, err := f.store.IngestEvents(f.ctx, orgB, []runtime.Event{
		sessionMetaEvent(endpointB.ID, "inst-meta-b", "meta-b", 1, "shared-session",
			"UserPromptSubmit", base, map[string]string{"prompt": "org b prompt"}),
	}); err != nil {
		t.Fatalf("IngestEvents B: %v", err)
	}
	sessionA := sessionMetaSessionID(t, f.store, f.orgID, "shared-session")
	sessionB := sessionMetaSessionID(t, f.store, orgB, "shared-session")
	if sessionA == sessionB {
		t.Fatalf("跨组织会话不应共用行: %q", sessionA)
	}
	if prompt, _, _ := storedSessionMeta(t, f.store, sessionA); prompt != "org a prompt" {
		t.Fatalf("org A first_prompt = %q", prompt)
	}
	if prompt, _, _ := storedSessionMeta(t, f.store, sessionB); prompt != "org b prompt" {
		t.Fatalf("org B first_prompt = %q", prompt)
	}

	titles, err := f.store.SessionTitles(f.ctx, f.orgID, []string{sessionA, sessionB})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if got := titles[sessionA]; got.Text != "org a prompt" {
		t.Fatalf("org A title = %+v", got)
	}
	if _, ok := titles[sessionB]; ok {
		t.Fatalf("跨组织会话不应返回标题")
	}
}

// TestSessionRiskProjectionKeepsHighestMaliciousOrSuspicious covers both save
// paths, the max-only rule, and invalid/unknown session ids.
func TestSessionRiskProjectionKeepsHighestMaliciousOrSuspicious(t *testing.T) {
	f := newSessionMetaFixture(t)
	base := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)

	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{
		sessionMetaEvent(f.endpoint.ID, "inst-meta", "risk-boot", 1, "sess-risk",
			"PreToolUse", base, map[string]string{"tool_name": "Bash"}),
	}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	sessionID := sessionMetaSessionID(t, f.store, f.orgID, "sess-risk")

	save := func(eventID string, verdict judgment.Verdict, score int, target string) {
		t.Helper()
		if _, err := f.store.SaveDirect(f.ctx, judgment.Judgment{
			OrganizationID: f.orgID, EventID: eventID, SessionID: target,
			Status: judgment.StatusSucceeded, Verdict: verdict, RiskScore: score,
			TriggerKind: judgment.TriggerSessionEvent, PromptVersion: judgment.PromptVersion,
			CreatedAt: base.Add(time.Minute), UpdatedAt: base.Add(time.Minute),
		}); err != nil {
			t.Fatalf("SaveDirect %s: %v", eventID, err)
		}
	}

	save("risk-suspicious-60", judgment.VerdictSuspicious, 60, sessionID)
	save("risk-malicious-85", judgment.VerdictMalicious, 85, sessionID)
	save("risk-malicious-40", judgment.VerdictMalicious, 40, sessionID)
	// Benign verdicts never raise the session risk score.
	save("risk-benign-99", judgment.VerdictBenign, 99, sessionID)
	if _, _, risk := storedSessionMeta(t, f.store, sessionID); risk != 85 {
		t.Fatalf("risk_score = %d，期望恶意/可疑最高分 85", risk)
	}

	// Non-UUID and unknown-but-valid session ids are skipped without error and
	// never touch another tenant's session.
	save("risk-native-id", judgment.VerdictMalicious, 100, "native-session-id")
	save("risk-unknown-uuid", judgment.VerdictMalicious, 100, "00000000-0000-4000-8000-0000000000fe")
	if _, _, risk := storedSessionMeta(t, f.store, sessionID); risk != 85 {
		t.Fatalf("非法/未知会话不得改变 risk_score: %d", risk)
	}

	// Worker path: SaveJudgment runs inside a transaction and applies the same
	// monotonic projection.
	if err := f.store.Enqueue(f.ctx, f.orgID, "", "risk-worker-event", sessionID,
		judgment.TriggerSessionEvent, "", false); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	job, err := f.store.ClaimJob(f.ctx)
	if err != nil {
		t.Fatalf("ClaimJob: %v", err)
	}
	if err := f.store.SaveJudgment(f.ctx, job, judgment.Judgment{
		OrganizationID: f.orgID, EventID: job.EventID, SessionID: sessionID,
		Status: judgment.StatusSucceeded, Verdict: judgment.VerdictMalicious, RiskScore: 95,
		TriggerKind: job.TriggerKind, PromptVersion: judgment.PromptVersion,
		CreatedAt: base.Add(2 * time.Minute), UpdatedAt: base.Add(2 * time.Minute),
	}); err != nil {
		t.Fatalf("SaveJudgment: %v", err)
	}
	if _, _, risk := storedSessionMeta(t, f.store, sessionID); risk != 95 {
		t.Fatalf("risk_score = %d，期望 worker 路径写入 95", risk)
	}

	// The read model is what list/detail/tree now serve.
	got, err := f.store.GetAgentSession(f.ctx, f.orgID, sessionID)
	if err != nil {
		t.Fatalf("GetAgentSession: %v", err)
	}
	if got.RiskScore != 95 {
		t.Fatalf("GetAgentSession risk = %d，期望 95", got.RiskScore)
	}
	sessions, _, err := f.store.ListSessions(f.ctx, f.orgID, "", 10, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	if len(sessions) != 1 || sessions[0].RiskScore != 95 {
		t.Fatalf("ListSessions = %+v，期望 risk_score 95", sessions)
	}
	tree, err := f.store.SessionTree(f.ctx, f.orgID, 10)
	if err != nil {
		t.Fatalf("SessionTree: %v", err)
	}
	found := false
	for _, ep := range tree.Endpoints {
		for _, user := range ep.Users {
			for _, agent := range user.Agents {
				for _, session := range agent.Sessions {
					if session.ID == sessionID {
						found = true
						if session.RiskScore != 95 {
							t.Fatalf("SessionTree risk = %d，期望 95", session.RiskScore)
						}
					}
				}
			}
		}
	}
	if !found {
		t.Fatalf("SessionTree 未包含会话 %s", sessionID)
	}
}

// gooseSection extracts one -- +goose section body from a migration file.
func gooseSection(t *testing.T, path, section string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取迁移 %s: %v", path, err)
	}
	current := ""
	var lines []string
	for _, line := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.EqualFold(trimmed, "-- +goose Up"):
			current = "up"
			continue
		case strings.EqualFold(trimmed, "-- +goose Down"):
			current = "down"
			continue
		case strings.HasPrefix(trimmed, "-- +goose"):
			continue
		}
		if current == section {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		t.Fatalf("迁移 %s 缺少 %s 段", path, section)
	}
	return strings.Join(lines, "\n")
}

func execMigrationBody(t *testing.T, ctx context.Context, store *Store, body string) {
	t.Helper()
	for _, statement := range strings.Split(body, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := store.pool.Exec(ctx, statement); err != nil {
			t.Fatalf("执行迁移语句失败: %v\n%s", err, statement)
		}
	}
}

// TestSessionMetaMigrationBackfill verifies migration 00106 backfills
// first_prompt/first_prompt_at from the earliest prompt event and risk_score
// from the highest malicious/suspicious judgment, tenant-scoped, while ignoring
// native session ids. It executes the migration's own Up/Down SQL.
func TestSessionMetaMigrationBackfill(t *testing.T) {
	f := newSessionMetaFixture(t)
	ctx := f.ctx
	const migrationPath = "../../../migrations/00106_session_meta_projection.sql"

	// Start from the pre-migration shape.
	if _, err := f.store.pool.Exec(ctx, `
ALTER TABLE agent_sessions
    DROP COLUMN IF EXISTS risk_score,
    DROP COLUMN IF EXISTS first_prompt_at,
    DROP COLUMN IF EXISTS first_prompt`); err != nil {
		t.Fatalf("移除新列: %v", err)
	}

	base := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	insertSession := func(orgID, endpointID, native string, started time.Time) string {
		t.Helper()
		var id string
		if err := f.store.pool.QueryRow(ctx, `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id,
   session_id_source, status, started_at)
VALUES ($1, $2, '501', 'inst-backfill', 'claude-code', $3, 'native', 'active', $4)
RETURNING id::text`, orgID, endpointID, native, started).Scan(&id); err != nil {
			t.Fatalf("插入会话 %s: %v", native, err)
		}
		return id
	}
	insertEvent := func(orgID, endpointID, sessionID, eventID string, seq int64, prompt *string, at time.Time) {
		t.Helper()
		var normalized any
		if prompt != nil {
			raw, err := json.Marshal(map[string]string{"prompt": *prompt})
			if err != nil {
				t.Fatalf("编码 prompt: %v", err)
			}
			normalized = string(raw)
		}
		if _, err := f.store.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, observed_at)
VALUES ($1, 'inst-backfill', $2, $3, $4, $5, 'claude-code', 'cli', 'UserPromptSubmit', $6::jsonb, $7)`,
			orgID, endpointID, sessionID, eventID, seq, normalized, at); err != nil {
			t.Fatalf("插入事件 %s: %v", eventID, err)
		}
	}
	insertJudgment := func(orgID, eventID, sessionID string, verdict string, score int) {
		t.Helper()
		if _, err := f.store.pool.Exec(ctx, `
INSERT INTO runtime_judgments
  (organization_id, event_id, session_id, status, verdict, risk_score, trigger_kind)
VALUES ($1, $2, $3, 'succeeded', $4, $5, 'session_event')`,
			orgID, eventID, sessionID, verdict, score); err != nil {
			t.Fatalf("插入研判 %s: %v", eventID, err)
		}
	}
	empty := ""
	earliest := "  earliest\n  prompt  "
	sessionA := insertSession(f.orgID, f.endpoint.ID, "backfill-a", base)
	// Insert the later prompt first so the backfill has to order, not just take
	// the first row.
	insertEvent(f.orgID, f.endpoint.ID, sessionA, "bf-later", 5, &empty, base.Add(5*time.Minute))
	insertEvent(f.orgID, f.endpoint.ID, sessionA, "bf-earliest", 1, &earliest, base.Add(time.Minute))
	insertEvent(f.orgID, f.endpoint.ID, sessionA, "bf-empty", 2, &empty, base)

	sessionB := insertSession(f.orgID, f.endpoint.ID, "backfill-b", base)
	insertEvent(f.orgID, f.endpoint.ID, sessionB, "bf-b-empty", 1, &empty, base)

	orgB := "00000000-0000-4000-8000-0000000000e2"
	bootstrapOrg(ctx, t, f.store, orgB, "org-backfill-b", "admin-b")
	endpointB, err := f.store.CreateEndpoint(ctx, orgB, inventory.Endpoint{
		Hostname: "host-backfill-b", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint B: %v", err)
	}
	sessionCross := insertSession(orgB, endpointB.ID, "backfill-cross", base)

	insertJudgment(f.orgID, "bf-risk-1", sessionA, "malicious", 40)
	insertJudgment(f.orgID, "bf-risk-2", sessionA, "suspicious", 85)
	insertJudgment(f.orgID, "bf-risk-3", sessionA, "benign", 99)
	// Native session ids are not internal ids and must be ignored.
	insertJudgment(f.orgID, "bf-risk-native", "backfill-a", "malicious", 100)
	// Same session UUID but a different organization's judgment must not apply.
	insertJudgment(f.orgID, "bf-risk-cross", sessionCross, "malicious", 100)

	execMigrationBody(t, ctx, f.store, gooseSection(t, migrationPath, "up"))

	if prompt, at, risk := storedSessionMeta(t, f.store, sessionA); prompt != earliest ||
		at == nil || !at.Equal(base.Add(time.Minute)) {
		t.Fatalf("回填 session A = (%q, %v)，期望最早原始 prompt 与时间", prompt, at)
	} else if risk != 85 {
		t.Fatalf("回填 session A risk = %d，期望 85", risk)
	}
	if prompt, at, risk := storedSessionMeta(t, f.store, sessionB); prompt != "" || at != nil || risk != 0 {
		t.Fatalf("回填 session B = (%q, %v, %d)，期望空", prompt, at, risk)
	}
	if prompt, _, risk := storedSessionMeta(t, f.store, sessionCross); prompt != "" || risk != 0 {
		t.Fatalf("跨组织回填泄漏: prompt=%q risk=%d", prompt, risk)
	}

	// Down removes the columns and changes nothing else.
	execMigrationBody(t, ctx, f.store, gooseSection(t, migrationPath, "down"))
	var columns int
	if err := f.store.pool.QueryRow(ctx, `
SELECT COUNT(*) FROM information_schema.columns
WHERE table_schema = 'public' AND table_name = 'agent_sessions'
  AND column_name IN ('first_prompt', 'first_prompt_at', 'risk_score')`).Scan(&columns); err != nil {
		t.Fatalf("查询列: %v", err)
	}
	if columns != 0 {
		t.Fatalf("Down 后仍有 %d 个新列", columns)
	}
}
