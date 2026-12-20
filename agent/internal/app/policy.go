package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// applyPolicy verifies the platform signature and expiry before parsing or
// caching. Unverified policies never replace the current cache.
//
// It runs on the transport policy worker (serial, capped at 1 snapshot); ctx
// bounds the whole apply, including the egress sub-step.
func (a *App) applyPolicy(ctx context.Context, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error {
	pubPEM, err := os.ReadFile(filepath.Join(a.config.IdentityDirPath(), "policy_public_key.pem"))
	if err != nil {
		return fmt.Errorf("读取平台策略公钥失败（重新注册可获取）: %w", err)
	}
	if err := agentruntime.VerifyPolicy(pubPEM, version, expiresAtUnixNano, policyYAML, signature); err != nil {
		return err
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("策略应用超时: %w", ctxErr)
	}
	bundle, err := agentruntime.ParsePolicyBundle(policyYAML, version, expiresAtUnixNano)
	if err != nil {
		return err
	}
	if err := agentruntime.SavePolicyBundle(a.config.PolicyCachePath(), bundle); err != nil {
		return err
	}
	a.cacheDetectors(bundle)
	a.updateSessionRiskPolicy(bundle)
	a.applyModelEgress(bundle)
	if a.client != nil {
		a.client.SetPolicyVersion(version)
	}
	return nil
}
