package app

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"
)

// local capability keys used by the command gate. They follow the same catalog
// the Agent reports to the Control Plane; os:process:enumerate is the
// platform's verified process-control capability, kill:session is the
// adapter-declared per-session termination capability.
const (
	localCapabilityProcessEnumerate = platform.CapabilityProcessEnumerate
	localCapabilityKillSession      = "kill:session"
	localCapabilityProcessKill      = "os:process:kill"
	localCapabilityAgentUninstall   = "agent:uninstall"
	localCapabilityAgentScan        = "agent:scan"
	localCapabilityAgentUpgrade     = "agent:upgrade"
	localCapabilityAgentRecover     = "agent:recover"
	localCapabilitySkillQuarantine  = "skill:quarantine"
	localCapabilitySkillDelete      = "skill:delete"
	localCapabilitySkillRestore     = "skill:restore"
)

// capabilityGateError reports that an action was refused before execution
// because this endpoint cannot verify the required capability. It is a
// deterministic pre-execution refusal, not an execution failure.
type capabilityGateError struct {
	Capability string
	State      adapter.CapabilityState
	Product    string
	Reason     string
}

func (e *capabilityGateError) Error() string {
	parts := []string{"本机能力校验未通过"}
	if e.Product != "" {
		parts = append(parts, "产品="+e.Product)
	}
	if e.Capability != "" {
		parts = append(parts, "能力="+e.Capability)
	}
	if e.State != "" {
		parts = append(parts, "状态="+string(e.State))
	}
	if e.Reason != "" {
		parts = append(parts, e.Reason)
	}
	return strings.Join(parts, "；")
}

// commandAdapterCapabilities reports one product adapter's capabilities at
// command time. It is a seam so command handling tests never execute product
// binaries; production probes the registered adapter with the same bounded
// budget as the periodic capability report.
var commandAdapterCapabilities = func(a *App, product string) ([]adapter.Capability, bool) {
	for _, agentAdapter := range a.adapterList() {
		if strings.EqualFold(string(agentAdapter.Descriptor().ID), product) {
			return probeCapabilities(agentAdapter, a.capabilityHome(), a.hookSettings()), true
		}
	}
	return nil, false
}

// platformCapabilitiesForOS is a seam over platform.CapabilitiesForOS so tests
// can exercise unsupported platforms without touching the host.
var platformCapabilitiesForOS = platform.CapabilitiesForOS

// hookSettings mirrors the settings handed to CapabilitiesWithSettings in the
// periodic report.
func (a *App) hookSettings() integration.HookSettings {
	return integration.HookSettings{
		Enabled:        a.config.Integrations.Hermes.Enabled,
		TimeoutSeconds: a.config.Integrations.Hermes.HookTimeoutSeconds,
		FailClosed:     a.config.Integrations.Hermes.FailClosed,
	}
}

// handleCommand authenticates a control command, replays a recorded result for
// a duplicate (command_id, nonce) instead of executing it again, and records
// every outcome after authentication so retries cannot repeat side effects.
func (a *App) handleCommand(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
	started := time.Now()
	defer func() {
		// 慢命令只记录 command_id 与耗时，不记录目标内容；OS 进程操作不可
		// 中断，这里只观测，不取消。
		if d := time.Since(started); d > 30*time.Second {
			a.logger.Warn("控制命令处理缓慢", "command_id", cmd.GetCommandId(), "elapsed", d)
		}
	}()
	result := &agentv1.ActionResult{
		ActionId:            cmd.CommandId,
		CommandId:           cmd.CommandId,
		Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
		CompletedAtUnixNano: time.Now().UnixNano(),
	}
	if err := a.verifyCommandSignatureCore(cmd); err != nil {
		// Unsigned or invalid commands are never journaled: their command id is
		// not trustworthy and must not be able to poison the journal.
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "控制命令签名校验失败：" + err.Error()
		return result
	}
	journal, err := a.commandJournal()
	if err != nil {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "控制命令日志不可用，拒绝执行：" + err.Error()
		return result
	}
	if previous, found, err := journal.lookup(cmd.CommandId, cmd.Nonce); err != nil {
		// A damaged journal fails closed: never reset it and execute anyway.
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = "控制命令日志损坏，拒绝执行：" + err.Error()
		return result
	} else if found {
		return previous
	}
	// Freshness is checked after the journal lookup so a retried duplicate can
	// still receive its historical result even when the window has elapsed.
	if err := a.verifyCommandWindow(cmd); err != nil {
		result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
		result.Reason = err.Error()
		a.recordCommandResult(journal, cmd, result)
		return result
	}
	result = a.executeCommand(cmd, result)
	a.recordCommandResult(journal, cmd, result)
	return result
}

