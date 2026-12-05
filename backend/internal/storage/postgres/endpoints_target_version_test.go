package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

func enrollTargetVersionEndpoint(t *testing.T, store *Store, orgID, hostname, tokenHash string) string {
	t.Helper()
	ctx := context.Background()
	codeHash := "code-" + hostname
	if _, err := store.CreateEnrollmentToken(ctx, orgID, codeHash, "darwin", nil, time.Now().Add(time.Hour), "00000000-0000-4000-8000-000000000002"); err != nil {
		t.Fatalf("CreateEnrollmentToken: %v", err)
	}
	ep, err := store.EnrollAgent(ctx, orgID, codeHash, inventory.AgentEnrollment{
		Hostname: hostname, OS: "darwin", Architecture: "arm64",
		AgentVersion: "0.4.1", InstallationID: "inst-" + hostname, TokenHash: tokenHash,
	})
	if err != nil {
		t.Fatalf("EnrollAgent: %v", err)
	}
	return ep.ID
}

func seedRolloutTargetRow(t *testing.T, store *Store, orgID, endpointID, targetVersion, targetStatus, rolloutStatus string) {
	t.Helper()
	ctx := context.Background()
	var rolloutID, waveID string
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollouts (organization_id, target_version, status, scope, failure_threshold)
VALUES ($1, $2, $3, '{"type":"group","group_ids":[]}'::jsonb, 0.1)
RETURNING id`, orgID, targetVersion, rolloutStatus).Scan(&rolloutID); err != nil {
		t.Fatalf("插入 rollout: %v", err)
	}
	if err := store.pool.QueryRow(ctx, `
INSERT INTO agent_rollout_waves (rollout_id, seq, percent, status)
VALUES ($1, 1, 100, 'active') RETURNING id`, rolloutID).Scan(&waveID); err != nil {
		t.Fatalf("插入 wave: %v", err)
	}
	if _, err := store.pool.Exec(ctx, `
INSERT INTO agent_rollout_targets (rollout_id, wave_id, endpoint_id, os, arch, from_version, status)
VALUES ($1, $2, $3, 'darwin', 'arm64', '0.4.1', $4)`,
		rolloutID, waveID, endpointID, targetStatus); err != nil {
		t.Fatalf("插入 target: %v", err)
	}
}

func TestEndpointsExposeTargetAgentVersion(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	inProgress := enrollTargetVersionEndpoint(t, store, orgID, "host-in-progress", "tok-1")
	enrollTargetVersionEndpoint(t, store, orgID, "host-idle", "tok-2")
	finished := enrollTargetVersionEndpoint(t, store, orgID, "host-finished", "tok-3")
	pausedProgress := enrollTargetVersionEndpoint(t, store, orgID, "host-paused", "tok-4")

	seedRolloutTargetRow(t, store, orgID, inProgress, "0.5.0", "restarted", "active")
	seedRolloutTargetRow(t, store, orgID, finished, "0.5.0", "verified", "completed")
	seedRolloutTargetRow(t, store, orgID, pausedProgress, "0.5.0", "downloading", "paused")

	endpoints, _, err := store.ListEndpoints(ctx, orgID, "", 50, inventory.EndpointFilter{})
	if err != nil {
		t.Fatalf("ListEndpoints: %v", err)
	}
	got := map[string]string{}
	for _, ep := range endpoints {
		got[ep.Hostname] = ep.TargetAgentVersion
	}
	if got["host-in-progress"] != "0.5.0" {
		t.Fatalf("restarted target 应暴露目标版本，got %q", got["host-in-progress"])
	}
	if got["host-paused"] != "0.5.0" {
		t.Fatalf("paused 计划的非终态 target 应暴露目标版本，got %q", got["host-paused"])
	}
	if got["host-idle"] != "" || got["host-finished"] != "" {
		t.Fatalf("无进行中计划或计划终态时必须为空串: %v", got)
	}
	ep, err := store.GetEndpoint(ctx, orgID, inProgress)
	if err != nil || ep.TargetAgentVersion != "0.5.0" {
		t.Fatalf("GetEndpoint target_agent_version = %q, err = %v", ep.TargetAgentVersion, err)
	}
}

// TestEndpointsExposeManualUpgradeProgress 确认手工升级 action 的目标版本与
// Agent 回报的阶段进入端点列表，不再只依赖灰度计划 target。
func TestEndpointsExposeManualUpgradeProgress(t *testing.T) {
	store := newTestStore(t)
	ctx := context.Background()
	orgID := "00000000-0000-4000-8000-000000000001"
	bootstrapOrg(ctx, t, store, orgID, "org-a", "admin")
	endpointID := enrollTargetVersionEndpoint(t, store, orgID, "host-manual", "tok-manual")

	action, err := store.CreateAction(ctx, orgID, runtime.Action{
		Type:           "upgrade",
		TargetType:     "endpoint",
		TargetID:       endpointID,
		Status:         runtime.ActionRequested,
		Reason:         "0.7.9",
		IdempotencyKey: "upgrade-" + endpointID + "-0.7.9",
		Parameters:     map[string]string{"release_version": "0.7.9"},
	})
	if err != nil {
		t.Fatalf("CreateAction: %v", err)
	}
	if _, err := store.RecordActionEvidence(ctx, orgID, action.ID, map[string]any{
		"stage": "downloading", "reason": "已开始下载升级包",
	}); err != nil {
		t.Fatalf("RecordActionEvidence: %v", err)
	}

	got, err := store.GetEndpoint(ctx, orgID, endpointID)
	if err != nil {
		t.Fatalf("GetEndpoint: %v", err)
	}
	if got.TargetAgentVersion != "0.7.9" {
		t.Fatalf("手工升级目标版本 = %q，期望 0.7.9", got.TargetAgentVersion)
	}
	if got.Upgrade == nil {
		t.Fatal("端点应带最新 upgrade action 信息")
	}
	if got.Upgrade.ActionID != action.ID || got.Upgrade.Status != string(runtime.ActionRequested) {
		t.Fatalf("upgrade 标识/状态 = %#v", got.Upgrade)
	}
	if got.Upgrade.Stage != "downloading" || got.Upgrade.Reason != "已开始下载升级包" {
		t.Fatalf("upgrade 进度证据 = %#v", got.Upgrade)
	}
}
