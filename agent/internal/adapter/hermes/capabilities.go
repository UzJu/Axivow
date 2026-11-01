// Hermes 能力上报：版本门槛、运行表面、consent/完整性状态与逐事件动作。
//
// 上报原则（契约 §1、§7）：
//   - 版本维度只有两种不支持：低于 minSupportedVersion，或无法读取版本；更高
//     版本按增量兼容处理为 supported，不设上限，也不因版本更新标 unknown。
//   - 安装、consent、重启与首个事件是四个独立事实，不得因为条目已写入就宣称
//     hook 已生效。
//   - 只有 pre_tool_call 是同步控制点；consent 与完整性未确认时不得宣称
//     block/redact，观察能力也不得被描述为已执行的阻断。
//
// 状态映射是“无损粗粒度”：adapter.CapabilityState 与 Agent gRPC 枚举只表达
// supported/unsupported/unknown，因此 consent/integrity 的细粒度事实与
// pending_review/pending_restart 写入 Reason，不依赖协议枚举扩展（R21）。

package hermes

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// minSupportedVersion 是本 adapter 已验证的最低 Hermes 版本。契约按行为式
// 增量兼容处理更高版本：事件只加、语义不降级，因此不设版本上限。
const minSupportedVersion = "0.20.5"

// 细粒度事实标记。它们不是 adapter.CapabilityState 取值，只出现在 Reason 中。
const (
	runtimePendingReview  = "pending_review"
	runtimePendingRestart = "pending_restart"
)

// 运行表面。v0.20.5 只在 CLI 与 gateway 启动时注册 shell hooks；
// surfaceGateway 由 event.go 共用。
const (
	surfaceCLI     = "cli"
	surfaceDesktop = "desktop"
	surfaceACP     = "acp"
)

// 固定原因文案：能力上报不得用推测替代事实，原因必须可诊断且非空。
const (
	versionSupportedReason   = "已探测到 Hermes 版本"
	versionUnreadableReason  = "无法读取 hermes --version"
	underMinVersionReason    = "低于最低支持版本 " + minSupportedVersion
	installSupportedReason   = "Hermes 版本满足最低支持要求（>= " + minSupportedVersion + "）"
	hooksDisabledReason      = "integrations.hermes.enabled=false"
	notInstalledReason       = "尚未安装 Axivow 自有 Hermes Hook（integrations.hermes.enabled 为 false 或安装未完成）"
	observeOnlyReason        = "只观察，不阻断也不改写"
	integrityUnreadable      = "无法读取 Hermes config.yaml，完整性未知"
	stateUnreadableReason    = "状态文件不可读，无法确认是否已收到事件"
	runtimeSupportedReason   = "Axivow Hook 已安装、已确认并收到首个事件"
	cliSurfaceReason         = "v0.20.5 CLI 启动时注册 shell hooks"
	desktopSurfaceReason     = "v0.20.5 的 shell hooks 未在这些表面注册"
	gatewaySurfaceReason     = "v0.20.5 网关启动时注册 shell hooks"
	integrityOKReason        = "配置完整"
	integrityMissingReason   = "config.yaml 中没有 Axivow 自有 Hook 条目"
	integrityModifiedReason  = "Axivow 自有 Hook 条目被修改或部分删除"
	integrityForeignReason   = "存在 Axivow 自有条目，但没有已记录的安装指纹"
	integrityUnknownFallback = "无法确认 Axivow 自有 Hook 条目的完整性"
)

// CapabilityOptions 是能力探测的部署侧输入。HooksEnabled 对应
// integrations.hermes.enabled：Agent 未 opt-in 时不得安装、也不得宣称运行时
// 生效或阻断能力（R20）。
type CapabilityOptions struct {
	HooksEnabled bool
}

// capabilityFacts 是一次能力探测收集到的事实。拆分出来便于对版本、consent、
// 完整性等输入做确定性测试，避免测试依赖本机是否安装 Hermes。
type capabilityFacts struct {
	version         string
	versionReason   string
	hooksEnabled    bool
	installed       bool
	configReason    string
	consent         ConsentStatus
	integrity       adapter.CapabilityState
	integrityReason string
	stateUnreadable bool
	lastHookEventAt *time.Time
}

// Capabilities 如实报告 Hermes 在当前 home 下的能力。它无法读取部署配置，
// 因此按“已启用 Hook”处理；生产调用方应使用 CapabilitiesWithOptions 传入
// integrations.hermes.enabled。
func Capabilities(home string) []adapter.Capability {
	return CapabilitiesWithOptions(home, CapabilityOptions{HooksEnabled: true})
}

