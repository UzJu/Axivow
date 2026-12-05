package httptransport

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// openAPIKeyNameMaxRunes / DescriptionMaxRunes 来自 OpenAPI 契约的 maxLength。
const (
	openAPIKeyNameMaxRunes        = 100
	openAPIKeyDescriptionMaxRunes = 500
)

// openAPIKeyJSON 是 OpenAPI OpenAPIKey schema。secret 与 secret_hash 永不返回。
type openAPIKeyJSON struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	KeyID         string     `json:"key_id"`
	Prefix        string     `json:"prefix"`
	Scopes        []string   `json:"scopes"`
	Disabled      bool       `json:"disabled"`
	ExpiresAt     *time.Time `json:"expires_at"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	CreatedByID   string     `json:"created_by_id"`
	CreatedByName string     `json:"created_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

func toOpenAPIKeyJSON(k identity.OpenAPIKey) openAPIKeyJSON {
	scopes := k.Scopes
	if scopes == nil {
		scopes = []string{}
	}
	return openAPIKeyJSON{
		ID:            k.ID,
		Name:          k.Name,
		Description:   k.Description,
		KeyID:         k.KeyID,
		Prefix:        k.Prefix(),
		Scopes:        scopes,
		Disabled:      k.IsDisabled(),
		ExpiresAt:     k.ExpiresAt,
		LastUsedAt:    k.LastUsedAt,
		CreatedByID:   k.CreatedByID,
		CreatedByName: k.CreatedByName,
		CreatedAt:     k.CreatedAt,
		UpdatedAt:     k.UpdatedAt,
	}
}

type openAPIKeyCreateRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Scopes      []string `json:"scopes"`
	// ExpiresAt 省略或 null 都表示永不过期。
	ExpiresAt *string `json:"expires_at"`
}

type openAPIKeyCreateResponse struct {
	Key    openAPIKeyJSON `json:"key"`
	Secret string         `json:"secret"`
}

// callerPermissions 返回调用者自身权限：API key 用 scope 集合，会话用户用角色矩阵。
func callerPermissions(p principal) []string {
	if p.APIKey != nil {
		return p.Permissions
	}
	return identity.PermissionsFor(p.User.Role)
}

// validateOpenAPIKeyScopes 校验 scopes 非空、全部已注册，且不超出调用者权限。
// 返回去重后的 scopes；失败时返回面向接口的错误码与提示。
func validateOpenAPIKeyScopes(scopes, caller []string) ([]string, string, string) {
	if len(scopes) == 0 {
		return nil, "invalid_request", "scopes 不能为空"
	}
	registered := make(map[string]bool, len(identity.AllPermissions()))
	for _, code := range identity.AllPermissions() {
		registered[code] = true
	}
	allowed := make(map[string]bool, len(caller))
	for _, code := range caller {
		allowed[code] = true
	}
	seen := make(map[string]bool, len(scopes))
	deduped := make([]string, 0, len(scopes))
	for _, raw := range scopes {
		code := strings.TrimSpace(raw)
		if code == "" {
			return nil, "invalid_scope", "scopes 包含空权限码"
		}
		if !registered[code] {
			return nil, "invalid_scope", "scopes 包含未注册的权限码: " + code
		}
		if !allowed[code] {
			return nil, "invalid_scope", "scopes 超出调用者自身权限: " + code
		}
		if seen[code] {
			continue
		}
		seen[code] = true
		deduped = append(deduped, code)
	}
	return deduped, "", ""
}

// validateOpenAPIKeyName 校验并规范化名称；返回错误提示，空串表示通过。
func validateOpenAPIKeyName(name string) (string, string) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "", "name 不能为空"
	}
	if utf8.RuneCountInString(trimmed) > openAPIKeyNameMaxRunes {
		return "", "name 长度不能超过 100 个字符"
	}
	return trimmed, ""
}

func validateOpenAPIKeyDescription(description string) string {
	if utf8.RuneCountInString(description) > openAPIKeyDescriptionMaxRunes {
		return "description 长度不能超过 500 个字符"
	}
	return ""
}

// parseOpenAPIKeyExpiry 解析 RFC 3339 时间。创建要求必须晚于当前时刻；
// PATCH 允许设置为过去时间（等价于立即过期），与 OpenAPI 契约一致。
func parseOpenAPIKeyExpiry(raw string, requireFuture bool) (*time.Time, bool) {
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, false
	}
	if requireFuture && !parsed.After(time.Now()) {
		return nil, false
	}
	parsed = parsed.UTC()
	return &parsed, true
}

