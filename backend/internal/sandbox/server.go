package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"
)

func (r *Runner) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, request *http.Request) {
		ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
		defer cancel()
		if _, err := r.command(ctx, nil, "info", "--format", "{{json .Runtimes}}"); err != nil {
			http.Error(w, "runtime unavailable", 503)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ready"}`))
	})
	mux.HandleFunc("POST /evaluate", func(w http.ResponseWriter, request *http.Request) {
		var task Request
		decoder := json.NewDecoder(http.MaxBytesReader(w, request.Body, 72<<20))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&task) != nil || len(task.TaskID) > 128 || task.TaskID == "" || len(task.ContentHash) != 64 {
			http.Error(w, "invalid task", 400)
			return
		}
		result, err := r.Evaluate(request.Context(), task.TaskID, task.ContentHash, task.Archive)
		if err != nil {
			writeEvaluateError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	return mux
}

// writeEvaluateError 按错误分类写响应：请求本身非法用 400，槽位已满用 429
// 让 Worker 快速退避，其余 Runner/运行时故障用 503；三者不能混为同一状态。
func writeEvaluateError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidRequest):
		http.Error(w, "invalid request", http.StatusBadRequest)
	case errors.Is(err, ErrBusy):
		w.Header().Set("Retry-After", "5")
		http.Error(w, "busy", http.StatusTooManyRequests)
	default:
		http.Error(w, "sandbox evaluation unavailable", http.StatusServiceUnavailable)
	}
}

// Cleanup removes only Axivow-labelled task containers on the dedicated node.
// Called before serving after a crash; this node must have a single Runner.
func (r *Runner) Cleanup(ctx context.Context) error {
	output, err := r.command(ctx, nil, "ps", "-aq", "--filter", "label=axivow.sandbox=true")
	if err != nil {
		return err
	}
	for _, id := range strings.Fields(string(output)) {
		if !regexp.MustCompile(`^[a-f0-9]{12,64}$`).MatchString(id) {
			continue
		}
		if _, err := r.command(ctx, nil, "rm", "-f", id); err != nil {
			return err
		}
	}
	return nil
}
