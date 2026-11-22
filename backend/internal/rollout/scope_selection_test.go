package rollout

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func TestValidateScopeAcceptsSupportedTypes(t *testing.T) {
	cases := []struct {
		name          string
		scope         inventory.RolloutScope
		allowInternal bool
	}{
		{"group", inventory.RolloutScope{Type: inventory.ScopeTypeGroup, GroupIDs: []string{"g-1"}}, false},
		{"labels", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}}, false},
		{"percent", inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 10}, false},
		{"endpoints-internal", inventory.RolloutScope{Type: inventory.ScopeTypeEndpoints, EndpointIDs: []string{"ep-1"}}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateScope(tc.scope, tc.allowInternal); err != nil {
				t.Fatalf("ValidateScope(%+v) = %v，期望通过", tc.scope, err)
			}
		})
	}
}

func TestValidateScopeRejectsInvalidScopes(t *testing.T) {
	long := make([]byte, 65)
	for i := range long {
		long[i] = 'a'
	}
	tooMany := map[string]string{}
	for i := 0; i < 11; i++ {
		tooMany[fmt.Sprintf("k%d", i)] = "v"
	}
	cases := []struct {
		name  string
		scope inventory.RolloutScope
	}{
		{"empty-type", inventory.RolloutScope{}},
		{"unknown-type", inventory.RolloutScope{Type: "hostname"}},
		{"group-empty", inventory.RolloutScope{Type: inventory.ScopeTypeGroup}},
		{"labels-empty", inventory.RolloutScope{Type: inventory.ScopeTypeLabels}},
		{"labels-too-many", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: tooMany}},
		{"labels-empty-key", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"": "v"}}},
		{"labels-empty-value", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": ""}}},
		{"labels-long-key", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{string(long): "v"}}},
		{"labels-long-value", inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": string(long)}}},
		{"percent-zero", inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 0}},
		{"percent-negative", inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: -5}},
		{"percent-over", inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 101}},
		{"endpoints-external", inventory.RolloutScope{Type: inventory.ScopeTypeEndpoints, EndpointIDs: []string{"ep-1"}}},
		{"endpoints-empty-internal", inventory.RolloutScope{Type: inventory.ScopeTypeEndpoints}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := ValidateScope(tc.scope, false); err == nil {
				t.Fatalf("ValidateScope(%+v) 期望返回错误", tc.scope)
			}
		})
	}
}

func percentSet(targetVersion string, percent int, ids []string) map[string]bool {
	out := map[string]bool{}
	for _, id := range ids {
		if PercentSelected(targetVersion, id, percent) {
			out[id] = true
		}
	}
	return out
}

func syntheticEndpointIDs(n int) []string {
	ids := make([]string, 0, n)
	for i := 0; i < n; i++ {
		ids = append(ids, fmt.Sprintf("00000000-0000-4000-8000-%012d", i))
	}
	return ids
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func TestPercentSelectedIsDeterministic(t *testing.T) {
	ids := syntheticEndpointIDs(1000)
	first := percentSet("0.5.0", 25, ids)
	second := percentSet("0.5.0", 25, ids)
	if !sameSet(first, second) {
		t.Fatal("同一 target_version 与 endpoint_id 两次选择必须完全一致")
	}
}

func TestPercentSelectedRatioAndBoundaries(t *testing.T) {
	ids := syntheticEndpointIDs(5000)
	ten := len(percentSet("0.5.0", 10, ids))
	if ten < 400 || ten > 600 {
		t.Fatalf("10%% 选择比例 = %d/5000，期望落在 8%%-12%%", ten)
	}
	if got := len(percentSet("0.5.0", 100, ids)); got != len(ids) {
		t.Fatalf("100%% 应全选，得到 %d/%d", got, len(ids))
	}
	if len(percentSet("0.5.0", 1, ids)) == 0 {
		t.Fatal("1% 在 5000 个 ID 上不应为空")
	}
	if len(percentSet("0.5.0", 0, ids)) != 0 {
		t.Fatal("percent=0 不应选择任何端点")
	}
}

func TestPercentSelectedVersionSeedChangesSample(t *testing.T) {
	ids := syntheticEndpointIDs(1000)
	oldVersion := percentSet("0.4.6", 30, ids)
	newVersion := percentSet("0.5.0", 30, ids)
	if sameSet(oldVersion, newVersion) {
		t.Fatal("不同 target_version 不能得到完全相同的选择集合（种子未生效）")
	}
}

func TestPercentSelectedKeepsSortedOrder(t *testing.T) {
	ids := syntheticEndpointIDs(200)
	selected := make([]string, 0, len(ids))
	for _, id := range ids {
		if PercentSelected("0.5.0", id, 50) {
			selected = append(selected, id)
		}
	}
	sorted := append([]string(nil), selected...)
	sort.Strings(sorted)
	for i := range selected {
		if selected[i] != sorted[i] {
			t.Fatalf("按 endpoint_id 升序输入时选择结果应保持升序: %v", selected[:i+1])
		}
	}
}

func rolloutTestService(t *testing.T, store *fakeStore) *Service {
	t.Helper()
	return NewService(store, func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "")}, nil
	})
}

