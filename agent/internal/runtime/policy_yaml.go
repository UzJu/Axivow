package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"
)

// policyFile is the documented RuntimePolicy YAML shape (apiVersion: axivow/v1).
// 结构必须覆盖文档中允许的字段，否则 KnownFields 会把合法文档误判为未知字段。
type policyFile struct {
	APIVersion string         `yaml:"apiVersion"`
	Kind       string         `yaml:"kind"`
	Metadata   policyMetadata `yaml:"metadata"`
	Spec       policySpec     `yaml:"spec"`
}

type policyMetadata struct {
	Name string `yaml:"name"`
}

// policySpec 是单段策略的文档形状。旧 RuntimePolicy 与 RuntimePolicyBundle
// 的 runtime/sensitive section 共用该结构：bundle section 通过 version 字段
// 携带分类修订；旧策略的 version 直接来自 PolicySnapshot。
type policySpec struct {
	Version string `yaml:"version"`
	Mode    string `yaml:"mode"`
	Scope   struct {
		Groups   []string `yaml:"groups"`
		Products []string `yaml:"products"`
	} `yaml:"scope"`
	FailureMode string         `yaml:"failureMode"`
	Detectors   []DetectorSpec `yaml:"detectors"`
	Rules       []policyRule   `yaml:"rules"`
	// BuiltinRules 覆盖内置运行时规则；未列出的规则使用默认值。旧策略没有
	// 该字段时行为完全不变。
	BuiltinRules []policyBuiltinRule `yaml:"builtinRules"`
	// CaptureOriginal 为 true 时，DLP 在脱敏前保存命中原文样本（截断）并随
	// 事件元数据上报，供有权限的控制台用户查看“脱敏前”内容。
	CaptureOriginal bool `yaml:"captureOriginal"`
	// Judgment 是 bundle runtime section 的同步研判配置；旧策略没有该字段，
	// 保持纯本地确定性路径。
	Judgment *policyJudgmentSpec `yaml:"judgment"`
}

type policyJudgmentSpec struct {
	Sync policyJudgmentSyncSpec `yaml:"sync"`
}

type policyJudgmentSyncSpec struct {
	Enabled            bool     `yaml:"enabled"`
	Events             []string `yaml:"events"`
	TimeoutMS          int      `yaml:"timeout_ms"`
	MinConfidence      float64  `yaml:"min_confidence"`
	FailureMode        string   `yaml:"failure_mode"`
	RiskBlockThreshold float64  `yaml:"risk_block_threshold"`
	CanaryPercent      int      `yaml:"canary_percent"`
	Shadow             bool     `yaml:"shadow"`
}

type policyRule struct {
	ID       string `yaml:"id"`
	Priority int    `yaml:"priority"`
	When     struct {
		Event    string `yaml:"event"`
		Field    string `yaml:"field"`
		Detector string `yaml:"detector"`
	} `yaml:"when"`
	Then struct {
		Action      string `yaml:"action"`
		Mode        string `yaml:"mode"`
		Replacement string `yaml:"replacement"`
	} `yaml:"then"`
}

// policyBuiltinRule 是 spec.builtinRules 的文档形状。Enabled 用指针区分
// “未填写（默认启用）”和“显式关闭”。Params 是规则专属参数，具体键与
// 类型由规则目录逐条校验。
type policyBuiltinRule struct {
	ID      string         `yaml:"id"`
	Enabled *bool          `yaml:"enabled"`
	Mode    string         `yaml:"mode"`
	Params  map[string]any `yaml:"params"`
}

// normalizeBuiltinRuleOverrides 校验并规范化内置规则覆盖：ID 去空白且不能
// 重复，mode 只允许 observe/block/空，未知 ID 与不安全的 block 配置由规则
// 目录校验器拒绝。空列表返回 nil，保持旧策略行为不变。
func normalizeBuiltinRuleOverrides(specs []policyBuiltinRule, products []string) ([]BuiltinRuleOverride, error) {
	if len(specs) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(specs))
	out := make([]BuiltinRuleOverride, 0, len(specs))
	for i, spec := range specs {
		id := strings.TrimSpace(spec.ID)
		if id == "" {
			return nil, fmt.Errorf("第 %d 条内置规则覆盖缺少 id", i+1)
		}
		if seen[id] {
			return nil, fmt.Errorf("内置规则 %q 重复出现", id)
		}
		seen[id] = true
		override := BuiltinRuleOverride{
			ID:      id,
			Enabled: spec.Enabled,
			Mode:    strings.TrimSpace(spec.Mode),
			Params:  spec.Params,
		}
		if err := validateBuiltinOverride(override, products); err != nil {
			return nil, err
		}
		out = append(out, override)
	}
	return out, nil
}

// knownPolicyEvents 已迁移为按产品注册的事件目录（见 catalog.go）。
// Claude Code 维持原事件目录；Codex 事件单独注册，避免严格解析误拒绝。
// 未知事件在严格解析阶段被拒绝。

