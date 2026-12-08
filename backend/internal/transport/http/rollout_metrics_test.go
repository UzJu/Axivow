package httptransport

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
)

func sampleRolloutMetrics() rollout.MetricsSnapshot {
	return rollout.MetricsSnapshot{
		Rollouts: map[inventory.RolloutStatus]int64{
			inventory.RolloutActive: 2,
			inventory.RolloutPaused: 1,
		},
		Targets: map[inventory.RolloutTargetStatus]int64{
			inventory.RolloutTargetFailed:   1,
			inventory.RolloutTargetVerified: 4,
		},
		Waves: map[inventory.WaveStatus]int64{
			inventory.WaveActive: 1,
		},
		Pauses: map[string]int64{
			"window_elapsed":             2,
			"failure_threshold_exceeded": 1,
		},
		Upgrade: rollout.UpgradeDuration{Count: 4, P50Seconds: 25, P95Seconds: 89.5, MaxSeconds: 100},
	}
}

func sampleRolloutMetricsRequest() *http.Request {
	return httptest.NewRequest(http.MethodGet, "/metrics", nil)
}

func TestRolloutMetricsRendersTextFormat(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{metrics: sampleRolloutMetrics()}}
	rec := httptest.NewRecorder()
	s.handleRolloutMetrics(rec, sampleRolloutMetricsRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/plain; version=0.0.4; charset=utf-8" {
		t.Fatalf("Content-Type = %q", got)
	}
	body := rec.Body.String()
	wantLines := []string{
		"agent_rollout_rollouts{status=\"active\"} 2",
		"agent_rollout_rollouts{status=\"paused\"} 1",
		"agent_rollout_rollouts{status=\"completed\"} 0",
		"agent_rollout_rollouts{status=\"aborted\"} 0",
		"agent_rollout_rollouts{status=\"rolled_back\"} 0",
		"agent_rollout_targets{status=\"failed\"} 1",
		"agent_rollout_targets{status=\"verified\"} 4",
		"agent_rollout_targets{status=\"skipped\"} 0",
		"agent_rollout_waves{status=\"active\"} 1",
		"agent_rollout_waves{status=\"failed\"} 0",
		"agent_rollout_paused{reason=\"failure_threshold_exceeded\"} 1",
		"agent_rollout_paused{reason=\"window_elapsed\"} 2",
		"agent_rollout_upgrade_seconds{quantile=\"0.5\"} 25",
		"agent_rollout_upgrade_seconds{quantile=\"0.95\"} 89.5",
		"agent_rollout_upgrade_seconds_max 100",
		"agent_rollout_upgrade_verified_total 4",
	}
	for _, line := range wantLines {
		if !strings.Contains(body, line+"\n") {
			t.Fatalf("输出缺少行 %q\n实际输出:\n%s", line, body)
		}
	}
	// 暂停原因必须按字典序输出，避免面板频繁抖动。
	if strings.Index(body, "reason=\"failure_threshold_exceeded\"") > strings.Index(body, "reason=\"window_elapsed\"") {
		t.Fatalf("暂停原因未按字典序输出:\n%s", body)
	}
	assertPrometheusTextFormat(t, body)
}

func TestRolloutMetricsEmptySnapshotRendersZeros(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{metrics: rollout.MetricsSnapshot{}}}
	rec := httptest.NewRecorder()
	s.handleRolloutMetrics(rec, sampleRolloutMetricsRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	body := rec.Body.String()
	for _, status := range rollout.AllRolloutStatuses {
		want := `agent_rollout_rollouts{status="` + string(status) + `"} 0`
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("空快照缺少 0 值状态行 %q\n实际输出:\n%s", want, body)
		}
	}
	for _, status := range rollout.AllTargetStatuses {
		want := `agent_rollout_targets{status="` + string(status) + `"} 0`
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("空快照缺少 0 值状态行 %q", want)
		}
	}
	for _, status := range rollout.AllWaveStatuses {
		want := `agent_rollout_waves{status="` + string(status) + `"} 0`
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("空快照缺少 0 值状态行 %q", want)
		}
	}
	if strings.Contains(body, "agent_rollout_paused{") {
		t.Fatalf("没有暂停原因时不应输出暂停样本:\n%s", body)
	}
	if !strings.Contains(body, "agent_rollout_upgrade_seconds{quantile=\"0.5\"} 0\n") {
		t.Fatalf("空快照 P50 应为 0:\n%s", body)
	}
	assertPrometheusTextFormat(t, body)
}

