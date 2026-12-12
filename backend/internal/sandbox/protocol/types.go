package protocol

import "time"

type SandboxType string

const (
	SandboxTask       SandboxType = "task"
	SandboxSession    SandboxType = "session"
	SandboxPersistent SandboxType = "persistent"
)

type SandboxState string

const (
	StateRequested  SandboxState = "requested"
	StateScheduled  SandboxState = "scheduled"
	StateCreating   SandboxState = "creating"
	StateRunning    SandboxState = "running"
	StateCompleted  SandboxState = "completed"
	StateFailed     SandboxState = "failed"
	StateTimedOut   SandboxState = "timed_out"
	StateCancelled  SandboxState = "cancelled"
	StateDestroying SandboxState = "destroying"
	StateDestroyed  SandboxState = "destroyed"
	StateDegraded   SandboxState = "degraded"
	StateStopped    SandboxState = "stopped"
)

type ResourceSpec struct {
	Profile        string `json:"profile"`
	CPUMilli       int64  `json:"cpu_milli"`
	MemoryMB       int64  `json:"memory_mb"`
	PIDs           int    `json:"pids"`
	DiskMB         int64  `json:"disk_mb"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

type Owner struct {
	UserID    string `json:"user_id"`
	AgentID   string `json:"agent_id"`
	SessionID string `json:"session_id"`
}

type CreateSandboxRequest struct {
	OrganizationID string            `json:"organization_id"`
	Type           SandboxType       `json:"type"`
	Runtime        string            `json:"runtime,omitempty"` // runc（默认）| kata
	ImageRef       string            `json:"image_ref"`
	ImageDigest    string            `json:"image_digest"`
	Resources      ResourceSpec      `json:"resources"`
	NetworkPolicy  string            `json:"network_policy_id"`
	EgressRules    []EgressRule      `json:"egress_rules,omitempty"`
	TTLSeconds     int               `json:"ttl_seconds"`
	Owner          Owner             `json:"owner"`
	WorkspaceMB    int64             `json:"workspace_mb,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	IdempotencyKey string            `json:"-"`
}

func (r CreateSandboxRequest) EffectiveRuntime() string {
	if r.Runtime == "" {
		return "runc"
	}
	return r.Runtime
}

