package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// 持久阻断状态（Kill Switch 闭环）。
//
// Kill Switch 终止 session/agent 进程后，仅进程退出不能阻止用户立刻重开同名
// 会话继续操作；helper 在同步 Hook 的 session risk 之前检查本文件，命中即以
// 产品原生 deny 拒绝，不依赖 Backend 在线。状态在身份目录以 0600 原子替换
// 持久化，Agent 重启后仍生效，到期（默认 24h）自动清理。
//
// 身份目录属于特权进程；per-user helper（普通用户）通常无法读取 0600 文件。
// 因此同一状态会原子发布一份只读投影到策略缓存目录（与 Helper 已读取的
// session-risk.json 同目录，0644），helper 只读该投影；权威副本始终在身份
// 目录，恢复/卸载只操作权威副本。

const (
	// blockStateFileName is the durable Kill Switch block file name.
	blockStateFileName = "blocked-targets.json"
	// blockStateVersion is the on-disk schema version.
	blockStateVersion = 1
	// blockStateTTLDefault is the default block duration.
	blockStateTTLDefault = 24 * time.Hour
	// blockStateTTLMin/Max bound a configurable TTL.
	blockStateTTLMin = time.Minute
	blockStateTTLMax = 30 * 24 * time.Hour
	// blockStateCapacityDefault is the default maximum number of records.
	blockStateCapacityDefault = 1000
	// blockStateCapacityMax bounds a configurable capacity.
	blockStateCapacityMax = 10000
	// blockStateReasonMaxRunes bounds the stored reason text.
	blockStateReasonMaxRunes = 200

	// blockTargetTypeSession blocks one product-native session id.
	blockTargetTypeSession = "session"
	// blockTargetTypeAgent blocks one product-native agent instance id.
	blockTargetTypeAgent = "agent"
)

// errBlockStateUnconfigured reports that this App has no identity directory, so
// no durable block state can be written. Production configuration always
// requires one; a zero Config (unit tests/offline harness) does not.
var errBlockStateUnconfigured = errors.New("持久阻断状态目录未配置")

// persistentBlockRecord is one durable block entry. It deliberately contains
// only identifiers and a bounded reason: never event content or credentials.
type persistentBlockRecord struct {
	Product         string    `json:"product,omitempty"`
	TargetType      string    `json:"target_type"`
	SessionID       string    `json:"session_id,omitempty"`
	AgentInstanceID string    `json:"agent_instance_id,omitempty"`
	Reason          string    `json:"reason"`
	CreatedAt       time.Time `json:"created_at"`
	ExpiresAt       time.Time `json:"expires_at"`
	SourceActionID  string    `json:"source_action_id"`
}

// blockStateFile is the on-disk document.
type blockStateFile struct {
	Version   int                     `json:"version"`
	UpdatedAt time.Time               `json:"updated_at"`
	Blocks    []persistentBlockRecord `json:"blocks"`
}

// blockStateStore persists block records for one Agent. It is created per
// operation (construction performs no I/O) so configuration changes and tests
// never read a stale path.
type blockStateStore struct {
	// path is the authoritative file in the identity directory (0600).
	path string
	// helperPath is the read-only projection next to the policy cache (0644).
	// Empty means the policy cache path is not configured.
	helperPath string
	ttl        time.Duration
	capacity   int
	now        func() time.Time
	mu         sync.Mutex
}

// newBlockStateStore validates the TTL/capacity bounds and builds a store.
// Zero values select the documented defaults; any other out-of-range value is
// rejected instead of being silently clamped.
func newBlockStateStore(identityDir, helperPath string, ttl time.Duration, capacity int) (*blockStateStore, error) {
	identityDir = strings.TrimSpace(identityDir)
	if identityDir == "" {
		return nil, errBlockStateUnconfigured
	}
	if ttl == 0 {
		ttl = blockStateTTLDefault
	}
	if ttl < blockStateTTLMin || ttl > blockStateTTLMax {
		return nil, fmt.Errorf("持久阻断 TTL 必须在 %s 到 %s 之间，实际 %s",
			blockStateTTLMin, blockStateTTLMax, ttl)
	}
	if capacity == 0 {
		capacity = blockStateCapacityDefault
	}
	if capacity < 1 || capacity > blockStateCapacityMax {
		return nil, fmt.Errorf("持久阻断容量必须在 1 到 %d 之间，实际 %d", blockStateCapacityMax, capacity)
	}
	return &blockStateStore{
		path:       filepath.Join(identityDir, blockStateFileName),
		helperPath: strings.TrimSpace(helperPath),
		ttl:        ttl,
		capacity:   capacity,
		now:        func() time.Time { return time.Now().UTC() },
	}, nil
}

