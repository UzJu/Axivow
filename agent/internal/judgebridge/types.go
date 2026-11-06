// Package judgebridge exposes the daemon's authenticated judgment client to
// the per-user helper over loopback HTTP. The helper never holds a Backend
// credential; the daemon owns the gRPC connection and the model request.
package judgebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// State is the loopback endpoint and per-user capability written by the daemon.
type State struct {
	URL        string `json:"url"`
	Capability string `json:"capability"`
}

// StatePath returns the per-user bridge state file.
func StatePath(home string) string {
	return filepath.Join(home, ".axivow", "judge-bridge.json")
}

// LoadState reads and validates a bridge state file.
func LoadState(path string) (State, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return State{}, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return State{}, err
	}
	if err := ValidateState(s); err != nil {
		return State{}, err
	}
	return s, nil
}

// SaveState writes the state atomically with 0600 permissions.
func SaveState(path string, s State) error {
	if err := ValidateState(s); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".judge-bridge-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// ValidateState rejects non-loopback URLs and empty capabilities.
func ValidateState(s State) error {
	if strings.TrimSpace(s.Capability) == "" {
		return errors.New("judge bridge capability 为空")
	}
	if s.URL == "" {
		return nil
	}
	if !strings.HasPrefix(s.URL, "http://127.0.0.1:") && !strings.HasPrefix(s.URL, "http://[::1]:") {
		return fmt.Errorf("judge bridge URL 必须是 loopback: %q", s.URL)
	}
	return nil
}

// NewCapability returns a 32-byte random hex capability.
func NewCapability() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// Event is the bounded event shape sent from the helper to the daemon.
type Event struct {
	EventID             string         `json:"event_id"`
	Sequence            uint64         `json:"sequence"`
	AgentProduct        string         `json:"agent_product"`
	ProductVersion      string         `json:"product_version,omitempty"`
	AdapterVersion      string         `json:"adapter_version,omitempty"`
	Surface             string         `json:"surface,omitempty"`
	NativeEventName     string         `json:"native_event_name"`
	NativeSchemaVersion string         `json:"native_schema_version,omitempty"`
	NativeSessionID     string         `json:"native_session_id,omitempty"`
	NativeAgentID       string         `json:"native_agent_id,omitempty"`
	NativeToolID        string         `json:"native_tool_id,omitempty"`
	OSUserID            string         `json:"os_user_id,omitempty"`
	AgentInstanceID     string         `json:"agent_instance_id,omitempty"`
	Normalized          map[string]any `json:"normalized_fields,omitempty"`
	ObservedAt          time.Time      `json:"observed_at"`
}

// Request is one synchronous judgment request.
type Request struct {
	RequestID      string  `json:"request_id"`
	PolicyVersion  string  `json:"policy_version,omitempty"`
	RuleID         string  `json:"rule_id,omitempty"`
	ControlPoint   string  `json:"control_point,omitempty"`
	CurrentEventID string  `json:"current_event_id"`
	Events         []Event `json:"events"`
	DeadlineMS     int     `json:"deadline_ms,omitempty"`
}

// Response is the bounded model conclusion returned to the helper.
type Response struct {
	Verdict           string   `json:"verdict"`
	RiskScore         int      `json:"risk_score"`
	Confidence        float64  `json:"confidence"`
	Categories        []string `json:"categories,omitempty"`
	Rationale         string   `json:"rationale,omitempty"`
	RecommendedAction string   `json:"recommended_action,omitempty"`
	ErrorCode         string   `json:"error_code,omitempty"`
	LatencyMS         int64    `json:"latency_ms,omitempty"`
	ModelProfile      string   `json:"model_profile,omitempty"`
	PromptVersion     string   `json:"prompt_version,omitempty"`
	// AlertID is the AI alert created by this synchronous judgment. The helper
	// echoes it on the policy-decision event so the backend can record the
	// endpoint's actual execution result on the same alert.
	JudgmentID       string `json:"judgment_id,omitempty"`
	AlertID          string `json:"alert_id,omitempty"`
	EffectiveAction  string `json:"effective_action,omitempty"`
	Enforceable      bool   `json:"enforceable"`
	Shadow           bool   `json:"shadow"`
	SemanticsVersion string `json:"semantics_version,omitempty"`
}

// Judge sends one request to the local daemon bridge.
func Judge(ctx context.Context, statePath string, req Request, timeout time.Duration) (Response, error) {
	state, err := LoadState(statePath)
	if err != nil {
		return Response{}, err
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return post(ctx, state, req, timeout)
}

// AuthorizeRequest is one synchronous pre-execution tool/data authorization
// request. The helper never sends tool parameter text: ParamsHash binds the
// canonical parameters and ResourceJSON carries only resource identifiers.
type AuthorizeRequest struct {
	Product         string `json:"product"`
	NativeSessionID string `json:"native_session_id,omitempty"`
	ToolName        string `json:"tool_name"`
	Action          string `json:"action"`
	ParamsHash      string `json:"params_hash,omitempty"`
	ResourceJSON    string `json:"resource_json,omitempty"`
}

// AuthorizeResponse is the authorization decision returned by the daemon.
// Effect is allow | deny | require_approval. An empty or unknown effect must
// be treated as a failure by the caller, never as allow. ApprovalRequestID is
// set only for require_approval when the Control Plane created or reused a
// real pending approval request; without it the helper must deny.
type AuthorizeResponse struct {
	Effect            string `json:"effect"`
	ReasonCode        string `json:"reason_code,omitempty"`
	GrantID           string `json:"grant_id,omitempty"`
	ConstraintsJSON   string `json:"constraints_json,omitempty"`
	ApprovalRequestID string `json:"approval_request_id,omitempty"`
}

// Authorize sends one authorization request to the local daemon bridge.
func Authorize(ctx context.Context, statePath string, req AuthorizeRequest, timeout time.Duration) (AuthorizeResponse, error) {
	state, err := LoadState(statePath)
	if err != nil {
		return AuthorizeResponse{}, err
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	return postAuthorize(ctx, state, req, timeout)
}
