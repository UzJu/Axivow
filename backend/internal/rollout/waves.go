package rollout

import (
	"errors"
	"fmt"
	"math"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// MaxRolloutWaves bounds the configured wave count per plan.
const MaxRolloutWaves = 20

// ErrInvalidWaves marks an invalid wave specification.
var ErrInvalidWaves = errors.New("rollout: invalid wave plan")

// WaveSpec is one configured wave; Percent is 0..100 of the snapshot size.
type WaveSpec struct {
	Percent float64 `json:"percent"`
}

// PlannedWave is a computed wave over the ordered endpoint snapshot.
type PlannedWave struct {
	Seq     int
	Percent float64
	Targets []inventory.Endpoint
}

// ValidateWaveSpecs checks count, per-wave percentage and the 100% budget.
func ValidateWaveSpecs(specs []WaveSpec) error {
	if len(specs) == 0 || len(specs) > MaxRolloutWaves {
		return fmt.Errorf("%w: 波次数量必须在 1..%d", ErrInvalidWaves, MaxRolloutWaves)
	}
	total := 0.0
	for _, spec := range specs {
		if spec.Percent <= 0 || spec.Percent > 100 {
			return fmt.Errorf("%w: 每波比例必须在 (0,100]，得到 %v", ErrInvalidWaves, spec.Percent)
		}
		total += spec.Percent
	}
	if total > 100+1e-9 {
		return fmt.Errorf("%w: 波次比例总和不能超过 100，得到 %v", ErrInvalidWaves, total)
	}
	return nil
}

// ComputeWaves partitions the ordered endpoint snapshot into waves. Boundaries
// use cumulative rounding; the last wave takes the remainder, so the plan is
// deterministic and every endpoint belongs to exactly one wave.
func ComputeWaves(endpoints []inventory.Endpoint, specs []WaveSpec) ([]PlannedWave, error) {
	if err := ValidateWaveSpecs(specs); err != nil {
		return nil, err
	}
	out := make([]PlannedWave, len(specs))
	prev := 0
	n := len(endpoints)
	cumulative := 0.0
	for i, spec := range specs {
		cumulative += spec.Percent
		cut := n
		if i < len(specs)-1 {
			cut = int(math.Round(float64(n) * cumulative / 100))
			if cut < prev {
				cut = prev
			}
			if cut > n {
				cut = n
			}
		}
		targets := make([]inventory.Endpoint, cut-prev)
		copy(targets, endpoints[prev:cut])
		out[i] = PlannedWave{Seq: i + 1, Percent: spec.Percent, Targets: targets}
		prev = cut
	}
	return out, nil
}
