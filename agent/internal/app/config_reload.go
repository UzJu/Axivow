package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"reflect"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
)

// egressConfigPollInterval bounds how fast a YAML edit reaches the running
// Agent. The file is re-read and parsed only when its content hash changes.
const egressConfigPollInterval = 30 * time.Second

// watchEgressConfig reloads runtime.egress.verified when the configuration file
// changes, so a deployment assertion does not require a service restart. It
// runs until ctx ends; unreadable or invalid files keep the current behavior.
func (a *App) watchEgressConfig(ctx context.Context) {
	if a.configPath == "" {
		return
	}
	last, ok := configFileFingerprint(a.configPath)
	if !ok {
		last = ""
	}
	ticker := time.NewTicker(egressConfigPollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			fingerprint, readable := configFileFingerprint(a.configPath)
			// A transient read failure (editor save, permissions) must not be
			// treated as a change; retry on the next tick instead.
			if !readable || fingerprint == last {
				continue
			}
			last = fingerprint
			a.reloadEgressConfig()
		}
	}
}

func configFileFingerprint(path string) (string, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", false
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), true
}

// reloadEgressConfig parses the file again and applies the only hot-reloadable
// egress setting. A verified flip changes the capability report; the control
// plane then re-renders the bundle with or without the egress section and the
// Agent applies or reverts it on receipt. Structural egress settings (local
// DNS, proxy, managed-config paths, local rule tables) are applied at startup
// and are reported as restart-required when edited.
func (a *App) reloadEgressConfig() {
	cfg, err := config.Load(a.configPath)
	if err != nil {
		a.logger.Warn("配置文件热加载失败，保持当前运行配置", "path", a.configPath, "error", err)
		return
	}
	verified := cfg.Runtime.Egress.VerifiedEnabled()
	if a.egressVerified.Swap(verified) != verified {
		a.logger.Info("runtime.egress.verified 已热加载，能力状态将重新上报", "verified", verified)
		a.reportCapabilities(a.client)
	}
	current := a.config.Runtime.Egress
	current.Verified = cfg.Runtime.Egress.Verified
	next := cfg.Runtime.Egress
	if !reflect.DeepEqual(current, next) {
		a.logger.Warn("runtime.egress 中除 verified 外的变更需要重启 Agent 后生效")
	}
}
