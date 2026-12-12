// Cline 能力上报与 Axivow 侧 Hook 运行证据。
//
// 能力按扩展版本、hooksEnabled、只读发现结果和 Axivow 自己记录的首个事件证据
// 逐项声明；任何非 supported 条目都带原因，绝不把“已注册 adapter”“已安装脚本”
// 当作事件已生效。契约见 docs/architecture/cline-adapter-hooks.md §1、§3、§6。
package cline

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	clinediscovery "github.com/UzJu/Axivow/agent/internal/discovery/cline"
)

const (
	// minHooksVersion 是 Cline 首次提供 hooks 的扩展版本。
	minHooksVersion = "3.36.0"
	// auditedHooksVersion 是逐事件接线经过源码核对的验收基线；其他 3.36+ 版本
	// 允许安装，但所有事件能力在真实客户端验证前都保持 pending_review。
	auditedHooksVersion = "4.1.26"

	surfaceVSCode = "vs-code"

	// vsCodeVerifiedVersion 是扩展表面完成真实客户端事件派发验证的精确版本：
	// 2026-12-11 在 Ubuntu 24.04 arm64 VM 上用 VS Code 1.150.0 + Cline 4.1.28
	// 运行成功任务与取消任务，6 个已接线事件全部派发（含 TaskCancel，
	// completionStatus=cancelled）。只有该精确版本把事件标 supported；
	// 其他版本仍是源码核对证据，保持 pending_review。扩展表面的 cancel:true
	// 阻断未做真实对照，因此扩展事件只声明 observe。
	vsCodeVerifiedVersion = "4.1.28"

	runtimeStateSchema = "axivow.cline.runtime/v1"
	runtimeStateFile   = "cline-runtime.json"
	// runtimeEvidenceInterval 限制运行证据写入频率，避免每个 Hook 事件都落盘。
	runtimeEvidenceInterval = time.Minute
	// clinePendingReviewReason 说明只有源码核对证据的版本为何保持
	// pending_review：只有 4.1.28 在真实 VS Code 扩展客户端观测到事件派发，
	// 其余 3.36+ 版本没有真实客户端执行或 deny 证据。
	clinePendingReviewReason = "pending_review：仅 4.1.28 在真实 VS Code 扩展客户端观测到事件派发；其他 3.36+ 版本只有 4.1.26 源码核对证据，未在真实客户端验证"
	// clineStateDirName 是与安装器一致的默认状态目录（相对用户 home）。
	clineStateDirName = ".axivow"
)

// unwiredEvents 是 Cline 4.1.26 声明但未接线的事件。它们进入能力表并标
// unknown，但不进入安装事件目录、不写脚本。
var unwiredEvents = []string{"TaskResume", "Notification", "PreCompact"}

// hooksSwitch 是 globalState.json 中 hooksEnabled 的读取结果。known=false 表示
// 文件损坏或不可读，调用方不得把它当作已启用。
type hooksSwitch struct {
	enabled bool
	known   bool
	reason  string
}

// runtimeState 是 <stateDir>/cline-runtime.json 的结构，只记录 Axivow 自己
// 观测到的 Hook 执行证据，不读取 Cline 任务数据。
type runtimeState struct {
	Schema          string    `json:"schema"`
	LastHookEventAt time.Time `json:"last_hook_event_at"`
}

// RuntimeStatePath 返回 Cline 运行证据文件路径。
func RuntimeStatePath(stateDir string) string {
	return filepath.Join(stateDir, runtimeStateFile)
}

// cliEvidence 是 CLI 运行表面的版本与托管脚本证据。
type cliEvidence struct {
	version   string
	reason    string
	installed bool
}

// cliSurfaceEvidence 汇总 CLI 版本与 ~/.cline/hooks 中校验通过的托管脚本。
func cliSurfaceEvidence(home, stateDir string) cliEvidence {
	version, reason := DetectCliVersion()
	return cliEvidence{version: version, reason: reason, installed: cliScriptsInstalled(home, stateDir)}
}

// cliScriptsInstalled 报告 manifest 中记录且 marker/哈希都匹配的 CLI Hook
// 脚本是否至少有一个；只看 Axivow 自有记录，不把同名用户脚本当证据。
func cliScriptsInstalled(home, stateDir string) bool {
	manifest, err := ReadManifest(ManifestPath(stateDir))
	if err != nil {
		return false
	}
	dir := CliHooksDir(home)
	for _, entry := range manifest.Entries {
		if !strings.HasPrefix(entry.Path, dir+string(filepath.Separator)) {
			continue
		}
		owned, err := VerifyManagedHook(entry.Path)
		if err != nil || !owned {
			continue
		}
		if sum, err := fileSHA256(entry.Path); err == nil && sum == entry.SHA256 {
			return true
		}
	}
	return false
}

