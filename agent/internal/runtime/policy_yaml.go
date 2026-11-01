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

type policySpec struct {
	Mode  string `yaml:"mode"`
	Scope struct {
		Groups   []string `yaml:"groups"`
		Products []string `yaml:"products"`
	} `yaml:"scope"`
	FailureMode string         `yaml:"failureMode"`
	Detectors   []DetectorSpec `yaml:"detectors"`
	Rules       []policyRule   `yaml:"rules"`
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
		Replacement string `yaml:"replacement"`
	} `yaml:"then"`
}

// knownPolicyEvents 已迁移为按产品注册的事件目录（见 catalog.go）。
// Claude Code 维持原事件目录；Codex 事件单独注册，避免严格解析误拒绝。
// 未知事件在严格解析阶段被拒绝。

// ParsePolicyYAML 严格解析平台发布的策略 YAML 为本地 Policy。
// version 是 PolicySnapshot 携带的平台修订标识，不从文档中读取。
// expiresAtUnixNano 可选：由 PolicySnapshot 的过期时间传入；缺省表示不设过期。
// 严格性要求：拒绝未知字段与多文档、校验 apiVersion/kind/mode/failureMode、
// 规则 action/detector/event/priority，以及 redact 必须提供 replacement。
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
	mode := Mode(doc.Spec.Mode)
	if mode != ModeObserve && mode != ModeBlock {
		return Policy{}, fmt.Errorf("无效策略模式: %q", doc.Spec.Mode)
	}
	failureMode := FailureMode(doc.Spec.FailureMode)
	switch failureMode {
	case "":
		failureMode = FailureModeOpen
	case FailureModeOpen, FailureModeClosed:
	default:
		return Policy{}, fmt.Errorf("无效 failureMode: %q", doc.Spec.FailureMode)
	}

	var expires int64
	if len(expiresAtUnixNano) > 0 {
		expires = expiresAtUnixNano[0]
	}

	// 平台策略可覆盖内置识别规则并新增分类；规则引用必须在合并后的启用
	// 分类中，避免下发一份引用不存在 detector 的策略。
	detectorSet, err := CompileDetectorSet(doc.Spec.Detectors)
	if err != nil {
		return Policy{}, fmt.Errorf("spec.detectors 无效: %w", err)
	}
	knownDetectors := make(map[string]bool)
	for _, c := range detectorSet.Categories() {
		knownDetectors[c] = true
	}

	p := Policy{
		Version:           version,
		Mode:              mode,
		Products:          normalizeProducts(doc.Spec.Scope.Products),
		Detectors:         normalizeDetectorSpecs(doc.Spec.Detectors),
		ExpiresAtUnixNano: expires,
		FailureMode:       failureMode,
		Status:            PolicyStatusActive,
	}
	for i, r := range doc.Spec.Rules {
		action := Action(r.Then.Action)
		switch action {
		case ActionDeny, ActionRedact:
		default:
			return Policy{}, fmt.Errorf("第 %d 条规则的 action 无效: %q（只允许 deny/redact）", i+1, r.Then.Action)
		}
		if r.Priority < 0 {
			return Policy{}, fmt.Errorf("规则 %q 的 priority 不能为负数", r.ID)
		}
		if r.When.Event != "" && !knownEventForAnyProduct(r.When.Event) {
			return Policy{}, fmt.Errorf("规则 %q 引用了未知事件: %q", r.ID, r.When.Event)
		}
		if r.When.Detector != "" && !knownDetectors[r.When.Detector] {
			return Policy{}, fmt.Errorf("规则 %q 引用了未知 detector: %q", r.ID, r.When.Detector)
		}
		if action == ActionDeny && !synchronousEventForScope(r.When.Event, p.Products) {
			// 未限定 scope.products 的策略适用于所有声明该事件的产品；这些产品
			// 必须全部把事件标记为同步点，且至少两个产品共同声明。事件只被单一
			// 产品声明时必须显式写 scope.products（例如 Hermes 专属策略需写
			// scope.products: ["hermes"]，Kilo 专属策略需写 [kilocode]）。
			return Policy{}, fmt.Errorf("规则 %q 的 deny 只能用于已验证的同步控制点；未限定 scope.products 时该事件必须在所有声明它的产品上可同步阻断且至少被两个产品共同声明，单一产品事件须显式写 scope.products，当前事件: %q", r.ID, r.When.Event)
		}
		if action == ActionRedact {
			if strings.TrimSpace(r.Then.Replacement) == "" {
				return Policy{}, fmt.Errorf("规则 %q 的 redact 必须提供 replacement", r.ID)
			}
			// Observe 模式允许对任意可见字段记录 would_redact；Block 模式只能
			// 在已验证的可改写控制点执行真实改写（如 Claude/Codex/Hermes 的
			// PreToolUse/pre_tool_call、Kilo 的 tool.execute.before/after）。
			if mode == ModeBlock {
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
