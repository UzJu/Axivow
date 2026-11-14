package app

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

// skillUploader uploads one archived Skill. It is injected in tests; the daemon
// uses defaultSkillUploader, which wraps inventory.UploadSkill.
type skillUploader interface {
	Upload(ctx context.Context, archive inventory.SkillArchive) (bool, error)
}

// defaultSkillUploader keeps one HTTP client for the whole discovery pass.
type defaultSkillUploader struct {
	app    *App
	client *http.Client
}

func (d defaultSkillUploader) Upload(ctx context.Context, archive inventory.SkillArchive) (bool, error) {
	return inventory.UploadSkill(ctx, d.client, d.app.config.Backend.Endpoint, d.app.currentAgentToken(), archive)
}

// skillUploadOptions lets callers (tests) inject the uploader and cache. The
// zero value uses the daemon default uploader and a cache loaded from the state
// directory.
type skillUploadOptions struct {
	uploader skillUploader
	cache    *skillUploadCache
}

// defaultUploader builds the daemon uploader with a shared HTTP client.
func (a *App) defaultUploader() skillUploader {
	return defaultSkillUploader{app: a, client: enrollment.NewHTTPClient()}
}

// skillUploadCandidate is one Skill asset prepared for the upload pass.
type skillUploadCandidate struct {
	index       int
	dir         string
	key         string
	home        string
	fingerprint string
	cacheable   bool
}

// uploadSkillArchivesUncached is the pre-cache behavior: archive and upload
// every Skill. It stops as soon as ctx is canceled.
func (a *App) uploadSkillArchivesUncached(ctx context.Context, assets []inventory.Asset, uploader skillUploader) int {
	uploaded := 0
	for i := range assets {
		if ctx.Err() != nil {
			return uploaded
		}
		if assets[i].AssetType != inventory.AssetSkill || assets[i].SourcePath == "" {
			continue
		}
		archive, err := inventory.ArchiveSkill(filepath.Dir(assets[i].SourcePath))
		if err != nil {
			a.reportSkillArchiveFailure(&assets[i], err)
			continue
		}
		if ctx.Err() != nil {
			return uploaded
		}
		exists, err := a.uploadSkillArchiveWithRetry(ctx, uploader, archive)
		if err != nil {
			if ctx.Err() != nil {
				return uploaded
			}
			a.reportSkillUploadFailure(&assets[i], err)
			continue
		}
		markSkillUploaded(&assets[i], archive.SHA256)
		if !exists {
			uploaded++
		}
	}
	return uploaded
}

// uploadSkillArchivesCached skips archive/upload work whose content fingerprint
// was already confirmed. Skipped assets are backfilled from the cache, so a
// skipped asset always reports its last confirmed state, never an assumed one.
// Cancellation returns immediately: remaining Skills stay pending for the next
// pass instead of blocking shutdown.
func (a *App) uploadSkillArchivesCached(ctx context.Context, assets []inventory.Asset, uploader skillUploader, cache *skillUploadCache) int {
	homes := a.discoveryHomes()
	candidates := make([]skillUploadCandidate, 0, len(assets))
	for i := range assets {
		if ctx.Err() != nil {
			return 0
		}
		if assets[i].AssetType != inventory.AssetSkill || assets[i].SourcePath == "" {
			continue
		}
		dir := filepath.Dir(assets[i].SourcePath)
		candidate := skillUploadCandidate{
			index: i,
			dir:   dir,
			key:   skillAssetCacheKey(assets[i]),
			home:  homeForPath(dir, homes),
		}
		fingerprint, err := skillDirFingerprint(dir)
		if err != nil {
			// 无法证明未变化：按旧行为重新归档/上传，且不写缓存。
			a.logger.Warn("计算 Skill 目录指纹失败，改为重新上传", "skill", assets[i].Metadata["name"], "error", err)
		} else {
			candidate.fingerprint = fingerprint
			candidate.cacheable = !isTruncatedFingerprint(fingerprint)
		}
		candidates = append(candidates, candidate)
	}

	homeParts, homeOK, homeSkipped := a.planHomeSkip(candidates, cache)

	uploaded := 0
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return uploaded
		}
		i := candidate.index
		if candidate.home != "" && homeSkipped[candidate.home] {
			if entry, ok := cache.Lookup(candidate.key, candidate.fingerprint); ok {
				if applyCachedSkillEntry(&assets[i], entry) {
					continue
				}
			}
		}
		if candidate.cacheable {
			if entry, ok := cache.Lookup(candidate.key, candidate.fingerprint); ok {
				if applyCachedSkillEntry(&assets[i], entry) {
					continue
				}
			}
		}
		archive, err := inventory.ArchiveSkill(candidate.dir)
		if err != nil {
			a.reportSkillArchiveFailure(&assets[i], err)
			if candidate.cacheable && errors.Is(err, inventory.ErrArchiveTooLarge) {
				cache.Record(candidate.key, candidate.fingerprint, "", skillCacheStateTooLarge)
			}
			continue
		}
		if ctx.Err() != nil {
			return uploaded
		}
		exists, err := a.uploadSkillArchiveWithRetry(ctx, uploader, archive)
		if err != nil {
			if ctx.Err() != nil {
				return uploaded
			}
			a.reportSkillUploadFailure(&assets[i], err)
			if candidate.cacheable && errors.Is(err, inventory.ErrTooLarge) {
				cache.Record(candidate.key, candidate.fingerprint, "", skillCacheStateTooLarge)
			}
			continue
		}
		markSkillUploaded(&assets[i], archive.SHA256)
		if candidate.cacheable {
			cache.Record(candidate.key, candidate.fingerprint, archive.SHA256, skillCacheStateUploaded)
		}
		if !exists {
			uploaded++
		}
	}

	a.recordHomeFingerprints(candidates, assets, cache, homeParts, homeOK, homeSkipped)
	return uploaded
}

