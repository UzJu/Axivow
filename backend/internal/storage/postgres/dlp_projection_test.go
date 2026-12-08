package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// projectTestDlpEvent 模拟 IngestEvents 末尾的投影步骤：测试直接写入原始
// runtime_events 后，调用同一个生产投影函数维护读模型，避免测试绕过真实
// 写入路径。原始行必须已存在（读模型对 runtime_events 有级联外键）。
func projectTestDlpEvent(t *testing.T, store *Store, orgID, installationID, eventID, endpointID, sessionID, product, nativeName string, fieldsJSON, payloadJSON string, observedAt time.Time) {
	t.Helper()
	ctx := context.Background()
	tx, err := store.pool.Begin(ctx)
	if err != nil {
		t.Fatalf("开启投影事务: %v", err)
	}
	defer tx.Rollback(ctx)
	event := runtime.Event{
		InstallationID:  installationID,
		EndpointID:      endpointID,
		EventID:         eventID,
		AgentProduct:    product,
		NativeEventName: nativeName,
		NormalizedJSON:  []byte(fieldsJSON),
		ObservedAt:      observedAt,
	}
	if payloadJSON != "" {
		event.NativePayload = []byte(payloadJSON)
	}
	in := ingestProjectionInput{orgID: orgID, events: []runtime.Event{event}}
	if sessionID != "" {
		in.sessionIDByEvent = map[string]string{eventKey(installationID, eventID): sessionID}
	}
	if err := projectDlpEvents(ctx, tx, in); err != nil {
		t.Fatalf("projectDlpEvents: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("提交投影事务: %v", err)
	}
}

func newDlpTestEndpoint(t *testing.T, store *Store, orgID, hostname string) string {
	t.Helper()
	var endpointID string
	if err := store.pool.QueryRow(context.Background(),
		`INSERT INTO endpoints (organization_id, hostname, os, architecture)
		 VALUES ($1, $2, 'darwin', 'arm64') RETURNING id`, orgID, hostname).Scan(&endpointID); err != nil {
		t.Fatalf("插入 endpoint: %v", err)
	}
	return endpointID
}

func insertRawDlpRuntimeEvent(t *testing.T, store *Store, orgID, installationID, endpointID, sessionID, eventID, nativeName, fieldsJSON string, observedAt time.Time) {
	t.Helper()
	var endpointArg, sessionArg any
	if endpointID != "" {
		endpointArg = endpointID
	}
	if sessionID != "" {
		sessionArg = sessionID
	}
	if _, err := store.pool.Exec(context.Background(), `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, session_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, observed_at)
VALUES ($1, $2, $3, $4, $5, 1, 'claude-code', 'hook', $6, $7::jsonb, $8)`,
		orgID, installationID, endpointArg, sessionArg, eventID, nativeName, fieldsJSON, observedAt); err != nil {
		t.Fatalf("插入原始事件 %s: %v", eventID, err)
	}
}

// IngestEvents 在同一事务内维护 runtime_dlp_events：DLP 事件写入读模型，
// 普通事件不写入；重复上报保持幂等，且 session 绑定来自本批次的会话归属。
func TestProjectDlpEventsStoresReadModelRow(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000105"
	bootstrapOrg(ctx, t, store, orgID, "org-dlp", "admin")
	endpointID := newDlpTestEndpoint(t, store, orgID, "host-dlp")

	now := time.Now().UTC().Add(-time.Minute)
	dlpEvent := runtime.Event{
		InstallationID:  "inst-dlp",
		EndpointID:      endpointID,
		EventID:         "dlp-1",
		Sequence:        1,
		AgentProduct:    "claude-code",
		Surface:         "hook",
		NativeEventName: "PostToolUse",
		NormalizedJSON: []byte(`{"prompt":"联系 a@b.c",
			"_axivow_dlp":{"categories":["pii.email","pii.email"],"applied":true,
			  "detections":[{"category":"pii.email","field":"prompt","count":1,"original":"a@b.c"}]}}`),
		NativePayload:   []byte(`{"raw":true}`),
		ObservedAt:      now,
		NativeSessionID: "sess-dlp",
		OSUserID:        "501",
		AgentInstanceID: "inst-1",
	}
	plainEvent := runtime.Event{
		InstallationID:  "inst-dlp",
		EndpointID:      endpointID,
		EventID:         "plain-1",
		Sequence:        2,
		AgentProduct:    "claude-code",
		Surface:         "hook",
		NativeEventName: "PostToolUse",
		NormalizedJSON:  []byte(`{"prompt":"no dlp metadata"}`),
		ObservedAt:      now.Add(time.Second),
		NativeSessionID: "sess-dlp",
		OSUserID:        "501",
		AgentInstanceID: "inst-1",
	}
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{dlpEvent, plainEvent}); err != nil || n != 2 {
		t.Fatalf("首次摄入 n=%d err=%v", n, err)
	}

	var (
		action, product, nativeName, endpointDst, sessionDst string
		categories                                           []string
		normalized, payload                                  []byte
	)
	if err := store.pool.QueryRow(ctx, `
SELECT action, categories, agent_product, native_event_name,
       COALESCE(endpoint_id::text,''), COALESCE(session_id::text,''),
       normalized_fields, native_payload_json
FROM runtime_dlp_events WHERE organization_id = $1 AND event_id = 'dlp-1'`, orgID).Scan(
		&action, &categories, &product, &nativeName, &endpointDst, &sessionDst,
		&normalized, &payload); err != nil {
		t.Fatalf("读取读模型行: %v", err)
	}
	if action != "applied" {
		t.Fatalf("action 应为 applied，得到 %q", action)
	}
	if len(categories) != 2 || categories[0] != "pii.email" || categories[1] != "pii.email" {
		t.Fatalf("categories 应保留重复项，得到 %#v", categories)
	}
	if product != "claude-code" || nativeName != "PostToolUse" {
		t.Fatalf("产品/事件名不符: %q %q", product, nativeName)
	}
	if endpointDst != endpointID {
		t.Fatalf("endpoint_id 应为 %s，得到 %s", endpointID, endpointDst)
	}
	if sessionDst == "" {
		t.Fatal("session_id 应来自本批次会话绑定，不应为空")
	}
	if !strings.Contains(string(normalized), "_axivow_dlp") || len(payload) == 0 {
		t.Fatalf("读模型应保留 normalized_fields 与 native_payload_json: normalized=%s payload=%s", normalized, payload)
	}

	var projected int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_dlp_events WHERE organization_id = $1`, orgID).Scan(&projected); err != nil {
		t.Fatalf("统计读模型: %v", err)
	}
	if projected != 1 {
		t.Fatalf("普通事件不应进入读模型，期望 1 行，得到 %d", projected)
	}

	// 重复上报同一事件：原始行与读模型都保持单行。
	if n, err := store.IngestEvents(ctx, orgID, []runtime.Event{dlpEvent}); err != nil || n != 0 {
		t.Fatalf("重复摄入 n=%d err=%v", n, err)
	}
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_dlp_events WHERE organization_id = $1`, orgID).Scan(&projected); err != nil {
		t.Fatalf("重复摄入后统计: %v", err)
	}
	if projected != 1 {
		t.Fatalf("重复摄入后读模型应仍为 1 行，得到 %d", projected)
	}
}

