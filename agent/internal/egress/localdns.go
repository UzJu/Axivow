package egress

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// QueryRecord is one DNS query seen by the local resolver. Only the name and
// decision are kept; no answer contents are stored.
type QueryRecord struct {
	Name    string
	Blocked bool
	At      time.Time
}

// LocalDNS is a loopback DNS forwarder that blackholes blocked names. It is
// needed for wildcard rules, which a hosts file cannot express. Exact names
// stay in the hosts layer; this resolver handles both but is only started when
// the policy actually contains a wildcard.
type LocalDNS struct {
	addr     string
	upstream string
	match    func(string) bool

	mu      sync.Mutex
	records []QueryRecord
	conn    net.PacketConn
	cancel  context.CancelFunc
}

const localDNSRecordLimit = 1000

// NewLocalDNS builds a resolver. match reports whether a lowercased name
// should be blackholed.
func NewLocalDNS(addr, upstream string, match func(string) bool) *LocalDNS {
	if addr == "" {
		addr = "127.0.0.1:53"
	}
	if upstream == "" {
		upstream = upstreamDNS()
	}
	return &LocalDNS{addr: addr, upstream: upstream, match: match}
}

// Start binds the UDP listener and serves until ctx is cancelled or Close.
func (d *LocalDNS) Start(ctx context.Context) error {
	conn, err := net.ListenPacket("udp", d.addr)
	if err != nil {
		return fmt.Errorf("监听本地 DNS %s 失败: %w", d.addr, err)
	}
	ctx, cancel := context.WithCancel(ctx)
	d.conn = conn
	d.cancel = cancel
	go d.serve(ctx, conn)
	return nil
}

// Addr returns the bound address, useful when port 0 was requested.
func (d *LocalDNS) Addr() string {
	if d.conn == nil {
		return d.addr
	}
	return d.conn.LocalAddr().String()
}

// Close stops the listener.
func (d *LocalDNS) Close() error {
	if d.cancel != nil {
		d.cancel()
	}
	if d.conn != nil {
		return d.conn.Close()
	}
	return nil
}

// Queries returns a copy of the bounded query log.
func (d *LocalDNS) Queries() []QueryRecord {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]QueryRecord(nil), d.records...)
}

func (d *LocalDNS) serve(ctx context.Context, conn net.PacketConn) {
	buf := make([]byte, 1232)
	for {
		_ = conn.SetReadDeadline(time.Now().Add(time.Second))
		n, addr, err := conn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return
		}
		response := d.handle(append([]byte(nil), buf[:n]...))
		if response != nil {
			_, _ = conn.WriteTo(response, addr)
		}
	}
}

func (d *LocalDNS) handle(query []byte) []byte {
	var parser dnsmessage.Parser
	header, err := parser.Start(query)
	if err != nil {
		return nil
	}
	question, err := parser.Question()
	if err != nil {
		return nil
	}
	name := strings.TrimSuffix(question.Name.String(), ".")
	blocked := d.match != nil && d.match(NormalizeHost(name))
	d.record(QueryRecord{Name: name, Blocked: blocked, At: time.Now().UTC()})
	if blocked {
		return blockedResponse(header.ID, question)
	}
	return d.forward(query)
}

func (d *LocalDNS) record(record QueryRecord) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.records = append(d.records, record)
	if len(d.records) > localDNSRecordLimit {
		d.records = d.records[len(d.records)-localDNSRecordLimit:]
	}
}

func (d *LocalDNS) forward(query []byte) []byte {
	if d.upstream == "" {
		return nil
	}
	conn, err := net.DialTimeout("udp", d.upstream, 2*time.Second)
	if err != nil {
		return nil
	}
	defer conn.Close()
	if _, err := conn.Write(query); err != nil {
		return nil
	}
	if err := conn.SetReadDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return nil
	}
	buf := make([]byte, 4096)
	n, err := conn.Read(buf)
	if err != nil {
		return nil
	}
	return append([]byte(nil), buf[:n]...)
}

func blockedResponse(id uint16, question dnsmessage.Question) []byte {
	builder := dnsmessage.NewBuilder(nil, dnsmessage.Header{
		ID:                 id,
		Response:           true,
		Authoritative:      true,
		RecursionAvailable: true,
	})
	builder.EnableCompression()
	if err := builder.StartQuestions(); err != nil {
		return nil
	}
	if err := builder.Question(question); err != nil {
		return nil
	}
	if err := builder.StartAnswers(); err != nil {
		return nil
	}
	header := dnsmessage.ResourceHeader{
		Name:  question.Name,
		Class: dnsmessage.ClassINET,
		TTL:   60,
	}
	switch question.Type {
	case dnsmessage.TypeA:
		header.Type = dnsmessage.TypeA
		if err := builder.AResource(header, dnsmessage.AResource{A: [4]byte{0, 0, 0, 0}}); err != nil {
			return nil
		}
	case dnsmessage.TypeAAAA:
		header.Type = dnsmessage.TypeAAAA
		if err := builder.AAAAResource(header, dnsmessage.AAAAResource{}); err != nil {
			return nil
		}
	default:
		// No answer for other types; the name still does not resolve to a
		// reachable address because the client asked a blocked host.
	}
	packet, err := builder.Finish()
	if err != nil {
		return nil
	}
	return packet
}

// ErrAlreadyStarted is returned when Start is called twice.
var ErrAlreadyStarted = errors.New("本地 DNS 已启动")

// isLoopbackHost reports whether a nameserver would loop back into this
// process or the OS stub.
func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func upstreamIsLoopback(addr string) bool {
	if addr == "" {
		return true
	}
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return isLoopbackHost(addr)
	}
	return isLoopbackHost(host)
}
