package postgres

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

// openAPIKeySelect 是密钥读取的统一列顺序，所有消费方都必须带组织限定
// （AuthenticateOpenAPIKey 除外，key_id 全局唯一）。
const openAPIKeySelect = `
SELECT id, organization_id, name, description, key_id, secret_hash, scopes,
       disabled_at, expires_at, last_used_at, created_by_id, created_by_name,
       created_at, updated_at
FROM openapi_keys`

func scanOpenAPIKey(row rowScanner) (identity.OpenAPIKey, error) {
	var k identity.OpenAPIKey
	err := row.Scan(
		&k.ID, &k.OrganizationID, &k.Name, &k.Description, &k.KeyID, &k.SecretHash, &k.Scopes,
		&k.DisabledAt, &k.ExpiresAt, &k.LastUsedAt, &k.CreatedByID, &k.CreatedByName,
		&k.CreatedAt, &k.UpdatedAt,
	)
	if k.Scopes == nil {
		k.Scopes = []string{}
	}
	return k, err
}

// isOpenAPIKeyNameConflict 区分名称唯一冲突与（理论上的）key_id 冲突。
func isOpenAPIKeyNameConflict(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return pgErr.ConstraintName == "openapi_keys_organization_name_idx"
}

func (s *Store) CreateOpenAPIKey(ctx context.Context, orgID string, input identity.CreateOpenAPIKey) (identity.OpenAPIKey, error) {
	k, err := scanOpenAPIKey(s.pool.QueryRow(ctx, `
INSERT INTO openapi_keys
  (organization_id, name, description, key_id, secret_hash, scopes, expires_at, created_by_id, created_by_name)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
RETURNING id, organization_id, name, description, key_id, secret_hash, scopes,
          disabled_at, expires_at, last_used_at, created_by_id, created_by_name,
          created_at, updated_at`,
		orgID, input.Name, input.Description, input.KeyID, input.SecretHash,
		input.Scopes, input.ExpiresAt, input.CreatedByID, input.CreatedByName,
	))
	if err != nil {
		if isOpenAPIKeyNameConflict(err) {
			return identity.OpenAPIKey{}, identity.ErrOpenAPIKeyNameTaken
		}
		return identity.OpenAPIKey{}, fmt.Errorf("创建 OpenAPI 密钥: %w", err)
	}
	return k, nil
}

// listOpenAPIKeyCursor 是 (created_at, id) 键集游标，编码为 URL-safe base64。
func encodeOpenAPIKeyCursor(createdAt time.Time, id string) string {
	raw := strconv.FormatInt(createdAt.UnixNano(), 10) + ":" + id
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func decodeOpenAPIKeyCursor(cursor string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", identity.ErrInvalidCursor
	}
	nanosPart, id, found := strings.Cut(string(raw), ":")
	if !found || id == "" {
		return time.Time{}, "", identity.ErrInvalidCursor
	}
	nanos, err := strconv.ParseInt(nanosPart, 10, 64)
	if err != nil {
		return time.Time{}, "", identity.ErrInvalidCursor
	}
	return time.Unix(0, nanos).UTC(), id, nil
}

