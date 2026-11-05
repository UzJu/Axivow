package capture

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

// HTTPSink posts captured payloads to the Backend ingest API.
type HTTPSink struct {
	url    string
	token  string
	client *http.Client
}

func NewHTTPSink(baseURL, token string) *HTTPSink {
	return &HTTPSink{
		url:    strings.TrimRight(baseURL, "/") + "/api/v1/gateway/ingest/request-log",
		token:  token,
		client: &http.Client{Timeout: 10 * time.Second},
	}
}

func (h *HTTPSink) Write(ctx context.Context, p Payload) error {
	body, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return h.post(ctx, body)
}

// WriteBatch posts up to a full batch in one request. The Backend accepts both
// the legacy single-object body and the batched {"items":[...]} envelope.
func (h *HTTPSink) WriteBatch(ctx context.Context, items []Payload) error {
	body, err := json.Marshal(map[string]any{"items": items})
	if err != nil {
		return err
	}
	return h.post(ctx, body)
}

func (h *HTTPSink) post(ctx context.Context, body []byte) error {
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
		return fmt.Errorf("request log ingest 状态码 %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	return nil
}
