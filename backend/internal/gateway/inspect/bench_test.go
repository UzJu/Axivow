package inspect

import (
	"fmt"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/protocol"
)

// benchmarkDetectors 构造一组启用状态的内置风格检测器；规则数量变化时复用，
// 便于把 Compile 的耗时集中在规则编译上。
func benchmarkDetectors() []dlp.Detector {
	return []dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
		{Category: "cloud.aws_access_key", Name: "aws", Pattern: `\b(?:A3T[A-Z0-9]|AKIA|ASIA)[A-Z0-9]{16}\b`, Validator: "none", Enabled: true},
		{Category: "pii.email", Name: "email", Pattern: `[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}`, Validator: "none", Enabled: true},
		{Category: "secret.github_token", Name: "github", Pattern: `gh[pousr]_[A-Za-z0-9]{36}`, Validator: "none", Enabled: true},
		{Category: "pii.ipv4", Name: "ipv4", Pattern: `\b(?:\d{1,3}\.){3}\d{1,3}\b`, Validator: "none", Enabled: true},
	}
}

func benchmarkRules(n int) []Rule {
	dets := benchmarkDetectors()
	rules := make([]Rule, 0, n)
	for i := 0; i < n; i++ {
		rules = append(rules, Rule{
			ID:        fmt.Sprintf("bench-rule-%04d", i),
			Detector:  dets[i%len(dets)].Category,
			Direction: "request",
			Action:    "redact",
		})
	}
	return rules
}

func mustBenchCompiled(b *testing.B, n int) *Compiled {
	b.Helper()
	c, err := Compile(benchmarkDetectors(), benchmarkRules(n))
	if err != nil {
		b.Fatal(err)
	}
	return c
}

// benchmarkText 生成指定字节数的请求文本，末尾包含一个手机号以便命中规则。
func benchmarkText(size int) protocol.TextField {
	var sb strings.Builder
	sb.Grow(size)
	filler := "the quick brown fox jumps over the lazy dog. "
	for sb.Len()+len(filler) < size-len("call 13800138000") {
		sb.WriteString(filler)
	}
	sb.WriteString("call 13800138000")
	for sb.Len() < size {
		sb.WriteByte('.')
	}
	return protocol.TextField{Path: "$.messages[0].content", Value: sb.String()}
}

var (
	benchCompiledSink *Compiled
	benchHitsSink     []Hit
)

func BenchmarkCompile(b *testing.B) {
	for _, n := range []int{10, 1000} {
		n := n
		b.Run(fmt.Sprintf("rules=%d", n), func(b *testing.B) {
			detectors := benchmarkDetectors()
			rules := benchmarkRules(n)
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				c, err := Compile(detectors, rules)
				if err != nil {
					b.Fatal(err)
				}
				benchCompiledSink = c
			}
		})
	}
}

func BenchmarkScan(b *testing.B) {
	for _, rules := range []int{10, 1000} {
		c := mustBenchCompiled(b, rules)
		for _, size := range []int{1 << 10, 10 << 10} {
			field := benchmarkText(size)
			b.Run(fmt.Sprintf("rules=%d/size=%dB", rules, size), func(b *testing.B) {
				b.SetBytes(int64(len(field.Value)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					benchHitsSink = c.Scan(field, "request")
				}
			})
		}
	}
}
