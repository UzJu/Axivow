//go:build !windows

package runtime

import "syscall"

const uninstallFallbackNonblock = syscall.O_NONBLOCK
