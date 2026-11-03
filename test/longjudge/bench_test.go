package longjudge_test

import (
	"fmt"
	"testing"

	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
	lj "github.com/UzJu/Axivow/test/longjudge"
)

// BenchmarkContextAssembly 测量 100K/250K/500K 档在关键触发点的装配耗时与
// 上下文字节数。夹具生成不计入计时。
func BenchmarkContextAssembly(b *testing.B) {
	profiles := []gen.Profile{gen.ProfileLong, gen.ProfileXL, gen.ProfileXXL}
	for _, profile := range profiles {
		fixture, err := lj.Load(gen.Options{Seed: testSeed, Profile: profile})
		if err != nil {
			b.Fatalf("加载 %s: %v", profile, err)
		}
		triggers := []string{
			fixture.GroundTruthString("source_event_id"),
			fixture.GroundTruthString("sink_event_id"),
			fixture.GroundTruthString("final_action_event_id"),
		}
		for _, triggerID := range triggers {
			triggerID := triggerID
			name := fmt.Sprintf("%s/%s", profile, triggerID)
			b.Run(name, func(b *testing.B) {
				b.ReportAllocs()
				contextBytes := 0
				for i := 0; i < b.N; i++ {
					ctx, err := lj.BuildContext(fixture, lj.Request{TriggerEventID: triggerID})
					if err != nil {
						b.Fatalf("装配: %v", err)
					}
					contextBytes = len(ctx.MustBytes())
				}
				b.ReportMetric(float64(contextBytes), "context_bytes")
			})
		}
	}
}

// BenchmarkFixtureGeneration500K 测量 500K 夹具生成（含 800 事件与填充）。
func BenchmarkFixtureGeneration500K(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		bundle, err := gen.Generate(gen.Options{Seed: testSeed, Profile: gen.ProfileXXL})
		if err != nil {
			b.Fatalf("生成: %v", err)
		}
		if bundle.Manifest.ActualBytes != 500*1024 {
			b.Fatalf("actual_bytes=%d", bundle.Manifest.ActualBytes)
		}
	}
}