// 损坏的 `_axivow_dlp` 元数据只降级读模型字段，不丢弃事件行。
func TestProjectDlpEventsToleratesMalformedMetadata(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000106"
	bootstrapOrg(ctx, t, store, orgID, "org-dlp-malformed", "admin")
	endpointID := newDlpTestEndpoint(t, store, orgID, "host-dlp-malformed")

	now := time.Now().UTC().Add(-time.Minute)
	events := []runtime.Event{
		{
			InstallationID: "inst-dlp-malformed", EndpointID: endpointID, EventID: "bad-categories", Sequence: 1,
			AgentProduct: "claude-code", Surface: "hook", NativeEventName: "PostToolUse",
			NormalizedJSON: []byte(`{"_axivow_dlp":{"categories":"not-an-array","applied":false}}`),
			ObservedAt:     now,
		},
		{
			InstallationID: "inst-dlp-malformed", EndpointID: endpointID, EventID: "null-meta", Sequence: 2,
			AgentProduct: "claude-code", Surface: "hook", NativeEventName: "PostToolUse",
			NormalizedJSON: []byte(`{"_axivow_dlp":null}`),
			ObservedAt:     now.Add(time.Second),
		},
	}
	if n, err := store.IngestEvents(ctx, orgID, events); err != nil || n != 2 {
		t.Fatalf("摄入损坏元数据事件 n=%d err=%v", n, err)
	}

	rows, err := store.pool.Query(ctx, `
SELECT event_id, action, categories FROM runtime_dlp_events
WHERE organization_id = $1 ORDER BY event_id`, orgID)
	if err != nil {
		t.Fatalf("读取读模型: %v", err)
	}
	defer rows.Close()
	got := map[string]struct {
		action     string
		categories []string
	}{}
	for rows.Next() {
		var eventID, action string
		var categories []string
		if err := rows.Scan(&eventID, &action, &categories); err != nil {
			t.Fatalf("扫描读模型: %v", err)
		}
		got[eventID] = struct {
			action     string
			categories []string
		}{action, categories}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("遍历读模型: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("损坏元数据事件仍应进入读模型，得到 %d 行: %#v", len(got), got)
	}
	for _, eventID := range []string{"bad-categories", "null-meta"} {
		row, ok := got[eventID]
		if !ok {
			t.Fatalf("缺少事件 %s 的投影行", eventID)
		}
		if row.action != "detected" {
			t.Fatalf("%s 的 action 应为 detected，得到 %q", eventID, row.action)
		}
		if len(row.categories) != 0 {
			t.Fatalf("%s 的 categories 应为空，得到 %#v", eventID, row.categories)
		}
	}
}

// 回填语句位于迁移文件中，测试直接执行该语句两遍验证幂等与派生字段。
func TestRuntimeDlpEventsBackfillIsIdempotent(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000107"
	bootstrapOrg(ctx, t, store, orgID, "org-dlp-backfill", "admin")
	endpointID := newDlpTestEndpoint(t, store, orgID, "host-dlp-backfill")
	var sessionID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_sessions
  (organization_id, endpoint_id, os_user_id, agent_instance_id, agent_product, native_session_id)
VALUES ($1, $2, '501', 'inst-1', 'claude-code', 'sess-backfill') RETURNING id`,
		orgID, endpointID).Scan(&sessionID); err != nil {
		t.Fatalf("插入会话: %v", err)
	}

	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	insertRawDlpRuntimeEvent(t, store, orgID, "inst-backfill", endpointID, sessionID, "evt-legacy", "PostToolUse",
		`{"_axivow_dlp":{"categories":["pii.email","pii.phone"],"applied":true}}`, base)
	insertRawDlpRuntimeEvent(t, store, orgID, "inst-backfill", endpointID, sessionID, "evt-plain", "PostToolUse",
		`{"prompt":"no dlp metadata"}`, base.Add(time.Second))

	stmt := dlpBackfillStatement(t)
	for i := 0; i < 2; i++ {
		if _, err := store.pool.Exec(ctx, stmt); err != nil {
			t.Fatalf("第 %d 次执行回填: %v", i+1, err)
		}
	}

	var (
		count              int
		action, eventID    string
		categories         []string
		projectedSessionID string
	)
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_dlp_events WHERE organization_id = $1`, orgID).Scan(&count); err != nil {
		t.Fatalf("统计回填行: %v", err)
	}
	if count != 1 {
		t.Fatalf("回填应只投影 DLP 事件且幂等，得到 %d 行", count)
	}
	if err := store.pool.QueryRow(ctx, `
SELECT event_id, action, categories, COALESCE(session_id::text,'')
FROM runtime_dlp_events WHERE organization_id = $1`, orgID).Scan(
		&eventID, &action, &categories, &projectedSessionID); err != nil {
		t.Fatalf("读取回填行: %v", err)
	}
	if eventID != "evt-legacy" || action != "applied" {
		t.Fatalf("回填派生字段不符: event=%s action=%s", eventID, action)
	}
	if len(categories) != 2 || categories[0] != "pii.email" || categories[1] != "pii.phone" {
		t.Fatalf("回填 categories 不符: %#v", categories)
	}
	if projectedSessionID != sessionID {
		t.Fatalf("回填 session_id 应为 %s，得到 %s", sessionID, projectedSessionID)
	}

	// 原始行保持不变。
	var rawCount int
	if err := store.pool.QueryRow(ctx,
		`SELECT count(*) FROM runtime_events WHERE organization_id = $1`, orgID).Scan(&rawCount); err != nil {
		t.Fatalf("统计原始行: %v", err)
	}
	if rawCount != 2 {
		t.Fatalf("回填不得删除/修改原始行，期望 2 行，得到 %d", rawCount)
	}
}

