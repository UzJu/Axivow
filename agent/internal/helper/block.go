package helper

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 持久阻断状态检查。
//
// Kill Switch 终止 session/agent 后，daemon 把阻断记录原子发布到策略缓存
// 目录（blocked-targets.json）；helper 在执行 session risk 与模型研判之前读取
// 它，命中则直接返回产品原生 deny，不依赖 Backend 在线。
//
// 文件缺失表示“没有阻断”；文件不可读或损坏必须 fail-closed：拒绝本次同步
// Hook 并记录覆盖缺口，绝不把“无法确认”当作“未阻断”。

const (
	// persistentBlockFileName is the helper-visible projection written by the
	// daemon next to the shared policy cache.
	persistentBlockFileName = "blocked-targets.json"
	// persistentBlockMarker is the stable reason marker clients/operators see.
	persistentBlockMarker = "persistent_block"
	// persistentBlockGapState marks an unreadable/corrupt block state. The
	// request is denied, so this gap explains why blocking was unconditional.
	persistentBlockGapState = "persistent_block_state_unavailable"
	// persistentBlockGapShape marks a hit whose product-native deny shape could
	// not be built; a generic deny is returned instead.
	persistentBlockGapShape = "persistent_block_deny_shape_unavailable"
)

// helperBlockRecord mirrors the daemon's persistentBlockRecord. The helper is a
// separate binary surface; unknown fields are ignored by encoding/json.
type helperBlockRecord struct {
	Product         string    `json:"product,omitempty"`
	TargetType      string    `json:"target_type"`
	SessionID       string    `json:"session_id,omitempty"`
	AgentInstanceID string    `json:"agent_instance_id,omitempty"`
	Reason          string    `json:"reason"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	SourceActionID  string    `json:"source_action_id"`
}

type helperBlockFile struct {
	Version   int                 `json:"version"`
	UpdatedAt time.Time           `json:"updated_at"`
	Blocks    []helperBlockRecord `json:"blocks"`
}

// persistentBlockStatePath resolves the helper-visible block file. It lives
// next to the shared policy cache the daemon already writes for hooks. An empty
// policy path means this helper has no shared state directory, so no block
// check is possible; callers treat that as unconfigured, not as a block.
func persistentBlockStatePath(opts Options) string {
	policyPath := strings.TrimSpace(opts.PolicyPath)
	if policyPath == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(policyPath), persistentBlockFileName)
}

// persistentBlockDecision returns native deny bytes when the current sync hook
// targets a persistently blocked session or agent instance. A missing state
// file yields nil. An unreadable or corrupt file follows D1=C: observe/offline/
// no-explicit-fail_closed allow with a coverage gap; only explicit fail_closed
// denies. A real block record always denies.
func persistentBlockDecision(opts Options, product adapter.ProductID, envelope Envelope, instanceID string, policy runtime.PolicyBundle) []byte {
	path := persistentBlockStatePath(opts)
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		recordPersistentBlockGap(opts, product, instanceID, persistentBlockGapState,
			"持久阻断状态不可读，未确认是否有阻断")
		if persistentStateFailureDenies(opts, product, envelope, policy) {
			return persistentBlockDeny(opts, product, envelope, instanceID, "state unavailable (fail closed)")
		}
		return nil
	}
	var file helperBlockFile
	if err := json.Unmarshal(data, &file); err != nil {
		recordPersistentBlockGap(opts, product, instanceID, persistentBlockGapState,
			"持久阻断状态损坏，未确认是否有阻断")
		if persistentStateFailureDenies(opts, product, envelope, policy) {
			return persistentBlockDeny(opts, product, envelope, instanceID, "state corrupt (fail closed)")
		}
		return nil
	}
	now := time.Now()
	for _, rec := range file.Blocks {
		if !rec.ExpiresAt.IsZero() && !rec.ExpiresAt.After(now) {
			continue
		}
		if !persistentBlockMatches(rec, product, envelope, instanceID) {
			continue
		}
		if !runtime.IsSynchronousEvent(string(product), envelope.EventName) {
			// Observe events have no action to stop. Returning a deny here would
			// claim a block the client cannot execute; record the gap instead.
			recordPersistentBlockGap(opts, product, instanceID, persistentBlockGapShape,
				"持久阻断命中观察事件，该事件不支持同步阻断，未输出决策")
			return nil
		}
		reason := strings.TrimSpace(rec.Reason)
		if !strings.Contains(reason, persistentBlockMarker) {
			reason = persistentBlockMarker + ": " + reason
		}
		if reason == persistentBlockMarker+": " {
			reason = persistentBlockMarker
		}
		return persistentBlockDeny(opts, product, envelope, instanceID, reason)
	}
	return nil
}

// persistentStateFailureDenies applies the D1=C matrix to an unreadable or
// corrupt block projection: only enforce + explicit fail_closed on a verified
// synchronous control point may deny.
func persistentStateFailureDenies(opts Options, product adapter.ProductID, envelope Envelope, policy runtime.PolicyBundle) bool {
	if !runtime.IsSynchronousEvent(string(product), envelope.EventName) {
		return false
	}
	if PolicyObserve(policy) || opts.Offline {
		return false
	}
	return explicitFailClosed(opts, product)
}

// persistentBlockMatches reports whether one record applies to this request.
// A record product narrows the block; an empty record product is a wildcard for
// the recorded target. Session blocks match the native session id, agent blocks
// match the adapter instance id of the user's home.
func persistentBlockMatches(rec helperBlockRecord, product adapter.ProductID, envelope Envelope, instanceID string) bool {
	recProduct := strings.ToLower(strings.TrimSpace(rec.Product))
	requestProduct := strings.ToLower(strings.TrimSpace(string(product)))
	if recProduct != "" && requestProduct != "" && recProduct != requestProduct {
		return false
	}
	switch rec.TargetType {
	case "session":
		return rec.SessionID != "" && envelope.SessionID != "" && rec.SessionID == envelope.SessionID
	case "agent":
		return rec.AgentInstanceID != "" && instanceID != "" && rec.AgentInstanceID == instanceID
	default:
		return false
	}
}

// persistentBlockDeny builds the product-native deny. The reason always carries
// the persistent_block marker. When the product cannot express the current
// event, a shape gap is recorded and no generic deny is invented.
func persistentBlockDeny(opts Options, product adapter.ProductID, envelope Envelope, instanceID, reason string) []byte {
	reason = strings.TrimSpace(reason)
	if !strings.Contains(reason, persistentBlockMarker) {
		reason = persistentBlockMarker + ": " + reason
	}
	if deny := judgeDenyFor(product, envelope.EventName, reason); len(deny) > 0 {
		return deny
	}
	recordPersistentBlockGap(opts, product, instanceID, persistentBlockGapShape,
		"持久阻断命中，但该事件没有可用的原生拒绝形状，未输出决策")
	return nil
}

// recordPersistentBlockGap records a coverage gap without event content. It is
// best effort: a failed spool write must not turn a deny into an allow.
func recordPersistentBlockGap(opts Options, product adapter.ProductID, instanceID, reason, detail string) {
	if opts.SpoolPath == "" || reason == "" {
		return
	}
	recordDegradedGap(opts, product, "", "", instanceID, reason, detail)
}

// checkPersistentBlockStateAtStartup verifies the block projection is readable
// and well-formed when the helper starts. A damaged file is recorded as a
// coverage gap immediately instead of only on the first blocked request.
func checkPersistentBlockStateAtStartup(opts Options) {
	path := persistentBlockStatePath(opts)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		recordPersistentBlockGap(opts, "", "", persistentBlockGapState,
			"启动检查：持久阻断状态不可读，同步动作将按 fail-closed 拒绝")
		return
	}
	var file helperBlockFile
	if err := json.Unmarshal(data, &file); err != nil {
		recordPersistentBlockGap(opts, "", "", persistentBlockGapState,
			"启动检查：持久阻断状态损坏，同步动作将按 fail-closed 拒绝")
	}
}
