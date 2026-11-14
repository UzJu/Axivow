// hostsharness 在真实平台验证 egress hosts 层：写入托管块、读取回读、
// 撤销并确认 /etc/hosts 完全还原。需要 root。
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/egress"
)

const hostsPath = "/etc/hosts"

func main() {
	before, err := os.ReadFile(hostsPath)
	if err != nil {
		fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	blocked := []string{"blocked.example.com", "*.wild.example.com"}
	result, err := egress.ApplyHosts(ctx, blocked)
	if err != nil {
		fail(fmt.Errorf("ApplyHosts: %w", err))
	}
	read, rerr := egress.ReadHostsBlock()

	afterApply, _ := os.ReadFile(hostsPath)
	applied := contains(string(afterApply), "blocked.example.com")

	revertResult, rerr2 := egress.RevertHosts(ctx)
	afterRevert, _ := os.ReadFile(hostsPath)
	restored := sha(afterRevert) == sha(before)

	out := map[string]any{
		"apply_state":    result.State,
		"reported":       read,
		"read_err":       errString(rerr),
		"hosts_has_ip":   applied,
		"revert_state":   revertResult.State,
		"revert_err":     errString(rerr2),
		"fully_restored": restored,
	}
	data, _ := json.Marshal(out)
	fmt.Println(string(data))
	if !applied || !restored || rerr != nil || rerr2 != nil {
		os.Exit(1)
	}
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func contains(haystack, needle string) bool { return strings.Contains(haystack, needle) }

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func fail(err error) {
	data, _ := json.Marshal(map[string]any{"error": err.Error()})
	fmt.Println(string(data))
	os.Exit(1)
}
