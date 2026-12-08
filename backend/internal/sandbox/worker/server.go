package worker

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// sandboxIDPattern 限制 Manager 传入的 ID 形状；Executor 会把它拼进容器名和工作区路径。
var sandboxIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

type Evaluator interface {
	EvaluateInSandbox(context.Context, string, protocol.AssessmentTask) (sandbox.Observation, error)
}

func NewHandler(logger *slog.Logger, executor *Executor, evaluator Evaluator,
	health func(context.Context) (protocol.WorkerStatus, error)) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		status, err := health(ctx)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"status": "unavailable", "reason": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ready", "runtime": status.Runtime, "runtimes": status.Runtimes,
			"capabilities": status.Capabilities, "max_sandboxes": status.MaxSandboxes,
			"active_sandboxes": status.ActiveSandboxes,
		})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		status, err := health(ctx)
		if err != nil {
			http.Error(w, "metrics_unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(executor.Metrics(status.ActiveSandboxes)))
	})
	mux.HandleFunc("POST /v1/sandboxes/{id}", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req protocol.CreateSandboxRequest
		if err := decodeJSON(w, r, 1<<20, &req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if err := protocol.ValidateCreate(req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		result, err := executor.Create(r.Context(), id, req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusCreated, result)
	}))
	mux.HandleFunc("POST /v1/sandboxes/{id}/exec", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		var req protocol.ExecRequest
		if err := decodeJSON(w, r, 1<<20, &req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		result, err := executor.Exec(r.Context(), id, req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}))
	mux.HandleFunc("DELETE /v1/sandboxes/{id}", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		if err := executor.Destroy(r.Context(), id); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /v1/sandboxes/{id}/stop", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		if err := executor.Stop(r.Context(), id); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("GET /v1/sandboxes/{id}/files", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		entries, err := executor.ListFiles(r.Context(), id, r.URL.Query().Get("path"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, entries)
	}))
	mux.HandleFunc("GET /v1/sandboxes/{id}/files/content", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		content, err := executor.ReadFile(r.Context(), id, r.URL.Query().Get("path"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, content)
	}))
	mux.HandleFunc("PUT /v1/sandboxes/{id}/files/content", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		var body struct {
			Path    string `json:"path"`
			Content []byte `json:"content"`
		}
		if err := decodeJSON(w, r, 8<<20, &body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		content, err := executor.WriteFile(r.Context(), id, body.Path, body.Content)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, http.StatusOK, content)
	}))
	mux.HandleFunc("POST /v1/sandboxes/{id}/assessment-tasks", withSandboxID(func(w http.ResponseWriter, r *http.Request, id string) {
		var task protocol.AssessmentTask
		if err := decodeJSON(w, r, 72<<20, &task); err != nil {
			http.Error(w, "invalid task", http.StatusBadRequest)
			return
		}
		obs, err := evaluator.EvaluateInSandbox(r.Context(), id, task)
		if err != nil {
			http.Error(w, "sandbox evaluation unavailable", http.StatusServiceUnavailable)
			return
		}
		writeJSON(w, http.StatusOK, obs)
	}))
	return mux
}

func withSandboxID(fn func(http.ResponseWriter, *http.Request, string)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !sandboxIDPattern.MatchString(id) {
			http.Error(w, "invalid sandbox id", http.StatusBadRequest)
			return
		}
		fn(w, r, id)
	}
}

func decodeJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	defer r.Body.Close()
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("多余 JSON 内容")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