func (s *Store) ListOpenAPIKeys(ctx context.Context, orgID, cursor string, limit int) ([]identity.OpenAPIKey, string, error) {
	if limit <= 0 {
		limit = 50
	}
	q := openAPIKeySelect + ` WHERE organization_id = $1`
	args := []any{orgID}
	if cursor != "" {
		createdAt, cursorID, err := decodeOpenAPIKeyCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		args = append(args, createdAt, cursorID)
		q += fmt.Sprintf(` AND (created_at < $%d::timestamptz OR (created_at = $%d::timestamptz AND id::text < $%d))`,
			len(args)-1, len(args)-1, len(args))
	}
	args = append(args, limit+1)
	q += fmt.Sprintf(` ORDER BY created_at DESC, id DESC LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, "", fmt.Errorf("查询 OpenAPI 密钥列表: %w", err)
	}
	defer rows.Close()

	keys := make([]identity.OpenAPIKey, 0, limit)
	for rows.Next() {
		k, err := scanOpenAPIKey(rows)
		if err != nil {
			return nil, "", fmt.Errorf("扫描 OpenAPI 密钥: %w", err)
		}
		keys = append(keys, k)
	}
	if err := rows.Err(); err != nil {
		return nil, "", fmt.Errorf("遍历 OpenAPI 密钥列表: %w", err)
	}

	next := ""
	if len(keys) > limit {
		keys = keys[:limit]
		last := keys[limit-1]
		next = encodeOpenAPIKeyCursor(last.CreatedAt, last.ID)
	}
	return keys, next, nil
}

func (s *Store) GetOpenAPIKey(ctx context.Context, orgID, id string) (identity.OpenAPIKey, error) {
	k, err := scanOpenAPIKey(s.pool.QueryRow(ctx,
		openAPIKeySelect+` WHERE organization_id = $1 AND id = $2`, orgID, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.OpenAPIKey{}, identity.ErrNotFound
	}
	if err != nil {
		return identity.OpenAPIKey{}, fmt.Errorf("查询 OpenAPI 密钥: %w", err)
	}
	return k, nil
}

func (s *Store) UpdateOpenAPIKey(ctx context.Context, orgID, id string, patch identity.OpenAPIKeyPatch) (identity.OpenAPIKey, error) {
	k, err := scanOpenAPIKey(s.pool.QueryRow(ctx, `
UPDATE openapi_keys SET
  name = COALESCE($3, name),
  description = COALESCE($4, description),
  scopes = COALESCE($5::text[], scopes),
  disabled_at = CASE
      WHEN $6::boolean IS NULL THEN disabled_at
      WHEN $6::boolean THEN COALESCE(disabled_at, now())
      ELSE NULL
    END,
  expires_at = CASE WHEN $7::boolean THEN $8::timestamptz ELSE expires_at END,
  updated_at = now()
WHERE organization_id = $1 AND id = $2
RETURNING id, organization_id, name, description, key_id, secret_hash, scopes,
          disabled_at, expires_at, last_used_at, created_by_id, created_by_name,
          created_at, updated_at`,
		orgID, id, patch.Name, patch.Description, patch.Scopes, patch.Disabled,
		patch.ExpiresAtSet, patch.ExpiresAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.OpenAPIKey{}, identity.ErrNotFound
	}
	if err != nil {
		if isOpenAPIKeyNameConflict(err) {
			return identity.OpenAPIKey{}, identity.ErrOpenAPIKeyNameTaken
		}
		return identity.OpenAPIKey{}, fmt.Errorf("更新 OpenAPI 密钥: %w", err)
	}
	return k, nil
}

func (s *Store) DeleteOpenAPIKey(ctx context.Context, orgID, id string) error {
	tag, err := s.pool.Exec(ctx,
		`DELETE FROM openapi_keys WHERE organization_id = $1 AND id = $2`, orgID, id)
	if err != nil {
		return fmt.Errorf("删除 OpenAPI 密钥: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return identity.ErrNotFound
	}
	return nil
}

// AuthenticateOpenAPIKey 校验 Bearer 密钥。任何失败（格式错误、不存在、
// secret 不匹配、禁用、过期）都折叠为同一个错误，避免向调用方泄露原因。
func (s *Store) AuthenticateOpenAPIKey(ctx context.Context, raw string) (identity.OpenAPIKey, error) {
	keyID, secret, ok := identity.ParseOpenAPIKey(raw)
	if !ok {
		return identity.OpenAPIKey{}, identity.ErrInvalidOpenAPIKey
	}
	k, err := scanOpenAPIKey(s.pool.QueryRow(ctx,
		openAPIKeySelect+` WHERE key_id = $1`, keyID))
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.OpenAPIKey{}, identity.ErrInvalidOpenAPIKey
	}
	if err != nil {
		return identity.OpenAPIKey{}, fmt.Errorf("认证 OpenAPI 密钥: %w", err)
	}
	if !identity.ConstantTimeHashEqual(k.SecretHash, identity.HashOpenAPIKeySecret(secret)) {
		return identity.OpenAPIKey{}, identity.ErrInvalidOpenAPIKey
	}
	if !k.Active(time.Now()) {
		return identity.OpenAPIKey{}, identity.ErrInvalidOpenAPIKey
	}
	return k, nil
}

func (s *Store) TouchOpenAPIKey(ctx context.Context, id string, at time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE openapi_keys SET last_used_at = $2 WHERE id = $1`, id, at)
	if err != nil {
		return fmt.Errorf("更新 OpenAPI 密钥 last_used_at: %w", err)
	}
	return nil
}
