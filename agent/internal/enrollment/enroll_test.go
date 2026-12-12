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

func TestRunEnrollmentStoresAgentTokenAndNeverCode(t *testing.T) {
	requireIdentityACLCompatible(t)
	const code = "one-time-code-secret"
	const token = "agent-token-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Enrollment-Code") != code {
			t.Errorf("注册码应经 header 传递")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"endpoint_id":"ep-1","installation_id":"inst-1","agent_token":"` + token + `"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	identity, err := Run(context.Background(), srv.URL, code, "0.1.0", "host", dir)
	if err != nil {
		t.Fatal(err)
	}
	if identity.EndpointID != "ep-1" || identity.InstallationID != "inst-1" || identity.AgentToken != token {
		t.Fatalf("身份不完整：%+v", identity)
	}

	tokenData, err := os.ReadFile(filepath.Join(dir, AgentTokenFile))
	if err != nil {
		t.Fatalf("缺少 %s：%v", AgentTokenFile, err)
	}
	if string(tokenData) != token {
		t.Fatalf("agent_token 内容错误：%q", tokenData)
	}
	info, err := os.Stat(filepath.Join(dir, AgentTokenFile))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 && runtime.GOOS != "windows" {
		t.Fatalf("agent_token 权限应为 0600，实际 %o", info.Mode().Perm())
	}

	installData, err := os.ReadFile(filepath.Join(dir, InstallationIDFile))
	if err != nil {
		t.Fatalf("缺少 %s：%v", InstallationIDFile, err)
	}
	if string(installData) != "inst-1" {
		t.Fatalf("installation.id 内容错误：%q", installData)
	}

	// 不再生成私钥、客户端证书或 CA。
	for _, legacy := range []string{"client.pem", "private.pem", "ca.pem"} {
		if _, err := os.Stat(filepath.Join(dir, legacy)); !os.IsNotExist(err) {
			t.Fatalf("%s 不应再生成", legacy)
		}
	}

	// 任何落盘文件都不得包含注册码。
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), code) {
			t.Fatalf("%s 泄漏了注册码", entry.Name())
		}
	}
}
