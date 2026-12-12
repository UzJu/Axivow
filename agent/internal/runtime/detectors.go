package runtime

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// 敏感数据识别规则分两层：
//   - 内置默认（builtinDetectorSpecs）：只作为未收到平台策略、或策略未声明
//     detectors 时的兜底能力，随 Agent 二进制发布；
//   - 平台下发（Policy.Detectors）：控制台配置、后端版本化保存并经签名策略
//     快照下发。同一 category 覆盖内置正则；enabled=false 关闭该分类。
//
// 因此运行时行为以平台策略为准，硬编码不再拥有最终话语权。是否采集命中
// 原文（captureOriginal）同样只由策略决定，不再由“没有规则”推断。

// DetectorSpec 是一条可下发的识别规则。Sample/CounterExample 只用于控制台
// 样例验证，不参与运行时匹配。
type DetectorSpec struct {
	Category       string `json:"category" yaml:"category"`
	Name           string `json:"name,omitempty" yaml:"name,omitempty"`
	Description    string `json:"description,omitempty" yaml:"description,omitempty"`
	Pattern        string `json:"pattern,omitempty" yaml:"pattern,omitempty"`
	Validator      string `json:"validator,omitempty" yaml:"validator,omitempty"`
	Enabled        *bool  `json:"enabled,omitempty" yaml:"enabled,omitempty"` // nil 视为启用
	Builtin        bool   `json:"builtin,omitempty" yaml:"builtin,omitempty"`
	Sample         string `json:"sample,omitempty" yaml:"sample,omitempty"`
	CounterExample string `json:"counter_example,omitempty" yaml:"counter_example,omitempty"`
}

