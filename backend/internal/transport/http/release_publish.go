package httptransport

import (
	"errors"
	"io"
	"net/http"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

type publishAgentReleasesResponse struct {
	Published []inventory.PublishedRelease `json:"published"`
}

// handlePublishAgentReleases accepts a tar.gz release bundle (release-index
// plus artifacts) and publishes it into the writable uploads directory.
// Validation is all-or-nothing: a bundle that fails hash or signature
// verification leaves the published set unchanged.
func (s *server) handlePublishAgentReleases(w http.ResponseWriter, r *http.Request) {
	if s.agentReleasesDir == "" {
		writeError(w, r, http.StatusServiceUnavailable, "release_uploads_disabled", "部署未配置 Agent 发布目录")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, inventory.MaxReleaseBundleBytes)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求必须是 multipart/form-data")
		return
	}

	var (
		published []inventory.PublishedRelease
		found     bool
	)
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "读取上传内容失败")
			return
		}
		if part.FormName() != "bundle" || part.FileName() == "" {
			part.Close()
			continue
		}
		if found {
			part.Close()
			writeError(w, r, http.StatusBadRequest, "invalid_request", "一次只能上传一个发布包")
			return
		}
		found = true
		published, err = inventory.PublishReleaseBundle(
			s.agentReleasesDir, s.agentUploadsDir, s.agentReleasesPublicKeyPath, part)
		part.Close()
		if err != nil {
			var maxErr *http.MaxBytesError
			switch {
			case errors.As(err, &maxErr), errors.Is(err, inventory.ErrReleaseBundleTooLarge):
				writeError(w, r, http.StatusRequestEntityTooLarge, "too_large", "发布包超过大小上限")
			case errors.Is(err, inventory.ErrReleaseBundleInvalid):
				writeError(w, r, http.StatusUnprocessableEntity, "invalid_release_bundle", err.Error())
			default:
				if s.logger != nil {
					s.logger.Error("发布 Agent 制品失败", "error", err)
				}
				writeError(w, r, http.StatusInternalServerError, "internal_error", "发布 Agent 制品失败")
			}
			return
		}
	}
	if !found {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "缺少 bundle 文件")
		return
	}

	s.recordAudit(r, "agent.release.publish", "agent_release", "", "success", map[string]any{
		"published": published,
	})
	writeJSON(w, http.StatusCreated, publishAgentReleasesResponse{Published: published})
}
