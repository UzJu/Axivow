package config

import (
	"strings"
	"testing"
	"time"
)

func validManagerConfig() SandboxRuntimeConfig {
	return SandboxRuntimeConfig{
		Manager: ManagerClientConfig{
			URL:            "https://127.0.0.1:9445",
			CAFile:         "ca.pem",
			CertFile:       "client.pem",
			KeyFile:        "client-key.pem",
			TimeoutSeconds: 420,
		},
		EvalRevision:    "1",
		EvalImageRef:    "registry.example/axivow/sandbox-eval",
		EvalImageDigest: "sha256:" + strings.Repeat("a", 64),
	}
}

func TestSandboxRuntimeConfigValidate(t *testing.T) {
	if err := validManagerConfig().Validate(); err != nil {
		t.Fatalf("有效配置被拒绝: %v", err)
	}
	if err := (SandboxRuntimeConfig{}).Validate(); err == nil || !strings.Contains(err.Error(), "sandbox.manager.url") {
		t.Fatalf("空配置必须因缺少 Manager URL 失败，实际 %v", err)
	}
	cases := []struct {
		name string
		cfg  SandboxRuntimeConfig
		want string
	}{
		{"manager missing cert", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.CertFile = ""
			return c
		}(), "cert_file"},
		{"manager bad timeout", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.Manager.TimeoutSeconds = 5
			return c
		}(), "timeout_seconds"},
		{"bad digest", func() SandboxRuntimeConfig {
			c := validManagerConfig()
			c.EvalImageDigest = "sha256:short"
			return c
		}(), "eval_image_digest"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误应包含 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestManagerClientConfigTimeoutDefault(t *testing.T) {
	if got := (ManagerClientConfig{}).Timeout(); got != 7*time.Minute {
		t.Fatalf("默认超时应为 7m，实际 %s", got)
	}
}

func TestRuncAllowedDefaultsTrue(t *testing.T) {
	if !(SandboxRuntimeConfig{}).RuncAllowed() {
		t.Fatal("runc 必须是默认允许的普通 Docker 运行时")
	}
	disabled := false
	if (SandboxRuntimeConfig{RuncEnabled: &disabled}).RuncAllowed() {
		t.Fatal("runc_enabled=false 必须禁用 runc")
	}
}
