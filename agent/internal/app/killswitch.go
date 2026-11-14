package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// Kill Switch 的产品解析、进程匹配与终止路径。能力校验在 commands.go 的
// verifyActionCapability 中先行执行；本文件绝不把“没有匹配到进程”当作成功。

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
// when a command does not name one. Keep this list aligned with the built-in
// adapter registry: a newly registered product must not be rejected as an
// unknown product just because this list was not updated.
var killSwitchProductIDs = []string{
	agentruntime.ProductClaudeCode,
	agentruntime.ProductCodex,
	agentruntime.ProductCursor,
	agentruntime.ProductQoder,
	agentruntime.ProductQoderCN,
	agentruntime.ProductHermes,
	"kilocode",
	"cline",
	"openclaw",
	"workbuddy",
	"deepseek-harness",
}

// errProductProcessControlUnsupported means the product is known, but this
// Agent has no verified process matcher for it. The action must be reported as
// unsupported, never as succeeded with zero affected processes.
var errProductProcessControlUnsupported = errors.New("该产品没有已验证的客户端进程匹配能力")

// processMatcherVerified reports whether runtime.ProcessMatcherFor has a real
// matcher for product. Unknown products get a never-match matcher, which must
// not be mistaken for "ran and found nothing".
func processMatcherVerified(product string) bool {
	switch strings.ToLower(strings.TrimSpace(product)) {
	case agentruntime.ProductClaudeCode,
		agentruntime.ProductCodex,
		agentruntime.ProductCursor,
		agentruntime.ProductQoder,
		agentruntime.ProductQoderCN,
		agentruntime.ProductHermes:
		return true
	default:
		return false
	}
}

// knownKillProducts merges the static compatibility list with the adapters that
// are actually registered on this endpoint.
func (a *App) knownKillProducts() (map[string]bool, []string) {
	known := map[string]bool{}
	var list []string
	add := func(product string) {
		product = strings.ToLower(strings.TrimSpace(product))
		if product == "" || known[product] {
			return
		}
		known[product] = true
		list = append(list, product)
	}
	for _, product := range killSwitchProductIDs {
		add(product)
	}
	for _, agentAdapter := range a.adapterList() {
		add(string(agentAdapter.Descriptor().ID))
	}
	sort.Strings(list)
	return known, list
}

// productProcessMatcher pairs one product id with its verified process matcher
// so a terminated process can be attributed to the product whose block state
// must be written.
type productProcessMatcher struct {
	product string
	match   func(platform.Process) bool
}

