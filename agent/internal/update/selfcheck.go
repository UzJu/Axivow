package update

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// supportedPlatform 检查是否支持原地替换可执行文件。
func supportedPlatform(osName string) error {
	switch osName {
	case "darwin", "linux", "windows":
		return nil
	default:
		return fmt.Errorf("%w: 不支持的平台 %s", ErrUnsupportedPlatform, osName)
	}
}

// selfTest 执行 `<new> version`，验证新二进制可以正常启动；超时 5 秒。
func selfTest(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), selfCheckTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").CombinedOutput()
	if ctx.Err() == context.DeadlineExceeded {
		return fmt.Errorf("新版本自检超时（%s）", selfCheckTimeout)
	}
	if err != nil {
		return fmt.Errorf("新版本自检失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// queryVersion 执行 `<exe> version` 并解析版本号；失败时返回 ("", false)。
func queryVersion(path string) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), selfCheckTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		return "", false
	}
	version := parseVersionOutput(string(out))
	if version == "" {
		return "", false
	}
	return version, true
}

// parseVersionOutput 从 `axivow-agent version` 输出中提取版本号。
// 当前输出形如 "Axivow Agent 1.2.3"，取最后一个字段；同时兼容只有版本号一行的输出。
func parseVersionOutput(out string) string {
	fields := strings.Fields(out)
	if len(fields) == 0 {
		return ""
	}
	return normalizeVersion(fields[len(fields)-1])
}
