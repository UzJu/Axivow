// Package heartbeat periodically reports gateway data-plane liveness to the
// control plane. The report only carries the instance identity and process
// start time; it never includes traffic, credentials or configuration.
package heartbeat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

// DefaultInterval keeps liveness well inside the control plane's ten-minute
// activity window even when bundle polling is configured much slower.
const DefaultInterval = 30 * time.Second

// Reporter posts one heartbeat per interval until ctx is cancelled. The first
// report is sent immediately so a fresh instance shows up before the first
// tick.
type Reporter struct {
	url        string
	token      string
	instanceID string
	version    string
	startedAt  time.Time
	interval   time.Duration
	client     *http.Client
	log        *slog.Logger
}

func NewReporter(baseURL, token, instanceID, version string, startedAt time.Time, log *slog.Logger) *Reporter {
	if log == nil {
		log = slog.Default()
	}
	return &Reporter{
		url:        strings.TrimRight(baseURL, "/") + "/api/v1/gateway/heartbeat",
		token:      token,
		instanceID: instanceID,
		version:    version,
		startedAt:  startedAt,
		interval:   DefaultInterval,
		client:     &http.Client{Timeout: 10 * time.Second},
		log:        log,
	}
}

// WithInterval overrides the reporting interval; tests use it to keep the loop
// short.
func (r *Reporter) WithInterval(d time.Duration) *Reporter {
	if d > 0 {
		r.interval = d
	}
	return r
}

// Run blocks until ctx is cancelled.
func (r *Reporter) Run(ctx context.Context) {
	failing := false
	send := func() {
		if err := r.Send(ctx); err != nil {
			if !failing {
				r.log.Warn("gateway heartbeat failed", "error", err)
				failing = true
			}
			return
		}
		if failing {
			r.log.Info("gateway heartbeat recovered")
			failing = false
		}
	}
	send()
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			send()
		}
	}
}

// Send posts one heartbeat.
func (r *Reporter) Send(ctx context.Context) error {
	body, err := json.Marshal(map[string]any{
		"instance_id": r.instanceID,
		"version":     r.version,
		"started_at":  r.startedAt.UTC(),
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.token)
	resp, err := r.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return fmt.Errorf("heartbeat 状态码 %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
