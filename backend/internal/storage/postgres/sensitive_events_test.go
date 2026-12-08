package postgres

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func TestGetSensitiveEventReturnsUserIDAndSpans(t *testing.T) {
	f := newSensitiveFixture(t)
	fields := `{"_axivow_dlp":{"categories":["pii.email"],"applied":true,"detections":[
		{"category":"pii.email","field":"prompt","count":2,"original":"alice@example.com","truncated":false,
		 "spans":[{"start":0,"end":5},{"start":8,"end":12}]}
	]}}`
	f.insert(t, "evt-1", time.Now().UTC(), "claude.tool", fields)

	got, err := f.store.GetSensitiveEvent(f.ctx, f.orgID, "evt-1")
	if err != nil {
		t.Fatalf("GetSensitiveEvent: %v", err)
	}
	if got.UserID != "501" {
		t.Fatalf("user_id 应来自关联会话的 os_user_id: %q", got.UserID)
	}
	if len(got.Detections) != 1 {
		t.Fatalf("应有 1 条检测: %#v", got.Detections)
	}
	spans := got.Detections[0].Spans
	if len(spans) != 2 || spans[0] != (runtime.SensitiveSpan{Start: 0, End: 5}) ||
		spans[1] != (runtime.SensitiveSpan{Start: 8, End: 12}) {
		t.Fatalf("详情应返回 spans: %#v", spans)
	}
	if got.Detections[0].Original != "alice@example.com" {
		t.Fatalf("GetSensitiveEvent 仍需保留原文样本用于 reveal: %q", got.Detections[0].Original)
	}
}

func TestParseSensitiveEventSpansFiltersInvalid(t *testing.T) {
	var e runtime.SensitiveEvent
	parseSensitiveEvent([]byte(`{"_axivow_dlp":{"categories":["pii.email"],"detections":[
		{"category":"pii.email","field":"prompt","count":3,"spans":[
			{"start":0,"end":5},
			{"start":-1,"end":3},
			{"start":4,"end":4},
			{"start":7,"end":6},
			{"start":1.5,"end":3},
			{"start":"2","end":3},
			{"start":6,"end":9}
		]},
		{"category":"pii.phone","field":"tool_input","count":1}
	]}}`), &e)

	if len(e.Detections) != 2 {
		t.Fatalf("损坏的 span 不应丢弃检测: %#v", e.Detections)
	}
	spans := e.Detections[0].Spans
	if len(spans) != 2 || spans[0] != (runtime.SensitiveSpan{Start: 0, End: 5}) ||
		spans[1] != (runtime.SensitiveSpan{Start: 6, End: 9}) {
		t.Fatalf("只应保留合法 span: %#v", spans)
	}
	if e.Detections[1].Spans == nil || len(e.Detections[1].Spans) != 0 {
		t.Fatalf("缺少 spans 时应为空数组而非 nil: %#v", e.Detections[1].Spans)
	}
	if len(e.Categories) != 1 || e.Categories[0] != "pii.email" {
		t.Fatalf("分类不受 span 解析影响: %#v", e.Categories)
	}
}

func TestParseSensitiveEventSpansCapsAtLimit(t *testing.T) {
	rawSpans := make([]map[string]int, 25)
	for i := range rawSpans {
		rawSpans[i] = map[string]int{"start": i * 2, "end": i*2 + 1}
	}
	fields, err := json.Marshal(map[string]any{
		"_axivow_dlp": map[string]any{
			"categories": []string{"pii.email"},
			"detections": []any{map[string]any{
				"category": "pii.email", "field": "prompt", "count": 25, "spans": rawSpans,
			}},
		},
	})
	if err != nil {
		t.Fatalf("构造字段: %v", err)
	}
	var e runtime.SensitiveEvent
	parseSensitiveEvent(fields, &e)
	if len(e.Detections) != 1 {
		t.Fatalf("应有 1 条检测: %#v", e.Detections)
	}
	if len(e.Detections[0].Spans) != 20 {
		t.Fatalf("spans 应截断到 20 个，得到 %d", len(e.Detections[0].Spans))
	}
}