type Sandbox struct {
	ID             string            `json:"id"`
	OrganizationID string            `json:"organization_id"`
	Type           SandboxType       `json:"type"`
	State          SandboxState      `json:"state"`
	Runtime        string            `json:"runtime"`
	WorkerID       string            `json:"worker_id"`
	ImageRef       string            `json:"image_ref"`
	ImageDigest    string            `json:"image_digest"`
	GuestKernel    string            `json:"guest_kernel"`
	FailureReason  string            `json:"failure_reason"`
	Resources      ResourceSpec      `json:"resources"`
	NetworkPolicy  string            `json:"network_policy_id"`
	Owner          Owner             `json:"owner"`
	WorkspaceMB    int64             `json:"workspace_mb"`
	WorkspaceRef   string            `json:"workspace_ref,omitempty"`
	Labels         map[string]string `json:"labels,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
	UpdatedAt      time.Time         `json:"updated_at"`
	StartedAt      *time.Time        `json:"started_at,omitempty"`
	ExpiresAt      *time.Time        `json:"expires_at,omitempty"`
	StoppedAt      *time.Time        `json:"stopped_at,omitempty"`
	LastActivityAt *time.Time        `json:"last_activity_at,omitempty"`
}

type ExecRequest struct {
	Argv           []string `json:"argv"`
	Cwd            string   `json:"cwd"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

type ExecResult struct {
	ExitCode   int    `json:"exit_code"`
	Stdout     string `json:"stdout"`
	Stderr     string `json:"stderr"`
	Truncated  bool   `json:"truncated"`
	DurationMS int64  `json:"duration_ms"`
}

type Execution struct {
	ID             string     `json:"id"`
	OrganizationID string     `json:"organization_id"`
	SandboxID      string     `json:"sandbox_id"`
	ArgvSummary    string     `json:"argv_summary"`
	ExitCode       int        `json:"exit_code"`
	StdoutSummary  string     `json:"stdout_summary"`
	StderrSummary  string     `json:"stderr_summary"`
	Truncated      bool       `json:"truncated"`
	StartedAt      time.Time  `json:"started_at"`
	EndedAt        *time.Time `json:"ended_at,omitempty"`
}

type AssessmentTask struct {
	OrganizationID string `json:"organization_id"`
	TaskID         string `json:"task_id"`
	Attempt        int    `json:"attempt"`
	Runtime        string `json:"runtime,omitempty"`
	ContentHash    string `json:"content_hash"`
	Archive        []byte `json:"archive"`
	ImageRef       string `json:"image_ref"`
	ImageDigest    string `json:"image_digest"`
}

type RuntimeInfo struct {
	Name          string `json:"name"`
	KataVersion   string `json:"kata_version"`
	GuestKernel   string `json:"guest_kernel"`
	DockerVersion string `json:"docker_version"`
	QEMUVersion   string `json:"qemu_version"`
	KVM           bool   `json:"kvm"`
	NestedVirt    bool   `json:"nested_virt"`
	Seccomp       string `json:"seccomp"`
	AppArmor      string `json:"apparmor"`
	Reason        string `json:"reason,omitempty"`
}

type WorkerStatus struct {
	ID              string                 `json:"id"`
	Kind            string                 `json:"kind,omitempty"`
	NodeName        string                 `json:"node_name"`
	Address         string                 `json:"address"`
	State           string                 `json:"state"`
	Runtime         RuntimeInfo            `json:"runtime"`
	Runtimes        map[string]RuntimeInfo `json:"runtimes,omitempty"`
	Capabilities    []string               `json:"capabilities,omitempty"`
	MaxSandboxes    int                    `json:"max_sandboxes"`
	ActiveSandboxes int                    `json:"active_sandboxes"`
	LastHeartbeat   time.Time              `json:"last_heartbeat_at"`
}

type WorkerCreateResult struct {
	ContainerID string      `json:"container_id"`
	Runtime     RuntimeInfo `json:"runtime"`
	GuestKernel string      `json:"guest_kernel,omitempty"`
	Workspace   string      `json:"workspace,omitempty"`
}

type ResourceUsage struct {
	CPUMilli int64 `json:"cpu_milli"`
	MemoryMB int64 `json:"memory_mb"`
	PIDs     int   `json:"pids"`
	DiskMB   int64 `json:"disk_mb"`
}

type SandboxFilter struct {
	Type   SandboxType  `json:"type,omitempty"`
	State  SandboxState `json:"state,omitempty"`
	Worker string       `json:"worker,omitempty"`
	Cursor time.Time    `json:"cursor,omitempty"`
	Limit  int          `json:"limit,omitempty"`
}

type TransitionFields struct {
	WorkerID       string     `json:"worker_id,omitempty"`
	FailureReason  string     `json:"failure_reason,omitempty"`
	GuestKernel    string     `json:"guest_kernel,omitempty"`
	WorkspaceRef   string     `json:"workspace_ref,omitempty"`
	StartedAt      *time.Time `json:"started_at,omitempty"`
	ExpiresAt      *time.Time `json:"expires_at,omitempty"`
	StoppedAt      *time.Time `json:"stopped_at,omitempty"`
	LastActivityAt *time.Time `json:"last_activity_at,omitempty"`
}

type LifecycleEvent struct {
	ID             int64          `json:"id,omitempty"`
	OrganizationID string         `json:"organization_id"`
	SandboxID      string         `json:"sandbox_id"`
	Event          string         `json:"event"`
	Actor          string         `json:"actor"`
	Reason         string         `json:"reason"`
	Detail         map[string]any `json:"detail,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

type FileEntry struct {
	Path    string    `json:"path"`
	Name    string    `json:"name"`
	Type    string    `json:"type"`
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"`
	ModTime time.Time `json:"mod_time"`
}

type FileContent struct {
	Path    string `json:"path"`
	Content []byte `json:"content"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

type NetworkEvent struct {
	ID             int64     `json:"id,omitempty"`
	OrganizationID string    `json:"organization_id"`
	SandboxID      string    `json:"sandbox_id"`
	Direction      string    `json:"direction"`
	Protocol       string    `json:"protocol"`
	Host           string    `json:"host"`
	Port           int       `json:"port"`
	Decision       string    `json:"decision"`
	Reason         string    `json:"reason"`
	ObservedAt     time.Time `json:"observed_at"`
}

// Page 是 keyset 游标分页结果；NextCursor 为空表示没有后续页。
type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

// FilePage 是目录列表的 offset 分页结果；Total 为该目录全部条目数。
type FilePage struct {
	Items []FileEntry `json:"items"`
	Total int         `json:"total"`
}

type EgressPolicy struct {
	ID             string       `json:"id"`
	OrganizationID string       `json:"organization_id"`
	Name           string       `json:"name"`
	Rules          []EgressRule `json:"rules"`
	CreatedAt      time.Time    `json:"created_at"`
	UpdatedAt      time.Time    `json:"updated_at"`
}

type EgressRule struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
	Action   string `json:"action"`
}

// SandboxEgress 是 Egress Gateway 按沙箱 ID 解析出的执行视图。
type SandboxEgress struct {
	SandboxID      string       `json:"sandbox_id"`
	OrganizationID string       `json:"organization_id"`
	PolicyID       string       `json:"policy_id"`
	Rules          []EgressRule `json:"rules"`
}
