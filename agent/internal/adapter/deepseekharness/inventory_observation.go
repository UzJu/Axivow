package deepseekharness

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// 运行时目录观察是 bundle 在工具/技能服务就绪后发布的只读注册表摘要。
// 它不是同步控制点，不进入 runtime.Decide，也不创建 Session；handler 把它
// 落到固定 per-user cache，由发现流程合并成资产。
//
// 载荷只含名称、来源标签、定义哈希与字节数，不含工具描述、参数 schema、
// Skill 正文或任何凭证。
const (
	inventoryObservationEventName = "AxivowInventoryObservation"
	inventorySchemaV1             = "axivow.deepseek-harness.inventory/v1"
	inventoryCacheVersion         = 1
	inventoryCachePrefix          = "dsh-inventory-"
	inventoryPartsDirName         = "dsh-inventory-parts"
	inventoryMaxParts             = 64
	inventoryMaxItems             = 4096
	inventoryPartRetention        = time.Hour
)

// InventoryItem 是运行时注册表中的一个条目。字段只含身份、来源与哈希，
// 不含描述、参数 schema 或正文。
type InventoryItem struct {
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Provider       string `json:"provider,omitempty"`
	Source         string `json:"source,omitempty"`
	Path           string `json:"path,omitempty"`
	Visibility     string `json:"visibility,omitempty"`
	DefinitionHash string `json:"definition_hash,omitempty"`
	ContentHash    string `json:"content_hash,omitempty"`
	Bytes          int    `json:"bytes,omitempty"`
	Truncated      bool   `json:"truncated,omitempty"`
	ModelInvocable bool   `json:"model_invocable,omitempty"`
	UserInvocable  bool   `json:"user_invocable,omitempty"`
	ResourceBase   string `json:"resource_base,omitempty"`
}

// inventoryObservation 是一个分片。只有全部分片到齐、complete=true 且来源
// 完整时才替换上一代；半份快照不删除旧资产。
type inventoryObservation struct {
	Schema      string                   `json:"schema"`
	SnapshotID  string                   `json:"snapshot_id"`
	RuntimeID   string                   `json:"runtime_id"`
	Profile     string                   `json:"profile"`
	HarnessHome string                   `json:"harness_home"`
	Scope       string                   `json:"scope"`
	Generation  int64                    `json:"generation"`
	PartIndex   int                      `json:"part_index"`
	PartCount   int                      `json:"part_count"`
	Complete    bool                     `json:"complete"`
	Items       []InventoryItem          `json:"items"`
	Coverage    []runtime.FieldCoverage  `json:"coverage,omitempty"`
}

// InventoryRecord is the exported view of one scope's last complete runtime
// observation. Discovery in another package reads it, so the type is exported.
type InventoryRecord = inventoryRecord

// inventoryRecord 是某个作用域最后一代完整观测。
type inventoryRecord struct {
	Profile     string                  `json:"profile"`
	HarnessHome string                  `json:"harness_home"`
	Scope       string                  `json:"scope"`
	SnapshotID  string                  `json:"snapshot_id"`
	Generation  int64                   `json:"generation"`
	Complete    bool                    `json:"complete"`
	Items       []InventoryItem         `json:"items"`
	Coverage    []runtime.FieldCoverage `json:"coverage,omitempty"`
	UpdatedAt   time.Time               `json:"updated_at"`
}

type inventoryCacheFile struct {
	SchemaVersion int                        `json:"schema_version"`
	Instances     map[string]*inventoryRecord `json:"instances"`
}