// persistentBlockStore builds the store for this App from its configuration.
func (a *App) persistentBlockStore() (*blockStateStore, error) {
	helperPath := ""
	if policy := strings.TrimSpace(a.config.PolicyCachePath()); policy != "" {
		helperPath = filepath.Join(filepath.Dir(policy), blockStateFileName)
	}
	return newBlockStateStore(a.config.IdentityDirPath(), helperPath, blockStateTTLDefault, blockStateCapacityDefault)
}

// load reads the authoritative file. A missing file is an empty state; any
// other read error or malformed content is returned as an error so callers can
// fail closed instead of treating a damaged block list as "no blocks".
func (s *blockStateStore) load() (blockStateFile, error) {
	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return blockStateFile{Version: blockStateVersion}, nil
		}
		return blockStateFile{}, fmt.Errorf("读取持久阻断状态: %w", err)
	}
	var file blockStateFile
	if err := json.Unmarshal(data, &file); err != nil {
		return blockStateFile{}, fmt.Errorf("解析持久阻断状态: %w", err)
	}
	if file.Version != 0 && file.Version != blockStateVersion {
		return blockStateFile{}, fmt.Errorf("持久阻断状态版本 %d 不受支持", file.Version)
	}
	return file, nil
}

// prune drops expired and unusable records. Records without a session id and
// without an agent instance id can never match a hook and are dropped.
func pruneBlockRecords(records []persistentBlockRecord, now time.Time) (kept []persistentBlockRecord, expired int) {
	kept = make([]persistentBlockRecord, 0, len(records))
	for _, rec := range records {
		if rec.TargetType != blockTargetTypeSession && rec.TargetType != blockTargetTypeAgent {
			expired++
			continue
		}
		if rec.TargetType == blockTargetTypeSession && strings.TrimSpace(rec.SessionID) == "" {
			expired++
			continue
		}
		if rec.TargetType == blockTargetTypeAgent && strings.TrimSpace(rec.AgentInstanceID) == "" {
			expired++
			continue
		}
		if !rec.ExpiresAt.IsZero() && !rec.ExpiresAt.After(now) {
			expired++
			continue
		}
		kept = append(kept, rec)
	}
	return kept, expired
}

// trimCapacity keeps the newest records when the list exceeds capacity.
func trimCapacity(records []persistentBlockRecord, capacity int) []persistentBlockRecord {
	if len(records) <= capacity {
		return records
	}
	sort.SliceStable(records, func(i, j int) bool {
		return records[i].CreatedAt.Before(records[j].CreatedAt)
	})
	return records[len(records)-capacity:]
}

// Record adds or replaces one block entry and persists the state atomically.
// An unreadable or malformed existing file is an error: the store never resets
// a damaged block list, because that would silently lift existing blocks.
func (s *blockStateStore) Record(rec persistentBlockRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	file, err := s.load()
	if err != nil {
		return err
	}
	rec.Reason = truncateRunes(strings.TrimSpace(rec.Reason), blockStateReasonMaxRunes)
	if rec.Reason == "" {
		rec.Reason = "persistent block"
	}
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = now
	}
	if rec.ExpiresAt.IsZero() {
		rec.ExpiresAt = now.Add(s.ttl)
	}
	records, _ := pruneBlockRecords(file.Blocks, now)
	records = upsertBlockRecord(records, rec)
	records = trimCapacity(records, s.capacity)
	file.Version = blockStateVersion
	file.UpdatedAt = now
	file.Blocks = records
	return s.save(file)
}

// upsertBlockRecord replaces an entry with the same target identity so a
// repeated kill refreshes the block instead of growing the list.
func upsertBlockRecord(records []persistentBlockRecord, rec persistentBlockRecord) []persistentBlockRecord {
	for i, existing := range records {
		if existing.TargetType != rec.TargetType {
			continue
		}
		if existing.TargetType == blockTargetTypeSession &&
			existing.SessionID == rec.SessionID && strings.EqualFold(existing.Product, rec.Product) {
			records[i] = rec
			return records
		}
		if existing.TargetType == blockTargetTypeAgent &&
			existing.AgentInstanceID == rec.AgentInstanceID && strings.EqualFold(existing.Product, rec.Product) {
			records[i] = rec
			return records
		}
	}
	return append(records, rec)
}

