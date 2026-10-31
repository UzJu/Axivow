// Package adapter 定义与具体 AI Agent 产品无关的接入契约。
package adapter

import "context"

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

type Installation struct {
	ID             string    `json:"id"`
	Product        ProductID `json:"product"`
	ProductVersion string    `json:"product_version,omitempty"`
	Surface        Surface   `json:"surface,omitempty"`
	InstallPath    string    `json:"install_path,omitempty"`
}

type CapabilityState string

const (
	CapabilitySupported   CapabilityState = "supported"
	CapabilityUnsupported CapabilityState = "unsupported"
	CapabilityUnknown     CapabilityState = "unknown"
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
	ID                  string         `json:"id"`
	Product             ProductID      `json:"product"`
	ProductVersion      string         `json:"product_version,omitempty"`
	AdapterVersion      string         `json:"adapter_version,omitempty"`
	Surface             Surface        `json:"surface,omitempty"`
	NativeEventName     string         `json:"native_event_name"`
	NativeSchemaVersion string         `json:"native_schema_version,omitempty"`
	NativeSessionID     string         `json:"native_session_id,omitempty"`
	NativeAgentID       string         `json:"native_agent_id,omitempty"`
	NativeToolID        string         `json:"native_tool_id,omitempty"`
	Fields              map[string]any `json:"fields,omitempty"`
	Raw                 []byte         `json:"raw,omitempty"`
}

// Adapter 是产品 adapter 的基础描述。发现、能力探测、事件标准化和运行时控制
// 按产品实际支持的能力实现为可选接口，避免假定所有 Agent 都有相同 Hook。
type Adapter interface {
	Descriptor() Descriptor
}

type Discoverer interface {
	Discover(context.Context) ([]Installation, error)
}

type CapabilityProvider interface {
	Capabilities(context.Context, Installation) ([]Capability, error)
}

type EventNormalizer interface {
	Normalize(context.Context, Installation, []byte) (RuntimeEvent, error)
}
