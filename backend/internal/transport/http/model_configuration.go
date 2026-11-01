package httptransport

import (
	"errors"
	"net/http"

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
	result, err := models.Test(r.Context(), r.PathValue("id"))
	if err != nil {
		code, status := "model_unavailable", http.StatusBadGateway
		if errors.Is(err, modelprovider.ErrNotConfigured) {
			code, status = "model_not_configured", http.StatusNotFound
		}
		if errors.Is(err, modelprovider.ErrBusy) {
			code, status = "model_busy", http.StatusTooManyRequests
		}
		if errors.Is(err, modelprovider.ErrInvalidOutput) {
			code = "model_invalid_output"
		}
		s.recordAudit(r, "model.test", "model_profile", r.PathValue("id"), code, nil)
		writeError(w, r, status, code, "模型测试未通过；检查配置、网络或模型输出")
		return
	}
	s.recordAudit(r, "model.test", "model_profile", r.PathValue("id"), "success", map[string]any{"input_tokens": result.InputTokens, "output_tokens": result.OutputTokens, "latency_ms": result.LatencyMS})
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
	s.recordAudit(r, "model.configuration.update", "model_configuration", view.Revision, "success", map[string]any{"etag": view.ETag})
	writeJSON(w, 200, view)
}