// ParsePolicyYAML 严格解析平台发布的策略 YAML 为本地 Policy。
// version 是 PolicySnapshot 携带的平台修订标识，不从文档中读取。
// expiresAtUnixNano 可选：由 PolicySnapshot 的过期时间传入；缺省表示不设过期。
// 严格性要求：拒绝未知字段与多文档、校验 apiVersion/kind/mode/failureMode、
// 规则 action/mode/detector/event/priority，以及 redact 必须提供 replacement。
// 规则级 mode 为空时继承 spec.mode；校验（deny 的同步控制点、redact 的可改写
// 控制点）一律按有效模式判断，而不是只看全局模式。
func ParsePolicyYAML(data []byte, version string, expiresAtUnixNano ...int64) (Policy, error) {
	var doc policyFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return Policy{}, fmt.Errorf("策略 YAML 解析失败: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Policy{}, errors.New("策略 YAML 只能包含一个文档")
	}

	if doc.APIVersion != "axivow/v1" {
		return Policy{}, fmt.Errorf("不支持的策略 apiVersion: %q", doc.APIVersion)
	}
	if doc.Kind != "RuntimePolicy" {
		return Policy{}, fmt.Errorf("不支持的策略 kind: %q", doc.Kind)
	}
	var expires int64
	if len(expiresAtUnixNano) > 0 {
		expires = expiresAtUnixNano[0]
	}
	return parsePolicySpec(doc.Spec, version, expires)
}

