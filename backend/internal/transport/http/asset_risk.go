package httptransport

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/UzJu/Axivow/backend/internal/identity"
	"github.com/UzJu/Axivow/backend/internal/inventory"
)

const (
	maxRiskSummaryAssetIDs   = 200
	runtimeSourceUnavailable = "runtime_source_unavailable"
)

var (
	errInvalidAssetIDs   = errors.New("资产 ID 列表为空或包含非法值")
	errTooManyAssetIDs   = errors.New("资产 ID 数量超过上限")
	errInvalidRiskSource = errors.New("风险来源参数非法")
	// errAssetRiskStoreUnavailable is a capability gap, not a query failure.
	errAssetRiskStoreUnavailable = errors.New("资产风险汇总暂不可用")
)

// riskSourceOrder is the canonical order used when sources is omitted.
var riskSourceOrder = []inventory.RiskSource{
	inventory.RiskSourceSkillFindings,
	inventory.RiskSourceMCPConfig,
	inventory.RiskSourceRuntimeAlerts,
	inventory.RiskSourceSensitive,
}

// handleAssetRiskSummary serves GET /api/v1/assets/risk-summary. The route
// already enforces assets:read; this handler additionally filters each source
// that needs findings:read or runtime:read and reports it as unauthorized
// instead of returning a misleading "none".
func (s *server) handleAssetRiskSummary(w http.ResponseWriter, r *http.Request) {
	assetIDs, err := parseAssetIDList(r.URL.Query().Get("asset_ids"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_asset_ids", err.Error())
		return
	}
	requested, err := parseRiskSourceList(r.URL.Query().Get("sources"), r.URL.Query().Has("sources"))
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_sources", err.Error())
		return
	}
	p, _ := principalFrom(r.Context())
	items, unauthorized, err := s.assetRiskSummariesFor(r.Context(), p, requested, assetIDs)
	switch {
	case errors.Is(err, errAssetRiskStoreUnavailable):
		writeError(w, r, http.StatusNotImplemented, "not_implemented", err.Error())
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询资产风险汇总失败")
		return
	}
	writeJSON(w, http.StatusOK, inventory.AssetRiskSummaryList{
		Items:               items,
		Summary:             summarizeAssetRisks(items),
		UnauthorizedSources: append([]inventory.RiskSource{}, unauthorized...),
	})
}

// assetRiskSummariesFor loads and finalizes permission-filtered risk summaries
// for the given assets. It chunks IDs to the contract limit so the console list
// can pass every risk-bearing asset on a page in one call chain.
func (s *server) assetRiskSummariesFor(ctx context.Context, p principal, requested []inventory.RiskSource, assetIDs []string) ([]inventory.AssetRiskSummary, []inventory.RiskSource, error) {
	store, ok := s.assets.(inventory.AssetRiskStore)
	if !ok {
		return nil, nil, errAssetRiskStoreUnavailable
	}
	authorized, unauthorized := filterAuthorizedRiskSources(p, requested)
	authorizedSet := make(map[inventory.RiskSource]bool, len(authorized))
	for _, source := range authorized {
		authorizedSet[source] = true
	}
	requestedSet := make(map[inventory.RiskSource]bool, len(requested))
	for _, source := range requested {
		requestedSet[source] = true
	}
	inferredStore, hasInferred := s.assets.(inventory.InferredAssetRiskStore)

	out := make([]inventory.AssetRiskSummary, 0, len(assetIDs))
	for start := 0; start < len(assetIDs); start += maxRiskSummaryAssetIDs {
		end := min(start+maxRiskSummaryAssetIDs, len(assetIDs))
		chunk := assetIDs[start:end]
		items, err := store.ListAssetRiskSummaries(ctx, p.User.OrganizationID, chunk)
		if err != nil {
			return nil, nil, err
		}
		var inferred map[string][]inventory.AssetRiskSourceSummary
		if hasInferred && hasRuntimeRiskSource(authorized) {
			inferred, err = inferredStore.ListInferredAssetRisks(ctx, p.User.OrganizationID, chunk)
			if err != nil {
				return nil, nil, err
			}
		}
		for _, item := range items {
			item.Sources = filterRiskSources(item.Sources, authorizedSet)
			item.UnauthorizedSources = append([]inventory.RiskSource{}, unauthorized...)
			if item.Limitations == nil {
				item.Limitations = []string{}
			}
			if item.Sources == nil {
				item.Sources = []inventory.AssetRiskSourceSummary{}
			}
			if hasInferred {
				for _, source := range inferred[item.AssetID] {
					if requestedSet[source.Source] && authorizedSet[source.Source] {
						item.Sources = append(item.Sources, normalizeRiskSource(source))
					}
				}
			} else {
				for _, source := range authorized {
					if isRuntimeRiskSource(source) {
						item.Sources = append(item.Sources, runtimeUnavailableRiskSource(source))
					}
				}
			}
			finalizeAssetRisk(&item, authorized)
			out = append(out, item)
		}
	}
	return out, unauthorized, nil
}