func TestParseSensitiveEventToleratesMalformedSpans(t *testing.T) {
	var e runtime.SensitiveEvent
	parseSensitiveEvent([]byte(`{"_axivow_dlp":{"categories":["pii.email"],"detections":[
		{"category":"pii.email","field":"prompt","count":1,"spans":"not-an-array"},
		{"category":"pii.phone","field":"tool_input","count":1,"spans":[1,"x",null,{},{"start":1}]}
	]}}`), &e)
	if len(e.Detections) != 2 {
		t.Fatalf("损坏的 spans 不应丢弃事件或检测: %#v", e.Detections)
	}
	for _, detection := range e.Detections {
		if detection.Spans == nil || len(detection.Spans) != 0 {
			t.Fatalf("损坏的 spans 应降级为空数组: %#v", detection.Spans)
		}
	}
}

func TestListSensitiveEventsHandlesGatewayEventWithoutEndpoint(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	var orgID string
	if err := store.pool.QueryRow(ctx,
		`INSERT INTO organizations (name) VALUES ('org-gateway-event') RETURNING id`).Scan(&orgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	observedAt := time.Now().UTC()
	if _, err := store.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, event_id, sequence, agent_product,
   surface, native_event_name, normalized_fields, source, observed_at)
VALUES ($1, 'gateway-install', NULL, 'evt-gateway-1', 1, 'gateway',
        'gateway', 'model.response',
        '{"_axivow_dlp":{"categories":["pii.email"],"applied":false}}', 'gateway', $2)`,
		orgID, observedAt); err != nil {
		t.Fatalf("插入网关事件: %v", err)
	}
	projectTestDlpEvent(t, store, orgID, "gateway-install", "evt-gateway-1", "", "", "gateway", "model.response",
		`{"_axivow_dlp":{"categories":["pii.email"],"applied":false}}`, "", observedAt)

	page, err := store.ListSensitiveEvents(ctx, orgID, runtime.SensitiveEventFilter{})
	if err != nil {
		t.Fatalf("ListSensitiveEvents: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("应返回 1 条网关事件，得到 %d", len(page.Items))
	}
	if page.Items[0].EndpointID != "" {
		t.Fatalf("无端点的网关事件应返回空 endpoint_id，得到 %q", page.Items[0].EndpointID)
	}
}

func TestSensitiveExcerptsPreferDetections(t *testing.T) {
	fields := map[string]any{
		"payload": map[string]any{
			"text": "请联系 [已脱敏:pii.phone] 处理",
			"note": "其他 [已脱敏:pii.email] 内容",
		},
		"_axivow_dlp": map[string]any{"categories": []any{"pii.phone"}},
	}
	detections := []runtime.SensitiveDetection{{Category: "pii.phone", Field: "payload.text", Count: 1}}
	out := sensitiveExcerpts(fields, detections)
	if len(out) == 0 {
		t.Fatal("应提取到脱敏片段")
	}
	if out[0].Field != "payload.text" || !strings.Contains(out[0].Text, "[已脱敏:pii.phone]") {
		t.Fatalf("首个片段应来自命中字段: %#v", out[0])
	}
	for _, excerpt := range out {
		if excerpt.Field == "_axivow_dlp" {
			t.Fatal("不应把 DLP 元数据当作内容片段")
		}
	}
}

func TestSensitiveExcerptsFallbackForLegacyEvents(t *testing.T) {
	fields := map[string]any{
		"prompt": "旧事件 [已脱敏:secret.api_key] 上下文",
	}
	out := sensitiveExcerpts(fields, nil)
	if len(out) != 1 || out[0].Field != "prompt" {
		t.Fatalf("旧事件应按占位符回退提取: %#v", out)
	}
}

func TestExcerptTextKeepsPlaceholderNearby(t *testing.T) {
	prefix := strings.Repeat("前", 600)
	suffix := strings.Repeat("后", 600)
	out := excerptText(prefix+"[已脱敏:pii.phone]"+suffix, 200)
	if !strings.Contains(out, "[已脱敏:pii.phone]") {
		t.Fatalf("截断后仍应保留占位符: %q", out)
	}
	if !strings.HasPrefix(out, "…") || !strings.HasSuffix(out, "…") {
		t.Fatalf("超长文本应带省略标记: %q", out)
	}
}
