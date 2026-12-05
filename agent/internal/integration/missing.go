package integration

import (
	"errors"
	"os/exec"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/adapter"
)

// ErrProductNotInstalled 是产品 CLI 缺失的哨兵错误；适配器应包装它，而不是
// 依赖错误文案。
var ErrProductNotInstalled = adapter.ErrProductNotInstalled

// IsMissingProductError reports whether err means the product CLI is not
// installed. Callers downgrade such errors to "skipped" instead of a failure.
// 文件读写失败（os.ErrNotExist）不属于 CLI 缺失，仍是真实错误。
func IsMissingProductError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, ErrProductNotInstalled) || errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 127 {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "executable file not found") ||
		strings.Contains(message, "command not found")
}

// IsUnsupportedProductError reports whether err means the product exists but
// its version or configuration cannot host Axivow integration. Callers report
// "skipped" with the reason, never a failed install.
func IsUnsupportedProductError(err error) bool {
	return err != nil && errors.Is(err, adapter.ErrProductUnsupported)
}