// parseInventoryObservation 校验分片。任何越界、未知版本或可执行目标路径都
// 整片拒绝，返回的错误会写成覆盖缺口而不是被当作正常观测。
func parseInventoryObservation(event BridgeEvent) (inventoryObservation, error) {
	var observation inventoryObservation
	dec := json.NewDecoder(strings.NewReader(string(event.Event)))
	dec.UseNumber()
	if err := dec.Decode(&observation); err != nil {
		return observation, fmt.Errorf("解析 inventory 观察: %w", err)
	}
	if observation.Schema != inventorySchemaV1 {
		return observation, fmt.Errorf("不支持的 inventory schema %q", observation.Schema)
	}
	if strings.TrimSpace(observation.SnapshotID) == "" {
		return observation, errors.New("inventory 缺少 snapshot_id")
	}
	if observation.PartCount <= 0 || observation.PartCount > inventoryMaxParts {
		return observation, errors.New("inventory part_count 越界")
	}
	if observation.PartIndex < 0 || observation.PartIndex >= observation.PartCount {
		return observation, errors.New("inventory part_index 越界")
	}
	if observation.Generation < 0 {
		return observation, errors.New("inventory generation 不能为负")
	}
	if len(observation.Items) > inventoryMaxItems {
		return observation, errors.New("inventory 条目数超过上限")
	}
	if observation.Scope == "" {
		observation.Scope = "global"
	}
	return observation, nil
}

func inventoryCachePath(stateDir, instanceID string) string {
	if stateDir == "" || instanceID == "" {
		return ""
	}
	name, ok := safeInventoryInstance(instanceID)
	if !ok {
		return ""
	}
	return filepath.Join(stateDir, inventoryCachePrefix+name+".json")
}

func safeInventoryInstance(instanceID string) (string, bool) {
	if instanceID == "" || len(instanceID) > 128 {
		return "", false
	}
	for _, r := range instanceID {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '-' || r == '_' || r == '.':
		default:
			return "", false
		}
	}
	return instanceID, true
}

// recordInventoryObservation 把一片观察写入分片目录；分片到齐后合并成完整代。
// 半份、重复冲突与旧代都被拒绝，且不删除上一完整代。
func recordInventoryObservation(spoolPath, instanceID string, event BridgeEvent, obs inventoryObservation) {
	if spoolPath == "" {
		return
	}
	dir := filepath.Join(filepath.Dir(spoolPath), inventoryPartsDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		recordCoverageGap(spoolPath, inventoryObservationEventName, "无法创建 inventory 分片目录", instanceID, event.EventID, event.NativeSchemaVersion())
		return
	}
	snapshotKey := shortHash(obs.SnapshotID)
	partPath := filepath.Join(dir, instanceID+"-"+snapshotKey+"-"+fmt.Sprintf("%03d", obs.PartIndex)+".json")
	data, err := json.Marshal(obs)
	if err != nil {
		return
	}
	digest := sha256Hex(data)
	if existing, err := os.ReadFile(partPath); err == nil {
		if sha256Hex(existing) != digest {
			recordCoverageGap(spoolPath, inventoryObservationEventName, "inventory 重复分片内容冲突，已拒绝", instanceID, event.EventID, event.NativeSchemaVersion())
			return
		}
	} else if err := writeFileAtomic(partPath, data); err != nil {
		recordCoverageGap(spoolPath, inventoryObservationEventName, "无法写入 inventory 分片", instanceID, event.EventID, event.NativeSchemaVersion())
		return
	}
	mergeInventoryParts(spoolPath, instanceID, dir, snapshotKey, obs)
	pruneInventoryParts(dir)
}