// recordCommandResult persists an authenticated command outcome. A failure is
// logged and surfaced in the reason because it weakens replay protection, but
// it cannot undo an effect that already happened.
func (a *App) recordCommandResult(journal *commandJournal, cmd *agentv1.ControlCommand, result *agentv1.ActionResult) {
	if err := journal.record(cmd.CommandId, cmd.Nonce, result); err != nil {
		logger := a.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("写入控制命令日志失败", "command_id", cmd.CommandId, "error", err)
		result.Reason = strings.TrimSpace(result.Reason) + "；命令结果写入本地命令日志失败：" + err.Error()
	}
}

// executeCommand runs an authenticated, non-duplicate command.
func (a *App) executeCommand(cmd *agentv1.ControlCommand, result *agentv1.ActionResult) *agentv1.ActionResult {
	// 过期持久阻断在每次已认证命令前顺带清理；读取失败只记录日志，helper 仍
	// 按 fail-closed 处理损坏状态。
	a.purgeExpiredPersistentBlocks()
	switch cmd.TargetType {
	case agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT:
		if cmd.TargetId != "" && a.currentEndpointID() != "" && cmd.TargetId != a.currentEndpointID() {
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
	case agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT:
		if cmd.TargetId == "" {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "Agent 目标缺少 ID"
			return result
		}
	default:
		// UNSPECIFIED 没有可验证的本机目标语义；不得退化为端点级终止。
		result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
		result.Reason = "暂不支持的控制目标类型；当前支持 endpoint、session 与 agent"
		return result
	}
	// Capability 前置校验：未上报/未验证的能力不得执行。命令携带
	// required_capability 时以它为准，否则按动作和产品从本机能力推导。
	if err := a.verifyActionCapability(cmd); err != nil {
		return a.capabilityUnsupportedResult(result, cmd, err)
	}
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_SCAN:
		if a.scanNow == nil {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
			result.Reason = "扫描通道未初始化"
			result.UnsupportedReason = "agent:scan 未就绪：扫描通道未初始化"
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
		if strings.TrimSpace(cmd.GetApprovalId()) == "" {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "远程卸载需要平台审批授权"
			return result
		}
		if !a.uninstallStarted.CompareAndSwap(false, true) {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_FAILED
			result.Reason = "端点已有卸载正在执行"
			return result
		}
		result.Status = agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED
		result.Reason = "已受理卸载：即将恢复主机网络并按 purge 顺序清理；清理结束后回报最终结果"
		a.scheduleRemoteCleanup(cmd.GetCommandId(), proto.CloneOf(cmd))
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH:
		if cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			// 旧版命令可能仍把会话目标放在 KILL_SWITCH 中；按会话语义执行。
			return a.handleKillSessionAction(cmd, result)
		}
		return a.handleKillEndpointAction(cmd, result)
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION:
		return a.handleKillSessionAction(cmd, result)
	case agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT:
		return a.handleKillAgentAction(cmd, result)
	case agentv1.ControlAction_CONTROL_ACTION_RECOVER:
		return a.handleRecoverAction(cmd, result)
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_QUARANTINE,
		agentv1.ControlAction_CONTROL_ACTION_SKILL_DELETE,
		agentv1.ControlAction_CONTROL_ACTION_SKILL_RESTORE:
		return a.handleSkillDisposition(cmd, result)
	default:
		result.Reason = "不支持的控制动作"
		result.UnsupportedReason = "本机未实现该控制动作"
	}
	return result
}

// verifyCommandSignature checks the platform Ed25519 signature over the
// canonical command payload and the v3 bindings, then enforces the signed
// validity window. A command carrying any v3 field must be a v3 command.
func (a *App) verifyCommandSignature(cmd *agentv1.ControlCommand) error {
	if err := a.verifyCommandSignatureCore(cmd); err != nil {
		return err
	}
	return a.verifyCommandWindow(cmd)
}

