package egress

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

func buildQuery(name string) []byte {
	builder := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 42, RecursionDesired: true})
	builder.EnableCompression()
	_ = builder.StartQuestions()
	_ = builder.Question(dnsmessage.Question{
		Name:  dnsmessage.MustNewName(name),
		Type:  dnsmessage.TypeA,
		Class: dnsmessage.ClassINET,
	})
	packet, _ := builder.Finish()
	return packet
}

func TestLocalDNSBlocksWildcard(t *testing.T) {
	server := NewLocalDNS("127.0.0.1:0", "", func(name string) bool {
		return strings.HasSuffix(name, ".relay.example.com")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := server.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer server.Close()

	conn, err := net.Dial("udp", server.Addr())
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write(buildQuery("eu.relay.example.com.")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 512)
	n, err := conn.Read(buf)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	var parser dnsmessage.Parser
	header, err := parser.Start(buf[:n])
	if err != nil || !header.Response {
		t.Fatalf("response parse: %v", err)
	}
	if err := parser.SkipAllQuestions(); err != nil {
		t.Fatalf("skip questions: %v", err)
	}
	answer, err := parser.Answer()
	if err != nil {
		t.Fatalf("answer: %v", err)
	}
	a, ok := answer.Body.(*dnsmessage.AResource)
	if !ok || a.A != [4]byte{0, 0, 0, 0} {
		t.Fatalf("answer = %+v", answer.Body)
	}
	queries := server.Queries()
	if len(queries) != 1 || !queries[0].Blocked || queries[0].Name != "eu.relay.example.com" {
		t.Fatalf("queries = %+v", queries)
	}
}

func TestLocalDNSDoesNotBlockApex(t *testing.T) {
	server := NewLocalDNS("127.0.0.1:0", "", func(name string) bool {
		return strings.HasSuffix(name, ".relay.example.com")
	})
	if server.match("relay.example.com") {
		t.Fatal("apex must not match a *. wildcard")
	}
}
