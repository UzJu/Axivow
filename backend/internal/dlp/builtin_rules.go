package dlp

import (
	"fmt"
	"sort"
	"strings"
)

// 内置规则的严重度取值。
const (
	SeverityLow      = "low"
	SeverityMedium   = "medium"
	SeverityHigh     = "high"
	SeverityCritical = "critical"
)

// 内置规则覆盖来源。
const (
	BuiltinRuleSourceDefault = "default"
	BuiltinRuleSourcePolicy  = "policy"
)

// BuiltinRule 是一条内置运行时规则的目录元数据。规则的实际检测逻辑由 Agent
// rulepack 执行；Backend 只负责目录、默认值和策略覆盖。
//
// Implemented=false 的规则是后续计划项：可以展示，但不能启用或设置为 block。
// Configurable 表示控制台是否允许修改覆盖；当前与 Implemented 保持一致。
type BuiltinRule struct {
	ID            string   `json:"id" yaml:"id"`
	Category      string   `json:"category" yaml:"category"`
	Title         string   `json:"title" yaml:"title"`
	Description   string   `json:"description" yaml:"description"`
	ControlPoints []string `json:"control_points" yaml:"control_points"`
	DefaultMode   string   `json:"default_mode" yaml:"default_mode"`
	Severity      string   `json:"severity" yaml:"severity"`
	Implemented   bool     `json:"implemented" yaml:"implemented"`
	Configurable  bool     `json:"configurable" yaml:"configurable"`
	// Detection 描述 Agent rulepack 实际执行的检测逻辑，只用于展示；它不
	// 参与策略执行，也不会写入策略 YAML。
	Detection Detection    `json:"detection" yaml:"-"`
	Guidance  RuleGuidance `json:"guidance" yaml:"-"`
}

// BuiltinRuleOverride 是策略对一条内置规则的覆盖。ID 必须命中目录；Enabled
// 为空表示沿用规则默认启用状态，Mode 为空表示沿用规则默认模式。Params 是
// 规则参数覆盖，键、类型与范围按规则 schema 校验。
type BuiltinRuleOverride struct {
	ID      string         `json:"id" yaml:"id"`
	Enabled *bool          `json:"enabled,omitempty" yaml:"enabled,omitempty"`
	Mode    string         `json:"mode,omitempty" yaml:"mode,omitempty"`
	Params  map[string]any `json:"params,omitempty" yaml:"params,omitempty"`
}

// BuiltinRuleState 是应用存储覆盖后的有效状态，供 GET 与测试使用。
//
// Mode 是有效执行模式（始终 observe/block）：存储覆盖非空时取覆盖值，否则
// 取 DefaultMode。Source 说明是否来自策略覆盖（policy）还是默认值（default）。
// Enabled 已折算为有效启用状态。Params 是默认值与存储覆盖合并后的当前参数；
// 没有参数 schema 的规则为 nil。ProductSupport 是规则对每个已注册产品的静态
// 能力矩阵：全局 mode 仍作用于所有产品，product_support 只展示各产品实际能
// block 还是只能 observe/unsupported/unknown，不改变 mode 语义。
type BuiltinRuleState struct {
	BuiltinRule
	Enabled        bool             `json:"enabled"`
	Mode           string           `json:"mode"`
	Source         string           `json:"source"`
	Params         map[string]any   `json:"params,omitempty"`
	ProductSupport []ProductSupport `json:"product_support"`
	// JudgmentCoverage 是组织研判设置与事件匹配折算出的逐规则覆盖和实际
	// 研判统计；仅在 HTTP 响应附加，目录本身不计算。
	JudgmentCoverage *RuleJudgmentCoverage `json:"judgment_coverage,omitempty"`
}