// verifyCommandSignatureCore authenticates the payload and its bindings without
// the freshness window. handleCommand uses it before the journal lookup so a
// duplicate still receives its historical result after the window elapsed.
func (a *App) verifyCommandSignatureCore(cmd *agentv1.ControlCommand) error {
	if len(cmd.Signature) == 0 {
		return errors.New("缺少签名")
	}
	pub, err := a.platformPublicKey()
	if err != nil {
		return err
	}
	v3 := commandHasV3Fields(cmd)
	var payload []byte
	if v3 {
		payload = commandSignPayloadV3(cmd)
	} else {
		params := canonicalCommandParams(cmd)
		if params == "" {
			payload = []byte(fmt.Sprintf("axivow-command\n%s\n%d\n%d\n%s\n%d\n%s",
				cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
				cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason))
		} else {
			payload = []byte(fmt.Sprintf("axivow-command-v2\n%s\n%d\n%d\n%s\n%d\n%s\n%s",
				cmd.CommandId, int32(cmd.Action), int32(cmd.TargetType),
				cmd.TargetId, cmd.ExpiresAtUnixNano, cmd.Reason, params))
		}
	}
	if !ed25519.Verify(pub, payload, cmd.Signature) {
		return errors.New("签名不匹配")
	}
	if !v3 {
		return nil
	}
	if strings.TrimSpace(cmd.OrganizationId) == "" {
		return errors.New("v3 命令缺少 organization_id")
	}
	localOrg := a.localOrganizationID()
	if localOrg == "" {
		// A v3 command cannot be bound to an organization the Agent does not
		// know. Re-enrollment is required rather than silently trusting the
		// command's own claim.
		return fmt.Errorf("本机缺少注册组织，拒绝执行 v3 命令")
	}
	if localOrg != cmd.OrganizationId {
		return fmt.Errorf("命令组织 %q 与本机注册组织 %q 不一致", cmd.OrganizationId, localOrg)
	}
	if localID := a.currentInstallationID(); cmd.InstallationId != "" && localID != "" && cmd.InstallationId != localID {
		return fmt.Errorf("命令安装 ID %q 与本机安装 ID %q 不一致", cmd.InstallationId, localID)
	}
	if strings.TrimSpace(cmd.KeyId) == "" {
		return errors.New("v3 命令缺少 key_id")
	}
	if want := commandPublicKeyID(pub); cmd.KeyId != want {
		return fmt.Errorf("key_id %q 与本机固定平台公钥指纹 %q 不一致", cmd.KeyId, want)
	}
	if cmd.Nonce == "" {
		return errors.New("v3 命令缺少 nonce")
	}
	if cmd.ParamsHash == "" || cmd.ParamsHash != commandParamsHash(cmd.Parameters) {
		return errors.New("参数哈希与命令参数不匹配")
	}
	return nil
}

// verifyCommandWindow enforces the signed validity window. It runs after the
// journal lookup so a duplicate still receives its recorded result.
func (a *App) verifyCommandWindow(cmd *agentv1.ControlCommand) error {
	now := time.Now().UnixNano()
	if commandHasV3Fields(cmd) {
		if cmd.IssuedAtUnixNano <= 0 {
			return errors.New("v3 命令缺少 issued_at")
		}
		if cmd.ExpiresAtUnixNano <= 0 {
			return errors.New("v3 命令缺少 expires_at")
		}
		if cmd.IssuedAtUnixNano > now+int64(commandClockSkew) {
			return errors.New("控制命令签发时间在未来")
		}
		if cmd.ExpiresAtUnixNano <= cmd.IssuedAtUnixNano {
			return errors.New("控制命令有效期无效")
		}
	}
	if cmd.ExpiresAtUnixNano > 0 && now > cmd.ExpiresAtUnixNano {
		return errors.New("控制命令已过期")
	}
	return nil
}

// commandClockSkew tolerates small clock differences between the Control Plane
// and the endpoint when checking issued_at.
const commandClockSkew = 5 * time.Minute

// commandHasV3Fields reports whether any additive v3 field is set. A command
// with any v3 field must be authenticated with the v3 payload.
func commandHasV3Fields(cmd *agentv1.ControlCommand) bool {
	if cmd == nil {
		return false
	}
	return cmd.OrganizationId != "" ||
		cmd.InstallationId != "" ||
		cmd.Product != "" ||
		cmd.IssuedAtUnixNano != 0 ||
		cmd.Nonce != "" ||
		cmd.ApprovalId != "" ||
		cmd.ParamsHash != "" ||
		cmd.RequiredCapability != "" ||
		cmd.KeyId != ""
}

