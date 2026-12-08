package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type API interface {
	Create(context.Context, protocol.CreateSandboxRequest, string) (protocol.Sandbox, error)
	Get(context.Context, string, string) (protocol.Sandbox, error)
	List(context.Context, string, protocol.SandboxFilter) ([]protocol.Sandbox, error)
	Delete(context.Context, string, string, string) error
	Assessment(context.Context, protocol.AssessmentTask) (sandbox.Observation, error)
	Workers(context.Context) ([]protocol.WorkerStatus, error)
	RegisterWorker(context.Context, protocol.WorkerStatus) error
	Executions(context.Context, string, string, int) ([]protocol.Execution, error)
	Events(context.Context, string, string, int) ([]protocol.LifecycleEvent, error)
	Logs(context.Context, string, string, string) (protocol.Execution, error)
	Exec(context.Context, string, string, protocol.ExecRequest) (protocol.ExecResult, error)
	Stop(context.Context, string, string, string) error
	Start(context.Context, string, string, string) (protocol.Sandbox, error)
	Files(context.Context, string, string, string) ([]protocol.FileEntry, error)
	ReadFile(context.Context, string, string, string) (protocol.FileContent, error)
	WriteFile(context.Context, string, string, string, []byte) (protocol.FileContent, error)
	NetworkEvents(context.Context, string, string, int) ([]protocol.NetworkEvent, error)
	CreateEgressPolicy(context.Context, string, string, []protocol.EgressRule) (protocol.EgressPolicy, error)
	UpdateEgressPolicy(context.Context, string, string, string, []protocol.EgressRule) (protocol.EgressPolicy, error)
	DeleteEgressPolicy(context.Context, string, string) error
	EgressPolicies(context.Context, string) ([]protocol.EgressPolicy, error)
	EgressPolicy(context.Context, string, string) (protocol.EgressPolicy, error)
	ResolveEgress(context.Context, string) (protocol.SandboxEgress, error)
	RecordNetworkEventBySandbox(context.Context, string, protocol.NetworkEvent) error
	Metrics(context.Context) (string, error)
}

type ServerConfig struct {
	Listen       string
	CertFile     string
	KeyFile      string
	ClientCAFile string
}

