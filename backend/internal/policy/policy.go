// Package policy 负责平台策略的版本、验证、发布与下发状态。
package policy

import (
	"context"
	"errors"
	"time"
)

// ErrNotFound is returned when a policy or revision does not exist in scope.
var ErrNotFound = errors.New("policy: not found")

// Mode is the policy enforcement mode.
type Mode string

const (
	ModeObserve Mode = "observe"
	ModeBlock   Mode = "block"
)

// Status is the lifecycle state of a policy or revision.
type Status string

const (
	StatusDraft            Status = "draft"
	StatusValidated        Status = "validated"
	StatusObservePublished Status = "observe_published"
	StatusBlockPublished   Status = "block_published"
	StatusSuperseded       Status = "superseded"
	StatusRolledBack       Status = "rolled_back"
)

// 策略分类。默认运行策略保持 category=runtime，敏感数据防护策略使用
// category=sensitive_data，二者都由策略版本与发布流程管理。
const (
	CategoryRuntime       = "runtime"
	CategorySensitiveData = "sensitive_data"
)

// Policy is a platform-owned versioned Observe/Block configuration.
type Policy struct {
	ID              string    `json:"id"`
	OrganizationID  string    `json:"-"`
	Name            string    `json:"name"`
	Category        string    `json:"category"`
	Mode            Mode      `json:"mode"`
	Status          Status    `json:"status"`
	CurrentRevision int       `json:"current_revision"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

// Revision is an immutable revision of a policy, stored as canonical YAML.
type Revision struct {
	ID             string    `json:"id"`
	OrganizationID string    `json:"-"`
	PolicyID       string    `json:"policy_id"`
	Revision       int       `json:"revision"`
	PolicyYAML     string    `json:"policy_yaml"`
	Hash           string    `json:"hash"`
	Status         Status    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

// Store is the persistence port for policy lifecycle.
type Store interface {
	ListPolicies(ctx context.Context, orgID, cursor string, limit int) ([]Policy, string, error)
	GetPolicy(ctx context.Context, orgID, policyID string) (Policy, error)
	// GetPolicyByCategory returns the first policy with the given category in
	// the organization, or ErrNotFound when none exists.
	GetPolicyByCategory(ctx context.Context, orgID, category string) (Policy, error)
	CreatePolicy(ctx context.Context, orgID, name, category string) (Policy, error)
	UpsertRevision(ctx context.Context, orgID, policyID string, revision int, yamlText, hash string) (Revision, error)
	GetRevision(ctx context.Context, orgID, policyID string, revision int) (Revision, error)
	// PublishedRevision returns the latest published revision of one policy.
	// ok is false when the policy has never been published. The console uses
	// it to show the version agents currently receive and to diff a draft
	// against that published document.
	PublishedRevision(ctx context.Context, orgID, policyID string) (Revision, bool, error)
	PublishRevision(ctx context.Context, orgID, policyID string, revision int, mode Mode) (Policy, error)
	Rollback(ctx context.Context, orgID, policyID string, toRevision int) (Revision, error)
	// PublishedPolicy returns the most recently published policy revision for
	// the organization, used for agent distribution. It is kept for
	// compatibility; new agent distribution uses PublishedPolicyBundle.
	PublishedPolicy(ctx context.Context, orgID string) (yamlText, version string, ok bool, err error)
	// PublishedPolicyBundle returns a RuntimePolicyBundle YAML whose runtime
	// and sensitive sections come from the latest published revision of the
	// runtime and sensitive_data categories respectively. A category without a
	// published revision contributes its default section. The bundle version
	// changes when either category publishes. ok is false only when neither
	// category has a published revision.
	PublishedPolicyBundle(ctx context.Context, orgID string) (yamlText, version string, ok bool, err error)
	// PublishedPolicyBundleVariant additionally selects whether the egress
	// section is rendered. Installations that do not report the egress policy
	// capability must receive the variant without it: old agents reject a
	// bundle that contains an unknown field.
	PublishedPolicyBundleVariant(ctx context.Context, orgID string, includeEgress bool) (yamlText, version string, ok bool, err error)
}
