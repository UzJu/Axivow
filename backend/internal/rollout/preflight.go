package rollout

import (
	"fmt"
	"sort"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// IssueCode 是预检失败的稳定错误码；REST 层直接透出，不得改写。
type IssueCode string

const (
	IssueArtifactMissing        IssueCode = "artifact_missing"
	IssueBelowMinSourceVersion  IssueCode = "below_min_source_version"
	IssueAlreadyOnVersion       IssueCode = "already_on_version"
	IssueNoSelectedEndpoints    IssueCode = "no_selected_endpoints"
	IssueConflictingRollout     IssueCode = "conflicting_rollout"
	IssueReleaseIndexInvalid    IssueCode = "release_index_invalid"
	IssueRollbackVersionMissing IssueCode = "rollback_version_missing"
)

// Issue is one preflight failure. EndpointIDs is empty for plan-wide issues.
type Issue struct {
	Code        IssueCode `json:"code"`
	Message     string    `json:"message"`
	EndpointIDs []string  `json:"endpoint_ids,omitempty"`
}

type PreflightInput struct {
	TargetVersion   string
	RollbackVersion string
	// Rollback 标记反向计划：目标版本按设计低于端点当前版本，端点已在目标
	// 或更高版本不是问题（已在回滚版本的端点已由回滚查询排除）。
	Rollback bool
	Releases []inventory.AgentRelease
	// Endpoints 是创建时快照。
	Endpoints []inventory.Endpoint
	// ActiveTargets maps endpoint ID to the rollout that currently owns a
	// non-terminal target for it.
	ActiveTargets map[string]string
}

type PreflightPreview struct {
	TotalEndpoints int            `json:"total_endpoints"`
	ByOSArch       map[string]int `json:"by_os_arch"`
	ByFromVersion  map[string]int `json:"by_from_version"`
	// ExcludedAlreadyOnVersion 是范围内因当前版本已不低于目标版本而被排除的
	// 端点数（所有 scope 都统计；回滚计划为 0）。dry-run 与正式创建使用同一值。
	ExcludedAlreadyOnVersion int `json:"excluded_already_on_version"`
}

// PreflightResult 是预检输出。Waves 由 Service.Preflight 填充；纯函数
// EvaluatePreflight 只填充 Issues 与 Summary。
type PreflightResult struct {
	Issues  []Issue          `json:"issues"`
	Summary PreflightPreview `json:"summary"`
	Waves   []PlannedWave    `json:"waves,omitempty"`
}

// EvaluatePreflight 是无副作用的规则引擎：制品覆盖、最低来源版本、版本冲突、
// 计划冲突和回滚制品存在性。创建计划时预检即门禁；端点侧 min_source_version
// 校验是第二道防线，不替代本函数。
func EvaluatePreflight(in PreflightInput) PreflightResult {
	preview := PreflightPreview{ByOSArch: map[string]int{}, ByFromVersion: map[string]int{}}
	preview.TotalEndpoints = len(in.Endpoints)
	for _, ep := range in.Endpoints {
		preview.ByOSArch[ep.OS+"/"+ep.Architecture]++
		preview.ByFromVersion[ep.AgentVersion]++
	}
	result := PreflightResult{Summary: preview}

	if strings.TrimSpace(in.TargetVersion) == "" {
		result.Issues = append(result.Issues, Issue{
			Code: IssueReleaseIndexInvalid, Message: "target_version 为空",
		})
		return result
	}

	hasTarget := false
	for _, rel := range in.Releases {
		if rel.Version == in.TargetVersion {
			hasTarget = true
			break
		}
	}
	if !hasTarget {
		result.Issues = append(result.Issues, Issue{
			Code:    IssueReleaseIndexInvalid,
			Message: fmt.Sprintf("发布索引中没有目标版本 %s", in.TargetVersion),
		})
		return result
	}

	missing := map[string][]string{}
	for _, ep := range in.Endpoints {
		if _, ok := inventory.FindRelease(in.Releases, in.TargetVersion, ep.OS, ep.Architecture); !ok {
			platform := ep.OS + "/" + ep.Architecture
			missing[platform] = append(missing[platform], ep.ID)
		}
	}
	if len(missing) > 0 {
		platforms := make([]string, 0, len(missing))
		var endpointIDs []string
		for platform, ids := range missing {
			platforms = append(platforms, platform)
			endpointIDs = append(endpointIDs, ids...)
		}
		sort.Strings(platforms)
		sort.Strings(endpointIDs)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueArtifactMissing,
			Message:     fmt.Sprintf("目标版本 %s 缺少以下平台制品: %s", in.TargetVersion, strings.Join(platforms, ", ")),
			EndpointIDs: endpointIDs,
		})
	}

	if in.RollbackVersion != "" {
		var rollbackMissing []string
		seenPlatform := map[string]bool{}
		for _, ep := range in.Endpoints {
			platform := ep.OS + "/" + ep.Architecture
			if seenPlatform[platform] {
				continue
			}
			seenPlatform[platform] = true
			if _, ok := inventory.FindRelease(in.Releases, in.RollbackVersion, ep.OS, ep.Architecture); !ok {
				rollbackMissing = append(rollbackMissing, platform)
			}
		}
		if len(rollbackMissing) > 0 {
			sort.Strings(rollbackMissing)
			result.Issues = append(result.Issues, Issue{
				Code: IssueRollbackVersionMissing,
				Message: fmt.Sprintf("回滚版本 %s 缺少以下平台制品: %s",
					in.RollbackVersion, strings.Join(rollbackMissing, ", ")),
			})
		}
	}

	minSource := inventory.MinSourceVersionFor(in.Releases, in.TargetVersion)
	var belowMin, alreadyOn, conflicting []string
	for _, ep := range in.Endpoints {
		if _, ok := inventory.FindRelease(in.Releases, in.TargetVersion, ep.OS, ep.Architecture); !ok {
			continue // 已计入 artifact_missing，不重复报
		}
		// 回滚计划的目标版本按设计低于当前版本：此时不报 already_on_version，
		// 但仍要检查端点是否已属于另一个非终态计划（例如重复回滚）。
		atOrAboveTarget := CompareVersions(ep.AgentVersion, in.TargetVersion) >= 0
		if atOrAboveTarget && !in.Rollback {
			alreadyOn = append(alreadyOn, ep.ID)
			continue
		}
		if !atOrAboveTarget && minSource != "" &&
			(ep.AgentVersion == "" || CompareVersions(ep.AgentVersion, minSource) < 0) {
			belowMin = append(belowMin, ep.ID)
		}
		if _, ok := in.ActiveTargets[ep.ID]; ok {
			conflicting = append(conflicting, ep.ID)
		}
	}
	if len(belowMin) > 0 {
		sort.Strings(belowMin)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueBelowMinSourceVersion,
			Message:     fmt.Sprintf("端点版本低于 %s 要求的最低来源版本 %s，需要中间版本", in.TargetVersion, minSource),
			EndpointIDs: belowMin,
		})
	}
	if len(alreadyOn) > 0 {
		sort.Strings(alreadyOn)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueAlreadyOnVersion,
			Message:     fmt.Sprintf("端点版本已不低于目标版本 %s，普通升级不允许降级", in.TargetVersion),
			EndpointIDs: alreadyOn,
		})
	}
	if len(conflicting) > 0 {
		sort.Strings(conflicting)
		result.Issues = append(result.Issues, Issue{
			Code:        IssueConflictingRollout,
			Message:     "端点已属于另一个非终态升级计划",
			EndpointIDs: conflicting,
		})
	}
	return result
}
