//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

const (
	// DefaultEgressRuleGroup 是 Axivow 自有出站规则的 Windows 防火墙组名。
	// 删除只按该组进行，不会触碰其他产品的规则。
	DefaultEgressRuleGroup = "Axivow Egress"
	// DefaultEgressRulePrefix 是组内规则名的固定前缀。
	DefaultEgressRulePrefix = "AxivowEgress"

	// EgressRuleSetMarker 写在规则说明中，便于识别 Axivow 自有集合。
	EgressRuleSetMarker = "axivow-egress-v1"
)

const netshCommandTimeout = 10 * time.Second

var netshNamePattern = regexp.MustCompile(`^[A-Za-z0-9 ._-]+$`)

// EgressRule 是渲染 netsh 规则所需的纯数据。CIDR 为空表示默认拒绝
// （remoteip=any，匹配所有地址族）。
type EgressRule struct {
	CIDR     string
	IPv6     bool
	Port     int
	Protocol string
	Action   string
	Comment  string
}

// NetshCommand 是一条完整的 netsh 参数（不含 "netsh" 本身）。
type NetshCommand struct {
	Args []string
}

// ValidName 校验组名/规则名前缀，避免把任意文本写入防火墙规则元数据。
func ValidName(name string) bool {
	return strings.TrimSpace(name) != "" && netshNamePattern.MatchString(name)
}

// BuildAddRules 为每条规则生成幂等的 netsh add 命令。protocol=any 且指定端口
// 时展开为 tcp 与 udp 两条规则；默认拒绝使用 remoteip=any。
func BuildAddRules(group, prefix string, rules []EgressRule) ([]NetshCommand, error) {
	if !ValidName(group) {
		return nil, fmt.Errorf("Windows 防火墙组名 %q 无效", group)
	}
	if !ValidName(prefix) {
		return nil, fmt.Errorf("Windows 防火墙规则名前缀 %q 无效", prefix)
	}
	var commands []NetshCommand
	index := 0
	add := func(action, protocol, remoteIP string, port int) {
		index++
		name := prefix + "-" + strconv.Itoa(index)
		args := []string{
			"advfirewall", "firewall", "add", "rule",
			"name=" + name,
			"dir=out",
			"action=" + action,
			"protocol=" + protocol,
			"remoteip=" + remoteIP,
		}
		if port > 0 {
			args = append(args, "remoteport="+strconv.Itoa(port))
		}
		args = append(args, "group="+group, "enable=yes", "profile=any")
		commands = append(commands, NetshCommand{Args: args})
	}
	for _, rule := range rules {
		action := "allow"
		if rule.Action == "deny" {
			action = "block"
		}
		if rule.CIDR == "" {
			add(action, "any", "any", 0)
			continue
		}
		switch rule.Protocol {
		case "tcp", "udp":
			add(action, rule.Protocol, rule.CIDR, rule.Port)
		default: // any
			if rule.Port == 0 {
				add(action, "any", rule.CIDR, 0)
				continue
			}
			add(action, "tcp", rule.CIDR, rule.Port)
			add(action, "udp", rule.CIDR, rule.Port)
		}
	}
	return commands, nil
}

// DeleteRulesCommand 按组删除 Axivow 自有出站规则（幂等）。
func DeleteRulesCommand(group string) NetshCommand {
	return NetshCommand{Args: []string{
		"advfirewall", "firewall", "delete", "rule",
		"name=all", "dir=out", "group=" + group,
	}}
}

// ApplyEgress 幂等地替换 Axivow 出站规则：先按组删除旧规则，再逐条添加。
// Windows 防火墙没有事务，添加中途失败会返回错误并明确说明规则可能部分生效。
// 非管理员返回 permission_denied，不静默成功。
func ApplyEgress(ctx context.Context, group, prefix string, rules []EgressRule) error {
	if !isElevated() {
		return fmt.Errorf("%w: 应用 Windows 防火墙出口规则需要管理员权限", platform.ErrPermissionDenied)
	}
	commands, err := BuildAddRules(group, prefix, rules)
	if err != nil {
		return err
	}
	if err := runNetshDelete(ctx, group); err != nil {
		return fmt.Errorf("清理旧 Windows 防火墙规则失败: %w", err)
	}
	for _, command := range commands {
		if err := runNetsh(ctx, command.Args); err != nil {
			return fmt.Errorf("Windows 防火墙规则可能已部分生效（共 %d 条，失败于 %q）: %w",
				len(commands), ruleName(command.Args), err)
		}
	}
	return nil
}

// DeleteEgress 删除 Axivow 规则组；没有匹配规则时视为成功（幂等）。
func DeleteEgress(ctx context.Context, group string) error {
	if !isElevated() {
		return fmt.Errorf("%w: 清理 Windows 防火墙出口规则需要管理员权限", platform.ErrPermissionDenied)
	}
	if !ValidName(group) {
		return fmt.Errorf("Windows 防火墙组名 %q 无效", group)
	}
	return runNetshDelete(ctx, group)
}

func runNetshDelete(ctx context.Context, group string) error {
	err := runNetsh(ctx, DeleteRulesCommand(group).Args)
	if err == nil {
		return nil
	}
	// 没有匹配规则时 netsh 返回非零退出码并提示 No rules match。
	if strings.Contains(strings.ToLower(err.Error()), "no rules match") {
		return nil
	}
	return err
}

func runNetsh(ctx context.Context, args []string) error {
	ctx, cancel := context.WithTimeout(ctx, netshCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "netsh", args...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isNetshPermissionError(message) {
			return fmt.Errorf("%w: netsh: %s", platform.ErrPermissionDenied, message)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: 未找到 netsh", platform.ErrUnsupported)
		}
		return fmt.Errorf("netsh %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return nil
}

func isNetshPermissionError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "access is denied") ||
		strings.Contains(lower, "requires elevation") ||
		strings.Contains(lower, "需要提升") ||
		strings.Contains(message, "拒绝访问")
}

func ruleName(args []string) string {
	for _, arg := range args {
		if strings.HasPrefix(arg, "name=") {
			return strings.TrimPrefix(arg, "name=")
		}
	}
	return ""
}

var (
	shell32           = syscall.NewLazyDLL("shell32.dll")
	procIsUserAnAdmin = shell32.NewProc("IsUserAnAdmin")
)

// isElevated 返回当前进程是否已提升（管理员）。IsUserAnAdmin 只读取当前进程
// token，不修改系统状态。
func isElevated() bool {
	result, _, _ := procIsUserAnAdmin.Call()
	return result != 0
}
