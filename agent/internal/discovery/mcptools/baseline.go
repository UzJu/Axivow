package mcptools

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
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// MCP 工具描述规范化与端点基线写入。
//
// 基线只证明“同端点、同 (server,tool,scope) 的描述相比上次是否变化”，不证明
// 描述恶意，也不构成跨端点权威结论。描述先按 mcp-tool-v1 规范化：CRLF/CR
// 统一为 LF、Unicode NFC；内部空白不压缩，避免丢失作者可见的语义差异。
// 超过上限的部分截断并以 truncated 标记，哈希只覆盖截断后的内容。

// MCPToolHashVersion 是描述规范化与基线文件的稳定版本标识。
const MCPToolHashVersion = "mcp-tool-v1"

// MCPToolDescriptionMaxBytes 是参与哈希的规范化描述上限（64 KiB）。
const MCPToolDescriptionMaxBytes = 64 << 10

// 基线变更结果。removed 需要 tools/list 或显式取消订阅才能判定；当前只由
// tool.describe 观测，不自动产生 removed。
const (
	MCPToolChangeAdded       = "added"
	MCPToolChangeChanged     = "changed"
	MCPToolChangeUnchanged   = "unchanged"
	MCPToolChangeRemoved     = "removed"
	MCPToolChangeNotObserved = "not_observed"
)

const (
	// baselineObservationFlushInterval 是未变化观测（LastSeen/Observations）
	// 延迟合并落盘的最大间隔。变更证据不受此延迟影响，始终即时写入。
	baselineObservationFlushInterval = time.Second
	// baselineObservationFlushBatch 是待落盘未变化观测的批量阈值，达到后立即刷写，
	// 避免长会话把大量计数滞留在内存，也保证短时间突发后磁盘不会长期滞后。
	baselineObservationFlushBatch = 128
	// baselineAsyncSaveRetries 限制后台定时刷写失败后的自动重试次数；
	// 超过后保留脏状态，由下一次 Observe/Flush 重试，避免目录失效时无限重试。
	baselineAsyncSaveRetries = 3
)

// MCPToolKey 是端点基线的唯一键：同一 tool 名在不同 server/scope 下分开。
type MCPToolKey struct {
	Server string
	Tool   string
	Scope  string
}

// MCPToolObservation 是一次描述观测相对端点的基线结果。
type MCPToolObservation struct {
	Change       string
	PrevHash     string
	Hash         string
	FirstSeen    bool
	Observations int64
	Changes      int
}

// NormalizeMCPToolDescription 按 mcp-tool-v1 规范化描述。返回的 truncated
// 表示超过上限并被截断；截断后的内容仍稳定可哈希。
func NormalizeMCPToolDescription(description string) (normalized string, truncated bool) {
	normalized = strings.ReplaceAll(description, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = norm.NFC.String(normalized)
	if len(normalized) <= MCPToolDescriptionMaxBytes {
		return normalized, false
	}
	cut := MCPToolDescriptionMaxBytes
	for cut > 0 && !utf8.RuneStart(normalized[cut]) {
		cut--
	}
	return normalized[:cut], true
}

// HashMCPToolDescription 计算规范化描述的 SHA-256 十六进制哈希，并返回是否
// 截断以及参与哈希的规范化字节数。
func HashMCPToolDescription(description string) (hash string, truncated bool, bytes int) {
	normalized, truncated := NormalizeMCPToolDescription(description)
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:]), truncated, len(normalized)
}

// MCPToolBaselineFileName 是保存在端点 spool 目录下的基线文件名。
const MCPToolBaselineFileName = "mcp-tools.json"

// ErrBaselineClosed 表示基线实例已关闭：不再接受观测或刷写，也不会创建
// 定时器或写入基线文件。
var ErrBaselineClosed = errors.New("MCP 工具基线已关闭")

type mcpToolBaselineFile struct {
	Version string          `json:"version"`
	Tools   []mcpToolRecord `json:"tools"`
}

type mcpToolRecord struct {
	Server           string    `json:"server"`
	Tool             string    `json:"tool"`
	Scope            string    `json:"scope"`
	Hash             string    `json:"hash"`
	HashVersion      string    `json:"hash_version"`
	DescriptionBytes int       `json:"description_bytes"`
	Truncated        bool      `json:"truncated"`
	IsDeferred       *bool     `json:"is_deferred,omitempty"`
	FirstSeen        time.Time `json:"first_seen"`
	LastSeen         time.Time `json:"last_seen"`
	LastChanged      time.Time `json:"last_changed,omitempty"`
	Observations     int64     `json:"observations"`
	Changes          int       `json:"changes"`
}

