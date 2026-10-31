package app

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/config"
	ccdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/claudecode"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/spool"
	"github.com/UzJu/Axivow/agent/internal/transport"
	"github.com/UzJu/Axivow/agent/internal/update"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	claudecodeProductID = "claude-code"
	adapterVersion      = "0.1.0"
	discoveryInterval   = 15 * time.Minute
	spoolFileLimit      = 8 << 20
)

// App 装配 Agent 的生命周期：身份、发现、事件上报、策略接收与控制命令处理。
type App struct {
	logger         *slog.Logger
	version        string
	config         config.Config
	configPath     string
	installationID string
	agentToken     string

	runMu   sync.Mutex
	runByID map[string]string // session id -> current run id
}

func New(logger *slog.Logger, version string, cfg config.Config, configPath string) *App {
	if logger == nil {
		logger = slog.Default()
	}
	return &App{logger: logger, version: version, config: cfg, configPath: configPath, runByID: map[string]string{}}
}

// Run 启动 Agent daemon，直到 ctx 取消。
func (a *App) Run(ctx context.Context) error {
	identity, err := enrollment.LoadIdentity(a.config.IdentityDirPath())
	if err != nil {
		a.logger.Error("Agent 身份不可用，请先运行 `axivow-agent enroll`", "error", err)
		return err
	}
	a.installationID = identity.InstallationID
	a.agentToken = identity.AgentToken

	conn, err := a.dial(identity.AgentToken)
	if err != nil {
		a.logger.Error("建立 gRPC 连接失败", "error", err)
		return err
	}
	defer conn.Close()

	sp, err := spool.OpenFileSpool(filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "queue"), 512<<20)
	if err != nil {
		a.logger.Error("打开本地事件队列失败", "error", err)
		return err
	}
	client := transport.NewClient(a.logger, conn, sp, identity.InstallationID, a.version, runtime.GOOS, runtime.GOARCH)
	client.SetCallbacks(transport.Callbacks{
		OnPolicy:       a.applyPolicy,
		OnCommand:      a.handleCommand,
		OnUpgradeOffer: a.handleUpgradeOffer,
	})

	go a.discoveryLoop(ctx, client)
	go a.eventLoop(ctx, client)

	settingsPath, _ := defaultSettingsPath()
	client.SendCapabilities(toProtoCapabilities(claudecode.Capabilities(settingsPath)))

	a.logger.Info("Agent 已启动", "installation_id", identity.InstallationID, "backend", a.config.Backend.Endpoint)

	backoff := time.Second
	for {
		err := client.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if status.Code(err) == codes.Unauthenticated {
			a.logger.Error("Agent 令牌无效或已被撤销（gRPC Unauthenticated），请重新运行 `axivow-agent enroll`", "error", err, "backoff", backoff)
		} else {
			a.logger.Warn("控制流断开，准备重连", "error", err, "backoff", backoff)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > time.Minute {
			backoff = time.Minute
		}
	}
}

// dial 建立 gRPC 连接。Agent 不使用客户端证书或 mTLS；每个 RPC 通过
// PerRPCCredentials 携带 `authorization: Bearer <agent_token>`。
func (a *App) dial(agentToken string) (*grpc.ClientConn, error) {
	auth, err := transport.NewBearerCredentials(agentToken)
	if err != nil {
		return nil, err
	}
	return grpc.NewClient(a.config.Backend.GRPCAddr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(auth),
	)
}

// applyPolicy verifies the platform signature and expiry before parsing or
// caching. Unverified policies never replace the current cache.
func (a *App) applyPolicy(version string, expiresAtUnixNano int64, policyYAML, signature []byte) error {
	pubPEM, err := os.ReadFile(filepath.Join(a.config.IdentityDirPath(), "policy_public_key.pem"))
	if err != nil {
		return fmt.Errorf("读取平台策略公钥失败（重新注册可获取）: %w", err)
	}
	if err := agentruntime.VerifyPolicy(pubPEM, version, expiresAtUnixNano, policyYAML, signature); err != nil {
		return err
	}
	policy, err := agentruntime.ParsePolicyYAML(policyYAML, version)
	if err != nil {
		return err
	}
	return agentruntime.SavePolicy(a.config.PolicyCachePath(), policy)
}

