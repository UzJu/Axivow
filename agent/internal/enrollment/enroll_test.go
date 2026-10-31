package enrollment

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRunEnrollmentStoresIdentityAndNeverCode(t *testing.T) {
	const code = "one-time-code-secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Enrollment-Code") != code {
			t.Errorf("注册码应经 header 传递")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"endpoint_id":"ep-1","installation_id":"inst-1","client_certificate":"CERT","server_ca":"CA"}`))
	}))
	defer srv.Close()

	dir := t.TempDir()
	identity, err := Run(context.Background(), srv.URL, code, "0.1.0", "host", dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if identity.EndpointID != "ep-1" || identity.InstallationID != "inst-1" {
		t.Fatalf("身份不完整：%+v", identity)
	}
	// 身份材料与私钥均已落盘，且不包含注册码。
	for _, name := range []string{"client.pem", "ca.pem", "private.pem", "installation.id"} {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("缺少 %s：%v", name, err)
		}
		if strings.Contains(string(data), code) {
			t.Fatalf("%s 泄漏了注册码", name)
		}
	}
	// private.pem 权限 0600。
	info, err := os.Stat(filepath.Join(dir, "private.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("私钥权限应为 0600，实际 %o", info.Mode().Perm())
	}
}
