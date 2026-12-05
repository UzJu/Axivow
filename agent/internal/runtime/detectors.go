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
// 因此运行时行为以平台策略为准，硬编码不再拥有最终话语权。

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
)

// DetectorSet 是编译后的识别规则集合，可直接用于字段脱敏。
type DetectorSet struct {
	detectors []detector
	specs     []DetectorSpec
	// captureOriginal 为 true 时，命中原文样本会随检测结果返回并上报。
	captureOriginal bool
}

// builtinDetectorSpecs 是未收到平台策略时的兜底规则。正则与后端
// backend/internal/dlp 的内置目录保持一致；修改任一端都要同步另一端。
func builtinDetectorSpecs() []DetectorSpec {
	return []DetectorSpec{
		{
			Category:    "secret.private_key",
			Name:        "私钥内容",
			Description: "PEM（RSA/EC/OpenSSH）私钥块",
			Pattern:     `(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`,
			Builtin:     true,
		},
		{
			Category:    "cloud.aws_access_key",
			Name:        "AWS 访问密钥 ID",
			Description: "AKIA/ASIA 等前缀的 AWS Access Key ID",
			Pattern:     `\b(?:A3T[A-Z0-9]|AKIA|ASIA|ABIA|ACCA)[A-Z0-9]{16}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.aws_secret_key",
			Name:        "AWS Secret Access Key",
			Description: "aws_secret_access_key 赋值中的 40 位密钥",
			Pattern:     `(?i)aws_secret_access_key\s*[:=]\s*["']?[A-Za-z0-9/+=]{40}["']?`,
			Builtin:     true,
		},
		{
			Category:    "cloud.gcp_api_key",
			Name:        "Google Cloud API Key",
			Description: "AIza 前缀的 GCP API Key",
			Pattern:     `\bAIza[0-9A-Za-z_-]{35}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.gcp_oauth_secret",
			Name:        "Google OAuth 客户端密钥",
			Description: "GOCSPX 前缀的 OAuth client secret",
			Pattern:     `\bGOCSPX-[A-Za-z0-9_-]{28}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.azure_storage_key",
			Name:        "Azure 存储账户密钥",
			Description: "AccountKey= 后的 88 位 Base64 存储密钥",
			Pattern:     `(?i)accountkey\s*=\s*[A-Za-z0-9+/]{86}==`,
			Builtin:     true,
		},
		{
			Category:    "cloud.aliyun_access_key",
			Name:        "阿里云 AccessKey ID",
			Description: "LTAI 前缀的阿里云 AccessKey ID",
			Pattern:     `\bLTAI[A-Za-z0-9]{12,20}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.tencent_secret_id",
			Name:        "腾讯云 SecretId",
			Description: "AKID 前缀的腾讯云 SecretId",
			Pattern:     `\bAKID[A-Za-z0-9]{13,32}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.volcengine_access_key",
			Name:        "火山引擎 AccessKey",
			Description: "AKLT/AKTP 前缀的火山引擎 AccessKey",
			Pattern:     `\b(?:AKLT|AKTP)[A-Za-z0-9]{40,70}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.github_token",
			Name:        "GitHub 令牌",
			Description: "ghp_/gho_/ghu_/ghs_/ghr_ 与 github_pat_ 令牌",
			Pattern:     `\b(?:gh[pousr]_[A-Za-z0-9]{36}|github_pat_[A-Za-z0-9_]{82})\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.gitlab_token",
			Name:        "GitLab 令牌",
			Description: "glpat- 前缀的 GitLab Personal Access Token",
			Pattern:     `\bglpat-[A-Za-z0-9_-]{20,}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.slack_token",
			Name:        "Slack 令牌",
			Description: "xoxb/xoxp/xoxr 等 Slack 令牌",
			Pattern:     `\bxox[baprs]-[A-Za-z0-9-]{10,}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.stripe_key",
			Name:        "Stripe 密钥",
			Description: "Stripe live 模式 secret/restricted key",
			Pattern:     `\b(?:sk|rk)_live_[0-9A-Za-z]{24,}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.digitalocean_token",
			Name:        "DigitalOcean 令牌",
			Description: "dop_v1_ 前缀的 DigitalOcean API Token",
			Pattern:     `\bdop_v1_[a-f0-9]{64}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.huggingface_token",
			Name:        "Hugging Face 令牌",
			Description: "hf_ 前缀的 Hugging Face Access Token",
			Pattern:     `\bhf_[A-Za-z0-9]{34}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.npm_token",
			Name:        "npm 令牌",
			Description: "npm_ 前缀的 npm Access Token",
			Pattern:     `\bnpm_[A-Za-z0-9]{36}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.sendgrid_key",
			Name:        "SendGrid 密钥",
			Description: "SG. 前缀的 SendGrid API Key",
			Pattern:     `\bSG\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]{43}\b`,
			Builtin:     true,
		},
		{
			Category:    "cloud.shopify_token",
			Name:        "Shopify 令牌",
			Description: "shpat_ 前缀的 Shopify Admin API Token",
			Pattern:     `\bshpat_[a-fA-F0-9]{32}\b`,
			Builtin:     true,
		},
		{
			Category:    "secret.jwt",
			Name:        "JWT 令牌",
			Description: "三段式 JSON Web Token",
			Pattern:     `\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`,
			Builtin:     true,
		},
		{
			Category:    "secret.connection_string",
			Name:        "数据库/消息连接串",
			Description: "包含口令的 postgres/mysql/mongodb/redis 等连接串",
			Pattern:     `(?i)\b(?:postgres(?:ql)?|mysql|mariadb|mongodb(?:\+srv)?|redis|rediss|amqps?|mssql|sqlserver)://[^\s"'<>]*:[^\s"'<>@]+@[^\s"'<>]+`,
			Builtin:     true,
		},
		{
			Category:    "secret.basic_auth",
			Name:        "Basic 认证头",
			Description: "Authorization: Basic 头中的凭据",
			Pattern:     `(?i)\bauthorization\s*:\s*basic\s+[A-Za-z0-9+/=]{8,}`,
			Builtin:     true,
		},
		{
			Category:    "secret.bearer_token",
			Name:        "Bearer 令牌头",
			Description: "Authorization: Bearer 头中的访问令牌",
			Pattern:     `(?i)\bauthorization\s*:\s*bearer\s+[A-Za-z0-9._~+/-]{16,}`,
			Builtin:     true,
		},
		{
			Category:    "secret.api_key",
			Name:        "通用 API 密钥",
			Description: "常见平台 API Key、访问令牌（兜底）",
			Pattern:     `(sk-ant-[A-Za-z0-9_-]{8,}|sk-[A-Za-z0-9]{20,}|ghp_[A-Za-z0-9]{30,}|AIza[0-9A-Za-z_-]{30,}|xox[baprs]-[A-Za-z0-9-]{10,})`,
			Builtin:     true,
		},
		{
			Category:    "credential.password",
			Name:        "口令与令牌赋值",
			Description: "password/secret/api_key/token 等键值赋值中的凭证",
			Pattern:     `(?i)(password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|secret[_-]?key|client[_-]?secret|auth[_-]?token)\s*[:=]\s*["']?[^\s"']{8,}["']?`,
			Builtin:     true,
		},
		{
			Category:    "finance.iban",
			Name:        "IBAN 银行账号",
			Description: "常见国家 IBAN 格式的银行账号",
			Pattern:     `\b(?:DE[0-9]{20}|FR[0-9]{25}|GB[0-9]{2}[A-Z]{4}[0-9]{14}|NL[0-9]{2}[A-Z]{4}[0-9]{10}|ES[0-9]{22}|IT[0-9]{2}[A-Z][0-9]{10}[A-Z0-9]{12}|CH[0-9]{2}[A-Z0-9]{5}[0-9]{12})\b`,
			Builtin:     true,
		},
		{
			Category:    "finance.swift_bic",
			Name:        "SWIFT/BIC 代码",
			Description: "标注为 swift/bic 的银行识别码",
			Pattern:     `(?i)\b(?:swift|bic)(?:\s*code)?\s*[:#]?\s*[A-Z]{6}[A-Z0-9]{2}(?:[A-Z0-9]{3})?\b`,
			Builtin:     true,
		},
		{
			Category:    "finance.crypto_wallet",
			Name:        "加密货币钱包地址",
			Description: "比特币与以太坊钱包地址",
			Pattern:     `\b(?:bc1[a-z0-9]{25,62}|[13][a-km-zA-HJ-NP-Z1-9]{25,34}|0x[a-fA-F0-9]{40})\b`,
			Builtin:     true,
		},
		{
			Category:    "pii.cn_id",
			Name:        "中国大陆身份证号",
			Description: "18 位身份证号（含出生日期形态）",
			Pattern:     `\b[1-9][0-9]{5}(?:18|19|20)[0-9]{2}(?:0[1-9]|1[0-2])(?:0[1-9]|[12][0-9]|3[01])[0-9]{3}[0-9Xx]\b`,
			Builtin:     true,
		},
		{
			Category:    "pii.phone",
			Name:        "电话号码",
			Description: "按电话号码分组形态检测 8-15 位号码（支持国际区号、括号与分隔符）",
			Pattern:     `\+\d{8,15}|\+\d{1,3}[ -]\d{7,12}|\(\d{2,4}\)[ -]?\d{3}[ -]\d{4}|\d{2,4}[ -]\d{3,4}[ -]\d{4}|\d{3,4}[ -]\d{7,8}|\b1[3-9]\d{9}\b`,
			Validator:   "phone_digits",
			Builtin:     true,
		},
		{
			Category:    "pii.credit_card",
			Name:        "银行卡号",
			Description: "通过 Luhn 校验的银行卡号",
			Pattern:     `(?:\d[ -]?){12,18}\d`,
			Validator:   "luhn",
			Builtin:     true,
		},
		{
			Category:    "pii.us_ssn",
			Name:        "美国社会安全号",
			Description: "标注为 SSN 的 9 位社会安全号",
			Pattern:     `(?i)\b(?:ssn|social security(?: number)?)\s*[#:=]?\s*[0-9]{3}-[0-9]{2}-[0-9]{4}\b`,
			Builtin:     true,
		},
		{
			Category:    "pii.passport",
			Name:        "护照号码",
			Description: "标注为 passport 的 6-9 位护照号码",
			Pattern:     `(?i)\bpassport(?:\s*(?:no|number|#))?\s*[:#]?\s*[A-Z0-9]{6,9}\b`,
			Builtin:     true,
		},
		{
			Category:    "pii.email",
			Name:        "邮箱地址",
			Description: "电子邮箱",
			Pattern:     `[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`,
			Builtin:     true,
		},
	}
}

var (
	defaultDetectorOnce sync.Once
	defaultDetectorSet  DetectorSet
	defaultPolicyOnce   sync.Once
	defaultPolicySet    DetectorSet
	detectorSetCache    sync.Map // 规则指纹 -> DetectorSet，避免每个事件重复编译
)

// DefaultDetectorSet 返回只含内置规则、且不采集命中原文的集合，供健康探针和
// 内部日志类脱敏使用。端点事件 DLP 走 Policy.DetectorSet，未收到平台规则时
// 使用按产品默认采集原文的 defaultPolicyDetectorSet。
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

// defaultPolicyDetectorSet 是未收到平台规则时的内置规则集：按产品默认采集
// 命中原文样本（与部署默认 dlp.capture_original: true 一致），使控制台
// “查看原文”不依赖先发布策略；平台策略声明规则且 captureOriginal=false 时
// 以策略值为准。
func defaultPolicyDetectorSet() DetectorSet {
	defaultPolicyOnce.Do(func() {
		set, err := CompileDetectorSetWithCapture(nil, true)
		if err != nil {
			defaultPolicySet = DetectorSet{}
			return
		}
		defaultPolicySet = set
	})
	return defaultPolicySet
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
// 端点 DLP 变成静默失效。
func (p Policy) DetectorSet() DetectorSet {
	if len(p.Detectors) == 0 && !p.CaptureOriginal {
		// 未收到平台策略（或策略未声明规则）：使用内置规则集，并按产品默认
		// 采集命中原文样本。控制台发布的敏感策略始终携带规则列表，因此
		// 显式关闭 captureOriginal 时走下面的按策略编译分支。
		return defaultPolicyDetectorSet()
	}
	key := detectorSetKey(p.Detectors, p.CaptureOriginal)
	if cached, ok := detectorSetCache.Load(key); ok {
		return cached.(DetectorSet)
	}
	set, err := CompileDetectorSetWithCapture(p.Detectors, p.CaptureOriginal)
	if err != nil {
		// 策略不可编译时不静默失效：回退内置规则，但保留策略声明的
		// captureOriginal，避免失败路径改变原文采集行为。
		set, _ = CompileDetectorSetWithCapture(nil, p.CaptureOriginal)
	}
	detectorSetCache.Store(key, set)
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
