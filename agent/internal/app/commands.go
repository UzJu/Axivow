package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

func (a *App) handleCommand(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
	result := &agentv1.ActionResult{
		ActionId:            cmd.CommandId,
		CommandId:           cmd.CommandId,
		Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
		CompletedAtUnixNano: time.Now().UnixNano(),
	}
	if err := a.verifyCommandSignature(cmd); err != nil {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "控制命令签名校验失败：" + err.Error()
		return result
	}
	if cmd.ExpiresAtUnixNano > 0 && time.Now().UnixNano() > cmd.ExpiresAtUnixNano {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "控制命令已过期"
		return result
	}
	switch cmd.TargetType {
	case agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT:
		if cmd.TargetId != "" && a.endpointID != "" && cmd.TargetId != a.endpointID {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "控制命令目标不是本端点"
			return result
		}
	case agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION:
		if cmd.TargetId == "" {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "会话目标缺少会话 ID"
			return result
		}
	default:
		// AGENT/UNSPECIFIED 还没有可验证的本机目标语义；不得退化为端点级终止。
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "暂不支持的控制目标类型；当前支持 endpoint 与 session"
		return result
	}
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_SCAN:
		if a.scanNow == nil {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "扫描通道未初始化"
			return result
		}
		// Acknowledge only: discovery runs asynchronously and its result is
		// visible through the next asset snapshot, not this action result.
		result.Status = agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED
		select {
		case a.scanNow <- struct{}{}:
			result.Reason = "已受理，立即扫描在后台执行"
		default:
			result.Reason = "扫描已在进行中，已合并本次请求"
		}
	case agentv1.ControlAction_CONTROL_ACTION_UNINSTALL:
		exe, err := os.Executable()
		if err != nil {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "无法定位可执行文件"
			return result
		}
		var failures []string
		for _, home := range a.discoveryHomes() {
			userConfig := filepath.Join(home, ".axivow", "agent.yaml")
			for _, agentAdapter := range a.adapterList() {
				productID := agentAdapter.Descriptor().ID
				paths := agentAdapter.Paths(home, filepath.Join(home, ".axivow"))
				if err := agentAdapter.Uninstall(integration.UninstallOptions{
					Home:             home,
					ExePath:          exe,
					AxivowConfigPath: userConfig,
					SettingsPath:     paths.SettingsPath,
					ProductStatePath: paths.ProductStatePath,
				}); err != nil {
					failures = append(failures, fmt.Sprintf("%s/%s: %v", home, productID, err))
				}
			}
			// 只清理 Axivow 自有用户文件与登录 Helper 单元；不动用户其他配置。
			_ = os.Remove(userConfig)
			_ = os.Remove(filepath.Join(home, ".axivow", "helper.json"))
			if err := RemoveUserRuntimeFiles(home); err != nil {
				failures = append(failures, fmt.Sprintf("%s/用户运行文件: %v", home, err))
			}
			_ = os.Remove(filepath.Join(home, "Library", "LaunchAgents", "com.axivow.agent.helper.plist"))
			_ = os.Remove(filepath.Join(home, ".config", "systemd", "user", "axivow-agent-helper.service"))
		}
		if len(failures) > 0 {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "部分用户清理失败：" + strings.Join(failures, "; ")
			return result
		}
		result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
		result.Reason = "已移除所有已知用户的 Axivow Hook/Mods 与产品集成状态；机器身份、队列、服务与二进制将在回报后清理"
		a.scheduleRemoteCleanup()
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH:
		product := commandProduct(cmd)
		var count int
		var err error
		if cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			// 会话级终止以记录里的产品为准；若命令显式带产品，则要求与记录一致。
			count, err = a.killSessionProcess(product, cmd.TargetId)
		} else {
			products := killSwitchProductIDs
			if product != "" {
				products = []string{product}
			}
			count, err = a.killManagedProcesses(products)
		}
		switch {
		case errors.Is(err, platform.ErrUnsupported):
			result.Reason = "当前平台 OS 级进程控制不可用；运行时阻断请使用产品 Hooks/Mods 策略"
		case err != nil:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "终止 AI 客户端进程失败：" + err.Error()
		case count == 0:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "未发现可终止的 AI 客户端进程"
		default:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
			result.Reason = fmt.Sprintf("已终止 %d 个 AI 客户端进程", count)
		}
	case agentv1.ControlAction_CONTROL_ACTION_RECOVER:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_RECOVERED
		result.Reason = "已确认恢复请求；Kill Switch 终止的进程需用户重新启动"
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_QUARANTINE,
		agentv1.ControlAction_CONTROL_ACTION_SKILL_DELETE,
		agentv1.ControlAction_CONTROL_ACTION_SKILL_RESTORE:
		return a.handleSkillDisposition(cmd, result)
	default:
		result.Reason = "不支持的控制动作"
	}
	return result
}

