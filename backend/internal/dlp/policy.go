package dlp

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Policy 文档常量。
const (
	PolicyAPIVersion = "axivow/v1"
	PolicyKind       = "RuntimePolicy"

	ModeObserve = "observe"
	ModeBlock   = "block"
)

// knownEvents 与 agent/internal/runtime/catalog.go 的 Claude Code 事件目录逐项一致。
// 两端都会校验：任一端的未知事件都会被拒绝，因此两侧清单必须同步维护。
var knownEvents = []string{
	"SessionStart", "Setup", "InstructionsLoaded",
	"UserPromptSubmit", "UserPromptExpansion", "MessageDisplay",
	"PreToolUse", "PermissionRequest", "PostToolUse",
	"PostToolUseFailure", "PostToolBatch", "PermissionDenied",
	"Notification", "SubagentStart", "SubagentStop",
	"TaskCreated", "TaskCompleted", "Stop",
	"StopFailure", "TeammateIdle", "ConfigChange",
	"CwdChanged", "DirectoryAdded", "FileChanged",
	"WorktreeCreate", "WorktreeRemove", "PreCompact",
	"PostCompact", "PreModelSwitch", "PostModelSwitch",
	"SessionEnd", "Elicitation", "ElicitationResult",
}

// synchronousEvents 是已实机验证可同步阻断/改写的控制点，与 Agent 一致。
// PermissionRequest 由 Qoder/Codex adapter 支持（Claude Code 不注册该同步点）。
var synchronousEvents = []string{"UserPromptSubmit", "PreToolUse", "PermissionRequest"}

// KnownEvents 返回已知 Claude Code 事件名副本。
func KnownEvents() []string {
	out := make([]string, len(knownEvents))
	copy(out, knownEvents)
	return out
}

// SynchronousEvents 返回同步控制点副本。
func SynchronousEvents() []string {
	out := make([]string, len(synchronousEvents))
	copy(out, synchronousEvents)
	return out
}

func knownEventSet() map[string]bool {
	set := make(map[string]bool, len(knownEvents))
	for _, e := range knownEvents {
		set[e] = true
	}
	return set
}

func synchronousEventSet() map[string]bool {
	set := make(map[string]bool, len(synchronousEvents))
	for _, e := range synchronousEvents {
		set[e] = true
	}
	return set
}

// ValidateConfig 校验敏感数据防护策略的模式与规则引用。
func ValidateConfig(mode string, detectors []Detector, rules []Rule) error {
	if mode != ModeObserve && mode != ModeBlock {
		return errors.New("mode 必须是 observe 或 block")
	}
	enabled := make(map[string]bool, len(detectors))
	for _, d := range detectors {
		enabled[d.Category] = d.Enabled
	}
	known := knownEventSet()
	synchronous := synchronousEventSet()
	seenIDs := make(map[string]bool, len(rules))
	for _, r := range rules {
		if r.ID == "" {
			return errors.New("规则 id 不能为空")
		}
		if seenIDs[r.ID] {
			return fmt.Errorf("规则 id 重复: %s", r.ID)
		}
		seenIDs[r.ID] = true
		if !known[r.Event] {
			return fmt.Errorf("规则 %s 引用了未知事件 %s", r.ID, r.Event)
		}
		on, ok := enabled[r.Detector]
		if !ok {
			return fmt.Errorf("规则 %s 引用了不存在的检测分类 %s", r.ID, r.Detector)
		}
		if !on {
			return fmt.Errorf("规则 %s 引用的检测分类 %s 未启用", r.ID, r.Detector)
		}
		switch r.Action {
		case ActionDeny, ActionRedact:
		default:
			return fmt.Errorf("规则 %s 的 action %q 无效", r.ID, r.Action)
		}
		if r.Priority < 0 {
			return fmt.Errorf("规则 %s 的 priority 不能为负数", r.ID)
		}
		if mode != ModeBlock {
			continue
		}
		switch r.Action {
		case ActionDeny:
			if !synchronous[r.Event] {
				return fmt.Errorf("规则 %s 的 Block 事件不受同步控制点支持；仅允许 UserPromptSubmit / PreToolUse", r.ID)
			}
		case ActionRedact:
			if r.Event != "PreToolUse" {
				return fmt.Errorf("规则 %s 的改写仅支持 PreToolUse", r.ID)
			}
			if r.Field != "" && !strings.HasPrefix(r.Field, "tool_input") {
				return fmt.Errorf("规则 %s 的改写字段 %s 必须以 tool_input 开头", r.ID, r.Field)
			}
		}
	}
	return nil
}

