package httptransport

import (
	"errors"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// handleListAgentReleases returns the deployment's release index.
func (s *server) handleListAgentReleases(w http.ResponseWriter, r *http.Request) {
	releases, err := inventory.LoadMergedReleases(s.agentReleasesDir, s.agentUploadsDir)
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
	// The installer takes the first entry for its OS/arch; return the newest
	// version first so an older release is never installed by mistake.
	sort.SliceStable(filtered, func(i, j int) bool {
		return compareSemver(filtered[i].Version, filtered[j].Version) > 0
	})
	writeList(w, filtered, "")
}

// handleGetAgentRelease serves a signed artifact with ETag=SHA-256.
func (s *server) handleGetAgentRelease(w http.ResponseWriter, r *http.Request) {
	releases, err := inventory.LoadMergedReleases(s.agentReleasesDir, s.agentUploadsDir)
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
	path, err := inventory.ArtifactPath(rel, s.agentUploadsDir, s.agentReleasesDir)
	if errors.Is(err, os.ErrNotExist) {
		writeError(w, r, http.StatusNotFound, "artifact_missing", "制品文件缺失")
		return
	}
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
	// ServeContent 不主动写 Content-Length：大文件会走 chunked，Agent 端
	// 由于无法在写盘前锚定大小会拒绝升级。显式声明大小（与哈希校验一致）。
	w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	http.ServeContent(w, r, rel.Artifact, info.ModTime(), f)
}