// matchersForProducts validates every product before any process is enumerated
// or terminated. Unknown products are a hard error: the Kill Switch never
// degrades to matching every process.
func (a *App) matchersForProducts(products []string) ([]productProcessMatcher, error) {
	known, list := a.knownKillProducts()
	requested := products
	if len(requested) == 0 {
		// Endpoint-level default: only products with a verified matcher.
		requested = nil
		for _, product := range killSwitchProductIDs {
			if processMatcherVerified(product) {
				requested = append(requested, product)
			}
		}
	}
	matchers := make([]productProcessMatcher, 0, len(requested))
	for _, product := range requested {
		normalized := strings.ToLower(strings.TrimSpace(product))
		if !known[normalized] {
			return nil, fmt.Errorf("未知的 Kill Switch 产品 %q；支持：%s", product, strings.Join(list, ", "))
		}
		if !processMatcherVerified(normalized) {
			// A known product without a verified matcher contributes no
			// matcher. Command handling rejects an explicit request for it as
			// UNSUPPORTED before reaching this point; the endpoint-wide default
			// simply skips it instead of failing every product.
			continue
		}
		matchers = append(matchers, productProcessMatcher{product: normalized, match: ProcessMatcherFor(normalized)})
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
	count, _, _, err := a.killManagedProcessesDetailed(products)
	return count, err
}

// killManagedProcessesDetailed also reports how many matched processes could not
// be terminated and which products actually had a process terminated, so callers
// can report PARTIAL instead of SUCCEEDED and persist block state for the right
// products.
func (a *App) killManagedProcessesDetailed(products []string) (terminated, failed int, killedProducts []string, err error) {
	matchers, err := a.matchersForProducts(products)
	if err != nil {
		return 0, 0, nil, err
	}
	procs, err := enumerateProcesses(context.Background())
	if err != nil {
		return 0, 0, nil, err
	}
	self := os.Getpid()
	for _, p := range procs {
		if !isKillableProcess(p, self) {
			continue
		}
		matched := matchedProducts(p, matchers)
		if len(matched) == 0 {
			continue
		}
		if err := terminatePID(p.PID); err != nil {
			a.logger.Warn("终止 AI 客户端进程失败", "pid", p.PID, "name", p.Name, "error", err)
			failed++
			continue
		}
		terminated++
		for _, product := range matched {
			if !containsFold(killedProducts, product) {
				killedProducts = append(killedProducts, product)
			}
		}
	}
	return terminated, failed, killedProducts, nil
}

// killSessionProcess terminates the AI client process that owns one native
// session and reports the number terminated. See killSessionProcessDetailed for
// the failure details used to report PARTIAL.
func (a *App) killSessionProcess(product, sessionID string) (int, error) {
	count, _, _, err := a.killSessionProcessDetailed(product, sessionID)
	return count, err
}

// killSessionProcessDetailed terminates the AI client process that owns one
// native session. A client record is terminating its PID after a product basename
// check; hook and legacy records are resolved through the process table because
// the old hook process may already have exited. When nothing resolves, nothing
// is killed: a hook or intermediate shell is never used as a fallback target.
// product may be empty, in which case the product recorded with the session is
// used. failures lists every home whose session could not be terminated, so a
// partially applied kill is never reported as SUCCEEDED. killedProducts lists
// the products whose client process was actually terminated; the caller writes
// durable block state for exactly those targets.
func (a *App) killSessionProcessDetailed(product, sessionID string) (int, []string, []string, error) {
	if sessionID == "" {
		return 0, nil, nil, errors.New("缺少会话 ID")
	}
	if requested := strings.ToLower(strings.TrimSpace(product)); requested != "" {
		if !a.hasRegisteredProduct(requested) {
			return 0, nil, nil, fmt.Errorf("未知的 AI 产品 %q", product)
		}
		if !processMatcherVerified(requested) {
			return 0, nil, nil, fmt.Errorf("%w: %s", errProductProcessControlUnsupported, requested)
		}
	}
	procs, err := enumerateProcesses(context.Background())
	if err != nil {
		return 0, nil, nil, err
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
	killedProducts := make([]string, 0, 1)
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
			} else if !ok {
				reasons = append(reasons, fmt.Sprintf("%s：记录的客户端 PID %d 已不在运行", home, rec.PID))
				continue
			}
		} else {
			target, found = agentruntime.ResolveProductProcess(procs, rec.PID, recProduct, agentruntime.SessionPIDMaxDepth)
		}
		if !found {
			if _, present := byPID[rec.PID]; !present {
				reasons = append(reasons, fmt.Sprintf("%s：记录 PID %d（%s）已不在运行，未能解析 %s 客户端进程",
					home, rec.PID, rec.EffectivePIDKind(), recProduct))
				continue
			}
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
		if !containsFold(killedProducts, recProduct) {
			killedProducts = append(killedProducts, recProduct)
		}
	}
	if terminated > 0 {
		return terminated, killedProducts, reasons, nil
	}
	if len(reasons) == 0 {
		return 0, nil, nil, fmt.Errorf("未找到会话前缀 %s… 在 %s 内的进程记录", sessionIDPrefix(sessionID), agentruntime.SessionPIDMaxAge)
	}
	return 0, nil, reasons, errors.New(strings.Join(reasons, "；"))
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(value, want) {
			return true
		}
	}
	return false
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