type renderedRule struct {
	ID       string `yaml:"id"`
	Priority int    `yaml:"priority"`
	When     struct {
		Event    string `yaml:"event"`
		Field    string `yaml:"field"`
		Detector string `yaml:"detector"`
	} `yaml:"when"`
	Then struct {
		Action      string `yaml:"action"`
		Replacement string `yaml:"replacement,omitempty"`
	} `yaml:"then"`
}

type renderedPolicy struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Mode        string         `yaml:"mode"`
		FailureMode string         `yaml:"failureMode"`
		Detectors   []Detector     `yaml:"detectors"`
		Rules       []renderedRule `yaml:"rules"`
	} `yaml:"spec"`
}

// RenderPolicyYAML 生成规范化策略 YAML：2 空格缩进、检测器按分类排序、规则保持顺序。
func RenderPolicyYAML(name, mode string, detectors []Detector, rules []Rule) (string, error) {
	if mode != ModeObserve && mode != ModeBlock {
		return "", errors.New("mode 必须是 observe 或 block")
	}
	if err := ValidateDetectors(detectors); err != nil {
		return "", err
	}
	if err := ValidateConfig(mode, detectors, rules); err != nil {
		return "", err
	}

	sorted := make([]Detector, len(detectors))
	copy(sorted, detectors)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Category < sorted[j].Category })

	var doc renderedPolicy
	doc.APIVersion = PolicyAPIVersion
	doc.Kind = PolicyKind
	doc.Metadata.Name = name
	doc.Spec.Mode = mode
	doc.Spec.FailureMode = "open"
	doc.Spec.Detectors = sorted
	doc.Spec.Rules = make([]renderedRule, 0, len(rules))
	for _, r := range rules {
		var rr renderedRule
		rr.ID = r.ID
		rr.Priority = r.Priority
		rr.When.Event = r.Event
		rr.When.Field = r.Field
		rr.When.Detector = r.Detector
		rr.Then.Action = r.Action
		rr.Then.Replacement = r.Replacement
		doc.Spec.Rules = append(doc.Spec.Rules, rr)
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("编码策略 YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("编码策略 YAML: %w", err)
	}
	return buf.String(), nil
}

type parsedPolicy struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Spec       struct {
		Mode      string     `yaml:"mode"`
		Detectors []Detector `yaml:"detectors"`
		Rules     []struct {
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
		} `yaml:"rules"`
	} `yaml:"spec"`
}

// ParsePolicyConfig 还原已存储的敏感数据防护策略，供 GET 使用。
func ParsePolicyConfig(yamlText string) (mode string, detectors []Detector, rules []Rule, err error) {
	var doc parsedPolicy
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return "", nil, nil, fmt.Errorf("解析策略 YAML: %w", err)
	}
	if doc.APIVersion != PolicyAPIVersion {
		return "", nil, nil, fmt.Errorf("apiVersion 必须是 %s", PolicyAPIVersion)
	}
	if doc.Kind != PolicyKind {
		return "", nil, nil, fmt.Errorf("kind 必须是 %s", PolicyKind)
	}
	rules = make([]Rule, 0, len(doc.Spec.Rules))
	for _, r := range doc.Spec.Rules {
		rules = append(rules, Rule{
			ID:          r.ID,
			Priority:    r.Priority,
			Event:       r.When.Event,
			Field:       r.When.Field,
			Detector:    r.When.Detector,
			Action:      r.Then.Action,
			Replacement: r.Then.Replacement,
		})
	}
	if doc.Spec.Detectors == nil {
		detectors = []Detector{}
	} else {
		detectors = doc.Spec.Detectors
	}
	return doc.Spec.Mode, detectors, rules, nil
}
