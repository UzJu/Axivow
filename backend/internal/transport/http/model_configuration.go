package httptransport

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func (s *server) handleModelConfiguration(w http.ResponseWriter, r *http.Request) {
	if s.modelManager != nil {
		view, err := s.modelManager.View()
		if err != nil {
			writeError(w, r, 503, "model_config_unavailable", "模型配置不可读取")
			return
		}
		writeJSON(w, http.StatusOK, view)
		return
	}
	writeJSON(w, http.StatusOK, s.models.View())
}

func (s *server) handleTestModelProfile(w http.ResponseWriter, r *http.Request) {
	// Endpoints and content cannot be overridden by callers. This bounded,
	// synchronous operation tests only a deployment-configured profile.
	models := s.models
	if s.modelManager != nil {
		var err error
		models, err = s.modelManager.Current()
		if err != nil {
			writeError(w, r, 503, "model_config_unavailable", "模型配置不可读取")
			return
		}
	}
	id := r.PathValue("id")
	// A reverse proxy does not necessarily cancel the upstream request when the
	// browser aborts, so cancellation is also exposed as an explicit endpoint.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	token := &struct{}{}
	s.modelTestCancels.Store(id, modelTestCancel{token: token, cancel: cancel})
	defer func() {
		if value, ok := s.modelTestCancels.Load(id); ok {
			if entry, ok := value.(modelTestCancel); ok && entry.token == token {
				s.modelTestCancels.Delete(id)
			}
		}
	}()
	started := time.Now()
	result, err := models.Test(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			s.recordAudit(r, "model.test", "model_profile", id, "model_test_canceled", nil)
			writeError(w, r, http.StatusConflict, "model_test_canceled", "模型测试已取消")
			return
		}
		code, status, message := classifyModelTestError(err)
		// A rate-limited or missing profile says nothing new about reachability;
		// keep the last real result.
		if code != "model_not_configured" && code != "model_busy" {
			s.recordModelTest(ctx, models, id, modelprovider.TestStatusFailed,
				time.Since(started).Milliseconds(), modelprovider.Result{}, code, message)
		}
		s.recordAudit(r, "model.test", "model_profile", id, code, nil)
		writeError(w, r, status, code, message)
		return
	}
	// A canceled test must not overwrite the last real result, even when the
	// upstream response happened to arrive first.
	if ctx.Err() != nil {
		s.recordAudit(r, "model.test", "model_profile", id, "model_test_canceled", nil)
		writeError(w, r, http.StatusConflict, "model_test_canceled", "模型测试已取消")
		return
	}
	s.recordModelTest(ctx, models, id, modelprovider.TestStatusPassed,
		result.LatencyMS, result, "", "")
	s.recordAudit(r, "model.test", "model_profile", id, "success", map[string]any{"input_tokens": result.InputTokens, "output_tokens": result.OutputTokens, "latency_ms": result.LatencyMS})
	writeJSON(w, http.StatusOK, struct {
		Status string `json:"status"`
		modelprovider.Result
	}{"connected", result})
}

func (s *server) handleSaveModelConfiguration(w http.ResponseWriter, r *http.Request) {
	var req struct {
		YAML         string                 `json:"yaml"`
		Catalog      *modelprovider.Catalog `json:"catalog"`
		ExpectedETag string                 `json:"expected_etag"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, 400, "invalid_request", "配置请求无效")
		return
	}
	if s.modelManager == nil {
		writeError(w, r, 409, "model_config_readonly", "尚未启用独立模型配置文件")
		return
	}
	var view modelprovider.EditableConfiguration
	var err error
	if req.Catalog != nil && req.YAML != "" {
		writeError(w, r, 400, "invalid_request", "只能提交一种配置格式")
		return
	}
	before, err := s.modelManager.View()
	if err != nil {
		writeError(w, r, 503, "model_config_unavailable", "模型配置不可读取")
		return
	}
	haveNext := false
	var nextProfiles []modelprovider.Profile
	if req.Catalog != nil {
		haveNext = true
		nextProfiles = req.Catalog.Profiles
	} else if preview, previewErr := s.modelManager.PreviewYAML([]byte(req.YAML)); previewErr == nil {
		// A preview failure is reported by Save with the same validation error;
		// skipping the reference guard here avoids masking it.
		haveNext = true
		nextProfiles = preview.Profiles
	}
	if haveNext {
		p, _ := principalFrom(r.Context())
		removed := removedModelProfileIDs(before.Profiles, nextProfiles)
		if status, code, message := s.guardModelProfileRemoval(r.Context(), p.User.OrganizationID, removed); status != 0 {
			writeError(w, r, status, code, message)
			return
		}
	}
	if req.Catalog != nil {
		view, err = s.modelManager.SaveCatalog(*req.Catalog, req.ExpectedETag)
	} else {
		view, err = s.modelManager.Save([]byte(req.YAML), req.ExpectedETag)
	}
	if err != nil {
		status, code := 400, "invalid_model_config"
		if errors.Is(err, modelprovider.ErrConfigConflict) {
			status, code = 409, "model_config_conflict"
		}
		writeError(w, r, status, code, err.Error())
		return
	}
	if s.modelTests != nil {
		keep := make([]string, 0, len(view.Profiles))
		for _, profile := range view.Profiles {
			keep = append(keep, profile.ID)
		}
		if pruneErr := s.modelTests.DeleteModelProfileTestsExcept(r.Context(), keep); pruneErr != nil && s.logger != nil {
			s.logger.Warn("清理模型测试记录失败", "error", pruneErr)
		}
	}
	s.recordAudit(r, "model.configuration.update", "model_configuration", view.Revision, "success", map[string]any{"etag": view.ETag})
	writeJSON(w, 200, view)
}
