// Package adapter 定义与具体 AI Agent 产品无关的数据契约（产品描述、能力状态、
// 标准化事件）。生命周期与 Hook 处理的流程契约由 internal/integration 定义，
// 本包不再重复声明第二套 adapter 接口。
package adapter

type ProductID string

type Lifecycle string

const (
	LifecycleScaffold Lifecycle = "scaffold"
	LifecyclePreview  Lifecycle = "preview"
	LifecycleActive   Lifecycle = "active"
)

type Descriptor struct {
	ID          ProductID `json:"id"`
	DisplayName string    `json:"display_name"`
	Lifecycle   Lifecycle `json:"lifecycle"`
	Version     string    `json:"adapter_version"`
}

type Surface string

type CapabilityState string

const (
	CapabilitySupported   CapabilityState = "supported"
	CapabilityUnsupported CapabilityState = "unsupported"
	CapabilityUnknown     CapabilityState = "unknown"
	// CapabilityPendingReview 表示原生能力存在但尚无验证结论：例如 Cursor
	// hook:runtime 在收到首个 hook 事件前保持该状态（契约 §1）。
	CapabilityPendingReview CapabilityState = "pending_review"
)

type Capability struct {
	Name           string          `json:"name"`
	State          CapabilityState `json:"state"`
	Actions        []string        `json:"actions,omitempty"`
	Reason         string          `json:"reason,omitempty"`
	NativeSince    string          `json:"native_since,omitempty"`
	ProductVersion string          `json:"product_version,omitempty"`
	Surface        string          `json:"surface,omitempty"`
}

type RuntimeEvent struct {
	ID                  string    `json:"id"`
	Product             ProductID `json:"product"`
	ProductVersion      string    `json:"product_version,omitempty"`
	AdapterVersion      string    `json:"adapter_version,omitempty"`
	Surface             Surface   `json:"surface,omitempty"`
	NativeEventName     string    `json:"native_event_name"`
	NativeSchemaVersion string    `json:"native_schema_version,omitempty"`
	NativeSessionID     string    `json:"native_session_id,omitempty"`
	// SessionRunID 是适配器显式上报的 run 身份；由插件在入队前生成，
	// 不能由通用回退逻辑覆盖。
	SessionRunID string `json:"session_run_id,omitempty"`
	// SessionSource is "native" when the product supplied the session id and
	// "synthetic" when the adapter derived one.
	SessionSource string         `json:"session_id_source,omitempty"`
	NativeAgentID string         `json:"native_agent_id,omitempty"`
	NativeToolID  string         `json:"native_tool_id,omitempty"`
	Fields        map[string]any `json:"fields,omitempty"`
	Raw           []byte         `json:"raw,omitempty"`
}
