package app

import (
	"os"

	"github.com/UzJu/Axivow/agent/internal/modsbridge"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// mods_identity_source 标明 Mods 事件身份（OS 用户与 Claude Code 实例）的
// 来源。envelope 表示身份取自插件在 Claude Code 进程内观察到的信息；
// legacy_daemon 表示旧版信封未携带身份，只能回退到守护进程身份并由 coverage
// 明确标注，不能当成已确认的用户身份。
const (
	modsIdentitySourceField    = "mods_identity_source"
	modsIdentitySourceEnvelope = "envelope"
	modsIdentitySourceLegacy   = "legacy_daemon"
)

// modsIdentity 决定 Mods 事件应使用的 OS 用户 ID 与产品实例 ID。
//
// Claude Code 的 Mods 插件以用户身份运行，而 axivow-agent 守护进程以
// root/LocalSystem 运行：用守护进程的 uid/home 会得到与 Settings Hook 路径
// 完全不同的身份，导致同一 native session 在后端被拆成多个 agent_session。
// 因此新信封必须使用插件上报的 home；uid 优先用插件上报值，缺失时按 home
// 属主推导。任一信息缺失都写入 coverage，绝不用守护进程身份静默补齐。
func (a *App) modsIdentity(parsed modsbridge.ParsedEvent) (osUserID, instanceID, source string, coverage []agentruntime.FieldCoverage) {
	ad, hasAdapter := a.claudeAdapter()
	identity := parsed.Identity
	if !identity.Present {
		// 旧版信封没有 identity 块。保持既有行为，但显式标记为 legacy。
		home, _ := os.UserHomeDir()
		if hasAdapter {
			instanceID = ad.InstanceID(home)
		}
		return agentruntime.OSUserID(), instanceID, modsIdentitySourceLegacy, []agentruntime.FieldCoverage{{
			Path:   "mods_identity",
			State:  agentruntime.CoverageNotCollected,
			Reason: "旧版 Mods 信封未携带 Claude Code 进程身份，按 legacy 使用守护进程身份",
		}}
	}

	home := identity.Home
	switch {
	case identity.HomeInvalid:
		coverage = append(coverage, agentruntime.FieldCoverage{
			Path:   "mods_identity.home",
			State:  agentruntime.CoverageUnknown,
			Reason: "Mods 信封中的 home 不是绝对路径或超出长度限制，未用于身份计算",
		})
	case home == "":
		coverage = append(coverage, agentruntime.FieldCoverage{
			Path:   "mods_identity.home",
			State:  agentruntime.CoverageNotObserved,
			Reason: "插件未能读取 Claude Code 进程的 HOME/USERPROFILE，未用守护进程 home 代替",
		})
	}
	if home != "" && hasAdapter {
		instanceID = ad.InstanceID(home)
	}

	osUserID = identity.OSUserID
	if identity.OSUserIDInvalid {
		coverage = append(coverage, agentruntime.FieldCoverage{
			Path:   "mods_identity.os_user_id",
			State:  agentruntime.CoverageUnknown,
			Reason: "Mods 信封中的 os_user_id 不合法，未采用；改用 home 属主推导",
		})
	}
	if osUserID == "" {
		if home != "" {
			if uid, ok := homeOwnerOSUserID(home); ok {
				osUserID = uid
			}
		}
		if osUserID == "" && !identity.OSUserIDInvalid {
			entry := agentruntime.FieldCoverage{
				Path:   "mods_identity.os_user_id",
				State:  agentruntime.CoverageNotCollected,
				Reason: "官方 Mods API 无用户 ID 接口，且信封缺少可用 home，无法推导用户 ID",
			}
			if home != "" {
				entry.State = agentruntime.CoverageNotObserved
				entry.Reason = "无法从 home 属主读取用户 ID，插件也未提供 os_user_id"
			}
			coverage = append(coverage, entry)
		}
	}
	return osUserID, instanceID, modsIdentitySourceEnvelope, coverage
}
