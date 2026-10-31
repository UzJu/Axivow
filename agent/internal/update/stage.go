package update

import "fmt"

// Stage 标识升级流程所处阶段，用于向平台报告和故障定位。
type Stage string

const (
	// StageVerifyOffer 校验 offer 字段和平台是否匹配。
	StageVerifyOffer Stage = "verify_offer"
	// StageVerifyDigest 校验 artifact SHA-256。
	StageVerifyDigest Stage = "verify_digest"
	// StageExtract 从归档中解包可执行文件。
	StageExtract Stage = "extract"
	// StageVerifyVersion 校验版本单调性，拒绝降级和重复安装。
	StageVerifyVersion Stage = "verify_version"
	// StageWrite 写入 ExePath+".new" 暂存文件。
	StageWrite Stage = "write_new"
	// StageSelfTest 执行新版本二进制的 version 自检。
	StageSelfTest Stage = "self_test"
	// StageBackup 把当前可执行文件复制到回滚槽位。
	StageBackup Stage = "backup_previous"
	// StageReplace 原子替换 ExePath。
	StageReplace Stage = "replace"
	// StagePending 写入待验证标记。
	StagePending Stage = "write_pending"
	// StageApplied 表示已替换可执行文件并写入待验证标记。
	StageApplied Stage = "applied"
	// StageRollback 表示回滚过程本身失败。
	StageRollback Stage = "rollback"
	// StageRolledBack 表示已回滚到旧版本。
	StageRolledBack Stage = "rolled_back"
	// StageUnsupported 表示当前平台不支持原地升级。
	StageUnsupported Stage = "unsupported"
)

// StageError 携带失败阶段，便于 app 映射为升级结果。
type StageError struct {
	Stage Stage
	Err   error
}

// Error 实现 error。
func (e *StageError) Error() string {
	return fmt.Sprintf("升级阶段 %s 失败: %v", e.Stage, e.Err)
}

// Unwrap 支持 errors.Is/As。
func (e *StageError) Unwrap() error { return e.Err }

// Result 描述一次 Apply 的结果。
type Result struct {
	// Stage 是成功时到达的阶段（StageApplied）或失败时的失败阶段。
	Stage Stage
	// JobID 是本次升级任务 ID。
	JobID string
	// Version 是目标版本。
	Version string
	// PreviousVersion 是替换前的版本（无法探测时为空）。
	PreviousVersion string
	// Pending 为 true 表示已写入待验证标记，daemon 重启后需调用 ConsumePending 确认。
	Pending bool
}
