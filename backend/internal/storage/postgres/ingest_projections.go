package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/UzJu/Axivow/backend/internal/runtime"
)

// ingestProjectionInput carries one ingest transaction's accepted events plus
// the session binding assigned during the batch. Projection functions run in
// the same transaction as the event insert so readers never observe a
// half-materialized read model.
type ingestProjectionInput struct {
	orgID            string
	events           []runtime.Event
	sessionIDByEvent map[string]string
}

// ingestProjections lists every read model maintained at ingest time. Raw
// runtime_events stays the append-only evidence log for Trace/Detection;
// pages read the projections instead of aggregating raw history.
var ingestProjections = []func(context.Context, pgx.Tx, ingestProjectionInput) error{
	projectDlpEvents,
	projectSessionMeta,
}

func (s *Store) applyIngestProjections(ctx context.Context, tx pgx.Tx, in ingestProjectionInput) error {
	for _, project := range ingestProjections {
		if err := project(ctx, tx, in); err != nil {
			return err
		}
	}
	return nil
}
