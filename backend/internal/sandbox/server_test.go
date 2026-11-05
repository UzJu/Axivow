package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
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
