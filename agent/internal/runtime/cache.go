package runtime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// 策略缓存是同一 OS 用户内多个进程共享的非机密数据：daemon 写入，用户级
// Hook 子命令读取。目录 0755、文件 0644 保证短生命周期 Hook 进程可以读取；
// 策略 YAML 中不得包含密钥，密钥只通过权限受限文件或凭证存储引用。
const (
	policyDirMode  = 0o755
	policyFileMode = 0o644
)

// SavePolicy 持久化旧的单段策略，供短生命周期的 hook 子命令读取。新代码应
// 使用 SavePolicyBundle；该入口保留用于旧缓存写入与兼容测试。
// 文件以临时文件 + rename 原子替换，保存 ExpiresAtUnixNano/FailureMode 等字段。
func SavePolicy(path string, p Policy) error {
	data, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return writePolicyFile(path, data)
}

// SavePolicyBundle 持久化完整的 RuntimePolicyBundle（runtime + sensitive 两个
// section）。缓存格式与旧单段策略不同：顶层为 bundle version 与两个 section；
// LoadPolicyBundle 同时识别两种格式，旧缓存继续可读。
func SavePolicyBundle(path string, b PolicyBundle) error {
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return writePolicyFile(path, data)
}

// writePolicyFile 以临时文件 + rename 原子替换缓存文件。
func writePolicyFile(path string, data []byte) error {
	if err := ensurePolicyDir(filepath.Dir(path)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".policy-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(policyFileMode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ensurePolicyDir 保证缓存目录可被非 root 的用户级 Hook 遍历。MkdirAll 不会
// 修正已存在目录的权限：机器服务若先以 0700 创建状态目录（例如身份目录的
// 父目录），用户 helper 会读不到策略并静默按 Observe 放行。
func ensurePolicyDir(dir string) error {
	if err := os.MkdirAll(dir, policyDirMode); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if info.Mode().Perm() == policyDirMode {
		return nil
	}
	if err := os.Chmod(dir, policyDirMode); err != nil {
		return fmt.Errorf("放开策略缓存目录权限: %w", err)
	}
	return nil
}

// LoadPolicy 读取旧的单段策略缓存，并在加载时判定策略是否过期。
//   - 缓存缺失、损坏或模式非法：回退 Observe（不改变行为）。
//   - 已过期：降级为 Observe，不再作为有效快照使用。
//
// Status/StatusReason 说明当前快照的实际状态，供上层展示。
func LoadPolicy(path string) Policy {
	data, err := os.ReadFile(path)
	if err != nil {
		return policyWithStatus(DefaultObservePolicy(), PolicyStatusMissing, "本地策略缓存不存在，按 Observe 运行")
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return policyWithStatus(DefaultObservePolicy(), PolicyStatusInvalid, "本地策略缓存无法解析，按 Observe 运行")
	}
	return normalizeLoadedPolicy(p)
}

// LoadPolicyBundle 读取本地策略缓存为 bundle。它同时识别两种缓存格式：
//   - 新的 RuntimePolicyBundle JSON（顶层带 runtime/sensitive 两个 section）；
//   - 旧单段 Policy JSON，包装为共享 mode/scope 的兼容 bundle。
//
// 两个 section 各自判定过期与合法性：一个 section 失效不会把另一个 section
// 的 Block 降级为 Observe。缓存缺失或整体损坏时两个 section 都按 Observe。
func LoadPolicyBundle(path string) PolicyBundle {
	data, err := os.ReadFile(path)
	if err != nil {
		return observeBundleWithStatus(PolicyStatusMissing, "本地策略缓存不存在，按 Observe 运行")
	}
	if bundle, ok := decodeCachedBundle(data); ok {
		return bundle
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		return observeBundleWithStatus(PolicyStatusInvalid, "本地策略缓存无法解析，按 Observe 运行")
	}
	return LegacyPolicyBundle(normalizeLoadedPolicy(p))
}

// decodeCachedBundle 识别 bundle 缓存。只有同时存在 runtime 与 sensitive
// section 时才按 bundle 处理；否则返回 false，由调用方按旧格式解析。
func decodeCachedBundle(data []byte) (PolicyBundle, bool) {
	var probe struct {
		Version   string  `json:"version"`
		Runtime   *Policy `json:"runtime"`
		Sensitive *Policy `json:"sensitive"`
		Legacy    bool    `json:"legacy"`
	}
	if err := json.Unmarshal(data, &probe); err != nil {
		return PolicyBundle{}, false
	}
	if probe.Runtime == nil || probe.Sensitive == nil {
		return PolicyBundle{}, false
	}
	bundle := PolicyBundle{
		Version:   probe.Version,
		Runtime:   normalizeLoadedPolicy(*probe.Runtime),
		Sensitive: normalizeLoadedPolicy(*probe.Sensitive),
		Legacy:    probe.Legacy,
	}
	if bundle.Version == "" {
		bundle.Version = bundle.Runtime.Version
	}
	if bundle.Version == "" {
		bundle.Version = bundle.Sensitive.Version
	}
	return bundle, true
}

// normalizeLoadedPolicy 校验从缓存读出的单段策略：非法 mode 回退 Observe；
// 过期策略降级为 Observe。Mode/FailureMode 仅保留为平台元数据，不再驱动
// 本地规则执行。
func normalizeLoadedPolicy(p Policy) Policy {
	if p.Mode != ModeObserve && p.Mode != ModeBlock {
		return policyWithStatus(DefaultObservePolicy(), PolicyStatusInvalid,
			fmt.Sprintf("本地策略缓存模式非法（%q），按 Observe 运行", p.Mode))
	}

	var failureNote string
	switch p.FailureMode {
	case FailureModeOpen, FailureModeClosed:
	case "":
		p.FailureMode = FailureModeOpen
	default:
		failureNote = fmt.Sprintf("未知 failureMode（%q），按 open 处理", p.FailureMode)
		p.FailureMode = FailureModeOpen
	}

	if policyExpired(p, time.Now()) {
		// 过期只降级执行模式/状态；敏感规则与 scope 属于采集口径，不能因
		// 过期静默丢失，否则 DLP 会在策略过期的瞬间退回“无规则”语义。
		return Policy{
			Version:           p.Version,
			Mode:              ModeObserve,
			Products:          append([]string(nil), p.Products...),
			Detectors:         append([]DetectorSpec(nil), p.Detectors...),
			CaptureOriginal:   p.CaptureOriginal,
			ExpiresAtUnixNano: p.ExpiresAtUnixNano,
			FailureMode:       p.FailureMode,
			Status:            PolicyStatusExpiredFailOpen,
			StatusReason:      joinReason("策略已过期，降级为 Observe", failureNote),
		}
	}

	p.Status = PolicyStatusActive
	p.StatusReason = failureNote
	return p
}

func policyWithStatus(p Policy, status PolicyStatus, reason string) Policy {
	p.Status = status
	p.StatusReason = reason
	return p
}

func observeBundleWithStatus(status PolicyStatus, reason string) PolicyBundle {
	bundle := DefaultObserveBundle()
	bundle.Runtime = policyWithStatus(bundle.Runtime, status, reason)
	bundle.Sensitive = policyWithStatus(bundle.Sensitive, status, reason)
	return bundle
}

// joinReason 拼接状态原因，过滤空片段。
func joinReason(parts ...string) string {
	out := ""
	for _, s := range parts {
		if s == "" {
			continue
		}
		if out != "" {
			out += "；"
		}
		out += s
	}
	return out
}