func (a *App) handleCommand(cmd *agentv1.ControlCommand) *agentv1.ActionResult {
	result := &agentv1.ActionResult{
		ActionId:            cmd.CommandId,
		CommandId:           cmd.CommandId,
		Status:              agentv1.ActionStatus_ACTION_STATUS_UNSUPPORTED,
		CompletedAtUnixNano: time.Now().UnixNano(),
	}
	switch cmd.Action {
	case agentv1.ControlAction_CONTROL_ACTION_UNINSTALL:
		exe, err := os.Executable()
		if err != nil {
			result.Reason = "无法定位可执行文件"
			return result
		}
		settings, err := defaultSettingsPath()
		if err != nil {
			result.Reason = err.Error()
			return result
		}
		if err := claudecode.Uninstall(settings, exe, a.configPath); err != nil {
			result.Reason = "清理 Claude Code Hook 失败：" + err.Error()
			return result
		}
		result.Status = agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED
		result.Reason = "已移除 Axivow 管理的 Claude Code Hook；服务与身份清理由卸载器完成"
	case agentv1.ControlAction_CONTROL_ACTION_KILL_SWITCH:
		result.Reason = "OS 级进程控制未在目标平台实机验证；运行时阻断请使用 Claude Hooks/Mods 策略"
	case agentv1.ControlAction_CONTROL_ACTION_RECOVER:
		result.Status = agentv1.ActionStatus_ACTION_STATUS_RECOVERED
		result.Reason = "已确认恢复请求"
	default:
		result.Reason = "不支持的控制动作"
	}
	return result
}

// handleUpgradeOffer downloads and verifies an offered release, then replaces
// the installed binary on Unix. Windows cannot overwrite a running executable,
// so it reports failure until an MSI updater exists.
func (a *App) handleUpgradeOffer(offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
	res := &agentv1.UpgradeResult{
		JobId:       offer.JobId,
		FromVersion: a.version,
		ToVersion:   offer.Version,
		Stage:       agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING,
		Outcome:     agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
	}
	if offer.Os != runtime.GOOS || offer.Architecture != runtime.GOARCH {
		res.Reason = "升级包平台/架构与本机不匹配"
		return res
	}
	if runtime.GOOS == "windows" {
		res.Reason = "Windows 不能覆盖运行中的可执行文件；需签名 MSI 更新器（首阶段未实现）"
		return res
	}
	url := strings.TrimRight(a.config.Backend.Endpoint, "/") + "/api/v1/agent-releases/" +
		url.PathEscape(offer.Version) + "/" + offer.Os + "/" + offer.Architecture
	client := enrollment.NewHTTPClient()
	resp, err := client.Get(url)
	if err != nil {
		res.Reason = "下载升级包失败：" + err.Error()
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		res.Reason = fmt.Sprintf("下载升级包失败：HTTP %d", resp.StatusCode)
		return res
	}
	archive, err := io.ReadAll(io.LimitReader(resp.Body, 256<<20))
	if err != nil {
		res.Reason = "读取升级包失败：" + err.Error()
		return res
	}
	sum := sha256.Sum256(archive)
	if hex.EncodeToString(sum[:]) != strings.ToLower(offer.ArtifactSha256) {
		res.Reason = "升级包 SHA-256 与平台声明不一致"
		return res
	}
	res.Stage = agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING
	binary, err := update.ExtractAgentBinary(archive, runtime.GOOS)
	if err != nil {
		res.Reason = "升级包中未找到可执行文件：" + err.Error()
		return res
	}
	exe, err := os.Executable()
	if err != nil {
		res.Reason = "无法定位当前可执行文件：" + err.Error()
		return res
	}
	tmp := exe + ".new"
	if err := os.WriteFile(tmp, binary, 0o755); err != nil {
		res.Reason = "写入新版本失败：" + err.Error()
		return res
	}
	// 先验证新二进制可运行，再原子替换；失败保留旧版本。
	if out, err := exec.Command(tmp, "version").CombinedOutput(); err != nil {
		_ = os.Remove(tmp)
		res.Reason = "新版本自检失败：" + strings.TrimSpace(string(out))
		return res
	}
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Remove(tmp)
		res.Reason = "替换可执行文件失败：" + err.Error()
		return res
	}
	res.Stage = agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING
	res.Outcome = agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED
	res.Reason = "已替换可执行文件；服务重启后运行新版本"
	return res
}

func defaultSettingsPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".claude", "settings.json"), nil
}

// discoveryLoop scans Claude Code assets and uploads snapshots.
func (a *App) discoveryLoop(ctx context.Context, client *transport.Client) {
	a.runDiscovery(client)
	ticker := time.NewTicker(discoveryInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.runDiscovery(client)
		}
	}
}

func (a *App) runDiscovery(client *transport.Client) {
	home, err := os.UserHomeDir()
	if err != nil {
		a.logger.Warn("无法获取用户主目录，跳过发现", "error", err)
		return
	}
	snapshot := ccdiscovery.Discover(context.Background(), ccdiscovery.Options{Home: home, Workspaces: a.config.Discovery.WorkspaceRoots})
	uploaded := a.uploadSkillArchives(snapshot.Assets)
	client.SendAssetSnapshot(toProtoSnapshot(snapshot))
	a.logger.Info("已完成资产发现并上报", "assets", len(snapshot.Assets), "skills_uploaded", uploaded)
}

