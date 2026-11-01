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

func NewClient(c ClientConfig) (*Client, error) {
	u, err := url.Parse(c.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("沙箱 Runner URL 无效")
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
	return &Client{c.URL, &http.Client{Transport: transport, Timeout: 7 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("Runner 禁止重定向") }}}, nil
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
		return Observation{}, errors.New("Runner 不可用")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return Observation{}, errors.New("Runner 拒绝或未完成任务")
	}
	var result Observation
	decoder := json.NewDecoder(io.LimitReader(res.Body, 1<<20))
	if decoder.Decode(&result) != nil || result.ContentHash != hash {
		return Observation{}, errors.New("Runner 结果无效")
	}
	return result, nil
}