// commandSignPayloadV3 mirrors the Control Plane payload byte-for-byte. Any
// difference in a bound field or the canonical parameters invalidates the
// signature.
func commandSignPayloadV3(cmd *agentv1.ControlCommand) []byte {
	return []byte(fmt.Sprintf("axivow-command-v3\n%s\n%s\n%s\n%d\n%d\n%s\n%s\n%d\n%d\n%s\n%s\n%s\n%s\n%s\n%s\n%s",
		cmd.OrganizationId,
		cmd.InstallationId,
		cmd.CommandId,
		int32(cmd.Action),
		int32(cmd.TargetType),
		cmd.TargetId,
		cmd.Product,
		cmd.IssuedAtUnixNano,
		cmd.ExpiresAtUnixNano,
		cmd.Nonce,
		cmd.ApprovalId,
		cmd.ParamsHash,
		cmd.RequiredCapability,
		cmd.KeyId,
		cmd.Reason,
		canonicalCommandParametersJSON(cmd.Parameters)))
}

// commandPublicKeyID is the fingerprint the Control Plane publishes as key_id:
// lowercase hex SHA-256 over the raw Ed25519 public key bytes.
func commandPublicKeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// canonicalCommandParametersJSON renders parameters as canonical JSON with
// sorted keys and no insignificant whitespace. It must stay byte-identical to
// the Control Plane encoder.
func canonicalCommandParametersJSON(params *structpb.Struct) string {
	var b strings.Builder
	writeCanonicalCommandStruct(&b, params)
	return b.String()
}

func writeCanonicalCommandStruct(b *strings.Builder, s *structpb.Struct) {
	b.WriteByte('{')
	if s != nil && len(s.Fields) > 0 {
		keys := make([]string, 0, len(s.Fields))
		for key := range s.Fields {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for i, key := range keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(quoteCanonicalJSON(key))
			b.WriteByte(':')
			writeCanonicalCommandValue(b, s.Fields[key])
		}
	}
	b.WriteByte('}')
}

func writeCanonicalCommandValue(b *strings.Builder, v *structpb.Value) {
	if v == nil {
		b.WriteString("null")
		return
	}
	switch kind := v.Kind.(type) {
	case *structpb.Value_NullValue:
		b.WriteString("null")
	case *structpb.Value_StringValue:
		b.WriteString(quoteCanonicalJSON(kind.StringValue))
	case *structpb.Value_BoolValue:
		if kind.BoolValue {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case *structpb.Value_NumberValue:
		if math.IsNaN(kind.NumberValue) || math.IsInf(kind.NumberValue, 0) {
			b.WriteString("null")
			return
		}
		b.WriteString(strconv.FormatFloat(kind.NumberValue, 'g', -1, 64))
	case *structpb.Value_StructValue:
		writeCanonicalCommandStruct(b, kind.StructValue)
	case *structpb.Value_ListValue:
		b.WriteByte('[')
		for i, item := range kind.ListValue.GetValues() {
			if i > 0 {
				b.WriteByte(',')
			}
			writeCanonicalCommandValue(b, item)
		}
		b.WriteByte(']')
	default:
		b.WriteString("null")
	}
}

func quoteCanonicalJSON(value string) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(data)
}

// commandParamsHash is lowercase hex SHA-256 over canonical JSON(parameters).
func commandParamsHash(params *structpb.Struct) string {
	sum := sha256.Sum256([]byte(canonicalCommandParametersJSON(params)))
	return hex.EncodeToString(sum[:])
}

