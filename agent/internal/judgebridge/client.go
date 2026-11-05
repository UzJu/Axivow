package judgebridge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

func post(ctx context.Context, state State, req Request, timeout time.Duration) (Response, error) {
	body, err := postJSON(ctx, state, judgePath, req, timeout)
	if err != nil {
		return Response{}, err
	}
	var out Response
	if err := json.Unmarshal(body, &out); err != nil {
		return Response{}, err
	}
	return out, nil
}

func postAuthorize(ctx context.Context, state State, req AuthorizeRequest, timeout time.Duration) (AuthorizeResponse, error) {
	body, err := postJSON(ctx, state, authorizePath, req, timeout)
	if err != nil {
		return AuthorizeResponse{}, err
	}
	var out AuthorizeResponse
	if err := json.Unmarshal(body, &out); err != nil {
		return AuthorizeResponse{}, err
	}
	return out, nil
}

// postJSON sends one authenticated request to the loopback bridge and returns
// the body for a 200 response. Any other status is an error: callers must apply
// their configured failure mode instead of fabricating a decision.
func postJSON(ctx context.Context, state State, path string, req any, timeout time.Duration) ([]byte, error) {
	data, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: timeout}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, state.URL+path, bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set(capabilityHeader, state.Capability)
	resp, err := client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("judge bridge 返回 %d", resp.StatusCode)
	}
	return body, nil
}
