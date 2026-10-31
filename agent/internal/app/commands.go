package app

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
		var count int
		var err error
		if cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			count, err = a.killSessionProductProcess(cmd.TargetId)
		} else {
			count, err = a.killManagedProductProcesses()
		}
		switch {
		case errors.Is(err, platform.ErrUnsupported):
			result.Reason = "当前平台 OS 级进程控制不可用；运行时阻断请使用产品 Hooks/Mods 策略"
		case err != nil:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "终止产品进程失败：" + err.Error()
		case count == 0:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "未发现可终止的产品进程"
		default:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
			result.Reason = fmt.Sprintf("已终止 %d 个产品进程", count)
		}
	case agentv1.ControlAction_CONTROL_ACTION_RECOVER:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_RECOVERED
		result.Reason = "已确认恢复请求；Kill Switch 终止的进程需用户重新启动"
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
	payload := []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
		cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
		cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
	if !ed25519.Verify(pub, payload, cmd.Signature) {
		return errors.New("签名不匹配")
	}
	return nil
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

// killManagedProductProcesses terminates processes belonging to any registered
// AI product. It never targets PID 1 or the Agent itself and matches each
// executable basename against the product IDs known to the adapter registry.
func (a *App) killManagedProductProcesses() (int, error) {
	products := a.registeredProductIDs()
	procs, err := newProbe().EnumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	self := os.Getpid()
	terminated := 0
	for _, p := range procs {
		if p.PID <= 1 || p.PID == self {
			continue
		}
		base := processBase(p)
		matched := false
		for _, product := range products {
			if processMatchesProduct(product, base) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		proc, err := os.FindProcess(p.PID)
		if err != nil {
			continue
		}
		if err := terminateProcess(proc); err != nil {
			a.logger.Warn("终止产品进程失败", "pid", p.PID, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}

// killSessionProductProcess terminates the process recorded for one native
// session. The record must be fresh, and the PID must still belong to the
// product recorded for that session; otherwise nothing is killed. Requiring
// the recorded product keeps a recycled PID from being mistaken for another
// product whose executable name happens to match.
func (a *App) killSessionProductProcess(sessionID string) (int, error) {
	if sessionID == "" {
		return 0, errors.New("缺少会话 ID")
	}
	procs, err := newProbe().EnumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	terminated := 0
	for _, home := range a.discoveryHomes() {
		userDir := filepath.Join(home, ".axivow")
		rec, err := agentruntime.LoadSessionPID(userDir, sessionID)
		if err != nil {
			continue
		}
		if time.Since(rec.ObservedAt) > 10*time.Minute {
			continue
		}
		p, ok := byPID[rec.PID]
		if !ok {
			continue
		}
		product := sessionProduct(userDir, sessionID)
		if product == "" {
			a.logger.Warn("会话缺少产品归属，跳过 Kill Switch", "pid", rec.PID, "session", sessionID)
			continue
		}
		if !processMatchesProduct(product, processBase(p)) {
			continue
		}
		proc, err := os.FindProcess(rec.PID)
		if err != nil {
			continue
		}
		if err := terminateProcess(proc); err != nil {
			a.logger.Warn("终止会话进程失败", "pid", rec.PID, "session", sessionID, "product", product, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}

// sessionProductScanBytes bounds how much of a user's event spool is read when
// resolving a session's product. Hook events and the session→PID record share
// the same per-user spool directory, so the newest matching event is close to
// the end of the file.
const sessionProductScanBytes = 4 << 20

// sessionProduct returns the AI product that produced a native session by
// reading the per-user event spool written by its hooks. An empty result means
// the product is unknown; callers must then refuse to kill the PID.
func sessionProduct(userDir, sessionID string) string {
	if userDir == "" || sessionID == "" {
		return ""
	}
	path := filepath.Join(userDir, "events.jsonl")
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	offset := int64(0)
	if info.Size() > sessionProductScanBytes {
		offset = info.Size() - sessionProductScanBytes
	}
	records, _, err := agentruntime.ReadEventRecords(path, offset)
	if err != nil {
		return ""
	}
	// The most recent event wins: a session id can be reused by another
	// product over time, and the Kill Switch must target the current owner.
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].NativeSessionID == sessionID && records[i].AgentProduct != "" {
			return records[i].AgentProduct
		}
	}
	return ""
}

// registeredProductIDs returns the product IDs known to the adapter registry.
func (a *App) registeredProductIDs() []string {
	adapters := a.adapterList()
	products := make([]string, 0, len(adapters))
	for _, agentAdapter := range adapters {
		products = append(products, string(agentAdapter.Descriptor().ID))
	}
	return products
}

// processMatchesProduct reports whether an executable basename belongs to the
// given product. Matching is case-insensitive on the basename only; an unknown
// product never matches anything.
func processMatchesProduct(product, base string) bool {
	base = strings.ToLower(base)
	switch product {
	case "claude-code":
		return strings.Contains(base, "claude")
	case "codex":
		return strings.Contains(base, "codex")
	case "workbuddy":
		return strings.Contains(base, "workbuddy")
	default:
		return false
	}
}

// processBase returns the executable basename, falling back to the process
// name when the executable path is unavailable.
func processBase(p platform.Process) string {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." {
		base = p.Name
	}
	return base
}

// isClaudeProcess reports whether the process belongs to Claude Code. It is
// kept as the Claude Code-specific form of processMatchesProduct.
func isClaudeProcess(p platform.Process) bool {
	return processMatchesProduct("claude-code", processBase(p))
}
