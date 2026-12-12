package protocol

import "errors"

var (
	ErrSandboxNotFound      = errors.New("sandbox not found")
	ErrExecutionNotFound    = errors.New("execution not found")
	ErrEgressPolicyNotFound = errors.New("egress policy not found")
	ErrInvalidCursor        = errors.New("invalid cursor")
)