// verifyCommandSignature checks the platform Ed25519 signature over the
// canonical command payload. A missing signature is a hard failure: destructive
// commands are never executed on an unauthenticated frame.
func (a *App) verifyCommandSignature(cmd *agentv1.ControlCommand) error {
	if len(cmd.Signature) == 0 {
		return errors.New("缺少签名")
	}
	pub, err := a.platformPublicKey()
	if err != nil {
		return err
	}
	params := canonicalCommandParams(cmd)
	var payload []byte
	if params == "" {
		payload = []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
	} else {
		payload = []byte(fmt.Sprintf("axivow-command-v2\n%s\n%d\n%d\n%s\n%d\n%s\n%s",
			cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
			cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason, params))
	}
	if !ed25519.Verify(pub, payload, cmd.Signature) {
		return errors.New("签名不匹配")
	}
	return nil
}

// canonicalCommandParams mirrors the backend signer: sorted single-line
// key=value pairs. Any parameter change invalidates the signature.
func canonicalCommandParams(cmd *agentv1.ControlCommand) string {
	if cmd.Parameters == nil || len(cmd.Parameters.Fields) == 0 {
		return ""
	}
	keys := make([]string, 0, len(cmd.Parameters.Fields))
	for key := range cmd.Parameters.Fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, key := range keys {
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(strings.TrimSpace(cmd.Parameters.Fields[key].GetStringValue()))
		b.WriteByte('\n')
	}
	return b.String()
}

// scheduleRemoteCleanup performs the destructive part of a remote uninstall
// only after the ActionResult has had time to reach the Control Plane. It
// removes Axivow-owned state, stops the service and (where possible) deletes
// the binary; unrelated user data is never touched.
func (a *App) scheduleRemoteCleanup() {
	time.AfterFunc(3*time.Second, func() {
		_ = os.RemoveAll(a.config.IdentityDirPath())
		_ = os.RemoveAll(filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "queue"))
		_ = os.Remove(a.config.PolicyCachePath())
		_ = os.Remove(a.config.EventSpoolPath())
		_ = os.Remove(filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "mods-bridge.json"))
		_ = os.Remove(filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "judge-bridge.json"))
		if a.configPath != "" {
			_ = os.Remove(a.configPath)
		}
		// Unix allows unlinking a running binary; Windows refuses and the
		// platform helper registers it for deletion on the next reboot.
		if exe, err := os.Executable(); err == nil {
			_ = os.Remove(exe)
		}
		// Windows 额外清理计划任务与安装目录；其他平台为 no-op。
		_ = platform.RemoveHelperTask()
		removed, scheduled, failures := platform.PurgeInstallDir()
		for _, path := range removed {
			a.logger.Info("远程卸载：已删除", "path", path)
		}
		for _, path := range scheduled {
			a.logger.Warn("远程卸载：文件被占用，已登记重启后删除", "path", path)
		}
		for path, err := range failures {
			a.logger.Warn("远程卸载：删除失败", "path", path, "error", err)
		}
		_ = platform.RemoveService()
		if a.stop != nil {
			a.stop()
		}
	})
}

