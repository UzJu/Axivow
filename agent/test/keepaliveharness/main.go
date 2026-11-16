// keepaliveharness 用原始 HTTP/2 帧实测后端 gRPC 的 keepalive EnforcementPolicy：
// 以低于 MinTime 的间隔发送 PING，期望收到带 DebugData 的 GOAWAY
// （ENHANCE_YOUR_CALM / too_many_pings）。仅用于测试 VM。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"time"

	"golang.org/x/net/http2"
)

type goAway struct {
	debug string
}

func main() {
	addr := flag.String("addr", "127.0.0.1:9443", "后端 gRPC 明文地址")
	interval := flag.Duration("interval", 2*time.Second, "PING 间隔（应小于 MinTime）")
	duration := flag.Duration("duration", 30*time.Second, "总时长")
	flag.Parse()

	conn, err := net.DialTimeout("tcp", *addr, 5*time.Second)
	if err != nil {
		fail(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(*duration + 10*time.Second))

	if _, err := conn.Write([]byte(http2.ClientPreface)); err != nil {
		fail(err)
	}
	fr := http2.NewFramer(conn, conn)
	if err := fr.WriteSettings(); err != nil {
		fail(err)
	}

	goAwayCh := make(chan goAway, 1)
	go func() {
		for {
			f, err := fr.ReadFrame()
			if err != nil {
				return
			}
			if v, ok := f.(*http2.GoAwayFrame); ok {
				select {
				case goAwayCh <- goAway{debug: string(v.DebugData())}:
				default:
				}
				return
			}
		}
	}()

	out := map[string]any{"addr": *addr, "interval": interval.String()}
	pings := 0
	deadline := time.Now().Add(*duration)
	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	var got *goAway
loop:
	for {
		select {
		case g := <-goAwayCh:
			got = &g
			break loop
		case <-ticker.C:
			if time.Now().After(deadline) {
				break loop
			}
			if err := fr.WritePing(false, [8]byte{1, 2, 3, 4, 5, 6, 7, byte(pings)}); err != nil {
				break loop
			}
			pings++
		}
	}
	out["pings_sent"] = pings
	out["goaway"] = got != nil
	if got != nil {
		out["goaway_debug"] = got.debug
	}
	data, _ := json.Marshal(out)
	fmt.Println(string(data))
	if got == nil {
		os.Exit(1)
	}
}

func fail(err error) {
	data, _ := json.Marshal(map[string]any{"error": err.Error()})
	fmt.Println(string(data))
	os.Exit(1)
}
