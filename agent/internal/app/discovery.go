package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"google.golang.org/protobuf/types/known/structpb"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/inventory"
	"github.com/UzJu/Axivow/agent/internal/transport"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// discoveryLoop scans Claude Code assets and uploads snapshots.
func (a *App) discoveryLoop(ctx context.Context, client *transport.Client) {
	a.runDiscovery(client)
	ticker := time.NewTicker(time.Duration(a.config.Runtime.DiscoveryIntervalSeconds) * time.Second)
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

// discoveryHomes returns the daemon's own home plus every user home matched by
// discovery.user_homes_glob. The machine service runs as root/SYSTEM, so it
// must enumerate user homes explicitly; it never guesses from cwd. Shared,
// Guest, hidden and non-directory entries are skipped so a glob such as
// /Users/* only yields real per-user homes.
func (a *App) discoveryHomes() []string {
	seen := map[string]bool{}
	var homes []string
	add := func(dir string) {
		if dir == "" || seen[dir] || !isScannableHomeDir(dir) {
			return
		}
		seen[dir] = true
		homes = append(homes, dir)
	}
	if home, err := os.UserHomeDir(); err == nil {
		add(home)
	}
	if glob := a.config.Discovery.UserHomesGlob; glob != "" {
		matches, err := filepath.Glob(glob)
		if err != nil {
			a.logger.Warn("discovery.user_homes_glob 无效", "glob", glob, "error", err)
		}
		for _, m := range matches {
			add(m)
		}
	}
	sort.Strings(homes)
	return homes
}

// scannableHomeName reports whether a directory basename names a real per-user
// home. Shared/Guest pseudo-homes (macOS), hidden entries and relative or root
// names are not scannable homes.
func scannableHomeName(base string) bool {
	if base == "" || base == "." || base == ".." || base == string(filepath.Separator) {
		return false
	}
	if strings.HasPrefix(base, ".") {
		return false
	}
	if strings.EqualFold(base, "Shared") || strings.EqualFold(base, "Guest") {
		return false
	}
	return true
}

// isScannableHomeDir combines the name rule with an existence/directory check.
func isScannableHomeDir(dir string) bool {
	if !scannableHomeName(filepath.Base(filepath.Clean(dir))) {
		return false
	}
	info, err := os.Stat(dir)
	return err == nil && info.IsDir()
}

// discoverySnapshots builds one snapshot per registered product, scanning every
// home. Completion is tracked per product, and both asset IDs and dedupe keys
// carry the product so shared directories never merge across products.
func (a *App) discoverySnapshots(homes []string) []inventory.Snapshot {
	now := time.Now().UTC()
	snapshots := make([]inventory.Snapshot, 0, len(a.adapterList()))
	for _, agentAdapter := range a.adapterList() {
		product := agentAdapter.Descriptor().ID
		snap := inventory.Snapshot{
			ScanID:       string(product) + "-" + now.Format("20060102T150405"),
			SourceScope:  string(product),
			AgentProduct: string(product),
			Complete:     true,
			ObservedAt:   now,
		}
		for _, home := range homes {
			found := agentAdapter.Discover(context.Background(), home, a.config.Discovery.WorkspaceRoots)
			if !found.Complete {
				snap.Complete = false
			}
			snap.Assets = append(snap.Assets, found.Assets...)
		}
		for i := range snap.Assets {
			if snap.Assets[i].AgentProduct == "" {
				snap.Assets[i].AgentProduct = string(product)
			}
		}
		snap.Assets = dedupeAssetIDs(snap.Assets)
		snapshots = append(snapshots, snap)
	}
	return snapshots
}

func (a *App) runDiscovery(client *transport.Client) {
	homes := a.discoveryHomes()
	if len(homes) == 0 {
		a.logger.Warn("没有可扫描的用户主目录，跳过发现")
		return
	}
	for _, snap := range a.discoverySnapshots(homes) {
		if client != nil {
			uploaded := a.uploadSkillArchives(snap.Assets)
			protoSnap := toProtoSnapshot(snap)
			a.rememberSnapshot(protoSnap)
			client.SendAssetSnapshot(protoSnap)
			a.logger.Info("已完成资产发现并上报", "product", snap.AgentProduct, "homes", len(homes), "assets", len(snap.Assets), "skills_uploaded", uploaded)
			continue
		}
		path := filepath.Join(filepath.Dir(a.config.PolicyCachePath()), "assets-snapshot-"+snap.AgentProduct+".json")
		data, err := json.MarshalIndent(snap, "", "  ")
		if err != nil {
			a.logger.Warn("序列化离线资产快照失败", "product", snap.AgentProduct, "error", err)
			continue
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			a.logger.Warn("写入离线资产快照失败", "path", path, "error", err)
			continue
		}
		a.logger.Info("离线资产快照已写入", "path", path, "product", snap.AgentProduct, "homes", len(homes), "assets", len(snap.Assets))
	}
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
			if errors.Is(err, inventory.ErrArchiveTooLarge) {
				assets[i].ContentState = "too_large"
				assets[i].ContentHash = ""
				assets[i].Version = ""
				a.logger.Warn("Skill 超过归档大小上限，标记 too_large", "skill", assets[i].Metadata["name"], "error", err)
			} else {
				a.logger.Warn("归档 Skill 失败", "skill", assets[i].Metadata["name"], "error", err)
			}
			continue
		}
		exists, err := inventory.UploadSkill(context.Background(), httpClient, a.config.Backend.Endpoint, a.agentToken, archive)
		if err != nil {
			if errors.Is(err, inventory.ErrTooLarge) {
				assets[i].ContentState = "too_large"
				assets[i].ContentHash = ""
				assets[i].Version = ""
				a.logger.Warn("Backend 拒绝超大 Skill 归档，标记 too_large", "skill", assets[i].Metadata["name"], "error", err)
			} else if errors.Is(err, inventory.ErrUnauthorized) {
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

// dedupeAssetIDs keeps the first occurrence of each (product, AssetID). Empty
// IDs are kept because the discovery layer should always set one; dropping them
// here would hide a bug instead of surfacing it. The product is part of the key
// so shared directories (for example ~/.agents) never merge across products.
func dedupeAssetIDs(assets []inventory.Asset) []inventory.Asset {
	seen := make(map[string]bool, len(assets))
	out := make([]inventory.Asset, 0, len(assets))
	for _, a := range assets {
		if a.AssetID != "" {
			key := a.AgentProduct + "\x00" + a.AssetID
			if seen[key] {
				continue
			}
			seen[key] = true
		}
		out = append(out, a)
	}
	return out
}

func toProtoSnapshot(snap inventory.Snapshot) *agentv1.AssetSnapshot {
	out := &agentv1.AssetSnapshot{
		ScanId:             snap.ScanID,
		SourceScope:        snap.SourceScope,
		AgentProduct:       snap.AgentProduct,
		Complete:           snap.Complete,
		ObservedAtUnixNano: snap.ObservedAt.UnixNano(),
	}
	for _, item := range snap.Assets {
		meta, _ := structpb.NewStruct(item.Metadata)
		version := item.Version
		if version == "" {
			version = item.ProductVersion
		}
		out.Items = append(out.Items, &agentv1.AssetItem{
			AssetId:            item.AssetID,
			AssetType:          assetTypeProto(item.AssetType),
			Version:            version,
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
