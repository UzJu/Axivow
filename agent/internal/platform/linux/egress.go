//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// DefaultEgressTable 是 Axivow 独占的 nftables 表名，不修改任何已有表。
const DefaultEgressTable = "axivow_egress"

// EgressRuleSetMarker 写在规则文件首行，便于在系统规则中识别 Axivow 自有集合。
const EgressRuleSetMarker = "axivow-egress-v1"

const nftCommandTimeout = 5 * time.Second

var tableNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// EgressRule 是渲染 nftables 规则所需的纯数据。CIDR 为空表示默认拒绝
// （匹配所有地址族）。
type EgressRule struct {
	CIDR     string
	IPv6     bool
	Port     int
	Protocol string
	Action   string
	Comment  string
}

// ValidTableName 校验表名，防止把任意文本插入 nft 规则脚本。
func ValidTableName(table string) bool {
	return tableNamePattern.MatchString(table)
}

// RenderNFTRules 生成单次 nft 事务脚本：先确保表存在、删除旧表、重建表与链，
// 因此 apply 是原子的；脚本解析或执行失败时不会破坏已有规则。
func RenderNFTRules(table string, rules []EgressRule) (string, error) {
	if !ValidTableName(table) {
		return "", fmt.Errorf("nft 表名 %q 无效（只允许字母、数字和下划线）", table)
	}
	var b strings.Builder
	b.WriteString("#!/usr/sbin/nft -f\n")
	b.WriteString("# " + EgressRuleSetMarker + "\n")
	b.WriteString("add table inet " + table + "\n")
	b.WriteString("delete table inet " + table + "\n")
	b.WriteString("table inet " + table + " {\n")
	b.WriteString("\tchain output {\n")
	b.WriteString("\t\ttype filter hook output priority 0; policy accept;\n")
	for _, rule := range rules {
		for _, line := range renderNFTRule(rule) {
			b.WriteString("\t\t")
			b.WriteString(line)
			if rule.Comment != "" {
				b.WriteString(" # " + rule.Comment)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\t}\n")
	b.WriteString("}\n")
	return b.String(), nil
}

func renderNFTRule(rule EgressRule) []string {
	action := "accept"
	if rule.Action == "deny" {
		action = "drop"
	}
	if rule.CIDR == "" {
		// 默认拒绝：不限定地址族/协议。
		return []string{action}
	}
	base := "ip daddr " + rule.CIDR
	if rule.IPv6 {
		base = "ip6 daddr " + rule.CIDR
	}
	switch rule.Protocol {
	case "tcp", "udp":
		line := base + " meta l4proto " + rule.Protocol
		if rule.Port > 0 {
			line += " " + rule.Protocol + " dport " + strconv.Itoa(rule.Port)
		}
		return []string{line + " " + action}
	default: // any
		if rule.Port == 0 {
			return []string{base + " " + action}
		}
		port := strconv.Itoa(rule.Port)
		return []string{
			base + " meta l4proto tcp tcp dport " + port + " " + action,
			base + " meta l4proto udp udp dport " + port + " " + action,
		}
	}
}

// NFTApplyArgs 返回执行规则脚本的参数。
func NFTApplyArgs(rulesPath string) []string {
	return []string{"-f", rulesPath}
}

// NFTDeleteArgs 返回删除 Axivow 表的参数。
func NFTDeleteArgs(table string) []string {
	return []string{"delete", "table", "inet", table}
}

// NFTListArgs 返回列出 Axivow 表的参数，用于应用后校验。
func NFTListArgs(table string) []string {
	return []string{"list", "table", "inet", table}
}

// ApplyEgress 在单个 nft 事务中替换 Axivow 表。需要 root；失败时返回明确错误，
// nft 事务失败不会破坏已有表。
func ApplyEgress(ctx context.Context, table string, rules []EgressRule) error {
	if err := requireRoot("应用 nftables 出口规则"); err != nil {
		return err
	}
	script, err := RenderNFTRules(table, rules)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "axivow-egress-*.nft")
	if err != nil {
		return fmt.Errorf("创建 nft 规则临时文件: %w", err)
	}
	path := file.Name()
	defer os.Remove(path)
	if err := file.Chmod(0o600); err != nil {
		file.Close()
		return fmt.Errorf("设置 nft 规则临时文件权限: %w", err)
	}
	if _, err := file.WriteString(script); err != nil {
		file.Close()
		return fmt.Errorf("写入 nft 规则: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("关闭 nft 规则临时文件: %w", err)
	}
	if err := runNFT(ctx, NFTApplyArgs(path)...); err != nil {
		return fmt.Errorf("应用 nft 表 %q 失败（已有规则保持不变）: %w", table, err)
	}
	out, err := runNFTOutput(ctx, NFTListArgs(table)...)
	if err != nil {
		return fmt.Errorf("校验 nft 表 %q 失败: %w", table, err)
	}
	if len(rules) > 0 && strings.TrimSpace(out) == "" {
		return fmt.Errorf("nft 表 %q 应用后没有生效规则", table)
	}
	return nil
}

// DeleteEgress 删除 Axivow 表；表不存在视为成功（幂等）。
func DeleteEgress(ctx context.Context, table string) error {
	if err := requireRoot("清理 nftables 出口规则"); err != nil {
		return err
	}
	if !ValidTableName(table) {
		return fmt.Errorf("nft 表名 %q 无效", table)
	}
	ctx, cancel := context.WithTimeout(ctx, nftCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nft", NFTDeleteArgs(table)...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if strings.Contains(message, "No such file or directory") {
			return nil
		}
		if isNFTPermissionError(message) {
			return fmt.Errorf("%w: nft: %s", platform.ErrPermissionDenied, message)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: 未找到 nft", platform.ErrUnsupported)
		}
		return fmt.Errorf("删除 nft 表 %q 失败: %v: %s", table, err, message)
	}
	return nil
}

func requireRoot(action string) error {
	if os.Geteuid() == 0 {
		return nil
	}
	return fmt.Errorf("%w: %s需要 root 权限", platform.ErrPermissionDenied, action)
}

func runNFT(ctx context.Context, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, nftCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nft", args...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isNFTPermissionError(message) {
			return fmt.Errorf("%w: nft: %s", platform.ErrPermissionDenied, message)
		}
		if errors.Is(err, exec.ErrNotFound) {
			return fmt.Errorf("%w: 未找到 nft", platform.ErrUnsupported)
		}
		return fmt.Errorf("nft %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return nil
}

func runNFTOutput(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, nftCommandTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "nft", args...).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if isNFTPermissionError(message) {
			return "", fmt.Errorf("%w: nft: %s", platform.ErrPermissionDenied, message)
		}
		return "", fmt.Errorf("nft %s: %v: %s", strings.Join(args, " "), err, message)
	}
	return string(out), nil
}

func isNFTPermissionError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "operation not permitted") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "you must be root")
}