func dlpBackfillStatement(t *testing.T) string {
	t.Helper()
	content, err := os.ReadFile("../../../migrations/00105_runtime_dlp_events.sql")
	if err != nil {
		t.Fatalf("读取迁移文件: %v", err)
	}
	for _, block := range strings.Split(string(content), "-- +goose StatementBegin") {
		end := strings.Index(block, "-- +goose StatementEnd")
		if end < 0 {
			continue
		}
		stmt := block[:end]
		if strings.Contains(stmt, "INSERT INTO runtime_dlp_events") {
			return stmt
		}
	}
	t.Fatal("迁移文件中未找到 runtime_dlp_events 回填语句")
	return ""
}

// reveal 依赖读模型保留的 detections[].original；跨组织与无 DLP 元数据的事件
// 都必须返回 ErrNotFound。
func TestGetSensitiveEventReturnsCapturedOriginal(t *testing.T) {
	f := newSensitiveFixture(t)
	base := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	f.insert(t, "evt-reveal", base, "claude.tool",
		`{"prompt":"联系 [已脱敏:pii.email]","_axivow_dlp":{"categories":["pii.email"],"applied":true,
		  "detections":[{"category":"pii.email","field":"prompt","count":1,"original":"alice@example.com","truncated":false}]}}`)
	f.insert(t, "evt-plain", base.Add(time.Second), "claude.tool", `{"prompt":"no dlp metadata"}`)

	event, err := f.store.GetSensitiveEvent(f.ctx, f.orgID, "evt-reveal")
	if err != nil {
		t.Fatalf("GetSensitiveEvent: %v", err)
	}
	if len(event.Detections) != 1 || event.Detections[0].Original != "alice@example.com" {
		t.Fatalf("reveal 应读到原始样本: %#v", event.Detections)
	}
	if len(event.Categories) != 1 || event.Categories[0] != "pii.email" {
		t.Fatalf("categories 不符: %#v", event.Categories)
	}

	if _, err := f.store.GetSensitiveEvent(f.ctx, f.orgID, "evt-plain"); err != runtime.ErrNotFound {
		t.Fatalf("无 DLP 元数据的事件应返回 ErrNotFound，得到 %v", err)
	}

	// 跨组织：其他组织的事件 ID 在当前组织不可见。
	var otherOrg string
	if err := f.store.pool.QueryRow(f.ctx,
		`INSERT INTO organizations (name) VALUES ('org-sensitive-other') RETURNING id`).Scan(&otherOrg); err != nil {
		t.Fatalf("插入其他组织: %v", err)
	}
	insertRawDlpRuntimeEvent(t, f.store, otherOrg, "inst-other", f.endpointID, f.sessionID, "evt-other-only", "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"],"applied":true}}`, base)
	projectTestDlpEvent(t, f.store, otherOrg, "inst-other", "evt-other-only", f.endpointID, f.sessionID, "claude-code", "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.phone"],"applied":true}}`, "", base)
	if _, err := f.store.GetSensitiveEvent(f.ctx, otherOrg, "evt-other-only"); err != nil {
		t.Fatalf("其他组织自己的事件应可读取: %v", err)
	}
	if _, err := f.store.GetSensitiveEvent(f.ctx, f.orgID, "evt-other-only"); err != runtime.ErrNotFound {
		t.Fatalf("跨组织读取应返回 ErrNotFound，得到 %v", err)
	}
	if _, err := f.store.GetSensitiveEvent(f.ctx, f.orgID, "evt-missing"); err != runtime.ErrNotFound {
		t.Fatalf("不存在的事件应返回 ErrNotFound，得到 %v", err)
	}
}

