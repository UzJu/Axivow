package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/adapter/claudecode"
	"github.com/UzJu/Axivow/agent/internal/config"
	ccdiscovery "github.com/UzJu/Axivow/agent/internal/discovery/claudecode"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
	"github.com/UzJu/Axivow/agent/internal/spool"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

const (
	discoveryInterval = 15 * time.Minute
	spoolFileLimit    = 8 << 20
	renewBefore       = 30 * 24 * time.Hour
)

// App 装配 Agent 的生命周期：身份、发现、事件上报、策略接收与控制命令处理。
type App struct {
	logger     *slog.Logger
	version    string
	config     config.Config
	configPath string
}

func New(logger *slog.Logger, version string, cfg config.Config, configPath string) *App {
	if logger == nil {
		logger = slog.Default()
	}
	return &App{logger: logger, version: version, config: cfg, configPath: configPath}
}

// Run 启动 Agent daemon，直到 ctx 取消。
func (a *App) Run(ctx context.Context) error {
	identity, err := a.loadIdentity()
	if err != nil {
		a.logger.Error("Agent 身份不可用，请先运行 `axivow-agent enroll`", "error", err)
		return err
	}
	a.renewIfNeeded(ctx)

	conn, err := a.dial()
	if err != nil {
		a.logger.Error("建立 gRPC 连接失败："+enrollment.DescribeTLS(err), "error", err)
		return err
	}
	defer conn.Close()

	sp := spool.NewSpool(5000)
	client := transport.NewClient(a.logger, conn, sp, identity.installationID, a.version, runtime.GOOS, runtime.GOARCH)
	client.SetCallbacks(transport.Callbacks{
		OnPolicy:  a.applyPolicy,
		OnCommand: a.handleCommand,
	})

	go a.discoveryLoop(ctx, client)
	go a.eventLoop(ctx, client)

	a.logger.Info("Agent 已启动", "installation_id", identity.installationID, "backend", a.config.Backend.Endpoint)

	backoff := time.Second
	for {
		err := client.Run(ctx)
		if ctx.Err() != nil {
			return nil
		}
		a.logger.Warn("控制流断开，准备重连："+enrollment.DescribeTLS(err), "error", err, "backoff", backoff)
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

type identityMaterial struct {
	installationID string
}

func (a *App) loadIdentity() (identityMaterial, error) {
	dir := a.config.IdentityDirPath()
	for _, name := range []string{"client.pem", "private.pem", "ca.pem"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			return identityMaterial{}, fmt.Errorf("缺少 %s: %w", name, err)
		}
	}
	// installation ID 由注册时写入的 installation.id 文件保存。
	data, err := os.ReadFile(filepath.Join(dir, "installation.id"))
	if err != nil {
		return identityMaterial{}, fmt.Errorf("缺少 installation.id: %w", err)
	}
	return identityMaterial{installationID: string(data)}, nil
}

func (a *App) dial() (*grpc.ClientConn, error) {
	dir := a.config.IdentityDirPath()
	certPEM, err := os.ReadFile(filepath.Join(dir, "client.pem"))
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, "private.pem"))
	if err != nil {
		return nil, err
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("CA 证书 PEM 无效")
	}
	creds := credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{cert},
		RootCAs:      pool,
		MinVersion:   tls.VersionTLS12,
	})
	return grpc.NewClient(a.config.Backend.GRPCAddr, grpc.WithTransportCredentials(creds))
}

func (a *App) renewIfNeeded(ctx context.Context) {
	expiry, err := enrollment.CertExpiry(a.config.IdentityDirPath())
	if err != nil {
		a.logger.Warn("读取证书有效期失败", "error", err)
		return
	}
	if time.Until(expiry) > renewBefore {
		return
	}
	identity, err := a.loadIdentity()
	if err != nil {
		return
	}
	if err := enrollment.Renew(ctx, a.config.Backend.Endpoint, a.config.IdentityDirPath(), identity.installationID); err != nil {
		a.logger.Warn("证书续期失败："+enrollment.DescribeTLS(err), "error", err)
		return
	}
	a.logger.Info("已续期设备证书")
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
	snapshot := ccdiscovery.Discover(context.Background(), ccdiscovery.Options{Home: home})
	uploaded := a.uploadSkillArchives(snapshot.Assets)
	client.SendAssetSnapshot(toProtoSnapshot(snapshot))
	a.logger.Info("已完成资产发现并上报", "assets", len(snapshot.Assets), "skills_uploaded", uploaded)
}

// uploadSkillArchives archives and uploads each discovered Skill, replacing the
// asset's content hash with the archive hash so backend assessment can locate
// the stored content. Failures keep content_state=pending_upload for retry.
func (a *App) uploadSkillArchives(assets []inventory.Asset) int {
	httpClient, err := a.agentHTTPClient()
	if err != nil {
		a.logger.Warn("构建上传客户端失败", "error", err)
		return 0
	}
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
		exists, err := inventory.UploadSkill(context.Background(), httpClient, a.config.Backend.Endpoint, archive)
		if err != nil {
			a.logger.Warn("上传 Skill 失败："+enrollment.DescribeTLS(err), "skill", assets[i].Metadata["name"], "error", err)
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

func (a *App) agentHTTPClient() (*http.Client, error) {
	dir := a.config.IdentityDirPath()
	certPEM, err := os.ReadFile(filepath.Join(dir, "client.pem"))
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(filepath.Join(dir, "private.pem"))
	if err != nil {
		return nil, err
	}
	caPEM, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil {
		return nil, err
	}
	return enrollment.BuildClient(caPEM, certPEM, keyPEM)
}

// eventLoop tails the hook event file and forwards records to the control stream.
func (a *App) eventLoop(ctx context.Context, client *transport.Client) {
	var offset int64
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
		}
	}
}

func (a *App) toProtoEvent(rec agentruntime.EventRecord) *agentv1.RuntimeEvent {
	fields, err := structpb.NewStruct(rec.Fields)
	if err != nil {
		fields = nil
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
		OsUserId:           rec.OSUserID,
		NormalizedFields:   fields,
		NativePayloadJson:  rec.Raw,
		FieldCoverage:      toProtoCoverage(rec.Coverage),
		ObservedAtUnixNano: rec.ObservedAt.UnixNano(),
	}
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