// MCPToolBaseline 是端点级描述哈希基线。文件权限 0600，写入使用临时文件 +
// rename 原子替换；目录按 0700 创建。基线是非权威本地状态，丢失或损坏只应
// 产生覆盖缺口，不能当成“描述未变化”。
//
// 同一 stateDir 复用同一个实例（含内存索引与未落盘观测），避免逐条事件重新
// 读取、解析、排序并重写整个文件。added/changed 以及 truncated/is_deferred 等
// 记录字段变化会即时同步落盘；仅 LastSeen/Observations 变化时合并到时间/批量
// 阈值后写入。
type MCPToolBaseline struct {
	mu     sync.Mutex
	dir    string
	loaded bool
	closed bool
	file   mcpToolBaselineFile
	index  map[MCPToolKey]int
	dirty  bool
	// pendingObservations counts deferred unchanged observations not yet persisted.
	pendingObservations int
	flushTimer          *time.Timer
	timerGen            uint64
	asyncFailures       int
	saveErr             error
	// writeFile is a test seam; nil uses atomic temp-file replacement.
	writeFile func(data []byte) error
}

// Observe 记录一次描述观测并返回相对基线的变更结果。added/changed 以及
// truncated/is_deferred/description_bytes 等记录变化会即时持久化；仅
// last_seen/observations 变化的未变更观测会合并后批量刷写。
func (b *MCPToolBaseline) Observe(key MCPToolKey, hash string, truncated bool, descriptionBytes int, isDeferred *bool, now time.Time) (MCPToolObservation, error) {
	if b == nil {
		return MCPToolObservation{Change: MCPToolChangeNotObserved}, errors.New("MCP 工具基线不可用")
	}
	if strings.TrimSpace(b.dir) == "" {
		return MCPToolObservation{Change: MCPToolChangeNotObserved}, errors.New("MCP 工具基线目录为空")
	}
	key.Server = strings.TrimSpace(key.Server)
	key.Tool = strings.TrimSpace(key.Tool)
	key.Scope = strings.TrimSpace(key.Scope)
	if key.Server == "" || key.Tool == "" || key.Scope == "" {
		return MCPToolObservation{Change: MCPToolChangeNotObserved}, errors.New("MCP 工具基线键不完整")
	}
	if strings.TrimSpace(hash) == "" {
		return MCPToolObservation{Change: MCPToolChangeNotObserved}, errors.New("MCP 工具描述哈希为空")
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return MCPToolObservation{Change: MCPToolChangeNotObserved}, ErrBaselineClosed
	}
	if !b.loaded {
		if err := b.load(); err != nil {
			return MCPToolObservation{Change: MCPToolChangeNotObserved}, err
		}
		b.loaded = true
		b.rebuildIndexLocked()
	}
	index := b.find(key)
	observation := MCPToolObservation{Hash: hash, Change: MCPToolChangeUnchanged}
	promptPersist := false
	if index < 0 {
		b.file.Tools = append(b.file.Tools, mcpToolRecord{
			Server: key.Server, Tool: key.Tool, Scope: key.Scope,
			Hash: hash, HashVersion: MCPToolHashVersion,
			DescriptionBytes: descriptionBytes, Truncated: truncated,
			IsDeferred: copyBool(isDeferred),
			FirstSeen:  now.UTC(), LastSeen: now.UTC(), LastChanged: now.UTC(),
			Observations: 1, Changes: 0,
		})
		b.index[key] = len(b.file.Tools) - 1
		observation.Change = MCPToolChangeAdded
		observation.FirstSeen = true
		observation.Observations = 1
		promptPersist = true
	} else {
		record := &b.file.Tools[index]
		previousHash := record.Hash
		previousTruncated := record.Truncated
		previousBytes := record.DescriptionBytes
		previousDeferred := copyBool(record.IsDeferred)
		previousHashVersion := record.HashVersion
		record.LastSeen = now.UTC()
		record.Observations++
		record.DescriptionBytes = descriptionBytes
		record.Truncated = truncated
		record.IsDeferred = copyBool(isDeferred)
		record.HashVersion = MCPToolHashVersion
		hashChanged := previousHash != hash
		if hashChanged {
			record.Hash = hash
			record.LastChanged = now.UTC()
			record.Changes++
			observation.Change = MCPToolChangeChanged
			observation.PrevHash = previousHash
		}
		observation.FirstSeen = false
		observation.Observations = record.Observations
		observation.Changes = record.Changes
		promptPersist = hashChanged ||
			previousTruncated != truncated ||
			previousBytes != descriptionBytes ||
			!equalBoolPtr(previousDeferred, isDeferred) ||
			previousHashVersion != MCPToolHashVersion
	}
	if promptPersist {
		if err := b.savePromptLocked(); err != nil {
			return observation, err
		}
		return observation, nil
	}
	b.dirty = true
	b.pendingObservations++
	if b.pendingObservations >= baselineObservationFlushBatch || b.saveErr != nil {
		if err := b.savePromptLocked(); err != nil {
			return observation, err
		}
		return observation, nil
	}
	b.scheduleFlushLocked()
	return observation, nil
}

func (b *MCPToolBaseline) find(key MCPToolKey) int {
	if b.index == nil {
		b.rebuildIndexLocked()
	}
	if index, ok := b.index[key]; ok {
		return index
	}
	return -1
}

