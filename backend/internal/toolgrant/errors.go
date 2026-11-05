package toolgrant

import "errors"

// Domain sentinels. Transport layers map these to status codes; they must not
// parse error text.
var (
	// ErrNotFound 表示 grant 不存在或不属于调用方组织。
	ErrNotFound = errors.New("toolgrant: not found")
	// ErrInvalidInput 表示领域输入校验失败。
	ErrInvalidInput = errors.New("toolgrant: invalid input")
	// ErrInvalidCursor 表示分页游标无效。
	ErrInvalidCursor = errors.New("toolgrant: invalid cursor")
	// ErrGrantExpired 表示 grant 已过期，不能作为有效授权或撤销目标。
	ErrGrantExpired = errors.New("toolgrant: grant expired")
)
