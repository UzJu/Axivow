package agentgrpc

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/internal/inventorywire"
)

// handleAssetSnapshot writes one snapshot as a single batch: every observation,
// tombstone and dirty rollup bucket commits in one transaction. For a complete
// scan it also collects the tombstones for source keys that are no longer
// present; a partial scan never implies removal.
//
// Observations and tombstones are scoped by agent product: a complete Codex
// snapshot must not retire Claude Code's observations, even when both products
// share a source scope. Items may override the snapshot-level product; an
// empty snapshot product keeps the legacy endpoint-wide behavior for older
// agents that predate the field.
// tombstoneableScope reports whether an absent observation may be retired by a
// generally complete snapshot. MCP tool scopes require their own successful
// tools/list before they can be reconciled.
func tombstoneableScope(scope string) bool {
	return !strings.HasPrefix(scope, "mcp-tool:")
}

func (s *Server) handleAssetSnapshot(ctx context.Context, inst inventory.AgentInstallation, snap *agentv1.AssetSnapshot) error {
	if snap == nil || s.assets == nil {
		return nil
	}
	observedAt := time.Unix(0, snap.ObservedAtUnixNano)
	if snap.ObservedAtUnixNano == 0 {
		observedAt = time.Now().UTC()
	}
	snapshotProduct := strings.TrimSpace(snap.AgentProduct)
	// 按 (agent_product, source_scope) 分组收集本次出现的 key；tombstone 必须
	// 同时按产品和 scope 进行，且只在本快照 complete 时执行。
	type productScope struct{ product, scope string }
	presentByProductScope := map[productScope][]string{}
	// 即使快照没有任何 item，也要记录快照声明的产品，以便 complete 快照
	// 仍能回收该产品已消失的 scope。只有整个快照都没有产品信息时（旧 Agent）
	// 才回落到空产品；空产品会命中端点上的所有产品，绝不能用它代表一个
	// 已经在 item 上声明了产品的快照。
	products := map[string]struct{}{}
	if snapshotProduct != "" {
		products[snapshotProduct] = struct{}{}
	}
	// Static "candidate" files (for example a workspace CLAUDE.md a product
	// might load) are not installation evidence. Older Agents report them for
	// products that are not installed, which would otherwise create a phantom
	// product with only config assets. Presence for this snapshot requires at
	// least one agent/install asset that could actually be installed; a
	// not_found placeholder is absence evidence (antigravity and
	// deepseek-harness emit one per install surface), so counting it here would
	// re-admit candidates for a product the scan explicitly did not find.
	productPresent := map[string]bool{}
	if snapshotProduct != "" {
		productPresent[snapshotProduct] = false
	}
	for _, item := range snap.Items {
		product := strings.TrimSpace(item.AgentProduct)
		if product == "" {
			product = snapshotProduct
		}
		if agentInstallEvidence(item) {
			productPresent[product] = true
		}
	}
	skippedCandidates := 0
	skippedSharedWorkspace := 0
	rejected := 0
	rejectedScopes := map[string]bool{}
	markRejected := func(scope string) {
		rejected++
		if inventorywire.ValidText(scope) {
			rejectedScopes[scope] = true
		}
	}
	if !inventorywire.ValidText(snapshotProduct, snap.SourceScope) {
		markRejected("invalid_snapshot_envelope")
		if !inventorywire.ValidText(snapshotProduct) {
			snapshotProduct = ""
			clear(products)
		}
	}
	// in 收集本次快照的全部写入；收集阶段不写 store，最后一次性提交。
	in := inventory.AssetSnapshotWrite{}
	for _, item := range snap.Items {
		scope := sourceScope(item, snap.SourceScope)
		if item.SourceKey == "" || !inventorywire.ValidText(item.SourceKey, item.SourcePath,
			item.AssetId, scope, item.AgentProduct, item.Version, item.ContentHash,
			item.SourceHash, item.ProductVersion, item.AdapterVersion) {
			markRejected(scope)
			continue
		}
		product := strings.TrimSpace(item.AgentProduct)
		if product == "" {
			product = snapshotProduct
		} else if snapshotProduct != "" && product != snapshotProduct {
			// item 与快照声明的产品不一致不静默：以 item 为准并留下日志证据。
			s.logger.Warn("资产项的 agent_product 与快照不一致，按 item 处理",
				"endpoint_id", inst.EndpointID, "snapshot_agent_product", snapshotProduct,
				"item_agent_product", product, "source_key", item.SourceKey)
		}
		if !inventorywire.ValidText(product) {
			markRejected(scope)
			continue
		}
		if isRetiredAntigravitySharedWorkspaceItem(product, scope, item.SourcePath) {
			products[product] = struct{}{}
			skippedSharedWorkspace++
			continue
		}
		products[product] = struct{}{}
		metadata := map[string]any{}
		if item.Metadata != nil {
			metadata = item.Metadata.AsMap()
		}
		if _, err := inventorywire.MetadataJSON(metadata); err != nil {
			markRejected(scope)
			continue
		}
		// Preserve the adapter envelope so the console can associate components
		// with their AI product without guessing from names or filesystem paths.
		if product != "" {
			metadata["agent_product"] = product
		}
		if item.ProductVersion != "" {
			metadata["product_version"] = item.ProductVersion
		}
		if item.AdapterVersion != "" {
			metadata["adapter_version"] = item.AdapterVersion
		}
		if candidate, _ := metadata["candidate"].(bool); candidate {
			if loaded, _ := metadata["loaded"].(bool); !loaded && !productPresent[product] {
				skippedCandidates++
				continue
			}
		}
		assetType := mapAssetType(item.AssetType)
		if assetType == inventory.AssetTypeAgent {
			delete(metadata, "install_observed_at")
			if item.ObservedAtUnixNano > 0 {
				metadata["install_observed_at"] = time.Unix(0, item.ObservedAtUnixNano).UTC().Format(time.RFC3339Nano)
			}
		}
		if assetType == inventory.AssetTypeUnknown {
			// Never silently relabel an enum this build does not know as an
			// agent asset; keep the raw numeric value as evidence instead.
			metadata["reported_asset_type"] = item.AssetType.String()
		}
		asset := inventory.Asset{
			ID:           item.AssetId,
			AssetType:    assetType,
			Name:         assetDisplayName(item, metadata, product),
			AgentProduct: product,
			Observed:     true,
			CreatedAt:    observedAt,
			UpdatedAt:    observedAt,
		}
		contentHash := strings.TrimSpace(item.ContentHash)
		sourceHash := strings.TrimSpace(item.SourceHash)
		versionText := strings.TrimSpace(item.Version)
		// Config-derived assets have no content hash; a source artifact hash is
		// their version identity (a config change creates a new version row).
		// The hash comes from the Agent and may be arbitrarily short, so the
		// prefix is only ever taken when it exists.
		if versionText == "" && asset.AssetType == inventory.AssetTypeMCPTool && contentHash != "" {
			versionText = hashPrefix(contentHash)
		}
		if versionText == "" && sourceHash != "" {
			versionText = hashPrefix(sourceHash)
		}
		state := mapContentState(item.ContentState)
		if contentHash == "" && state == "" {
			state = "not_applicable"
		}
		// An MCP tool description is collected as a hash only, never as an
		// uploadable content asset.
		if asset.AssetType == inventory.AssetTypeMCPTool && state == "" {
			state = "not_applicable"
		}
		version := inventory.AssetVersion{
			AssetID:      item.AssetId,
			Version:      versionText,
			ContentHash:  contentHash,
			SourceHash:   sourceHash,
			ContentState: state,
			ByteSize:     0,
		}
		obs := inventory.EndpointAssetObservation{
			EndpointID:      inst.EndpointID,
			AssetID:         item.AssetId,
			AgentProduct:    product,
			SourceScope:     sourceScope(item, snap.SourceScope),
			SourceKey:       item.SourceKey,
			SourcePath:      item.SourcePath,
			PermissionState: mapPermissionState(item.PermissionState),
			State:           "observed",
			Metadata:        metadata,
		}
		in.Observations = append(in.Observations, inventory.AssetSnapshotObservation{
			Asset:       asset,
			Version:     version,
			Observation: obs,
		})
		presentByProductScope[productScope{product, scope}] = append(presentByProductScope[productScope{product, scope}], item.SourceKey)
	}
	if skippedCandidates > 0 {
		s.logger.Info("跳过未安装产品的候选资产",
			"endpoint_id", inst.EndpointID, "count", skippedCandidates)
	}
	if skippedSharedWorkspace > 0 {
		s.logger.Info("跳过共享工作区目录的 antigravity 资产",
			"endpoint_id", inst.EndpointID, "count", skippedSharedWorkspace)
	}
	// 旧 Agent 完全不报送产品信息：回落到空产品，保留其整端点回收语义。
	if len(products) == 0 {
		products[""] = struct{}{}
	}
	// 产品集合来自 map（天然去重），排序后写入，让脏桶标记顺序稳定。
	in.Products = make([]string, 0, len(products))
	for product := range products {
		in.Products = append(in.Products, product)
	}
	sort.Strings(in.Products)
	// A successful tools/list is complete for its own server. Even an empty
	// list retires earlier tools from that server alone. A failed probe and
	// passive tool.describe observations never retire a tool.
	if snapshotProduct != "" {
		for _, scope := range snap.Scopes {
			if !scope.GetComplete() || scope.GetOutcome() != agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE ||
				scope.GetKind() != "mcp_tool" || !strings.HasPrefix(scope.GetScopeKey(), "mcp-tool:listed:") {
				continue
			}
			key := scope.GetScopeKey()
			keys := append([]string{}, presentByProductScope[productScope{snapshotProduct, key}]...)
			in.Tombstones = append(in.Tombstones, inventory.AssetSnapshotTombstone{
				AgentProduct:      snapshotProduct,
				SourceScope:       key,
				PresentSourceKeys: keys,
			})
		}
	}
	for _, scope := range snap.Scopes {
		if !inventorywire.ValidText(scope.GetScopeKey(), scope.GetKind(), scope.GetPath(), scope.GetReason()) {
			markRejected(scope.GetScopeKey())
		}
	}
	if rejected > 0 {
		s.logger.Warn("asset snapshot partially accepted", "endpoint_id", inst.EndpointID, "rejected_entries", rejected)
	}
	complete := snap.Complete && rejected == 0
	if complete {
		for group, keys := range presentByProductScope {
			if !tombstoneableScope(group.scope) {
				continue
			}
			in.Tombstones = append(in.Tombstones, inventory.AssetSnapshotTombstone{
				AgentProduct:      group.product,
				SourceScope:       group.scope,
				PresentSourceKeys: keys,
			})
		}
		// A complete snapshot must also retire scopes that disappeared
		// entirely. Upserts and the per-scope tombstones above only know the
		// scopes reported in this snapshot, so a scope that is no longer
		// reported at all (for example /Users/Shared becoming unreadable or
		// being removed) would keep its old observations forever.
		//
		// Scopes are read per product so the snapshot only retires its own
		// product's observations. The empty product keeps the legacy
		// endpoint-wide behavior for agents that predate agent_product.
		for product := range products {
			observedScopes, err := s.assets.ObservedScopes(ctx, inst.OrganizationID, inst.EndpointID, product)
			if err != nil {
				return err
			}
			for _, scope := range observedScopes {
				if _, present := presentByProductScope[productScope{product, scope}]; present {
					continue
				}
				if !tombstoneableScope(scope) {
					continue
				}
				// Pass an empty (non-nil) key slice so the SQL predicate
				// ANY('{}') matches no key and every observation in the vanished
				// scope is marked removed. A nil slice would also match nothing in
				// practice, but the explicit empty slice states the intent.
				in.Tombstones = append(in.Tombstones, inventory.AssetSnapshotTombstone{
					AgentProduct:      product,
					SourceScope:       scope,
					PresentSourceKeys: []string{},
				})
			}
		}
	}
	// 观测、墓碑与脏桶在同一事务内提交：任一项失败整批回滚，Connect 记录后
	// 结束流，Agent 重连时重放整个快照。
	if err := s.assets.ApplyAssetSnapshot(ctx, inst.OrganizationID, inst.EndpointID, in); err != nil {
		// 整批回滚后 Agent 会重连重放；必须留下服务端证据，否则失败对运维不可见。
		if s.logger != nil {
			s.logger.Error("资产快照写入失败，整批回滚",
				"endpoint_id", inst.EndpointID,
				"agent_product", snap.GetAgentProduct(),
				"items", len(in.Observations),
				"tombstones", len(in.Tombstones),
				"error", err)
		}
		return fmt.Errorf("写入资产快照: %w", err)
	}
	if store, ok := s.assets.(inventory.DiscoveryScopeStore); ok && snapshotProduct != "" {
		scopes := make([]inventory.DiscoveryScope, 0, len(snap.Scopes))
		for _, scope := range snap.Scopes {
			if scope.GetScopeKey() == "" || !inventorywire.ValidText(scope.GetScopeKey(), scope.GetKind(), scope.GetPath(), scope.GetReason()) {
				continue
			}
			scopes = append(scopes, inventory.DiscoveryScope{
				AgentProduct: snapshotProduct,
				ScopeKey:     scope.GetScopeKey(),
				Kind:         scope.GetKind(),
				Path:         scope.GetPath(),
				Complete:     scope.GetComplete() && !rejectedScopes[scope.GetScopeKey()],
				Outcome:      scopeOutcomeDomain(scope.GetOutcome()),
				AssetCount:   scope.GetAssetCount(),
				Reason:       scope.GetReason(),
			})
			if rejectedScopes[scope.GetScopeKey()] {
				scopes[len(scopes)-1].Reason = "invalid_asset_text"
				delete(rejectedScopes, scope.GetScopeKey())
			}
		}
		for scope := range rejectedScopes {
			scopes = append(scopes, inventory.DiscoveryScope{
				AgentProduct: snapshotProduct, ScopeKey: scope, Kind: "inventory", Reason: "invalid_asset_text",
			})
		}
		// A complete scan retires scopes that were not reported at all.
		if len(scopes) > 0 || complete {
			if err := store.ReplaceDiscoveryScopes(ctx, inst.OrganizationID, inst.EndpointID, snapshotProduct, scopes, complete); err != nil {
				return err
			}
		}
	}
	return nil
}