// CapabilitiesWithOptions 报告版本门槛、Hook 安装与生效状态、consent/完整性、
// 逐事件动作与运行表面。
func CapabilitiesWithOptions(home string, opts CapabilityOptions) []adapter.Capability {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	version, versionReason := DetectVersion(home)

	configPath := ConfigPath(home)
	hash, hashErr := CommandsHash(configPath)
	installed := hashErr == nil && hash != ""
	configReason := ""
	if hashErr != nil {
		configReason = integrityUnreadable
	}

	// 状态文件缺失与损坏必须区分：缺失说明还没有首个事件（pending_restart），
	// 损坏只能如实报告“无法确认”，不能伪造 pending 事实。
	state, stateErr := ReadIntegrationState(DefaultStatePath(home))
	stateUnreadable := stateErr != nil && !errors.Is(stateErr, os.ErrNotExist)
	recordedHash := ""
	var lastEventAt *time.Time
	if stateErr == nil {
		recordedHash = state.CommandsHash
		lastEventAt = state.LastHookEventAt
	}

	integrity := adapter.CapabilityUnknown
	integrityReason := integrityUnknownFallback
	switch {
	case hashErr != nil:
		integrity = adapter.CapabilityUnknown
		integrityReason = integrityUnreadable
	case hash == "":
		integrity = adapter.CapabilityState(HookStateMissing)
		integrityReason = integrityMissingReason
	default:
		verified, err := VerifyHooks(configPath, recordedHash)
		if err != nil {
			integrity = adapter.CapabilityUnknown
			integrityReason = integrityUnreadable
		} else {
			integrity = adapter.CapabilityState(verified)
			integrityReason = integrityFactReason(verified)
		}
	}

	return buildCapabilities(capabilityFacts{
		version:         version,
		versionReason:   versionReason,
		hooksEnabled:    opts.HooksEnabled,
		installed:       installed,
		configReason:    configReason,
		consent:         ReadConsent(home),
		integrity:       integrity,
		integrityReason: integrityReason,
		stateUnreadable: stateUnreadable,
		lastHookEventAt: lastEventAt,
	})
}

