package rollout

import (
	"context"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestExcludedAlreadyOnVersionCountsAcrossScopes(t *testing.T) {
	mixed := []inventory.Endpoint{
		{ID: "ep-old", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		{ID: "ep-same", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
		{ID: "ep-newer", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0"},
	}
	cases := []struct {
		name  string
		scope inventory.RolloutScope
		setup func(store *fakeStore)
	}{
		{
			name:  "labels",
			scope: inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}},
			setup: func(store *fakeStore) { store.scopeEndpoints = mixed },
		},
		{
			name:  "percent",
			scope: inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 100},
			setup: func(store *fakeStore) { store.scopeEndpoints = mixed },
		},
		{
			name:  "group",
			scope: inventory.RolloutScope{Type: inventory.ScopeTypeGroup, GroupIDs: []string{"g-1"}},
			setup: func(store *fakeStore) { store.endpoints = mixed },
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore()
			tc.setup(store)
			svc := rolloutTestService(t, store)
			result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
				TargetVersion: "0.5.0",
				Scope:         tc.scope,
				Waves:         []WaveSpec{{Percent: 100}},
			})
			if err != nil {
				t.Fatalf("Preflight: %v", err)
			}
			if result.Summary.ExcludedAlreadyOnVersion != 2 {
				t.Fatalf("excluded_already_on_version = %d，期望 2", result.Summary.ExcludedAlreadyOnVersion)
			}
			if result.Summary.TotalEndpoints != 1 {
				t.Fatalf("%s TotalEndpoints = %d，期望 1（排除已目标版本）", tc.name, result.Summary.TotalEndpoints)
			}
			if issueCodes(result)[IssueAlreadyOnVersion] {
				t.Fatalf("%s 仅部分端点已在目标版本时应自动跳过，不应报 already_on_version: %+v",
					tc.name, result.Issues)
			}
			if ids := waveEndpointIDs(result.Waves); len(ids) != 1 || ids[0] != "ep-old" {
				t.Fatalf("%s 波次目标 = %v，期望仅 [ep-old]", tc.name, ids)
			}
		})
	}

	t.Run("none-excluded", func(t *testing.T) {
		store := newFakeStore()
		store.scopeEndpoints = []inventory.Endpoint{
			{ID: "ep-1", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		}
		svc := rolloutTestService(t, store)
		result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
			TargetVersion: "0.5.0",
			Scope:         inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 100},
			Waves:         []WaveSpec{{Percent: 100}},
		})
		if err != nil {
			t.Fatalf("Preflight: %v", err)
		}
		if result.Summary.ExcludedAlreadyOnVersion != 0 {
			t.Fatalf("无排除时 excluded_already_on_version = %d，期望 0", result.Summary.ExcludedAlreadyOnVersion)
		}
	})
}

func TestScopeWithNoEligibleEndpointsReportsAlreadyOnVersion(t *testing.T) {
	onlyOnTarget := []inventory.Endpoint{
		{ID: "ep-same", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
	}
	for _, scope := range []inventory.RolloutScope{
		{Type: inventory.ScopeTypeGroup, GroupIDs: []string{"g-1"}},
		{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}},
		{Type: inventory.ScopeTypePercent, Percent: 100},
	} {
		store := newFakeStore()
		if scope.Type == inventory.ScopeTypeGroup {
			store.endpoints = onlyOnTarget
		} else {
			store.scopeEndpoints = onlyOnTarget
		}
		svc := rolloutTestService(t, store)
		result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
			TargetVersion: "0.5.0",
			Scope:         scope,
			Waves:         []WaveSpec{{Percent: 100}},
		})
		if err != nil {
			t.Fatalf("Preflight(%s): %v", scope.Type, err)
		}
		if !issueCodes(result)[IssueAlreadyOnVersion] {
			t.Fatalf("%s 范围为空时缺少 already_on_version: %+v", scope.Type, result.Issues)
		}
		if result.Summary.ExcludedAlreadyOnVersion != 1 {
			t.Fatalf("%s excluded_already_on_version = %d，期望 1", scope.Type, result.Summary.ExcludedAlreadyOnVersion)
		}
	}
}

// TestGroupScopeAutoSkipsAlreadyOnTarget 是组范围已升级版本无法自动跳过的回归用例：
// 组内部分端点已在目标版本时应自动排除并计数，预检通过且 dry_run 与创建一致。
func TestGroupScopeAutoSkipsAlreadyOnTarget(t *testing.T) {
	mixed := []inventory.Endpoint{
		{ID: "ep-old", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		{ID: "ep-same", OS: "darwin", Architecture: "arm64", AgentVersion: "0.5.0"},
		{ID: "ep-newer", OS: "darwin", Architecture: "arm64", AgentVersion: "0.6.0"},
	}
	store := newFakeStore()
	store.endpoints = mixed
	svc := rolloutTestService(t, store)
	base := CreateInput{
		TargetVersion: "0.5.0",
		Scope:         inventory.RolloutScope{Type: inventory.ScopeTypeGroup, GroupIDs: []string{"g-1"}},
		Waves:         []WaveSpec{{Percent: 100}},
	}

	dryIn := base
	dryIn.DryRun = true
	dry, err := svc.Create(context.Background(), "org-1", "user-1", dryIn)
	if err != nil {
		t.Fatalf("dry_run Create: %v", err)
	}
	if len(dry.Preview.Issues) != 0 {
		t.Fatalf("组范围已在目标版本的端点应自动跳过，预检 issues = %+v", dry.Preview.Issues)
	}
	if dry.Preview.Summary.ExcludedAlreadyOnVersion != 2 {
		t.Fatalf("excluded_already_on_version = %d，期望 2", dry.Preview.Summary.ExcludedAlreadyOnVersion)
	}
	if dry.Preview.Summary.TotalEndpoints != 1 {
		t.Fatalf("TotalEndpoints = %d，期望 1", dry.Preview.Summary.TotalEndpoints)
	}
	if ids := waveEndpointIDs(dry.Preview.Waves); len(ids) != 1 || ids[0] != "ep-old" {
		t.Fatalf("dry_run 波次目标 = %v，期望仅 [ep-old]", ids)
	}

	created, err := svc.Create(context.Background(), "org-1", "user-1", base)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Preview.Summary.ExcludedAlreadyOnVersion != dry.Preview.Summary.ExcludedAlreadyOnVersion {
		t.Fatalf("dry_run 与真实创建的 excluded_already_on_version 不一致: %d vs %d",
			dry.Preview.Summary.ExcludedAlreadyOnVersion, created.Preview.Summary.ExcludedAlreadyOnVersion)
	}
	var targetIDs []string
	for _, target := range store.targets {
		if target.RolloutID == created.Rollout.ID {
			targetIDs = append(targetIDs, target.EndpointID)
		}
	}
	if len(targetIDs) != 1 || targetIDs[0] != "ep-old" {
		t.Fatalf("创建的计划 target = %v，期望仅 [ep-old]", targetIDs)
	}
}