// blockTargetMatch selects records to clear for a recovery command. A source
// action id is authoritative (the Control Plane persists the original action
// id, not the product-native session id); a target type/id pair clears blocks
// written for the same native target.
type blockTargetMatch struct {
	SourceActionID string
	TargetType     string
	TargetID       string
}

func (m blockTargetMatch) matches(rec persistentBlockRecord) bool {
	if id := strings.TrimSpace(m.SourceActionID); id != "" && rec.SourceActionID == id {
		return true
	}
	targetType := strings.TrimSpace(m.TargetType)
	targetID := strings.TrimSpace(m.TargetID)
	if targetType == "" || targetID == "" {
		return false
	}
	if rec.TargetType != targetType {
		return false
	}
	switch targetType {
	case blockTargetTypeSession:
		return rec.SessionID == targetID
	case blockTargetTypeAgent:
		return rec.AgentInstanceID == targetID
	}
	return false
}

// Clear removes matching records and returns how many were cleared. The file is
// only rewritten when something matched; an unreadable file is an error.
func (s *blockStateStore) Clear(m blockTargetMatch) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	file, err := s.load()
	if err != nil {
		return 0, err
	}
	records, _ := pruneBlockRecords(file.Blocks, now)
	kept := make([]persistentBlockRecord, 0, len(records))
	cleared := 0
	for _, rec := range records {
		if m.matches(rec) {
			cleared++
			continue
		}
		kept = append(kept, rec)
	}
	if cleared == 0 && len(kept) == len(file.Blocks) {
		return 0, nil
	}
	file.Version = blockStateVersion
	file.UpdatedAt = now
	file.Blocks = kept
	if err := s.save(file); err != nil {
		return 0, err
	}
	return cleared, nil
}

// PurgeExpired drops expired records at Agent startup. A missing file is not an
// error; a damaged file is returned so the caller can log it.
func (s *blockStateStore) PurgeExpired() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	file, err := s.load()
	if err != nil {
		return 0, err
	}
	records, expired := pruneBlockRecords(file.Blocks, now)
	if expired == 0 && len(records) == len(file.Blocks) {
		return 0, nil
	}
	file.Version = blockStateVersion
	file.UpdatedAt = now
	file.Blocks = records
	if err := s.save(file); err != nil {
		return 0, err
	}
	return expired, nil
}

// Records returns the unexpired records without rewriting the file. It is used
// by tests and diagnostics.
func (s *blockStateStore) Records() ([]persistentBlockRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	file, err := s.load()
	if err != nil {
		return nil, err
	}
	records, _ := pruneBlockRecords(file.Blocks, s.now())
	return records, nil
}

// save writes the authoritative file (0600) and, when configured, the helper
// projection (0644). Both writes are atomic renames in the same directory.
func (s *blockStateStore) save(file blockStateFile) error {
	data, err := json.Marshal(file)
	if err != nil {
		return err
	}
	if err := writeBlockStateAtomic(s.path, data, 0o600, 0o700); err != nil {
		return fmt.Errorf("写入持久阻断状态: %w", err)
	}
	if s.helperPath != "" && s.helperPath != s.path {
		if err := writeBlockStateAtomic(s.helperPath, data, 0o644, 0o755); err != nil {
			return fmt.Errorf("发布持久阻断状态投影: %w", err)
		}
	}
	return nil
}