// planHomeSkip decides which homes can be skipped wholesale. A home is skipped
// only when its aggregated fingerprint matches and every one of its Skill
// entries is still a confirmed state.
func (a *App) planHomeSkip(candidates []skillUploadCandidate, cache *skillUploadCache) (map[string][]string, map[string]bool, map[string]bool) {
	homeParts := map[string][]string{}
	homeOK := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.home == "" {
			continue
		}
		if !candidate.cacheable {
			homeOK[candidate.home] = false
			continue
		}
		if _, seen := homeOK[candidate.home]; !seen {
			homeOK[candidate.home] = true
		}
		homeParts[candidate.home] = append(homeParts[candidate.home], candidate.key+"\x00"+candidate.fingerprint)
	}

	homeSkipped := map[string]bool{}
	for home, parts := range homeParts {
		if !homeOK[home] {
			continue
		}
		entry, ok := cache.Lookup(skillHomeCacheKey(home), skillHomeFingerprint(home, parts))
		if !ok || entry.State != homeCacheState {
			continue
		}
		terminal := true
		for _, candidate := range candidates {
			if candidate.home != home {
				continue
			}
			cached, ok := cache.Lookup(candidate.key, candidate.fingerprint)
			if !ok || !isTerminalSkillState(cached.State) {
				terminal = false
				break
			}
		}
		if terminal {
			homeSkipped[home] = true
		}
	}
	return homeParts, homeOK, homeSkipped
}

// recordHomeFingerprints persists a home fingerprint only when every Skill in
// that home ended in a confirmed state during this pass (or was already
// confirmed). A failed upload leaves the home unrecorded so the next pass
// retries instead of trusting a partial result.
func (a *App) recordHomeFingerprints(candidates []skillUploadCandidate, assets []inventory.Asset, cache *skillUploadCache, homeParts map[string][]string, homeOK, homeSkipped map[string]bool) {
	for home := range homeParts {
		if !homeOK[home] || homeSkipped[home] {
			continue
		}
		confirmed := true
		for _, candidate := range candidates {
			if candidate.home != home {
				continue
			}
			if !isTerminalSkillState(assets[candidate.index].ContentState) {
				confirmed = false
				break
			}
		}
		if confirmed {
			cache.Record(skillHomeCacheKey(home), skillHomeFingerprint(home, homeParts[home]), "", homeCacheState)
		}
	}
}

func markSkillUploaded(asset *inventory.Asset, sha string) {
	asset.ContentHash = sha
	asset.ContentState = skillCacheStateUploaded
	asset.Version = shortArchiveVersion(sha)
}

func (a *App) reportSkillArchiveFailure(asset *inventory.Asset, err error) {
	if errors.Is(err, inventory.ErrArchiveTooLarge) {
		markSkillTooLarge(asset)
		a.logger.Warn("Skill 超过归档大小上限，标记 too_large", "skill", asset.Metadata["name"], "error", err)
		return
	}
	a.logger.Warn("归档 Skill 失败", "skill", asset.Metadata["name"], "error", err)
}

func (a *App) reportSkillUploadFailure(asset *inventory.Asset, err error) {
	switch {
	case errors.Is(err, inventory.ErrTooLarge):
		markSkillTooLarge(asset)
		a.logger.Warn("Backend 拒绝超大 Skill 归档，标记 too_large", "skill", asset.Metadata["name"], "error", err)
	case errors.Is(err, inventory.ErrUnauthorized):
		a.logger.Error("Agent 令牌无效或已被撤销（HTTP 401），Skill 上传被拒绝；请重新运行 `axivow-agent enroll`", "skill", asset.Metadata["name"], "error", err)
	default:
		a.logger.Warn("上传 Skill 失败", "skill", asset.Metadata["name"], "error", err)
	}
}

// uploadSkillArchiveWithRetry keeps the control-plane restart tolerance: a
// briefly refused connection is retried a few times before the Skill stays
// pending for the next scan. Already-counted backend answers are not retried.
// Every HTTP attempt carries ctx, and backoff stops as soon as ctx is canceled,
// so daemon shutdown never waits for an unreachable Backend.
func (a *App) uploadSkillArchiveWithRetry(ctx context.Context, uploader skillUploader, archive inventory.SkillArchive) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var exists bool
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		exists, err = uploader.Upload(ctx, archive)
		if err == nil {
			return exists, nil
		}
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		if errors.Is(err, inventory.ErrUnauthorized) || errors.Is(err, inventory.ErrTooLarge) {
			return false, err
		}
		if attempt >= 2 {
			break
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, ctx.Err()
		case <-timer.C:
		}
	}
	return exists, err
}