// Capabilities 汇总 Cline 的逐项能力。home 为空时使用当前用户 home。
func Capabilities(home string) []adapter.Capability {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	version, versionReason := DetectVersion(home)
	// 只读发现只用于确认资产读取是否完整；发现失败不阻断 Hook 能力上报。
	snapshot := clinediscovery.Discover(context.Background(), home, nil)
	stateDir := filepath.Join(home, clineStateDirName)
	state, hasState := readRuntimeState(stateDir)
	return capabilitiesFor(version, versionReason, readHooksSwitch(home), snapshot.Complete, state, hasState, cliSurfaceEvidence(home, stateDir))
}

// capabilitiesFor 是 Capabilities 的纯逻辑部分，便于用合成版本/开关/证据覆盖
// supported、unsupported 与 unknown 三种状态。
func capabilitiesFor(version, versionReason string, hooks hooksSwitch, discoveryComplete bool, state runtimeState, hasRuntime bool, cli cliEvidence) []adapter.Capability {
	caps := make([]adapter.Capability, 0, 2+2+len(wiredEvents)+len(unwiredEvents)+1+4+1)
	caps = append(caps, clineVersionCapability(version, versionReason))
	caps = append(caps, discoveryCapability(discoveryComplete))
	caps = append(caps, hookInstallCapability(version, versionReason, hooks))
	caps = append(caps, hookRuntimeCapability(version, hooks, state, hasRuntime))
	caps = append(caps, hookEventCapabilities(version, hooks)...)
	caps = append(caps, hookEventCapabilitiesForCLI(cli)...)
	caps = append(caps, hookSurfaceCapabilities(version, cli)...)
	caps = append(caps, killSessionCapability())
	return caps
}

func clineVersionCapability(version, versionReason string) adapter.Capability {
	state := adapter.CapabilitySupported
	reason := versionReason
	if version == "" {
		state = adapter.CapabilityUnknown
	}
	return adapter.Capability{
		Name: "cline.version", State: state, Reason: reason,
		ProductVersion: version, Surface: surfaceVSCode,
	}
}

// discoveryCapability 只把完整扫描报告为 supported；存在不可读资产时保持
// unknown，避免 Backend 据此推断资产被移除。
func discoveryCapability(complete bool) adapter.Capability {
	capability := adapter.Capability{Name: "discovery:assets", Surface: surfaceVSCode}
	if complete {
		capability.State = adapter.CapabilitySupported
		capability.Actions = []string{"observe"}
		capability.Reason = "只读发现 VS Code 系扩展/CLI/JetBrains/Desktop 安装证据、规则资产、MCP 设置存在性与 hook 脚本清单"
		return capability
	}
	capability.State = adapter.CapabilityUnknown
	capability.Reason = "资产发现不完整：存在无法读取或解析的 Cline 文件/目录"
	return capability
}

func hookInstallCapability(version, versionReason string, hooks hooksSwitch) adapter.Capability {
	capability := adapter.Capability{Name: "hook:install", ProductVersion: version, Surface: surfaceVSCode}
	switch {
	case version == "":
		capability.State = adapter.CapabilityUnknown
		capability.Reason = versionReason
	case !versionAtLeast(version, minHooksVersion):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "Cline 扩展版本 " + version + " 低于 hooks 最低版本 " + minHooksVersion + "，不写脚本"
	case !hooks.known:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = hooks.reason
	case !hooks.enabled:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "用户已关闭 hooks（Cline hooksEnabled=false），安装后也不会执行"
	default:
		capability.State = adapter.CapabilitySupported
		capability.Reason = "Cline 扩展 " + version + " ≥ " + minHooksVersion + " 且 hooksEnabled 已启用"
	}
	return capability
}

