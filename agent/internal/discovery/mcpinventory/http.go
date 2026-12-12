package mcpinventory

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

var errStreamableUnavailable = errors.New("服务端未接受 Streamable HTTP 初始化")

type httpConnection struct {
	client  *http.Client
	target  *url.URL
	headers map[string]string
	version string
	session string
	legacy  io.ReadCloser
	sse     *eventReader
}

func listHTTP(ctx context.Context, cfg serverConfig) ([]tool, error) {
	target, err := url.Parse(cfg.URL)
	if err != nil || target.Hostname() == "" || (target.Scheme != "http" && target.Scheme != "https") {
		return nil, errors.New("MCP URL 无效")
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	if !strings.EqualFold(cfg.transport(), "sse") {
		conn := &httpConnection{client: client, target: target, headers: cfg.Headers}
		tools, err := listTools(ctx, conn, protocolVersion)
		if !errors.Is(err, errStreamableUnavailable) {
			return tools, err
		}
	}
	conn := &httpConnection{client: client, target: target, headers: cfg.Headers}
	if err := conn.openLegacy(ctx); err != nil {
		return nil, err
	}
	return listTools(ctx, conn, legacyVersion)
}

func (c *httpConnection) newRequest(ctx context.Context, method string, data []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.target.String(), bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法构造 MCP 请求")
	}
	for key, value := range c.headers {
		req.Header.Set(key, value)
	}
	req.Header.Set("Accept", "application/json, text/event-stream")
	if method == http.MethodPost {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.version != "" && c.legacy == nil {
		req.Header.Set("MCP-Protocol-Version", c.version)
	}
	if c.session != "" {
		req.Header.Set("Mcp-Session-Id", c.session)
	}
	return req, nil
}

func (c *httpConnection) openLegacy(ctx context.Context) error {
	req, err := c.newRequest(ctx, http.MethodGet, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "text/event-stream")
	res, err := c.client.Do(req)
	if err != nil {
		return errors.New("MCP SSE 连接失败")
	}
	if res.StatusCode != http.StatusOK || mediaType(res) != "text/event-stream" {
		res.Body.Close()
		return fmt.Errorf("MCP SSE 返回 HTTP %d", res.StatusCode)
	}
	sse := newEventReader(res.Body)
	for i := 0; i < 64; i++ {
		event, data, err := sse.next()
		if err != nil {
			break
		}
		if event == "endpoint" {
			endpoint, err := c.target.Parse(strings.TrimSpace(data))
			if err == nil && endpoint.Scheme == c.target.Scheme && strings.EqualFold(endpoint.Host, c.target.Host) && endpoint.User == nil {
				c.target, c.legacy, c.sse = endpoint, res.Body, sse
				return nil
			}
			break
		}
	}
	res.Body.Close()
	return errProtocol
}

func (c *httpConnection) send(ctx context.Context, msg request) (response, error) {
	var reply response
	body, err := json.Marshal(msg)
	if err != nil {
		return reply, errProtocol
	}
	req, err := c.newRequest(ctx, http.MethodPost, body)
	if err != nil {
		return reply, err
	}
	res, err := c.client.Do(req)
	if err != nil {
		return reply, errors.New("MCP HTTP 连接失败或超时")
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if msg.Method == "initialize" && c.legacy == nil {
			switch res.StatusCode {
			case 400, 404, 405, 406, 415:
				return reply, errStreamableUnavailable
			}
		}
		return reply, fmt.Errorf("MCP HTTP 返回 %d", res.StatusCode)
	}
	if msg.Method == "initialize" && c.legacy == nil {
		c.session = res.Header.Get("Mcp-Session-Id")
	}
	if msg.ID == 0 {
		return reply, nil
	}
	if c.legacy != nil {
		return c.sse.response(msg.ID)
	}
	if mediaType(res) == "text/event-stream" {
		return newEventReader(res.Body).response(msg.ID)
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxMessageBytes+1))
	if err != nil || len(raw) > maxMessageBytes || json.Unmarshal(raw, &reply) != nil {
		return reply, errProtocol
	}
	return reply, nil
}

func (c *httpConnection) setVersion(version string) { c.version = version }

func (c *httpConnection) close(ctx context.Context) {
	if c.legacy != nil {
		_ = c.legacy.Close()
	} else if c.session != "" && ctx.Err() == nil {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if req, err := c.newRequest(ctx, http.MethodDelete, nil); err == nil {
			if res, err := c.client.Do(req); err == nil {
				_ = res.Body.Close()
			}
		}
	}
}

func mediaType(res *http.Response) string {
	typ, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	return typ
}

type eventReader struct{ scan *bufio.Scanner }

func newEventReader(body io.Reader) *eventReader {
	scan := bufio.NewScanner(body)
	scan.Buffer(make([]byte, 4096), maxMessageBytes)
	return &eventReader{scan: scan}
}

func (r *eventReader) next() (event, data string, err error) {
	var buf strings.Builder
	for r.scan.Scan() {
		line := r.scan.Text()
		if line == "" {
			if buf.Len() != 0 {
				return event, strings.TrimSuffix(buf.String(), "\n"), nil
			}
			event = ""
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimPrefix(value, " ")
		switch key {
		case "event":
			event = value
		case "data":
			if buf.Len()+len(value)+1 > maxMessageBytes {
				return "", "", errLimit
			}
			buf.WriteString(value)
			buf.WriteByte('\n')
		}
	}
	return "", "", errProtocol
}

func (r *eventReader) response(id int) (response, error) {
	for i := 0; i < 256; i++ {
		_, data, err := r.next()
		if err != nil {
			return response{}, err
		}
		var reply response
		if json.Unmarshal([]byte(data), &reply) == nil && reply.ID == id {
			return reply, nil
		}
	}
	return response{}, errLimit
}