// buildCapabilities 把事实映射为能力条目。纯函数，只做状态判定与文案组装。
func buildCapabilities(f capabilityFacts) []adapter.Capability {
	consent := f.consent
	if consent == "" {
		// 缺少 consent 证据时按未知处理，不能默认成已确认。
		consent = ConsentUnknown
	}
	installState := adapter.CapabilitySupported
	installReason := installSupportedReason
	switch {
	case f.version == "":
		installState = adapter.CapabilityUnsupported
		installReason = versionUnreadableReason
	case !versionSupported(f.version):
		installState = adapter.CapabilityUnsupported
		installReason = underMinVersionReason
	}

	runtimeState := adapter.CapabilityUnsupported
	runtimeReason := ""
	switch {
	case installState == adapter.CapabilityUnsupported:
		runtimeState = adapter.CapabilityUnsupported
		runtimeReason = installReason
	case !f.hooksEnabled:
		runtimeState = adapter.CapabilityUnsupported
		runtimeReason = hooksDisabledReason
	case f.configReason != "":
		// 配置不可读不等于“未安装”或“未启用”：只能如实报告无法确认运行时状态。
		runtimeState = adapter.CapabilityUnknown
		runtimeReason = f.configReason
	case !f.installed:
		runtimeState = adapter.CapabilityUnsupported
		runtimeReason = notInstalledReason
	case consent != ConsentTrusted && consent != ConsentAutoAccept:
		runtimeState = adapter.CapabilityUnknown
		runtimeReason = "Hook 已写入，但 Hermes 尚未完成 consent（" + runtimePendingReview +
			"；hook:consent=" + string(consent) + "）"
	case f.stateUnreadable:
		runtimeState = adapter.CapabilityUnknown
		runtimeReason = stateUnreadableReason
	case f.lastHookEventAt == nil:
		runtimeState = adapter.CapabilityUnknown
		runtimeReason = "Hook 已安装且已确认，等待重启并接收首个事件（" + runtimePendingRestart + "）"
	default:
		runtimeState = adapter.CapabilitySupported
		runtimeReason = runtimeSupportedReason
	}

	// 只有 pre_tool_call 是已验证的同步控制点；只有 consent 与完整性都确认、
	// 且运行时已生效时才声明 block/redact，否则只观察。
	syncState := adapter.CapabilityUnknown
	syncActions := []string{"observe"}
	syncReason := runtimeReason
	switch {
	case runtimeState == adapter.CapabilitySupported && f.integrity == adapter.CapabilityState(HookStateOK):
		syncState = adapter.CapabilitySupported
		syncActions = []string{"observe", "block", "redact"}
		syncReason = "已确认 consent 且 Axivow 条目完整，pre_tool_call 可同步阻断/脱敏"
	case runtimeState == adapter.CapabilityUnsupported:
		syncState = adapter.CapabilityUnsupported
		syncActions = nil
	case f.integrity != adapter.CapabilityState(HookStateOK):
		syncState = adapter.CapabilityUnknown
		syncActions = []string{"observe"}
		syncReason = "consent 或 Hook 完整性未确认，只观察，不宣称阻断/脱敏（" + f.integrityReason + "）"
	}

	// 观察能力跟随运行时状态：未安装、未启用或未确认时不得宣称已生效。
	observeState := adapter.CapabilityUnknown
	observeActions := []string{"observe"}
	observeReason := runtimeReason
	switch runtimeState {
	case adapter.CapabilitySupported:
		observeState = adapter.CapabilitySupported
		observeReason = observeOnlyReason
	case adapter.CapabilityUnsupported:
		observeState = adapter.CapabilityUnsupported
		observeActions = nil
		observeReason = runtimeReason
	}

	versionState := adapter.CapabilitySupported
	versionFactReason := versionSupportedReason
	if f.version == "" {
		versionState = adapter.CapabilityUnsupported
		versionFactReason = f.versionReason
		if versionFactReason == "" {
			versionFactReason = versionUnreadableReason
		}
	}

	consentState, consentReasonText := consentCapability(consent)
	integrityState, integrityReasonText := integrityCapability(f.integrity, f.integrityReason)

	caps := make([]adapter.Capability, 0, 8+len(managedEvents)+4)
	caps = append(caps,
		adapter.Capability{
			Name:           "hermes.version",
			State:          versionState,
			Reason:         versionFactReason,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:    "discovery:assets",
			State:   adapter.CapabilitySupported,
			Surface: surfaceCLI,
			Reason:  "只读发现 Skills、optional-skills、Plugins、Hooks、Cron 与 config.yaml 中的 MCP server 名称",
			Actions: []string{"observe"},
		},
		adapter.Capability{
			Name:           "hook:install",
			State:          installState,
			Reason:         installReason,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:           "hook:runtime",
			State:          runtimeState,
			Reason:         runtimeReason,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:           "hook:consent",
			State:          consentState,
			Reason:         consentReasonText,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:           "hook:integrity",
			State:          integrityState,
			Reason:         integrityReasonText,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:           "hook:sync:pre_tool_call",
			State:          syncState,
			Actions:        syncActions,
			Reason:         syncReason,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		// 内置规则控制点已映射，但 Hermes 未完成实机验证：规则可以执行，
		// 结果只能是 observe/would_block，不得宣称 block。
		adapter.Capability{
			Name:           "rules:builtin",
			State:          adapter.CapabilityUnknown,
			Reason:         "内置规则控制点已映射到 pre_tool_call/post_tool_call/pre_llm_call，但未实机验证；只记录 observe/would_block，不宣称 block",
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
	)

	// 全部 11 个事件各上报一条 observe 能力；pre_tool_call 另有上面的同步能力。
	for _, event := range managedEvents {
		caps = append(caps, adapter.Capability{
			Name:           "hook:observe:" + event,
			State:          observeState,
			Actions:        observeActions,
			Reason:         observeReason,
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		})
	}

	cliSurface := adapter.Capability{
		Name:           "hook:surface:" + surfaceCLI,
		State:          installState,
		ProductVersion: f.version,
		Surface:        surfaceCLI,
	}
	if installState == adapter.CapabilitySupported {
		cliSurface.Reason = cliSurfaceReason
	} else {
		cliSurface.Reason = installReason
	}
	gatewaySurface := adapter.Capability{
		Name:           "hook:surface:" + surfaceGateway,
		State:          installState,
		ProductVersion: f.version,
		Surface:        surfaceGateway,
	}
	if installState == adapter.CapabilitySupported {
		gatewaySurface.Reason = gatewaySurfaceReason
	} else {
		gatewaySurface.Reason = installReason
	}
	caps = append(caps,
		cliSurface,
		gatewaySurface,
		adapter.Capability{
			Name:           "hook:surface:" + surfaceDesktop,
			State:          adapter.CapabilityUnsupported,
			Reason:         desktopSurfaceReason,
			ProductVersion: f.version,
		},
		adapter.Capability{
			Name:           "hook:surface:" + surfaceACP,
			State:          adapter.CapabilityUnsupported,
			Reason:         desktopSurfaceReason,
			ProductVersion: f.version,
		},
	)
	return caps
}

// consentCapability 把 consent 事实映射为粗粒度能力状态；细粒度取值保留在
// Reason 中，保证 Agent gRPC 枚举不丢失证据。
func consentCapability(consent ConsentStatus) (adapter.CapabilityState, string) {
	switch consent {
	case ConsentTrusted:
		return adapter.CapabilitySupported, "Hermes 已确认全部 Axivow Hook 条目（trusted）"
	case ConsentAutoAccept:
		return adapter.CapabilitySupported, "Hermes config.yaml 开启了 hooks_auto_accept（auto_accept）"
	case ConsentPartial:
		return adapter.CapabilityUnsupported, "仅部分 Axivow 条目已在 Hermes 中确认（partial）"
	case ConsentUntrusted:
		return adapter.CapabilityUnsupported, "尚无 Axivow 条目在 Hermes 中确认（untrusted）"
	default:
		return adapter.CapabilityUnknown, "无法读取 Hermes consent 状态（config.yaml 或许可列表不可读）"
	}
}

// integrityCapability 把完整性事实映射为粗粒度能力状态；每个状态都有非空原因。
func integrityCapability(integrity adapter.CapabilityState, factReason string) (adapter.CapabilityState, string) {
	switch integrity {
	case adapter.CapabilityState(HookStateOK):
		return adapter.CapabilitySupported, integrityOKReason
	case adapter.CapabilityState(HookStateMissing):
		return adapter.CapabilityUnsupported, integrityMissingReason
	case adapter.CapabilityState(HookStateModified):
		return adapter.CapabilityUnsupported, integrityModifiedReason
	case adapter.CapabilityState(HookStateForeign):
		return adapter.CapabilityUnsupported, integrityForeignReason
	default:
		if factReason == "" {
			factReason = integrityUnknownFallback
		}
		return adapter.CapabilityUnknown, factReason
	}
}

// integrityFactReason 返回 VerifyHooks 结果的固定原因。
func integrityFactReason(state string) string {
	switch state {
	case HookStateOK:
		return integrityOKReason
	case HookStateMissing:
		return integrityMissingReason
	case HookStateModified:
		return integrityModifiedReason
	case HookStateForeign:
		return integrityForeignReason
	default:
		return integrityUnknownFallback
	}
}

// versionSupported 报告 version 是否达到 minSupportedVersion。无法解析的版本
// 按不支持处理，不猜测。
func versionSupported(version string) bool {
	return compareSemver(version, minSupportedVersion) >= 0
}

// compareSemver 比较两个语义版本，返回 -1/0/1；任一无法解析时返回 -1（不支持）。
// 预发布版本低于同号正式版本，构建元数据（+...）不参与比较。
func compareSemver(a, b string) int {
	am, an, ap, apre, aok := parseSemver(a)
	bm, bn, bp, bpre, bok := parseSemver(b)
	if !aok || !bok {
		return -1
	}
	switch {
	case am != bm:
		return sign(am - bm)
	case an != bn:
		return sign(an - bn)
	case ap != bp:
		return sign(ap - bp)
	}
	switch {
	case apre == "" && bpre != "":
		return 1
	case apre != "" && bpre == "":
		return -1
	case apre != bpre:
		return strings.Compare(apre, bpre)
	default:
		return 0
	}
}

// parseSemver 解析 major.minor.patch[-prerelease][+build]。versionPattern 已
// 保证输入形状；这里只处理比较所需的部分。
func parseSemver(version string) (major, minor, patch int, pre string, ok bool) {
	if version == "" {
		return 0, 0, 0, "", false
	}
	if i := strings.IndexByte(version, '+'); i >= 0 {
		version = version[:i]
	}
	if i := strings.IndexByte(version, '-'); i >= 0 {
		pre = version[i+1:]
		version = version[:i]
	}
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return 0, 0, 0, "", false
	}
	numbers := make([]int, 3)
	for i, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return 0, 0, 0, "", false
		}
		numbers[i] = value
	}
	return numbers[0], numbers[1], numbers[2], pre, true
}

func sign(value int) int {
	switch {
	case value < 0:
		return -1
	case value > 0:
		return 1
	default:
		return 0
	}
}