// 分类名使用小写点分命名，避免规则编写时出现空格或大小写歧义。
var detectorCategoryPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$`)

const (
	maxDetectorPatternBytes = 512
	maxDetectorSpecs        = 100
	// maxDetectorSetCacheEntries 限制编译结果缓存。平台策略 version 变化时
	// detectors 也随之变化；无界缓存会让长驻 helper 随策略历史持续增长。
	maxDetectorSetCacheEntries = 32
)

// DetectorSet 是编译后的识别规则集合，可直接用于字段脱敏。
type DetectorSet struct {
	detectors []detector
	specs     []DetectorSpec
	// captureOriginal 为 true 时，命中原文样本会随检测结果返回并上报。
	captureOriginal bool
}

var (
	defaultDetectorOnce sync.Once
	defaultDetectorSet  DetectorSet
	detectorSetCache    = newDetectorSetCacheState()
)

// DefaultDetectorSet 返回只含内置规则、且不采集命中原文的集合，供健康探针和
// 内部日志类脱敏使用。端点事件 DLP 走 Policy.DetectorSet，按策略声明的
// captureOriginal 决定是否保存命中原文；未收到平台策略时 captureOriginal
// 为 false（与 backend/internal/dlp/bundle.go 的 DefaultSensitiveSection
// capture=false 一致）。
func DefaultDetectorSet() DetectorSet {
	defaultDetectorOnce.Do(func() {
		set, err := CompileDetectorSet(nil)
		if err != nil {
			// 内置规则必须始终可编译；失败时保留空集合而不是 panic。
			defaultDetectorSet = DetectorSet{}
			return
		}
		defaultDetectorSet = set
	})
	return defaultDetectorSet
}

// CompileDetectorSet 以内置规则为底，应用平台策略下发的覆盖与新增。
// 传入 nil/空切片等价于只使用内置规则。
func CompileDetectorSet(specs []DetectorSpec) (DetectorSet, error) {
	return CompileDetectorSetWithCapture(specs, false)
}

// CompileDetectorSetWithCapture 与 CompileDetectorSet 相同，并决定是否在
// 脱敏前保存命中原文样本（用于控制台“查看原文”）。
func CompileDetectorSetWithCapture(specs []DetectorSpec, captureOriginal bool) (DetectorSet, error) {
	if len(specs) > maxDetectorSpecs {
		return DetectorSet{}, fmt.Errorf("探测器数量超过上限 %d", maxDetectorSpecs)
	}
	merged := map[string]DetectorSpec{}
	// 顺序即优先级：内置规则保持定义的先后（凭证先于个人信息），自定义分类
	// 按 category 排序追加；前一条规则脱敏后的文本不会再被后面的宽泛规则命中。
	order := make([]string, 0, len(specs)+8)
	for _, spec := range builtinDetectorSpecs() {
		merged[spec.Category] = spec
		order = append(order, spec.Category)
	}
	custom := make([]DetectorSpec, 0, len(specs))
	for i, spec := range specs {
		if err := validateDetectorSpec(spec); err != nil {
			return DetectorSet{}, fmt.Errorf("第 %d 条探测器无效: %w", i+1, err)
		}
		base, exists := merged[spec.Category]
		if !exists {
			if strings.TrimSpace(spec.Pattern) == "" {
				return DetectorSet{}, fmt.Errorf("探测器 %q 缺少 pattern", spec.Category)
			}
			custom = append(custom, spec)
			continue
		}
		current := base
		if spec.Name != "" {
			current.Name = spec.Name
		}
		if spec.Description != "" {
			current.Description = spec.Description
		}
		if strings.TrimSpace(spec.Pattern) != "" {
			current.Pattern = spec.Pattern
		}
		if spec.Validator != "" {
			current.Validator = normalizeDetectorValidator(spec.Validator)
		}
		if spec.Enabled != nil {
			current.Enabled = spec.Enabled
		}
		merged[spec.Category] = current
	}
	sort.Slice(custom, func(i, j int) bool { return custom[i].Category < custom[j].Category })
	for _, spec := range custom {
		spec.Builtin = false
		merged[spec.Category] = spec
		order = append(order, spec.Category)
	}

	set := DetectorSet{
		specs:           make([]DetectorSpec, 0, len(order)),
		captureOriginal: captureOriginal,
	}
	for _, category := range order {
		set.specs = append(set.specs, merged[category])
	}

	for _, spec := range set.specs {
		if spec.Enabled != nil && !*spec.Enabled {
			continue
		}
		re, err := regexp.Compile(spec.Pattern)
		if err != nil {
			return DetectorSet{}, fmt.Errorf("探测器 %q 的正则无法编译: %w", spec.Category, err)
		}
		det := detector{
			category: spec.Category,
			re:       re,
			validate: detectorValidator(spec.Validator),
			// 门从同一份 pattern 推导；无法证明的必要条件直接省略（回退全量扫描）。
			gate: compilePrefilter(spec.Pattern),
		}
		if spec.Category == "pii.phone" {
			det.context = phoneContextOK
		}
		if spec.Category == "pii.credit_card" {
			det.context = identifierContextOK
		}
		if spec.Category == "credential.password" {
			det.context = assignmentValueOK
		}
		set.detectors = append(set.detectors, det)
	}
	return set, nil
}

// Categories 返回当前生效（已启用）的分类，供策略规则校验使用。
func (s DetectorSet) Categories() []string {
	out := make([]string, 0, len(s.detectors))
	for _, d := range s.detectors {
		out = append(out, d.category)
	}
	sort.Strings(out)
	return out
}

// PrefilterCoverage 返回带有必然条件门的启用规则数与启用规则总数，供诊断与
// 策略作者确认自定义规则是否能受益于预过滤。
func (s DetectorSet) PrefilterCoverage() (guarded, total int) {
	for _, d := range s.detectors {
		if !d.gate.empty() {
			guarded++
		}
	}
	return guarded, len(s.detectors)
}

// Specs 返回合并后的完整规则（含已关闭项），供诊断展示。
func (s DetectorSet) Specs() []DetectorSpec {
	out := make([]DetectorSpec, len(s.specs))
	copy(out, s.specs)
	return out
}

func normalizeDetectorSpecs(specs []DetectorSpec) []DetectorSpec {
	if len(specs) == 0 {
		return nil
	}
	out := make([]DetectorSpec, 0, len(specs))
	for _, spec := range specs {
		spec.Category = strings.TrimSpace(spec.Category)
		if spec.Category == "" {
			continue
		}
		spec.Name = strings.TrimSpace(spec.Name)
		spec.Description = strings.TrimSpace(spec.Description)
		spec.Validator = normalizeDetectorValidator(spec.Validator)
		// Pattern 不做 Trim：正则中的空白可能具有匹配语义。
		out = append(out, spec)
	}
	return out
}

func validateDetectorSpec(spec DetectorSpec) error {
	if !detectorCategoryPattern.MatchString(spec.Category) || len(spec.Category) > 96 {
		return fmt.Errorf("分类 %q 必须是小写点分命名（如 pii.email）", spec.Category)
	}
	if len(spec.Pattern) > maxDetectorPatternBytes {
		return fmt.Errorf("分类 %q 的正则超过 %d 字节", spec.Category, maxDetectorPatternBytes)
	}
	if spec.Pattern != "" {
		if _, err := regexp.Compile(spec.Pattern); err != nil {
			return fmt.Errorf("分类 %q 的正则无法编译: %w", spec.Category, err)
		}
	}
	switch normalizeDetectorValidator(spec.Validator) {
	case "", "none", "luhn", "phone_digits":
	default:
		return fmt.Errorf("分类 %q 的 validator 不受支持: %q", spec.Category, spec.Validator)
	}
	return nil
}

func normalizeDetectorValidator(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if v == "none" {
		return ""
	}
	return v
}

func detectorValidator(name string) func(string) bool {
	switch normalizeDetectorValidator(name) {
	case "luhn":
		return luhn
	case "phone_digits":
		return looksLikePhone
	default:
		return nil
	}
}

// DetectorSet 编译该策略携带的识别规则；策略未声明 detectors 时使用内置规则。
// 编译失败（例如后端校验缺失）不阻断事件处理，回退内置规则，避免策略把
// 端点 DLP 变成静默失效。是否采集命中原文始终以 p.CaptureOriginal 为准：
// 未声明规则不等于允许采集原文，默认行为与 backend DefaultSensitiveSection
// 的 capture=false 保持一致。
func (p Policy) DetectorSet() DetectorSet {
	key := detectorSetKey(p.Detectors, p.CaptureOriginal)
	if cached, ok := detectorSetCache.load(key); ok {
		return cached
	}
	set, err := CompileDetectorSetWithCapture(p.Detectors, p.CaptureOriginal)
	if err != nil {
		// 策略不可编译时不静默失效：回退内置规则，但保留策略声明的
		// captureOriginal，避免失败路径改变原文采集行为。
		set, _ = CompileDetectorSetWithCapture(nil, p.CaptureOriginal)
	}
	detectorSetCache.store(key, set)
	return set
}

func detectorSetKey(specs []DetectorSpec, captureOriginal bool) string {
	normalized := make([]DetectorSpec, len(specs))
	copy(normalized, specs)
	sort.Slice(normalized, func(i, j int) bool { return normalized[i].Category < normalized[j].Category })
	data, err := json.Marshal(normalized)
	if err != nil {
		return fmt.Sprintf("%t:%d", captureOriginal, len(specs))
	}
	return fmt.Sprintf("%t:%s", captureOriginal, data)
}

// detectorSetCacheState 是按插入顺序淘汰的有界缓存。sync.Map 没有容量上限，
// 长驻 helper 收到多版策略后会把每个版本指纹永久保留。
type detectorSetCacheState struct {
	mu      sync.Mutex
	entries map[string]DetectorSet
	order   []string
}

func newDetectorSetCacheState() *detectorSetCacheState {
	return &detectorSetCacheState{entries: make(map[string]DetectorSet)}
}

func (c *detectorSetCacheState) load(key string) (DetectorSet, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	set, ok := c.entries[key]
	return set, ok
}

func (c *detectorSetCacheState) store(key string, set DetectorSet) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; exists {
		c.entries[key] = set
		return
	}
	for len(c.entries) >= maxDetectorSetCacheEntries && len(c.order) > 0 {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.entries, oldest)
	}
	c.entries[key] = set
	c.order = append(c.order, key)
}

func (c *detectorSetCacheState) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
