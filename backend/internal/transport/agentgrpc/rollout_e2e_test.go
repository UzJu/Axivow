// Agent 升级计划（rollout）端到端测试：fake Agent 只实现 gRPC 客户端协议，
// 控制面使用真实 agentgrpc 服务、真实 rollout.Service 和真实 PostgreSQL 测试库。
//
// 测试不下载制品、不安装 Agent、不改系统服务，也不触碰本机 Agent 环境。
// 覆盖：offer(v2/v1) 投递与签名、acknowledged → restarted → Hello 版本匹配
// verified、FAILED → failed、回滚 offer(rollback=true) → rolled_back。
//
// 测试库与 backend/internal/storage/postgres 单测共享（axivow_test），会
// DROP SCHEMA 后重跑迁移，必须在本地串行执行。
//
// 放在 agentgrpc 包内（外部测试包）而不是 test/integration，是因为 Go 的
// internal 包可见性规则禁止 test/integration 导入 backend/internal/*；
// 用例本身仍只使用真实 gRPC 服务端与真实存储，不触碰本机 Agent 环境。
package agentgrpc_test

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"database/sql"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/rollout"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/storage/postgres"
	"github.com/UzJu/Axivow/backend/internal/transport/agentgrpc"
)

const (
	rolloutE2EOrgID    = "00000000-0000-4000-8000-0000000000e2"
	rolloutE2EActorID  = "00000000-0000-4000-8000-0000000000e1"
	rolloutE2EV2Cap    = "agent:upgrade_offer_v2"
	rolloutE2EVersion1 = "0.4.1"
	rolloutE2EVersion2 = "0.5.0"
	rolloutE2EVersionR = "0.4.6"
	rolloutE2EMinSrc   = "0.4.0"
)

func rolloutE2EConfig() postgres.Config {
	return postgres.Config{
		Host: "127.0.0.1", Port: 5432, Database: "axivow_test",
		User: "axivow", Password: "axivow_local_dev", SSLMode: "disable",
	}
}

func newRolloutE2EStore(t *testing.T) (*postgres.Store, *sql.DB) {
	t.Helper()
	cfg := rolloutE2EConfig()
	db, err := sql.Open("pgx", cfg.DSN())
	if err != nil {
		t.Fatalf("打开测试库连接: %v", err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		db.Close()
		t.Skipf("跳过：PostgreSQL 测试库不可用: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(context.Background(), `DROP SCHEMA public CASCADE; CREATE SCHEMA public;`); err != nil {
		t.Fatalf("重置测试库: %v", err)
	}
	if err := postgres.Migrate(cfg, "../../../migrations"); err != nil {
		t.Fatalf("迁移测试库: %v", err)
	}
	store, err := postgres.New(context.Background(), cfg)
	if err != nil {
		t.Fatalf("连接测试库: %v", err)
	}
	t.Cleanup(store.Close)
	return store, db
}

func writeRolloutReleaseIndex(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	index := `releases:
  - version: "0.5.0"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.5.0-darwin-arm64.tar.gz
    file_sha256: "sha-0.5.0"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
  - version: "0.4.6"
    os: darwin
    arch: arm64
    artifact: axivow-agent-0.4.6-darwin-arm64.tar.gz
    file_sha256: "sha-0.4.6"
    signing_identity: "e2e"
    min_agent_version: "0.4.0"
    min_source_version: "0.4.0"
    mods_bundle_sha256: ""
    release_notes: ""
`
	if err := os.WriteFile(filepath.Join(dir, "release-index.yaml"), []byte(index), 0o600); err != nil {
		t.Fatalf("写入 release-index: %v", err)
	}
	return dir
}

func seedRolloutEndpoint(t *testing.T, store *postgres.Store, db *sql.DB, hostname, agentVersion, bearerToken string) (endpointID, groupID string) {
	t.Helper()
	ctx := context.Background()
	if _, err := db.ExecContext(ctx, `INSERT INTO organizations (id, name) VALUES ($1, 'e2e') ON CONFLICT DO NOTHING`, rolloutE2EOrgID); err != nil {
		t.Fatalf("插入组织: %v", err)
	}
	group, err := store.CreateEndpointGroup(ctx, rolloutE2EOrgID, inventory.EndpointGroupCreate{Name: "wave-" + hostname})
	if err != nil {
		t.Fatalf("CreateEndpointGroup: %v", err)
	}
	codeHash := "enroll-" + group.ID + "-" + hostname
	if _, err := store.CreateEnrollmentToken(ctx, rolloutE2EOrgID, codeHash, "darwin", &group.ID, time.Now().Add(time.Hour), rolloutE2EActorID); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	endpoint, err := store.EnrollAgent(ctx, rolloutE2EOrgID, codeHash, inventory.AgentEnrollment{
		Hostname: hostname, OS: "darwin", Architecture: "arm64", AgentVersion: agentVersion,
		InstallationID: "inst-" + hostname, TokenHash: identity.HashToken(bearerToken),
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}
	return endpoint.ID, group.ID
}

// startRolloutControlPlane 启动带真实存储与 rollout 服务的 gRPC 服务端。
func startRolloutControlPlane(t *testing.T, store *postgres.Store, svc *rollout.Service, signer agentgrpc.PolicySigner, releaseDir string) (*grpc.ClientConn, func()) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	control := agentgrpc.NewServer(logger, store, store, store, store, signer,
		agentgrpc.WithAgentReleasesDir(releaseDir),
		agentgrpc.WithRolloutTracking(svc))
	lis := bufconn.Listen(1 << 20)
	srv := grpc.NewServer(grpc.ChainStreamInterceptor(control.StreamInterceptor))
	agentv1.RegisterAgentControlServiceServer(srv, control)
	go func() { _ = srv.Serve(lis) }()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatalf("grpc.NewClient: %v", err)
	}
	return conn, func() { conn.Close(); srv.Stop(); lis.Close() }
}

func connectRolloutAgent(t *testing.T, conn *grpc.ClientConn, token, installationID, agentVersion string) agentv1.AgentControlService_ConnectClient {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	stream, err := agentv1.NewAgentControlServiceClient(conn).Connect(ctx)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Hello{Hello: &agentv1.AgentHello{
		InstallationId: installationID, Os: "darwin", Architecture: "arm64", AgentVersion: agentVersion,
	}}}); err != nil {
		t.Fatalf("发送 Hello: %v", err)
	}
	if _, err := stream.Recv(); err != nil { // AgentWelcome
		t.Fatalf("接收 Welcome: %v", err)
	}
	return stream
}

