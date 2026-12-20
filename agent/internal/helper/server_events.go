package helper

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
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
	// LaunchPID identifies the short-lived Hook process that produced the
	// event. The helper re-verifies its live ancestry and resolves the image
	// digest from its persistent cache instead of trusting client metadata.
	LaunchPID       int   `json:"launch_pid,omitempty"`
	LaunchStartedNS int64 `json:"launch_started_ns,omitempty"`
}

// claudeLaunchCache lives for the helper process lifetime so repeated tool
// calls from one Claude Code instance reuse its verified executable digest.
var claudeLaunchCache = claudecode.NewLaunchImageCache()

// observeClaudeLaunch is replaceable in tests to exercise request cancellation.
var observeClaudeLaunch = claudecode.ObserveLaunchImageForProcessContext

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
	if product == "" {
		product = ad.Descriptor().ID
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
	// Long launch captures get their own bounded deadline below so the short
	// event budget does not abort them while still honoring request
	// cancellation and leaving processing margin below the client timeout.
	policy := runtime.LoadPolicyBundle(opts.PolicyPath)
	instanceID := ad.InstanceID(opts.Home)
	resp := BatchResponse{}
	type pendingResolution struct {
		sessionID string
		hookPID   int
	}
	var resolutions []pendingResolution
	seenResolutions := map[string]bool{}
	_, claudeAdapter := ad.(*integration.ClaudeCode)
	for i, raw := range batch.Events {
		if err := ctx.Err(); err != nil {
			// 观察事件不得无限占用客户端预算；剩余事件显式拒绝。
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: "观察预算已用尽"})
			continue
		}
		if r.Context().Err() != nil {
			// 客户端已超时/断开：不再写 spool，避免与客户端本地 fallback 重复。
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: "请求已取消"})
			continue
		}
		envelope, _ := normalizePayloadForProduct(raw, string(product))
		sessionID := envelope.SessionID
		hookPID := 0
		if sessionID != "" && opts.SpoolPath != "" {
			if rec, err := runtime.LoadSessionPID(filepath.Dir(opts.SpoolPath), sessionID); err == nil &&
				strings.EqualFold(rec.EffectiveProduct(), string(product)) {
				hookPID = rec.HookProcessPID()
			}
		}
		// Oversized observation input skips the hook-process PID write in
		// main; the Hook identity forwarded for launch verification is the
		// same short-lived Hook process and can seed background resolution.
		if hookPID == 0 && claudeAdapter && len(batch.Events) == 1 && batch.LaunchPID > 0 {
			hookPID = batch.LaunchPID
		}
		var out bytes.Buffer
		var err error
		err = func() error {
			restore := runtime.DeferAdapterSessionPIDResolution()
			defer restore()
			if claudeAdapter {
				var launch *runtime.LaunchImage
				if len(batch.Events) == 1 {
					launch = batch.LaunchImage
					if batch.LaunchPID > 0 {
						launchCtx, launchCancel := context.WithDeadline(r.Context(),
							time.Now().Add(claudecode.LaunchImageResolveTimeout-claudecode.LaunchImageHelperReserve))
						launch = observeClaudeLaunch(launchCtx, raw, batch.LaunchPID, batch.LaunchStartedNS, claudeLaunchCache)
						launchCancel()
					}
				}
				if r.Context().Err() != nil {
					return errors.New("请求已取消")
				}
				return claudecode.HandleHookWithImage(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID, launch)
			}
			return handler.HandleHook(bytes.NewReader(raw), &out, policy, opts.SpoolPath, instanceID)
		}()
		if err != nil {
			resp.Rejected = append(resp.Rejected, BatchRejection{Index: i, Error: err.Error()})
			continue
		}
		if sessionID != "" && opts.SpoolPath != "" && !seenResolutions[sessionID] {
			seenResolutions[sessionID] = true
			resolutions = append(resolutions, pendingResolution{sessionID: sessionID, hookPID: hookPID})
		}
		resp.Accepted++
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
	for _, item := range resolutions {
		if opts.defersPIDResolution() {
			resolveSessionPIDInBackground(opts.SpoolPath, item.sessionID, string(product), item.hookPID)
		} else if item.hookPID > 0 {
			resolveSessionPIDNow(opts.SpoolPath, item.sessionID, string(product), item.hookPID)
		}
	}
}
