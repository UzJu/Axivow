package enrollment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestEnrollSendsCodeInHeaderOnly 验证注册码只在 HTTP header 中出现一次，绝不进入
// 请求体；注册不再发送 CSR，响应中的 agent_token 被返回给调用方。
func TestEnrollSendsCodeInHeaderOnly(t *testing.T) {
	const code = "super-secret-bootstrap-code"
	var receivedCode, receivedAuthorization string
	var receivedBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedCode = r.Header.Get("X-Enrollment-Code")
		receivedAuthorization = r.Header.Get("Authorization")
		receivedBody = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(receivedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"endpoint_id":"ep-1","installation_id":"inst-1","organization_id":"org-1","agent_token":"tok-1"}`))
	}))
	defer srv.Close()

	identity, err := Enroll(context.Background(), NewHTTPClient(), srv.URL, code, EnrollRequest{
		OS: "darwin", Architecture: "arm64", AgentVersion: "0.1.0", Hostname: "host",
	})
	if err != nil {
		t.Fatal(err)
	}
	if identity.EndpointID != "ep-1" || identity.InstallationID != "inst-1" ||
		identity.OrganizationID != "org-1" || identity.AgentToken != "tok-1" {
		t.Fatalf("身份不完整：%+v", identity)
	}
	if receivedCode != code {
		t.Fatalf("注册码应通过 header 传递，实际 header=%q", receivedCode)
	}
	if strings.Contains(string(receivedBody), code) {
		t.Fatal("注册码不应出现在请求体")
	}
	if strings.Contains(string(receivedBody), "csr") {
		t.Fatal("注册请求不应再包含 CSR")
	}
	if receivedAuthorization != "" {
		t.Fatal("注册请求不应携带 Authorization header")
	}
}

func TestStoreIdentityPermissions(t *testing.T) {
	requireIdentityACLCompatible(t)
	dir := t.TempDir()
	// 旧版 CA/mTLS 身份残留应在重新注册时清理。
	for _, legacy := range []string{"client.pem", "private.pem", "ca.pem"} {
		if err := os.WriteFile(filepath.Join(dir, legacy), []byte("LEGACY"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := StoreIdentity(dir, Identity{EndpointID: "ep-1", InstallationID: "inst-1", OrganizationID: "org-1", AgentToken: "tok-1"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{AgentTokenFile, InstallationIDFile, OrganizationIDFile, EndpointIDFile} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("缺少 %s：%v", name, err)
		}
		if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
			t.Fatalf("%s 权限应为 0600，实际 %o", name, info.Mode().Perm())
		}
	}
	token, err := os.ReadFile(filepath.Join(dir, AgentTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(token) != "tok-1" {
		t.Fatalf("agent_token 内容错误：%q", token)
	}
	loaded, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.OrganizationID != "org-1" {
		t.Fatalf("organization.id 未加载：%q", loaded.OrganizationID)
	}
	if loaded.EndpointID != "ep-1" {
		t.Fatalf("endpoint.id 未加载：%q", loaded.EndpointID)
	}
	for _, legacy := range []string{"client.pem", "private.pem", "ca.pem"} {
		if _, err := os.Stat(filepath.Join(dir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("旧身份文件 %s 应被清理", legacy)
		}
	}
}

// 旧安装没有 endpoint.id 时仍必须能启动；该身份不声明 v3 offer 能力。
func TestLoadIdentityWithoutEndpointID(t *testing.T) {
	requireIdentityACLCompatible(t)
	dir := t.TempDir()
	if err := StoreIdentity(dir, Identity{InstallationID: "inst-1", AgentToken: "tok-1"}); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadIdentity(dir)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.EndpointID != "" {
		t.Fatalf("缺少 endpoint.id 时应为空，实际 %q", loaded.EndpointID)
	}
}

func TestLoadIdentityRejectsMissingOrEmptyToken(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadIdentity(dir); err == nil {
		t.Fatal("缺少 agent_token 时应报错")
	}
	if err := os.WriteFile(filepath.Join(dir, InstallationIDFile), []byte("inst-1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err == nil {
		t.Fatal("缺少 agent_token 时应报错")
	}
	if err := os.WriteFile(filepath.Join(dir, AgentTokenFile), []byte("  \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadIdentity(dir); err == nil {
		t.Fatal("空 agent_token 时应报错")
	}
}