// writeBlockStateAtomic writes data to a temp file in the destination directory
// and renames it over path. A partially written file is never observable.
func writeBlockStateAtomic(path string, data []byte, fileMode, dirMode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".blocked-targets-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

// recordPersistentBlock writes one block entry per product (an empty product is
// a wildcard) for the terminated session target. It returns the number of
// entries written; errBlockStateUnconfigured means this deployment has no
// identity directory and is reported separately from a real persistence
// failure.
func (a *App) recordPersistentBlock(targetType, targetID string, products []string, cmd *agentv1.ControlCommand) (int, error) {
	seen := map[string]bool{}
	records := make([]persistentBlockRecord, 0, len(products))
	for _, product := range products {
		product = strings.ToLower(strings.TrimSpace(product))
		if seen[product] {
			continue
		}
		seen[product] = true
		switch targetType {
		case blockTargetTypeSession:
			if strings.TrimSpace(targetID) == "" {
				return 0, errors.New("持久阻断缺少会话 ID")
			}
			records = append(records, persistentBlockRecord{
				Product:        product,
				TargetType:     blockTargetTypeSession,
				SessionID:      strings.TrimSpace(targetID),
				Reason:         blockReasonForCommand(cmd),
				SourceActionID: strings.TrimSpace(cmd.GetCommandId()),
			})
		case blockTargetTypeAgent:
			return 0, errors.New("agent 目标必须记录真实实例 ID")
		default:
			return 0, fmt.Errorf("不支持的持久阻断目标类型 %q", targetType)
		}
	}
	return a.writePersistentBlockRecords(records)
}

// agentBlockTarget is one product-native agent instance on this endpoint.
type agentBlockTarget struct {
	Product    string
	InstanceID string
}

// agentBlockTargets resolves the adapter instance ids covered by an agent-level
// kill. The Control Plane commonly targets an installation id, which the
// per-user helper never sees; the persistent block is therefore written for the
// native instances of the involved products so the next helper Hook matches.
func (a *App) agentBlockTargets(products []string) []agentBlockTarget {
	wanted := map[string]bool{}
	wildcard := len(products) == 0
	for _, product := range products {
		product = strings.ToLower(strings.TrimSpace(product))
		if product == "" {
			wildcard = true
			continue
		}
		wanted[product] = true
	}
	homes := a.discoveryHomes()
	seen := map[string]bool{}
	var out []agentBlockTarget
	for _, agentAdapter := range a.adapterList() {
		product := strings.ToLower(strings.TrimSpace(string(agentAdapter.Descriptor().ID)))
		if !wildcard && !wanted[product] {
			continue
		}
		for _, home := range homes {
			instance := strings.TrimSpace(agentAdapter.InstanceID(home))
			key := product + "\x00" + instance
			if instance == "" || seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, agentBlockTarget{Product: product, InstanceID: instance})
		}
	}
	return out
}

// applyAgentPersistentBlock persists block entries for every native agent
// instance affected by an agent-level kill.
func (a *App) applyAgentPersistentBlock(result *agentv1.ActionResult, targetID string, products []string, cmd *agentv1.ControlCommand) {
	targets := a.agentBlockTargets(products)
	records := make([]persistentBlockRecord, 0, len(targets))
	for _, target := range targets {
		records = append(records, persistentBlockRecord{
			Product:         target.Product,
			TargetType:      blockTargetTypeAgent,
			AgentInstanceID: target.InstanceID,
			Reason:          blockReasonForCommand(cmd),
			SourceActionID:  strings.TrimSpace(cmd.GetCommandId()),
		})
	}
	if len(records) == 0 {
		// No adapter instance could be resolved: keep the block bound to the
		// command target so the gap is visible rather than silently dropped.
		product := ""
		if len(products) == 1 {
			product = strings.ToLower(strings.TrimSpace(products[0]))
		}
		records = append(records, persistentBlockRecord{
			Product:         product,
			TargetType:      blockTargetTypeAgent,
			AgentInstanceID: strings.TrimSpace(targetID),
			Reason:          blockReasonForCommand(cmd),
			SourceActionID:  strings.TrimSpace(cmd.GetCommandId()),
		})
	}
	count, err := a.writePersistentBlockRecords(records)
	a.finalizePersistentBlock(result, count, err, cmd)
}

// writePersistentBlockRecords persists a batch of records through one store.
func (a *App) writePersistentBlockRecords(records []persistentBlockRecord) (int, error) {
	store, err := a.persistentBlockStore()
	if err != nil {
		return 0, err
	}
	written := 0
	for _, rec := range records {
		if err := store.Record(rec); err != nil {
			return written, err
		}
		written++
	}
	return written, nil
}

// blockReasonForCommand turns the operator reason into a bounded block reason
// that the helper will show to the client as the deny rationale.
func blockReasonForCommand(cmd *agentv1.ControlCommand) string {
	reason := ""
	if cmd != nil {
		reason = strings.TrimSpace(cmd.Reason)
	}
	if reason == "" {
		reason = "Kill Switch 终止后保持阻断"
	}
	return "persistent_block：" + truncateRunes(reason, blockStateReasonMaxRunes)
}

