package egress

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	platformegress "github.com/UzJu/Axivow/agent/internal/platform/egress"
)

// 机器级 egress 状态文件名（位于策略缓存目录）。
const (
	StateFileName            = "egress-state.json"
	DNSStateFileName         = "egress-dns-state.json"
	ProxyStateFileName       = "egress-proxy-state.json"
	PACFileName              = "egress-proxy.pac"
	PACStateFileName         = "egress-pac-state.json"
	ConfigAdmissionStateName = "egress-config-state.json"
	ProductConfigStateName   = "egress-product-config-state.json"
)

// RestoreOptions 描述离线恢复所需的路径。Purge 在配置不可读时也能使用默认
// 值运行；Executor 为空时使用当前平台的默认执行器。
type RestoreOptions struct {
	StateDir string
	// StateDirs 是 purge 探测到的多个候选状态目录（自定义 + 默认）；为空时
	// 只使用 StateDir。
	StateDirs      []string
	HostsPath      string
	ResolvConfPath string
	Executor       platformegress.Executor
}

// egressStateFileNames 是离线恢复需要识别的状态文件。
var egressStateFileNames = []string{
	StateFileName,
	DNSStateFileName,
	ProxyStateFileName,
	PACStateFileName,
	ConfigAdmissionStateName,
	ProductConfigStateName,
}

// HasRestoreState 报告目录中是否存在任一 egress 状态文件。
func HasRestoreState(dir string) bool {
	for _, name := range egressStateFileNames {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			return true
		}
	}
	return false
}

// RestoreMachineNetwork 把本机网络恢复到安装前状态：删除 Axivow 防火墙表，
// 再恢复系统代理/PAC、DNS、托管配置和 hosts。所有步骤都基于状态文件，
// 不依赖活动的 Manager，适合 purge 与远程卸载复用。多个 StateDirs 会依次
// 恢复各自存在的状态文件。
func RestoreMachineNetwork(ctx context.Context, opts RestoreOptions) error {
	dirs := opts.StateDirs
	if len(dirs) == 0 {
		dir := opts.StateDir
		if dir == "" {
			dir = "."
		}
		dirs = []string{dir}
	}
	coordinator := NewCoordinator(opts.Executor, filepath.Join(dirs[0], StateFileName))
	errs := []error{coordinator.RevertAllRules(ctx)}
	for _, stateDir := range dirs {
		if stateDir == "" {
			continue
		}
		errs = append(errs,
			RestoreSystemProxy(filepath.Join(stateDir, ProxyStateFileName)),
			RestoreSystemPAC(filepath.Join(stateDir, PACStateFileName)),
			restoreSystemDNSAt(filepath.Join(stateDir, DNSStateFileName), opts.ResolvConfPath),
		)
		_, configErr := RevertConfigFromState(filepath.Join(stateDir, ConfigAdmissionStateName))
		_, productErr := RevertProductConfigFromState(filepath.Join(stateDir, ProductConfigStateName))
		errs = append(errs, configErr, productErr)
	}
	_, hostsErr := revertHostsAt(ctx, opts.HostsPath)
	errs = append(errs, hostsErr)
	return errors.Join(errs...)
}

// restoreSystemDNSAt 在 Linux 上优先恢复 resolved drop-in 或 resolv.conf 备份；
// 其他平台忽略 resolv 路径，复用已有的系统 DNS 恢复逻辑。
func restoreSystemDNSAt(statePath, resolvConf string) error {
	return systemdnsRestoreAt(statePath, resolvConf)
}