func sendRolloutHeartbeat(t *testing.T, stream agentv1.AgentControlService_ConnectClient) {
	t.Helper()
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Heartbeat{Heartbeat: &agentv1.AgentHeartbeat{
		ObservedAtUnixNano: time.Now().UnixNano(), Status: string(inventory.EndpointOnline),
	}}}); err != nil {
		t.Fatalf("发送 Heartbeat: %v", err)
	}
}

// reportUpgradeOfferV2Capability 让 fake Agent 真实上报 v2 offer 能力，并在
// 断开连接前确认能力矩阵已落库；后续投递按落库能力选择协议版本。
func reportUpgradeOfferV2Capability(t *testing.T, conn *grpc.ClientConn, store *postgres.Store, token, installationID, endpointID, agentVersion string) {
	t.Helper()
	stream := connectRolloutAgent(t, conn, token, installationID, agentVersion)
	err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_Capabilities{Capabilities: &agentv1.CapabilityReport{
		Capabilities: []*agentv1.AgentCapability{{
			AgentProduct: "axivow-agent", ProductVersion: agentVersion, Surface: "agent",
			Capability: rolloutE2EV2Cap,
			State:      agentv1.CapabilityState_CAPABILITY_STATE_SUPPORTED,
		}},
	}}})
	if err != nil {
		t.Fatalf("上报能力: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ep, err := store.GetEndpoint(context.Background(), rolloutE2EOrgID, endpointID)
		if err != nil {
			t.Fatalf("GetEndpoint: %v", err)
		}
		if endpointSupportsCapability(ep.Capabilities, rolloutE2EV2Cap) {
			if err := stream.CloseSend(); err != nil {
				t.Fatalf("关闭能力上报流: %v", err)
			}
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("endpoint %s 的能力上报未落库", endpointID)
}

func endpointSupportsCapability(caps []inventory.Capability, capability string) bool {
	for _, c := range caps {
		if c.Capability == capability && c.State == "supported" {
			return true
		}
	}
	return false
}

func recvUpgradeOffer(t *testing.T, stream agentv1.AgentControlService_ConnectClient, jobID string) *agentv1.UpgradeOffer {
	t.Helper()
	for {
		msg, err := stream.Recv()
		if err != nil {
			t.Fatalf("等待 UpgradeOffer(%s) 失败: %v", jobID, err)
		}
		if offer := msg.GetUpgradeOffer(); offer != nil && offer.JobId == jobID {
			return offer
		}
	}
}

func sendUpgradeResult(t *testing.T, stream agentv1.AgentControlService_ConnectClient, result *agentv1.UpgradeResult) {
	t.Helper()
	if err := stream.Send(&agentv1.AgentMessage{Body: &agentv1.AgentMessage_UpgradeResult{UpgradeResult: result}}); err != nil {
		t.Fatalf("发送 UpgradeResult: %v", err)
	}
}

// waitRolloutTarget 轮询计划 target 列表直到 ok 成立，返回命中的 target。
func waitRolloutTarget(t *testing.T, svc *rollout.Service, rolloutID, endpointID, what string, ok func(inventory.RolloutTarget) bool) inventory.RolloutTarget {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		targets, _, err := svc.ListTargets(context.Background(), rolloutE2EOrgID, rolloutID, "", "", "", 100)
		if err != nil {
			t.Fatalf("ListTargets: %v", err)
		}
		for _, target := range targets {
			if target.EndpointID == endpointID && ok(target) {
				return target
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("endpoint %s 未满足 %s", endpointID, what)
	return inventory.RolloutTarget{}
}

func waitTargetStatus(t *testing.T, svc *rollout.Service, rolloutID, endpointID, want string) inventory.RolloutTarget {
	t.Helper()
	return waitRolloutTarget(t, svc, rolloutID, endpointID, "target 状态 "+want,
		func(target inventory.RolloutTarget) bool { return string(target.Status) == want })
}

func waitEndpointStatus(t *testing.T, store *postgres.Store, endpointID string, want inventory.EndpointStatus) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		ep, err := store.GetEndpoint(context.Background(), rolloutE2EOrgID, endpointID)
		if err != nil {
			t.Fatalf("GetEndpoint: %v", err)
		}
		if ep.Status == want {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("endpoint %s 未达到状态 %s", endpointID, want)
}

// createAndStartRollout 通过真实服务创建并启动计划；调用方决定是否物化波次。
func createAndStartRollout(t *testing.T, svc *rollout.Service, groupID, targetVersion, rollbackVersion string) inventory.AgentRollout {
	t.Helper()
	ctx := context.Background()
	created, err := svc.Create(ctx, rolloutE2EOrgID, rolloutE2EActorID, rollout.CreateInput{
		TargetVersion:    targetVersion,
		Scope:            inventory.RolloutScope{Type: "group", GroupIDs: []string{groupID}},
		Waves:            []rollout.WaveSpec{{Percent: 100}},
		FailureThreshold: 0.5,
		RollbackVersion:  rollbackVersion,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", targetVersion, err)
	}
	if len(created.Preview.Issues) != 0 {
		t.Fatalf("Create(%s) 预检 issues = %+v", targetVersion, created.Preview.Issues)
	}
	started, err := svc.Start(ctx, rolloutE2EOrgID, created.Rollout.ID)
	if err != nil {
		t.Fatalf("Start(%s): %v", created.Rollout.ID, err)
	}
	return started
}

func targetActionID(t *testing.T, svc *rollout.Service, rolloutID, endpointID string) string {
	t.Helper()
	return waitRolloutTarget(t, svc, rolloutID, endpointID, "已物化的 upgrade action",
		func(target inventory.RolloutTarget) bool { return target.ActionID != "" }).ActionID
}

// createRollbackAction 构造回滚计划的反向 upgrade action。Task 17 会在
// rollout 物化时写入同样的 rollback="true" 参数；本测试在领域字段落地前
// 通过真实 runtime 存储入口创建该 action，使投递层按 v2 回滚 offer 处理。
func createRollbackAction(t *testing.T, store *postgres.Store, svc *rollout.Service, rolloutID, endpointID string) string {
	t.Helper()
	targets, _, err := svc.ListTargets(context.Background(), rolloutE2EOrgID, rolloutID, "", "", "", 100)
	if err != nil {
		t.Fatalf("ListTargets: %v", err)
	}
	var target inventory.RolloutTarget
	for _, candidate := range targets {
		if candidate.EndpointID == endpointID {
			target = candidate
		}
	}
	if target.ID == "" || target.Status != inventory.RolloutTargetPending {
		t.Fatalf("回滚计划的 endpoint %s target 无效: %+v", endpointID, target)
	}
	action, err := store.CreateAction(context.Background(), rolloutE2EOrgID, runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         rolloutE2EVersionR,
		IdempotencyKey: fmt.Sprintf("upgrade-rollout-%s-%s", rolloutID, target.ID),
		Parameters: map[string]string{
			"rollout_id":        rolloutID,
			"rollout_target_id": target.ID,
			"rollback":          "true",
		},
		CreatedByActorType: "system",
		CreatedByActorID:   "rollout",
	})
	if err != nil {
		t.Fatalf("创建回滚 action: %v", err)
	}
	if _, err := svc.MarkTargetOffered(context.Background(), rolloutE2EOrgID, action.ID); err != nil {
		t.Fatalf("标记回滚 target 已投递: %v", err)
	}
	return action.ID
}

func v1OfferPayload(offer *agentv1.UpgradeOffer) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade\n%s\n%s\n%s\n%s\n%d\n%s",
		offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId))
}

func v2OfferPayload(offer *agentv1.UpgradeOffer) []byte {
	return []byte(fmt.Sprintf("axivow-upgrade-v2\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%s",
		offer.Version, offer.Os, offer.Architecture, offer.ArtifactSha256,
		offer.DeadlineUnixNano, offer.JobId, offer.MinSourceVersion,
		offer.RolloutId, strconv.FormatBool(offer.Rollback)))
}

func mustPolicyPublicKey(t *testing.T, pemBytes []byte) ed25519.PublicKey {
	t.Helper()
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		t.Fatal("policy 公钥 PEM 解析失败")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatalf("ParsePKIXPublicKey: %v", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		t.Fatal("policy 公钥不是 ed25519")
	}
	return pub
}

func TestAgentRolloutE2E(t *testing.T) {
	if testing.Short() {
		t.Skip("短模式跳过需要测试库的端到端用例")
	}
	store, db := newRolloutE2EStore(t)
	releaseDir := writeRolloutReleaseIndex(t)
	keyPath := filepath.Join(t.TempDir(), "policy.key")
	signer, _, err := identity.LoadOrCreatePolicySigner(keyPath)
	if err != nil {
		t.Fatalf("LoadOrCreatePolicySigner: %v", err)
	}
	pub := mustPolicyPublicKey(t, signer.PublicKeyPEM())
	svc := rollout.NewService(store, func() ([]inventory.AgentRelease, error) {
		return inventory.LoadReleaseIndex(releaseDir)
	})
	conn, stop := startRolloutControlPlane(t, store, svc, signer, releaseDir)
	t.Cleanup(stop)

	endpointA, groupA := seedRolloutEndpoint(t, store, db, "host-a", rolloutE2EVersion1, "e2e-token-a")
	endpointB, groupB := seedRolloutEndpoint(t, store, db, "host-b", rolloutE2EVersion1, "e2e-token-b")
	// 成功闭环使用 v2 协议：能力必须由 fake Agent 上报，而不是测试直接写库。
	reportUpgradeOfferV2Capability(t, conn, store, "e2e-token-a", "inst-host-a", endpointA, rolloutE2EVersion1)

	// --- 成功闭环：offer(v2) → ACK → SUCCEEDED → Hello 版本匹配 → verified
	planA := createAndStartRollout(t, svc, groupA, rolloutE2EVersion2, "")
	if _, err := svc.MaterializeWave(context.Background(), rolloutE2EOrgID, planA.ID); err != nil {
		t.Fatalf("MaterializeWave(A): %v", err)
	}
	jobA := targetActionID(t, svc, planA.ID, endpointA)
	streamA := connectRolloutAgent(t, conn, "e2e-token-a", "inst-host-a", rolloutE2EVersion1)
	offer := recvUpgradeOffer(t, streamA, jobA)
	if offer.Version != rolloutE2EVersion2 || offer.Os != "darwin" || offer.Architecture != "arm64" ||
		offer.ArtifactSha256 != "sha-0.5.0" {
		t.Fatalf("v2 offer 字段与 release index 不一致: %+v", offer)
	}
	if offer.MinSourceVersion != rolloutE2EMinSrc || offer.RolloutId != planA.ID || offer.Rollback {
		t.Fatalf("v2 offer 的新增字段不正确: %+v", offer)
	}
	if !ed25519.Verify(pub, v2OfferPayload(offer), offer.Signature) {
		t.Fatal("fake Agent 必须能验证 v2 offer 签名")
	}
	sendUpgradeResult(t, streamA, &agentv1.UpgradeResult{
		JobId: jobA, Stage: agentv1.UpgradeStage_UPGRADE_STAGE_OFFERED,
	})
	waitTargetStatus(t, svc, planA.ID, endpointA, "acknowledged")
	sendUpgradeResult(t, streamA, &agentv1.UpgradeResult{
		JobId: jobA, FromVersion: rolloutE2EVersion1, ToVersion: rolloutE2EVersion2,
		Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED,
	})
	// 已投递 ≠ 成功：SUCCEEDED 只推进到 restarted，endpoint 处于 upgrading。
	waitTargetStatus(t, svc, planA.ID, endpointA, "restarted")
	waitEndpointStatus(t, store, endpointA, inventory.EndpointUpgrading)

	// Agent 重启后携带新版本重新连接：Hello 版本匹配把 restarted 升级为 verified。
	if err := streamA.CloseSend(); err != nil {
		t.Fatalf("关闭首个连接: %v", err)
	}
	streamA2 := connectRolloutAgent(t, conn, "e2e-token-a", "inst-host-a", rolloutE2EVersion2)
	waitTargetStatus(t, svc, planA.ID, endpointA, "verified")
	sendRolloutHeartbeat(t, streamA2)
	waitEndpointStatus(t, store, endpointA, inventory.EndpointOnline)

	// --- 失败路径：未上报 v2 能力的 Agent 收到 v1 offer（无新增字段）
	planB := createAndStartRollout(t, svc, groupB, rolloutE2EVersion2, rolloutE2EVersionR)
	if _, err := svc.MaterializeWave(context.Background(), rolloutE2EOrgID, planB.ID); err != nil {
		t.Fatalf("MaterializeWave(B): %v", err)
	}
	jobB := targetActionID(t, svc, planB.ID, endpointB)
	streamB := connectRolloutAgent(t, conn, "e2e-token-b", "inst-host-b", rolloutE2EVersion1)
	offerB := recvUpgradeOffer(t, streamB, jobB)
	if offerB.Version != rolloutE2EVersion2 {
		t.Fatalf("v1 offer 版本错误: %+v", offerB)
	}
	if offerB.MinSourceVersion != "" || offerB.RolloutId != "" || offerB.Rollback {
		t.Fatalf("非能力端点必须收到无新增字段的 v1 offer: %+v", offerB)
	}
	if !ed25519.Verify(pub, v1OfferPayload(offerB), offerB.Signature) {
		t.Fatal("fake Agent 必须能验证 v1 offer 签名")
	}
	sendUpgradeResult(t, streamB, &agentv1.UpgradeResult{
		JobId: jobB, FromVersion: rolloutE2EVersion1, ToVersion: rolloutE2EVersion2,
		Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED, Reason: "artifact digest mismatch",
	})
	failed := waitTargetStatus(t, svc, planB.ID, endpointB, "failed")
	if failed.ErrorCode != "upgrade_failed" || failed.ErrorDetail == "" {
		t.Fatalf("failed target 必须记录 error_code/error_detail: %+v", failed)
	}
	waitEndpointStatus(t, store, endpointB, inventory.EndpointUpgradeFailed)

	// --- 回滚路径：反向计划 + rollback=true 的 v2 offer + ROLLED_BACK 结果
	reportUpgradeOfferV2Capability(t, conn, store, "e2e-token-b", "inst-host-b", endpointB, rolloutE2EVersion1)
	reverse := createAndStartRollout(t, svc, groupB, rolloutE2EVersionR, rolloutE2EVersion2)
	jobR := createRollbackAction(t, store, svc, reverse.ID, endpointB)
	streamR := connectRolloutAgent(t, conn, "e2e-token-b", "inst-host-b", rolloutE2EVersion1)
	offerR := recvUpgradeOffer(t, streamR, jobR)
	if offerR.Version != rolloutE2EVersionR || !offerR.Rollback ||
		offerR.RolloutId != reverse.ID || offerR.MinSourceVersion != rolloutE2EMinSrc {
		t.Fatalf("回滚 offer 必须 target %s 且 rollback=true: %+v", rolloutE2EVersionR, offerR)
	}
	if !ed25519.Verify(pub, v2OfferPayload(offerR), offerR.Signature) {
		t.Fatal("fake Agent 必须能验证回滚 offer 签名")
	}
	sendUpgradeResult(t, streamR, &agentv1.UpgradeResult{
		JobId: jobR, Stage: agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK, Reason: "agent local rollback",
	})
	waitTargetStatus(t, svc, reverse.ID, endpointB, "rolled_back")
	waitEndpointStatus(t, store, endpointB, inventory.EndpointRollback)
}
