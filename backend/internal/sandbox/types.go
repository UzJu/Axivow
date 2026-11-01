package sandbox

import "context"

type Observation struct {
	Status       string `json:"status"`
	Activated    bool   `json:"activated"`
	ContentHash  string `json:"content_hash"`
	Image        string `json:"image"`
	EvidenceHash string `json:"evidence_hash,omitempty"`
	ExitCode     int    `json:"exit_code"`
	Reason       string `json:"reason,omitempty"`
}
type Evaluator interface {
	Evaluate(context.Context, string, string, []byte) (Observation, error)
}
