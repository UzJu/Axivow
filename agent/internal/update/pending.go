package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// Pending 是写入磁盘的待验证标记，daemon 启动时据此确认或回滚。
type Pending struct {
	JobID           string    `json:"job_id"`
	Version         string    `json:"version"`
	PreviousVersion string    `json:"previous_version"`
	CreatedAt       time.Time `json:"created_at"`
	// FailureCode/FailureDetail 只在失败标记（.rolled-back）中出现：记录
	// 就绪超时或版本不符导致回滚的稳定错误码与日志明细。
	FailureCode   string `json:"failure_code,omitempty"`
	FailureDetail string `json:"failure_detail,omitempty"`
}

// 待验证标记的消费结果状态。
const (
	// PendingStatusSuccess 表示新版本已成功启动，标记被确认并删除。
	PendingStatusSuccess = "success"
	// PendingStatusRolledBack 表示新版本未生效，已回滚到旧版本。
	PendingStatusRolledBack = "rolled_back"
)

// PendingResult 描述 ConsumePending 的处理结果。
type PendingResult struct {
	RecoveredAtStartup bool
	Status             string
	JobID              string
	// Version 是待验证的新版本。
	Version string
	// PreviousVersion 是升级前的版本。
	PreviousVersion string
	// RunningVersion 是 daemon 上报的当前运行版本。
	RunningVersion string
	// RestoredVersion 是回滚后恢复的版本，仅 RolledBack 时有意义。
	RestoredVersion string
	// FailureCode/FailureDetail 非空时表示这次回滚来自失败路径（就绪超时、
	// 运行版本不符），调用方应上报 FAILED 而不是 ROLLED_BACK。
	FailureCode   string
	FailureDetail string
}

// ConsumePending 由 daemon 启动时调用：
//   - pending 不存在：返回 (zero, false, nil)；
//   - runningVersion 与 pending.Version 一致：确认成功，删除 pending；
//   - 版本不一致：执行回滚，返回 PendingStatusRolledBack。
//
// runningVersion 与 pending.Version 比较时忽略空白和可选的 "v" 前缀。
func (i *Installer) ConsumePending(runningVersion string) (PendingResult, bool, error) {
	if i.ExePath == "" {
		return PendingResult{}, false, errors.New("未指定 ExePath")
	}
	p, err := readPending(i.pendingPath())
	if errors.Is(err, os.ErrNotExist) {
		path := i.rollbackMarkerPath()
		rolled, err := readPending(path)
		if errors.Is(err, os.ErrNotExist) {
			return PendingResult{}, false, nil
		}
		if err != nil {
			return PendingResult{}, true, err
		}
		if err := os.Remove(path); err != nil {
			return PendingResult{}, true, err
		}
		return PendingResult{
			Status: PendingStatusRolledBack, JobID: rolled.JobID,
			Version: rolled.Version, PreviousVersion: rolled.PreviousVersion,
			RunningVersion: runningVersion, RestoredVersion: runningVersion,
			RecoveredAtStartup: true, FailureCode: rolled.FailureCode,
			FailureDetail: rolled.FailureDetail,
		}, true, nil
	}
	if err != nil {
		return PendingResult{}, true, err
	}
	res := PendingResult{
		JobID:           p.JobID,
		Version:         p.Version,
		PreviousVersion: p.PreviousVersion,
		RunningVersion:  strings.TrimSpace(runningVersion),
	}
	if normalizeVersion(p.Version) == normalizeVersion(runningVersion) {
		if err := os.Remove(i.pendingPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
			return res, true, fmt.Errorf("删除 pending 标记失败: %w", err)
		}
		res.Status = PendingStatusSuccess
		return res, true, nil
	}
	restored, rbErr := i.Rollback()
	if rbErr != nil {
		return res, true, rbErr
	}
	res.Status = PendingStatusRolledBack
	res.RestoredVersion = restored
	// 运行版本与 pending 不一致说明新版本没有真正生效，按失败上报并留下
	// 标记，避免进程在发送结果前退出导致控制面收不到结论。
	res.FailureCode = "upgrade_failed"
	res.FailureDetail = "重启后运行版本 " + strings.TrimSpace(runningVersion) +
		" 与待验证版本 " + p.Version + " 不一致，已回滚到 " + restored
	p.FailureCode = res.FailureCode
	p.FailureDetail = res.FailureDetail
	_ = writePending(i.rollbackMarkerPath(), *p)
	return res, true, nil
}

// FailPending 用于就绪超时：恢复 .previous、删除 pending，并写入带失败码的
// .rolled-back 标记，让下一次启动（旧版本）能上报失败。pending 不存在时返回
// (zero, false, nil)；恢复失败返回 true 与错误。
func (i *Installer) FailPending(code, detail string) (PendingResult, bool, error) {
	if i.ExePath == "" {
		return PendingResult{}, false, errors.New("未指定 ExePath")
	}
	p, err := readPending(i.pendingPath())
	if errors.Is(err, os.ErrNotExist) {
		return PendingResult{}, false, nil
	}
	if err != nil {
		return PendingResult{}, true, err
	}
	res := PendingResult{
		JobID:           p.JobID,
		Version:         p.Version,
		PreviousVersion: p.PreviousVersion,
		Status:          PendingStatusRolledBack,
		FailureCode:     code,
		FailureDetail:   detail,
	}
	restored := p.PreviousVersion
	if err := i.restorePrevious(); err != nil {
		return res, true, err
	}
	if restored == "" {
		if v, ok := queryVersion(i.ExePath); ok {
			restored = v
		}
	}
	res.RestoredVersion = restored
	p.FailureCode = code
	p.FailureDetail = detail
	if err := writePending(i.rollbackMarkerPath(), *p); err != nil {
		return res, true, err
	}
	return res, true, nil
}

// writePending 原子写入待验证标记（0600）。
func writePending(path string, p Pending) error {
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readPending 读取并校验待验证标记；文件不存在时返回的错误满足 errors.Is(os.ErrNotExist)。
func readPending(path string) (*Pending, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var p Pending
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, fmt.Errorf("pending 标记损坏: %w", err)
	}
	if p.Version == "" {
		return nil, errors.New("pending 标记缺少版本号")
	}
	return &p, nil
}

// ReadinessTimeout bounds the time a candidate has to reach the backend.
const ReadinessTimeout = 90 * time.Second

func (i *Installer) IsPendingVersion(version string) bool {
	p, err := readPending(i.pendingPath())
	return err == nil && normalizeVersion(p.Version) == normalizeVersion(version)
}

// HasPending reports whether a pending marker exists for any version.
func (i *Installer) HasPending() bool {
	_, err := os.Stat(i.pendingPath())
	return err == nil
}

// HasStartupResult marks candidates and externally restored binaries before
// transport starts. It deliberately does not require the running version to
// equal the pending version: a mismatched pending marker is exactly the
// production state that ConsumePending must detect and roll back. Any pending
// or rolled-back marker therefore returns true; an offer received later
// belongs to the next process.
func (i *Installer) HasStartupResult(string) bool {
	if i.HasPending() {
		return true
	}
	_, err := os.Stat(i.rollbackMarkerPath())
	return err == nil
}