func waveEndpointIDs(waves []PlannedWave) []string {
	var ids []string
	for _, wave := range waves {
		for _, ep := range wave.Targets {
			ids = append(ids, ep.ID)
		}
	}
	return ids
}

func TestCreatePercentScopeDryRunMatchesCreate(t *testing.T) {
	endpoints := make([]inventory.Endpoint, 0, 40)
	for i := 0; i < 40; i++ {
		endpoints = append(endpoints, inventory.Endpoint{
			ID:           fmt.Sprintf("ep-%03d", i),
			OS:           "darwin",
			Architecture: "arm64",
			AgentVersion: "0.4.6",
		})
	}
	store := newFakeStore()
	store.scopeEndpoints = endpoints
	svc := rolloutTestService(t, store)
	base := CreateInput{
		TargetVersion: "0.5.0",
		Scope:         inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 30},
		Waves:         []WaveSpec{{Percent: 100}},
	}

	dryIn := base
	dryIn.DryRun = true
	dry, err := svc.Create(context.Background(), "org-1", "user-1", dryIn)
	if err != nil {
		t.Fatalf("dry_run Create: %v", err)
	}
	dryIDs := waveEndpointIDs(dry.Preview.Waves)
	if len(dryIDs) == 0 {
		t.Fatal("dry_run 应选中部分端点")
	}
	var expectedIDs []string
	for _, ep := range endpoints {
		if PercentSelected("0.5.0", ep.ID, 30) {
			expectedIDs = append(expectedIDs, ep.ID)
		}
	}
	sort.Strings(expectedIDs)
	sortedDry := append([]string(nil), dryIDs...)
	sort.Strings(sortedDry)
	if len(expectedIDs) != len(sortedDry) {
		t.Fatalf("dry_run 未按稳定哈希过滤: 期望 %d 个，得到 %d 个", len(expectedIDs), len(sortedDry))
	}
	for i := range expectedIDs {
		if expectedIDs[i] != sortedDry[i] {
			t.Fatalf("dry_run 选择与 PercentSelected 不一致: %v vs %v", sortedDry, expectedIDs)
		}
	}

	real, err := svc.Create(context.Background(), "org-1", "user-1", base)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if dry.Preview.Summary.ExcludedAlreadyOnVersion != real.Preview.Summary.ExcludedAlreadyOnVersion {
		t.Fatalf("dry_run 与真实创建的 excluded_already_on_version 不一致: %d vs %d",
			dry.Preview.Summary.ExcludedAlreadyOnVersion, real.Preview.Summary.ExcludedAlreadyOnVersion)
	}
	var createdIDs []string
	for _, target := range store.targets {
		if target.RolloutID == real.Rollout.ID {
			createdIDs = append(createdIDs, target.EndpointID)
		}
	}
	sort.Strings(createdIDs)
	sort.Strings(dryIDs)
	if len(createdIDs) != len(dryIDs) {
		t.Fatalf("dry_run 选中 %d 个端点，真实创建 %d 个", len(dryIDs), len(createdIDs))
	}
	for i := range dryIDs {
		if dryIDs[i] != createdIDs[i] {
			t.Fatalf("dry_run 与真实创建端点集合不一致: %v vs %v", dryIDs, createdIDs)
		}
	}
}

