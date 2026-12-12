package sandbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type ManagerClientConfig struct {
	URL                string
	CAFile             string
	CertFile           string
	KeyFile            string
	Timeout            time.Duration
	EvalImageRef       string
	EvalImageDigest    string
	SessionImageRef    string
	SessionImageDigest string
}

type ManagerClient struct {
	endpoint           string
	http               *http.Client
	evalImageRef       string
	evalImageDigest    string
	sessionImageRef    string
	sessionImageDigest string
}

func NewManagerClient(cfg ManagerClientConfig) (*ManagerClient, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("Sandbox Manager URL 必须是无用户信息、无查询与片段的 https 地址")
	}
	if cfg.EvalImageRef == "" || cfg.EvalImageDigest == "" {
		return nil, errors.New("沙箱评估镜像未配置")
	}
	ca, err := os.ReadFile(cfg.CAFile)
	if err != nil {
		return nil, errors.New("Sandbox Manager CA 不可读取")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("Sandbox Manager CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, errors.New("Sandbox Manager 客户端证书不可读取")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = 7 * time.Minute
	}
	return &ManagerClient{
		endpoint: strings.TrimRight(cfg.URL, "/"),
		http: &http.Client{Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert}}},
			Timeout: timeout,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return errors.New("Sandbox Manager 禁止重定向")
			}},
		evalImageRef: cfg.EvalImageRef, evalImageDigest: cfg.EvalImageDigest,
		sessionImageRef: cfg.SessionImageRef, sessionImageDigest: cfg.SessionImageDigest,
	}, nil
}

func (c *ManagerClient) Evaluate(ctx context.Context, organizationID, taskID, hash string, attempt int, archive []byte) (Observation, error) {
	if organizationID == "" || taskID == "" || attempt < 1 {
		return Observation{}, ErrInvalidRequest
	}
	task := protocol.AssessmentTask{
		OrganizationID: organizationID, TaskID: taskID, Attempt: attempt,
		ContentHash: hash, Archive: archive, ImageRef: c.evalImageRef, ImageDigest: c.evalImageDigest,
	}
	var obs Observation
	key := fmt.Sprintf("assessment-run-%s-%d", taskID, attempt)
	err := c.do(ctx, http.MethodPost, "/internal/v1/assessment-tasks", key, task, &obs)
	if err != nil {
		return Observation{}, err
	}
	if err := ValidateObservation(obs, hash); err != nil {
		return Observation{}, err
	}
	return obs, nil
}

// CreateSandbox creates a user-owned session/persistent sandbox. The image is
// selected by deployment configuration, not by the caller.
func (c *ManagerClient) CreateSandbox(ctx context.Context, orgID string, typ protocol.SandboxType, runtime string, owner protocol.Owner, workspaceMB int64, policy string) (protocol.Sandbox, error) {
	if runtime == "" {
		runtime = "runc"
	}
	// Session 由空闲回收器停止，Persistent 无 TTL；两者都不设固定过期时间，
	// 避免活跃会话在 1 小时后被误判超时销毁。
	ttl := 0
	req := protocol.CreateSandboxRequest{
		OrganizationID: orgID, Type: typ, Runtime: runtime,
		ImageRef: c.sessionImageRef, ImageDigest: c.sessionImageDigest,
		Resources:     protocol.ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 256, DiskMB: workspaceMB, TimeoutSeconds: 3600},
		NetworkPolicy: policy, TTLSeconds: ttl, Owner: owner, WorkspaceMB: workspaceMB,
	}
	rnd := make([]byte, 16)
	if _, err := rand.Read(rnd); err != nil {
		return protocol.Sandbox{}, err
	}
	key := "api-" + hex.EncodeToString(rnd)
	var out protocol.Sandbox
	if err := c.do(ctx, http.MethodPost, "/internal/v1/sandboxes", key, req, &out); err != nil {
		return protocol.Sandbox{}, err
	}
	return out, nil
}

