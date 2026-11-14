package egress

import (
	"context"
	"fmt"
	"regexp"

	"github.com/UzJu/Axivow/agent/internal/platform"
)

// DefaultTable 是 Axivow 独占的系统防火墙表/锚点前缀。D3=B 只保留一个表，
// 表内按来源拆成多条 chain，所有写入都由上层的 egress.Coordinator 串行化。
const DefaultTable = "axivow_egress"

// 表内链名。只有 yaml 链允许 default-deny；model 链只表达显式拒绝/放行。
const (
	ChainYAML  = "yaml_out"
	ChainModel = "model_out"
)

var chainNamePattern = regexp.MustCompile(`^[A-Za-z0-9_]+$`)

// ValidChainName 校验链/组名，防止把任意文本插入防火墙命令。
func ValidChainName(name string) bool {
	return chainNamePattern.MatchString(name)
}

// Chain 是一条来源链的完整规则集。Rules 的顺序与 Compile 的输出一致：
// 拒绝优先、保护规则在前、默认拒绝最后。
type Chain struct {
	Name  string
	Rules []CompiledRule
}

// Executor 是各 OS 统一的多链执行接口。Apply 整体替换 table；ApplyChain 只
// 替换单个来源的链，绝不能删除其他来源；DeleteChain 只删除单条来源链；
// Delete 删除 Axivow 自有 table；List 返回 table 内容，不存在时返回空字符串。
type Executor interface {
	Apply(ctx context.Context, table string, chains []Chain) (Result, error)
	ApplyChain(ctx context.Context, table string, chain Chain) (Result, error)
	DeleteChain(ctx context.Context, table, chain string) error
	Delete(ctx context.Context, table string) error
	List(ctx context.Context, table string) (string, error)
}

// NewExecutor 返回当前 OS 的执行器；未实现的平台返回 ErrUnsupported。
func NewExecutor() Executor {
	return newPlatformExecutor()
}

// flatRules 把多条链的规则展平，供需要单规则的旧实现和计数使用。
func flatRules(chains []Chain) []CompiledRule {
	total := 0
	for _, chain := range chains {
		total += len(chain.Rules)
	}
	out := make([]CompiledRule, 0, total)
	for _, chain := range chains {
		out = append(out, chain.Rules...)
	}
	return out
}

// ruleFields 是 CompiledRule 的平台无关字段，供各 OS 适配为本地规则类型。
func ruleFields(rule CompiledRule) (cidr string, ipv6 bool, port int, protocol, action, comment string) {
	if rule.Network != nil {
		cidr = rule.Network.String()
		ipv6 = rule.Network.IP.To4() == nil
	}
	return cidr, ipv6, rule.Port, string(rule.Protocol), string(rule.Action), rule.Comment
}

// validateChains 统一校验链名和默认拒绝位置，避免各 OS 实现重复。
func validateChains(chains []Chain) error {
	seen := map[string]bool{}
	for _, chain := range chains {
		if !ValidChainName(chain.Name) {
			return fmt.Errorf("出口链名 %q 无效（只允许字母、数字和下划线）", chain.Name)
		}
		if seen[chain.Name] {
			return fmt.Errorf("出口链名 %q 重复", chain.Name)
		}
		seen[chain.Name] = true
	}
	return nil
}

// ValidateChainForWindows 在删除任何旧规则前校验规则是否可由 Windows
// 防火墙表达；default-deny 会锁死 Agent，必须提前拒绝（fail-safe）。
func ValidateChainForWindows(chain Chain) error {
	if !ValidChainName(chain.Name) {
		return fmt.Errorf("出口链名 %q 无效（只允许字母、数字和下划线）", chain.Name)
	}
	for _, rule := range chain.Rules {
		if rule.Comment == DefaultDenyComment || (rule.Network == nil && rule.Action == ActionDeny) {
			return fmt.Errorf("%w: Windows netsh 出站规则无法安全表达 default_action=deny（block 优先于 allow，会锁死 Agent）；请改用显式 deny 规则", platform.ErrUnsupported)
		}
	}
	return nil
}