// parseAssetIDList parses the comma-separated asset_ids query parameter:
// empty entries are dropped, duplicates collapse to the first occurrence and
// the list is capped at 200. A token with embedded whitespace or an oversized
// value is rejected rather than sent to the database.
func parseAssetIDList(raw string) ([]string, error) {
	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		id := strings.TrimSpace(part)
		if id == "" {
			continue
		}
		if len(id) > 128 || strings.IndexFunc(id, unicode.IsSpace) >= 0 || !validAssetIDToken(id) {
			return nil, errInvalidAssetIDs
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil, errInvalidAssetIDs
	}
	if len(out) > maxRiskSummaryAssetIDs {
		return nil, errTooManyAssetIDs
	}
	return out, nil
}

// validAssetIDToken accepts the two forms PostgreSQL stores: a bare 32-hex
// UUID (the form Agent-derived asset IDs use) and the canonical hyphenated
// form. It rejects other strings before they reach a ::uuid[] cast, which
// would otherwise turn a client mistake into a 500.
func validAssetIDToken(id string) bool {
	compact := id
	if strings.ContainsRune(id, '-') {
		if len(id) != 36 ||
			id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' {
			return false
		}
		compact = id[:8] + id[9:13] + id[14:18] + id[19:23] + id[24:]
	}
	if len(compact) != 32 {
		return false
	}
	for i := 0; i < len(compact); i++ {
		c := compact[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// parseRiskSourceList parses the optional sources query parameter. Absent or
// empty means every source; an unknown value is a client error.
func parseRiskSourceList(raw string, present bool) ([]inventory.RiskSource, error) {
	if !present || strings.TrimSpace(raw) == "" {
		return append([]inventory.RiskSource{}, riskSourceOrder...), nil
	}
	seen := make(map[inventory.RiskSource]bool)
	out := make([]inventory.RiskSource, 0, len(riskSourceOrder))
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		source := inventory.RiskSource(name)
		switch source {
		case inventory.RiskSourceSkillFindings, inventory.RiskSourceMCPConfig,
			inventory.RiskSourceRuntimeAlerts, inventory.RiskSourceSensitive:
		default:
			return nil, errInvalidRiskSource
		}
		if seen[source] {
			continue
		}
		seen[source] = true
		out = append(out, source)
	}
	if len(out) == 0 {
		return nil, errInvalidRiskSource
	}
	return out, nil
}

// filterAuthorizedRiskSources splits the requested sources by permission.
// mcp_config only needs assets:read, which the route already enforced.
func filterAuthorizedRiskSources(p principal, requested []inventory.RiskSource) ([]inventory.RiskSource, []inventory.RiskSource) {
	authorized := make([]inventory.RiskSource, 0, len(requested))
	unauthorized := make([]inventory.RiskSource, 0)
	for _, source := range requested {
		allowed := true
		switch source {
		case inventory.RiskSourceSkillFindings:
			allowed = p.hasPermission(identity.PermFindingsRead)
		case inventory.RiskSourceRuntimeAlerts, inventory.RiskSourceSensitive:
			allowed = p.hasPermission(identity.PermRuntimeRead)
		}
		if allowed {
			authorized = append(authorized, source)
		} else {
			unauthorized = append(unauthorized, source)
		}
	}
	return authorized, unauthorized
}

func filterRiskSources(sources []inventory.AssetRiskSourceSummary, authorized map[inventory.RiskSource]bool) []inventory.AssetRiskSourceSummary {
	out := make([]inventory.AssetRiskSourceSummary, 0, len(sources))
	for _, source := range sources {
		if authorized[source.Source] {
			out = append(out, normalizeRiskSource(source))
		}
	}
	return out
}

// normalizeRiskSource keeps the JSON arrays non-null and makes sure a source
// always carries a concrete risk level.
func normalizeRiskSource(source inventory.AssetRiskSourceSummary) inventory.AssetRiskSourceSummary {
	if source.RiskLevel == "" {
		source.RiskLevel = inventory.RiskLevelUnknown
	}
	if source.Limitations == nil {
		source.Limitations = []string{}
	}
	return source
}

func runtimeUnavailableRiskSource(source inventory.RiskSource) inventory.AssetRiskSourceSummary {
	return inventory.AssetRiskSourceSummary{
		Source:          source,
		RiskLevel:       inventory.RiskLevelUnknown,
		AssessmentState: inventory.AssessmentStateUnknown,
		LinkBasis:       inventory.RiskLinkNone,
		Inferred:        true,
		Limitations:     []string{runtimeSourceUnavailable},
	}
}

func isRuntimeRiskSource(source inventory.RiskSource) bool {
	return source == inventory.RiskSourceRuntimeAlerts || source == inventory.RiskSourceSensitive
}

func hasRuntimeRiskSource(sources []inventory.RiskSource) bool {
	for _, source := range sources {
		if isRuntimeRiskSource(source) {
			return true
		}
	}
	return false
}

// finalizeAssetRisk derives risk_state and risk_level from the authorized,
// written source entries. Counts are never added across sources: the asset
// level is the maximum level, and no conclusion is labelled none.
func finalizeAssetRisk(item *inventory.AssetRiskSummary, authorized []inventory.RiskSource) {
	if len(authorized) == 0 {
		item.RiskState = inventory.RiskStateNotAuthorized
		item.RiskLevel = inventory.RiskLevelUnknown
		return
	}
	levels := make([]inventory.RiskLevel, 0, len(item.Sources))
	concluded := false
	incomplete := false
	for _, source := range item.Sources {
		levels = append(levels, source.RiskLevel)
		if source.RiskLevel != "" && source.RiskLevel != inventory.RiskLevelUnknown {
			concluded = true
			continue
		}
		if source.AssessmentState != inventory.AssessmentStateNotRun || hasRiskLimitation(source, runtimeSourceUnavailable) {
			incomplete = true
		}
	}
	switch {
	case concluded:
		item.RiskState = inventory.RiskStateAssessed
		item.RiskLevel = inventory.MaxRiskLevel(levels...)
	case incomplete:
		item.RiskState = inventory.RiskStateUnknown
		item.RiskLevel = inventory.RiskLevelUnknown
	case len(item.Sources) > 0:
		item.RiskState = inventory.RiskStateNotAssessed
		item.RiskLevel = inventory.RiskLevelUnknown
	default:
		item.RiskState = inventory.RiskStateUnknown
		item.RiskLevel = inventory.RiskLevelUnknown
	}
}

func hasRiskLimitation(source inventory.AssetRiskSourceSummary, limitation string) bool {
	for _, value := range source.Limitations {
		if value == limitation {
			return true
		}
	}
	return false
}

// summarizeAssetRisks counts mutually exclusive asset states. by_severity
// counts each asset once at its highest level; source counts are not summed.
func summarizeAssetRisks(items []inventory.AssetRiskSummary) inventory.AssetRiskTotals {
	totals := inventory.AssetRiskTotals{AssetsTotal: len(items)}
	for _, item := range items {
		switch item.RiskState {
		case inventory.RiskStateAssessed:
			switch item.RiskLevel {
			case inventory.RiskLevelNone:
				totals.AssetsAssessedNone++
			case inventory.RiskLevelUnknown, "":
			default:
				totals.AssetsWithRisk++
				totals.BySeverity.Add(string(item.RiskLevel))
			}
		case inventory.RiskStateNotAssessed:
			totals.AssetsNotAssessed++
		case inventory.RiskStateUnknown:
			totals.AssetsUnknown++
		}
	}
	return totals
}