func (c *ManagerClient) ListSandboxes(ctx context.Context, orgID string, f protocol.SandboxFilter) ([]protocol.Sandbox, error) {
	q := url.Values{"organization_id": {orgID}}
	if f.Type != "" {
		q.Set("type", string(f.Type))
	}
	if f.State != "" {
		q.Set("state", string(f.State))
	}
	if f.Worker != "" {
		q.Set("worker_id", f.Worker)
	}
	if f.Limit > 0 {
		q.Set("limit", fmt.Sprint(f.Limit))
	}
	if !f.Cursor.IsZero() {
		q.Set("before", f.Cursor.UTC().Format(time.RFC3339Nano))
	}
	var body struct {
		Items []protocol.Sandbox `json:"items"`
	}
	if err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes?"+q.Encode(), "", nil, &body); err != nil {
		return nil, err
	}
	return body.Items, nil
}

func (c *ManagerClient) GetSandbox(ctx context.Context, orgID, id string) (protocol.Sandbox, error) {
	var out protocol.Sandbox
	err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes/"+id+"?organization_id="+url.QueryEscape(orgID), "", nil, &out)
	return out, err
}

func (c *ManagerClient) DeleteSandbox(ctx context.Context, orgID, id, reason string) error {
	q := url.Values{"organization_id": {orgID}, "reason": {reason}}
	return c.do(ctx, http.MethodDelete, "/internal/v1/sandboxes/"+id+"?"+q.Encode(), "", nil, nil)
}

func (c *ManagerClient) ListWorkers(ctx context.Context) ([]protocol.WorkerStatus, error) {
	var out []protocol.WorkerStatus
	err := c.do(ctx, http.MethodGet, "/internal/v1/workers", "", nil, &out)
	return out, err
}