// matchedProducts returns the product ids whose matcher accepts p.
func matchedProducts(p platform.Process, matchers []productProcessMatcher) []string {
	var out []string
	for _, matcher := range matchers {
		if matcher.match(p) && !containsFold(out, matcher.product) {
			out = append(out, matcher.product)
		}
	}
	return out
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

// handleKillSessionAction executes CONTROL_ACTION_KILL_SESSION (and the legacy
// KILL_SWITCH session target). It reports PARTIAL when at least one process was
// terminated but another recorded session could not be resolved/terminated; it
// never reports a partial kill as SUCCEEDED.
func (a *App) handleKillSessionAction(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	product := commandProduct(cmd)
	terminated, killedProducts, failures, err := a.killSessionProcessDetailed(product, cmd.TargetId)
	result = a.applyKillOutcome(result, terminated, len(failures), product, "session", cmd.TargetId, err)
	if terminated > 0 && err == nil {
		// 只对真实终止成功的 session 写持久阻断；endpoint 级 kill 不写，避免
		// 误伤该端点的全部会话。
		a.applyPersistentBlock(result, blockTargetTypeSession, cmd.TargetId,
			recordKillBlockProducts(product, killedProducts), cmd)
	}
	return result
}

// handleKillAgentAction executes CONTROL_ACTION_KILL_AGENT for one installation
// or product-native agent instance. The target must name this installation or
// an adapter instance discoverable on this endpoint; a foreign target is refused
// instead of degrading to an endpoint-wide kill.
func (a *App) handleKillAgentAction(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	if err := a.validateAgentTarget(cmd.TargetId); err != nil {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "Agent 目标校验失败：" + err.Error()
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	}
	product := commandProduct(cmd)
	products := killSwitchProductIDs
	if product != "" {
		products = []string{product}
	}
	terminated, failed, killedProducts, err := a.killManagedProcessesDetailed(products)
	result = a.applyKillOutcome(result, terminated, failed, product, "agent", cmd.TargetId, err)
	if terminated > 0 && err == nil {
		// An agent-level kill blocks the native adapter instances of the killed
		// products; it never blocks every session on the endpoint. The Control
		// Plane usually names an installation id, which helpers cannot see, so
		// the block is bound to the instance ids they do compute.
		a.applyAgentPersistentBlock(result, cmd.TargetId,
			recordKillBlockProducts(product, killedProducts), cmd)
	}
	return result
}

// handleKillEndpointAction executes the endpoint-wide CONTROL_ACTION_KILL_SWITCH.
func (a *App) handleKillEndpointAction(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	product := commandProduct(cmd)
	products := killSwitchProductIDs
	if product != "" {
		products = []string{product}
	}
	terminated, failed, _, err := a.killManagedProcessesDetailed(products)
	return a.applyKillOutcome(result, terminated, failed, product, "endpoint", a.currentEndpointID(), err)
}

// applyKillOutcome maps a kill result onto the ActionStatus/evidence contract.
// Partial results carry Partial=true and are never reported as SUCCEEDED. The
// evidence records only counts and identifiers, never process contents or
// session text.
func (a *App) applyKillOutcome(result *agentv1.ActionResult, terminated, failed int, product, subjectType, subjectID string, err error) *agentv1.ActionResult {
	switch {
	case errors.Is(err, platform.ErrUnsupported):
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.UnsupportedReason = "当前平台 OS 级进程控制不可用"
		result.Reason = "当前平台 OS 级进程控制不可用；运行时阻断请使用产品 Hooks/Mods 策略"
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	case errors.Is(err, errProductProcessControlUnsupported):
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.UnsupportedReason = err.Error()
		result.Reason = "本机不支持该产品的进程控制：" + err.Error()
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	case err != nil:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "终止 AI 客户端进程失败：" + err.Error()
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	case terminated == 0 && failed == 0:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "未发现可终止的 AI 客户端进程"
		result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
		return result
	}

	details := map[string]string{
		"terminated_processes": fmt.Sprintf("%d", terminated),
	}
	if failed > 0 {
		details["failed_processes"] = fmt.Sprintf("%d", failed)
	}
	if product != "" {
		details["product"] = product
	}
	switch subjectType {
	case "session":
		details["session_id"] = subjectID
	case "agent":
		details["agent_target_id"] = subjectID
		if id := a.currentInstallationID(); id != "" {
			details["installation_id"] = id
		}
	}
	result.Evidence = &agentv1.ActionEvidence{
		EvidenceType:       "process_signal",
		ObservedAtUnixNano: time.Now().UnixNano(),
		SubjectType:        subjectType,
		SubjectId:          subjectID,
		Details:            stringDetails(details),
		Verified:           false,
	}
	result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED
	if failed > 0 {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_PARTIAL
		result.Partial = true
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_PARTIAL
		result.Reason = fmt.Sprintf("已终止 %d 个 AI 客户端进程，另有 %d 个未能终止", terminated, failed)
		return result
	}
	result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
	result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_EXECUTED_UNVERIFIED
	result.Reason = fmt.Sprintf("已终止 %d 个 AI 客户端进程", terminated)
	return result
}

// validateAgentTarget accepts only this installation or a product-native agent
// instance discoverable on this endpoint. The Control Plane never sends proof of
// a foreign instance, so an unknown id is a deterministic refusal.
func (a *App) validateAgentTarget(targetID string) error {
	targetID = strings.TrimSpace(targetID)
	if targetID == "" {
		return errors.New("缺少 Agent 目标 ID")
	}
	if id := a.currentInstallationID(); id != "" && targetID == id {
		return nil
	}
	if a.knownAgentInstance(targetID) {
		return nil
	}
	return fmt.Errorf("Agent 目标 %q 不是本机安装实例", targetID)
}

// knownAgentInstance reports whether targetID is an adapter instance id computed
// for one of this endpoint's discovered homes.
func (a *App) knownAgentInstance(targetID string) bool {
	if strings.TrimSpace(targetID) == "" {
		return false
	}
	for _, home := range a.discoveryHomes() {
		for _, agentAdapter := range a.adapterList() {
			if agentAdapter.InstanceID(home) == targetID {
				return true
			}
		}
	}
	return false
}