func TestScopePreflightAttributesConflictsAndArtifacts(t *testing.T) {
	t.Run("conflicting_rollout", func(t *testing.T) {
		store := newFakeStore()
		store.scopeEndpoints = []inventory.Endpoint{
			{ID: "ep-busy", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		}
		store.active = map[string]string{"ep-busy": "rollout-x"}
		svc := rolloutTestService(t, store)
		result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
			TargetVersion: "0.5.0",
			Scope:         inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 100},
			Waves:         []WaveSpec{{Percent: 100}},
		})
		if err != nil {
			t.Fatalf("Preflight: %v", err)
		}
		assertIssueEndpoints(t, result, IssueConflictingRollout, "ep-busy")
	})

	t.Run("artifact_missing", func(t *testing.T) {
		store := newFakeStore()
		store.scopeEndpoints = []inventory.Endpoint{
			{ID: "ep-win", OS: "windows", Architecture: "amd64", AgentVersion: "0.4.6"},
		}
		svc := rolloutTestService(t, store)
		result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
			TargetVersion: "0.5.0",
			Scope:         inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}},
			Waves:         []WaveSpec{{Percent: 100}},
		})
		if err != nil {
			t.Fatalf("Preflight: %v", err)
		}
		assertIssueEndpoints(t, result, IssueArtifactMissing, "ep-win")
	})
}

func assertIssueEndpoints(t *testing.T, result PreflightResult, code IssueCode, want string) {
	t.Helper()
	for _, issue := range result.Issues {
		if issue.Code != code {
			continue
		}
		if len(issue.EndpointIDs) != 1 || issue.EndpointIDs[0] != want {
			t.Fatalf("%s 端点 = %v，期望 [%s]", code, issue.EndpointIDs, want)
		}
		return
	}
	t.Fatalf("缺少 %s: %+v", code, result.Issues)
}