// uploadSkillArchives archives and uploads each discovered Skill, replacing the
// asset's content hash with the archive hash so backend assessment can locate
// the stored content. Failures keep content_state=pending_upload for retry.
func (a *App) uploadSkillArchives(assets []inventory.Asset) int {
	httpClient := enrollment.NewHTTPClient()
	uploaded := 0
	for i := range assets {
		if assets[i].AssetType != inventory.AssetSkill || assets[i].SourcePath == "" {
			continue
		}
		dir := filepath.Dir(assets[i].SourcePath)
		archive, err := inventory.ArchiveSkill(dir)
		if err != nil {
			a.logger.Warn("归档 Skill 失败", "skill", assets[i].Metadata["name"], "error", err)
			continue
		}
		exists, err := inventory.UploadSkill(context.Background(), httpClient, a.config.Backend.Endpoint, a.agentToken, archive)
		if err != nil {
			if errors.Is(err, inventory.ErrUnauthorized) {
				a.logger.Error("Agent 令牌无效或已被撤销（HTTP 401），Skill 上传被拒绝；请重新运行 `axivow-agent enroll`", "skill", assets[i].Metadata["name"], "error", err)
			} else {
				a.logger.Warn("上传 Skill 失败", "skill", assets[i].Metadata["name"], "error", err)
			}
			continue
		}
		assets[i].ContentHash = archive.SHA256
		assets[i].ContentState = "uploaded"
		assets[i].Version = archive.SHA256[:12]
		if !exists {
			uploaded++
		}
	}
	return uploaded
}

// eventLoop tails the hook event file and forwards records to the control stream.
func (a *App) eventLoop(ctx context.Context, client *transport.Client) {
	var offset int64
	var reportedDropped int
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			path := a.config.EventSpoolPath()
			records, newOffset, err := agentruntime.ReadEventRecords(path, offset)
			if err != nil {
				a.logger.Warn("读取事件缓冲失败", "error", err)
				continue
			}
			offset = newOffset
			for _, rec := range records {
				if ev := a.toProtoEvent(rec); ev != nil {
					client.Enqueue(ev)
				}
			}
			if err := agentruntime.TruncateEventFile(path, spoolFileLimit); err == nil {
				if info, statErr := os.Stat(path); statErr == nil && info.Size() == 0 {
					offset = 0
				}
			}
			// 队列淘汰必须上报为覆盖缺口，不能静默丢弃。
			if dropped := client.Dropped(); dropped > reportedDropped {
				reportedDropped = dropped
				client.Enqueue(&agentv1.RuntimeEvent{
					EventId:         newCoverageEventID(),
					AgentProduct:    "claude-code",
					AdapterVersion:  adapterVersionForEvents,
					Surface:         "cli",
					NativeEventName: "AxivowCoverageGap",
					NormalizedFields: func() *structpb.Struct {
						st, _ := structpb.NewStruct(map[string]any{"events_dropped": dropped, "reason": "spool_capacity"})
						return st
					}(),
					ObservedAtUnixNano: time.Now().UTC().UnixNano(),
				})
			}
		}
	}
}

const adapterVersionForEvents = "0.1.0"

func newCoverageEventID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "gap-" + hex.EncodeToString(b)
}

func (a *App) toProtoEvent(rec agentruntime.EventRecord) *agentv1.RuntimeEvent {
	fields, err := structpb.NewStruct(rec.Fields)
	if err != nil {
		fields = nil
	}
	osUser := rec.OSUserID
	if osUser == "" {
		osUser = agentruntime.OSUserID()
	}
	return &agentv1.RuntimeEvent{
		EventId:            rec.EventID,
		AgentProduct:       rec.AgentProduct,
		ProductVersion:     rec.ProductVersion,
		AdapterVersion:     rec.AdapterVersion,
		Surface:            rec.Surface,
		NativeEventName:    rec.NativeEventName,
		NativeSessionId:    rec.NativeSessionID,
		SessionIdSource:    rec.SessionSource,
		SessionRunId:       a.currentRun(rec.NativeSessionID, rec.NativeEventName),
		OsUserId:           osUser,
		AgentInstanceId:    a.installationID,
		NormalizedFields:   fields,
		NativePayloadJson:  rec.Raw,
		FieldCoverage:      toProtoCoverage(rec.Coverage),
		ObservedAtUnixNano: rec.ObservedAt.UnixNano(),
	}
}

