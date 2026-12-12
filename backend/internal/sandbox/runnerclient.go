package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"time"
)

const RunnerTaskPath = "/internal/v1/skill-assessments"

// RunnerTask omits runtime, image, and Docker options. The Runner owns those settings.
type RunnerTask struct {
	OrganizationID string `json:"organization_id"`
	TaskID         string `json:"task_id"`
	ContentHash    string `json:"content_hash"`
	Attempt        int    `json:"attempt"`
	Archive        []byte `json:"archive"`
}

type RunnerClient struct {
	http *http.Client
}

func NewRunnerClient(socket string) *RunnerClient {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &RunnerClient{http: &http.Client{
		Timeout: 7 * time.Minute,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, "unix", socket)
			},
			IdleConnTimeout: 30 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *RunnerClient) Evaluate(ctx context.Context, orgID, taskID, hash string, attempt int, archive []byte) (Observation, error) {
	var obs Observation
	body, err := json.Marshal(RunnerTask{OrganizationID: orgID, TaskID: taskID, ContentHash: hash, Attempt: attempt, Archive: archive})
	if err != nil {
		return obs, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://skill-sandbox"+RunnerTaskPath, bytes.NewReader(body))
	if err != nil {
		return obs, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return obs, ctx.Err()
		}
		return obs, ErrUnavailable
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&obs); err != nil {
			return obs, ErrInvalidResult
		}
		return obs, ValidateObservation(obs, hash)
	case http.StatusTooManyRequests:
		return obs, ErrBusy
	case http.StatusBadRequest:
		return obs, ErrInvalidRequest
	default:
		return obs, ErrUnavailable
	}
}
