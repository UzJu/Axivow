// Package deepseekharness 是 DeepSeek Harness（dsh）产品 adapter。Harness 基于
// Cordis，模型、工具、Agent 循环与会话存储都由插件组成；Axivow 通过一个原生
// Cordis 插件接入 tools/* 与 session/event 扩展点，本包负责版本/目录解析、
// 资产发现、事件标准化、策略判定与 bundle 安装状态。
//
// 上游契约基线：deepseek-harness 0.2.2-alpha.2（提交
// ce7073d51254c26cd63b22a60835b8f948deb447）。本包只依据该基线的公开文档
// 实现，未在虚拟机实机验证前不得声称同步阻断已经生效。
package deepseekharness

import (
	"errors"
	"strings"
)

const (
	productID      = "deepseek-harness"
	adapterVersion = "0.1.0"

	// AxivowBundleName is the only package Axivow adds to a Harness profile.
	AxivowBundleName = "@axivow/dsh-security"
	// AxivowPluginID is the Cordis row id the bundle inserts.
	AxivowPluginID = "axivow-security"

	// DefaultProfile is used when integrations.deepseek_harness.profile is
	// omitted. It matches the shipped interactive Harness profile.
	DefaultProfile = "web"

	// MinSupportedVersion is the source-inspected baseline. Newer versions are
	// allowed but reported unknown until the same compatibility check runs.
	MinSupportedVersion = "0.2.2-alpha.2"

	DefaultHookTimeoutSeconds = 5
	DefaultMaxObserveInflight = 16
)

// Configuration carries the deployment values that change directory and
// identity resolution. Zero values keep the documented defaults.
type Configuration struct {
	// Enabled mirrors integrations.deepseek_harness.enabled. A disabled
	// integration still discovers and reports assets, but the bridge returns an
	// explicit allow instead of enforcing locally.
	Enabled bool
	// Home overrides the Harness home. Empty resolves DSH_HOME for the current
	// user, otherwise <user home>/.dsh.
	Home string
	// Profile selects the Harness profile whose bundle list Axivow manages.
	Profile string
	// BinaryPath points at a dsh CLI that is not on PATH (for example the
	// desktop application's bundled CLI).
	BinaryPath string
	// RulesVerified is an explicit deployment assertion that the two
	// synchronous control points were verified on the target Harness build.
	// It is opt-in; without it policies and builtin rules stay would_block.
	RulesVerified bool
}

// ErrInvalidProfile rejects profile names that could escape the profiles
// directory. Only a single path segment is accepted.
var ErrInvalidProfile = errors.New("deepseek-harness profile 名只能包含字母、数字、点、下划线和连字符")

// ValidateProfileName enforces one safe path segment and rejects "." / "..".
func ValidateProfileName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return ErrInvalidProfile
	}
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return ErrInvalidProfile
		}
	}
	return nil
}
