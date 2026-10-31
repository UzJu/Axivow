package httptransport

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// handleListAgentReleases returns the deployment's release index.
func (s *server) handleListAgentReleases(w http.ResponseWriter, r *http.Request) {
	releases, err := inventory.LoadReleaseIndex(s.agentReleasesDir)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "release_index_invalid", "release-index 无效: "+err.Error())
		return
	}
	filtered := releases[:0]
	for _, rel := range releases {
		if v := r.URL.Query().Get("os"); v != "" && rel.OS != v {
			continue
		}
		if v := r.URL.Query().Get("arch"); v != "" && rel.Arch != v {
			continue
		}
		if v := r.URL.Query().Get("version"); v != "" && rel.Version != v {
			continue
		}
		filtered = append(filtered, rel)
	}
	if filtered == nil {
		filtered = []inventory.AgentRelease{}
	}
	writeList(w, filtered, "")
}

// handleGetAgentRelease serves a signed artifact with ETag=SHA-256.
func (s *server) handleGetAgentRelease(w http.ResponseWriter, r *http.Request) {
	releases, err := inventory.LoadReleaseIndex(s.agentReleasesDir)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "release_index_invalid", "release-index 无效")
		return
	}
	rel, ok := inventory.FindRelease(releases, r.PathValue("version"), r.PathValue("os"), r.PathValue("arch"))
	if !ok {
		writeError(w, r, http.StatusNotFound, "not_found", "该版本/平台的 Agent 制品尚未发布")
		return
	}
	if etag := r.Header.Get("If-None-Match"); etag != "" && strings.Trim(etag, `"`) == rel.FileSHA256 {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	path, err := inventory.ReleasePath(s.agentReleasesDir, rel)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_release", err.Error())
		return
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, r, http.StatusNotFound, "artifact_missing", "制品文件缺失")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取制品失败")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "读取制品失败")
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+rel.FileSHA256+`"`)
	w.Header().Set("Content-Disposition", `attachment; filename="`+rel.Artifact+`"`)
	http.ServeContent(w, r, rel.Artifact, info.ModTime(), f)
}

// handleGetAgentCA returns the deployment Agent CA certificate so installers
// can verify the agent endpoint TLS certificate.
func (s *server) handleGetAgentCA(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="agent-ca-cert.pem"`)
	_, _ = w.Write(s.ca.CertificatePEM())
}