func TestLabelsScopePreflightAttributesIssues(t *testing.T) {
	store := newFakeStore()
	store.scopeEndpoints = []inventory.Endpoint{
		{ID: "ep-ok", OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
		{ID: "ep-old", OS: "darwin", Architecture: "arm64", AgentVersion: "0.3.0"},
	}
	svc := NewService(store, func() ([]inventory.AgentRelease, error) {
		return []inventory.AgentRelease{release("0.5.0", "darwin", "arm64", "0.4.6")}, nil
	})
	result, err := svc.Preflight(context.Background(), "org-1", CreateInput{
		TargetVersion: "0.5.0",
		Scope:         inventory.RolloutScope{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}},
		Waves:         []WaveSpec{{Percent: 100}},
	})
	if err != nil {
		t.Fatalf("Preflight: %v", err)
	}
	found := false
	for _, issue := range result.Issues {
		if issue.Code != IssueBelowMinSourceVersion {
			continue
		}
		found = true
		if len(issue.EndpointIDs) != 1 || issue.EndpointIDs[0] != "ep-old" {
			t.Fatalf("below_min_source_version 端点 = %v，期望 [ep-old]", issue.EndpointIDs)
		}
	}
	if !found {
		t.Fatalf("缺少 below_min_source_version: %+v", result.Issues)
	}
	if result.Summary.TotalEndpoints != 2 {
		t.Fatalf("TotalEndpoints = %d，期望 2", result.Summary.TotalEndpoints)
	}
}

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
			if tc.name == "group" {
				// P1 组范围保留已目标版本端点并报预检问题，快照总数不变。
				if result.Summary.TotalEndpoints != 3 {
					t.Fatalf("group TotalEndpoints = %d，期望 3", result.Summary.TotalEndpoints)
				}
			} else if result.Summary.TotalEndpoints != 1 {
				t.Fatalf("%s TotalEndpoints = %d，期望 1（排除已目标版本）", tc.name, result.Summary.TotalEndpoints)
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

func TestPercentScopeReportsNoSelectedEndpoints(t *testing.T) {
	var unselected string
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("ep-unselected-%d", i)
		if !PercentSelected("0.5.0", id, 1) {
			unselected = id
			break
		}
	}
	if unselected == "" {
		t.Fatal("找不到 1% 未选中的合成端点 ID")
	}
	store := newFakeStore()
	store.scopeEndpoints = []inventory.Endpoint{
		{ID: unselected, OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"},
	}
	svc := rolloutTestService(t, store)

	// 1% 哈希全空：预检返回 no_selected_endpoints，正式创建被预检门禁拒绝。
	lowIn := CreateInput{
		TargetVersion: "0.5.0",
		Scope:         inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 1},
		Waves:         []WaveSpec{{Percent: 100}},
	}
	dryIn := lowIn
	dryIn.DryRun = true
	dry, err := svc.Create(context.Background(), "org-1", "user-1", dryIn)
	if err != nil {
		t.Fatalf("dry_run 不应返回错误: %v", err)
	}
	if !issueCodes(dry.Preview)[IssueNoSelectedEndpoints] {
		t.Fatalf("dry_run 缺少 no_selected_endpoints: %+v", dry.Preview.Issues)
	}
	if len(store.rollouts) != 0 {
		t.Fatal("dry_run 不得创建计划")
	}
	if _, err := svc.Create(context.Background(), "org-1", "user-1", lowIn); err == nil {
		t.Fatal("正式创建应因 no_selected_endpoints 返回预检错误")
	} else {
		var preflight *PreflightError
		if !errors.As(err, &preflight) || !issueCodes(PreflightResult{Issues: preflight.Issues})[IssueNoSelectedEndpoints] {
			t.Fatalf("创建错误 = %v，期望 PreflightError(no_selected_endpoints)", err)
		}
	}

	// 提高比例后同一端点可被选中，预检通过并可创建。
	highIn := lowIn
	highIn.Scope.Percent = 100
	result, err := svc.Preflight(context.Background(), "org-1", highIn)
	if err != nil {
		t.Fatalf("Preflight: %v", err)
	}
	if len(result.Issues) != 0 || result.Summary.TotalEndpoints != 1 {
		t.Fatalf("提高比例后结果 = %+v，期望无 issue 且 total=1", result)
	}
	created, err := svc.Create(context.Background(), "org-1", "user-1", highIn)
	if err != nil {
		t.Fatalf("提高比例后 Create: %v", err)
	}
	if created.Rollout.ID == "" {
		t.Fatal("提高比例后应创建计划")
	}
}

func TestScopeWithNoEligibleEndpointsReportsAlreadyOnVersion(t *testing.T) {
	for _, scope := range []inventory.RolloutScope{
		{Type: inventory.ScopeTypeLabels, Match: map[string]string{"env": "prod"}},
		{Type: inventory.ScopeTypePercent, Percent: 100},
	} {
		store := newFakeStore()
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
	}
}

func TestPercentScopeUsesScopeStoreErrors(t *testing.T) {
	store := newFakeStore()
	store.scopeErr = errors.New("boom")
	svc := rolloutTestService(t, store)
	_, err := svc.Preflight(context.Background(), "org-1", CreateInput{
		TargetVersion: "0.5.0",
		Scope:         inventory.RolloutScope{Type: inventory.ScopeTypePercent, Percent: 50},
		Waves:         []WaveSpec{{Percent: 100}},
	})
	if err == nil {
		t.Fatal("scope 存储错误必须向上传播")
	}
}