// hookRuntimeCapability 以 Axivow 自己记录的事件证据为准：证据存在即 supported，
// 否则按用户开关和版本给出 unknown/unsupported，绝不把“已安装”当作已运行。
// 当前 hooksEnabled=false 时即使曾有旧证据也降级为 unknown：Hook 已不会执行。
func hookRuntimeCapability(version string, hooks hooksSwitch, state runtimeState, hasRuntime bool) adapter.Capability {
	capability := adapter.Capability{Name: "hook:runtime", ProductVersion: version, Surface: surfaceVSCode}
	switch {
	case !hooks.known:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = hooks.reason
	case !hooks.enabled:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "用户已关闭 hooks（Cline hooksEnabled=false），Hook 不会执行"
	case hasRuntime:
		capability.State = adapter.CapabilitySupported
		capability.Actions = []string{"observe"}
		capability.Reason = "已在 " + state.LastHookEventAt.UTC().Format(time.RFC3339) + " 观测到 Cline Hook 事件"
	case version != "" && !versionAtLeast(version, minHooksVersion):
		capability.State = adapter.CapabilityUnsupported
		capability.Reason = "Cline 扩展版本 " + version + " 低于 hooks 最低版本 " + minHooksVersion
	default:
		capability.State = adapter.CapabilityUnknown
		capability.Reason = "尚未观测到事件"
	}
	return capability
}

// hookEventCapabilities 按 6 个已接线事件与 3 个未接线事件逐项上报。
func hookEventCapabilities(version string, hooks hooksSwitch) []adapter.Capability {
	caps := make([]adapter.Capability, 0, len(wiredEvents)+len(unwiredEvents))
	for _, event := range wiredEvents {
		// 扩展表面的 cancel:true 虽然有源码契约，但没有真实客户端阻断对照；
		// 只有 CLI 的 tool_call 做过 deny 验证（见 hookEventCapabilitiesForCLI）。
		capability := adapter.Capability{
			Name:           "hook:" + event,
			ProductVersion: version,
			Surface:        surfaceVSCode,
			Actions:        []string{"observe"},
		}
		capability.State, capability.Reason = hookEventGate(version, hooks)
		if capability.State != adapter.CapabilitySupported && capability.State != adapter.CapabilityPendingReview {
			capability.Actions = nil
		}
		caps = append(caps, capability)
	}
	for _, event := range unwiredEvents {
		caps = append(caps, adapter.Capability{
			Name:           "hook:" + event,
			ProductVersion: version,
			Surface:        surfaceVSCode,
			State:          adapter.CapabilityUnknown,
			Reason:         "Cline 4.1.26 未接线该事件（只有类型/proto/模板），Axivow 不注册",
		})
	}
	return caps
}

// hookEventGate 判定单个已接线事件能否宣称 supported。只有
// vsCodeVerifiedVersion 有真实扩展客户端派发证据，标 supported；3.36.0 以上
// 的其他版本只有源码核对，保持 pending_review；版本不可探测时按“未安装”
// 上报 unsupported。
func hookEventGate(version string, hooks hooksSwitch) (adapter.CapabilityState, string) {
	switch {
	case version == "":
		return adapter.CapabilityUnsupported, "Cline 未安装或扩展版本不可探测（not_installed）"
	case !versionAtLeast(version, minHooksVersion):
		return adapter.CapabilityUnsupported, "Cline 扩展版本 " + version + " 低于 hooks 最低版本 " + minHooksVersion
	case !hooks.known:
		return adapter.CapabilityUnknown, hooks.reason
	case !hooks.enabled:
		return adapter.CapabilityUnknown, "用户已关闭 hooks（Cline hooksEnabled=false），Hook 不会执行"
	case version == vsCodeVerifiedVersion:
		return adapter.CapabilitySupported, "已在真实 Cline " + version + " + VS Code 1.150.0 观测到该事件派发"
	default:
		return adapter.CapabilityPendingReview, clinePendingReviewReason
	}
}

