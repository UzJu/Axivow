//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const powerShellTimeout = 20 * time.Second

// deleteAxivowRules removes every rule in the Axivow group.
func deleteAxivowRules(ctx context.Context) error {
	script := "Get-NetFirewallRule -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -like '" +
		DefaultEgressRulePrefix + "-*' } | Remove-NetFirewallRule"
	ctx, cancel := context.WithTimeout(ctx, powerShellTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		return fmt.Errorf("清理 Axivow 防火墙规则失败: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// ApplyEgress idempotently replaces the Axivow outbound rules. Windows has no
// transaction: a failure mid-way is reported as possibly partial.
func ApplyEgress(ctx context.Context, group, prefix string, rules []EgressRule) error {
	if !isElevated() {
		return fmt.Errorf("%w: 应用 Windows 防火墙出口规则需要管理员权限", platform.ErrPermissionDenied)
	}
	scripts, err := BuildPowerShellRules(group, prefix, rules)
	if err != nil {
		return err
	}
	if err := deleteAxivowRules(ctx); err != nil {
		return fmt.Errorf("清理旧 Windows 防火墙规则失败: %w", err)
	}
	for i, script := range scripts {
		if err := runPowerShell(ctx, script); err != nil {
			return fmt.Errorf("Windows 防火墙规则可能已部分生效（共 %d 条，失败于第 %d 条）: %w",
				len(scripts), i+1, err)
		}
	}
	return nil
}

// DeleteEgress removes the Axivow group; an absent group is success.
func DeleteEgress(ctx context.Context, group string) error {
	if !isElevated() {
		return fmt.Errorf("%w: 清理 Windows 防火墙出口规则需要管理员权限", platform.ErrPermissionDenied)
	}
	if !ValidName(group) {
		return fmt.Errorf("Windows 防火墙组名 %q 无效", group)
	}
	return deleteAxivowRules(ctx)
}

func runPowerShell(ctx context.Context, script string) error {
	ctx, cancel := context.WithTimeout(ctx, powerShellTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isPowerShellPermissionError(message) {
			return fmt.Errorf("%w: %s", platform.ErrPermissionDenied, message)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: 未找到 powershell", platform.ErrUnsupported)
		}
		return fmt.Errorf("powershell: %v: %s", err, message)
	}
	return nil
}

func isPowerShellPermissionError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "access is denied") ||
		strings.Contains(lower, "requires elevation") ||
		strings.Contains(lower, "拒绝访问") ||
		strings.Contains(lower, "需要提升")
}

var (
	shell32           = syscall.NewLazyDLL("shell32.dll")
	procIsUserAnAdmin = shell32.NewProc("IsUserAnAdmin")
)

// isElevated reports whether the process token is elevated.
func isElevated() bool {
	result, _, _ := procIsUserAnAdmin.Call()
	return result != 0
}
