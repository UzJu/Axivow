package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestSessionTitlesProjectsEarliestPrompt(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-0000000000d1"
	bootstrapOrg(ctx, t, store, orgID, "org-titles", "admin")
	endpoint, err := store.CreateEndpoint(ctx, orgID, inventory.Endpoint{
		Hostname: "host-titles", OS: "darwin", Architecture: "arm64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint: %v", err)
	}

	base := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	// The title is materialized at ingest time, so the test drives the real
	// ingest path (projectSessionMeta) instead of seeding agent_sessions
	// directly. Prompt events use ordinary event names; AxivowOSProbe rows are
	// diverted to the bounded probe table before session creation.
	promptEvent := func(installationID, eventID string, seq int64, native, name string,
		normalized map[string]string, at time.Time) runtime.Event {
		var raw []byte
		if normalized != nil {
			encoded, err := json.Marshal(normalized)
			if err != nil {
				t.Fatalf("编码 normalized_fields: %v", err)
			}
			raw = encoded
		}
		return runtime.Event{
			InstallationID: installationID, EndpointID: endpoint.ID, EventID: eventID, Sequence: seq,
			AgentProduct: "claude-code", Surface: "cli", NativeEventName: name,
			NormalizedJSON: raw, ObservedAt: at, NativeSessionID: native,
			OSUserID: "501", AgentInstanceID: "inst-titles", SessionIDSource: "native",
		}
	}

	events := []runtime.Event{
		// Session A: a probe-like event without prompt around two prompts; the
		// earliest prompt wins even though the later one differs.
		promptEvent("inst-titles", "a-probe-1", 1, "title-a", "PreToolUse", nil, base),
		promptEvent("inst-titles", "a-prompt-1", 2, "title-a", "UserPromptSubmit",
			map[string]string{"prompt": "  first   prompt  "}, base.Add(time.Minute)),
		promptEvent("inst-titles", "a-prompt-2", 3, "title-a", "UserPromptSubmit",
			map[string]string{"prompt": "second prompt"}, base.Add(2*time.Minute)),
		// Session B: only empty / absent prompts; it must get no title.
		promptEvent("inst-titles", "b-empty", 4, "title-b", "UserPromptSubmit",
			map[string]string{"prompt": ""}, base),
		promptEvent("inst-titles", "b-probe", 5, "title-b", "PreToolUse", nil, base.Add(time.Minute)),
		// Session C: equal observed_at, so the smaller sequence is earliest.
		promptEvent("inst-titles", "c-seq-7", 7, "title-c", "UserPromptSubmit",
			map[string]string{"prompt": "higher sequence"}, base.Add(3*time.Minute)),
		promptEvent("inst-titles", "c-seq-3", 3, "title-c", "UserPromptSubmit",
			map[string]string{"prompt": "lower sequence"}, base.Add(3*time.Minute)),
	}
	if _, err := store.IngestEvents(ctx, orgID, events); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}

	// A session in another organization with a prompt must not leak across the
	// organization boundary.
	otherOrg := "00000000-0000-4000-8000-0000000000d2"
	bootstrapOrg(ctx, t, store, otherOrg, "org-titles-other", "admin")
	otherEndpoint, err := store.CreateEndpoint(ctx, otherOrg, inventory.Endpoint{
		Hostname: "host-titles-other", OS: "linux", Architecture: "amd64", Status: inventory.EndpointOnline,
	})
	if err != nil {
		t.Fatalf("CreateEndpoint other: %v", err)
	}
	otherEvent := promptEvent("inst-titles-other", "other-prompt", 1, "title-other",
		"UserPromptSubmit", map[string]string{"prompt": "other org prompt"}, base)
	otherEvent.EndpointID = otherEndpoint.ID
	if _, err := store.IngestEvents(ctx, otherOrg, []runtime.Event{otherEvent}); err != nil {
		t.Fatalf("IngestEvents other: %v", err)
	}

	sessions, _, err := store.ListSessions(ctx, orgID, "", 10, runtime.SessionFilter{})
	if err != nil {
		t.Fatalf("ListSessions: %v", err)
	}
	sessionIDs := make(map[string]string, len(sessions))
	for _, session := range sessions {
		sessionIDs[session.NativeSessionID] = session.ID
	}
	var otherSessionID string
	if err := store.pool.QueryRow(ctx, `
SELECT id::text FROM agent_sessions WHERE organization_id = $1 AND native_session_id = 'title-other'`,
		otherOrg).Scan(&otherSessionID); err != nil {
		t.Fatalf("查询其他组织会话: %v", err)
	}

	// Unknown and non-UUID ids are skipped without error.
	titles, err := store.SessionTitles(ctx, orgID, []string{
		sessionIDs["title-a"], sessionIDs["title-b"], sessionIDs["title-c"], otherSessionID, "not-a-uuid",
		"00000000-0000-4000-8000-0000000000ff",
	})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if len(titles) != 2 {
		t.Fatalf("titles = %+v，期望仅 2 个会话有标题", titles)
	}
	if got := titles[sessionIDs["title-a"]]; got.Text != "first prompt" ||
		!got.PromptAt.Equal(base.Add(time.Minute)) {
		t.Fatalf("session A title = %+v", got)
	}
	if _, ok := titles[sessionIDs["title-b"]]; ok {
		t.Fatalf("session B 只有空/缺失 prompt，不应有标题: %+v", titles[sessionIDs["title-b"]])
	}
	if got := titles[sessionIDs["title-c"]]; got.Text != "lower sequence" {
		t.Fatalf("session C title = %q，期望同 observed_at 下 sequence 最小者", got.Text)
	}
	if _, ok := titles[otherSessionID]; ok {
		t.Fatalf("跨组织会话不应返回标题")
	}
}

