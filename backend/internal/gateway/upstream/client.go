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
type Client struct {
	url    string
	token  string
	client *http.Client
	ttl    time.Duration

	mu    sync.Mutex
	cache map[string]cacheEntry
}

type cacheEntry struct {
	value   string
	expires time.Time
}

func NewClient(baseURL, token string) *Client {
	return &Client{
		url:    strings.TrimRight(baseURL, "/") + "/api/v1/gateway/internal/credentials/",
		token:  token,
		client: &http.Client{Timeout: 3 * time.Second},
		ttl:    5 * time.Minute,
		cache:  map[string]cacheEntry{},
	}
}

// Credential returns the plaintext credential for a provider.
func (c *Client) Credential(ctx context.Context, providerID string) (string, error) {
	c.mu.Lock()
	if e, ok := c.cache[providerID]; ok && time.Now().Before(e.expires) {
		c.mu.Unlock()
		return e.value, nil
	}
	c.mu.Unlock()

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
	c.mu.Lock()
	c.cache[providerID] = cacheEntry{value: body.Credential, expires: time.Now().Add(c.ttl)}
	c.mu.Unlock()
	return body.Credential, nil
}
