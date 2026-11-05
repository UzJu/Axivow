package upstream

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Client fetches provider credentials from the Backend and caches them for a
// short TTL. It holds no KEK: only the control plane can decrypt.
//
// Concurrent misses for the same provider share one in-flight fetch: waiters
// join the leader's flight instead of hitting the Backend again. Failures are
// not cached, so the next call retries.
type Client struct {
	url    string
	token  string
	client *http.Client
	ttl    time.Duration

	mu      sync.Mutex
	cache   map[string]cacheEntry
	flights map[string]*flight
}

type cacheEntry struct {
	value   string
	expires time.Time
}

// flight is one in-flight credential fetch shared by concurrent callers.
// value and err are written before done is closed; receivers observe them
// through the channel close's happens-before edge.
type flight struct {
	done  chan struct{}
	value string
	err   error
}

func NewClient(baseURL, token string) *Client {
	return &Client{
		url:     strings.TrimRight(baseURL, "/") + "/api/v1/gateway/internal/credentials/",
		token:   token,
		client:  &http.Client{Timeout: 3 * time.Second},
		ttl:     5 * time.Minute,
		cache:   map[string]cacheEntry{},
		flights: map[string]*flight{},
	}
}

// Credential returns the plaintext credential for a provider.
func (c *Client) Credential(ctx context.Context, providerID string) (string, error) {
	c.mu.Lock()
	if e, ok := c.cache[providerID]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.value, nil
	}
	f, ok := c.flights[providerID]
	if !ok {
		f = &flight{done: make(chan struct{})}
		c.flights[providerID] = f
		// The fetch outlives the caller's context so one cancelled caller
		// cannot fail every waiter or leave a half-written cache entry. The
		// HTTP client timeout bounds the request instead.
		go c.load(context.WithoutCancel(ctx), providerID, f)
	}
	c.mu.Unlock()

	select {
	case <-f.done:
		return f.value, f.err
	case <-ctx.Done():
		// A cancelled waiter walks away without affecting the shared fetch.
		return "", ctx.Err()
	}
}

// load performs the fetch and publishes its result to the flight. It removes
// the flight first so callers that miss the cache afterwards start a new
// attempt instead of observing a stale result.
func (c *Client) load(ctx context.Context, providerID string, f *flight) {
	value, err := c.fetch(ctx, providerID)

	c.mu.Lock()
	delete(c.flights, providerID)
	if err == nil {
		c.cache[providerID] = cacheEntry{value: value, expires: time.Now().Add(c.ttl)}
	}
	f.value, f.err = value, err
	close(f.done)
	c.mu.Unlock()
}

// fetch performs the HTTP request against the control plane.
func (c *Client) fetch(ctx context.Context, providerID string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+providerID, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", fmt.Errorf("provider %s 未配置凭证", providerID)
	default:
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		return "", fmt.Errorf("凭证获取状态码 %d: %s", resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	var body struct {
		Credential string `json:"credential"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil {
		return "", fmt.Errorf("凭证响应无效: %w", err)
	}
	if body.Credential == "" {
		return "", fmt.Errorf("provider %s 凭证为空", providerID)
	}
	return body.Credential, nil
}
