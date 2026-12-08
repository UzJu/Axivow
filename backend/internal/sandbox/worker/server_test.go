package worker

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWithSandboxIDRejectsInvalidIDs(t *testing.T) {
	called := false
	handler := withSandboxID(func(w http.ResponseWriter, _ *http.Request, id string) {
		called = true
		w.WriteHeader(http.StatusOK)
	})

	for _, id := range []string{"", "not-a-uuid", "..", "1234567890", "../../etc/passwd", "0f8fad5b-d9cb-469f-a165-70867728950e-extra"} {
		req := httptest.NewRequest(http.MethodDelete, "/v1/sandboxes/x", nil)
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		handler(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("id %q: 期望 400，实际 %d", id, rec.Code)
		}
	}
	if called {
		t.Fatal("非法 ID 不应进入执行器处理")
	}
}

func TestWithSandboxIDPassesValidUUID(t *testing.T) {
	var got string
	handler := withSandboxID(func(w http.ResponseWriter, _ *http.Request, id string) {
		got = id
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	mux.HandleFunc("DELETE /v1/sandboxes/{id}", handler)

	const id = "0f8fad5b-d9cb-469f-a165-70867728950e"
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/v1/sandboxes/"+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rec.Code)
	}
	if got != id {
		t.Fatalf("期望传递 ID %q，实际 %q", id, got)
	}
}
