package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// BatchRequest is the observe-event batch envelope: the plugin forwards the
// same bridge envelope it would send per event. The hook process reuses it to
// POST one observation event at a time.
type BatchRequest struct {
	Schema      string               `json:"schema"`
	Events      []json.RawMessage    `json:"events"`
	LaunchImage *runtime.LaunchImage `json:"launch_image,omitempty"`
}

// BatchRejection reports one event the helper rejected inside an accepted batch.
type BatchRejection struct {
	Index int    `json:"index"`
	Error string `json:"error"`
}

// BatchResponse summarizes an accepted observation batch.
type BatchResponse struct {
	Accepted int              `json:"accepted"`
	Rejected []BatchRejection `json:"rejected,omitempty"`
}

// handleEvents accepts a bounded batch of observation envelopes and feeds each
// through the product's HookHandler. One malformed event does not discard the
// rest; rejected entries are reported by index.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, opts Options) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !s.authorised(r) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxEventsBodyBytes))
	if err != nil {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		return
	}
	product, ad := resolveAdapter(r, opts)
	if ad == nil {
		http.Error(w, "未知产品："+string(product), http.StatusNotFound)
		return
	}
	handler, ok := integration.HookHandlerFor(ad)
	if !ok {
		http.Error(w, "产品 "+string(ad.Descriptor().ID)+" 未提供同步 Hook 处理", http.StatusNotImplemented)
		return
	}
	var batch BatchRequest
	if err := json.Unmarshal(body, &batch); err != nil {
		http.Error(w, "批量事件格式无效", http.StatusBadRequest)
		return
	}
	if len(batch.Events) > MaxBatchEvents {
		http.Error(w, "批量事件数量超限", http.StatusBadRequest)
		return
	}
	budget := requestBudget(r.Header.Get("x-axivow-budget-ms"))
	ctx, cancel := context.WithTimeout(r.Context(), time.Duration(budget.ObserveMS)*time.Millisecond)
	defer cancel()
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	instanceID := ad.InstanceID(opts.Home)
	resp := BatchResponse{}
	for i, raw := range batch.Events {
		if err := ctx.Err(); err != nil {
			// 观察事件不得无限占用客户端预算；剩余事件显式拒绝。
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: "观察预算已用尽"})
			continue
		}
		var out bytes.Buffer
		var err error
		if _, ok := ad.(*integration.ClaudeCode); ok {
			var launch *runtime.LaunchImage
			if len(batch.Events) == 1 {
				launch = batch.LaunchImage
			}
			err = claudecode.HandleHookWithImage(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID, launch)
		} else {
			err = handler.HandleHook(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID)
		}
		if err != nil {
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: err.Error()})
			continue
		}
		resp.Accepted++
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}