// currentRun tracks a per-session run id, starting a new run on SessionStart.
// Resumed sessions keep the previous run id until the next SessionStart.
func (a *App) currentRun(sessionID, eventName string) string {
	if sessionID == "" {
		return ""
	}
	a.runMu.Lock()
	defer a.runMu.Unlock()
	if eventName == "SessionStart" {
		a.runByID[sessionID] = "run-" + newRunID()
	}
	return a.runByID[sessionID]
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// toProtoCoverage maps field coverage states onto the wire enum.
func toProtoCoverage(coverage []agentruntime.FieldCoverage) []*agentv1.FieldCoverage {
	out := make([]*agentv1.FieldCoverage, 0, len(coverage))
	for _, c := range coverage {
		state := agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_UNKNOWN
		switch c.State {
		case agentruntime.CoverageObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_OBSERVED
		case agentruntime.CoverageNotObserved:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_OBSERVED
		case agentruntime.CoverageNotCollected:
			state = agentv1.FieldCoverageState_FIELD_COVERAGE_STATE_NOT_COLLECTED
		}
		out = append(out, &agentv1.FieldCoverage{FieldPath: c.Path, State: state, Reason: c.Reason})
	}
	return out
}

// toProtoCapabilities maps adapter capabilities to the wire report.
func toProtoCapabilities(caps []adapter.Capability) []*agentv1.AgentCapability {
	out := make([]*agentv1.AgentCapability, 0, len(caps))
	for _, c := range caps {
		state := agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		switch c.State {
		case adapter.CapabilitySupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED
		case adapter.CapabilityUnsupported:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSUPPORTED
		case adapter.CapabilityUnknown:
			state = agentv1.CapabilityState_CAPABILITY_STATE_UNSPECIFIED
		}
		out = append(out, &agentv1.AgentCapability{
			AgentProduct:       claudecodeProductID,
			ProductVersion:     c.ProductVersion,
			AdapterVersion:     adapterVersion,
			Surface:            c.Surface,
			Capability:         c.Name,
			State:              state,
			Actions:            c.Actions,
			Reason:             c.Reason,
			ObservedAtUnixNano: time.Now().UnixNano(),
		})
	}
	return out
}

func toProtoSnapshot(snap inventory.Snapshot) *agentv1.AssetSnapshot {
	out := &agentv1.AssetSnapshot{
		ScanId:             snap.ScanID,
		SourceScope:        snap.SourceScope,
		Complete:           snap.Complete,
		ObservedAtUnixNano: snap.ObservedAt.UnixNano(),
	}
	for _, item := range snap.Assets {
		meta, _ := structpb.NewStruct(item.Metadata)
		out.Items = append(out.Items, &agentv1.AssetItem{
			AssetId:            item.AssetID,
			AssetType:          assetTypeProto(item.AssetType),
			Version:            item.Version,
			ContentHash:        item.ContentHash,
			ContentState:       contentStateProto(item.ContentState),
			SourceScope:        item.SourceScope,
			SourcePath:         item.SourcePath,
			SourceKey:          item.SourceKey,
			SourceHash:         item.SourceHash,
			PermissionState:    permissionStateProto(item.PermissionState),
			Confidence:         float32(item.Confidence),
			AgentProduct:       item.AgentProduct,
			ProductVersion:     item.ProductVersion,
			AdapterVersion:     item.AdapterVersion,
			Metadata:           meta,
			ObservedAtUnixNano: item.ObservedAt.UnixNano(),
		})
	}
	return out
}

func assetTypeProto(t inventory.AssetType) agentv1.AssetType {
	switch t {
	case inventory.AssetSkill:
		return agentv1.AssetType_ASSET_TYPE_SKILL
	case inventory.AssetMCPServer:
		return agentv1.AssetType_ASSET_TYPE_MCP_SERVER
	case inventory.AssetPlugin:
		return agentv1.AssetType_ASSET_TYPE_PLUGIN
	case inventory.AssetPrompt:
		return agentv1.AssetType_ASSET_TYPE_PROMPT
	case inventory.AssetModelEndpoint:
		return agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT
	case inventory.AssetHook:
		return agentv1.AssetType_ASSET_TYPE_HOOK
	default:
		return agentv1.AssetType_ASSET_TYPE_AGENT
	}
}

func contentStateProto(s string) agentv1.AssetContentState {
	switch s {
	case "pending_upload":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_PENDING_UPLOAD
	case "uploaded":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_UPLOADED
	case "scanning":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNING
	case "scanned":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNED
	case "failed":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_FAILED
	case "too_large":
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_TOO_LARGE
	default:
		return agentv1.AssetContentState_ASSET_CONTENT_STATE_UNSPECIFIED
	}
}

func permissionStateProto(s inventory.PermissionState) agentv1.PermissionState {
	switch s {
	case inventory.PermissionDenied:
		return agentv1.PermissionState_PERMISSION_STATE_PERMISSION_DENIED
	case inventory.PermissionNotFound:
		return agentv1.PermissionState_PERMISSION_STATE_NOT_FOUND
	case inventory.PermissionUnsupported:
		return agentv1.PermissionState_PERMISSION_STATE_UNSUPPORTED
	default:
		return agentv1.PermissionState_PERMISSION_STATE_OBSERVED
	}
}
