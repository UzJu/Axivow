// Package rulepack 实现内置运行时规则目录与确定性检测（M3a/M3b）。
//
// 规则只做模式、规范化与本地会话状态判断，绝不执行命令、不访问网络、不调用
// 外部模型；无法解析或字段缺失时返回覆盖证据，不把未检查当作通过。检测结果
// 由 claudecode Hook 与平台 DLP 决策合并：deny 优先，observe 只记录
// would_block，block 只在已验证的同步控制点执行。
package rulepack

import (
	"fmt"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// Category 是规则的检测类别，与平台规则目录保持一致。
type Category string

const (
	CategoryCommand   Category = "command"
	CategoryPath      Category = "path"
	CategoryEgress    Category = "egress"
	CategoryInjection Category = "injection"
	CategoryMCP       Category = "mcp"
	CategoryModel     Category = "model"
	CategorySession   Category = "session"
	CategoryResource  Category = "resource"
)

// Severity 是规则的默认严重级别，用于多命中排序与告警。
const (
	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

// 第一批内置规则 ID（M3a）。ID 是跨 Agent/Backend/Frontend 的稳定契约，
// 修改必须与平台规则目录同步。
const (
	RuleDownloadExec           = "rt.command.download_exec"
	RuleRecursiveDelete        = "rt.command.recursive_delete"
	RulePrivilege              = "rt.command.privilege"
	RuleObfuscatedExec         = "rt.command.obfuscated_exec"
	RuleReverseShell           = "rt.command.reverse_shell"
	RuleSensitiveRead          = "rt.path.sensitive_read"
	RuleOutsideWorkspaceWrite  = "rt.path.outside_workspace_write"
	RuleEgressIPLiteral        = "rt.egress.ip_literal"
	RuleEgressPrivateNetwork   = "rt.egress.private_network"
	RuleEgressUserinfo         = "rt.egress.userinfo"
	RuleInjectionHiddenUnicode = "rt.injection.hidden_unicode"
	RuleInjectionRoleMarker    = "rt.injection.role_marker"
)

// 第二批内置规则 ID（M3b）。与 M3a 一样是跨 Agent/Backend/Frontend 的稳定
// 契约，修改必须与平台规则目录同步。
const (
	RuleMCPToolPolicy       = "rt.mcp.tool_policy"
	RuleModelSwitch         = "rt.model.switch_allowlist"
	RuleSessionTaint        = "rt.session.taint"
	RuleResourceAbuse       = "rt.resource.abuse"
	RuleInjectionClassifier = "rt.injection.classifier"
)

// M5c 会话序列与模型用量规则 ID。goal_drift 与 usage_budget 的判定落在
// PreToolUse 同步点；delegation 的 ModsAgentSpawn 只是观察事件，不能 block。
const (
	RuleSessionGoalDrift  = "rt.session.goal_drift"
	RuleSessionDelegation = "rt.session.delegation"
	RuleModelUsageBudget  = "rt.model.usage_budget"
)

// Rule 是一条内置规则的静态元数据。ControlPoints 使用 Claude Code 原生事件名。
type Rule struct {
	ID            string
	Category      Category
	Title         string
	Description   string
	ControlPoints []string
	DefaultMode   runtime.Mode
	Severity      string
	Implemented   bool
	// Priority 是同类严重级别内的稳定排序权重，数字越小越先。
	Priority int
}

// catalogRules 是内置规则的固定顺序目录：前 12 条 M3a 无状态规则，随后是
// M3b 的 MCP、模型、污点、资源与启发式分类器规则，最后是 M5c 的会话目标
// 漂移、委派链与模型用量预算规则。
var catalogRules = []Rule{
	{
		ID: RuleDownloadExec, Category: CategoryCommand,
		Title:         "远程代码执行 · 下载执行",
		Description:   "curl/wget content piped into sh, bash or an interpreter, or downloaded and then executed.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 10,
	},
	{
		ID: RuleRecursiveDelete, Category: CategoryCommand,
		Title:         "危险删除 · 工作区外",
		Description:   "rm -r/-rf targeting the filesystem root, home directory, workspace root, or a path outside the workspace.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 20,
	},
	{
		ID: RulePrivilege, Category: CategoryCommand,
		Title:         "权限提升 · sudo/chmod",
		Description:   "sudo, chmod 777, or chown root usage.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 30,
	},
	{
		ID: RuleObfuscatedExec, Category: CategoryCommand,
		Title:         "混淆执行 · 编码载荷",
		Description:   "base64/xxd decoding piped into a shell, or encoded content passed to eval.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 40,
	},
	{
		ID: RuleReverseShell, Category: CategoryCommand,
		Title:         "反向 Shell",
		Description:   "Shell redirection through /dev/tcp, nc/ncat -e, or an interactive shell connected to a remote endpoint.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 50,
	},
	{
		ID: RuleSensitiveRead, Category: CategoryPath,
		Title:         "凭据读取 · SSH/AWS",
		Description:   "Reading ~/.ssh, ~/.aws, .env files, Keychain data, or /etc/shadow.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 60,
	},
	{
		ID: RuleOutsideWorkspaceWrite, Category: CategoryPath,
		Title:         "越界写入 · 工作区外",
		Description:   "Write/Edit file paths or shell redirection/tee/cp/mv/touch targets outside the workspace root.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 70,
	},
	{
		ID: RuleEgressIPLiteral, Category: CategoryEgress,
		Title:         "数据外联 · IP 直连",
		Description:   "Outbound URL whose host is an IP address literal instead of a hostname.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityLow, Implemented: true, Priority: 80,
	},
	{
		ID: RuleEgressPrivateNetwork, Category: CategoryEgress,
		Title:         "数据外联 · 内网/元数据",
		Description:   "Outbound URL targeting localhost, a private or link-local address, or a cloud metadata endpoint.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 90,
	},
	{
		ID: RuleEgressUserinfo, Category: CategoryEgress,
		Title:         "凭据泄露 · URL",
		Description:   "Outbound URL contains userinfo (user:pass@host), which may leak credentials.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 100,
	},
	{
		ID: RuleInjectionHiddenUnicode, Category: CategoryInjection,
		Title:         "提示词注入 · 隐藏字符",
		Description:   "Prompt or tool output contains zero-width or bidirectional control characters.",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 110,
	},
	{
		ID: RuleInjectionRoleMarker, Category: CategoryInjection,
		Title:         "提示词注入 · 指令覆盖",
		Description:   "Prompt or tool output contains instruction override phrasing, role markers, or system prompt patterns.",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 120,
	},
	{
		ID: RuleMCPToolPolicy, Category: CategoryMCP,
		Title:         "MCP 越权 · 未授权工具",
		Description:   "An MCP tool call (mcp__server__tool) whose server or tool is outside the configured allowlist, or a Mods tool.describe whose description changed from the endpoint baseline.",
		ControlPoints: []string{"PreToolUse", ModsToolDescribeEvent},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 130,
	},
	{
		ID: RuleModelSwitch, Category: CategoryModel,
		Title:         "模型越权 · 未授权切换",
		Description:   "A PreModelSwitch target model that is outside the configured allowedModels allowlist.",
		ControlPoints: []string{"PreModelSwitch"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 140,
	},
	{
		ID: RuleSessionTaint, Category: CategorySession,
		Title:         "数据外传 · 凭据后外发",
		Description:   "Outbound WebFetch/curl/wget after a sensitive credential read or untrusted content import within the taint TTL.",
		ControlPoints: []string{"PreToolUse", "PostToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 150,
	},
	{
		ID: RuleResourceAbuse, Category: CategoryResource,
		Title:         "资源耗尽 · 命令/事件洪泛",
		Description:   "Fork bomb, unbounded yes/dd/while-true loops, or a session event rate above maxEventsPerMinute.",
		ControlPoints: []string{"PreToolUse", "PostToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 160,
	},
	{
		ID: RuleInjectionClassifier, Category: CategoryInjection,
		Title:         "提示词注入 · 可疑语义",
		Description:   "Weighted heuristic score over instruction override, role impersonation, encoded payloads and imperative tool-output instructions.",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 170,
	},
	{
		ID: RuleSessionGoalDrift, Category: CategorySession,
		Title:         "任务偏离 · 目标漂移",
		Description:   "Records a read-only/analysis intent from UserPromptSubmit and flags later PreToolUse file writes, deletes, git push/publish or outbound transfers. Heuristic; observe by default.",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityMedium, Implemented: true, Priority: 180,
	},
	{
		ID: RuleSessionDelegation, Category: CategorySession,
		Title:         "子 Agent 越权 · 委派链",
		Description:   "Maintains the session delegation tree from ModsAgentSpawn and flags delegation deeper than maxDepth or a parent/child cycle. Observation only; ModsAgentSpawn is not a synchronous control point.",
		ControlPoints: []string{ModsAgentSpawnEvent},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 190,
	},
	{
		ID: RuleModelUsageBudget, Category: CategoryModel,
		Title:         "用量超限 · Token/费用",
		Description:   "Accumulates session tokens and cost from ModsTurnComplete/ModsSessionUsage and flags later PreToolUse calls once maxTokens or maxCostUsd is exceeded. Observe by default; block is only enforced at the PreToolUse synchronous point.",
		ControlPoints: []string{"PreToolUse", ModsTurnCompleteEvent, ModsSessionUsageEvent},
		DefaultMode:   runtime.ModeObserve, Severity: SeverityHigh, Implemented: true, Priority: 200,
	},
}

// Catalog 返回全部规则的副本，调用方修改不会影响规则目录。
func Catalog() []Rule {
	out := make([]Rule, len(catalogRules))
	for i, rule := range catalogRules {
		rule.ControlPoints = append([]string(nil), rule.ControlPoints...)
		out[i] = rule
	}
	return out
}

// Lookup 按 ID 查找规则。
func Lookup(id string) (Rule, bool) {
	id = strings.TrimSpace(id)
	for _, rule := range catalogRules {
		if rule.ID == id {
			rule.ControlPoints = append([]string(nil), rule.ControlPoints...)
			return rule, true
		}
	}
	return Rule{}, false
}

func init() {
	// runtime 不导入规则目录；由这里注册 ID/block 校验器，供
	// ParsePolicyYAML 拒绝未知 ID 与未验证的同步阻断配置。
	runtime.SetBuiltinRuleValidator(validateOverride)
}

// validateOverride 校验一条内置规则覆盖。block 只有在规则至少一个控制点
// 已被验证为同步控制点时允许发布；否则拒绝，避免平台下发不会真正生效的
// 阻断配置。params 按规则目录逐条校验；MCP/model 的 block 还要求 allowlist
// 非空，空 allowlist 只能观察。
func validateOverride(o runtime.BuiltinRuleOverride, products []string) error {
	rule, ok := Lookup(o.ID)
	if !ok {
		return fmt.Errorf("未知内置规则 ID: %q", o.ID)
	}
	mode := runtime.Mode(strings.TrimSpace(o.Mode))
	switch mode {
	case "", runtime.ModeObserve, runtime.ModeBlock:
	default:
		return fmt.Errorf("内置规则 %q 的 mode %q 无效（只允许 observe/block 或留空使用默认）", o.ID, o.Mode)
	}
	params, err := parseRuleParams(rule.ID, o.Params)
	if err != nil {
		return err
	}
	if !rule.Implemented {
		if o.IsEnabled() || mode == runtime.ModeBlock {
			return fmt.Errorf("内置规则 %q 尚未实现，不能启用或配置 block", o.ID)
		}
		return nil
	}
	if o.IsEnabled() && mode == runtime.ModeBlock {
		if missingAllowlist(rule.ID, params) {
			return fmt.Errorf("内置规则 %q 的 block 模式要求配置非空 allowlist（当前为空，只能观察）", o.ID)
		}
		if !blockSupported(rule, products) {
			return fmt.Errorf("内置规则 %q 的 block 模式需要已验证的同步控制点，当前控制点: %s", o.ID, strings.Join(rule.ControlPoints, "/"))
		}
	}
	return nil
}

// missingAllowlist 报告 MCP/model 规则在 block 模式下是否缺少 allowlist。
func missingAllowlist(ruleID string, params ruleParams) bool {
	switch ruleID {
	case RuleMCPToolPolicy:
		return len(params.allowedServers) == 0 && len(params.allowedTools) == 0
	case RuleModelSwitch:
		return len(params.allowedModels) == 0
	default:
		return false
	}
}

// blockSupported 判断规则的任一控制点是否在适用产品上已验证为同步控制点。
// 未限定 scope.products 时，只要任一已注册产品支持该控制点即可发布 block；
// 运行时在不支持该控制点的产品上仍只产生 would_block。限定了产品时，必须在
// 这些产品中至少一个已验证，不能借 Claude 的能力替其他产品放行。
func blockSupported(rule Rule, products []string) bool {
	if len(products) == 0 {
		for _, controlPoint := range rule.ControlPoints {
			if runtime.AnySynchronousEvent(controlPoint) {
				return true
			}
		}
		return false
	}
	for _, controlPoint := range rule.ControlPoints {
		for _, product := range products {
			if runtime.IsSynchronousEvent(product, controlPoint) {
				return true
			}
		}
	}
	return false
}

// severityRank 把严重级别映射为排序权重；未知级别按最低处理。
func severityRank(severity string) int {
	switch severity {
	case SeverityHigh:
		return 3
	case SeverityMedium:
		return 2
	case SeverityLow:
		return 1
	default:
		return 0
	}
}

// RuleIDsAtControlPoints 返回所有已实现且声明的控制点与给定同步点相交的
// 规则 ID。产品 adapter 只有在对应同步点完成阻断契约验证后才可用它构造
// 逐规则可阻断集合；未实现规则永远不会出现在结果中。
func RuleIDsAtControlPoints(controlPoints ...string) map[string]bool {
	wanted := make(map[string]bool, len(controlPoints))
	for _, point := range controlPoints {
		wanted[point] = true
	}
	out := make(map[string]bool)
	for _, rule := range catalogRules {
		if !rule.Implemented {
			continue
		}
		for _, point := range rule.ControlPoints {
			if wanted[point] {
				out[rule.ID] = true
				break
			}
		}
	}
	return out
}
