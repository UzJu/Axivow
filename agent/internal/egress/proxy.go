package egress

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

// ProxyRecord is one connection attempt seen by the local proxy. It records
// only the target and decision, never request or response bytes.
type ProxyRecord struct {
	Host     string
	Port     int
	Decision string // allowed or blocked
	PID      int
	Process  string
	At       time.Time
}

const proxyRecordLimit = 2000

// LocalProxy is a loopback CONNECT proxy. It blocks a host before dialing, so
// a denied request never opens a tunnel, and records every attempt.
type LocalProxy struct {
	addr   string
	decide func(host string, pid int) bool // true = allow

	mu       sync.Mutex
	records  []ProxyRecord
	listener net.Listener
	cancel   context.CancelFunc
}

// NewLocalProxy builds a proxy. decide receives the lowercased host and the
// peer PID (0 when unavailable).
func NewLocalProxy(addr string, decide func(host string, pid int) bool) *LocalProxy {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	return &LocalProxy{addr: addr, decide: decide}
}

// Start binds the listener and serves until Close.
func (p *LocalProxy) Start(ctx context.Context) error {
	ln, err := net.Listen("tcp", p.addr)
	if err != nil {
		return fmt.Errorf("监听本地代理 %s 失败: %w", p.addr, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	p.listener = ln
	p.cancel = cancel
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	go p.serve(ctx, ln)
	return nil
}

// Addr returns the bound address.
func (p *LocalProxy) Addr() string {
	if p.listener == nil {
		return p.addr
	}
	return p.listener.Addr().String()
}

// Close stops accepting connections.
func (p *LocalProxy) Close() error {
	if p.cancel != nil {
		p.cancel()
	}
	if p.listener != nil {
		return p.listener.Close()
	}
	return nil
}

// Records returns a copy of the bounded connection log.
func (p *LocalProxy) Records() []ProxyRecord {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ProxyRecord(nil), p.records...)
}

func (p *LocalProxy) record(rec ProxyRecord) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.records = append(p.records, rec)
	if len(p.records) > proxyRecordLimit {
		p.records = p.records[len(p.records)-proxyRecordLimit:]
	}
}

func (p *LocalProxy) serve(ctx context.Context, ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			return
		}
		go p.handle(conn)
	}
}

func (p *LocalProxy) handle(conn net.Conn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	reader := bufio.NewReader(conn)
	requestLine, err := reader.ReadString('\n')
	if err != nil {
		return
	}
	fields := strings.Fields(strings.TrimSpace(requestLine))
	if len(fields) < 2 || !strings.EqualFold(fields[0], "CONNECT") {
		_, _ = io.WriteString(conn, "HTTP/1.1 405 Method Not Allowed\r\n\r\n")
		return
	}
	host, port, err := net.SplitHostPort(fields[1])
	if err != nil || host == "" {
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil || strings.TrimSpace(line) == "" {
			break
		}
	}
	portNumber, err := parsePort(port)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	pid := PeerPID(conn)
	process := ProcessPath(pid)
	allow := p.decide == nil || p.decide(NormalizeHost(host), pid)
	decision := "allowed"
	if !allow {
		decision = "blocked"
	}
	p.record(ProxyRecord{Host: NormalizeHost(host), Port: portNumber, Decision: decision, PID: pid, Process: process, At: time.Now().UTC()})
	if !allow {
		_, _ = io.WriteString(conn, "HTTP/1.1 403 Forbidden\r\n\r\n")
		return
	}
	upstream, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err != nil {
		_, _ = io.WriteString(conn, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer upstream.Close()
	_ = conn.SetDeadline(time.Time{})
	if _, err := io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	done := make(chan struct{}, 2)
	go func() {
		_, _ = io.Copy(upstream, reader)
		done <- struct{}{}
	}()
	go func() {
		_, _ = io.Copy(conn, upstream)
		done <- struct{}{}
	}()
	<-done
}

func parsePort(value string) (int, error) {
	port := 0
	for _, r := range value {
		if r < '0' || r > '9' {
			return 0, fmt.Errorf("端口无效")
		}
		port = port*10 + int(r-'0')
		if port > 65535 {
			return 0, fmt.Errorf("端口越界")
		}
	}
	if port == 0 {
		return 0, fmt.Errorf("端口无效")
	}
	return port, nil
}