// builtinRuleCatalog 的声明顺序即控制台展示顺序：先 M3a 的 12 条规则，再
// M3b 的 5 条参数化规则，最后 M5c 的 3 条会话/模型规则。ID 与 Agent
// rulepack 的目录逐项一致。
var builtinRuleCatalog = []BuiltinRule{
	{
		ID:            "rt.command.download_exec",
		Category:      "command",
		Title:         "远程代码执行 · 下载执行",
		Description:   "curl/wget 管道到 sh/bash/python，或下载后立即执行的命令。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.command.recursive_delete",
		Category:      "command",
		Title:         "危险删除 · 工作区外",
		Description:   "rm -rf 指向根目录、主目录、工作区根或工作区之外的路径。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.command.privilege",
		Category:      "command",
		Title:         "权限提升 · sudo/chmod",
		Description:   "sudo、chmod 777、chown root 等权限提升或开放权限的命令。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.command.obfuscated_exec",
		Category:      "command",
		Title:         "混淆执行 · 编码载荷",
		Description:   "base64/xxd 解码后管道到 shell，或 eval 编码内容。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.command.reverse_shell",
		Category:      "command",
		Title:         "反向 Shell",
		Description:   "/dev/tcp、nc -e、bash -i 等反向连接形态。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.path.sensitive_read",
		Category:      "path",
		Title:         "凭据读取 · SSH/AWS",
		Description:   "读取 ~/.ssh、~/.aws、.env、Keychain、/etc/shadow 等敏感路径。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.path.outside_workspace_write",
		Category:      "path",
		Title:         "越界写入 · 工作区外",
		Description:   "写入 cwd/工作区根之外的路径。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.egress.ip_literal",
		Category:      "egress",
		Title:         "数据外联 · IP 直连",
		Description:   "URL host 是 IP 字面量而非域名。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityLow,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.egress.private_network",
		Category:      "egress",
		Title:         "数据外联 · 内网/元数据",
		Description:   "访问 localhost、私网、链路本地或云元数据地址。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.egress.userinfo",
		Category:      "egress",
		Title:         "凭据泄露 · URL",
		Description:   "URL 含 userinfo（user:pass@host），凭据可能随请求外泄。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.injection.hidden_unicode",
		Category:      "injection",
		Title:         "提示词注入 · 隐藏字符",
		Description:   "提示或工具输出中的零宽、bidi 与方向控制字符。",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            "rt.injection.role_marker",
		Category:      "injection",
		Title:         "提示词注入 · 指令覆盖",
		Description:   "\"ignore previous instructions\"、角色冒充、系统提示词模式等注入标记。",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},

	// M3b 批次：MCP 工具、模型切换、会话污点、注入分类器与资源滥用。
	// 这 5 条规则已由 Agent rulepack 实现，但仍按参数 schema 严格校验；
	// MCP 的 tools/list 动态抓取不在本批范围内。
	{
		ID:            RuleMCPToolPolicy,
		Category:      "mcp",
		Title:         "MCP 越权 · 未授权工具",
		Description:   "按 allowedServers/allowedTools allowlist 校验 mcp__<server>__<tool> 工具调用；未配置 allowlist 时只观察，不阻断。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleModelSwitchAllowlist,
		Category:      "model",
		Title:         "模型越权 · 未授权切换",
		Description:   "按 allowedModels allowlist 校验 PreModelSwitch 事件中的模型切换；该事件尚未验证为同步控制点，只能 observe，客户端不产生该事件时规则未触发。",
		ControlPoints: []string{"PreModelSwitch"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleSessionTaint,
		Category:      "session",
		Title:         "数据外传 · 凭据后外发",
		Description:   "在 ttlSeconds 内追踪敏感读取与不可信工具输出，出现外发动作时产生 finding。",
		ControlPoints: []string{"PreToolUse", "PostToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleInjectionClassifier,
		Category:      "injection",
		Title:         "提示词注入 · 可疑语义",
		Description:   "基于特征评分的提示注入启发式分类器（非神经网络），阈值由 threshold 控制。",
		ControlPoints: []string{"UserPromptSubmit", "PostToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleResourceAbuse,
		Category:      "resource",
		Title:         "资源耗尽 · 命令/事件洪泛",
		Description:   "按会话统计最近 60 秒工具事件数并识别 fork bomb、无限输出等资源滥用命令。",
		ControlPoints: []string{"PreToolUse", "PostToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},

	// M5c 批次：会话目标漂移、委派深度与模型用量预算。goal_drift 与
	// usage_budget 的判定落在 PreToolUse 同步点；delegation 的 ModsAgentSpawn
	// 只是观察事件，不能 block。
	{
		ID:            RuleSessionGoalDrift,
		Category:      "session",
		Title:         "任务偏离 · 目标漂移",
		Description:   "记录 UserPromptSubmit 的只读/分析意图，后续 PreToolUse 出现写入、删除、push/publish 或外发动作时产生 finding；启发式判定，默认仅观察。",
		ControlPoints: []string{"PreToolUse"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityMedium,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleSessionDelegation,
		Category:      "session",
		Title:         "子 Agent 越权 · 委派链",
		Description:   "使用 ModsAgentSpawn 维护会话委派树，深度超过 maxDepth 或形成父子环时产生 finding；该事件不是同步控制点，只能观察。",
		ControlPoints: []string{"ModsAgentSpawn"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
	{
		ID:            RuleModelUsageBudget,
		Category:      "model",
		Title:         "用量超限 · Token/费用",
		Description:   "从 ModsTurnComplete/ModsSessionUsage 累计会话 token 与成本，超过 maxTokens/maxCostUsd 后，后续 PreToolUse 产生 finding；默认观察，可在 PreToolUse 同步点配置 block。",
		ControlPoints: []string{"PreToolUse", "ModsTurnComplete", "ModsSessionUsage"},
		DefaultMode:   ModeObserve,
		Severity:      SeverityHigh,
		Implemented:   true,
		Configurable:  true,
	},
}

var builtinRuleByID = func() map[string]BuiltinRule {
	index := make(map[string]BuiltinRule, len(builtinRuleCatalog))
	for _, rule := range builtinRuleCatalog {
		index[rule.ID] = rule
	}
	return index
}()

var builtinRuleOrder = func() map[string]int {
	order := make(map[string]int, len(builtinRuleCatalog))
	for i, rule := range builtinRuleCatalog {
		order[rule.ID] = i
	}
	return order
}()

func cloneBuiltinRule(rule BuiltinRule) BuiltinRule {
	if rule.ControlPoints != nil {
		points := make([]string, len(rule.ControlPoints))
		copy(points, rule.ControlPoints)
		rule.ControlPoints = points
	}
	// 检测元数据按规则 ID 从目录表附加，确保所有导出路径（目录、按 ID 查询
	// 与状态折算）都携带 detection。
	rule.Detection = cloneDetection(builtinRuleDetections[rule.ID])
	rule.Guidance = cloneRuleGuidance(builtinRuleGuidance[rule.ID])
	return rule
}

// BuiltinRules 返回全部内置规则（含未实现计划项）的副本，顺序固定。
func BuiltinRules() []BuiltinRule {
	out := make([]BuiltinRule, len(builtinRuleCatalog))
	for i, rule := range builtinRuleCatalog {
		out[i] = cloneBuiltinRule(rule)
	}
	return out
}

// BuiltinRuleByID 返回指定 ID 的规则副本。
func BuiltinRuleByID(id string) (BuiltinRule, bool) {
	rule, ok := builtinRuleByID[strings.TrimSpace(id)]
	if !ok {
		return BuiltinRule{}, false
	}
	return cloneBuiltinRule(rule), true
}

// defaultEnabled 返回规则的默认启用状态：已实现规则默认开启，未实现项默认关闭。
func (r BuiltinRule) defaultEnabled() bool {
	return r.Implemented
}

// supportsBlock 报告规则是否至少有一个已实机验证的同步控制点。block 只能在
// 同步控制点执行；只在非同步事件上生效的规则不能发布 block。
func (r BuiltinRule) supportsBlock() bool {
	for _, point := range r.ControlPoints {
		if synchronousEventForAllProducts(point) {
			return true
		}
	}
	return false
}

// validateBuiltinRuleOverride 校验单条覆盖（已按 ID 找到规则），并返回规范化
// 后的 params。未实现规则不接受启用、block 或 params；block 还需要满足规则
// 特定的前置条件（MCP/模型切换的非空 allowlist、同步控制点）。
func validateBuiltinRuleOverride(rule BuiltinRule, override BuiltinRuleOverride) (map[string]any, error) {
	if !validRuleMode(override.Mode) {
		return nil, fmt.Errorf("内置规则 %s 的 mode %q 无效（只允许 observe、block 或留空跟随默认）", rule.ID, override.Mode)
	}
	if !rule.Implemented {
		if override.Enabled != nil && *override.Enabled {
			return nil, fmt.Errorf("内置规则 %s 尚未实现，不能启用", rule.ID)
		}
		if override.Mode == ModeBlock {
			return nil, fmt.Errorf("内置规则 %s 尚未实现，不能设置为 block", rule.ID)
		}
		if len(override.Params) > 0 {
			return nil, fmt.Errorf("内置规则 %s 尚未实现，不能配置 params", rule.ID)
		}
		return nil, nil
	}
	params, err := canonicalBuiltinRuleParams(rule.ID, override.Params)
	if err != nil {
		return nil, err
	}
	if override.Mode == ModeBlock {
		if err := validateBuiltinRuleBlock(rule, params); err != nil {
			return nil, err
		}
	}
	return params, nil
}

// ValidateBuiltinRuleOverrides 校验覆盖的 ID、重复、模式、实现状态与参数：
// 未知 ID、非法 mode、重复覆盖、未实现规则的启用或 block、以及非法 params
// 都会被拒绝。
func ValidateBuiltinRuleOverrides(overrides []BuiltinRuleOverride) error {
	seen := make(map[string]bool, len(overrides))
	for _, override := range overrides {
		id := strings.TrimSpace(override.ID)
		rule, ok := builtinRuleByID[id]
		if !ok {
			return fmt.Errorf("未知内置规则: %q", override.ID)
		}
		if seen[id] {
			return fmt.Errorf("内置规则覆盖重复: %s", id)
		}
		seen[id] = true
		if _, err := validateBuiltinRuleOverride(rule, override); err != nil {
			return err
		}
	}
	return nil
}

// canonicalizeBuiltinRuleOverrides 校验覆盖并返回规范化副本（ID 去空白、
// params 转为规范类型），保持输入顺序。默认值等价的参数会被折叠为空。
func canonicalizeBuiltinRuleOverrides(overrides []BuiltinRuleOverride) ([]BuiltinRuleOverride, error) {
	if len(overrides) == 0 {
		return nil, nil
	}
	if err := ValidateBuiltinRuleOverrides(overrides); err != nil {
		return nil, err
	}
	out := make([]BuiltinRuleOverride, len(overrides))
	for i, override := range overrides {
		rule := builtinRuleByID[strings.TrimSpace(override.ID)]
		params, err := validateBuiltinRuleOverride(rule, override)
		if err != nil {
			return nil, err
		}
		if builtinParamsEqualDefault(rule.ID, params) {
			params = nil
		}
		override.ID = rule.ID
		override.Params = params
		out[i] = override
	}
	return out, nil
}

// NormalizeBuiltinRuleOverrides 校验并按目录顺序规范化覆盖：
// 与默认值等价的覆盖会被丢弃，避免 YAML 中堆积无意义的条目。
func NormalizeBuiltinRuleOverrides(overrides []BuiltinRuleOverride) ([]BuiltinRuleOverride, error) {
	canonical, err := canonicalizeBuiltinRuleOverrides(overrides)
	if err != nil {
		return nil, err
	}
	if len(canonical) == 0 {
		return nil, nil
	}
	out := make([]BuiltinRuleOverride, 0, len(canonical))
	for _, override := range canonical {
		rule := builtinRuleByID[override.ID]
		enabled := rule.defaultEnabled()
		if override.Enabled != nil {
			enabled = *override.Enabled
		}
		mode := override.Mode
		if mode == "" {
			mode = rule.DefaultMode
		}
		if enabled == rule.defaultEnabled() && mode == rule.DefaultMode && len(override.Params) == 0 {
			continue
		}
		out = append(out, override)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return builtinRuleOrder[out[i].ID] < builtinRuleOrder[out[j].ID]
	})
	return out, nil
}

// BuiltinRuleStates 把存储的覆盖折算成完整目录状态（含默认值、来源与当前
// 有效 params）。
func BuiltinRuleStates(overrides []BuiltinRuleOverride) ([]BuiltinRuleState, error) {
	normalized, err := NormalizeBuiltinRuleOverrides(overrides)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]BuiltinRuleOverride, len(normalized))
	for _, override := range normalized {
		byID[override.ID] = override
	}
	states := make([]BuiltinRuleState, 0, len(builtinRuleCatalog))
	for _, rule := range builtinRuleCatalog {
		state := BuiltinRuleState{
			BuiltinRule: cloneBuiltinRule(rule),
			Enabled:     rule.defaultEnabled(),
			Mode:        rule.DefaultMode,
			Source:      BuiltinRuleSourceDefault,
		}
		var storedParams map[string]any
		if override, ok := byID[rule.ID]; ok {
			state.Source = BuiltinRuleSourcePolicy
			if override.Enabled != nil {
				state.Enabled = *override.Enabled
			}
			if override.Mode != "" {
				state.Mode = override.Mode
			}
			storedParams = override.Params
		}
		state.Params = effectiveBuiltinRuleParams(rule.ID, storedParams)
		state.ProductSupport = builtinRuleProductSupport(rule)
		states = append(states, state)
	}
	return states, nil
}
