package rulepack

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

// MCP 工具描述规范化与端点基线。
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

// SplitMCPToolName 解析 mcp__<server>__<tool> 形式的工具名。server 与 tool
// 都必须非空；无法识别时返回 ok=false。
func SplitMCPToolName(tool string) (server, name string, ok bool) {
	tool = strings.TrimSpace(tool)
	if !strings.HasPrefix(tool, "mcp__") {
		return "", "", false
	}
	rest := tool[len("mcp__"):]
	index := strings.Index(rest, "__")
	if index <= 0 || index+2 >= len(rest) {
		return "", "", false
	}
	return rest[:index], rest[index+2:], true
}

// MCPToolBaselineFileName 是保存在端点 spool 目录下的基线文件名。
const MCPToolBaselineFileName = "mcp-tools.json"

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
type MCPToolBaseline struct {
	mu     sync.Mutex
	dir    string
	loaded bool
	file   mcpToolBaselineFile
}

// NewMCPToolBaseline 创建指向 stateDir 的基线存储；实际文件在首次 Observe
// 时读取。
func NewMCPToolBaseline(stateDir string) *MCPToolBaseline {
	return &MCPToolBaseline{dir: stateDir}
}

// Observe 记录一次描述观测并返回相对基线的变更结果。added/changed/unchanged
// 都会持久化 last_seen/observations；changed 额外记录 prev_hash 并更新基线。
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
	if !b.loaded {
		if err := b.load(); err != nil {
			return MCPToolObservation{Change: MCPToolChangeNotObserved}, err
		}
		b.loaded = true
	}
	index := b.find(key)
	observation := MCPToolObservation{Hash: hash, Change: MCPToolChangeUnchanged}
	if index < 0 {
		b.file.Tools = append(b.file.Tools, mcpToolRecord{
			Server: key.Server, Tool: key.Tool, Scope: key.Scope,
			Hash: hash, HashVersion: MCPToolHashVersion,
			DescriptionBytes: descriptionBytes, Truncated: truncated,
			IsDeferred: copyBool(isDeferred),
			FirstSeen:  now.UTC(), LastSeen: now.UTC(), LastChanged: now.UTC(),
			Observations: 1, Changes: 0,
		})
		observation.Change = MCPToolChangeAdded
		observation.FirstSeen = true
		observation.Observations = 1
	} else {
		record := &b.file.Tools[index]
		previous := record.Hash
		record.LastSeen = now.UTC()
		record.Observations++
		record.DescriptionBytes = descriptionBytes
		record.Truncated = truncated
		record.IsDeferred = copyBool(isDeferred)
		record.HashVersion = MCPToolHashVersion
		if previous != hash {
			record.Hash = hash
			record.LastChanged = now.UTC()
			record.Changes++
			observation.Change = MCPToolChangeChanged
			observation.PrevHash = previous
		}
		observation.FirstSeen = false
		observation.Observations = record.Observations
		observation.Changes = record.Changes
	}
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
	if err := b.save(); err != nil {
		return observation, err
	}
	return observation, nil
}

func (b *MCPToolBaseline) find(key MCPToolKey) int {
	for i, record := range b.file.Tools {
		if record.Server == key.Server && record.Tool == key.Tool && record.Scope == key.Scope {
			return i
		}
	}
	return -1
}

func (b *MCPToolBaseline) load() error {
	b.file = mcpToolBaselineFile{Version: MCPToolHashVersion}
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

func (b *MCPToolBaseline) save() error {
	if b.dir == "" {
		return errors.New("MCP 工具基线目录为空")
	}
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return fmt.Errorf("创建 MCP 工具基线目录 %s: %w", b.dir, err)
	}
	b.file.Version = MCPToolHashVersion
	data, err := json.MarshalIndent(b.file, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	path := filepath.Join(b.dir, MCPToolBaselineFileName)
	tmp, err := os.CreateTemp(b.dir, ".mcp-tools-*")
	if err != nil {
		return fmt.Errorf("创建 MCP 工具基线临时文件: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return fmt.Errorf("设置 MCP 工具基线权限: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return fmt.Errorf("写入 MCP 工具基线: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return fmt.Errorf("同步 MCP 工具基线: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("关闭 MCP 工具基线临时文件: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("替换 MCP 工具基线 %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return fmt.Errorf("设置 MCP 工具基线文件权限: %w", err)
	}
	return nil
}

func copyBool(value *bool) *bool {
	if value == nil {
		return nil
	}
	copied := *value
	return &copied
}