// localOrganizationID returns the organization recorded at enrollment, if any.
// Older identities do not persist it; an empty value means the Agent cannot
// compare organization scopes and relies on the other v3 bindings.
func (a *App) localOrganizationID() string {
	dir := strings.TrimSpace(a.config.IdentityDirPath())
	if dir == "" {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(dir, "organization.id"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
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

// verifyActionCapability refuses an action unless this endpoint can verify the
// capability it depends on. It runs after the signed target/expiry checks and
// before any product, process or file operation.
func (a *App) verifyActionCapability(cmd *agentv1.ControlCommand) error {
	product := commandProduct(cmd)
	declared := strings.TrimSpace(cmd.RequiredCapability)
	// Each action has exactly one valid target shape. Kill Switch is the only
	// family with session/agent targets; everything else must stay endpoint-level
	// and must not run because a session/agent target was supplied.
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION:
		if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			return &capabilityGateError{Product: product, State: adapter.CapabilityUnsupported, Reason: "KILL_SESSION 只支持 session 目标"}
		}
	case agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT:
		if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_AGENT {
			return &capabilityGateError{Product: product, State: adapter.CapabilityUnsupported, Reason: "KILL_AGENT 只支持 agent 目标"}
		}
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH:
		if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT &&
			cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			return &capabilityGateError{Product: product, State: adapter.CapabilityUnsupported, Reason: "KILL_SWITCH 只支持 endpoint 或 session 目标"}
		}
	default:
		if cmd.TargetType != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT {
			return &capabilityGateError{Product: product, State: adapter.CapabilityUnsupported, Reason: "该控制动作只支持端点级目标"}
		}
	}
	if product != "" && !a.hasRegisteredProduct(product) {
		return &capabilityGateError{Product: product, State: adapter.CapabilityUnknown, Reason: "未注册的 AI 产品"}
	}
	// A session-kill declaration from the adapter wins over core PID
	// resolution: if the adapter says it cannot kill sessions, do not pretend.
	if (cmd.Action == agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH ||
		cmd.Action == agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION) &&
		cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION && product != "" {
		if state, reason, ok := a.declaredAdapterCapability(product, localCapabilityKillSession); ok &&
			state != adapter.CapabilitySupported {
			return &capabilityGateError{Capability: localCapabilityKillSession, State: state, Product: product, Reason: reason}
		}
	}
	// A registered product without a verified process matcher cannot be
	// terminated; report it as unsupported before enumerating anything.
	if (cmd.Action == agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH ||
		cmd.Action == agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION ||
		cmd.Action == agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT) &&
		product != "" && !processMatcherVerified(product) {
		return &capabilityGateError{
			Capability: localCapabilityProcessEnumerate,
			State:      adapter.CapabilityUnsupported,
			Product:    product,
			Reason:     "该产品没有已验证的客户端进程匹配能力",
		}
	}
	required := declared
	if required == "" {
		required = localRequiredCapability(cmd)
	}
	if required != "" {
		if err := a.checkLocalCapability(product, required); err != nil {
			return err
		}
	}
	// The declared capability is an additional constraint, never a substitute
	// for the action's intrinsic requirement (v3 fields are not yet signed).
	if derived := localRequiredCapability(cmd); derived != "" && !strings.EqualFold(derived, required) {
		if err := a.checkLocalCapability(product, derived); err != nil {
			return err
		}
	}
	return nil
}

// checkLocalCapability resolves one capability and returns a gate error unless
// it is explicitly supported.
func (a *App) checkLocalCapability(product, required string) error {
	if required == "" {
		return nil
	}
	if required == localCapabilityKillSession {
		if state, reason, ok := a.declaredAdapterCapability(product, required); ok {
			if state != adapter.CapabilitySupported {
				return &capabilityGateError{Capability: required, State: state, Product: product, Reason: reason}
			}
			return nil
		}
		// No adapter declaration: core session kill resolves the client PID
		// itself, but still needs verified process enumeration.
		required = localCapabilityProcessEnumerate
	}
	state, reason, known := a.localCapabilityState(product, required)
	if !known {
		return &capabilityGateError{Capability: required, State: adapter.CapabilityUnknown, Product: product, Reason: "无法在本机验证该能力"}
	}
	if state != adapter.CapabilitySupported {
		return &capabilityGateError{Capability: required, State: state, Product: product, Reason: reason}
	}
	return nil
}

// localRequiredCapability derives the capability an action depends on when the
// command does not declare one.
func localRequiredCapability(cmd *agentv1.ControlCommand) string {
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH,
		agentv1.ControlAction_CONTROL_ACTION_KILL_SESSION:
		if cmd.TargetType == agentv1.ControlTargetType_CONTROL_TARGET_TYPE_SESSION {
			return localCapabilityKillSession
		}
		return localCapabilityProcessEnumerate
	case agentv1.ControlAction_CONTROL_ACTION_KILL_AGENT:
		return localCapabilityProcessEnumerate
	case agentv1.ControlAction_CONTROL_ACTION_UNINSTALL:
		return localCapabilityAgentUninstall
	case agentv1.ControlAction_CONTROL_ACTION_SCAN:
		return localCapabilityAgentScan
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_QUARANTINE:
		return localCapabilitySkillQuarantine
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_DELETE:
		return localCapabilitySkillDelete
	case agentv1.ControlAction_CONTROL_ACTION_SKILL_RESTORE:
		return localCapabilitySkillRestore
	case agentv1.ControlAction_CONTROL_ACTION_RECOVER:
		return localCapabilityAgentRecover
	default:
		return ""
	}
}