// assetDisplayName prefers the scrubbed human-readable evidence (name, plugin
// name) over the internal source key. Agent assets fall back to the product's
// display name instead of hardcoding one vendor.
func assetDisplayName(item *agentv1.AssetItem, meta map[string]any, agentProduct string) string {
	if v, ok := meta["name"].(string); ok && v != "" {
		return v
	}
	if v, ok := meta["plugin"].(string); ok && v != "" {
		return v
	}
	switch item.AssetType {
	case agentv1.AssetType_ASSET_TYPE_AGENT:
		if v := productDisplayName(agentProduct); v != "" {
			return v
		}
	case agentv1.AssetType_ASSET_TYPE_HOOK:
		if v, ok := meta["event"].(string); ok && v != "" {
			return "Hook: " + v
		}
	case agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT:
		if v, ok := meta["env_var"].(string); ok && v != "" {
			return v
		}
		// A model declaration carries the model id but no name; use it instead
		// of the internal source key (for example "codex:model").
		if v, ok := meta["model"].(string); ok && v != "" {
			return v
		}
	case agentv1.AssetType_ASSET_TYPE_MCP_TOOL:
		// Tools are identified by server and tool name, not by an opaque
		// source key; fall back to whichever half is present.
		server, _ := meta["server"].(string)
		tool, _ := meta["tool"].(string)
		switch {
		case server != "" && tool != "":
			return server + "/" + tool
		case tool != "":
			return tool
		case server != "":
			return server
		}
	}
	return item.SourceKey
}

