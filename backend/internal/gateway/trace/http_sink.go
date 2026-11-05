package trace

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// BatchWriter persists a batch of traces.
type BatchWriter interface {
	WriteBatch(ctx context.Context, items []Trace) error
}

// HTTPSink ships traces to the Backend ingest API. The gateway data plane must
// not connect to PostgreSQL, so persistence is the control plane's job.
type HTTPSink struct {
	url    string
	token  string
	client *http.Client
}

func NewHTTPSink(baseURL, token string) *HTTPSink {
	return &HTTPSink{
		url:    strings.TrimRight(baseURL, "/") + "/api/v1/gateway/ingest/traces",
		token:  token,
		client: &http.Client{Timeout: 5 * time.Second},
	}
}

func (h *HTTPSink) Write(ctx context.Context, t Trace) error {
	return h.WriteBatch(ctx, []Trace{t})
}

func (h *HTTPSink) WriteBatch(ctx context.Context, items []Trace) error {
	body, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+h.token)
	resp, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("ingest 状态码 %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
