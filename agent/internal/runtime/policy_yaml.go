package runtime

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/egress"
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
//
// 本地检测规则已移除：spec 不再接受 rules 或 builtinRules；未知字段会被严格
// 解析拒绝，不会静默执行旧规则。
type policySpec struct {
	Version string `yaml:"version"`
	Mode    string `yaml:"mode"`
	Scope   struct {
		Groups   []string `yaml:"groups"`
		Products []string `yaml:"products"`
	} `yaml:"scope"`
	FailureMode string         `yaml:"failureMode"`
	Detectors   []DetectorSpec `yaml:"detectors"`
	// CaptureOriginal 为 true 时，DLP 在脱敏前保存命中原文样本（截断）并随
	// 事件元数据上报，供有权限的控制台用户查看“脱敏前”内容。
	CaptureOriginal bool `yaml:"captureOriginal"`
	// Judgment 是 bundle runtime section 的同步研判配置；旧策略没有该字段。
	Judgment *policyJudgmentSpec `yaml:"judgment"`
	// Egress 是平台下发的模型地址出口策略；只有声明了 policy:egress:v1 能力
	// 的 Agent 才会收到该字段。
	Egress *egress.Policy `yaml:"egress"`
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

// ParsePolicyYAML 严格解析平台发布的策略 YAML 为本地 Policy。
// version 是 PolicySnapshot 携带的平台修订标识，不从文档中读取。
// expiresAtUnixNano 可选：由 PolicySnapshot 的过期时间传入；缺省表示不设过期。
// 严格性要求：拒绝未知字段与多文档、校验 apiVersion/kind/mode/failureMode、
// detectors 与同步研判配置。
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
// section 共用该逻辑；runtime section 消费 judgment/mode/scope，sensitive
// section 消费 detectors/captureOriginal/mode/scope。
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

	// 平台策略可覆盖内置识别规则并新增分类；先编译以拒绝无法使用的分类。
	if _, err := CompileDetectorSet(spec.Detectors); err != nil {
		return Policy{}, fmt.Errorf("spec.detectors 无效: %w", err)
	}

	products := normalizeProducts(spec.Scope.Products)

	p := Policy{
		Version:           version,
		Mode:              mode,
		Products:          products,
		Detectors:         normalizeDetectorSpecs(spec.Detectors),
		CaptureOriginal:   spec.CaptureOriginal,
		ExpiresAtUnixNano: expires,
		FailureMode:       failureMode,
		Status:            PolicyStatusActive,
	}
	if spec.Egress != nil {
		// 优先使用 egress 自己声明的发布模式：仅发布 egress 时 runtime section
		// 仍是默认 observe，用它 Clamp 会把 block 规则在解析期就降级。
		normalized := spec.Egress.Normalize().Clamp(spec.Egress.PublishMode(string(mode)))
		if err := normalized.Validate(); err != nil {
			return Policy{}, fmt.Errorf("spec.runtime.egress 无效: %w", err)
		}
		p.Egress = &normalized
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
	return p, nil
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
