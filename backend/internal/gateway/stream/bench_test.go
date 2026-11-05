package stream

import (
	"bytes"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
	"github.com/UzJu/Axivow/backend/internal/gateway/inspect"
)

func benchCompiled(b *testing.B) *inspect.Compiled {
	b.Helper()
	c, err := inspect.Compile([]dlp.Detector{
		{Category: "pii.phone_cn", Name: "phone", Pattern: `\b1[3-9]\d{9}\b`, Validator: "phone_digits", Enabled: true},
		{Category: "cloud.aws_access_key", Name: "aws", Pattern: `\b(?:A3T[A-Z0-9]|AKIA|ASIA)[A-Z0-9]{16}\b`, Validator: "none", Enabled: true},
	}, []inspect.Rule{
		{ID: "r-phone", Detector: "pii.phone_cn", Direction: "response", Action: "redact"},
		{ID: "r-aws", Detector: "cloud.aws_access_key", Direction: "response", Action: "redact"},
	})
	if err != nil {
		b.Fatal(err)
	}
	return c
}

// benchSSE 构造 events 个 OpenAI 风格事件，每个事件都是一次完整 dispatch。
func benchSSE(events int) []byte {
	var buf bytes.Buffer
	for i := 0; i < events; i++ {
		fmt.Fprintf(&buf, "data: {\"id\":\"c%d\",\"object\":\"chat.completion.chunk\",\"model\":\"gpt\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"token %d\"},\"finish_reason\":null}]}\n\n", i, i)
	}
	buf.WriteString("data: [DONE]\n\n")
	return buf.Bytes()
}

// benchChunks 把文本切成 chunkSize 的块，模拟流式 delta。
func benchChunks(text string, chunkSize int) []string {
	var chunks []string
	for len(text) > chunkSize {
		chunks = append(chunks, text[:chunkSize])
		text = text[chunkSize:]
	}
	if text != "" {
		chunks = append(chunks, text)
	}
	return chunks
}

func benchmarkFeedText(size int) string {
	var sb strings.Builder
	sb.Grow(size)
	for sb.Len() < size {
		sb.WriteString("the quick brown fox; ")
		if sb.Len()%627 < 40 {
			sb.WriteString("call 13800138000; ")
		}
	}
	return sb.String()
}

func BenchmarkFramerParse(b *testing.B) {
	for _, events := range []int{10, 100} {
		payload := benchSSE(events)
		b.Run(fmt.Sprintf("events=%d", events), func(b *testing.B) {
			b.SetBytes(int64(len(payload)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				f := NewFramer(bytes.NewReader(payload), 1<<20)
				for {
					_, err := f.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// realBundleCompiled 用内置 33 个 detector 构造 response 方向规则集，模拟真实
// 签名 Bundle。
func realBundleCompiled(b *testing.B) *inspect.Compiled {
	b.Helper()
	dets := dlp.BuiltinDetectors()
	rules := make([]inspect.Rule, 0, len(dets))
	for i, d := range dets {
		rules = append(rules, inspect.Rule{
			ID:        fmt.Sprintf("bundle-rule-%02d", i),
			Detector:  d.Category,
			Direction: "response",
			Action:    "redact",
		})
	}
	c, err := inspect.Compile(dets, rules)
	if err != nil {
		b.Fatal(err)
	}
	return c
}

// BenchmarkDetectorFeedRealBundle 用真实 33 条规则度量流式 Detector 的开销。
func BenchmarkDetectorFeedRealBundle(b *testing.B) {
	c := realBundleCompiled(b)
	for _, size := range []int{4 << 10, 20 << 10} {
		chunks := benchChunks(benchmarkFeedText(size), 128)
		total := 0
		for _, chunk := range chunks {
			total += len(chunk)
		}
		b.Run(fmt.Sprintf("size=%dB", size), func(b *testing.B) {
			b.SetBytes(int64(total))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d := NewStreamDetector(c)
				var out strings.Builder
				for _, chunk := range chunks {
					out.WriteString(d.Feed(chunk))
				}
				out.WriteString(d.Flush())
				feedSink = out.String()
			}
		})
	}
}

func BenchmarkDetectorFeed(b *testing.B) {
	c := benchCompiled(b)
	for _, size := range []int{1 << 10, 10 << 10} {
		chunks := benchChunks(benchmarkFeedText(size), 128)
		total := 0
		for _, chunk := range chunks {
			total += len(chunk)
		}
		b.Run(fmt.Sprintf("size=%dB", size), func(b *testing.B) {
			b.SetBytes(int64(total))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				d := NewStreamDetector(c)
				var out strings.Builder
				for _, chunk := range chunks {
					out.WriteString(d.Feed(chunk))
				}
				out.WriteString(d.Flush())
				feedSink = out.String()
			}
		})
	}
}

var feedSink string
