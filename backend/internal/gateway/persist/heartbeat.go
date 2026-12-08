package persist

import (
	"context"
	"time"
)

// Heartbeat is one gateway data-plane liveness report.
type Heartbeat struct {
	InstanceID string    `json:"instance_id"`
	Version    string    `json:"version"`
	StartedAt  time.Time `json:"started_at"`
	ReportedAt time.Time `json:"reported_at"`
}

// HeartbeatSummary is the deployment-level liveness view shown next to the
// health metrics. Instances counts only those that reported in the last ten
// minutes; LastReportedAt keeps the most recent report even when every
// instance has gone stale, so "0 instances, last seen at X" stays visible.
type HeartbeatSummary struct {
	Instances      int64      `json:"instances"`
	LastReportedAt *time.Time `json:"last_reported_at"`
}

// RecordHeartbeat upserts one instance's liveness row for the bound
// organization and prunes rows silent for more than seven days.
func (p *Traces) RecordHeartbeat(ctx context.Context, hb Heartbeat) error {
	orgID, err := p.org.required()
	if err != nil {
		return err
	}
	if hb.ReportedAt.IsZero() {
		hb.ReportedAt = time.Now().UTC()
	}
	if hb.StartedAt.IsZero() {
		hb.StartedAt = hb.ReportedAt
	}
	_, err = p.pool.Exec(ctx, `
INSERT INTO gateway_heartbeats (organization_id, instance_id, version, started_at, reported_at)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (organization_id, instance_id) DO UPDATE
SET version = EXCLUDED.version, started_at = EXCLUDED.started_at, reported_at = EXCLUDED.reported_at`,
		orgID, hb.InstanceID, hb.Version, hb.StartedAt, hb.ReportedAt)
	if err != nil {
		return err
	}
	_, err = p.pool.Exec(ctx, `
DELETE FROM gateway_heartbeats
WHERE organization_id = $1 AND reported_at < now() - interval '7 days'`, orgID)
	return err
}

// HeartbeatSummary aggregates the bound organization's gateway heartbeats.
func (p *Traces) HeartbeatSummary(ctx context.Context) (HeartbeatSummary, error) {
	orgID, err := p.org.required()
	if err != nil {
		return HeartbeatSummary{}, err
	}
	var s HeartbeatSummary
	var last time.Time
	err = p.pool.QueryRow(ctx, `
SELECT count(*) FILTER (WHERE reported_at >= now() - interval '10 minutes'),
       COALESCE(max(reported_at), to_timestamp(0))
FROM gateway_heartbeats WHERE organization_id = $1`, orgID).Scan(&s.Instances, &last)
	if err != nil {
		return HeartbeatSummary{}, err
	}
	if last.Unix() > 0 {
		s.LastReportedAt = &last
	}
	return s, nil
}
