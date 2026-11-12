package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func baseGatewayTestConfig() Config {
	var c Config
	c.HTTPAddr = "127.0.0.1:8000"
	c.GRPCAddr = "127.0.0.1:9443"
	c.Database = Database{Host: "localhost", Port: 5432, Name: "axivow", User: "axivow", PasswordFile: "secret", SSLMode: "disable"}
	c.Session = Session{IdleTimeout: Duration(time.Hour), AbsoluteTimeout: Duration(2 * time.Hour)}
	c.Auth = Auth{LoginMaxFailures: 5, LoginFailureWindow: Duration(10 * time.Minute), LoginLockDuration: Duration(15 * time.Minute)}
	c.Enrollment = Enrollment{TokenTTL: Duration(time.Hour)}
	c.Assets = Assets{SkillUploadMaxBytes: 1024}
	c.applyDefaults()
	return c
}

func TestGatewayTraceContentRetentionDefault(t *testing.T) {
	c := baseGatewayTestConfig()
	if c.Gateway.TraceContentRetentionDays != 7 {
		t.Fatalf("默认保留期 = %d，期望 7", c.Gateway.TraceContentRetentionDays)
	}
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestGatewayTraceContentRetentionRange(t *testing.T) {
	for _, days := range []int{-1, 366} {
		c := baseGatewayTestConfig()
		c.Gateway.TraceContentRetentionDays = days
		err := c.validate("backend.yaml")
		if err == nil || !strings.Contains(err.Error(), "gateway.trace_content_retention_days") {
			t.Fatalf("保留期 %d 应被拒绝: %v", days, err)
		}
	}
	c := baseGatewayTestConfig()
	c.Gateway.TraceContentRetentionDays = 365
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("365 天应通过: %v", err)
	}
}

func TestGatewayRetentionDefaults(t *testing.T) {
	c := baseGatewayTestConfig()
	if c.Gateway.RequestLogRetentionDays != 7 {
		t.Fatalf("请求记录默认保留期 = %d，期望 7", c.Gateway.RequestLogRetentionDays)
	}
	if c.Gateway.AuditRetentionDays != 90 {
		t.Fatalf("审计默认保留期 = %d，期望 90", c.Gateway.AuditRetentionDays)
	}
	if c.Gateway.TraceRetentionDays != 90 {
		t.Fatalf("trace 默认保留期 = %d，期望 90", c.Gateway.TraceRetentionDays)
	}
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestGatewayRetentionRanges(t *testing.T) {
	cases := []struct {
		name  string
		set   func(*Config, int)
		bad   []int
		good  int
		field string
	}{
		{"request_log", func(c *Config, v int) { c.Gateway.RequestLogRetentionDays = v }, []int{-1, 366}, 365, "gateway.request_log_retention_days"},
		{"audit", func(c *Config, v int) { c.Gateway.AuditRetentionDays = v }, []int{-1, 3651}, 3650, "gateway.audit_retention_days"},
		{"trace", func(c *Config, v int) { c.Gateway.TraceRetentionDays = v }, []int{-1, 3651}, 3650, "gateway.trace_retention_days"},
	}
	for _, tc := range cases {
		for _, days := range tc.bad {
			c := baseGatewayTestConfig()
			tc.set(&c, days)
			err := c.validate("backend.yaml")
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("%s 保留期 %d 应被拒绝: %v", tc.name, days, err)
			}
		}
		c := baseGatewayTestConfig()
		tc.set(&c, tc.good)
		if err := c.validate("backend.yaml"); err != nil {
			t.Fatalf("%s 保留期 %d 应通过: %v", tc.name, tc.good, err)
		}
	}
}

const gatewayScopedTokenYAML = `
http_addr: "127.0.0.1:8000"
grpc_addr: "127.0.0.1:9443"
database:
  host: localhost
  port: 5432
  name: axivow
  user: axivow
  password_file: "db-password"
  ssl_mode: disable
session:
  idle_timeout: 1h
  absolute_timeout: 2h
auth:
  login_max_failures: 5
  login_failure_window: 10m
  login_lock_duration: 15m
enrollment:
  token_ttl: 1h
assets:
  skill_upload_max_bytes: 1024
policy_signing:
  key_file: "policy-signing.pem"
gateway:
  token_file: "main-token"
  bundle_token_file: "bundle-token"
  credential_token_file: "credential-token"
  ingest_token_file: "ingest-token"
`

