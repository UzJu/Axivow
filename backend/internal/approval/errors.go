package approval

import "errors"

// 审批错误哨兵。HTTP/gRPC 层只根据这些哨兵映射状态码，不解析错误文本。
var (
	// ErrNotFound 表示请求或 grant 不存在，或不属于调用方组织。
	ErrNotFound = errors.New("approval: not found")
	// ErrSelfApproval 表示发起人尝试审批自己的请求。
	ErrSelfApproval = errors.New("approval: requester cannot approve own request")
	// ErrRequestNotPending 表示请求不处于 pending，不能继续审批。
	ErrRequestNotPending = errors.New("approval: request is not pending")
	// ErrRequestExpired 表示申请已超过 expires_at。
	ErrRequestExpired = errors.New("approval: request expired")
	// ErrAlreadyDecided 表示请求已经批准、拒绝或撤销。
	ErrAlreadyDecided = errors.New("approval: request already decided")
	// ErrGrantInvalid 表示 grant 与请求状态/参数不一致，不能使用。
	ErrGrantInvalid = errors.New("approval: grant is not valid")
	// ErrGrantExpired 表示 grant 已过期。
	ErrGrantExpired = errors.New("approval: grant expired")
	// ErrGrantConsumed 表示 grant 已被消费，不能重复使用。
	ErrGrantConsumed = errors.New("approval: grant already consumed")
	// ErrGrantRevoked 表示 grant 已被撤销。
	ErrGrantRevoked = errors.New("approval: grant revoked")
	// ErrParamsMismatch 表示执行参数哈希与 grant 绑定的哈希不一致。
	ErrParamsMismatch = errors.New("approval: params hash does not match")
	// ErrForbidden 表示调用方没有审批/撤销权限或角色不匹配。
	ErrForbidden = errors.New("approval: approver is not allowed")
	// ErrInvalidInput 表示领域输入校验失败。
	ErrInvalidInput = errors.New("approval: invalid input")
	// ErrDuplicatePending 表示同一组织、同一 params_hash 已有 pending 申请。
	ErrDuplicatePending = errors.New("approval: pending request already exists for params hash")
	// ErrInvalidCursor 表示分页游标无效。
	ErrInvalidCursor = errors.New("approval: invalid cursor")
)
