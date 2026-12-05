package sandbox

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

type ClientConfig struct {
	URL      string `yaml:"url"`
	CAFile   string `yaml:"ca_file"`
	CertFile string `yaml:"cert_file"`
	KeyFile  string `yaml:"key_file"`
	// EvalRevision 由运维在模型/镜像升级时递增，参与沙箱策略修订版本。
	EvalRevision string `yaml:"eval_revision"`
}

// DefaultEvalRevision 是未配置 eval_revision 时使用的策略修订输入。
const DefaultEvalRevision = "1"

// EvalRevisionValue 返回非空配置值；未配置时回退到默认 "1"。
func EvalRevisionValue(revision string) string {
	if revision == "" {
		return DefaultEvalRevision
	}
	return revision
}

// EffectiveEvalRevision returns the configured eval revision or the default.
func (c ClientConfig) EffectiveEvalRevision() string {
	return EvalRevisionValue(c.EvalRevision)
}

type Request struct {
	TaskID      string `json:"task_id"`
	ContentHash string `json:"content_hash"`
	Archive     []byte `json:"archive"`
}
type Client struct {
	url  string
	http *http.Client
}

// runnerEndpoint 校验并归一化 Runner 地址。配置通常只给基址
// （https://host:9443），Runner 的评估接口固定在 /evaluate；已显式给出
// 路径的配置保持不变，便于经反向代理部署。
func runnerEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("沙箱 Runner URL 无效")
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/evaluate"
	}
	return u.String(), nil
}

func NewClient(c ClientConfig) (*Client, error) {
	endpoint, err := runnerEndpoint(c.URL)
	if err != nil {
		return nil, err
	}
	ca, err := os.ReadFile(c.CAFile)
	if err != nil {
		return nil, errors.New("沙箱 CA 不可读取")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		return nil, errors.New("沙箱 CA 无效")
	}
	cert, err := tls.LoadX509KeyPair(c.CertFile, c.KeyFile)
	if err != nil {
		return nil, errors.New("沙箱客户端证书不可读取")
	}
	transport := &http.Transport{Proxy: nil, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool, Certificates: []tls.Certificate{cert}}}
	return &Client{endpoint, &http.Client{Transport: transport, Timeout: 7 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Runner 禁止重定向") }}}, nil
}
func (c *Client) Evaluate(ctx context.Context, task, hash string, archive []byte) (Observation, error) {
	body, err := json.Marshal(Request{task, hash, archive})
	if err != nil {
		return Observation{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.url, bytes.NewReader(body))
	if err != nil {
		return Observation{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return Observation{}, ErrUnavailable
	}
	defer res.Body.Close()
	if err := resultStatusError(res.StatusCode); err != nil {
		return Observation{}, err
	}
	var result Observation
	decoder := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if decoder.Decode(&result) != nil {
		return Observation{}, ErrInvalidResult
	}
	if err := ValidateObservation(result, hash); err != nil {
		return Observation{}, err
	}
	return result, nil
}

// resultStatusError 把 Runner 的 HTTP 状态映射为稳定错误分类。200 之外
// 的响应不解析正文：Worker 只需据此决定退避、重试或丢弃。
func resultStatusError(status int) error {
	switch status {
	case http.StatusOK:
		return nil
	case http.StatusTooManyRequests:
		return ErrBusy
	case http.StatusServiceUnavailable:
		return ErrUnavailable
	default:
		return ErrInvalidResult
	}
}
