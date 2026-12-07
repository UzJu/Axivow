//go:build !windows

package antigravity

import "syscall"

const nonblockRead = syscall.O_NONBLOCK
