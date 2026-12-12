package assessment

import (
	"context"
	"time"
)

type RiskCounts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
}

// RiskFacet summarizes one risk category in a task so the console can show
// what was found, not just how many.
type RiskFacet struct {
	Category string   `json:"category"`
	Severity Severity `json:"severity"`
	Count    int      `json:"count"`
}
type Task struct {
	Run
	AssetID     string     `json:"asset_id"`
	AssetName   string     `json:"asset_name"`
	Version     string     `json:"version"`
	ContentHash string     `json:"content_hash"`
	Risks       RiskCounts `json:"risks"`
	// Source describes where the assessed version was observed. A version can
	// exist on several endpoints; the latest observation is returned together
	// with the number of distinct endpoints so the console never implies the
	// skill only exists on the displayed host.
	EndpointID         string           `json:"endpoint_id"`
	EndpointHostname   string           `json:"endpoint_hostname"`
	EndpointOS         string           `json:"endpoint_os"`
	EndpointStatus     string           `json:"endpoint_status"`
	EndpointLastSeenAt *time.Time       `json:"endpoint_last_seen_at"`
	AgentProduct       string           `json:"agent_product"`
	SourcePath         string           `json:"source_path"`
	ObservationCount   int              `json:"observation_count"`
	TopRisks           []RiskFacet      `json:"top_risks"`
	Disposition        *TaskDisposition `json:"disposition,omitempty"`
}

// TaskDisposition is the latest Skill-level response action on the same endpoint.
type TaskDisposition struct {
	ActionID  string     `json:"action_id"`
	Type      string     `json:"type"`
	Status    string     `json:"status"`
	CreatedAt *time.Time `json:"created_at"`
}
type TaskFilter struct {
	Query, State, Mode, Risk string
	Days, Limit, Offset      int
}
type TaskPage struct {
	Items []Task `json:"items"`
	Total int    `json:"total"`
}
type TaskStore interface {
	ListSkillTasks(context.Context, string, TaskFilter) (TaskPage, error)
	GetSkillTask(context.Context, string, string) (Task, error)
	ListTaskDispositions(context.Context, string, string, int, int) (DispositionPage, error)
}
type DispositionPage struct {
	Items []Disposition `json:"items"`
	Total int           `json:"total"`
}

type Disposition struct {
	ID            string    `json:"id"`
	FindingID     string    `json:"finding_id"`
	Category      string    `json:"category"`
	PreviousState string    `json:"previous_state"`
	State         string    `json:"state"`
	ActorName     string    `json:"actor_name"`
	AssigneeName  string    `json:"assignee_name"`
	Comment       string    `json:"comment"`
	CreatedAt     time.Time `json:"created_at"`
}
