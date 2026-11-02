package deepseekharness

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// GateReport is the observed Harness profile state that decides whether the
// Axivow bundle can receive events for one Harness home/profile pair.
type GateReport struct {
	HarnessHome    string
	Profile        string
	ProfileDir     string
	Version        string
	VersionState   adapter.CapabilityState
	Selected       bool
	BundleResolved bool
	State          string
	Reason         string
}

type profileManifest struct {
	Name string `json:"name"`
	DSH  struct {
		Profile struct {
			Bundles []string `json:"bundles"`
		} `json:"profile"`
	} `json:"dsh"`
	Dependencies map[string]string `json:"dependencies"`
}

// GateState reads the Harness profile manifest and the installed bundle. A
// missing profile or bundle is reported as unsupported, never as safe.
func (a *Adapter) GateState(home string) GateReport {
	harnessHome := a.HarnessHome(home)
	profile := a.Profile()
	profileDir := ProfileDir(harnessHome, profile)
	report := GateReport{
		HarnessHome: harnessHome,
		Profile:     profile,
		ProfileDir:  profileDir,
		State:       "unknown",
	}
	report.Version, report.Reason = detectVersion(home, a.Configuration().BinaryPath)
	report.VersionState = versionState(report.Version)
	if report.VersionState == adapter.CapabilityUnsupported {
		report.State = "unsupported_version"
		report.Reason = "DeepSeek Harness 版本低于源码核对基线 " + MinSupportedVersion
		return report
	}
	// A newer (or undetectable) version is allowed to install and run, but its
	// capabilities below stay unknown until the same compatibility check runs.

	info, err := os.Stat(profileDir)
	if err != nil || !info.IsDir() {
		report.State = "profile_missing"
		report.Reason = "Harness profile 目录不存在：" + profileDir
		return report
	}
	data, err := os.ReadFile(ProfilePackagePath(harnessHome, profile))
	if err != nil {
		report.State = "manifest_unreadable"
		report.Reason = "无法读取 profile package.json：" + err.Error()
		return report
	}
	var manifest profileManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		report.State = "manifest_invalid"
		report.Reason = "profile package.json 不是有效 JSON：" + err.Error()
		return report
	}
	for _, name := range manifest.DSH.Profile.Bundles {
		if strings.TrimSpace(name) == AxivowBundleName {
			report.Selected = true
			break
		}
	}
	if !report.Selected {
		report.State = "not_selected"
		report.Reason = "profile 的 dsh.profile.bundles 未选择 " + AxivowBundleName
		return report
	}
	if !BundleResolved(profileDir, profile) {
		report.State = "bundle_incomplete"
		report.Reason = "profile 未解析到完整的 " + AxivowBundleName + "（缺少 package.json 或 bridge.json）"
		return report
	}
	report.BundleResolved = true
	report.State = "ok"
	report.Reason = ""
	return report
}

// BundleResolved reports whether a profile can resolve a complete Axivow
// bundle: the package manifest must name it and the installer-written
// bridge.json must exist and belong to the same profile. Requiring both keeps a
// packed/copied package without its bridge configuration from being reported as
// a working installation. It never runs the Harness CLI, so hook gating stays
// cheap.
func BundleResolved(profileDir, profile string) bool {
	bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(AxivowBundleName))
	data, err := os.ReadFile(filepath.Join(bundleDir, "package.json"))
	if err != nil {
		return false
	}
	var manifest profileManifest
	if err := json.Unmarshal(data, &manifest); err != nil || manifest.Name != AxivowBundleName {
		return false
	}
	// 每个被 import 的 ESM 模块都必须真的在包里：只检查 package.json 会把
	// packer/embed 漏文件误报成可用安装。
	for _, name := range []string{"index.js", "session.js"} {
		if info, err := os.Stat(filepath.Join(bundleDir, name)); err != nil || info.IsDir() {
			return false
		}
	}
	bridgeData, err := os.ReadFile(filepath.Join(bundleDir, "bridge.json"))
	if err != nil {
		return false
	}
	var bridge bridgeFile
	if err := json.Unmarshal(bridgeData, &bridge); err != nil {
		return false
	}
	if bridge.BundleName != AxivowBundleName {
		return false
	}
	return bridge.Profile == "" || bridge.Profile == profile
}

// Capabilities reports the honest state of this adapter for one user home.
// Synchronous control points stay pending_review until they are verified on a
// real Harness runtime; observing is supported once the bundle is installed.
func (a *Adapter) Capabilities(home string) []adapter.Capability {
	gate := a.GateState(home)
	caps := []adapter.Capability{{
		Name:           productID + ".version",
		State:          gate.VersionState,
		Reason:         versionReason(gate),
		ProductVersion: gate.Version,
		Surface:        "unknown",
	}}
	state := capabilityStateForGate(gate)
	reason := gate.Reason
	if state == adapter.CapabilityUnknown && reason == "" {
		reason = "DeepSeek Harness 版本高于已核对基线，尚未完成兼容检查"
	}
	caps = append(caps,
		adapter.Capability{Name: "hook:install", State: state, Reason: reason, ProductVersion: gate.Version, Surface: "plugin"},
		adapter.Capability{Name: "hook:plugin", State: state, Reason: reason, ProductVersion: gate.Version, Surface: "plugin"},
		adapter.Capability{Name: "hook:surface:plugin", State: state, Reason: reason, ProductVersion: gate.Version, Surface: "plugin"},
	)
	for _, event := range observeEvents {
		caps = append(caps, adapter.Capability{
			Name: "hook:observe:" + event, State: state, Actions: []string{"observe"},
			Reason: reason, ProductVersion: gate.Version, Surface: "plugin",
		})
	}
	for _, event := range synchronousEvents {
		syncState := state
		syncReason := reason
		if state == adapter.CapabilitySupported {
			syncState = adapter.CapabilityPendingReview
			syncReason = "控制点已按上游源码契约接入，尚未在真实 Harness 运行时验证；策略仍按该控制点执行"
		}
		caps = append(caps, adapter.Capability{
			Name: "hook:sync:" + event, State: syncState, Actions: []string{"observe", "block"},
			Reason: syncReason, ProductVersion: gate.Version, Surface: "plugin",
		})
	}
	return caps
}

func versionReason(gate GateReport) string {
	switch gate.VersionState {
	case adapter.CapabilityUnsupported:
		return "DeepSeek Harness 版本低于源码核对基线 " + MinSupportedVersion
	case adapter.CapabilityUnknown:
		if gate.Version == "" {
			return "无法探测 DeepSeek Harness 版本"
		}
		return "DeepSeek Harness 版本高于已核对基线，尚未完成兼容检查"
	default:
		return ""
	}
}

// capabilityStateForGate maps a gate report to a capability state. Explicit
// product-side failures are unsupported; an installed but version-unverified
// bundle stays unknown so a console never shows a guessed "supported".
func capabilityStateForGate(gate GateReport) adapter.CapabilityState {
	switch gate.State {
	case "ok":
		if gate.VersionState == adapter.CapabilitySupported {
			return adapter.CapabilitySupported
		}
		return adapter.CapabilityUnknown
	case "profile_missing", "not_selected", "bundle_incomplete", "unsupported_version":
		return adapter.CapabilityUnsupported
	default:
		return adapter.CapabilityUnknown
	}
}