// parsePolicySpec 校验并转换单段策略。旧 RuntimePolicy 与 bundle 的两个
// section 共用该逻辑；section 的语义由调用方决定：runtime section 只消费
// builtinRules/mode/scope，sensitive section 只消费 detectors/rules/mode/
// scope/captureOriginal。
func parsePolicySpec(spec policySpec, version string, expires int64) (Policy, error) {
	mode := Mode(spec.Mode)
	if mode != ModeObserve && mode != ModeBlock {
		return Policy{}, fmt.Errorf("无效策略模式: %q", spec.Mode)
	}
	failureMode := FailureMode(spec.FailureMode)
	switch failureMode {
	case "":
		failureMode = FailureModeOpen
	case FailureModeOpen, FailureModeClosed:
	default:
		return Policy{}, fmt.Errorf("无效 failureMode: %q", spec.FailureMode)
	}

	// 平台策略可覆盖内置识别规则并新增分类；规则引用必须在合并后的启用
	// 分类中，避免下发一份引用不存在 detector 的策略。
	detectorSet, err := CompileDetectorSet(spec.Detectors)
	if err != nil {
		return Policy{}, fmt.Errorf("spec.detectors 无效: %w", err)
	}
	knownDetectors := make(map[string]bool)
	for _, c := range detectorSet.Categories() {
		knownDetectors[c] = true
	}

	products := normalizeProducts(spec.Scope.Products)
	builtinRules, err := normalizeBuiltinRuleOverrides(spec.BuiltinRules, products)
	if err != nil {
		return Policy{}, fmt.Errorf("spec.builtinRules 无效: %w", err)
	}

	p := Policy{
		Version:           version,
		Mode:              mode,
		Products:          products,
		Detectors:         normalizeDetectorSpecs(spec.Detectors),
		BuiltinRules:      builtinRules,
		CaptureOriginal:   spec.CaptureOriginal,
		ExpiresAtUnixNano: expires,
		FailureMode:       failureMode,
		Status:            PolicyStatusActive,
	}
	if spec.Judgment != nil {
		sync := spec.Judgment.Sync
		if sync.TimeoutMS < 100 || sync.TimeoutMS > 180000 {
			return Policy{}, fmt.Errorf("spec.runtime.judgment.sync.timeout_ms 超出范围: %d", sync.TimeoutMS)
		}
		if sync.MinConfidence < 0 || sync.MinConfidence > 1 {
			return Policy{}, fmt.Errorf("spec.runtime.judgment.sync.min_confidence 超出范围: %v", sync.MinConfidence)
		}
		if sync.RiskBlockThreshold < 0 || sync.RiskBlockThreshold > 100 {
			return Policy{}, fmt.Errorf("spec.runtime.judgment.sync.risk_block_threshold 超出范围: %v", sync.RiskBlockThreshold)
		}
		if sync.CanaryPercent < 0 || sync.CanaryPercent > 100 {
			return Policy{}, fmt.Errorf("spec.runtime.judgment.sync.canary_percent 超出范围: %d", sync.CanaryPercent)
		}
		if sync.FailureMode != "" && sync.FailureMode != string(FailureModeOpen) &&
			sync.FailureMode != string(FailureModeClosed) && sync.FailureMode != "observe" {
			return Policy{}, fmt.Errorf("spec.runtime.judgment.sync.failure_mode 无效: %q", sync.FailureMode)
		}
		p.Judgment = &JudgmentPolicy{Sync: JudgmentSync{
			Enabled:            sync.Enabled,
			Events:             append([]string(nil), sync.Events...),
			TimeoutMS:          sync.TimeoutMS,
			MinConfidence:      sync.MinConfidence,
			FailureMode:        FailureMode(sync.FailureMode),
			RiskBlockThreshold: sync.RiskBlockThreshold,
			CanaryPercent:      sync.CanaryPercent,
			Shadow:             sync.Shadow,
		}}
	}
	for i, r := range spec.Rules {
		action := Action(r.Then.Action)
		switch action {
		case ActionDeny, ActionRedact:
		default:
			return Policy{}, fmt.Errorf("第 %d 条规则的 action 无效: %q（只允许 deny/redact）", i+1, r.Then.Action)
		}
		if r.Priority < 0 {
			return Policy{}, fmt.Errorf("规则 %q 的 priority 不能为负数", r.ID)
		}
		ruleMode := Mode(r.Then.Mode)
		switch ruleMode {
		case "", ModeObserve, ModeBlock:
		default:
			return Policy{}, fmt.Errorf("规则 %q 的 mode 无效: %q（只允许 observe/block 或省略以继承全局）", r.ID, r.Then.Mode)
		}
		effective := mode
		if ruleMode != "" {
			effective = ruleMode
		}
		if r.When.Event != "" && !knownEventForAnyProduct(r.When.Event) {
			return Policy{}, fmt.Errorf("规则 %q 引用了未知事件: %q", r.ID, r.When.Event)
		}
		if r.When.Detector != "" && !knownDetectors[r.When.Detector] {
			return Policy{}, fmt.Errorf("规则 %q 引用了未知 detector: %q", r.ID, r.When.Detector)
		}
		if action == ActionDeny && effective == ModeBlock && !synchronousEventForScope(r.When.Event, p.Products) {
			// 有效 block 的 deny 只能在已验证的同步控制点执行；未限定 scope.products
			// 的策略适用于所有声明该事件的产品，这些产品必须全部把事件标记为同步点，
			// 且至少两个产品共同声明。事件只被单一产品声明时必须显式写
			// scope.products（例如 Hermes 专属策略需写 scope.products: ["hermes"]，
			// Kilo 专属策略需写 [kilocode]）。有效 observe 只记录 would_deny，
			// 可用于任意已注册事件，不做此限制。
			return Policy{}, fmt.Errorf("规则 %q 的 deny 只能用于已验证的同步控制点；未限定 scope.products 时该事件必须在所有声明它的产品上可同步阻断且至少被两个产品共同声明，单一产品事件须显式写 scope.products，当前事件: %q", r.ID, r.When.Event)
		}
		if action == ActionRedact {
			if strings.TrimSpace(r.Then.Replacement) == "" {
				return Policy{}, fmt.Errorf("规则 %q 的 redact 必须提供 replacement", r.ID)
			}
			// Observe 模式允许对任意可见字段记录 would_redact；Block 模式只能
			// 在已验证的可改写控制点执行真实改写（如 Claude/Codex/Hermes 的
			// PreToolUse/pre_tool_call、Kilo 的 tool.execute.before/after）。
			if effective == ModeBlock {
				if !redactableEventForScope(r.When.Event, p.Products) {
					return Policy{}, fmt.Errorf("规则 %q 的 redact 在 block 模式下只支持已验证的可改写控制点，当前事件: %q", r.ID, r.When.Event)
				}
				if r.When.Field != "" && !redactableField(r.When.Field) {
					return Policy{}, fmt.Errorf("规则 %q 的 redact 只能作用于 tool_input/tool_response 字段，当前字段: %q", r.ID, r.When.Field)
				}
			}
		}
		p.Rules = append(p.Rules, Rule{
			ID:          r.ID,
			Priority:    r.Priority,
			Event:       r.When.Event,
			Field:       r.When.Field,
			Detector:    r.When.Detector,
			Action:      action,
			Mode:        ruleMode,
			Replacement: r.Then.Replacement,
		})
	}
	return p, nil
}

// redactableField 允许改写工具调用输入与工具响应字段。tool_response 由
// Kilo 的 tool.execute.after 使用；该事件能否真正改写仍由
// redactableEventForScope 单独把关。
func redactableField(field string) bool {
	for _, prefix := range []string{"tool_input", "tool_response"} {
		if field == prefix || strings.HasPrefix(field, prefix+".") {
			return true
		}
	}
	return false
}

// DefaultObservePolicy is used when no verified platform policy has been
// received: it records nothing and never changes behavior.
func DefaultObservePolicy() Policy {
	return Policy{
		Version:      "local-default",
		Mode:         ModeObserve,
		FailureMode:  FailureModeOpen,
		Status:       PolicyStatusActive,
		StatusReason: "尚未收到平台策略，按本地默认 Observe 运行",
	}
}
