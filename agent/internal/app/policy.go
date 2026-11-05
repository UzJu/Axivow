package app

import (
	"fmt"
	"os"
	"path/filepath"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// applyPolicy verifies the platform signature and expiry before parsing or
// caching. Unverified policies never replace the current cache.
func (a *App) applyPolicy(version string, expiresAtUnixNano int64, policyYAML, signature []byte) error {
	pubPEM, err := os.ReadFile(filepath.Join(a.config.IdentityDirPath(), "policy_public_key.pem"))
	if err != nil {
		return fmt.Errorf("读取平台策略公钥失败（重新注册可获取）: %w", err)
	}
	if err := agentruntime.VerifyPolicy(pubPEM, version, expiresAtUnixNano, policyYAML, signature); err != nil {
		return err
	}
	bundle, err := agentruntime.ParsePolicyBundle(policyYAML, version, expiresAtUnixNano)
	if err != nil {
		return err
	}
	if err := agentruntime.SavePolicyBundle(a.config.PolicyCachePath(), bundle); err != nil {
		return err
	}
	a.cacheDetectors(bundle)
	if a.client != nil {
		a.client.SetPolicyVersion(version)
	}
	return nil
}
