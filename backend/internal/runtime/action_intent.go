package runtime

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Control action intent 的输入边界。数值与 OpenAPI ControlActionIntentCreate
// 保持可解释的一致；参数是已经脱敏、可直接绑定进命令的内容。
const (
	MaxActionIntentParametersBytes = 64 << 10
	MaxActionIntentReasonLength    = 2000
	MaxActionIntentTargetIDLength  = 256
	MaxActionIntentIdempotencyKey  = 256
	MaxActionIntentParamKeyLength  = 128
	MaxActionIntentParamValLength  = 8192

	// DefaultActionIntentTTL 是调用方未指定有效期时的默认窗口。
	DefaultActionIntentTTL = time.Hour
	// MaxActionIntentTTL 与 OpenAPI expires_in_seconds 上限一致。
	MaxActionIntentTTL = 24 * time.Hour
)

// ErrInvalidIntent 表示 intent 输入不满足允许列表、必填项或大小约束。
var ErrInvalidIntent = errors.New("runtime: invalid action intent")

// ActionIntent 是不可变控制动作意图。创建后 target 与 parameters 不得修改；
// 任何变化都必须构造新的 intent（新的 idempotency key）。
type ActionIntent struct {
	// Type 是动作类型：kill_switch、uninstall、scan、recover。
	Type string
	// TargetType/TargetID 是授权目标。recover 的 target 是被恢复的动作。
	TargetType string
	TargetID   string
	// Parameters 是已脱敏的动作参数，绑定进 params_hash/intent_hash。
	Parameters map[string]string
	Reason     string
	// IdempotencyKey 必填，用于阻止同一意图被重复创建。
	IdempotencyKey string
	// ExpiresAt 为空时由 ActionService 使用默认 TTL。
	ExpiresAt *time.Time
	// RequestedBy 是发起人标识；ActionService 会用已认证 principal 补齐/覆盖。
	RequestedBy string
}

// allowedIntentTargets 定义动作类型允许的目标类型。未列出的组合一律拒绝，
// 避免调用方把 kill_switch 指向 control action 等无意义目标。
var allowedIntentTargets = map[string]map[string]bool{
	"kill_switch": {
		"endpoint": true,
		"agent":    true,
		"session":  true,
	},
	"uninstall": {"endpoint": true},
	"scan":      {"endpoint": true},
	"recover":   {"action": true},
}

// KnownActionIntentType reports whether typ is an allowed intent action type.
func KnownActionIntentType(typ string) bool {
	_, ok := allowedIntentTargets[typ]
	return ok
}

// Validate 校验 intent 的类型/目标允许列表、必填字段、长度与参数总大小。
// 返回值包装 ErrInvalidIntent，调用方可据此映射 400。
func (i ActionIntent) Validate() error {
	typ := strings.TrimSpace(i.Type)
	if typ == "" {
		return fmt.Errorf("%w: action 不能为空", ErrInvalidIntent)
	}
	targets, ok := allowedIntentTargets[typ]
	if !ok {
		return fmt.Errorf("%w: 不支持的动作类型 %q", ErrInvalidIntent, typ)
	}
	targetType := strings.TrimSpace(i.TargetType)
	if targetType == "" {
		return fmt.Errorf("%w: target_type 不能为空", ErrInvalidIntent)
	}
	if !targets[targetType] {
		return fmt.Errorf("%w: %s 不允许目标类型 %q", ErrInvalidIntent, typ, targetType)
	}
	targetID := strings.TrimSpace(i.TargetID)
	if targetID == "" {
		return fmt.Errorf("%w: target_id 不能为空", ErrInvalidIntent)
	}
	if len(targetID) > MaxActionIntentTargetIDLength {
		return fmt.Errorf("%w: target_id 超过 %d 字符", ErrInvalidIntent, MaxActionIntentTargetIDLength)
	}
	key := strings.TrimSpace(i.IdempotencyKey)
	if key == "" {
		return fmt.Errorf("%w: idempotency_key 必填", ErrInvalidIntent)
	}
	if len(key) > MaxActionIntentIdempotencyKey {
		return fmt.Errorf("%w: idempotency_key 超过 %d 字符", ErrInvalidIntent, MaxActionIntentIdempotencyKey)
	}
	reason := strings.TrimSpace(i.Reason)
	if reason == "" {
		return fmt.Errorf("%w: reason 必填", ErrInvalidIntent)
	}
	if len(reason) > MaxActionIntentReasonLength {
		return fmt.Errorf("%w: reason 超过 %d 字符", ErrInvalidIntent, MaxActionIntentReasonLength)
	}
	if err := validateParameters(i.Parameters); err != nil {
		return err
	}
	return nil
}

