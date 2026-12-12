package config

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
	"time"
)

// ManagerClientConfig is the Backend -> Sandbox Manager internal mTLS client.
type ManagerClientConfig struct {
	URL            string `yaml:"url"`
	CAFile         string `yaml:"ca_file"`
	CertFile       string `yaml:"cert_file"`
	KeyFile        string `yaml:"key_file"`
	TimeoutSeconds int    `yaml:"timeout_seconds"`
}

func (c ManagerClientConfig) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return 7 * time.Minute
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// SandboxRuntimeConfig configures Skill evaluation and the optional general Sandbox Manager.
type SandboxRuntimeConfig struct {
	SkillRunnerSocket  string              `yaml:"skill_runner_socket"`
	Manager            ManagerClientConfig `yaml:"manager"`
	EvalRevision       string              `yaml:"eval_revision"`
	EvalImageRef       string              `yaml:"eval_image_ref"`
	EvalImageDigest    string              `yaml:"eval_image_digest"`
	SessionImageRef    string              `yaml:"session_image_ref"`
	SessionImageDigest string              `yaml:"session_image_digest"`
	// RuncEnabled controls whether console users may request runc. It defaults
	// to true because ordinary Docker is the product default; operators can
	// disable it to force kata where every node provides KVM.
	RuncEnabled *bool `yaml:"runc_enabled,omitempty"`
}

func (c SandboxRuntimeConfig) SkillConfigured() bool {
	return c.SkillRunnerSocket != "" || c.Manager.URL != ""
}

func (c SandboxRuntimeConfig) ValidateSkill() error {
	if c.SkillRunnerSocket == "" {
		return c.Validate()
	}
	if !filepath.IsAbs(c.SkillRunnerSocket) || len(c.SkillRunnerSocket) > 100 {
		return fmt.Errorf("sandbox.skill_runner_socket 必须是长度不超过 100 字节的绝对路径")
	}
	if !c.RuncAllowed() {
		return fmt.Errorf("本地 Skill Runner 需要启用 runc")
	}
	return nil
}

// RuncAllowed reports whether runc may be requested. A missing value means true.
func (c SandboxRuntimeConfig) RuncAllowed() bool {
	if c.RuncEnabled == nil {
		return true
	}
	return *c.RuncEnabled
}

func (c SandboxRuntimeConfig) EffectiveSessionImage() (string, string) {
	if c.SessionImageRef == "" {
		return c.EvalImageRef, c.EvalImageDigest
	}
	return c.SessionImageRef, c.SessionImageDigest
}

func (c SandboxRuntimeConfig) EffectiveEvalRevision() string {
	if c.EvalRevision == "" {
		return "1"
	}
	return c.EvalRevision
}

func (c SandboxRuntimeConfig) Validate() error {
	if c.Manager.URL == "" {
		return fmt.Errorf("sandbox.manager.url 必填")
	}
	if c.EvalImageRef == "" || strings.Contains(c.EvalImageRef, ":latest") {
		return fmt.Errorf("sandbox.eval_image_ref 必填且禁止 latest")
	}
	if !strings.HasPrefix(c.EvalImageDigest, "sha256:") || len(c.EvalImageDigest) != 71 {
		return fmt.Errorf("sandbox.eval_image_digest 必须是 sha256:<64 hex>")
	}
	if c.SessionImageRef != "" && (strings.Contains(c.SessionImageRef, ":latest") || !strings.HasPrefix(c.SessionImageDigest, "sha256:") || len(c.SessionImageDigest) != 71) {
		return fmt.Errorf("sandbox.session_image_ref/session_image_digest 必须固定 digest 且禁止 latest")
	}
	u, err := url.Parse(c.Manager.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("sandbox.manager.url 必须是无用户信息、无查询与片段的 https 地址")
	}
	if c.Manager.CAFile == "" || c.Manager.CertFile == "" || c.Manager.KeyFile == "" {
		return fmt.Errorf("sandbox.manager 必须配置 ca_file、cert_file 与 key_file")
	}
	if c.Manager.TimeoutSeconds != 0 && (c.Manager.TimeoutSeconds < 30 || c.Manager.TimeoutSeconds > 3600) {
		return fmt.Errorf("sandbox.manager.timeout_seconds 必须在 30 到 3600 之间")
	}
	return nil
}
