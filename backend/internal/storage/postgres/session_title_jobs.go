package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ClaimSessionTitleJob leases one pending title job (or an expired running
// lease) with FOR UPDATE SKIP LOCKED so multiple workers can run. The prompt is
// read from the session row in the same statement; a deleted session yields an
// empty prompt and the worker skips the job.
func (s *Store) ClaimSessionTitleJob(ctx context.Context, workerID string) (runtime.SessionTitleJob, error) {
	var job runtime.SessionTitleJob
	err := s.pool.QueryRow(ctx, `
WITH candidate AS (
  SELECT id FROM runtime_session_title_jobs
  WHERE (status = 'pending' AND available_at <= now())
     OR (status = 'running' AND (locked_at IS NULL OR locked_at < now() - interval '10 minutes'))
  ORDER BY available_at, created_at
  FOR UPDATE SKIP LOCKED
  LIMIT 1
)
UPDATE runtime_session_title_jobs j
SET status = 'running',
    attempt = j.attempt + 1,
    locked_by = $1,
    locked_at = now(),
    updated_at = now()
FROM candidate c
WHERE j.id = c.id
RETURNING j.id, j.organization_id, j.session_id, j.input_hash, j.attempt,
          COALESCE((SELECT s.first_prompt FROM agent_sessions s
                    WHERE s.organization_id = j.organization_id
                      AND s.id = j.session_id), ''),
          COALESCE((SELECT s.title FROM agent_sessions s
                    WHERE s.organization_id = j.organization_id
                      AND s.id = j.session_id), '')`,
		workerID).Scan(&job.ID, &job.OrganizationID, &job.SessionID, &job.InputHash,
		&job.Attempt, &job.Prompt, &job.CurrentTitle)
	if errors.Is(err, pgx.ErrNoRows) {
		return runtime.SessionTitleJob{}, runtime.ErrNoSessionTitleJob
	}
	if err != nil {
		return runtime.SessionTitleJob{}, err
	}
	return job, nil
}

// EnqueueIdleSessionTitleJobs queues title generation for sessions that have a
// first prompt but no title yet. Titles are part of the default listing
// experience and do not depend on runtime judgment settings. The unique
// (organization, session, input hash) key makes the sweep idempotent: a failed
// job for the same prompt is never re-queued, and a pending/running job is not
// duplicated.
func (s *Store) EnqueueIdleSessionTitleJobs(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	rows, err := s.pool.Query(ctx, `
WITH candidates AS (
  SELECT s.organization_id, s.id, md5(s.first_prompt) AS input_hash
  FROM agent_sessions s
  WHERE s.first_prompt <> ''
    AND s.title = ''
    AND NOT EXISTS (
      SELECT 1 FROM runtime_session_title_jobs j
      WHERE j.organization_id = s.organization_id
        AND j.session_id = s.id
        AND j.input_hash = md5(s.first_prompt)
    )
  ORDER BY COALESCE(s.first_prompt_at, s.started_at) ASC, s.id
  LIMIT $1
)
INSERT INTO runtime_session_title_jobs (organization_id, session_id, input_hash)
SELECT organization_id, id, input_hash FROM candidates
ON CONFLICT (organization_id, session_id, input_hash) DO NOTHING
RETURNING 1`, limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return count, nil
}

// CompleteSessionTitleJob stores the generated title and marks the job
// succeeded in one transaction. Title metadata records the model profile and
// prompt version for auditing without storing the prompt again.
func (s *Store) CompleteSessionTitleJob(ctx context.Context, orgID, jobID, sessionID, title, profileID, modelName, promptVersion, inputHash string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `
UPDATE agent_sessions
SET title = $3,
    title_input_hash = $4,
    title_model_profile = $5,
    title_model_name = $6,
    title_prompt_version = $7,
    title_generated_at = now()
WHERE organization_id = $1 AND id = $2`,
		orgID, sessionID, title, inputHash, profileID, modelName, promptVersion); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
UPDATE runtime_session_title_jobs
SET status = 'succeeded', last_error = '', locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FailSessionTitleJob records one failed attempt. A non-zero retryAt returns
// the job to pending; zero marks it failed permanently. The prompt and title
// are never written to last_error.
func (s *Store) FailSessionTitleJob(ctx context.Context, orgID, jobID, code string, retryAt time.Time) error {
	if !retryAt.IsZero() {
		_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_title_jobs
SET status = 'pending', available_at = $3, last_error = $4,
    locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`,
			orgID, jobID, retryAt.UTC(), code)
		return err
	}
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_title_jobs
SET status = 'failed', last_error = $3, locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID, code)
	return err
}

// SkipSessionTitleJob completes a job without a model call (missing prompt or
// an existing title). A model-readiness skip deletes the job instead of keeping
// a terminal row: the idle sweep does not run without a model, so a later model
// change can enqueue the session again. It never retries.
func (s *Store) SkipSessionTitleJob(ctx context.Context, orgID, jobID, code string) error {
	if code == "model_unavailable" {
		_, err := s.pool.Exec(ctx, `
DELETE FROM runtime_session_title_jobs
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID)
		return err
	}
	_, err := s.pool.Exec(ctx, `
UPDATE runtime_session_title_jobs
SET status = 'skipped', last_error = $3, locked_by = '', locked_at = NULL, updated_at = now()
WHERE organization_id = $1 AND id = $2 AND status = 'running'`, orgID, jobID, code)
	return err
}