// localCapabilityState resolves a capability on this endpoint. Only an
// explicit supported state passes; a missing version, declaration or probe is
// reported as unknown/unsupported instead of being assumed.
func (a *App) localCapabilityState(product, name string) (adapter.CapabilityState, string, bool) {
	switch name {
	case platform.CapabilityProcessEnumerate, platform.CapabilityFileWatch, platform.CapabilityNetworkSockets:
		for _, capability := range platformCapabilitiesForOS(goruntime.GOOS) {
			if capability.Name == name {
				return platformCapabilityToAdapterState(capability.State), capability.Reason, true
			}
		}
		return adapter.CapabilityUnknown, "平台未声明能力 " + name, true
	case localCapabilityProcessKill:
		return adapter.CapabilityUnsupported,
			"Agent 未上报独立的 OS 进程终止能力；终止动作使用 os:process:enumerate", true
	case localCapabilityKillSession:
		if state, reason, ok := a.declaredAdapterCapability(product, name); ok {
			return state, reason, true
		}
		if strings.TrimSpace(product) == "" {
			return adapter.CapabilityUnknown, "未指定产品，无法验证会话终止能力", true
		}
		return a.localCapabilityState("", platform.CapabilityProcessEnumerate)
	case localCapabilityAgentScan:
		if a.scanNow == nil {
			return adapter.CapabilityUnsupported, "扫描通道未初始化", true
		}
		return adapter.CapabilitySupported, "", true
	case localCapabilityAgentUninstall, localCapabilityAgentUpgrade, localCapabilityAgentRecover,
		localCapabilitySkillQuarantine, localCapabilitySkillDelete, localCapabilitySkillRestore:
		return adapter.CapabilitySupported, "由 Agent 核心实现", true
	default:
		return adapter.CapabilityUnknown, "未知或未上报的能力 " + name, true
	}
}

func platformCapabilityToAdapterState(state platform.State) adapter.CapabilityState {
	switch state {
	case platform.StateSupported:
		return adapter.CapabilitySupported
	case platform.StateUnsupported:
		return adapter.CapabilityUnsupported
	default:
		return adapter.CapabilityUnknown
	}
}

// declaredAdapterCapability returns one capability as declared by product's
// adapter. ok is false when the adapter is not registered or does not declare
// the capability at all.
func (a *App) declaredAdapterCapability(product, name string) (adapter.CapabilityState, string, bool) {
	if strings.TrimSpace(product) == "" {
		return "", "", false
	}
	capabilities, ok := commandAdapterCapabilities(a, product)
	if !ok {
		return adapter.CapabilityUnknown, "未注册的 AI 产品 " + product, false
	}
	for _, capability := range capabilities {
		if strings.EqualFold(capability.Name, name) {
			return capability.State, capability.Reason, true
		}
	}
	return "", "", false
}

// hasRegisteredProduct reports whether an adapter for product is registered on
// this endpoint.
func (a *App) hasRegisteredProduct(product string) bool {
	product = strings.ToLower(strings.TrimSpace(product))
	if product == "" {
		return false
	}
	for _, agentAdapter := range a.adapterList() {
		if strings.EqualFold(string(agentAdapter.Descriptor().ID), product) {
			return true
		}
	}
	return false
}