// writeGatewayConfigFixture writes a full valid backend config plus the Secret
// files it references and returns the config path and its directory.
func writeGatewayConfigFixture(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range map[string]string{
		"db-password":      "db-secret",
		"main-token":       "main-token-value",
		"bundle-token":     "bundle-token-value",
		"credential-token": "credential-token-value",
		"ingest-token":     "ingest-token-value",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "backend.yaml")
	if err := os.WriteFile(path, []byte(gatewayScopedTokenYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func TestGatewayScopedTokenFilesResolve(t *testing.T) {
	path, dir := writeGatewayConfigFixture(t)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	for name, got := range map[string]string{
		"bundle_token_file":     c.Gateway.BundleTokenPath,
		"credential_token_file": c.Gateway.CredentialTokenPath,
		"ingest_token_file":     c.Gateway.IngestTokenPath,
	} {
		if !filepath.IsAbs(got) || !strings.HasPrefix(got, dir) {
			t.Fatalf("%s 解析为 %q，期望位于 %s 下的绝对路径", name, got, dir)
		}
	}
	if c.Gateway.BundleTokenPath != filepath.Join(dir, "bundle-token") {
		t.Fatalf("bundle token path = %q", c.Gateway.BundleTokenPath)
	}
}

func TestGatewayScopedTokenFilesFailWhenMissing(t *testing.T) {
	for _, name := range []string{"bundle-token", "credential-token", "ingest-token"} {
		t.Run(name, func(t *testing.T) {
			path, dir := writeGatewayConfigFixture(t)
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(path); err == nil || !strings.Contains(err.Error(), strings.ReplaceAll(name, "-", "_")) {
				t.Fatalf("缺少 %s 时应启动失败，得到 %v", name, err)
			}
		})
	}
}

func TestGatewayScopedTokenFilesFailWhenEmpty(t *testing.T) {
	path, dir := writeGatewayConfigFixture(t)
	if err := os.WriteFile(filepath.Join(dir, "ingest-token"), []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "ingest_token_file") {
		t.Fatalf("空 ingest token 文件应启动失败，得到 %v", err)
	}
}

func TestGatewayScopedTokenFilesOptional(t *testing.T) {
	body := strings.Replace(gatewayScopedTokenYAML, `  bundle_token_file: "bundle-token"
  credential_token_file: "credential-token"
  ingest_token_file: "ingest-token"
`, "", 1)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte("db-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backend.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load(path)
	if err != nil {
		t.Fatalf("未配置 scope token 时应正常加载: %v", err)
	}
	if c.Gateway.BundleTokenPath != "" || c.Gateway.CredentialTokenPath != "" || c.Gateway.IngestTokenPath != "" {
		t.Fatalf("未配置时路径应为空: %+v", c.Gateway)
	}
}

func TestGatewayScopedTokenRejectsUnknownField(t *testing.T) {
	body := strings.Replace(gatewayScopedTokenYAML, "  ingest_token_file:", "  ingest_token_files:", 1)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte("db-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backend.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "ingest_token_files") {
		t.Fatalf("未知字段应启动失败，得到 %v", err)
	}
}

// writeGatewayConfigWithPreviousKEK writes a valid backend config whose gateway
// section configures both a current and a previous KEK file.
func writeGatewayConfigWithPreviousKEK(t *testing.T) (string, string) {
	t.Helper()
	body := strings.Replace(gatewayScopedTokenYAML, `  ingest_token_file: "ingest-token"
`, `  ingest_token_file: "ingest-token"
  kek_file: "current-kek"
  previous_kek_file: "previous-kek"
`, 1)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"db-password":      "db-secret",
		"main-token":       "main-token-value",
		"bundle-token":     "bundle-token-value",
		"credential-token": "credential-token-value",
		"ingest-token":     "ingest-token-value",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "backend.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func TestGatewayPreviousKEKFileResolves(t *testing.T) {
	path, dir := writeGatewayConfigWithPreviousKEK(t)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Gateway.KEKPath != filepath.Join(dir, "current-kek") {
		t.Fatalf("kek_file 路径 = %q", c.Gateway.KEKPath)
	}
	if c.Gateway.PreviousKEKPath != filepath.Join(dir, "previous-kek") {
		t.Fatalf("previous_kek_file 路径 = %q", c.Gateway.PreviousKEKPath)
	}
}

func TestGatewayPreviousKEKFileOptional(t *testing.T) {
	path, _ := writeGatewayConfigFixture(t)
	c, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if c.Gateway.PreviousKEKFile != "" || c.Gateway.PreviousKEKPath != "" {
		t.Fatalf("未配置时 previous KEK 应为空: %+v", c.Gateway)
	}
}

func TestGatewayPreviousKEKRejectsUnknownField(t *testing.T) {
	body := strings.Replace(gatewayScopedTokenYAML, "  ingest_token_file:", "  previous_kek_files: \"x\"\n  ingest_token_file:", 1)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "db-password"), []byte("db-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "backend.yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "previous_kek_files") {
		t.Fatalf("未知字段应启动失败，得到 %v", err)
	}
}
