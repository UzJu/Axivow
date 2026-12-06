package manager

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/backend/internal/sandbox"
	"github.com/UzJu/Axivow/backend/internal/sandbox/protocol"
)

type WorkerTLSConfig struct {
	CAFile   string
	CertFile string
	KeyFile  string
	Timeout  time.Duration
}

type HTTPWorkerPool struct {
	mu      sync.RWMutex
	tls     WorkerTLSConfig
	workers map[string]*workerHTTP
}

type workerHTTP struct {
	base string
	http *http.Client
}

func NewHTTPWorkerPool(tlsCfg WorkerTLSConfig) (*HTTPWorkerPool, error) {
	if tlsCfg.CAFile == "" || tlsCfg.CertFile == "" || tlsCfg.KeyFile == "" {
		return nil, errors.New("worker client CA、证书与私钥必填")
	}
	if tlsCfg.Timeout <= 0 {
		tlsCfg.Timeout = 30 * time.Second
	}
	return &HTTPWorkerPool{tls: tlsCfg, workers: make(map[string]*workerHTTP)}, nil
}

func (p *HTTPWorkerPool) Upsert(status protocol.WorkerStatus) error {
	if status.ID == "" || status.Address == "" {
		return errors.New("worker id 与 address 必填")
	}
	u, err := url.Parse(status.Address)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("worker address 必须是无用户信息、无查询与片段的 https 地址")
	}
	client, err := tlsHTTPClient(p.tls.CAFile, p.tls.CertFile, p.tls.KeyFile, p.tls.Timeout)
	if err != nil {
		return fmt.Errorf("worker %s: %w", status.ID, err)
	}
	p.mu.Lock()
	p.workers[status.ID] = &workerHTTP{base: strings.TrimRight(status.Address, "/"), http: client}
	p.mu.Unlock()
	return nil
}

func (p *HTTPWorkerPool) Remove(id string) {
	p.mu.Lock()
	delete(p.workers, id)
	p.mu.Unlock()
}

func (p *HTTPWorkerPool) get(id string) (*workerHTTP, bool) {
	p.mu.RLock()
	w, ok := p.workers[id]
	p.mu.RUnlock()
	return w, ok
}

func (p *HTTPWorkerPool) Create(ctx context.Context, workerID, sandboxID string, req protocol.CreateSandboxRequest) (protocol.WorkerCreateResult, error) {
	w, ok := p.get(workerID)
	if !ok {
		return protocol.WorkerCreateResult{}, ErrWorkerUnavailable
	}
	var out protocol.WorkerCreateResult
	if err := p.do(ctx, w, http.MethodPost, "/v1/sandboxes/"+sandboxID, req, &out); err != nil {
		return protocol.WorkerCreateResult{}, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) Exec(ctx context.Context, workerID, sandboxID string, req protocol.ExecRequest) (protocol.ExecResult, error) {
	w, ok := p.get(workerID)
	if !ok {
		return protocol.ExecResult{}, ErrWorkerUnavailable
	}
	var out protocol.ExecResult
	if err := p.do(ctx, w, http.MethodPost, "/v1/sandboxes/"+sandboxID+"/exec", req, &out); err != nil {
		return protocol.ExecResult{}, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) Destroy(ctx context.Context, workerID, sandboxID string) error {
	w, ok := p.get(workerID)
	if !ok {
		return nil
	}
	return p.do(ctx, w, http.MethodDelete, "/v1/sandboxes/"+sandboxID, nil, nil)
}

func (p *HTTPWorkerPool) Stop(ctx context.Context, workerID, sandboxID string) error {
	w, ok := p.get(workerID)
	if !ok {
		return ErrWorkerUnavailable
	}
	return p.do(ctx, w, http.MethodPost, "/v1/sandboxes/"+sandboxID+"/stop", nil, nil)
}

func (p *HTTPWorkerPool) Assessment(ctx context.Context, workerID, sandboxID string, task protocol.AssessmentTask) (sandbox.Observation, error) {
	w, ok := p.get(workerID)
	if !ok {
		return sandbox.Observation{}, ErrWorkerUnavailable
	}
	var out sandbox.Observation
	if err := p.do(ctx, w, http.MethodPost, "/v1/sandboxes/"+sandboxID+"/assessment-tasks", task, &out); err != nil {
		return sandbox.Observation{}, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) ListFiles(ctx context.Context, workerID, sandboxID, dir string) ([]protocol.FileEntry, error) {
	w, ok := p.get(workerID)
	if !ok {
		return nil, ErrWorkerUnavailable
	}
	var out []protocol.FileEntry
	path := "/v1/sandboxes/" + sandboxID + "/files?path=" + url.QueryEscape(dir)
	if err := p.do(ctx, w, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) ReadFile(ctx context.Context, workerID, sandboxID, filePath string) (protocol.FileContent, error) {
	w, ok := p.get(workerID)
	if !ok {
		return protocol.FileContent{}, ErrWorkerUnavailable
	}
	var out protocol.FileContent
	path := "/v1/sandboxes/" + sandboxID + "/files/content?path=" + url.QueryEscape(filePath)
	if err := p.do(ctx, w, http.MethodGet, path, nil, &out); err != nil {
		return protocol.FileContent{}, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) WriteFile(ctx context.Context, workerID, sandboxID, filePath string, content []byte) (protocol.FileContent, error) {
	w, ok := p.get(workerID)
	if !ok {
		return protocol.FileContent{}, ErrWorkerUnavailable
	}
	var out protocol.FileContent
	body := map[string]any{"path": filePath, "content": content}
	if err := p.do(ctx, w, http.MethodPut, "/v1/sandboxes/"+sandboxID+"/files/content", body, &out); err != nil {
		return protocol.FileContent{}, err
	}
	return out, nil
}

func (p *HTTPWorkerPool) do(ctx context.Context, w *workerHTTP, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrWorkerUnavailable, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		text, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("%w: HTTP %d %s", ErrWorkerUnavailable, res.StatusCode, strings.TrimSpace(string(text)))
	}
	if out == nil || res.StatusCode == http.StatusNoContent {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(out)
}

func tlsHTTPClient(caFile, certFile, keyFile string, timeout time.Duration) (*http.Client, error) {
	ca, err := os.ReadFile(caFile)
	if err != nil {
		return nil, errors.New("worker CA 不可读取")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("worker CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, errors.New("worker 客户端证书不可读取")
	}
	return &http.Client{
		Transport: &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert}}},
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Worker 禁止重定向") },
	}, nil
}

func loadServerTLS(certFile, keyFile, clientCAFile string) (*x509.CertPool, tls.Certificate, error) {
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("读取 Manager 服务端证书: %w", err)
	}
	ca, err := os.ReadFile(clientCAFile)
	if err != nil {
		return nil, tls.Certificate{}, fmt.Errorf("读取客户端 CA: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, tls.Certificate{}, errors.New("客户端 CA 无效")
	}
	return pool, cert, nil
}

func serverTLSConfig(pool *x509.CertPool, cert tls.Certificate) *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
		ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert}
}
