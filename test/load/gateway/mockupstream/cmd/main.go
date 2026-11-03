package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/UzJu/Axivow/test/load/gateway/mockupstream"
)

func main() {
	addr := flag.String("addr", ":9080", "listen address")
	tokens := flag.Int("tokens", 20, "SSE events per response")
	interval := flag.Duration("interval", 10*time.Millisecond, "delay between events")
	delay := flag.Duration("delay", 0, "delay before first byte")
	flag.Parse()
	h := mockupstream.New(mockupstream.Config{Tokens: *tokens, Interval: *interval, Delay: *delay})
	log.Printf("mock upstream listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, h))
}
