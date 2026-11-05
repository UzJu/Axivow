package inspect

import (
	"fmt"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/dlp"
)

// realBundleDetectors 返回内置的 33 个 detector，模拟真实签名 Bundle 的规则集。
func realBundleDetectors() []dlp.Detector {
	return dlp.BuiltinDetectors()
}

// realBundleRules 为每个 detector 生成一条 request 方向规则，对应真实 Bundle
// 中 request 侧的 33 条规则。
func realBundleRules(detectors []dlp.Detector) []Rule {
	rules := make([]Rule, 0, len(detectors))
	for i, d := range detectors {
		rules = append(rules, Rule{
			ID:        fmt.Sprintf("bundle-rule-%02d", i),
			Detector:  d.Category,
			Direction: "request",
			Action:    "alert",
			Mode:      "observe",
		})
	}
	return rules
}

func mustRealBundleCompiled(b *testing.B) *Compiled {
	b.Helper()
	detectors := realBundleDetectors()
	c, err := Compile(detectors, realBundleRules(detectors))
	if err != nil {
		b.Fatal(err)
	}
	return c
}

// BenchmarkScanRealBundle 使用真实 33 条规则扫描 4KB/20KB 文本，文本末尾含一个
// 手机号以保证至少命中一条规则。
func BenchmarkScanRealBundle(b *testing.B) {
	c := mustRealBundleCompiled(b)
	for _, size := range []int{4 << 10, 20 << 10} {
		field := benchmarkText(size)
		b.Run(fmt.Sprintf("rules=33/size=%dB", size), func(b *testing.B) {
			b.SetBytes(int64(len(field.Value)))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				benchHitsSink = c.Scan(field, "request")
			}
		})
	}
}
