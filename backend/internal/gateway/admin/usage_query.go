package admin

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/persist"
)

// usageFilter reads the optional dimensions shared by the usage endpoints.
// Every value is an exact match against the trace columns; empty means
// unfiltered.
func usageFilter(r *http.Request) persist.UsageFilter {
	q := r.URL.Query()
	return persist.UsageFilter{
		AppID:    strings.TrimSpace(q.Get("app_id")),
		Model:    strings.TrimSpace(q.Get("model")),
		KeyID:    strings.TrimSpace(q.Get("key_id")),
		Provider: strings.TrimSpace(q.Get("provider")),
	}
}

// UsageSummary is the gateway usage projection with the input/output token
// split and the TTFT sample count. It complements Usage in postgres.go, which
// the usage HTTP handler still exposes for older clients.
type UsageSummary struct {
	Requests     int64 `json:"requests"`
	Tokens       int64 `json:"tokens"`
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TTFTMS       int64 `json:"ttft_ms"`
	TTFTSamples  int64 `json:"ttft_samples"`
	Blocked      int64 `json:"blocked"`
}

// UsageSummary aggregates gateway traces since a cutoff, optionally narrowed to
// one app/model/key/provider (the dimensions stored on gateway_traces).
func (p *PG) UsageSummary(ctx context.Context, since time.Time, f persist.UsageFilter) (UsageSummary, error) {
	org, err := p.orgID()
	if err != nil {
		return UsageSummary{}, err
	}
	var u UsageSummary
	err = p.pool.QueryRow(ctx, `
SELECT count(*),
       COALESCE(sum(input_tokens + output_tokens), 0),
       COALESCE(sum(input_tokens), 0),
       COALESCE(sum(output_tokens), 0),
       COALESCE(avg(ttft_ms) FILTER (WHERE ttft_ms > 0), 0)::bigint,
       count(*) FILTER (WHERE ttft_ms > 0),
       count(*) FILTER (WHERE status = 'blocked')
FROM gateway_traces WHERE organization_id = $1 AND started_at >= $2
  AND ($3 = '' OR app_id = $3)
  AND ($4 = '' OR model = $4)
  AND ($5 = '' OR key_id = $5)
  AND ($6 = '' OR provider = $6)`, org, since, f.AppID, f.Model, f.KeyID, f.Provider).
		Scan(&u.Requests, &u.Tokens, &u.InputTokens, &u.OutputTokens,
			&u.TTFTMS, &u.TTFTSamples, &u.Blocked)
	return u, err
}
