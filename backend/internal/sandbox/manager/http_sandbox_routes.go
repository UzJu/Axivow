package manager

import (
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

// registerSandboxSubresourceRoutes 注册单个沙箱的执行、文件与事件子资源路由；
// 从 NewHandler 拆出以保持 http.go 聚焦于顶层资源。
func registerSandboxSubresourceRoutes(mux *http.ServeMux, api API) {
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
		files, err := api.Files(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("path"),
			queryOffset(r), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": files.Items, "total": files.Total})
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
		page, err := api.Executions(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("cursor"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
	})
	mux.HandleFunc("GET /internal/v1/sandboxes/{id}/events", func(w http.ResponseWriter, r *http.Request) {
		org, err := requiredOrg(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		page, err := api.Events(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("cursor"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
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
		page, err := api.NetworkEvents(r.Context(), org, r.PathValue("id"), r.URL.Query().Get("cursor"), queryLimit(r))
		if err != nil {
			writeManagerError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, page)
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
}