// hookEventCapabilitiesForCLI 逐事件上报 CLI 表面。CLI 3.0.76 实测派发并在
// Axivow 队列中确认了 TaskStart/UserPromptSubmit/PreToolUse/PostToolUse/
// TaskComplete 五个事件；TaskCancel 只登记不宣称：脚本会被发现，但 SIGINT、
// --timeout 与 TUI Escape 三条真实取消路径都未执行该脚本（客户端派发缺口，
// 2026-12-11 实测），保持 pending_review。
// PreToolUse（原生 tool_call）的 cancel:true 已在真实 CLI 3.0.76 实测阻止
// 工具执行，声明 observe+block；prompt_submit/agent_start 的 cancel 输出被
// 同版本实测忽略，保持 observe。
func hookEventCapabilitiesForCLI(cli cliEvidence) []adapter.Capability {
	if cli.version == "" && !cli.installed {
		return nil
	}
	verified := map[string]bool{
		"TaskStart": true, "UserPromptSubmit": true, "PreToolUse": true,
		"PostToolUse": true, "TaskComplete": true,
	}
	caps := make([]adapter.Capability, 0, len(wiredEvents))
	for _, event := range wiredEvents {
		capability := adapter.Capability{
			Name:           "hook:" + event,
			ProductVersion: cli.version,
			Surface:        surfaceCLI,
		}
		switch {
		case cli.version == "":
			capability.State = adapter.CapabilityUnknown
			capability.Reason = cli.reason
		case !versionAtLeast(cli.version, CliMinHooksVersion):
			capability.State = adapter.CapabilityUnsupported
			capability.Reason = "Cline CLI 版本 " + cli.version + " 低于验证基线 " + CliMinHooksVersion
		case !cli.installed:
			capability.State = adapter.CapabilityPendingReview
			capability.Reason = "CLI 支持文件式 hook，但 ~/.cline/hooks 没有校验通过的 Axivow 托管脚本"
		case verified[event]:
			capability.State = adapter.CapabilitySupported
			capability.Actions = []string{"observe"}
			capability.Reason = "已在真实 Cline CLI " + cli.version + " 观测到该事件进入 Axivow 队列"
			if event == eventPreToolUse {
				capability.Actions = []string{"observe", "block"}
				capability.Reason = "已在真实 Cline CLI " + cli.version + " 观测到 tool_call 事件，且 cancel:true 实测阻止工具执行"
			}
		default:
			capability.State = adapter.CapabilityPendingReview
			capability.Reason = "已安装并解析，但未在真实 CLI 触发该事件"
			if event == eventTaskCancel {
				capability.Reason = "CLI 已发现该脚本，但 SIGINT、--timeout 与 TUI Escape 三条真实取消路径均未执行 TaskCancel 脚本（客户端派发缺口）"
			}
		}
		caps = append(caps, capability)
	}
	return caps
}

// hookSurfaceCapabilities 逐个运行表面上报。JetBrains/Desktop 是否执行文件式
// hook 未确认；vs-code 只在真实扩展端点验证过的精确版本标 supported；CLI
// 表面已在 3.0.76 上验证安装目录与事件派发。
func hookSurfaceCapabilities(version string, cli cliEvidence) []adapter.Capability {
	vsCodeCapability := adapter.Capability{Name: "hook:surface:" + surfaceVSCode, Surface: surfaceVSCode}
	switch {
	case version == "":
		vsCodeCapability.State = adapter.CapabilityUnknown
		vsCodeCapability.Reason = "Cline 扩展未安装或版本不可探测"
	case version == vsCodeVerifiedVersion:
		vsCodeCapability.State = adapter.CapabilitySupported
		vsCodeCapability.Actions = []string{"observe"}
		vsCodeCapability.Reason = "Cline 扩展 " + version + " 在 VS Code 1.150.0 真实任务中执行了 6 个 Hook 事件"
	case !versionAtLeast(version, minHooksVersion):
		vsCodeCapability.State = adapter.CapabilityUnsupported
		vsCodeCapability.Reason = "Cline 扩展版本 " + version + " 低于 hooks 最低版本 " + minHooksVersion
	default:
		vsCodeCapability.State = adapter.CapabilityPendingReview
		vsCodeCapability.Reason = "扩展文件式 Hook 尚未在该版本真实客户端验证"
	}
	cliCapability := adapter.Capability{Name: "hook:surface:" + surfaceCLI, Surface: surfaceCLI}
	switch {
	case cli.version == "" && !cli.installed:
		cliCapability.State = adapter.CapabilityUnknown
		cliCapability.Reason = cli.reason
	case cli.version != "" && versionAtLeast(cli.version, CliMinHooksVersion) && cli.installed:
		cliCapability.State = adapter.CapabilitySupported
		cliCapability.Actions = []string{"observe"}
		cliCapability.Reason = "Cline CLI " + cli.version + "：~/.cline/hooks 托管脚本已安装并校验通过"
	case cli.version != "" && versionAtLeast(cli.version, CliMinHooksVersion):
		cliCapability.State = adapter.CapabilityPendingReview
		cliCapability.Reason = "Cline CLI " + cli.version + " 支持文件式 hook；~/.cline/hooks 尚未安装托管脚本"
	default:
		cliCapability.State = adapter.CapabilityUnknown
		cliCapability.Reason = "无法确认 Cline CLI 版本或安装状态"
	}
	return []adapter.Capability{
		vsCodeCapability,
		cliCapability,
		{
			Name: "hook:surface:jetbrains", Surface: "jetbrains", State: adapter.CapabilityUnknown,
			Reason: "JetBrains 插件是否执行文件式 hook 尚未实机确认",
		},
		{
			Name: "hook:surface:desktop", Surface: "desktop", State: adapter.CapabilityUnknown,
			Reason: "Desktop 是否执行文件式 hook 尚未实机确认",
		},
	}
}

