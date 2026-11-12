package admin

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/gateway/policy"
)

// ErrRevisionNotFound reports that a revision id does not exist for the bound
// organization. Cross-organization ids resolve to the same error so callers
// cannot probe other tenants.
var ErrRevisionNotFound = errors.New("revision not found")

// ErrNonNumericRevisionVersion reports that a persisted revision label is not
// a decimal version, so the next version cannot be assigned without risking a
// collision. The migration that deduplicates historical labels keeps every
// version numeric; a non-numeric row means the data was written out of band.
var ErrNonNumericRevisionVersion = errors.New("gateway_policy_revisions 存在非数字 version")

// RevisionSummary is the metadata view of a persisted revision. Raw bundle
// content and signatures are deliberately omitted from list responses.
type RevisionSummary struct {
	ID        int       `json:"id"`
	Version   string    `json:"version"`
	CreatedAt time.Time `json:"created_at"`
}

// RestoreVersion reconciles the in-memory revision counter with the highest
// numeric version persisted for the bound organization. The baseline is MAX,
// not the newest row's label: the 00083 dedupe migration can renumber older
// duplicate rows above the current maximum, so labels are not monotonic in id
// and a "latest row" baseline would collide with an existing version on the
// next publish. Without this a restart would start again at version 1, which
// ETag-based data planes may treat as an unchanged bundle.
func (s *Store) RestoreVersion(ctx context.Context) error {
	if s.pg == nil {
		s.mu.Lock()
		s.versionRestored = true
		s.mu.Unlock()
		return nil
	}
	max, err := s.pg.MaxVersion(ctx)
	if err != nil {
		slog.Warn("恢复 Gateway Bundle 版本基线失败", "error", err)
		return err
	}
	s.mu.Lock()
	if max > s.version {
		s.version = max
	}
	s.versionRestored = true
	s.mu.Unlock()
	return nil
}

// ensureVersionRestored runs RestoreVersion once per process before a publish
// so a Store that was built without the startup hook still cannot reuse a
// persisted version.
func (s *Store) ensureVersionRestored(ctx context.Context) error {
	s.mu.RLock()
	done := s.versionRestored
	s.mu.RUnlock()
	if done {
		return nil
	}
	return s.RestoreVersion(ctx)
}

// RevisionSummaries returns up to limit in-memory revisions, newest first.
// It backs the revision list in memory-only mode.
func (s *Store) RevisionSummaries(limit int) []RevisionSummary {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.revisions)
	if n > limit {
		n = limit
	}
	out := make([]RevisionSummary, 0, n)
	for i := len(s.revisions) - 1; i >= 0 && len(out) < limit; i-- {
		rev := s.revisions[i]
		out = append(out, RevisionSummary{ID: rev.ID, Version: rev.Version, CreatedAt: rev.CreatedAt})
	}
	return out
}

// RollbackRevision re-serves the exact historical bundle (raw + signature) as
// a new revision. The signature is intentionally preserved: the rolled-back
// artifact is byte-identical to the one that was signed. The new revision gets
// a fresh version label so the version is unique per organization, and the
// in-memory configuration is marked dirty because it may not match the
// restored bundle.
func (s *Store) RollbackRevision(ctx context.Context, revisionID int) (Revision, error) {
	if s.pg == nil {
		return s.rollbackInMemory(revisionID)
	}
	if err := s.ensureVersionRestored(ctx); err != nil {
		return Revision{}, err
	}
	hist, err := s.pg.GetRevision(ctx, revisionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Revision{}, fmt.Errorf("%w: %d", ErrRevisionNotFound, revisionID)
	}
	if err != nil {
		return Revision{}, err
	}
	// Refuse to re-serve a corrupted historical row; the raw document was
	// validated when it was first published, so a parse failure means the row
	// itself is damaged.
	if _, err := policy.Parse(hist.Raw); err != nil {
		return Revision{}, fmt.Errorf("历史 revision %d 无法解析: %w", revisionID, err)
	}
	if len(hist.Signature) != ed25519.SignatureSize {
		return Revision{}, fmt.Errorf("历史 revision %d 的签名长度无效", revisionID)
	}
	rev := s.appendRollbackRevision(hist)
	if err := s.pg.SaveRevision(ctx, rev); err != nil {
		s.markPublishFailed(rev)
		return Revision{}, fmt.Errorf("save revision: %w", err)
	}
	return rev, nil
}

// rollbackInMemory performs rollback in memory-only mode, where revision ids
// are the in-memory version labels.
func (s *Store) rollbackInMemory(revisionID int) (Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var hist Revision
	found := false
	for _, rev := range s.revisions {
		if rev.ID == revisionID {
			hist, found = rev, true
			break
		}
	}
	if !found {
		return Revision{}, fmt.Errorf("%w: %d", ErrRevisionNotFound, revisionID)
	}
	rev := s.appendRollbackRevisionLocked(hist)
	s.published, s.publishedAt, s.dirty = rev.Version, rev.CreatedAt, true
	return rev, nil
}

// appendRollbackRevision reserves the next version and appends the historical
// raw/signature to the in-memory revision list, then updates the published
// pointer.
func (s *Store) appendRollbackRevision(hist Revision) Revision {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appendRollbackRevisionLocked(hist)
}

func (s *Store) appendRollbackRevisionLocked(hist Revision) Revision {
	next := s.version + 1
	rev := Revision{
		ID:        next,
		Version:   strconv.Itoa(next),
		Raw:       hist.Raw,
		Signature: hist.Signature,
		CreatedAt: time.Now(),
	}
	s.version = next
	s.revisions = append(s.revisions, rev)
	s.published, s.publishedAt, s.dirty = rev.Version, rev.CreatedAt, true
	return rev
}