func (s *server) handleCreateOpenAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	var req openAPIKeyCreateRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_request", "请求体不是有效 JSON")
		return
	}
	name, msg := validateOpenAPIKeyName(req.Name)
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	if msg := validateOpenAPIKeyDescription(req.Description); msg != "" {
		writeError(w, r, http.StatusBadRequest, "invalid_request", msg)
		return
	}
	scopes, code, msg := validateOpenAPIKeyScopes(req.Scopes, callerPermissions(p))
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, code, msg)
		return
	}
	var expiresAt *time.Time
	if req.ExpiresAt != nil {
		parsed, ok := parseOpenAPIKeyExpiry(*req.ExpiresAt, true)
		if !ok {
			writeError(w, r, http.StatusBadRequest, "invalid_request", "expires_at 必须是未来的 RFC 3339 时间")
			return
		}
		expiresAt = parsed
	}

	raw, keyID, secretHash, err := identity.NewOpenAPIKeyMaterial()
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "internal_error", "生成密钥失败")
		return
	}

	// API key 自己创建密钥时，以密钥记录创建者身份。
	createdByID, createdByName := p.User.ID, p.User.DisplayName
	if p.APIKey != nil {
		createdByID, createdByName = p.APIKey.ID, p.APIKey.Name
	}

	key, err := s.identity.CreateOpenAPIKey(r.Context(), p.User.OrganizationID, identity.CreateOpenAPIKey{
		Name:          name,
		Description:   req.Description,
		KeyID:         keyID,
		SecretHash:    secretHash,
		Scopes:        scopes,
		ExpiresAt:     expiresAt,
		CreatedByID:   createdByID,
		CreatedByName: createdByName,
	})
	if err != nil {
		if errors.Is(err, identity.ErrOpenAPIKeyNameTaken) {
			writeError(w, r, http.StatusConflict, "name_taken", "同名 OpenAPI 密钥已存在")
			return
		}
		s.logger.Error("创建 OpenAPI 密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "创建密钥失败")
		return
	}

	// 审计只记录元数据；绝不写入 secret 或 secret_hash。
	s.recordAudit(r, "openapi_key.create", "openapi_key", key.ID, "success", map[string]any{
		"name":        key.Name,
		"key_id":      key.KeyID,
		"scope_count": len(key.Scopes),
		"expires_at":  key.ExpiresAt,
	})
	// 原始完整密钥只在此响应出现一次。
	writeJSON(w, http.StatusCreated, openAPIKeyCreateResponse{
		Key:    toOpenAPIKeyJSON(key),
		Secret: raw,
	})
}

func (s *server) handleListOpenAPIKeys(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	keys, next, err := s.identity.ListOpenAPIKeys(r.Context(), p.User.OrganizationID,
		r.URL.Query().Get("cursor"), parseLimit(r))
	if err != nil {
		if errors.Is(err, identity.ErrInvalidCursor) {
			writeError(w, r, http.StatusBadRequest, "invalid_cursor", "分页游标无效")
			return
		}
		s.logger.Error("查询 OpenAPI 密钥列表失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询密钥失败")
		return
	}
	out := make([]openAPIKeyJSON, 0, len(keys))
	for _, key := range keys {
		out = append(out, toOpenAPIKeyJSON(key))
	}
	writeList(w, out, next)
}

func (s *server) handleGetOpenAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	key, err := s.identity.GetOpenAPIKey(r.Context(), p.User.OrganizationID, r.PathValue("id"))
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "OpenAPI 密钥不存在")
			return
		}
		s.logger.Error("查询 OpenAPI 密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "查询密钥失败")
		return
	}
	writeJSON(w, http.StatusOK, toOpenAPIKeyJSON(key))
}