func TestRolloutMetricsRedactsCustomPauseReasons(t *testing.T) {
	// pause_reason 可由管理员通过 POST /pause 自由填写；/metrics 无认证，
	// 因此 handler 必须只输出有界标签，不能泄露备注原文或控制字符。
	customOne := "maintenance: 张三's window"
	customTwo := "line1\nline2\r\t"
	s := &server{rollouts: &fakeRolloutAPI{metrics: rollout.MetricsSnapshot{Pauses: map[string]int64{
		customOne:                        1,
		customTwo:                        1,
		"":                               1,
		rollout.PauseReasonFailureRate:   1,
		rollout.PauseReasonWindowElapsed: 2,
	}}}}
	rec := httptest.NewRecorder()
	s.handleRolloutMetrics(rec, sampleRolloutMetricsRequest())

	if rec.Code != http.StatusOK {
		t.Fatalf("状态码 = %d，期望 200", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `agent_rollout_paused{reason="manual"} 3`) {
		t.Fatalf("自定义/空原因应合并为 manual=3:\n%s", body)
	}
	for _, want := range []string{
		`agent_rollout_paused{reason="failure_threshold_exceeded"} 1`,
		`agent_rollout_paused{reason="window_elapsed"} 2`,
	} {
		if !strings.Contains(body, want+"\n") {
			t.Fatalf("系统暂停原因应保留原值 %q:\n%s", want, body)
		}
	}
	for _, leaked := range []string{"maintenance", "张三", "line1", "line2", "\r", "\t"} {
		if strings.Contains(body, leaked) {
			t.Fatalf("用户暂停备注泄露到指标输出 (%q):\n%s", leaked, body)
		}
	}
	assertPrometheusTextFormat(t, body)
}

func TestEscapeLabelValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{`plain`, `plain`},
		{`a"b`, `a\"b`},
		{`a\b`, `a\\b`},
		{"a\nb", `a\nb`},
		{`failure_threshold_exceeded`, `failure_threshold_exceeded`},
	}
	for _, tc := range cases {
		if got := escapeLabelValue(tc.in); got != tc.want {
			t.Fatalf("escapeLabelValue(%q) = %q，期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestRolloutMetricsStoreErrorReturns503(t *testing.T) {
	s := &server{rollouts: &fakeRolloutAPI{metricsErr: errors.New("db down")}}
	rec := httptest.NewRecorder()
	s.handleRolloutMetrics(rec, sampleRolloutMetricsRequest())

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("状态码 = %d，期望 503", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `"metrics_unavailable"`) || !strings.Contains(body, `"指标暂不可用"`) {
		t.Fatalf("错误响应契约不符: %s", body)
	}
	if strings.Contains(body, "agent_rollout_") {
		t.Fatalf("存储失败时不得输出全 0 指标伪装成功: %s", body)
	}
}

// TestRolloutMetricsAnonymousAccess 验证 /metrics 挂在根路径且不要求会话，
// 便于部署侧反向代理限制抓取来源。
func TestRolloutMetricsAnonymousAccess(t *testing.T) {
	router := NewRouter(Options{Rollouts: &fakeRolloutAPI{metrics: sampleRolloutMetrics()}})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("匿名抓取状态码 = %d，期望 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "agent_rollout_rollouts{status=\"active\"} 2") {
		t.Fatalf("匿名抓取输出不符:\n%s", rec.Body.String())
	}
}

// prometheusMetricLine 校验 Prometheus 文本格式的样本行：指标名、可选标签
// 和数值。注释行由调用方单独检查。
var prometheusMetricLine = regexp.MustCompile(`^[a-zA-Z_:][a-zA-Z0-9_:]*(\{[a-zA-Z_][a-zA-Z0-9_]*="[^"]*"(,[a-zA-Z_][a-zA-Z0-9_]*="[^"]*")*\})? -?[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func assertPrometheusTextFormat(t *testing.T, body string) {
	t.Helper()
	if !strings.HasSuffix(body, "\n") {
		t.Fatal("文本输出必须以换行结尾")
	}
	for _, line := range strings.Split(strings.TrimSuffix(body, "\n"), "\n") {
		if line == "" {
			t.Fatal("文本输出不能包含空行")
		}
		if strings.HasPrefix(line, "#") {
			if !strings.HasPrefix(line, "# TYPE ") {
				t.Fatalf("非预期注释行: %q", line)
			}
			continue
		}
		if !prometheusMetricLine.MatchString(line) {
			t.Fatalf("非法 Prometheus 文本行: %q", line)
		}
		fields := strings.Fields(line)
		if _, err := strconv.ParseFloat(fields[len(fields)-1], 64); err != nil {
			t.Fatalf("数值不可解析: %q", line)
		}
	}
}

// 编译期断言：fakeRolloutAPI 必须满足扩展后的 rolloutAPI 接口。
var _ rolloutAPI = (*fakeRolloutAPI)(nil)
