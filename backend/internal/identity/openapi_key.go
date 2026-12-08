package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// OpenAPI 密钥格式：axo_<key_id>_<secret>。
//   - key_id 为 8 字节随机数的 16 位小写十六进制，全局唯一，便于审计检索；
//   - secret 为 32 字节随机数的 64 位小写十六进制；
//   - 服务端只保存 secret 的 SHA-256，原始完整密钥只在创建响应返回一次。
const (
	openAPIKeyPrefix     = "axo_"
	openAPIKeyIDHexLen   = 16
	openAPIKeySecretLen  = 64
	openAPIKeyIDBytes    = openAPIKeyIDHexLen / 2
	openAPIKeySecretSize = openAPIKeySecretLen / 2
)

// ErrOpenAPIKeyNameTaken 表示同一组织内已存在同名密钥。
var ErrOpenAPIKeyNameTaken = errors.New("identity: openapi key name already taken")

// ErrInvalidOpenAPIKey 表示密钥格式错误、不存在、已禁用或已过期。
// 调用方不应区分这些原因，统一按鉴权失败处理。
var ErrInvalidOpenAPIKey = errors.New("identity: invalid openapi key")

// ErrInvalidCursor 表示列表分页游标无法解析。
var ErrInvalidCursor = errors.New("identity: invalid cursor")

// OpenAPIKey 是 OpenAPI 密钥的领域对象。SecretHash 只用于服务端校验，
// 绝不进入 API 响应。
type OpenAPIKey struct {
	ID             string
	OrganizationID string
	Name           string
	Description    string
	KeyID          string
	SecretHash     string
	Scopes         []string
	DisabledAt     *time.Time
	ExpiresAt      *time.Time
	LastUsedAt     *time.Time
	CreatedByID    string
	CreatedByName  string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Prefix 返回展示用前缀 axo_<key_id>_；secret 不在其中。
func (k OpenAPIKey) Prefix() string {
	return openAPIKeyPrefix + k.KeyID + "_"
}

// IsDisabled 报告密钥是否已被禁用。
func (k OpenAPIKey) IsDisabled() bool {
	return k.DisabledAt != nil
}

// IsExpired 报告密钥在 now 是否已过期。
func (k OpenAPIKey) IsExpired(now time.Time) bool {
	return k.ExpiresAt != nil && !now.Before(*k.ExpiresAt)
}

// Active 报告密钥在 now 是否可用于鉴权。
func (k OpenAPIKey) Active(now time.Time) bool {
	return !k.IsDisabled() && !k.IsExpired(now) && k.SecretHash != ""
}

// HasScope 精确匹配 permission code，不做通配。
func (k OpenAPIKey) HasScope(perm string) bool {
	for _, scope := range k.Scopes {
		if scope == perm {
			return true
		}
	}
	return false
}

// CreateOpenAPIKey 是创建密钥的存储输入；SecretHash 由调用方在生成后传入。
type CreateOpenAPIKey struct {
	Name          string
	Description   string
	KeyID         string
	SecretHash    string
	Scopes        []string
	ExpiresAt     *time.Time
	CreatedByID   string
	CreatedByName string
}

// OpenAPIKeyPatch 携带可选的密钥变更。指针为 nil 表示字段缺省不变；
// ExpiresAtSet 为 true 且 ExpiresAt 为 nil 表示显式清除过期时间。
type OpenAPIKeyPatch struct {
	Name         *string
	Description  *string
	Scopes       []string
	Disabled     *bool
	ExpiresAtSet bool
	ExpiresAt    *time.Time
}

// NewOpenAPIKeyMaterial 生成密钥材料：完整原文、key_id 与 secret 的 SHA-256。
// 原始密钥由调用方只返回给创建者一次。
func NewOpenAPIKeyMaterial() (raw, keyID, secretHash string, err error) {
	idBuf := make([]byte, openAPIKeyIDBytes)
	if _, err := rand.Read(idBuf); err != nil {
		return "", "", "", err
	}
	secretBuf := make([]byte, openAPIKeySecretSize)
	if _, err := rand.Read(secretBuf); err != nil {
		return "", "", "", err
	}
	keyID = hex.EncodeToString(idBuf)
	secret := hex.EncodeToString(secretBuf)
	return openAPIKeyPrefix + keyID + "_" + secret, keyID, HashOpenAPIKeySecret(secret), nil
}

// HashOpenAPIKeySecret 返回 secret 文本的 SHA-256 十六进制摘要。
func HashOpenAPIKeySecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// ParseOpenAPIKey 解析 axo_<key_id>_<secret>，只接受小写十六进制。
// 格式不符合时返回 ok=false；调用方按鉴权失败处理，不区分原因。
func ParseOpenAPIKey(raw string) (keyID, secret string, ok bool) {
	if !strings.HasPrefix(raw, openAPIKeyPrefix) {
		return "", "", false
	}
	rest := raw[len(openAPIKeyPrefix):]
	keyID, secret, found := strings.Cut(rest, "_")
	// secret 自身不含下划线；多段说明格式错误。
	if !found || strings.Contains(secret, "_") {
		return "", "", false
	}
	if len(keyID) != openAPIKeyIDHexLen || len(secret) != openAPIKeySecretLen {
		return "", "", false
	}
	if !isLowerHex(keyID) || !isLowerHex(secret) {
		return "", "", false
	}
	return keyID, secret, true
}

// ConstantTimeHashEqual 以常量时间比较两个十六进制摘要，避免按字节提前返回。
func ConstantTimeHashEqual(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func isLowerHex(s string) bool {
	for _, c := range s {
		switch {
		case c >= '0' && c <= '9':
		case c >= 'a' && c <= 'f':
		default:
			return false
		}
	}
	return true
}
