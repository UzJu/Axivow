//go:build windows

package egress

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
	"github.com/UzJu/Axivow/agent/internal/platform/windows"
)

const windowsChainTimeout = 20 * time.Second

type windowsExecutor struct{}

func newPlatformExecutor() Executor { return windowsExecutor{} }

func windowsGroup(chain string) string {
	return "AxivowEgress" + strings.ToUpper(chain[:1]) + chain[1:]
}

// ApplyChain 先校验并构建全部规则，再删除旧组。default-deny 或构建失败时
// 不产生任何改动（fail-safe，而不是先删后拒）。
func (windowsExecutor) ApplyChain(ctx context.Context, table string, chain Chain) (Result, error) {
	result := Result{OS: runtime.GOOS, Target: table}
	if err := ValidateChainForWindows(chain); err != nil {
		return result, err
	}
	group := windowsGroup(chain.Name)
	rules := windowsRules(chain.Rules)
	scripts, err := windows.BuildPowerShellRules(group, group, rules)
	if err != nil {
		return result, err
	}
	if err := deleteWindowsGroup(ctx, group); err != nil {
		result.RuleCount = 0
		return result, err
	}
	for i, script := range scripts {
		if err := runWindowsPowerShell(ctx, script); err != nil {
			return result, fmt.Errorf("Windows 防火墙规则可能已部分生效（%s，共 %d 条，失败于第 %d 条）: %w",
				group, len(scripts), i+1, err)
		}
	}
	result.RuleCount = len(rules)
	return result, nil
}

// Apply 先校验全部来源再修改规则组；任何校验失败都不删除旧规则。
func (windowsExecutor) Apply(ctx context.Context, table string, chains []Chain) (Result, error) {
	if err := validateChains(chains); err != nil {
		return Result{OS: runtime.GOOS, Target: table}, err
	}
	planned := map[string][]string{}
	for _, chain := range chains {
		if err := ValidateChainForWindows(chain); err != nil {
			return Result{OS: runtime.GOOS, Target: table}, err
		}
		group := windowsGroup(chain.Name)
		scripts, err := windows.BuildPowerShellRules(group, group, windowsRules(chain.Rules))
		if err != nil {
			return Result{OS: runtime.GOOS, Target: table}, err
		}
		planned[chain.Name] = scripts
	}
	result := Result{OS: runtime.GOOS, Target: table}
	for _, name := range []string{ChainYAML, ChainModel} {
		group := windowsGroup(name)
		if err := deleteWindowsGroup(ctx, group); err != nil {
			result.RuleCount = 0
			return result, err
		}
		for i, script := range planned[name] {
			if err := runWindowsPowerShell(ctx, script); err != nil {
				return result, fmt.Errorf("Windows 防火墙规则可能已部分生效（%s，共 %d 条，失败于第 %d 条）: %w",
					group, len(planned[name]), i+1, err)
			}
		}
		for _, chain := range chains {
			if chain.Name == name {
				result.RuleCount += len(windowsRules(chain.Rules))
			}
		}
	}
	return result, nil
}

// DeleteChain 删除单条来源规则组；其他来源不受影响。
func (windowsExecutor) DeleteChain(ctx context.Context, table, chain string) error {
	if !ValidChainName(chain) {
		return fmt.Errorf("出口链名 %q 无效", chain)
	}
	return deleteWindowsGroup(ctx, windowsGroup(chain))
}

// Delete 删除两条来源链对应的规则组；缺失视为成功。旧版本的单组前缀也一并清理。
func (windowsExecutor) Delete(ctx context.Context, table string) error {
	var firstErr error
	for _, name := range []string{ChainYAML, ChainModel} {
		if err := deleteWindowsGroup(ctx, windowsGroup(name)); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := runWindowsPowerShell(ctx, windowsDeleteLegacyScript()); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// List 返回两个规则组的非空摘要；没有规则时返回空字符串。
func (windowsExecutor) List(ctx context.Context, table string) (string, error) {
	var b strings.Builder
	for _, name := range []string{ChainYAML, ChainModel} {
		group := windowsGroup(name)
		out, err := windowsPowerShellOutput(ctx, windowsCountScript(group))
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(out) != "" && strings.TrimSpace(out) != "0" {
			b.WriteString(group)
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// windowsRules 过滤 loopback 规则（Windows 防火墙不处理 loopback，生成后
// 整次应用会失败）。
func windowsRules(compiled []CompiledRule) []windows.EgressRule {
	out := make([]windows.EgressRule, 0, len(compiled))
	for _, rule := range compiled {
		if rule.Comment == LoopbackComment {
			continue
		}
		cidr, ipv6, port, protocol, action, comment := ruleFields(rule)
		out = append(out, windows.EgressRule{
			CIDR:     cidr,
			IPv6:     ipv6,
			Port:     port,
			Protocol: protocol,
			Action:   action,
			Comment:  comment,
		})
	}
	return out
}

func deleteWindowsGroup(ctx context.Context, group string) error {
	if !windows.ValidName(group) {
		return fmt.Errorf("Windows 防火墙组名 %q 无效", group)
	}
	return runWindowsPowerShell(ctx, windowsDeleteGroupScript(group))
}

func runWindowsPowerShell(ctx context.Context, script string) error {
	_, err := windowsPowerShellOutput(ctx, script)
	return err
}

func windowsPowerShellOutput(ctx context.Context, script string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, windowsChainTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "powershell", "-NoProfile", "-NonInteractive", "-Command", script).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		lower := strings.ToLower(message)
		if strings.Contains(lower, "access is denied") || strings.Contains(lower, "requires elevation") ||
			strings.Contains(lower, "拒绝访问") || strings.Contains(lower, "需要提升") {
			return "", fmt.Errorf("%w: %s", platform.ErrPermissionDenied, message)
		}
		if strings.Contains(lower, "no msft_netfirewallrule") || strings.Contains(lower, "no matching") {
			return "", nil
		}
		return "", fmt.Errorf("powershell: %v: %s (script: %s)", err, message, script)
	}
	return string(out), nil
}
