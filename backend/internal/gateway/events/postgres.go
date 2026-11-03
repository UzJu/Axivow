package events

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5/pgxpool"
)

// PG writes gateway findings into the shared runtime_events table with
// source='gateway'; endpoint_id is null for gateway traffic.
type PG struct{ pool *pgxpool.Pool }

func NewPG(pool *pgxpool.Pool) *PG { return &PG{pool: pool} }

func (p *PG) WriteRuntime(ctx context.Context, orgID string, ev Event) error {
	fields := map[string]any{
		"_axivow_dlp": map[string]any{
			"categories": ev.Categories,
			"applied":    ev.Decision == "redact",
		},
		"_axivow_gateway": map[string]any{
			"trace_id":  ev.TraceID,
			"app_id":    ev.AppID,
			"model":     ev.Model,
			"direction": ev.Direction,
			"decision":  ev.Decision,
		},
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `
INSERT INTO runtime_events
  (organization_id, installation_id, endpoint_id, event_id, sequence, agent_product, surface,
   native_event_name, normalized_fields, observed_at, source)
VALUES ($1,$2,NULL,$3,0,'ai-gateway','gateway','GatewayRequest',$4,$5,'gateway')
ON CONFLICT (organization_id, source, event_id) DO NOTHING`,
		orgID, "gateway:"+orgID, ev.TraceID+":"+ev.Direction, raw, ev.ObservedAt)
	return err
}
