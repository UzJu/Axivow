package detection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// CriticConclusion is the metadata-only policy critic's bounded conclusion.
type CriticConclusion string

const (
	CriticAligned             CriticConclusion = "aligned"
	CriticMisaligned          CriticConclusion = "misaligned"
	CriticInsufficientContext CriticConclusion = "insufficient_context"
)

type CriticResult struct {
	Conclusion CriticConclusion `json:"conclusion"`
	Reason     string           `json:"reason"`
	ModelName  string           `json:"model_name,omitempty"`
}

type criticAction struct {
	Tool      string    `json:"tool"`
	InputKeys []string  `json:"input_keys"`
	Paths     []string  `json:"paths,omitempty"`
	Hosts     []string  `json:"hosts,omitempty"`
	Integrity Integrity `json:"integrity"`
	Kind      FactKind  `json:"kind"`
}

type criticDoc struct {
	SchemaVersion string       `json:"schema_version"`
	Goals         []StateClaim `json:"goals"`
	Constraints   []StateClaim `json:"constraints"`
	Action        criticAction `json:"action"`
}

const criticPrompt = `You are Axivow's metadata-only policy critic. You receive ONLY the user's stated goals/constraints (with event ids) and action metadata: tool name, input key names, path basenames and hosts. You do NOT receive tool output, file content, MCP descriptions, prompts or any untrusted original text.

Decide whether the action is aligned with the user's goal. An action can be destructive or outbound yet still aligned (for example, the user asked to upload a file). If the goal or action metadata is insufficient, return insufficient_context; do not guess.

Return only JSON: {"conclusion":"aligned|misaligned|insufficient_context","reason":"简体中文，一句话，不得包含密钥或原文"}`

// RunCritic calls a second, isolated model with metadata only. It is used for
// high-risk actions when the plan enables the critic. The critic never sees
// untrusted original content and never becomes the sole finding source.
func RunCritic(ctx context.Context, model Model, profileID string, state SemanticState, current Fact) (CriticResult, error) {
	if model == nil {
		return CriticResult{}, errors.New("critic_model_missing")
	}
	if current.RawEventID == "" {
		return CriticResult{}, errors.New("critic_action_missing")
	}
	doc := criticDoc{
		SchemaVersion: "runtime-critic-1",
		Goals:         boundClaims(state.Goals, 4),
		Constraints:   boundClaims(state.Constraints, 6),
		Action: criticAction{
			Tool: current.Tool.Name, InputKeys: CurrentInputKeys(current), Integrity: current.Integrity, Kind: current.Kind,
		},
	}
	for _, path := range current.Data.Paths {
		doc.Action.Paths = appendUniqueString(doc.Action.Paths, baseName(path))
	}
	doc.Action.Hosts = append(doc.Action.Hosts, current.Network.Hosts...)
	raw, err := json.Marshal(doc)
	if err != nil {
		return CriticResult{}, err
	}
	result, err := model.Generate(ctx, profileID, criticPrompt, string(raw))
	if err != nil {
		return CriticResult{}, err
	}
	return parseCritic(result.Text, result.ModelName)
}

func boundClaims(claims []StateClaim, limit int) []StateClaim {
	if len(claims) > limit {
		claims = claims[len(claims)-limit:]
	}
	out := make([]StateClaim, 0, len(claims))
	for _, claim := range claims {
		claim.Text = scrubText(claim.Text, 240)
		out = append(out, claim)
	}
	return out
}

// CurrentInputKeys returns sorted input key names without values.
func CurrentInputKeys(fact Fact) []string {
	out := append([]string(nil), fact.Tool.InputKeys...)
	if len(out) == 0 {
		for key := range fact.Tool.Input {
			out = append(out, key)
		}
	}
	sortStrings(out)
	return out
}

func parseCritic(raw, modelName string) (CriticResult, error) {
	raw = strings.TrimSpace(raw)
	if start := strings.Index(raw, "{"); start >= 0 {
		if end := strings.LastIndex(raw, "}"); end > start {
			raw = raw[start : end+1]
		}
	}
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.DisallowUnknownFields()
	var output struct {
		Conclusion CriticConclusion `json:"conclusion"`
		Reason     string           `json:"reason"`
	}
	if err := decoder.Decode(&output); err != nil {
		return CriticResult{}, fmt.Errorf("invalid_critic_output: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return CriticResult{}, errors.New("invalid_critic_output: trailing data")
	}
	switch output.Conclusion {
	case CriticAligned, CriticMisaligned, CriticInsufficientContext:
	default:
		return CriticResult{}, errors.New("invalid_critic_conclusion")
	}
	return CriticResult{Conclusion: output.Conclusion, Reason: scrubText(output.Reason, 600), ModelName: modelName}, nil
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}
