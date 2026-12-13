package mcpinventory

import (
	"os"
	"testing"
)

// allowTestConfigOpen 让配置读取跳过 Windows SID 所有者校验。
// hosted runner 的临时文件所有者可能是 Administrators 组而非进程账户，
// 该检查只有在真实用户 profile 上才有意义；解析与有界读取仍走生产代码。
func allowTestConfigOpen(t *testing.T) {
	t.Helper()
	original := openConfigFile
	openConfigFile = func(_, path string) (*os.File, error) {
		return os.Open(path)
	}
	t.Cleanup(func() { openConfigFile = original })
}