func (c *ManagerClient) ListExecutions(ctx context.Context, orgID, sandboxID, cursor string, limit int) (protocol.Page[protocol.Execution], error) {
	var out protocol.Page[protocol.Execution]
	q := url.Values{"organization_id": {orgID}, "limit": {fmt.Sprint(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes/"+sandboxID+"/executions?"+q.Encode(), "", nil, &out); err != nil {
		return protocol.Page[protocol.Execution]{}, err
	}
	return out, nil
}

func (c *ManagerClient) ListEvents(ctx context.Context, orgID, sandboxID, cursor string, limit int) (protocol.Page[protocol.LifecycleEvent], error) {
	var out protocol.Page[protocol.LifecycleEvent]
	q := url.Values{"organization_id": {orgID}, "limit": {fmt.Sprint(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes/"+sandboxID+"/events?"+q.Encode(), "", nil, &out); err != nil {
		return protocol.Page[protocol.LifecycleEvent]{}, err
	}
	return out, nil
}

func (c *ManagerClient) GetExecutionLogs(ctx context.Context, orgID, sandboxID, executionID string) (protocol.Execution, error) {
	var out protocol.Execution
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/sandboxes/%s/logs?organization_id=%s&execution_id=%s",
		sandboxID, url.QueryEscape(orgID), url.QueryEscape(executionID)), "", nil, &out)
	return out, err
}

func (c *ManagerClient) ListNetworkEvents(ctx context.Context, orgID, sandboxID, cursor string, limit int) (protocol.Page[protocol.NetworkEvent], error) {
	var out protocol.Page[protocol.NetworkEvent]
	q := url.Values{"organization_id": {orgID}, "limit": {fmt.Sprint(limit)}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	if err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes/"+sandboxID+"/network-events?"+q.Encode(), "", nil, &out); err != nil {
		return protocol.Page[protocol.NetworkEvent]{}, err
	}
	return out, nil
}

func (c *ManagerClient) Exec(ctx context.Context, orgID, sandboxID string, req protocol.ExecRequest) (protocol.ExecResult, error) {
	var out protocol.ExecResult
	err := c.do(ctx, http.MethodPost, "/internal/v1/sandboxes/"+sandboxID+"/exec?organization_id="+url.QueryEscape(orgID), "", req, &out)
	return out, err
}

func (c *ManagerClient) StopSandbox(ctx context.Context, orgID, sandboxID, actor string) error {
	return c.do(ctx, http.MethodPost, "/internal/v1/sandboxes/"+sandboxID+"/stop?organization_id="+url.QueryEscape(orgID), "", nil, nil)
}

func (c *ManagerClient) StartSandbox(ctx context.Context, orgID, sandboxID, actor string) (protocol.Sandbox, error) {
	var out protocol.Sandbox
	err := c.do(ctx, http.MethodPost, "/internal/v1/sandboxes/"+sandboxID+"/start?organization_id="+url.QueryEscape(orgID), "", nil, &out)
	return out, err
}

func (c *ManagerClient) ListFiles(ctx context.Context, orgID, sandboxID, dir string, offset, limit int) (protocol.FilePage, error) {
	var out protocol.FilePage
	q := url.Values{
		"organization_id": {orgID},
		"path":            {dir},
		"offset":          {fmt.Sprint(offset)},
		"limit":           {fmt.Sprint(limit)},
	}
	if err := c.do(ctx, http.MethodGet, "/internal/v1/sandboxes/"+sandboxID+"/files?"+q.Encode(), "", nil, &out); err != nil {
		return protocol.FilePage{}, err
	}
	return out, nil
}

func (c *ManagerClient) ReadFile(ctx context.Context, orgID, sandboxID, filePath string) (protocol.FileContent, error) {
	var out protocol.FileContent
	err := c.do(ctx, http.MethodGet, fmt.Sprintf("/internal/v1/sandboxes/%s/files/content?organization_id=%s&path=%s",
		sandboxID, url.QueryEscape(orgID), url.QueryEscape(filePath)), "", nil, &out)
	return out, err
}

func (c *ManagerClient) WriteFile(ctx context.Context, orgID, sandboxID, filePath string, content []byte) (protocol.FileContent, error) {
	var out protocol.FileContent
	body := map[string]any{"path": filePath, "content": content}
	err := c.do(ctx, http.MethodPut, fmt.Sprintf("/internal/v1/sandboxes/%s/files/content?organization_id=%s",
		sandboxID, url.QueryEscape(orgID)), "", body, &out)
	return out, err
}

func (c *ManagerClient) ListEgressPolicies(ctx context.Context, orgID string) ([]protocol.EgressPolicy, error) {
	var out []protocol.EgressPolicy
	err := c.do(ctx, http.MethodGet, "/internal/v1/egress-policies?organization_id="+url.QueryEscape(orgID), "", nil, &out)
	return out, err
}

func (c *ManagerClient) CreateEgressPolicy(ctx context.Context, orgID, name string, rules []protocol.EgressRule) (protocol.EgressPolicy, error) {
	var out protocol.EgressPolicy
	body := map[string]any{"name": name, "rules": rules}
	err := c.do(ctx, http.MethodPost, "/internal/v1/egress-policies?organization_id="+url.QueryEscape(orgID), "", body, &out)
	return out, err
}

func (c *ManagerClient) UpdateEgressPolicy(ctx context.Context, orgID, id, name string, rules []protocol.EgressRule) (protocol.EgressPolicy, error) {
	var out protocol.EgressPolicy
	body := map[string]any{"name": name, "rules": rules}
	err := c.do(ctx, http.MethodPut, fmt.Sprintf("/internal/v1/egress-policies/%s?organization_id=%s",
		id, url.QueryEscape(orgID)), "", body, &out)
	return out, err
}

func (c *ManagerClient) DeleteEgressPolicy(ctx context.Context, orgID, id string) error {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/internal/v1/egress-policies/%s?organization_id=%s",
		id, url.QueryEscape(orgID)), "", nil, nil)
}

func (c *ManagerClient) do(ctx context.Context, method, path, idempotencyKey string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			return ErrBusy
		case res.StatusCode == http.StatusConflict && strings.Contains(string(text), "assessment_conflict"):
			return ErrInvalidResult
		case res.StatusCode == http.StatusBadRequest && strings.Contains(string(text), "invalid_cursor"):
			return protocol.ErrInvalidCursor
		case res.StatusCode == http.StatusNotFound && strings.Contains(string(text), "egress_policy_not_found"):
			return protocol.ErrEgressPolicyNotFound
		case res.StatusCode == http.StatusNotFound && strings.Contains(string(text), "sandbox_not_found"):
			return protocol.ErrSandboxNotFound
		default:
			return fmt.Errorf("%w: HTTP %d %s", ErrUnavailable, res.StatusCode, strings.TrimSpace(string(text)))
		}
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out); err != nil {
		return ErrInvalidResult
	}
	return nil
}