const (
	// agentProcessToken identifies this Agent's own processes; they are never
	// killed by the Kill Switch.
	agentProcessToken = "axivow-agent"
)

// killProcessTableSeams are replaced in tests with synthetic process tables so
// unit tests never enumerate or signal real processes.
var (
	enumerateProcesses = func(ctx context.Context) ([]platform.Process, error) {
		return newProbe().EnumerateProcesses(ctx)
	}
	terminatePID = func(pid int) error {
		proc, err := os.FindProcess(pid)
		if err != nil {
			return err
		}
		return terminateProcess(proc)
	}
	sessionSearchHomes = func(a *App) []string { return a.discoveryHomes() }
)

// commandProduct reads the optional product parameter of a control command.
// Empty means the caller falls back to the built-in list (endpoint level) or to
// the product recorded with the session (session level).
//
// 信任边界：parameters 不在分离签名覆盖的字段内，但 agent↔backend 通道本身已
// 认证；product 只能在内置产品匹配器之间收窄终止目标，无法扩展到任意进程。
func commandProduct(cmd *agentv1.ControlCommand) string {
	params := cmd.GetParameters()
	if params == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(params.GetFields()["product"].GetStringValue()))
}

// killSwitchProductIDs are the products the endpoint-level Kill Switch covers
// when a command does not name one.
var killSwitchProductIDs = []string{
	agentruntime.ProductClaudeCode,
	agentruntime.ProductCodex,
	agentruntime.ProductCursor,
	agentruntime.ProductQoder,
	agentruntime.ProductQoderCN,
	agentruntime.ProductHermes,
}

// matchersForProducts validates every product before any process is enumerated
// or terminated. Unknown products are a hard error: the Kill Switch never
// degrades to matching every process.
func matchersForProducts(products []string) ([]func(platform.Process) bool, error) {
	if len(products) == 0 {
		products = killSwitchProductIDs
	}
	known := make(map[string]bool, len(killSwitchProductIDs))
	for _, product := range killSwitchProductIDs {
		known[product] = true
	}
	matchers := make([]func(platform.Process) bool, 0, len(products))
	for _, product := range products {
		if !known[product] {
			return nil, fmt.Errorf("未知的 Kill Switch 产品 %q；支持：%s", product, strings.Join(killSwitchProductIDs, ", "))
		}
		matchers = append(matchers, ProcessMatcherFor(product))
	}
	return matchers, nil
}

// ProcessMatcherFor returns a matcher for one product's client processes. It
// delegates to the shared runtime matcher so adapters, session records and the
// Kill Switch all agree on what counts as one product's client.
func ProcessMatcherFor(product string) func(platform.Process) bool {
	return agentruntime.ProcessMatcherFor(product)
}

