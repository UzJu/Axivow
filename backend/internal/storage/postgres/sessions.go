package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/identity"
)

func (s *Store) CreateSession(ctx context.Context, sess identity.Session) error {
	_, err := s.pool.Exec(ctx, `
INSERT INTO web_sessions
  (token_hash, user_id, organization_id, csrf_hash, created_at, last_seen_at, expires_at, idle_timeout_seconds, revoked)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
		sess.TokenHash, sess.UserID, sess.OrgID, sess.CSRFHash,
		sess.CreatedAt, sess.LastSeenAt, sess.ExpiresAt, sess.IdleTimeout.Seconds(), sess.Revoked)
	return err
}

func (s *Store) GetSession(ctx context.Context, tokenHash string) (identity.Session, error) {
	var sess identity.Session
	var idleSeconds int64
	err := s.pool.QueryRow(ctx, `
SELECT token_hash, user_id, organization_id, csrf_hash, created_at, last_seen_at, expires_at, idle_timeout_seconds, revoked
FROM web_sessions WHERE token_hash = $1`, tokenHash).Scan(
		&sess.TokenHash, &sess.UserID, &sess.OrgID, &sess.CSRFHash,
		&sess.CreatedAt, &sess.LastSeenAt, &sess.ExpiresAt, &idleSeconds, &sess.Revoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return identity.Session{}, identity.ErrNotFound
	}
	sess.IdleTimeout = time.Duration(idleSeconds) * time.Second
	return sess, err
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE web_sessions SET revoked = true WHERE token_hash = $1`, tokenHash)
	return err
}

func (s *Store) RevokeUserSessions(ctx context.Context, orgID, userID string) error {
	_, err := s.pool.Exec(ctx,
		`UPDATE web_sessions SET revoked = true WHERE organization_id = $1 AND user_id = $2`,
		orgID, userID)
	return err
}

func (s *Store) TouchSession(ctx context.Context, tokenHash string, lastSeen time.Time) error {
	_, err := s.pool.Exec(ctx, `UPDATE web_sessions SET last_seen_at = $1 WHERE token_hash = $2`, lastSeen, tokenHash)
	return err
}

func (s *Store) SetSessionCSRF(ctx context.Context, tokenHash, csrfHash string) error {
	_, err := s.pool.Exec(ctx, `UPDATE web_sessions SET csrf_hash = $1 WHERE token_hash = $2`, csrfHash, tokenHash)
	return err
}
