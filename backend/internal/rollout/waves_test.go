package rollout

import (
	"testing"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

func testEndpoints(n int) []inventory.Endpoint {
	out := make([]inventory.Endpoint, n)
	for i := range out {
		out[i] = inventory.Endpoint{ID: string(rune('a' + i)), OS: "darwin", Architecture: "arm64", AgentVersion: "0.4.6"}
	}
	return out
}

func TestComputeWavesSplitsByCumulativePercent(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(10), []WaveSpec{{Percent: 10}, {Percent: 40}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	want := []int{1, 4, 5}
	for i, w := range waves {
		if w.Seq != i+1 || len(w.Targets) != want[i] {
			t.Fatalf("wave %d = seq %d, %d targets；期望 seq %d, %d targets",
				i, w.Seq, len(w.Targets), i+1, want[i])
		}
	}
}

func TestComputeWavesLastWaveTakesRemainder(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(7), []WaveSpec{{Percent: 10}, {Percent: 10}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if len(waves[0].Targets) != 1 || len(waves[1].Targets) != 6 {
		t.Fatalf("最后一波应吸收剩余：%d, %d", len(waves[0].Targets), len(waves[1].Targets))
	}
}

func TestComputeWavesAllowsEmptyEarlyWaves(t *testing.T) {
	waves, err := ComputeWaves(testEndpoints(2), []WaveSpec{{Percent: 10}, {Percent: 40}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if len(waves[0].Targets) != 0 || len(waves[1].Targets) != 1 || len(waves[2].Targets) != 1 {
		t.Fatalf("空波次划分不符合预期：%d, %d, %d",
			len(waves[0].Targets), len(waves[1].Targets), len(waves[2].Targets))
	}
}

func TestComputeWavesRejectsInvalidSpecs(t *testing.T) {
	cases := []struct {
		name  string
		specs []WaveSpec
	}{
		{"空波次", nil},
		{"超过 20 波", make([]WaveSpec, 21)},
		{"零比例", []WaveSpec{{Percent: 0}}},
		{"比例超 100", []WaveSpec{{Percent: 101}}},
		{"总和超 100", []WaveSpec{{Percent: 60}, {Percent: 60}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ComputeWaves(testEndpoints(3), tc.specs); err == nil {
				t.Fatal("非法波次计划应返回错误")
			}
		})
	}
}

func TestComputeWavesDoesNotMutateInputOrder(t *testing.T) {
	endpoints := testEndpoints(4)
	waves, err := ComputeWaves(endpoints, []WaveSpec{{Percent: 50}, {Percent: 50}})
	if err != nil {
		t.Fatalf("ComputeWaves: %v", err)
	}
	if waves[0].Targets[0].ID != "a" || waves[1].Targets[len(waves[1].Targets)-1].ID != "d" {
		t.Fatalf("端点顺序被改变: %+v / %+v", waves[0].Targets, waves[1].Targets)
	}
}
