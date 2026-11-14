//go:build linux

// egressdnsharness 在 Linux 测试 VM 上直接调用 egress.SetSystemDNS /
// RestoreSystemDNS，验证 systemd-resolved drop-in 或 resolv.conf 改写路径。
// 它自带一个最小 UDP DNS 应答器，把任意 A 查询固定答为 192.0.2.7，便于外部
// 用 getent/resolvectl 判断系统解析是否真的切到了本地监听。
package main

import (
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/UzJu/Axivow/agent/internal/egress"
)

const syntheticIP = "192.0.2.7"

func main() {
	listen := flag.String("listen", "127.0.0.1:53", "本地 DNS 监听地址")
	state := flag.String("state", "/tmp/axivow-dns-state.json", "DNS 状态文件")
	hold := flag.Duration("hold", 40*time.Second, "应用后保持时长")
	restoreOnly := flag.Bool("restore-only", false, "只执行恢复后退出")
	flag.Parse()

	if *restoreOnly {
		if err := egress.RestoreSystemDNS(*state); err != nil {
			fmt.Fprintf(os.Stderr, "restore failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("restored")
		return
	}

	pc, err := net.ListenPacket("udp", *listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "listen %s failed: %v\n", *listen, err)
		os.Exit(1)
	}
	go serve(pc)

	if err := egress.SetSystemDNS(*listen, *state); err != nil {
		fmt.Fprintf(os.Stderr, "set failed: %v\n", err)
		pc.Close()
		os.Exit(1)
	}
	fmt.Println("applied")

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, os.Interrupt)
	select {
	case <-sig:
	case <-time.After(*hold):
	}

	if err := egress.RestoreSystemDNS(*state); err != nil {
		fmt.Fprintf(os.Stderr, "restore failed: %v\n", err)
		pc.Close()
		os.Exit(1)
	}
	pc.Close()
	fmt.Println("restored")
}

// serve 回答所有 A 查询；其它类型返回空答案。
func serve(pc net.PacketConn) {
	buf := make([]byte, 512)
	for {
		n, peer, err := pc.ReadFrom(buf)
		if err != nil {
			return
		}
		if resp := answer(buf[:n]); resp != nil {
			_, _ = pc.WriteTo(resp, peer)
		}
	}
}

func answer(query []byte) []byte {
	if len(query) < 12 {
		return nil
	}
	end := 12
	for end < len(query) {
		l := int(query[end])
		if l == 0 {
			end++
			break
		}
		if l&0xc0 != 0 {
			end += 2
			break
		}
		end += 1 + l
	}
	if end+4 > len(query) {
		return nil
	}
	qtype := int(query[end])<<8 | int(query[end+1])
	qEnd := end + 4

	resp := append([]byte(nil), query[:qEnd]...)
	resp[2] |= 0x80 // QR
	resp[3] |= 0x80 // RA
	if qtype == 1 { // A
		resp[6], resp[7] = 0, 1 // ANCOUNT=1
		ip := net.ParseIP(syntheticIP).To4()
		resp = append(resp,
			0xc0, 0x0c, // name pointer
			0x00, 0x01, // TYPE A
			0x00, 0x01, // CLASS IN
			0x00, 0x00, 0x00, 0x3c, // TTL 60
			0x00, 0x04, ip[0], ip[1], ip[2], ip[3],
		)
	}
	return resp
}