func truncateRunes(value string, max int) string {
	runes := []rune(value)
	if len(runes) <= max {
		return value
	}
	return string(runes[:max]) + "…"
}

// recordKillBlockProducts resolves which products to persist for one kill. A
// command-level product wins; otherwise every product whose process was
// actually terminated is recorded. No resolved product means a wildcard entry,
// which still blocks the native session/agent target.
func recordKillBlockProducts(requested string, resolved []string) []string {
	requested = strings.ToLower(strings.TrimSpace(requested))
	if requested != "" {
		return []string{requested}
	}
	if len(resolved) == 0 {
		return []string{""}
	}
	out := make([]string, 0, len(resolved))
	seen := map[string]bool{}
	for _, product := range resolved {
		product = strings.ToLower(strings.TrimSpace(product))
		if seen[product] {
			continue
		}
		seen[product] = true
		out = append(out, product)
	}
	return out
}

// applyPersistentBlock records the block after a successful kill and reflects
// the real outcome in the action result. A persistence failure never silently
// leaves the endpoint believing it is blocked: the result is downgraded to
// PARTIAL with an explicit reason and evidence detail.
func (a *App) applyPersistentBlock(result *agentv1.ActionResult, targetType, targetID string, products []string, cmd *agentv1.ControlCommand) {
	count, err := a.recordPersistentBlock(targetType, targetID, products, cmd)
	a.finalizePersistentBlock(result, count, err, cmd)
}

// finalizePersistentBlock reflects a block persistence outcome in the action
// result. A persistence failure never silently leaves the endpoint believing it
// is blocked: the result is downgraded to PARTIAL with an explicit reason and
// evidence detail.
func (a *App) finalizePersistentBlock(result *agentv1.ActionResult, count int, err error, cmd *agentv1.ControlCommand) {
	switch {
	case errors.Is(err, errBlockStateUnconfigured):
		a.logWarn("持久阻断状态目录未配置（state.identity_dir 为空），本次终止未写入持久阻断",
			"source_action_id", cmd.GetCommandId())
		annotateKillEvidence(result, "persistent_block_state", "unconfigured")
	case err != nil:
		a.logWarn("写入持久阻断状态失败",
			"source_action_id", cmd.GetCommandId(), "error", err)
		annotateKillEvidence(result, "persistent_block_state", "failed")
		if result.Status == agentv1.ActionStatus_ACTION_STATUS_SUCCEEDED ||
			result.Status == agentv1.ActionStatus_ACTION_STATUS_PARTIAL {
			result.Status = agentv1.ActionStatus_ACTION_STATUS_PARTIAL
			result.Partial = true
			result.EffectStatus = agentv1.EffectStatus_EFFECT_STATUS_PARTIAL
			result.Reason = strings.TrimSpace(result.Reason) + "；持久阻断状态写入失败：" + err.Error()
		}
	default:
		annotateKillEvidence(result, "persistent_block_state", "recorded")
		annotateKillEvidence(result, "persistent_block_entries", fmt.Sprintf("%d", count))
	}
}

// annotateKillEvidence adds one string detail to an existing evidence struct.
func annotateKillEvidence(result *agentv1.ActionResult, key, value string) {
	if result == nil || result.Evidence == nil {
		return
	}
	if result.Evidence.Details == nil {
		result.Evidence.Details = stringDetails(map[string]string{key: value})
		return
	}
	if result.Evidence.Details.Fields == nil {
		result.Evidence.Details.Fields = map[string]*structpb.Value{}
	}
	result.Evidence.Details.Fields[key] = structpb.NewStringValue(value)
}

func (a *App) logWarn(message string, args ...any) {
	if a.logger == nil {
		return
	}
	a.logger.Warn(message, args...)
}

// purgeExpiredPersistentBlocks drops expired entries before a command runs so
// an expired block is removed even when no new kill happens. A damaged file is
// logged; the helper already fails closed on it.
func (a *App) purgeExpiredPersistentBlocks() {
	store, err := a.persistentBlockStore()
	if err != nil {
		if !errors.Is(err, errBlockStateUnconfigured) {
			a.logWarn("持久阻断状态不可用", "error", err)
		}
		return
	}
	removed, err := store.PurgeExpired()
	if err != nil {
		a.logWarn("清理过期持久阻断失败", "error", err)
		return
	}
	if removed > 0 && a.logger != nil {
		a.logger.Info("已清理过期持久阻断", "removed", removed)
	}
}
