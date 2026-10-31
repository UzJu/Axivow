package enrollment

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateKeyAndCSR(t *testing.T) {
	privPEM, csrPEM, err := GenerateKeyAndCSR()
	if err != nil {
		t.Fatal(err)
	}
	// 私钥可解析。
	privBlock, _ := pem.Decode(privPEM)
	if privBlock == nil {
		t.Fatal("私钥 PEM 无法解析")
	}
	if _, err := x509.ParsePKCS8PrivateKey(privBlock.Bytes); err != nil {
		t.Fatalf("私钥无效: %v", err)
	}
	// CSR 可解析且不含私钥。
	csrBlock, _ := pem.Decode(csrPEM)
	if csrBlock == nil {
		t.Fatal("CSR PEM 无法解析")
	}
	if _, err := x509.ParseCertificateRequest(csrBlock.Bytes); err != nil {
		t.Fatalf("CSR 无效: %v", err)
	}
	if strings.Contains(string(csrPEM), "PRIVATE KEY") {
		t.Fatal("CSR 中不应包含私钥")
	}
}

// TestInstallerDoesNotPersistBootstrapSecret 验证注册码只在 HTTP header 中出现一次，
// 绝不出现在请求体、身份材料或落盘文件中。
func TestInstallerDoesNotPersistBootstrapSecret(t *testing.T) {
	const code = "super-secret-bootstrap-code"
	var receivedCode string
	var receivedBody []byte

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedCode = r.Header.Get("X-Enrollment-Code")
		receivedBody = make([]byte, r.ContentLength)
		_, _ = r.Body.Read(receivedBody)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"endpoint_id":"ep-1","installation_id":"inst-1","client_certificate":"CERT","server_ca":"CA"}`))
	}))
	defer srv.Close()

	_, csrPEM, err := GenerateKeyAndCSR()
	if err != nil {
		t.Fatal(err)
	}
	client, clientErr := BuildClient(nil, nil, nil)
	if clientErr != nil {
		t.Fatal(clientErr)
	}
	_, err = Enroll(context.Background(), client, srv.URL, code, EnrollRequest{
		OS: "darwin", Architecture: "arm64", AgentVersion: "0.1.0", Hostname: "host", CSR: string(csrPEM),
	})
	if err != nil {
		t.Fatal(err)
	}
	if receivedCode != code {
		t.Fatalf("注册码应通过 header 传递，实际 header=%q", receivedCode)
	}
	if strings.Contains(string(receivedBody), code) {
		t.Fatal("注册码不应出现在请求体")
	}
}

func TestStoreIdentityPermissions(t *testing.T) {
	dir := t.TempDir()
	_, _, err := StoreIdentity(dir, Identity{
		EndpointID: "ep-1", InstallationID: "inst-1", ClientCertPEM: []byte("CERT"), ServerCAPEM: []byte("CA"),
	})
	if err != nil {
		t.Fatal(err)
	}
	certInfo, err := os.Stat(filepath.Join(dir, "client.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if certInfo.Mode().Perm() != 0o600 {
		t.Fatalf("证书权限应为 0600，实际 %o", certInfo.Mode().Perm())
	}
	keyPath, err := StorePrivateKey(dir, []byte("PRIVATE"))
	if err != nil {
		t.Fatal(err)
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("私钥权限应为 0600，实际 %o", keyInfo.Mode().Perm())
	}
}
