package detection

import (
	"fmt"
	"testing"
)

// flowFacts builds N sensitive sources followed by N risky sinks. No pair
// matches unless a shared ContentDigest is planted.
func flowFacts(n int) []Fact {
	facts := make([]Fact, 0, 2*n)
	for i := 0; i < n; i++ {
		facts = append(facts, Fact{
			ID:   fmt.Sprintf("src-%d", i),
			Kind: FactFile,
			Data: DataFact{Paths: []string{fmt.Sprintf("/home/user%d/.ssh/id_aaa%d", i, i)}},
		})
	}
	for i := 0; i < n; i++ {
		facts = append(facts, Fact{
			ID:      fmt.Sprintf("sink-%d", i),
			Kind:    FactNetwork,
			Network: NetworkFact{Hosts: []string{fmt.Sprintf("zzz%d.example", i)}, Direction: "egress"},
		})
	}
	return facts
}

// TestFlowPairCapBoundsQuadraticWork places the only matching pair at the very
// end of the source×sink order. With the pair cap it is never evaluated, so no
// signal escapes; without the cap the same input would report one.
func TestFlowPairCapBoundsQuadraticWork(t *testing.T) {
	facts := flowFacts(65)
	last := len(facts) - 1
	facts[64].Data.ContentDigest = "sha256:shared"
	facts[last].Data.ContentDigest = "sha256:shared"
	signals := ComputeFlows(facts, FlowOptions{EnableSemantic: false, EnableCounterfactual: false, MinScore: 0.35, MaxSignals: 32})
	if len(signals) != 0 {
		t.Fatalf("pair beyond the cap must not be evaluated: %+v", signals)
	}
}

// A matching pair inside the cap still produces exactly the same signal.
func TestFlowPairWithinCapKeepsSignal(t *testing.T) {
	facts := flowFacts(65)
	facts[0].Data.ContentDigest = "sha256:shared"
	facts[65].Data.ContentDigest = "sha256:shared" // first sink
	signals := ComputeFlows(facts, FlowOptions{EnableSemantic: false, EnableCounterfactual: false, MinScore: 0.35, MaxSignals: 32})
	if len(signals) != 1 || signals[0].Level != FlowL0 || signals[0].Score != 1 {
		t.Fatalf("expected one L0 signal, got %+v", signals)
	}
}