func NewHandler(api API, logger *slog.Logger) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok"})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, r *http.Request) {
		text, err := api.Metrics(r.Context())
		if err != nil {
			http.Error(w, "metrics_unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(text))
	})
	mux.HandleFunc("POST /internal/v1/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		var req protocol.CreateSandboxRequest
		if err := decodeManagerJSON(w, r, 1<<20, &req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		key := r.Header.Get("Idempotency-Key")
		if key == "" || len(key) > 128 {
			http.Error(w, "Idempotency-Key required", http.StatusBadRequest)
			return
		}
		sb, err := api.Create(r.Context(), req, key)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, sb)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes", func(w http.ResponseWriter, r *http.Request) {
		org := r.URL.Query().Get("organization_id")
		if org == "" {
			http.Error(w, "organization_id required", http.StatusBadRequest)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		f := protocol.SandboxFilter{
			Type:   protocol.SandboxType(r.URL.Query().Get("type")),
			State:  protocol.SandboxState(r.URL.Query().Get("state")),
			Worker: r.URL.Query().Get("worker_id"), Limit: limit,
		}
		if raw := r.URL.Query().Get("before"); raw != "" {
			t, err := time.Parse(time.RFC3339, raw)
			if err != nil {
				http.Error(w, "invalid before", http.StatusBadRequest)
				return
			}
			f.Cursor = t
		}
		items, err := api.List(r.Context(), org, f)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sb, err := api.Get(r.Context(), org, r.PathValue("id"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sb)
	})
	mux.HandleFunc("DELETE /internal/v1/sandboxes/{id}", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := api.Delete(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("reason")); err != nil {
			writeManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /internal/v1/sandboxes/{id}/exec", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var req protocol.ExecRequest
		if err := decodeManagerJSON(w, r, 1<<20, &req); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		result, err := api.Exec(r.Context(), org, r.PathValue("id"), req)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /internal/v1/sandboxes/{id}/stop", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := api.Stop(r.Context(), org, r.PathValue("id"), r.Header.Get("X-Axivow-Actor")); err != nil {
			writeManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /internal/v1/sandboxes/{id}/start", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		sb, err := api.Start(r.Context(), org, r.PathValue("id"), r.Header.Get("X-Axivow-Actor"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, sb)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/files", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		files, err := api.Files(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("path"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, files)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/files/content", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		content, err := api.ReadFile(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("path"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, content)
	})
	mux.HandleFunc("PUT /internal/v1/sandboxes/{id}/files/content", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var body struct {
			Path    string `json:"path"`
			Content []byte `json:"content"`
		}
		if err := decodeManagerJSON(w, r, 8<<20, &body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		content, err := api.WriteFile(r.Context(), org, r.PathValue("id"), body.Path, body.Content)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, content)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/executions", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		items, err := api.Executions(r.Context(), org, r.PathValue("id"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		items, err := api.Events(r.Context(), org, r.PathValue("id"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/logs", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		execID := r.URL.Query().Get("execution_id")
		if execID == "" {
			http.Error(w, "execution_id required", http.StatusBadRequest)
			return
		}
		item, err := api.Logs(r.Context(), org, r.PathValue("id"), execID)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, item)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/network-events", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		items, err := api.NetworkEvents(r.Context(), org, r.PathValue("id"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("POST /internal/v1/sandboxes/{id}/network-events", func(w http.ResponseWriter, r *http.Request) {
		var ev protocol.NetworkEvent
		if err := decodeManagerJSON(w, r, 1<<20, &ev); err != nil {
			http.Error(w, "invalid event", http.StatusBadRequest)
			return
		}
		if err := api.RecordNetworkEventBySandbox(r.Context(), r.PathValue("id"), ev); err != nil {
			writeManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /internal/v1/assessment-tasks", func(w http.ResponseWriter, r *http.Request) {
		var task protocol.AssessmentTask
		if err := decodeManagerJSON(w, r, 72<<20, &task); err != nil {
			http.Error(w, "invalid task", http.StatusBadRequest)
			return
		}
		obs, err := api.Assessment(r.Context(), task)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, obs)
	})
	mux.HandleFunc("GET /internal/v1/workers", func(w http.ResponseWriter, r *http.Request) {
		workers, err := api.Workers(r.Context())
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, workers)
	})
	mux.HandleFunc("POST /internal/v1/workers/register", func(w http.ResponseWriter, r *http.Request) {
		var status protocol.WorkerStatus
		if err := decodeManagerJSON(w, r, 1<<20, &status); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if err := api.RegisterWorker(r.Context(), status); err != nil {
			writeManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /internal/v1/egress-policies", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		items, err := api.EgressPolicies(r.Context(), org)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("POST /internal/v1/egress-policies", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var body egressPolicyBody
		if err := decodeManagerJSON(w, r, 1<<20, &body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if err := protocol.ValidateEgressPolicy(protocol.EgressPolicy{Name: body.Name, Rules: body.Rules}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := api.CreateEgressPolicy(r.Context(), org, body.Name, body.Rules)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusCreated, p)
	})
	mux.HandleFunc("GET /internal/v1/egress-policies/{id}", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := api.EgressPolicy(r.Context(), org, r.PathValue("id"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("PUT /internal/v1/egress-policies/{id}", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var body egressPolicyBody
		if err := decodeManagerJSON(w, r, 1<<20, &body); err != nil {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		if err := protocol.ValidateEgressPolicy(protocol.EgressPolicy{Name: body.Name, Rules: body.Rules}); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		p, err := api.UpdateEgressPolicy(r.Context(), org, r.PathValue("id"), body.Name, body.Rules)
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("DELETE /internal/v1/egress-policies/{id}", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if err := api.DeleteEgressPolicy(r.Context(), org, r.PathValue("id")); err != nil {
			writeManagerError(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	// Gateway 用沙箱 ID 解析执行策略；沙箱 ID 全局唯一，不再要求组织参数。
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/egress", func(w http.ResponseWriter, r *http.Request) {
		out, err := api.ResolveEgress(r.Context(), r.PathValue("id"))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, out)
	})
	return mux
}

type egressPolicyBody struct {
	Name  string                `json:"name"`
	Rules []protocol.EgressRule `json:"rules"`
}

func NewServer(cfg ServerConfig, api API) (*http.Server, error) {
	pool, cert, err := loadServerTLS(cfg.CertFile, cfg.KeyFile, cfg.ClientCAFile)
	if err != nil {
		return nil, err
	}
	return &http.Server{
		Addr: cfg.Listen, Handler: NewHandler(api, nil),
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 10 * time.Minute, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10,
		TLSConfig:      serverTLSConfig(pool, cert),
	}, nil
}

func requiredOrg(r *http.Request) (string, error) {
	org := r.URL.Query().Get("organization_id")
	if org == "" {
		return "", errors.New("organization_id required")
	}
	return org, nil
}

func queryLimit(r *http.Request) int {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	return limit
}

func decodeManagerJSON(w http.ResponseWriter, r *http.Request, limit int64, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("多余 JSON 内容")
	}
	return nil
}

func writeManagerError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrNoWorker), errors.Is(err, ErrNoCapacity), errors.Is(err, ErrWorkerUnavailable):
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, ErrAssessmentConflict):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "assessment_conflict"})
	case errors.Is(err, ErrQuotaExceeded):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "quota_exceeded"})
	case errors.Is(err, protocol.ErrSandboxNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "sandbox_not_found"})
	case errors.Is(err, protocol.ErrEgressPolicyNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "egress_policy_not_found"})
	case errors.Is(err, ErrSandboxNotRunning):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "sandbox_not_running"})
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

var _ io.Reader
var _ = fmt.Sprintf
var _ = strings.TrimSpace