// sessionTitleProjectionSQL is the distinct-on projection over prompt-bearing
// events that 00104's partial index was designed for. It guards the index and
// its predicates from drifting; it is not the exact 00106 backfill statement
// (which has no organization_id bound because it runs across all
// organizations). sessionTitlesBatch no longer issues this query — the read
// path uses the stored agent_sessions.first_prompt projection.
const sessionTitleProjectionSQL = `
SELECT DISTINCT ON (session_id)
       session_id::text, normalized_fields->>'prompt', observed_at
FROM runtime_events
WHERE organization_id = $1
  AND session_id IS NOT NULL
  AND session_id = ANY($2::uuid[])
  AND COALESCE(normalized_fields->>'prompt', '') <> ''
ORDER BY session_id, observed_at ASC, sequence ASC`

func TestSessionTitleIndexMatchesProjection(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()

	var def string
	if err := store.pool.QueryRow(ctx, `SELECT indexdef FROM pg_indexes
WHERE schemaname = 'public' AND indexname = 'runtime_events_session_title_idx'`).Scan(&def); err != nil {
		t.Fatalf("查询索引定义: %v", err)
	}
	for _, want := range []string{
		"(organization_id, session_id, observed_at, sequence)",
		"session_id IS NOT NULL",
		"normalized_fields ->> 'prompt'",
		"<> ''",
	} {
		if !strings.Contains(def, want) {
			t.Fatalf("索引定义缺少 %q: %s", want, def)
		}
	}

	// The planner must be able to prove the partial index predicate from the
	// query's identical predicate. Forcing index/order-friendly planning on an
	// empty table keeps this deterministic; a Seq Scan here means the
	// predicates drifted and the index became unusable.
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SET LOCAL enable_seqscan = off`); err != nil {
		t.Fatalf("enable_seqscan: %v", err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL enable_sort = off`); err != nil {
		t.Fatalf("enable_sort: %v", err)
	}
	rows, err := tx.Query(ctx, `EXPLAIN (COSTS OFF)`+sessionTitleProjectionSQL,
		"00000000-0000-4000-8000-0000000000d1",
		sessionTitleUUIDs([]string{"00000000-0000-4000-8000-0000000000d1"}))
	if err != nil {
		t.Fatalf("EXPLAIN: %v", err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatalf("读取 EXPLAIN: %v", err)
		}
		plan.WriteString(line)
		plan.WriteString("\n")
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历 EXPLAIN: %v", err)
	}
	if !strings.Contains(plan.String(), "runtime_events_session_title_idx") {
		t.Fatalf("计划未使用 runtime_events_session_title_idx:\n%s", plan.String())
	}
	if strings.Contains(plan.String(), "Seq Scan") {
		t.Fatalf("计划包含 Seq Scan:\n%s", plan.String())
	}
}
