// Hermes 能力上报：版本门槛、运行表面、consent/完整性状态与逐事件动作。
//
// 上报原则（契约 §1、§7）：
//   - 版本维度只有两种不支持：低于 minSupportedVersion，或无法读取版本；更高
//     版本按增量兼容处理为 supported，不设上限，也不因版本更新标 unknown。
//   - 安装、consent、重启与首个事件是四个独立事实，不得因为条目已写入就宣称
//     hook 已生效。
//   - 只有 pre_tool_call 是同步控制点；consent 与完整性未确认时不得宣称
//     block/redact，观察能力也不得被描述为已执行的阻断。

package hermes

import (
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// minSupportedVersion 是本 adapter 已验证的最低 Hermes 版本。契约按行为式
// 增量兼容处理更高版本：事件只加、语义不降级，因此不设版本上限。
const minSupportedVersion = "0.20.5"

// adapter.CapabilityState 只有 supported/unsupported/unknown；Hermes 的安装与
// 生效是独立事实，需要额外的中间状态。
const (
	// capabilityPendingReview 表示 Hook 已写入，但 Hermes 尚未完成 consent。
	capabilityPendingReview adapter.CapabilityState = "pending_review"
	// capabilityPendingRestart 表示 consent 已完成，但还没有收到任何 hook 事件。
	capabilityPendingRestart adapter.CapabilityState = "pending_restart"
)

// 运行表面。v0.20.5 只在 CLI 与 gateway 启动时注册 shell hooks；
// surfaceGateway 由 event.go 共用。
const (
	surfaceCLI     = "cli"
	surfaceDesktop = "desktop"
	surfaceACP     = "acp"
)

// 固定原因文案：能力上报不得用推测替代事实，原因必须可诊断。
const (
	versionUnreadableReason  = "无法读取 hermes --version"
	underMinVersionReason    = "低于最低支持版本 " + minSupportedVersion
	notInstalledReason       = "尚未安装 Axivow 自有 Hermes Hook（integrations.hermes.enabled 为 false 或安装未完成）"
	observeOnlyReason        = "只观察，不阻断也不改写"
	unconfirmedRuntimeReason = "consent 或 Hook 完整性未确认，只观察，不宣称阻断/脱敏"
	pendingRestartReason     = "Hook 已安装且已确认；重启 Hermes 并接收首个事件后才生效"
	integrityUnreadable      = "无法读取 Hermes config.yaml，完整性未知"
	desktopSurfaceReason     = "v0.20.5 的 shell hooks 未在这些表面注册"
	gatewaySurfaceReason     = "v0.20.5 网关启动时注册 shell hooks"
)

// capabilityFacts 是一次能力探测收集到的事实。拆分出来便于对版本、consent、
// 完整性等输入做确定性测试，避免测试依赖本机是否安装 Hermes。
type capabilityFacts struct {
	version         string
	versionReason   string
	installed       bool
	configReason    string
	consent         ConsentStatus
	integrity       adapter.CapabilityState
	integrityReason string
	lastHookEventAt *time.Time
}

// Capabilities 如实报告 Hermes 在当前 home 下的能力：版本门槛、Hook 安装与
// 生效状态、consent/完整性、逐事件动作与运行表面。
func Capabilities(home string) []adapter.Capability {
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

	state, stateErr := ReadIntegrationState(DefaultStatePath(home))
	recordedHash := ""
	var lastEventAt *time.Time
	if stateErr == nil {
		recordedHash = state.CommandsHash
		lastEventAt = state.LastHookEventAt
	}

	integrity := adapter.CapabilityState(HookStateMissing)
	integrityReason := ""
	switch {
	case hashErr != nil:
		integrity = adapter.CapabilityUnknown
		integrityReason = integrityUnreadable
	case hash == "":
		// 没有任何自有条目：完整性 missing，来源是“未安装”。
	default:
		verified, err := VerifyHooks(configPath, recordedHash)
		if err != nil {
			integrity = adapter.CapabilityUnknown
			integrityReason = integrityUnreadable
		} else {
			integrity = adapter.CapabilityState(verified)
		}
	}

	return buildCapabilities(capabilityFacts{
		version:         version,
		versionReason:   versionReason,
		installed:       installed,
		configReason:    configReason,
		consent:         ReadConsent(home),
		integrity:       integrity,
		integrityReason: integrityReason,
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
	installReason := ""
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
	case f.configReason != "":
		// 配置不可读不等于“未安装”：如实报告无法确认运行时状态。
		runtimeState = adapter.CapabilityUnsupported
		runtimeReason = f.configReason
	case !f.installed:
		runtimeReason = notInstalledReason
	case consent != ConsentTrusted && consent != ConsentAutoAccept:
		runtimeState = capabilityPendingReview
		runtimeReason = "Hermes 尚未确认 Axivow Hook 条目（hook:consent=" + string(consent) + "）"
	case f.lastHookEventAt == nil:
		runtimeState = capabilityPendingRestart
		runtimeReason = pendingRestartReason
	default:
		runtimeState = adapter.CapabilitySupported
	}

	// 只有 pre_tool_call 是已验证的同步控制点；consent 与完整性都确认后才
	// 允许声明 block/redact，否则只观察。
	syncState := runtimeState
	syncActions := []string{"observe"}
	syncReason := runtimeReason
	switch {
	case runtimeState == adapter.CapabilityUnsupported:
		syncActions = nil
	case runtimeState == adapter.CapabilitySupported && f.integrity == adapter.CapabilityState(HookStateOK):
		syncActions = []string{"observe", "block", "redact"}
		syncReason = ""
	case f.integrity != adapter.CapabilityState(HookStateOK):
		// 已安装且已确认，但自有条目指纹不一致/缺失：只能观察。
		syncReason = unconfirmedRuntimeReason
	}

	observeState := adapter.CapabilitySupported
	observeActions := []string{"observe"}
	observeReason := observeOnlyReason
	if installState == adapter.CapabilityUnsupported {
		observeState = adapter.CapabilityUnsupported
		observeActions = nil
		observeReason = installReason
	}

	versionState := adapter.CapabilitySupported
	if f.version == "" {
		versionState = adapter.CapabilityUnsupported
	}

	caps := make([]adapter.Capability, 0, 8+len(managedEvents)+4)
	caps = append(caps,
		adapter.Capability{
			Name:           "hermes.version",
			State:          versionState,
			Reason:         f.versionReason,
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
			State:          adapter.CapabilityState(consent),
			Reason:         consentReason(consent),
			ProductVersion: f.version,
			Surface:        surfaceCLI,
		},
		adapter.Capability{
			Name:           "hook:integrity",
			State:          f.integrity,
			Reason:         f.integrityReason,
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
	)

	// 其余 11 个事件只观察；pre_tool_call 的同步能力单独上报上面一条。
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
		Reason:         installReason,
		ProductVersion: f.version,
		Surface:        surfaceCLI,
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

// consentReason 为异常 consent 状态提供可诊断原因；正常状态不额外解释。
func consentReason(consent ConsentStatus) string {
	switch consent {
	case ConsentAutoAccept:
		return "Hermes config.yaml 开启了 hooks_auto_accept，Hook 无需逐项确认"
	case ConsentPartial:
		return "仅部分 Axivow 条目已在 Hermes 中确认"
	case ConsentUntrusted:
		return "尚无 Axivow 条目在 Hermes 中确认"
	case ConsentUnknown:
		return "无法读取 Hermes consent 状态（config.yaml 或许可列表不可读）"
	default:
		return ""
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
