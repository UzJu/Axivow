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

// SavePolicy 持久化已验证的平台策略，供短生命周期的 hook 子命令读取。
// 文件以临时文件 + rename 原子替换，保存 ExpiresAtUnixNano/FailureMode 等字段。
func SavePolicy(path string, p Policy) error {
	if err := os.MkdirAll(filepath.Dir(path), policyDirMode); err != nil {
		return err
	}
	data, err := json.Marshal(p)
	if err != nil {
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

// LoadPolicy 读取本地策略缓存，并在加载时判定策略是否过期。
//   - 缓存缺失、损坏或模式非法：回退 Observe（不改变行为）。
//   - 已过期且 mode=block、failureMode=closed：返回 Rules 为空的 block 策略，
//     由 Decide 在 UserPromptSubmit/PreToolUse 全拒绝。
//   - 其余过期情况：降级为 Observe（fail open），不执行过期规则。
//
// Status/StatusReason 说明当前快照的实际状态，供上层展示；过期策略绝不会被
// 当作有效 Block 继续执行原规则。
func LoadPolicy(path string) Policy {
	data, err := os.ReadFile(path)
	if err != nil {
		p := DefaultObservePolicy()
		p.Status = PolicyStatusMissing
		p.StatusReason = "本地策略缓存不存在，按 Observe 运行"
		return p
	}
	var p Policy
	if err := json.Unmarshal(data, &p); err != nil {
		d := DefaultObservePolicy()
		d.Status = PolicyStatusInvalid
		d.StatusReason = "本地策略缓存无法解析，按 Observe 运行"
		return d
	}
	if p.Mode != ModeObserve && p.Mode != ModeBlock {
		d := DefaultObservePolicy()
		d.Status = PolicyStatusInvalid
		d.StatusReason = fmt.Sprintf("本地策略缓存模式非法（%q），按 Observe 运行", p.Mode)
		return d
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
		if p.Mode == ModeBlock && p.FailureMode == FailureModeClosed {
			return Policy{
				Version:           p.Version,
				Mode:              ModeBlock,
				ExpiresAtUnixNano: p.ExpiresAtUnixNano,
				FailureMode:       FailureModeClosed,
				Status:            PolicyStatusExpiredFailClosed,
				StatusReason:      "策略已过期且 failureMode=closed，同步控制点全部拒绝",
			}
		}
		return Policy{
			Version:           p.Version,
			Mode:              ModeObserve,
			ExpiresAtUnixNano: p.ExpiresAtUnixNano,
			FailureMode:       p.FailureMode,
			Status:            PolicyStatusExpiredFailOpen,
			StatusReason:      joinReason("策略已过期，fail open：降级为 Observe，不再执行原规则", failureNote),
		}
	}

	p.Status = PolicyStatusActive
	p.StatusReason = failureNote
	return p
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
