package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

// PolicyBundle 是平台下发的完整策略快照，由两个互相独立的 section 组成：
//
//   - Runtime：运行时防护。只有 Judgment（同步 AI 研判配置）参与端点决策；
//     Mode/Products 作为平台元数据保留。
//   - Sensitive：敏感信息防护。Detectors、CaptureOriginal 参与 DLP 识别、
//     脱敏与平台事件上报。
//
// 本地检测规则已移除：两个 section 都不再携带规则列表或内置规则覆盖。
// Version 是外层 PolicySnapshot 的 bundle version。
type PolicyBundle struct {
	Version   string `json:"version" yaml:"version"`
	Runtime   Policy `json:"runtime" yaml:"runtime"`
	Sensitive Policy `json:"sensitive" yaml:"sensitive"`
	Legacy    bool   `json:"legacy,omitempty" yaml:"legacy,omitempty"`
}

// PolicySource 是同步 Hook 入口可接受的策略快照。PolicyBundle 是新格式；
// 旧 kind: RuntimePolicy 以 Policy 表示，可无损包装为共享同一 mode/scope 的
// bundle。该接口让 adapter 与调用方同时接受新旧两种快照。
type PolicySource interface {
	AsPolicyBundle() PolicyBundle
}

// AsPolicyBundle 让 PolicyBundle 直接满足 PolicySource。
func (b PolicyBundle) AsPolicyBundle() PolicyBundle { return b }

// AsPolicyBundle 把旧单段策略包装为兼容 bundle：两个 section 共用同一
// mode/scope/过期时间；detectors/captureOriginal 归 sensitive，
// judgment 归 runtime。
func (p Policy) AsPolicyBundle() PolicyBundle { return LegacyPolicyBundle(p) }

// LegacyPolicyBundle 把旧 kind: RuntimePolicy 快照包装为 bundle。
func LegacyPolicyBundle(p Policy) PolicyBundle {
	products := append([]string(nil), p.Products...)
	runtimeSection := Policy{
		Version:           p.Version,
		Mode:              p.Mode,
		Products:          products,
		Judgment:          p.Judgment,
		ExpiresAtUnixNano: p.ExpiresAtUnixNano,
		FailureMode:       p.FailureMode,
		Status:            p.Status,
		StatusReason:      p.StatusReason,
	}
	sensitiveSection := Policy{
		Version:           p.Version,
		Mode:              p.Mode,
		Products:          products,
		Detectors:         append([]DetectorSpec(nil), p.Detectors...),
		CaptureOriginal:   p.CaptureOriginal,
		ExpiresAtUnixNano: p.ExpiresAtUnixNano,
		FailureMode:       p.FailureMode,
		Status:            p.Status,
		StatusReason:      p.StatusReason,
	}
	return PolicyBundle{Version: p.Version, Runtime: runtimeSection, Sensitive: sensitiveSection, Legacy: true}
}

// DefaultObserveBundle 是尚未收到平台策略时的默认快照：不改变任何行为。
func DefaultObserveBundle() PolicyBundle {
	return LegacyPolicyBundle(DefaultObservePolicy())
}

// policyBundleFile 是 kind: RuntimePolicyBundle 的文档形状。runtime 与
// sensitive 使用同一 section 结构；字段语义由 section 决定。
type policyBundleFile struct {
	APIVersion string           `yaml:"apiVersion"`
	Kind       string           `yaml:"kind"`
	Metadata   policyMetadata   `yaml:"metadata"`
	Spec       policyBundleSpec `yaml:"spec"`
}

type policyBundleSpec struct {
	Runtime   policySpec `yaml:"runtime"`
	Sensitive policySpec `yaml:"sensitive"`
}

// ParsePolicyBundle 严格解析平台发布的策略 YAML。兼容两种 kind：
// RuntimePolicyBundle 解析两个独立 section；旧 RuntimePolicy 包装为共享
// mode/scope 的兼容 bundle。version 是 PolicySnapshot 的 bundle version；
// expiresAtUnixNano 应用到两个 section。
func ParsePolicyBundle(data []byte, version string, expiresAtUnixNano ...int64) (PolicyBundle, error) {
	apiVersion, kind, err := policyHeader(data)
	if err != nil {
		return PolicyBundle{}, err
	}
	if apiVersion != "axivow/v1" {
		return PolicyBundle{}, fmt.Errorf("不支持的策略 apiVersion: %q", apiVersion)
	}
	var expires int64
	if len(expiresAtUnixNano) > 0 {
		expires = expiresAtUnixNano[0]
	}
	switch kind {
	case "RuntimePolicy":
		// 复用单段严格解析与校验，再按旧快照语义拆分 section。
		p, err := ParsePolicyYAML(data, version, expires)
		if err != nil {
			return PolicyBundle{}, err
		}
		return LegacyPolicyBundle(p), nil
	case "RuntimePolicyBundle":
		return parsePolicyBundleFile(data, version, expires)
	default:
		return PolicyBundle{}, fmt.Errorf("不支持的策略 kind: %q", kind)
	}
}

// policyHeader 只读取文档头部的 apiVersion/kind，用于在严格解析前选择形状。
func policyHeader(data []byte) (string, string, error) {
	var probe struct {
		APIVersion string `yaml:"apiVersion"`
		Kind       string `yaml:"kind"`
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&probe); err != nil {
		return "", "", fmt.Errorf("策略 YAML 解析失败: %w", err)
	}
	return probe.APIVersion, probe.Kind, nil
}

// parsePolicyBundleFile 严格解析 bundle 文档并分别校验两个 section。
// section 自身带 version 时使用该版本；缺省回退到外层 bundle version。
func parsePolicyBundleFile(data []byte, version string, expires int64) (PolicyBundle, error) {
	var doc policyBundleFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&doc); err != nil {
		return PolicyBundle{}, fmt.Errorf("策略 YAML 解析失败: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return PolicyBundle{}, errors.New("策略 YAML 只能包含一个文档")
	}
	if doc.APIVersion != "axivow/v1" {
		return PolicyBundle{}, fmt.Errorf("不支持的策略 apiVersion: %q", doc.APIVersion)
	}
	if doc.Kind != "RuntimePolicyBundle" {
		return PolicyBundle{}, fmt.Errorf("不支持的策略 kind: %q", doc.Kind)
	}

	runtimeVersion := sectionVersion(doc.Spec.Runtime, version)
	sensitiveVersion := sectionVersion(doc.Spec.Sensitive, version)
	runtimePolicy, err := parsePolicySpec(doc.Spec.Runtime, runtimeVersion, expires)
	if err != nil {
		return PolicyBundle{}, fmt.Errorf("spec.runtime 无效: %w", err)
	}
	sensitivePolicy, err := parsePolicySpec(doc.Spec.Sensitive, sensitiveVersion, expires)
	if err != nil {
		return PolicyBundle{}, fmt.Errorf("spec.sensitive 无效: %w", err)
	}
	return PolicyBundle{
		Version:   version,
		Runtime:   runtimePolicy,
		Sensitive: sensitivePolicy,
	}, nil
}

func sectionVersion(spec policySpec, fallback string) string {
	if v := bytes.TrimSpace([]byte(spec.Version)); len(v) > 0 {
		return string(v)
	}
	return fallback
}