// capabilityUnsupportedResult records an explicit pre-execution refusal. It
// never claims delivery or effect.
func (a *App) capabilityUnsupportedResult(result *agentv1.ActionResult, cmd *agentv1.ControlCommand, err error) *agentv1.ActionResult {
	reason := err.Error()
	result.Status = agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED
	result.Reason = "本机不支持该控制动作：" + reason
	result.UnsupportedReason = reason
	result.DeliveredStatus = agentv1.DeliveredStatus_DELIVERED_STATUS_NOT_DELIVERED
	result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_NOT_APPLIED
	details := map[string]string{"action": cmd.Action.String()}
	var gate *capabilityGateError
	if errors.As(err, &gate) {
		if gate.Capability != "" {
			details["required_capability"] = gate.Capability
		}
		if gate.State != "" {
			details["capability_state"] = string(gate.State)
		}
		if gate.Product != "" {
			details["product"] = gate.Product
		}
		if gate.Reason != "" {
			details["capability_reason"] = gate.Reason
		}
	}
	result.Evidence = &agentv1.ActionEvidence{
		EvidenceType:       "capability_gate",
		ObservedAtUnixNano: time.Now().UnixNano(),
		SubjectType:        "endpoint",
		SubjectId:          a.currentEndpointID(),
		Details:            stringDetails(details),
		Verified:           false,
	}
	return result
}

// remotePurgeDelay lets the ActionResult reach the Control Plane before the
// endpoint restores the network and deletes its own state.
var remotePurgeDelay = 3 * time.Second

// remotePurge is a test seam over the unified purge implementation.
var remotePurge = Purge

// Unregister without killing the daemon before it reports.
var remoteRemoveService = platform.UnregisterRunningService
var finishRemoteServiceRemoval = platform.FinishUnregisterRunningService

// sendUninstallResult delivers a follow-up uninstall result. Tests replace it.
var sendUninstallResult = func(a *App, result *agentv1.ActionResult) {
	if a == nil || a.client == nil || result == nil {
		return
	}
	if err := a.client.SendActionResult(result); err != nil {
		a.logger.Warn("发送卸载结果失败", "command_id", result.CommandId, "error", err)
	}
}

// remoteResultSettle is how long to wait after the outbox drains so the
// in-flight Send finishes before the service is removed.
var remoteResultSettle = 200 * time.Millisecond

// scheduleRemoteCleanup performs the destructive part of a remote uninstall
// only after the ActionResult has had time to reach the Control Plane. It uses
// the same app.Purge path as the local `purge` command, so the host network is
// restored before any Axivow file is deleted. The final result is sent before
// the service stops.
func (a *App) scheduleRemoteCleanup(commandID string, cmd *agentv1.ControlCommand) {
	time.AfterFunc(remotePurgeDelay, func() {
		a.healthStopped.Store(true)
		var report PurgeReport
		var pending, stopAgent bool
		if inSystemdUnit(systemdAgentUnit) {
			report, stopAgent = runSystemdCleanup(cmd)
			pending = stopAgent
		} else {
			pendingService, err := remoteRemoveService()
			if err != nil && !errors.Is(err, platform.ErrNotInstalled) {
				report.Steps = append(report.Steps, PurgeStepResult{Name: "注销系统服务", Status: PurgeFailed, Err: err})
			} else {
				pending, stopAgent = pendingService, true
				report = remotePurge(context.Background(), a.remotePurgeOptions())
				service := PurgeStepResult{Name: "注销系统服务", Status: PurgeOK}
				if pending {
					service.Status = PurgeDeferred
				}
				report.Steps = append(report.Steps, service)
			}
		}
		if stopAgent {
			// This process is still transmitting. Observe its actual exit separately.
			report.Steps = append(report.Steps, PurgeStepResult{Name: "Agent 服务和进程退出后核验", Status: PurgeDeferred})
		}
		for _, step := range report.Steps {
			switch step.Status {
			case PurgeFailed:
				a.logger.Warn("远程卸载步骤失败", "step", step.Name, "error", step.Err)
			case PurgeOK:
				a.logger.Info("远程卸载步骤完成", "step", step.Name)
			}
		}
		a.publishUninstallResult(commandID, report)
		if !stopAgent {
			a.healthStopped.Store(false)
			a.uninstallStarted.Store(false)
			return
		}
		if a.client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := a.client.WaitOutboxDrained(ctx)
			cancel()
			if err != nil {
				a.logger.Warn("退出前卸载结果发送未确认", "command_id", commandID, "error", err)
			}
			time.Sleep(remoteResultSettle)
		}
		if pending {
			if err := finishRemoteServiceRemoval(); err != nil {
				a.logger.Warn("远程卸载：停止服务失败", "error", err)
			}
		}
		if a.stop != nil {
			a.stop()
		}
	})
}

