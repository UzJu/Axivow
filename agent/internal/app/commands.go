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
	"github.com/UzJu/Axivow/agent/internal/procinspect"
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
				paths := agentAdapter.Paths(home, a.integrationStateDir(home))
				if err := agentAdapter.Uninstall(integration.UninstallOptions{
					Home:             home,
					ExePath:          exe,
					AxivowConfigPath: userConfig,
					SettingsPath:     paths.SettingsPath,
					ProductStatePath: paths.ProductStatePath,
					Workspaces:       a.config.CursorProjectRoots(),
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
		product := commandProduct(cmd)
		var count int
		var err error
		if cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			count, err = a.killSessionProcess(product, cmd.TargetId)
		} else {
			var products []string
			if product != "" {
				products = []string{product}
			}
			count, err = a.killManagedProcesses(products)
		}
		switch {
		case errors.Is(err, platform.ErrUnsupported):
			result.Reason = "当前平台 OS 级进程控制不可用；运行时阻断请使用对应产品的 Hooks/Mods 策略"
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

// killSwitchProductIDs 是端点级 Kill Switch 在载荷未指定产品时覆盖的内置产品。
var killSwitchProductIDs = []string{"claude-code", "codex", "cursor"}

// errUnknownKillProduct 表示控制命令或会话记录引用了未支持的 Agent 产品。
var errUnknownKillProduct = errors.New("未知的 Agent 产品")

// errSessionProductMismatch 表示控制命令指定的产品与会话记录的产品不一致。
var errSessionProductMismatch = errors.New("会话记录产品与命令产品不一致")

// integrationStateDir 决定产品集成状态的目录。配置了 policy_cache_file 时与
// CLI 安装/卸载一致使用其所在目录（守护进程与 root 安装写的是同一处）；否则
// 退回用户 home 下的 .axivow。
func (a *App) integrationStateDir(home string) string {
	if cachePath := a.config.PolicyCachePath(); cachePath != "" {
		return filepath.Dir(cachePath)
	}
	return filepath.Join(home, ".axivow")
}

// commandProduct 读取控制命令的可选 product 参数。缺省时返回空串，由调用方决定
// 回退到内置产品列表或会话记录中的产品。
//
// 信任边界：parameters 不在分离签名覆盖的字段内，但 agent↔backend 通道本身已
// 认证；product 只能在内置三个匹配器之间收窄或转移终止目标，无法扩展到任意
// 进程，因此这里不把 product 视为独立授权依据。
func commandProduct(cmd *agentv1.ControlCommand) string {
	params := cmd.GetParameters()
	if params == nil {
		return ""
	}
	return strings.TrimSpace(params.GetFields()["product"].GetStringValue())
}

// ProcessMatcherFor 返回给定产品的进程匹配器；产品匹配实现位于 procinspect。
// 未知产品返回 nil：Kill Switch 绝不对未支持的产品退化为“匹配所有进程”。
func ProcessMatcherFor(product string) func(platform.Process) bool {
	return procinspect.MatcherFor(product)
}

func unknownKillProductError(product string) error {
	return fmt.Errorf("%w %q；支持：%s", errUnknownKillProduct, product, strings.Join(killSwitchProductIDs, ", "))
}

// matchersForProducts 解析产品列表；空列表使用内置产品。任一未知产品都会在
// 终止任何进程之前返回明确错误。
func matchersForProducts(products []string) ([]func(platform.Process) bool, error) {
	if len(products) == 0 {
		products = killSwitchProductIDs
	}
	matchers := make([]func(platform.Process) bool, 0, len(products))
	for _, product := range products {
		match := ProcessMatcherFor(product)
		if match == nil {
			return nil, unknownKillProductError(product)
		}
		matchers = append(matchers, match)
	}
	return matchers, nil
}

// killManagedProcesses 终止端点级 Kill Switch 可见的 Agent 进程。products 为空时
// 覆盖全部内置产品；显式列表只覆盖指定产品。
func (a *App) killManagedProcesses(products []string) (int, error) {
	return a.killManagedProcessesWith(products, newProbe().EnumerateProcesses, terminatePID)
}

// killManagedProcessesWith 是可测试的端点级包装：产品校验先于进程枚举，未知
// 产品不会触发任何枚举或终止。
func (a *App) killManagedProcessesWith(products []string, enumerate func(context.Context) ([]platform.Process, error), terminate func(int) error) (int, error) {
	matchers, err := matchersForProducts(products)
	if err != nil {
		return 0, err
	}
	procs, err := enumerate(context.Background())
	if err != nil {
		return 0, err
	}
	return a.killProcessesForProducts(procs, matchers, terminate)
}

// killProcessesForProducts 是端点级终止的可测试核心：只终止 PID > 1、非 Agent
// 自身且匹配任一产品匹配器的进程。
func (a *App) killProcessesForProducts(procs []platform.Process, matchers []func(platform.Process) bool, terminate func(int) error) (int, error) {
	self := os.Getpid()
	terminated := 0
	for _, p := range procs {
		if p.PID <= 1 || p.PID == self {
			continue
		}
		matched := false
		for _, match := range matchers {
			if match(p) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		if err := terminate(p.PID); err != nil {
			a.logger.Warn("终止 Agent 进程失败", "pid", p.PID, "error", err)
			continue
		}
		terminated++
	}
	return terminated, nil
}

// killSessionProcess 终止某个原生会话记录的产品进程。product 为空时使用会话
// 记录中的产品；带产品时必须与记录一致，否则跳过并报告不一致。记录必须新鲜，
// 且 PID 仍属于记录产品的可执行文件。
func (a *App) killSessionProcess(product, sessionID string) (int, error) {
	if sessionID == "" {
		return 0, errors.New("缺少会话 ID")
	}
	if product != "" && ProcessMatcherFor(product) == nil {
		return 0, unknownKillProductError(product)
	}
	procs, err := newProbe().EnumerateProcesses(context.Background())
	if err != nil {
		return 0, err
	}
	return a.killSessionFromProcs(product, sessionID, procs, terminatePID)
}

// killSessionFromProcs 是会话级终止的可测试核心。会话记录自身的产品是唯一
// 匹配依据：命令携带的产品只用于一致性校验，不一致时不终止并返回明确错误；
// PID 已被其他进程复用时同样不会终止。
func (a *App) killSessionFromProcs(requestedProduct, sessionID string, procs []platform.Process, terminate func(int) error) (int, error) {
	if sessionID == "" {
		return 0, errors.New("缺少会话 ID")
	}
	if requestedProduct != "" && ProcessMatcherFor(requestedProduct) == nil {
		return 0, unknownKillProductError(requestedProduct)
	}
	byPID := make(map[int]platform.Process, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	terminated := 0
	killed := make(map[int]bool)
	for _, home := range a.discoveryHomes() {
		rec, err := agentruntime.LoadSessionPID(filepath.Join(home, ".axivow"), sessionID)
		if err != nil {
			continue
		}
		if time.Since(rec.ObservedAt) > 10*time.Minute {
			continue
		}
		match := ProcessMatcherFor(rec.Product)
		if match == nil {
			return 0, fmt.Errorf("会话记录：%w", unknownKillProductError(rec.Product))
		}
		if requestedProduct != "" && requestedProduct != rec.Product {
			return 0, fmt.Errorf("%w：记录 %q，命令 %q", errSessionProductMismatch, rec.Product, requestedProduct)
		}
		p, ok := byPID[rec.PID]
		if !ok || killed[rec.PID] {
			continue
		}
		if !match(p) {
			continue
		}
		if err := terminate(rec.PID); err != nil {
			a.logger.Warn("终止会话 Agent 进程失败", "pid", rec.PID, "session", sessionID, "product", rec.Product, "error", err)
			continue
		}
		killed[rec.PID] = true
		terminated++
	}
	return terminated, nil
}

// terminatePID 按 PID 打开进程并交给平台终止实现。
func terminatePID(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	return terminateProcess(proc)
}
