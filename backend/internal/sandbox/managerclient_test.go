package sandbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestManagerClientEvaluate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/v1/assessment-tasks" {
			t.Fatalf("路径错误: %s", r.URL.Path)
		}
		var task struct {
			OrganizationID string `json:"organization_id"`
			TaskID         string `json:"task_id"`
			Attempt        int    `json:"attempt"`
			ImageDigest    string `json:"image_digest"`
			ContentHash    string `json:"content_hash"`
		}
		if err := json.NewDecoder(r.Body).Decode(&task); err != nil {
			t.Fatal(err)
		}
		if task.OrganizationID != "org-1" || task.ImageDigest == "" || task.Attempt != 1 {
			t.Fatalf("评估任务缺少组织、镜像或尝试序号: %+v", task)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "assessment-run-task-1-1" {
			t.Fatalf("Idempotency-Key 错误: %q", got)
		}
		_ = json.NewEncoder(w).Encode(Observation{State: "completed", ScenarioID: ScenarioID, Activation: "activated",
			ContentHash: task.ContentHash, Evidence: Evidence{Runtime: "runc", Isolation: "shared_kernel"}})
	}))
	defer srv.Close()
	c := &ManagerClient{endpoint: srv.URL, http: srv.Client(),
		evalImageRef: "registry.example/eval", evalImageDigest: "sha256:" + strings.Repeat("a", 64)}
	obs, err := c.Evaluate(context.Background(), "org-1", "task-1", strings.Repeat("a", 64), 1, []byte("archive"))
	if err != nil || obs.State != "completed" {
		t.Fatalf("评估失败: %+v %v", obs, err)
	}
	if obs.Evidence.Runtime != "runc" || obs.Evidence.Isolation != "shared_kernel" {
		t.Fatalf("runtime 证据丢失: %+v", obs.Evidence)
	}
}

func TestManagerClientRejectsBadURL(t *testing.T) {
	if _, err := NewManagerClient(ManagerClientConfig{URL: "http://x", EvalImageRef: "r", EvalImageDigest: "d"}); err == nil {
		t.Fatal("非 https 必须拒绝")
	}
}