func (b *MCPToolBaseline) rebuildIndexLocked() {
	b.index = make(map[MCPToolKey]int, len(b.file.Tools))
	for i, record := range b.file.Tools {
		key := MCPToolKey{Server: record.Server, Tool: record.Tool, Scope: record.Scope}
		if _, exists := b.index[key]; exists {
			continue
		}
		b.index[key] = i
	}
}

func (b *MCPToolBaseline) sortLocked() {
	sort.Slice(b.file.Tools, func(i, j int) bool {
		left, right := b.file.Tools[i], b.file.Tools[j]
		if left.Server != right.Server {
			return left.Server < right.Server
		}
		if left.Tool != right.Tool {
			return left.Tool < right.Tool
		}
		return left.Scope < right.Scope
	})
	b.rebuildIndexLocked()
}

func (b *MCPToolBaseline) load() error {
	b.file = mcpToolBaselineFile{Version: MCPToolHashVersion}
	b.index = nil
	path := filepath.Join(b.dir, MCPToolBaselineFileName)
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("读取 MCP 工具基线 %s: %w", path, err)
	}
	var file mcpToolBaselineFile
	if err := json.Unmarshal(data, &file); err != nil {
		return fmt.Errorf("解析 MCP 工具基线 %s: %w", path, err)
	}
	if file.Version != MCPToolHashVersion {
		return fmt.Errorf("MCP 工具基线 %s 版本 %q 不受支持（期望 %s）", path, file.Version, MCPToolHashVersion)
	}
	file.Version = MCPToolHashVersion
	b.file = file
	return nil
}

// savePromptLocked persists immediately and cancels any deferred flush. On
// failure the in-memory state stays dirty and a bounded background retry is
// scheduled; the next Observe/Flush also retries.
func (b *MCPToolBaseline) savePromptLocked() error {
	b.stopFlushTimerLocked()
	if err := b.saveLocked(); err != nil {
		b.scheduleFlushLocked()
		return err
	}
	return nil
}

func (b *MCPToolBaseline) scheduleFlushLocked() {
	if b.closed || b.flushTimer != nil || b.asyncFailures >= baselineAsyncSaveRetries {
		return
	}
	b.timerGen++
	gen := b.timerGen
	b.flushTimer = time.AfterFunc(baselineObservationFlushInterval, func() {
		b.flushOnTimer(gen)
	})
}

func (b *MCPToolBaseline) stopFlushTimerLocked() {
	if b.flushTimer != nil {
		b.flushTimer.Stop()
		b.flushTimer = nil
	}
	b.timerGen++
}

func (b *MCPToolBaseline) flushOnTimer(gen uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.flushTimer == nil || b.timerGen != gen {
		return
	}
	b.flushTimer = nil
	if !b.loaded || !b.dirty {
		return
	}
	if err := b.saveLocked(); err != nil {
		b.asyncFailures++
		b.scheduleFlushLocked()
	}
}

// Flush 立即持久化未落盘的观测并停止定时刷写。
func (b *MCPToolBaseline) Flush() error {
	if b == nil {
		return errors.New("MCP 工具基线不可用")
	}
	if strings.TrimSpace(b.dir) == "" {
		return errors.New("MCP 工具基线目录为空")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrBaselineClosed
	}
	b.stopFlushTimerLocked()
	if !b.loaded || !b.dirty {
		return nil
	}
	if err := b.saveLocked(); err != nil {
		b.scheduleFlushLocked()
		return err
	}
	return nil
}

// Close 停止定时刷写并持久化未落盘观测，用于进程退出/关闭路径。Close 后实例
// 永久保持关闭：Observe/Flush 返回 ErrBaselineClosed 且不再创建定时器。保存
// 失败时保留脏状态并返回错误，调用方可再次 Close 重试。
func (b *MCPToolBaseline) Close() error {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopFlushTimerLocked()
	b.closed = true
	if !b.loaded || !b.dirty {
		return nil
	}
	return b.saveLocked()
}

func (b *MCPToolBaseline) saveLocked() error {
	if b.dir == "" {
		err := errors.New("MCP 工具基线目录为空")
		b.saveErr = err
		b.dirty = true
		return err
	}
	b.file.Version = MCPToolHashVersion
	b.sortLocked()
	data, err := json.MarshalIndent(b.file, "", "  ")
	if err != nil {
		b.saveErr = err
		b.dirty = true
		return err
	}
	data = append(data, '\n')
	if b.writeFile != nil {
		err = b.writeFile(data)
	} else {
		err = baselineWriteFile(b.dir, data)
	}
	if err != nil {
		b.saveErr = err
		b.dirty = true
		return err
	}
	b.dirty = false
	b.pendingObservations = 0
	b.asyncFailures = 0
	b.saveErr = nil
	return nil
}

func copyBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}

func equalBoolPtr(left, right *bool) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
