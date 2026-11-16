package dlp

import (
	"bytes"
	"errors"
	"fmt"
	"sort"

	"github.com/UzJu/Axivow/backend/internal/policy"
	"go.yaml.in/yaml/v3"
)

// Agent 策略快照 Bundle 文档常量。runtime 与 sensitive 两个 section 分别由
// 独立策略、独立 revision 和独立 mode 生成；旧 kind: RuntimePolicy 快照仍然
// 可以被解析为两个 section 共用同一配置的兼容形式。
const (
	PolicyBundleKind  = "RuntimePolicyBundle"
	PolicyBundleName  = "axivow-protection"
	BundleVersionNone = "none"
)

// RuntimeSection 是 bundle 中 runtime section 的配置来源：只包含作用范围、
// 独立 mode 和可选同步研判配置，不携带 DLP detectors/rules 或内置规则覆盖。
type RuntimeSection struct {
	Version  string
	Mode     string
	Products []string
	Judgment *JudgmentSection
	// Egress is rendered as spec.runtime.egress only for installations that
	// report the egress policy capability. Nil keeps old bundles byte-identical.
	Egress *EgressSection
}

// EgressSection is the rendered model-endpoint egress policy plus the published
// mode. Carrying the mode in the section lets an egress-only publish keep its
// own enforcement strength; the Agent must not fall back to the default runtime
// mode (observe) and silently downgrade block rules.
type EgressSection struct {
	Mode                string `yaml:"mode,omitempty"`
	policy.EgressPolicy `yaml:",inline"`
}

// JudgmentSection mirrors the Agent's spec.runtime.judgment contract. It is
// optional; nil preserves the deterministic-only path and keeps old bundles
// byte-compatible.
type JudgmentSection struct {
	Sync JudgmentSyncSection `yaml:"sync"`
}

type JudgmentSyncSection struct {
	Enabled            bool     `yaml:"enabled"`
	Events             []string `yaml:"events,omitempty"`
	TimeoutMS          int      `yaml:"timeout_ms,omitempty"`
	MinConfidence      float64  `yaml:"min_confidence,omitempty"`
	FailureMode        string   `yaml:"failure_mode,omitempty"`
	RiskBlockThreshold float64  `yaml:"risk_block_threshold,omitempty"`
	CanaryPercent      int      `yaml:"canary_percent,omitempty"`
	Shadow             bool     `yaml:"shadow,omitempty"`
}

// SensitiveSection 是 bundle 中 sensitive section 的配置来源：只包含 DLP
// detectors/rules、捕获开关、作用范围和独立 mode。
type SensitiveSection struct {
	Version         string
	Mode            string
	Products        []string
	Detectors       []Detector
	Rules           []Rule
	CaptureOriginal bool
}

// DefaultRuntimeSection 返回某分类尚未发布时使用的 runtime 默认 section：
// observe 模式、无产品限制。
func DefaultRuntimeSection() RuntimeSection {
	return RuntimeSection{
		Version:  BundleVersionNone,
		Mode:     ModeObserve,
		Products: []string{},
	}
}

// DefaultSensitiveSection 返回某分类尚未发布时使用的 sensitive 默认 section：
// observe 模式、无产品限制、无 detectors/rules，且不上报命中原文。
func DefaultSensitiveSection() SensitiveSection {
	return SensitiveSection{
		Version:         BundleVersionNone,
		Mode:            ModeObserve,
		Products:        []string{},
		Detectors:       []Detector{},
		Rules:           []Rule{},
		CaptureOriginal: false,
	}
}

type bundleScopeDoc struct {
	Products []string `yaml:"products"`
}

type bundleRuntimeDoc struct {
	Version  string             `yaml:"version"`
	Mode     string             `yaml:"mode"`
	Scope    bundleScopeDoc     `yaml:"scope"`
	Judgment *bundleJudgmentDoc `yaml:"judgment,omitempty"`
	Egress   *EgressSection     `yaml:"egress,omitempty"`
}

type bundleJudgmentDoc struct {
	Sync bundleJudgmentSyncDoc `yaml:"sync"`
}

type bundleJudgmentSyncDoc struct {
	Enabled            bool     `yaml:"enabled"`
	Events             []string `yaml:"events,omitempty"`
	TimeoutMS          int      `yaml:"timeout_ms,omitempty"`
	MinConfidence      float64  `yaml:"min_confidence,omitempty"`
	FailureMode        string   `yaml:"failure_mode,omitempty"`
	RiskBlockThreshold float64  `yaml:"risk_block_threshold,omitempty"`
	CanaryPercent      int      `yaml:"canary_percent,omitempty"`
	Shadow             bool     `yaml:"shadow,omitempty"`
}

