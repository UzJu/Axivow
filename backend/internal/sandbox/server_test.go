package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestWriteEvaluateErrorMapsBusyTo429(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeEvaluateError(recorder, ErrBusy)
	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", recorder.Code)
	}
	if recorder.Header().Get("Retry-After") == "" {
		t.Fatal("missing Retry-After")
	}
}

func TestWriteEvaluateErrorMapsInvalidRequestTo400(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeEvaluateError(recorder, ErrInvalidRequest)
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

func TestWriteEvaluateErrorMapsOtherFailuresTo503(t *testing.T) {
	for _, err := range []error{ErrUnavailable, errors.New("container start failed")} {
		recorder := httptest.NewRecorder()
		writeEvaluateError(recorder, err)
		if recorder.Code != http.StatusServiceUnavailable {
			t.Fatalf("err %v mapped to %d, want 503", err, recorder.Code)
		}
	}
}

func TestHandlerReturns200ForUnsupportedContent(t *testing.T) {
	archive := tarGzArchive(t, map[string]string{"README.md": "no skill metadata"})
	body, err := json.Marshal(Request{TaskID: "task-1", ContentHash: archiveHash(archive), Archive: archive})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	newProtocolTestRunner(t, 1).Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodPost, "/evaluate", bytes.NewReader(body)))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", recorder.Code, recorder.Body.String())
	}
	var result Observation
	if err := json.NewDecoder(recorder.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.State != "unsupported" {
		t.Fatalf("state = %q, want unsupported", result.State)
	}
}

func TestHandlerReturns400ForArchiveHashMismatch(t *testing.T) {
	body, err := json.Marshal(Request{TaskID: "task-1", ContentHash: strings.Repeat("0", 64), Archive: []byte("archive")})
	if err != nil {
		t.Fatal(err)
	}
	// 归档哈希与请求哈希不匹配属于请求非法，不是 Runner 故障。
	recorder := httptest.NewRecorder()
	newProtocolTestRunner(t, 1).Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodPost, "/evaluate", bytes.NewReader(body)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

func TestHandlerReturns503ForRunnerFailure(t *testing.T) {
	// 合法 SKILL.md 通过内容校验后，空模型配置使 Runner 在启动容器前失败。
	archive := tarGzArchive(t, map[string]string{"SKILL.md": "---\nname: demo-skill\n---\nbody"})
	body, err := json.Marshal(Request{TaskID: "task-1", ContentHash: archiveHash(archive), Archive: archive})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	newProtocolTestRunner(t, 1).Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodPost, "/evaluate", bytes.NewReader(body)))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", recorder.Code)
	}
}

func TestHandlerReturns400ForInvalidTask(t *testing.T) {
	body, err := json.Marshal(Request{TaskID: "", ContentHash: strings.Repeat("0", 64)})
	if err != nil {
		t.Fatal(err)
	}
	recorder := httptest.NewRecorder()
	newProtocolTestRunner(t, 1).Handler().ServeHTTP(
		recorder, httptest.NewRequest(http.MethodPost, "/evaluate", bytes.NewReader(body)))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", recorder.Code)
	}
}

// writeFakeDocker 写一个只响应指定 info 输出的 docker 脚本，避免测试依赖
// 真实 Docker 或 runsc。
func writeFakeDocker(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "docker")
	script := "#!/bin/sh\n" + body + "\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func newFakeDockerRunner(t *testing.T, docker string, concurrency int) *Runner {
	t.Helper()
	models, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(docker, "registry.example/runner@sha256:"+strings.Repeat("a", 64), "profile-1", models, concurrency)
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func TestHealthzReportsCapabilitySummary(t *testing.T) {
	// stderr 警告不能污染 JSON 解析。
	docker := writeFakeDocker(t, `if [ "$1" = "info" ]; then echo 'WARNING: swap limit unsupported' >&2; printf '%s' '{"runc":{"path":"runc"},"runsc":{"path":"runsc"}}'; exit 0; fi; exit 1`)
	runner := newFakeDockerRunner(t, docker, 3)

	recorder := httptest.NewRecorder()
	runner.Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	var payload map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["status"] != "ready" || payload["runtime"] != "runsc" ||
		payload["model_profile"] != "profile-1" || payload["version"] != Version {
		t.Fatalf("payload=%+v", payload)
	}
	if payload["concurrency"] != float64(3) {
		t.Fatalf("concurrency=%v", payload["concurrency"])
	}
	if !strings.HasPrefix(payload["image_digest"].(string), "registry.example/runner@sha256:") {
		t.Fatalf("image_digest=%v", payload["image_digest"])
	}
}

func TestHealthzReturns503WhenRunscMissing(t *testing.T) {
	docker := writeFakeDocker(t, `if [ "$1" = "info" ]; then printf '%s' '{"runc":{"path":"runc"}}'; exit 0; fi; exit 1`)
	recorder := httptest.NewRecorder()
	newFakeDockerRunner(t, docker, 2).Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", recorder.Code)
	}
	var payload map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["reason"] != "runsc_unavailable" {
		t.Fatalf("payload=%+v", payload)
	}
}

func TestHealthzReturns503WhenDockerUnavailable(t *testing.T) {
	docker := writeFakeDocker(t, `exit 1`)
	recorder := httptest.NewRecorder()
	newFakeDockerRunner(t, docker, 2).Handler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d", recorder.Code)
	}
	var payload map[string]any
	if err := json.NewDecoder(recorder.Body).Decode(&payload); err != nil {
		t.Fatal(err)
	}
	if payload["reason"] != "docker_unavailable" {
		t.Fatalf("payload=%+v", payload)
	}
}

func TestValidateCapacityUsesNodeCPUAndMemory(t *testing.T) {
	cases := map[string]struct {
		output string
		wantOK bool
		reason string
	}{
		"enough":        {output: "8 34359738368", wantOK: true},
		"cpu short":     {output: "1 34359738368", reason: "CPU"},
		"memory short":  {output: "8 1000000", reason: "内存"},
		"unparseable":   {output: "unknown", reason: "未知"},
		"zero capacity": {output: "0 0", reason: "未知"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			docker := writeFakeDocker(t, "printf '%s' '"+tc.output+"'")
			runner := newFakeDockerRunner(t, docker, 2)
			err := runner.ValidateCapacity(context.Background())
			if tc.wantOK && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.wantOK {
				if err == nil || !strings.Contains(err.Error(), tc.reason) {
					t.Fatalf("err=%v want contains %q", err, tc.reason)
				}
			}
		})
	}
}