// productDisplayName maps known AI product IDs to console display names.
// Unknown or empty products return "", so callers fall back to the source key.
func productDisplayName(agentProduct string) string {
	switch strings.ToLower(strings.TrimSpace(agentProduct)) {
	case "claude-code":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "openclaw":
		return "OpenClaw"
	case "qoder":
		return "Qoder CLI"
	case "qoder-cn":
		return "Qoder CLI（国内版）"
	case "deepseek-harness":
		return "DeepSeek Harness"
	default:
		return ""
	}
}

func sourceScope(item *agentv1.AssetItem, snapshotScope string) string {
	if item.SourceScope != "" {
		return item.SourceScope
	}
	if snapshotScope != "" {
		return snapshotScope
	}
	return "unknown"
}

func mapAssetType(t agentv1.AssetType) inventory.AssetType {
	switch t {
	case agentv1.AssetType_ASSET_TYPE_UNSPECIFIED:
		// Legacy Agents predate the enum and send zero for their agent asset.
		return inventory.AssetTypeAgent
	case agentv1.AssetType_ASSET_TYPE_AGENT:
		return inventory.AssetTypeAgent
	case agentv1.AssetType_ASSET_TYPE_SKILL:
		return inventory.AssetTypeSkill
	case agentv1.AssetType_ASSET_TYPE_MCP_SERVER:
		return inventory.AssetTypeMCPServer
	case agentv1.AssetType_ASSET_TYPE_MCP_TOOL:
		return inventory.AssetTypeMCPTool
	case agentv1.AssetType_ASSET_TYPE_PLUGIN:
		return inventory.AssetTypePlugin
	case agentv1.AssetType_ASSET_TYPE_PROMPT:
		return inventory.AssetTypePrompt
	case agentv1.AssetType_ASSET_TYPE_MODEL_ENDPOINT:
		return inventory.AssetTypeModelEndpoint
	case agentv1.AssetType_ASSET_TYPE_HOOK:
		return inventory.AssetTypeHook
	case agentv1.AssetType_ASSET_TYPE_WORKSPACE:
		return inventory.AssetTypeWorkspace
	default:
		return inventory.AssetTypeUnknown
	}
}