type bundleSensitiveDoc struct {
	Version         string         `yaml:"version"`
	Mode            string         `yaml:"mode"`
	Scope           bundleScopeDoc `yaml:"scope"`
	Detectors       []Detector     `yaml:"detectors"`
	CaptureOriginal bool           `yaml:"captureOriginal"`
}

type renderedPolicyBundle struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Runtime   bundleRuntimeDoc   `yaml:"runtime"`
		Sensitive bundleSensitiveDoc `yaml:"sensitive"`
	} `yaml:"spec"`
}

// RenderPolicyBundle 生成 Agent 下发的规范化 Bundle YAML。两个 section 的
// mode 完全独立；未提供 version 时使用 none。内置规则覆盖按目录顺序规范化，
// 与默认值等价的覆盖不会写入。
func RenderPolicyBundle(runtime RuntimeSection, sensitive SensitiveSection) (string, error) {
	if runtime.Mode != ModeObserve && runtime.Mode != ModeBlock {
		return "", fmt.Errorf("runtime.mode 必须是 observe 或 block")
	}
	if sensitive.Mode != ModeObserve && sensitive.Mode != ModeBlock {
		return "", fmt.Errorf("sensitive.mode 必须是 observe 或 block")
	}
	sensitiveDetectors := sensitive.Detectors
	if sensitiveDetectors == nil {
		sensitiveDetectors = []Detector{}
	}
	if err := ValidateDetectors(sensitiveDetectors); err != nil {
		return "", err
	}
	sensitiveProducts := normalizeProducts(sensitive.Products)
	if err := ValidateConfig(sensitive.Mode, sensitiveProducts, sensitiveDetectors, sensitive.Rules); err != nil {
		return "", err
	}
	sortedDetectors := make([]Detector, len(sensitiveDetectors))
	copy(sortedDetectors, sensitiveDetectors)
	sort.Slice(sortedDetectors, func(i, j int) bool {
		return sortedDetectors[i].Category < sortedDetectors[j].Category
	})

	var doc renderedPolicyBundle
	doc.APIVersion = PolicyAPIVersion
	doc.Kind = PolicyBundleKind
	doc.Metadata.Name = PolicyBundleName
	doc.Spec.Runtime = bundleRuntimeDoc{
		Version: bundleSectionVersion(runtime.Version),
		Mode:    runtime.Mode,
		Scope:   bundleScopeDoc{Products: scopeProducts(runtime.Products)},
	}
	if runtime.Judgment != nil {
		doc.Spec.Runtime.Judgment = &bundleJudgmentDoc{Sync: bundleJudgmentSyncDoc{
			Enabled:            runtime.Judgment.Sync.Enabled,
			Events:             append([]string(nil), runtime.Judgment.Sync.Events...),
			TimeoutMS:          runtime.Judgment.Sync.TimeoutMS,
			MinConfidence:      runtime.Judgment.Sync.MinConfidence,
			FailureMode:        runtime.Judgment.Sync.FailureMode,
			RiskBlockThreshold: runtime.Judgment.Sync.RiskBlockThreshold,
			CanaryPercent:      runtime.Judgment.Sync.CanaryPercent,
			Shadow:             runtime.Judgment.Sync.Shadow,
		}}
	}
	if runtime.Egress != nil {
		if err := runtime.Egress.Validate(); err != nil {
			return "", fmt.Errorf("egress section 无效: %w", err)
		}
		egress := *runtime.Egress
		doc.Spec.Runtime.Egress = &egress
	}
	doc.Spec.Sensitive = bundleSensitiveDoc{
		Version:         bundleSectionVersion(sensitive.Version),
		Mode:            sensitive.Mode,
		Scope:           bundleScopeDoc{Products: scopeProducts(sensitive.Products)},
		Detectors:       sortedDetectors,
		CaptureOriginal: sensitive.CaptureOriginal,
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("编码策略 Bundle YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("编码策略 Bundle YAML: %w", err)
	}
	return buf.String(), nil
}

func bundleSectionVersion(version string) string {
	if version == "" {
		return BundleVersionNone
	}
	return version
}

func scopeProducts(products []string) []string {
	products = normalizeProducts(products)
	if products == nil {
		return []string{}
	}
	return products
}

func renderRules(rules []Rule) []renderedRule {
	out := make([]renderedRule, 0, len(rules))
	for _, r := range rules {
		var rr renderedRule
		rr.ID = r.ID
		rr.Priority = r.Priority
		rr.When.Event = r.Event
		rr.When.Field = r.Field
		rr.When.Detector = r.Detector
		rr.Then.Action = r.Action
		rr.Then.Mode = r.Mode
		rr.Then.Replacement = r.Replacement
		out = append(out, rr)
	}
	return out
}

func rulesFromRendered(rules []renderedRule) []Rule {
	out := make([]Rule, 0, len(rules))
	for _, r := range rules {
		out = append(out, Rule{
			ID:          r.ID,
			Priority:    r.Priority,
			Event:       r.When.Event,
			Field:       r.When.Field,
			Detector:    r.When.Detector,
			Action:      r.Then.Action,
			Mode:        r.Then.Mode,
			Replacement: r.Then.Replacement,
		})
	}
	return out
}

// BuildPolicyBundleFromPublished 组合两个分类最新已发布 revision 的 YAML
// （可能为空）。未发布的分类使用该 section 的默认值；调用方负责判断两个
// 分类都未发布时不下发快照。
func BuildPolicyBundleFromPublished(runtimeVersion, runtimeYAML string, runtimePublished bool, sensitiveVersion, sensitiveYAML string, sensitivePublished bool) (string, error) {
	return BuildPolicyBundleFromPublishedWithJudgment(runtimeVersion, runtimeYAML, runtimePublished, sensitiveVersion, sensitiveYAML, sensitivePublished, nil)
}

// BuildPolicyBundleFromPublishedWithJudgment is BuildPolicyBundleFromPublished
// plus the organization-owned sync judgment section. A nil section preserves
// the deterministic-only bundle byte-for-byte.
func BuildPolicyBundleFromPublishedWithJudgment(runtimeVersion, runtimeYAML string, runtimePublished bool, sensitiveVersion, sensitiveYAML string, sensitivePublished bool, judgment *JudgmentSection) (string, error) {
	return BuildPolicyBundleFromPublishedWithJudgmentAndEgress(
		runtimeVersion, runtimeYAML, runtimePublished,
		sensitiveVersion, sensitiveYAML, sensitivePublished,
		judgment, nil,
	)
}

// BuildPolicyBundleFromPublishedWithJudgmentAndEgress additionally renders the
// egress section. A nil egress section keeps old bundles byte-identical, which
// is what installations without the egress capability receive.
func BuildPolicyBundleFromPublishedWithJudgmentAndEgress(runtimeVersion, runtimeYAML string, runtimePublished bool, sensitiveVersion, sensitiveYAML string, sensitivePublished bool, judgment *JudgmentSection, egress *EgressSection) (string, error) {
	runtimeSection := DefaultRuntimeSection()
	if runtimePublished {
		var err error
		runtimeSection, err = RuntimeSectionFromPolicyYAML(runtimeVersion, runtimeYAML)
		if err != nil {
			return "", fmt.Errorf("生成运行时防护 section: %w", err)
		}
	}
	// Judgment is owned by runtime_judgment_settings, not the published policy
	// YAML. Apply it after parsing so the published section cannot overwrite it.
	if judgment != nil {
		runtimeSection.Judgment = judgment
	}
	if egress != nil {
		runtimeSection.Egress = egress
	}
	sensitiveSection := DefaultSensitiveSection()
	if sensitivePublished {
		var err error
		sensitiveSection, err = SensitiveSectionFromPolicyYAML(sensitiveVersion, sensitiveYAML)
		if err != nil {
			return "", fmt.Errorf("生成敏感信息防护 section: %w", err)
		}
	}
	return RenderPolicyBundle(runtimeSection, sensitiveSection)
}

// RuntimeSectionFromPolicyYAML 从已发布的 runtime 分类策略 YAML 提取 bundle
// runtime section。运行时策略只接受 mode/scope/judgment；旧的 detectors、
// rules 或 builtinRules 字段会被明确拒绝。
func RuntimeSectionFromPolicyYAML(version, yamlText string) (RuntimeSection, error) {
	// Legacy runtime policies may still carry detectors/rules from before the
	// rule retirement. They are read-only here and are deliberately NOT copied
	// into the bundle; new writes are still rejected by ParseRuntimePolicyConfig.
	var doc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Spec       struct {
			Mode     string           `yaml:"mode"`
			Scope    bundleScopeDoc   `yaml:"scope"`
			Judgment *JudgmentSection `yaml:"judgment"`
			Egress   *EgressSection   `yaml:"egress"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return RuntimeSection{}, fmt.Errorf("解析策略 YAML: %w", err)
	}
	if doc.APIVersion != PolicyAPIVersion {
		return RuntimeSection{}, fmt.Errorf("apiVersion 必须是 %s", PolicyAPIVersion)
	}
	if doc.Kind != PolicyKind {
		return RuntimeSection{}, fmt.Errorf("kind 必须是 %s", PolicyKind)
	}
	if doc.Spec.Mode != ModeObserve && doc.Spec.Mode != ModeBlock {
		return RuntimeSection{}, fmt.Errorf("runtime.mode 必须是 observe 或 block")
	}
	return RuntimeSection{
		Version:  bundleSectionVersion(version),
		Mode:     doc.Spec.Mode,
		Products: doc.Spec.Scope.Products,
		Judgment: doc.Spec.Judgment,
		Egress:   doc.Spec.Egress,
	}, nil
}

// SensitiveSectionFromPolicyYAML 从已发布的 sensitive_data 分类策略 YAML
// 提取 bundle sensitive section。带已退役 builtinRules 的旧 YAML 会被明确
// 拒绝，而不是静默忽略。
func SensitiveSectionFromPolicyYAML(version, yamlText string) (SensitiveSection, error) {
	var doc struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
		Spec       struct {
			Mode            string         `yaml:"mode"`
			Scope           bundleScopeDoc `yaml:"scope"`
			Detectors       []Detector     `yaml:"detectors"`
			Rules           []renderedRule `yaml:"rules"`
			CaptureOriginal bool           `yaml:"captureOriginal"`
			BuiltinRules    yaml.Node      `yaml:"builtinRules"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return SensitiveSection{}, fmt.Errorf("解析策略 YAML: %w", err)
	}
	if doc.APIVersion != PolicyAPIVersion {
		return SensitiveSection{}, fmt.Errorf("apiVersion 必须是 %s", PolicyAPIVersion)
	}
	if doc.Kind != PolicyKind {
		return SensitiveSection{}, fmt.Errorf("kind 必须是 %s", PolicyKind)
	}
	if doc.Spec.BuiltinRules.Kind != 0 {
		return SensitiveSection{}, errors.New("spec.builtinRules 已退役，策略不再接受内置规则覆盖")
	}
	detectors := doc.Spec.Detectors
	if detectors == nil {
		detectors = []Detector{}
	}
	if err := ValidateDetectors(detectors); err != nil {
		return SensitiveSection{}, err
	}
	return SensitiveSection{
		Version:         bundleSectionVersion(version),
		Mode:            doc.Spec.Mode,
		Products:        doc.Spec.Scope.Products,
		Detectors:       detectors,
		Rules:           rulesFromRendered(doc.Spec.Rules),
		CaptureOriginal: doc.Spec.CaptureOriginal,
	}, nil
}

// PolicyBundle 是解析后的 Agent 策略快照。Kind 为 RuntimePolicyBundle 时
// 两个 section 独立；Kind 为 RuntimePolicy（旧快照）时两个 section 由同一份
// 单策略配置合成，Version 为空。
type PolicyBundle struct {
	Kind      string
	Runtime   RuntimeSection
	Sensitive SensitiveSection
}

type parsedPolicyBundle struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name string `yaml:"name"`
	} `yaml:"metadata"`
	Spec struct {
		Runtime struct {
			Version      string           `yaml:"version"`
			Mode         string           `yaml:"mode"`
			Scope        bundleScopeDoc   `yaml:"scope"`
			Detectors    yaml.Node        `yaml:"detectors"`
			Rules        yaml.Node        `yaml:"rules"`
			BuiltinRules yaml.Node        `yaml:"builtinRules"`
			Judgment     *JudgmentSection `yaml:"judgment"`
			Egress       *EgressSection   `yaml:"egress"`
		} `yaml:"runtime"`
		Sensitive struct {
			Version         string         `yaml:"version"`
			Mode            string         `yaml:"mode"`
			Scope           bundleScopeDoc `yaml:"scope"`
			Detectors       []Detector     `yaml:"detectors"`
			Rules           []renderedRule `yaml:"rules"`
			CaptureOriginal bool           `yaml:"captureOriginal"`
		} `yaml:"sensitive"`
	} `yaml:"spec"`
}