// 保留期清理删除原始 runtime_events 行时，读模型行通过级联外键同步删除，
// 敏感信息页不会展示超过保留期的数据。
func TestRuntimeDlpEventsCascadeOnRawDelete(t *testing.T) {
	f := newSensitiveFixture(t)
	f.insert(t, "evt-expire", time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC), "claude.tool",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":true}}`)

	var projected int
	if err := f.store.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM runtime_dlp_events WHERE organization_id = $1`, f.orgID).Scan(&projected); err != nil {
		t.Fatalf("统计读模型: %v", err)
	}
	if projected != 1 {
		t.Fatalf("读模型应有 1 行，得到 %d", projected)
	}
	if _, err := f.store.pool.Exec(f.ctx,
		`DELETE FROM runtime_events WHERE organization_id = $1 AND event_id = 'evt-expire'`, f.orgID); err != nil {
		t.Fatalf("删除原始事件: %v", err)
	}
	if err := f.store.pool.QueryRow(f.ctx,
		`SELECT count(*) FROM runtime_dlp_events WHERE organization_id = $1`, f.orgID).Scan(&projected); err != nil {
		t.Fatalf("删除后统计读模型: %v", err)
	}
	if projected != 0 {
		t.Fatalf("删除原始行后读模型应级联清空，得到 %d", projected)
	}
}

// 纯函数语义：动作判定复刻 jsonb `->>'applied'` 的文本比较，类别展开容忍
// 损坏结构并保留重复项。
func TestDlpMetaFromNormalizedSemantics(t *testing.T) {
	cases := []struct {
		name       string
		normalized string
		wantOK     bool
		wantAction string
		wantCats   []string
	}{
		{"missing-key", `{"prompt":"x"}`, false, "", nil},
		{"empty", ``, false, "", nil},
		{"applied-bool", `{"_axivow_dlp":{"applied":true,"categories":["a"]}}`, true, "applied", []string{"a"}},
		{"applied-string", `{"_axivow_dlp":{"applied":"true"}}`, true, "applied", []string{}},
		{"applied-false", `{"_axivow_dlp":{"applied":false}}`, true, "detected", []string{}},
		{"applied-missing", `{"_axivow_dlp":{}}`, true, "detected", []string{}},
		{"categories-duplicates", `{"_axivow_dlp":{"categories":["a","a","b"]}}`, true, "detected", []string{"a", "a", "b"}},
		{"categories-not-array", `{"_axivow_dlp":{"categories":"a"}}`, true, "detected", []string{}},
		{"meta-not-object", `{"_axivow_dlp":"broken"}`, true, "detected", []string{}},
		{"top-level-array-key", `["_axivow_dlp"]`, true, "detected", []string{}},
		{"top-level-array-no-key", `["other"]`, false, "", nil},
		{"top-level-string", `"text"`, false, "", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			action, categories, ok := dlpMetaFromNormalized([]byte(tc.normalized))
			if ok != tc.wantOK {
				t.Fatalf("ok=%v，期望 %v", ok, tc.wantOK)
			}
			if !ok {
				return
			}
			if action != tc.wantAction {
				t.Fatalf("action=%q，期望 %q", action, tc.wantAction)
			}
			if strings.Join(categories, ",") != strings.Join(tc.wantCats, ",") {
				t.Fatalf("categories=%#v，期望 %#v", categories, tc.wantCats)
			}
		})
	}
}
