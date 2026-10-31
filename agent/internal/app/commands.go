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
			count, err = a.killSessionProcess(cmd.TargetId)
		} else {
			count, err = a.killManagedProcesses()
		}
		switch {
		case errors.Is(err, platform.ErrUnsupported):
			result.Reason = "当前平台 OS 级进程控制不可用；运行时阻断请使用 Agent Hooks/Mods 策略"
		case err != nil:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "终止 AI Agent 进程失败：" + err.Error()
		case count == 0:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "未发现可终止的 AI Agent 进程"
		default:
			result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
			result.Reason = fmt.Sprintf("已终止 %d 个 AI Agent 进程", count)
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
		// Unix allows unlinking a running binary; Windows refuses and leaves
		// it for the service/MSI to remove after stop.
		if exe, err := os.Executable(); err == nil {
			_ = os.Remove(exe)
		}
		_ = platform.RemoveService()
		if a.stop != nil {
			a.stop()
		}
	})
}

// productProcessMatchers 把产品 ID 映射到进程匹配器。未列出的产品没有可靠签名，
// 按未知产品拒绝，绝不退化为“匹配所有进程”。匹配器比较小写后的可执行文件
// basename（Executable 不可用时退回 Name）。
var productProcessMatchers = map[string]func(platform.Process) bool{
	"claude-code": isClaudeProcess,
	"codex":       func(p platform.Process) bool { return processBasenameMatches(p, "codex") },
	"hermes":      func(p platform.Process) bool { return processBasenameMatches(p, "hermes") },
}

// ProcessMatcherFor 返回指定产品的进程匹配器；产品没有已知签名时返回 nil。
func ProcessMatcherFor(product string) func(platform.Process) bool {
	return productProcessMatchers[strings.ToLower(strings.TrimSpace(product))]
}

// processBasenameMatches 判断小写后的可执行文件 basename（或进程名回退）是否
// 包含 token。空名称永远不匹配。
func processBasenameMatches(p platform.Process, token string) bool {
	base := ""
	if p.Executable != "" {
		base = filepath.Base(p.Executable)
	}
	if base == "" || base == "." {
		base = p.Name
	}
	base = strings.ToLower(base)
	return base != "" && strings.Contains(base, token)
}

// isClaudeProcess 是内置默认产品的匹配器，保留给只需要 Claude Code 语义的调用方。
func isClaudeProcess(p platform.Process) bool {
	return processBasenameMatches(p, "claude")
}

// processMatchers 返回每个已注册产品对应的匹配器。没有进程签名的产品被跳过：
// 端点级终止只覆盖 Agent 已知且能安全校验的产品。
func (a *App) processMatchers() []func(platform.Process) bool {
	adapters := a.adapterList()
	matchers := make([]func(platform.Process) bool, 0, len(adapters))
	for _, agentAdapter := range adapters {
		if matcher := ProcessMatcherFor(string(agentAdapter.Descriptor().ID)); matcher != nil {
			matchers = append(matchers, matcher)
		}
	}
	return matchers
}

// matchesAnyProcess 报告进程是否匹配任意产品匹配器。
func matchesAnyProcess(matchers []func(platform.Process) bool, p platform.Process) bool {
	for _, match := range matchers {
		if match(p) {
			return true
		}
	}
	return false
}

// killManagedProcesses terminates processes of every registered product visible
// to the OS probe (Claude Code, Codex and Hermes by default). It never targets
// PID 1 or the Agent itself.
func (a *App) killManagedProcesses() (int, error) {
	matchers := a.processMatchers()
	if len(matchers) == 0 {
		return 0, errors.New("没有可终止的产品进程匹配器")
	}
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
		if !matchesAnyProcess(matchers, p) {
			continue
		}
		proc, err := os.FindProcess(p.PID)
		if err != nil {
			continue
		}
		if err := terminateProcess(proc); err != nil {
			a.logger.Warn("终止 AI Agent 进程失败", "pid", p.PID, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}

// killSessionProcess terminates the product process recorded for one native
// session. The record must be fresh, carry a known product, and the PID must
// still belong to that product's executable; otherwise nothing is killed.
// 未知产品返回明确错误，且错误发生在任何终止动作之前。
func (a *App) killSessionProcess(sessionID string) (int, error) {
	if sessionID == "" {
		return 0, errors.New("缺少会话 ID")
	}
	type sessionTarget struct {
		pid     int
		product string
		matcher func(platform.Process) bool
	}
	var targets []sessionTarget
	for _, home := range a.discoveryHomes() {
		rec, err := agentruntime.LoadSessionPID(filepath.Join(home, ".axivow"), sessionID)
		if err != nil {
			continue
		}
		if time.Since(rec.ObservedAt) > 10*time.Minute {
			continue
		}
		// PID 1 和 Agent 自身永远不是合法会话目标，即使记录被篡改。
		if rec.PID <= 1 {
			continue
		}
		matcher := ProcessMatcherFor(rec.Product)
		if matcher == nil {
			return 0, fmt.Errorf("会话记录的产品 %q 不支持进程匹配", rec.Product)
		}
		targets = append(targets, sessionTarget{pid: rec.PID, product: rec.Product, matcher: matcher})
	}
	if len(targets) == 0 {
		return 0, nil
	}
	procs, err := newProbe().EnumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	self := os.Getpid()
	terminated := 0
	for _, target := range targets {
		if target.pid == self {
			continue
		}
		p, ok := byPID[target.pid]
		if !ok || !target.matcher(p) {
			continue
		}
		proc, err := os.FindProcess(target.pid)
		if err != nil {
			continue
		}
		if err := terminateProcess(proc); err != nil {
			a.logger.Warn("终止会话进程失败", "pid", target.pid, "product", target.product, "session", sessionID, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}