// hashPrefix returns a short, human-readable version label for a hash without
// assuming any minimum length.
func hashPrefix(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}

func mapContentState(s agentv1.AssetContentState) string {
	switch s {
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_PENDING_UPLOAD:
		return "pending_upload"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_UPLOADED:
		return "uploaded"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNING:
		return "scanning"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_SCANNED:
		return "scanned"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_FAILED:
		return "failed"
	case agentv1.AssetContentState_ASSET_CONTENT_STATE_TOO_LARGE:
		return "too_large"
	default:
		return ""
	}
}

func mapPermissionState(s agentv1.PermissionState) string {
	switch s {
	case agentv1.PermissionState_PERMISSION_STATE_PERMISSION_DENIED:
		return "permission_denied"
	case agentv1.PermissionState_PERMISSION_STATE_NOT_FOUND:
		return "not_found"
	case agentv1.PermissionState_PERMISSION_STATE_UNSUPPORTED:
		return "unsupported"
	default:
		return "observed"
	}
}

// agentInstallEvidence reports whether an Agent item is evidence that the
// product could be installed. It mirrors the product view's evidence rule
// (postgres productFilterWhere): observed and unreadable installs count, while
// a not_found placeholder means the scan checked the surface and found nothing.
// unsupported stays evidence because the platform could not check, not because
// the product was ruled out.
func agentInstallEvidence(item *agentv1.AssetItem) bool {
	if mapAssetType(item.AssetType) != inventory.AssetTypeAgent {
		return false
	}
	return mapPermissionState(item.PermissionState) != "not_found"
}

// scopeOutcomeDomain maps the agent-reported scope outcome into the inventory
// domain string. UNSPECIFIED and unknown values map to the empty string so
// consumers fall back to the legacy "complete" interpretation instead of
// treating an unrecognized enum as a coverage gap.
func scopeOutcomeDomain(outcome agentv1.ScanScopeOutcome) string {
	switch outcome {
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_COMPLETE:
		return "complete"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_PARTIAL:
		return "partial"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_UNSUPPORTED:
		return "unsupported"
	case agentv1.ScanScopeOutcome_SCAN_SCOPE_OUTCOME_NOT_APPLICABLE:
		return "not_applicable"
	default:
		return ""
	}
}