func validateParameters(params map[string]string) error {
	for key, value := range params {
		if strings.TrimSpace(key) == "" {
			return fmt.Errorf("%w: parameters 不允许空键", ErrInvalidIntent)
		}
		if len(key) > MaxActionIntentParamKeyLength {
			return fmt.Errorf("%w: 参数名超过 %d 字符", ErrInvalidIntent, MaxActionIntentParamKeyLength)
		}
		if len(value) > MaxActionIntentParamValLength {
			return fmt.Errorf("%w: 参数 %q 超过 %d 字符", ErrInvalidIntent, key, MaxActionIntentParamValLength)
		}
	}
	encoded, err := canonicalParameters(params)
	if err != nil {
		return fmt.Errorf("%w: 参数无法序列化: %v", ErrInvalidIntent, err)
	}
	if len(encoded) > MaxActionIntentParametersBytes {
		return fmt.Errorf("%w: 参数总大小超过 %d 字节", ErrInvalidIntent, MaxActionIntentParametersBytes)
	}
	return nil
}

// IntentHash 是 canonical JSON（固定字段顺序、键排序、无多余空白）的
// SHA-256 hex。它绑定动作类型、目标与参数，审批 grant 不可复用于其他意图。
func (i ActionIntent) IntentHash() (string, error) {
	params, err := normalizedParameters(i.Parameters)
	if err != nil {
		return "", err
	}
	payload := canonicalIntent{
		Action:     strings.TrimSpace(i.Type),
		TargetType: strings.TrimSpace(i.TargetType),
		TargetID:   strings.TrimSpace(i.TargetID),
		Parameters: params,
	}
	return hashCanonical(payload)
}

// ParamsHash 只绑定参数 JSON 的 SHA-256 hex；approval grant 用它校验执行参数
// 是否仍是审批时的参数。
func (i ActionIntent) ParamsHash() (string, error) {
	params, err := normalizedParameters(i.Parameters)
	if err != nil {
		return "", err
	}
	return hashCanonical(params)
}

// ParametersHash 对已存储的参数重算 params_hash，供响应/投递侧复核。
func ParametersHash(params map[string]string) (string, error) {
	normalized, err := normalizedParameters(params)
	if err != nil {
		return "", err
	}
	return hashCanonical(normalized)
}

type canonicalIntent struct {
	Action     string            `json:"action"`
	TargetType string            `json:"target_type"`
	TargetID   string            `json:"target_id"`
	Parameters map[string]string `json:"parameters"`
}

func normalizedParameters(params map[string]string) (map[string]string, error) {
	out := make(map[string]string, len(params))
	for key, value := range params {
		out[key] = value
	}
	return out, nil
}

func canonicalParameters(params map[string]string) ([]byte, error) {
	normalized, err := normalizedParameters(params)
	if err != nil {
		return nil, err
	}
	return canonicalJSON(normalized)
}

func hashCanonical(v any) (string, error) {
	data, err := canonicalJSON(v)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// canonicalJSON uses encoding/json's deterministic struct order and sorted map
// keys, disables HTML escaping, and emits no trailing whitespace.
func canonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