func mergeInventoryParts(spoolPath, instanceID, dir, snapshotKey string, obs inventoryObservation) {
	parts := make([]inventoryObservation, obs.PartCount)
	prefix := instanceID + "-" + snapshotKey + "-"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	seen := 0
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), prefix) || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return
		}
		var part inventoryObservation
		if err := json.Unmarshal(data, &part); err != nil {
			return
		}
		if part.PartCount != obs.PartCount || part.PartIndex < 0 || part.PartIndex >= obs.PartCount {
			return
		}
		if parts[part.PartIndex].SnapshotID != "" && parts[part.PartIndex].SnapshotID != part.SnapshotID {
			return
		}
		parts[part.PartIndex] = part
		seen++
	}
	if seen != obs.PartCount {
		return
	}
	merged := inventoryObservation{
		Schema:      inventorySchemaV1,
		SnapshotID:  obs.SnapshotID,
		RuntimeID:   obs.RuntimeID,
		Profile:     obs.Profile,
		HarnessHome: obs.HarnessHome,
		Scope:       obs.Scope,
		Generation:  obs.Generation,
		PartCount:   obs.PartCount,
		Complete:    true,
	}
	for index, part := range parts {
		if !part.Complete {
			merged.Complete = false
		}
		merged.Items = append(merged.Items, part.Items...)
		if index == 0 {
			merged.Coverage = append(merged.Coverage, part.Coverage...)
		}
	}
	if !merged.Complete {
		// 分片到齐但来源声明不完整：保留上一完整代，不发布这半份目录。
		return
	}
	updateInventoryCache(filepath.Dir(spoolPath), instanceID, merged)
	for _, part := range parts {
		_ = os.Remove(filepath.Join(dir, instanceID+"-"+snapshotKey+"-"+fmt.Sprintf("%03d", part.PartIndex)+".json"))
	}
}

func updateInventoryCache(stateDir, instanceID string, merged inventoryObservation) {
	path := inventoryCachePath(stateDir, instanceID)
	if path == "" {
		return
	}
	cache := inventoryCacheFile{SchemaVersion: inventoryCacheVersion, Instances: map[string]*inventoryRecord{}}
	if data, err := os.ReadFile(path); err == nil {
		var existing inventoryCacheFile
		if err := json.Unmarshal(data, &existing); err == nil && existing.SchemaVersion == inventoryCacheVersion {
			if existing.Instances != nil {
				cache.Instances = existing.Instances
			}
		}
	}
	previous := cache.Instances[merged.Scope]
	if previous != nil && previous.Generation > merged.Generation {
		// 旧代不得覆盖新代。
		return
	}
	cache.Instances[merged.Scope] = &inventoryRecord{
		Profile:     merged.Profile,
		HarnessHome: merged.HarnessHome,
		Scope:       merged.Scope,
		SnapshotID:  merged.SnapshotID,
		Generation:  merged.Generation,
		Complete:    true,
		Items:       merged.Items,
		Coverage:    merged.Coverage,
		UpdatedAt:   time.Now().UTC(),
	}
	data, err := json.Marshal(cache)
	if err != nil {
		return
	}
	_ = writeFileAtomic(path, data)
}

func pruneInventoryParts(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	now := time.Now()
	type item struct {
		path string
		mod  time.Time
	}
	items := make([]item, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		if now.Sub(info.ModTime()) > inventoryPartRetention {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
			continue
		}
		items = append(items, item{path: filepath.Join(dir, entry.Name()), mod: info.ModTime()})
	}
	if len(items) <= inventoryMaxParts {
		return
	}
	sort.Slice(items, func(i, j int) bool { return items[i].mod.Before(items[j].mod) })
	for _, entry := range items[:len(items)-inventoryMaxParts] {
		_ = os.Remove(entry.path)
	}
}

// readInventoryRecord 读取某个实例/作用域最后一代完整观察。文件缺失返回
// (nil, nil)；损坏返回错误，由发现流程记为覆盖缺口。
func readInventoryRecord(stateDir, instanceID, scope string) (*inventoryRecord, error) {
	path := inventoryCachePath(stateDir, instanceID)
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cache inventoryCacheFile
	if err := json.Unmarshal(data, &cache); err != nil {
		return nil, err
	}
	if cache.SchemaVersion != inventoryCacheVersion {
		return nil, fmt.Errorf("不支持的 inventory cache 版本 %d", cache.SchemaVersion)
	}
	return cache.Instances[scope], nil
}

// ReadInventoryRecord exposes the last complete runtime observation for one
// instance/scope. It returns (nil, nil) when no observation exists; a corrupt
// cache is an error and must be reported as a coverage gap, never as "empty".
func ReadInventoryRecord(stateDir, instanceID, scope string) (*inventoryRecord, error) {
	return readInventoryRecord(stateDir, instanceID, scope)
}

func shortHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:8])
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
