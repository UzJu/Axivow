package httptransport

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func buildAgentReleaseBundle(t *testing.T, artifactName string, artifact []byte) []byte {
	t.Helper()
	sum := sha256.Sum256(artifact)
	index := fmt.Sprintf(`releases:
- version: "0.7.0"
  os: darwin
  arch: arm64
  artifact: %s
  file_sha256: "%s"
  signing_identity: local-unsigned
  min_agent_version: "0.7.0"
  mods_bundle_sha256: "mods"
  release_notes: ""
`, artifactName, hex.EncodeToString(sum[:]))

	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, file := range []struct {
		name string
		data []byte
	}{
		{"release-index.yaml", []byte(index)},
		{artifactName, artifact},
	} {
		hdr := &tar.Header{Name: file.name, Mode: 0o644, Size: int64(len(file.data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("写入 tar 头: %v", err)
		}
		if _, err := tw.Write(file.data); err != nil {
			t.Fatalf("写入 tar 内容: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("关闭 tar: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("关闭 gzip: %v", err)
	}
	return buf.Bytes()
}

func multipartReleaseRequest(t *testing.T, bundle []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("bundle", "axivow-agent-releases.tar.gz")
	if err != nil {
		t.Fatalf("创建 multipart: %v", err)
	}
	if _, err := part.Write(bundle); err != nil {
		t.Fatalf("写入 multipart: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("关闭 multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-releases", &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	return req
}

func TestPublishAgentReleasesHandlerStoresBundle(t *testing.T) {
	dir := t.TempDir()
	artifact := []byte("agent-binary")
	name := "axivow-agent-0.7.0-darwin-arm64.tar.gz"
	srv := &server{agentReleasesDir: dir}

	rec := httptest.NewRecorder()
	srv.handlePublishAgentReleases(rec, multipartReleaseRequest(t, buildAgentReleaseBundle(t, name, artifact)))

	if rec.Code != http.StatusCreated {
		t.Fatalf("状态码 = %d，响应 %s", rec.Code, rec.Body.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil || !bytes.Equal(got, artifact) {
		t.Fatalf("制品未落盘: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "release-index.yaml")); err != nil {
		t.Fatalf("索引未写入: %v", err)
	}
}

func TestPublishAgentReleasesHandlerRejectsInvalidBundle(t *testing.T) {
	srv := &server{agentReleasesDir: t.TempDir()}
	rec := httptest.NewRecorder()
	srv.handlePublishAgentReleases(rec, multipartReleaseRequest(t, []byte("not-a-tar")))

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("状态码 = %d，期望 422，响应 %s", rec.Code, rec.Body.String())
	}
}

func TestPublishAgentReleasesRequiresPermission(t *testing.T) {
	srv := &server{}
	handler := srv.requirePermission(identity.PermAgentReleasesWrite,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))

	cases := []struct {
		name string
		role string
		auth bool
		code int
	}{
		{name: "unauthenticated", code: http.StatusUnauthorized},
		{name: "platform_admin", auth: true, role: identity.RolePlatformAdmin, code: http.StatusNoContent},
		{name: "viewer", auth: true, role: identity.RoleViewer, code: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/agent-releases", nil)
			if tc.auth {
				req = req.WithContext(context.WithValue(req.Context(), principalKey, principal{
					User: identity.User{Role: tc.role},
				}))
			}
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.code {
				t.Fatalf("状态码 = %d，期望 %d", rec.Code, tc.code)
			}
		})
	}
}