// killManagedProcesses terminates every client process of the given products
// visible to the OS probe. It never targets PID 1, the Agent itself or another
// axivow-agent process. Unknown product names are rejected before enumeration.
func (a *App) killManagedProcesses(products []string) (int, error) {
	matchers, err := matchersForProducts(products)
	if err != nil {
		return 0, err
	}
	procs, err := enumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	self := os.Getpid()
	terminated := 0
	for _, p := range procs {
		if !isKillableProcess(p, self) || !matchesProduct(p, matchers) {
			continue
		}
		if err := terminatePID(p.PID); err != nil {
			a.logger.Warn("终止 AI 客户端进程失败", "pid", p.PID, "name", p.Name, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}

// killSessionProcess terminates the AI client process that owns one native
// session. A client record is terminating its PID after a product basename
// check; hook and legacy records are resolved through the process table because
// the old hook process may already have exited. When nothing resolves, nothing
// is killed: a hook or intermediate shell is never used as a fallback target.
// product may be empty, in which case the product recorded with the session is
// used.
func (a *App) killSessionProcess(product, sessionID string) (int, error) {
	if sessionID == "" {
		return 0, errors.New("缺少会话 ID")
	}
	procs, err := enumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		if _, ok := byPID[p.PID]; !ok {
			byPID[p.PID] = p
		}
	}
	wanted := strings.ToLower(strings.TrimSpace(product))
	self := os.Getpid()
	terminated := 0
	killed := make(map[int]bool, 1)
	var reasons []string
	for _, home := range sessionSearchHomes(a) {
		rec, loadErr := agentruntime.LoadSessionPID(filepath.Join(home, ".axivow"), sessionID)
		if loadErr != nil {
			continue
		}
		recProduct := rec.EffectiveProduct()
		if wanted != "" && wanted != strings.ToLower(recProduct) {
			continue
		}
		if time.Since(rec.ObservedAt) > agentruntime.SessionPIDMaxAge {
			reasons = append(reasons, fmt.Sprintf("%s：会话记录已超过 %s 有效期", home, agentruntime.SessionPIDMaxAge))
			continue
		}
		var target platform.Process
		var found bool
		if rec.EffectivePIDKind() == agentruntime.PIDKindClient {
			// 记录里已是 hook 观测时解析出的客户端 PID：只校验产品，不再走链。
			if p, ok := byPID[rec.PID]; ok && ProcessMatcherFor(recProduct)(p) {
				target, found = p, true
			}
		} else {
			target, found = agentruntime.ResolveProductProcess(procs, rec.PID, recProduct, agentruntime.SessionPIDMaxDepth)
		}
		if !found {
			reasons = append(reasons, fmt.Sprintf("%s：记录 PID %d（%s）未解析出 %s 客户端进程，未终止 hook/shell",
				home, rec.PID, rec.EffectivePIDKind(), recProduct))
			continue
		}
		if !isKillableProcess(target, self) {
			reasons = append(reasons, fmt.Sprintf("%s：解析到的进程 PID %d 不可终止（保留进程或 Agent 自身）", home, target.PID))
			continue
		}
		if killed[target.PID] {
			continue
		}
		if err := terminatePID(target.PID); err != nil {
			a.logger.Warn("终止会话客户端进程失败",
				"pid", target.PID, "product", recProduct, "session_prefix", sessionIDPrefix(sessionID), "error", err)
			reasons = append(reasons, fmt.Sprintf("%s：终止 PID %d 失败：%v", home, target.PID, err))
			continue
		}
		killed[target.PID] = true
		terminated++
	}
	if terminated > 0 {
		return terminated, nil
	}
	if len(reasons) == 0 {
		return 0, fmt.Errorf("未找到会话前缀 %s… 在 %s 内的进程记录", sessionIDPrefix(sessionID), agentruntime.SessionPIDMaxAge)
	}
	return 0, errors.New(strings.Join(reasons, "；"))
}

// sessionIDPrefix returns a short, log-safe prefix of a native session id: full
// session ids never go into logs.
func sessionIDPrefix(sessionID string) string {
	const maxRunes = 8
	runes := []rune(sessionID)
	if len(runes) <= maxRunes {
		return sessionID
	}
	return string(runes[:maxRunes])
}

// matchesProduct reports whether p matches any of the product matchers.
func matchesProduct(p platform.Process, matchers []func(platform.Process) bool) bool {
	for _, match := range matchers {
		if match(p) {
			return true
		}
	}
	return false
}

// isKillableProcess excludes PID 1, the Agent itself and any other axivow-agent
// process from termination.
func isKillableProcess(p platform.Process, self int) bool {
	if p.PID <= 1 || p.PID == self {
		return false
	}
	return !isAgentProcess(p)
}

// isAgentProcess matches this Agent's own executables by basename.
func isAgentProcess(p platform.Process) bool {
	base := agentruntime.ProcessBasename(p)
	return base != "" && strings.Contains(base, agentProcessToken)
}