// openAPIKeyPatch 解码 PATCH 请求；raw 为 nil 表示字段缺省。
func parseOpenAPIKeyPatch(w http.ResponseWriter, r *http.Request, caller []string) (*identity.OpenAPIKeyPatch, string, string) {
	var raw map[string]json.RawMessage
	if err := decodeJSON(w, r, &raw); err != nil {
		return nil, "invalid_request", "请求体不是有效 JSON"
	}
	allowed := map[string]bool{
		"name": true, "description": true, "scopes": true, "disabled": true, "expires_at": true,
	}
	for field := range raw {
		if !allowed[field] {
			return nil, "invalid_request", "不支持的字段: " + field
		}
	}

	patch := &identity.OpenAPIKeyPatch{}
	if value, ok := raw["name"]; ok {
		var name string
		if err := json.Unmarshal(value, &name); err != nil {
			return nil, "invalid_request", "name 必须是字符串"
		}
		normalized, msg := validateOpenAPIKeyName(name)
		if msg != "" {
			return nil, "invalid_request", msg
		}
		patch.Name = &normalized
	}
	if value, ok := raw["description"]; ok {
		var description string
		if err := json.Unmarshal(value, &description); err != nil {
			return nil, "invalid_request", "description 必须是字符串"
		}
		if msg := validateOpenAPIKeyDescription(description); msg != "" {
			return nil, "invalid_request", msg
		}
		patch.Description = &description
	}
	if value, ok := raw["scopes"]; ok {
		var scopes []string
		if err := json.Unmarshal(value, &scopes); err != nil {
			return nil, "invalid_request", "scopes 必须是字符串数组"
		}
		deduped, code, msg := validateOpenAPIKeyScopes(scopes, caller)
		if msg != "" {
			return nil, code, msg
		}
		patch.Scopes = deduped
	}
	if value, ok := raw["disabled"]; ok {
		var disabled bool
		if err := json.Unmarshal(value, &disabled); err != nil {
			return nil, "invalid_request", "disabled 必须是布尔值"
		}
		patch.Disabled = &disabled
	}
	if value, ok := raw["expires_at"]; ok {
		patch.ExpiresAtSet = true
		// 显式 null 表示清除过期时间。
		if string(value) != "null" {
			var expiry string
			if err := json.Unmarshal(value, &expiry); err != nil {
				return nil, "invalid_request", "expires_at 必须是 RFC 3339 时间或 null"
			}
			parsed, ok := parseOpenAPIKeyExpiry(expiry, false)
			if !ok {
				return nil, "invalid_request", "expires_at 必须是 RFC 3339 时间"
			}
			patch.ExpiresAt = parsed
		}
	}
	return patch, "", ""
}

func (s *server) handleUpdateOpenAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	keyID := r.PathValue("id")

	patch, code, msg := parseOpenAPIKeyPatch(w, r, callerPermissions(p))
	if msg != "" {
		writeError(w, r, http.StatusBadRequest, code, msg)
		return
	}
	key, err := s.identity.UpdateOpenAPIKey(r.Context(), p.User.OrganizationID, keyID, *patch)
	if err != nil {
		switch {
		case errors.Is(err, identity.ErrNotFound):
			writeError(w, r, http.StatusNotFound, "not_found", "OpenAPI 密钥不存在")
		case errors.Is(err, identity.ErrOpenAPIKeyNameTaken):
			writeError(w, r, http.StatusConflict, "name_taken", "同名 OpenAPI 密钥已存在")
		default:
			s.logger.Error("更新 OpenAPI 密钥失败", "error", err)
			writeError(w, r, http.StatusInternalServerError, "internal_error", "更新密钥失败")
		}
		return
	}

	s.recordAudit(r, "openapi_key.update", "openapi_key", key.ID, "success", map[string]any{
		"name":        key.Name,
		"key_id":      key.KeyID,
		"scope_count": len(key.Scopes),
		"disabled":    key.IsDisabled(),
		"expires_at":  key.ExpiresAt,
	})
	writeJSON(w, http.StatusOK, toOpenAPIKeyJSON(key))
}

func (s *server) handleDeleteOpenAPIKey(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	keyID := r.PathValue("id")

	key, err := s.identity.GetOpenAPIKey(r.Context(), p.User.OrganizationID, keyID)
	if err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "OpenAPI 密钥不存在")
			return
		}
		s.logger.Error("查询 OpenAPI 密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "删除密钥失败")
		return
	}
	if err := s.identity.DeleteOpenAPIKey(r.Context(), p.User.OrganizationID, keyID); err != nil {
		if errors.Is(err, identity.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "not_found", "OpenAPI 密钥不存在")
			return
		}
		s.logger.Error("删除 OpenAPI 密钥失败", "error", err)
		writeError(w, r, http.StatusInternalServerError, "internal_error", "删除密钥失败")
		return
	}

	s.recordAudit(r, "openapi_key.delete", "openapi_key", key.ID, "success", map[string]any{
		"name":   key.Name,
		"key_id": key.KeyID,
	})
	w.WriteHeader(http.StatusNoContent)
}