// publishUninstallResult reports whether local OS post-checks confirmed cleanup.
func (a *App) publishUninstallResult(commandID string, report PurgeReport) {
	if strings.TrimSpace(commandID) == "" {
		return
	}
	status, reason := uninstallOutcome(report)
	result := &agentv1.ActionResult{
		ActionId:            commandID,
		CommandId:           commandID,
		Status:              status,
		Reason:              reason,
		CompletedAtUnixNano: time.Now().UnixNano(),
		DeliveredStatus:     agentv1.DeliveredStatus_DELIVERED_STATUS_DELIVERED,
	}
	switch status {
	case agentv1.ActionStatus_ACTION_STATUS_VERIFIED:
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_VERIFIED
		result.Evidence = &agentv1.ActionEvidence{
			EvidenceType:       "uninstall_postcheck",
			SubjectType:        "endpoint",
			SubjectId:          a.currentEndpointID(),
			ObservedAtUnixNano: result.CompletedAtUnixNano,
			Verified:           true,
			VerificationSource: "local_os_postcheck",
		}
	case agentv1.ActionStatus_ACTION_STATUS_PARTIAL:
		result.Partial = true
		result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_PARTIAL
	}
	for _, step := range report.Steps {
		if step.Name == purgeInstallStep && step.Status == PurgeDeferred {
			result.Evidence = &agentv1.ActionEvidence{EvidenceType: "uninstall_pending_reboot"}
			result.Reason += "（已登记重启后删除）"
		}
	}
	sendUninstallResult(a, result)
}

func uninstallOutcome(report PurgeReport) (agentv1.ActionStatus, string) {
	var failed, deferred []string
	verified := false
	ok := 0
	for _, step := range report.Steps {
		switch step.Status {
		case PurgeFailed:
			failed = append(failed, step.Name)
		case PurgeDeferred:
			deferred = append(deferred, step.Name)
		case PurgeOK:
			verified = verified || step.Name == purgeVerificationStep
			ok++
		}
	}
	if len(failed) == 0 {
		if len(deferred) != 0 {
			return agentv1.ActionStatus_ACTION_STATUS_PARTIAL, "卸载待完成并核验：" + strings.Join(deferred, "、")
		}
		if !verified {
			return agentv1.ActionStatus_ACTION_STATUS_PARTIAL, "缺少卸载后的文件校验"
		}
		return agentv1.ActionStatus_ACTION_STATUS_VERIFIED, "已核验服务注册与 Agent 文件清理，报告进程随后退出"
	}
	reason := "清理失败：" + strings.Join(failed, "、")
	if ok > 0 {
		reason = "partial cleanup: " + reason
	}
	return agentv1.ActionStatus_ACTION_STATUS_FAILED, reason
}

// remotePurgeOptions maps the running daemon's config into PurgeOptions.
func (a *App) remotePurgeOptions() PurgeOptions {
	exe, _ := os.Executable()
	opts := PurgeOptions{
		ConfigPath: a.configPath,
		ExePath:    exe,
		Homes:      a.discoveryHomes(),
		// 服务在本进程内延后停止，见 scheduleRemoteCleanup。
		RemoveService: func() error { return nil },
	}
	if cache := strings.TrimSpace(a.config.PolicyCachePath()); cache != "" {
		opts.StateDir = filepath.Dir(cache)
		opts.PolicyCache = cache
	}
	opts.IdentityDir = a.config.IdentityDirPath()
	opts.EventSpool = a.config.EventSpoolPath()
	opts.UninstallAdapters = func(home string) error {
		var errs []error
		stateDir := filepath.Join(home, ".axivow")
		for _, agentAdapter := range a.adapterList() {
			paths := agentAdapter.Paths(home, stateDir)
			options := integration.UninstallOptions{
				Home:             home,
				ExePath:          exe,
				AxivowConfigPath: filepath.Join(stateDir, "agent.yaml"),
				SettingsPath:     paths.SettingsPath,
				ProductStatePath: paths.ProductStatePath,
			}
			options.ProductProfile = a.config.Integrations.DeepSeekHarness.Profile
			options.ProductBinaryPath = a.config.Integrations.DeepSeekHarness.BinaryPath
			if err := agentAdapter.Uninstall(options); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", agentAdapter.Descriptor().ID, err))
			}
		}
		return errors.Join(errs...)
	}
	return opts
}

// Kill Switch 的产品解析、进程匹配与终止路径在 killswitch.go；能力校验在
// verifyActionCapability 中先行执行。