// ParsePolicyBundle 解析 Agent 下发的策略快照。它同时接受新的
// kind: RuntimePolicyBundle 和旧的 kind: RuntimePolicy 单策略快照；旧格式
// 视为两个 section 共用同一 mode/scope 的兼容快照。
func ParsePolicyBundle(yamlText string) (PolicyBundle, error) {
	var doc parsedPolicyBundle
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return PolicyBundle{}, fmt.Errorf("解析策略 Bundle YAML: %w", err)
	}
	if doc.APIVersion != PolicyAPIVersion {
		return PolicyBundle{}, fmt.Errorf("apiVersion 必须是 %s", PolicyAPIVersion)
	}
	switch doc.Kind {
	case PolicyBundleKind:
		switch {
		case doc.Spec.Runtime.Detectors.Kind != 0:
			return PolicyBundle{}, errors.New("runtime section 不再接受 detectors")
		case doc.Spec.Runtime.Rules.Kind != 0:
			return PolicyBundle{}, errors.New("runtime section 不再接受 rules")
		case doc.Spec.Runtime.BuiltinRules.Kind != 0:
			return PolicyBundle{}, errors.New("runtime section 不再接受 builtinRules")
		}
		detectors := doc.Spec.Sensitive.Detectors
		if detectors == nil {
			detectors = []Detector{}
		}
		if err := ValidateDetectors(detectors); err != nil {
			return PolicyBundle{}, err
		}
		return PolicyBundle{
			Kind: PolicyBundleKind,
			Runtime: RuntimeSection{
				Version:  bundleSectionVersion(doc.Spec.Runtime.Version),
				Mode:     doc.Spec.Runtime.Mode,
				Products: doc.Spec.Runtime.Scope.Products,
				Judgment: doc.Spec.Runtime.Judgment,
				Egress:   doc.Spec.Runtime.Egress,
			},
			Sensitive: SensitiveSection{
				Version:         bundleSectionVersion(doc.Spec.Sensitive.Version),
				Mode:            doc.Spec.Sensitive.Mode,
				Products:        doc.Spec.Sensitive.Scope.Products,
				Detectors:       detectors,
				Rules:           rulesFromRendered(doc.Spec.Sensitive.Rules),
				CaptureOriginal: doc.Spec.Sensitive.CaptureOriginal,
			},
		}, nil
	case PolicyKind:
		// 旧单策略快照：runtime section 只接受 mode/scope/judgment；带
		// detectors/rules/builtinRules 的旧快照会被明确拒绝。
		runtimeMode, runtimeProducts, runtimeJudgment, err := ParseRuntimePolicyConfig(yamlText)
		if err != nil {
			return PolicyBundle{}, err
		}
		mode, products, detectors, rules, err := ParsePolicyConfig(yamlText)
		if err != nil {
			return PolicyBundle{}, err
		}
		captureOriginal, err := parseCaptureOriginal(yamlText)
		if err != nil {
			return PolicyBundle{}, err
		}
		return PolicyBundle{
			Kind: PolicyKind,
			Runtime: RuntimeSection{
				Mode:     runtimeMode,
				Products: runtimeProducts,
				Judgment: runtimeJudgment,
			},
			Sensitive: SensitiveSection{
				Mode:            mode,
				Products:        products,
				Detectors:       detectors,
				Rules:           rules,
				CaptureOriginal: captureOriginal,
			},
		}, nil
	default:
		return PolicyBundle{}, fmt.Errorf("kind 必须是 %s 或 %s", PolicyBundleKind, PolicyKind)
	}
}

// ParseCaptureOriginal reads the sensitive section's captureOriginal flag from
// a stored policy YAML document. It is used by the console to expose the
// current value without requiring a model or runtime round-trip.
func ParseCaptureOriginal(yamlText string) (bool, error) {
	return parseCaptureOriginal(yamlText)
}

func parseCaptureOriginal(yamlText string) (bool, error) {
	var doc struct {
		Spec struct {
			CaptureOriginal bool `yaml:"captureOriginal"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal([]byte(yamlText), &doc); err != nil {
		return false, fmt.Errorf("解析策略 CaptureOriginal: %w", err)
	}
	return doc.Spec.CaptureOriginal, nil
}