func killSessionCapability() adapter.Capability {
	return adapter.Capability{
		Name:   "kill:session",
		State:  adapter.CapabilityUnsupported,
		Reason: "hook 进程短命，无可终止会话进程",
	}
}

// readHooksSwitch 读取用户 Hook 开关；损坏或不可读时 known=false 并给出原因。
func readHooksSwitch(home string) hooksSwitch {
	enabled, known := ReadHooksEnabled(home)
	if !known {
		return hooksSwitch{reason: "无法读取 Cline globalState.json 的 hooksEnabled，不能确认 Hook 是否执行"}
	}
	return hooksSwitch{enabled: enabled, known: true}
}

// HasRuntimeEvidence reports whether a real Cline hook event was recorded in
// stateDir. An event proves the product ran even when no install surface is
// detectable, such as an extension installed into a custom directory.
func HasRuntimeEvidence(stateDir string) bool {
	_, ok := readRuntimeState(stateDir)
	return ok
}

// readRuntimeState 读取 Axivow 自己的 Hook 运行证据；缺失或损坏都视为未见事件。
func readRuntimeState(stateDir string) (runtimeState, bool) {
	data, err := os.ReadFile(RuntimeStatePath(stateDir))
	if err != nil {
		return runtimeState{}, false
	}
	var state runtimeState
	if err := json.Unmarshal(data, &state); err != nil || state.LastHookEventAt.IsZero() {
		return runtimeState{}, false
	}
	return state, true
}

// recordHookRuntimeEvidence 记录一次已解析的扩展 Hook 事件。只写 Axivow 自有
// 状态；spoolPath 为空（无可用状态目录）时不写。
func recordHookRuntimeEvidence(spoolPath string) {
	if spoolPath == "" {
		return
	}
	_ = updateHookRuntimeEvidence(filepath.Dir(spoolPath), time.Now().UTC())
}

// updateHookRuntimeEvidence 用 installfile 的锁与原子写更新运行证据；一分钟内
// 已有记录时不重写。调用方必须忽略错误：证据写失败不能让 Hook 失败，最多让
// hook:runtime 继续为 unknown。
func updateHookRuntimeEvidence(stateDir string, now time.Time) error {
	path := RuntimeStatePath(stateDir)
	err := installfile.Update(path, func(original []byte) ([]byte, error) {
		var current runtimeState
		if len(original) > 0 {
			// 损坏的旧证据按缺失处理，直接重写为有效结构。
			_ = json.Unmarshal(original, &current)
		}
		if !current.LastHookEventAt.IsZero() && now.Sub(current.LastHookEventAt) < runtimeEvidenceInterval {
			return nil, nil
		}
		current.Schema = runtimeStateSchema
		current.LastHookEventAt = now.UTC()
		data, err := json.MarshalIndent(current, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(data, '\n'), nil
	})
	if err != nil {
		return err
	}
	// installfile.Update 每次写入都保留备份；运行证据只需最新值，避免每分钟堆积 .bak。
	installfile.RemoveOwnedBackups(path)
	return nil
}

// versionAtLeast 比较点分版本号；无法解析的版本一律视为不达标。
func versionAtLeast(version, minimum string) bool {
	current, ok := parseVersion(version)
	if !ok {
		return false
	}
	floor, ok := parseVersion(minimum)
	if !ok {
		return false
	}
	length := len(current)
	if len(floor) > length {
		length = len(floor)
	}
	for i := 0; i < length; i++ {
		var a, b int
		if i < len(current) {
			a = current[i]
		}
		if i < len(floor) {
			b = floor[i]
		}
		if a != b {
			return a > b
		}
	}
	return true
}

// parseVersion 解析 "major.minor.patch" 前缀；预发布/构建后缀不影响比较。
func parseVersion(version string) ([]int, bool) {
	version = strings.TrimSpace(version)
	if i := strings.IndexAny(version, "-+"); i >= 0 {
		version = version[:i]
	}
	if version == "" {
		return nil, false
	}
	parts := strings.Split(version, ".")
	out := make([]int, 0, len(parts))
	for _, part := range parts {
		number, err := strconv.Atoi(part)
		if err != nil {
			return nil, false
		}
		out = append(out, number)
	}
	return out, true
}
