// Package mcptools 把 M4b 端点 MCP 工具描述基线转换成 mcp_tool 资产。
//
// 基线由 Claude Code Mods tool.describe 事件被动生成，只包含模型实际加载过
// 的工具。它不是完整 tools/list：本包不执行 MCP server、不发起 tools/list，
// 也不读取 env/header 值或描述原文，只使用规范化描述哈希与有界元数据。
//
// 因此基线中出现工具只能证明“该工具被观察过”，基线中缺少工具不能判定工具
// 已移除。资产快照据此保持完整/增量语义：本包不产生 removed；缺少完整清单时
// 由 ScopeResult 明确标注不可用于移除判定。
package mcptools

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// ProductID 是当前 M4b 基线对应的 AI 产品；SourceKey 按需求以产品开头。
	ProductID = "claude-code"

	// SourceScopePrefix 是 mcp_tool 资产的来源范围前缀，后接工具的可见范围
	// （例如 model_visible）。
	SourceScopePrefix = "mcp-tool"

	// ScopeKind 是覆盖结果中 mcp_tool 采集范围的 kind。
	ScopeKind = "mcp_tool"
)

// Coverage 描述某项采集是否被观察以及原因。状态值与 Agent 其他采集层保持
// 一致：observed 表示有观测，not_observed 表示没有可信观测（不得据此判定安全）。
type Coverage struct {
	Path   string
	State  string
	Reason string
}

const (
	CoverageObserved    = "observed"
	CoverageNotObserved = "not_observed"
)

// BaselineFileName 是端点基线文件名，与本包写入的文件一致。
const BaselineFileName = MCPToolBaselineFileName

// ServerRef 是 Claude MCP 配置中已声明的 server，用于把工具关联回 server 资产
// 并标记“已配置但未观测到工具”的覆盖缺口。
type ServerRef struct {
	Name    string
	AssetID string
}

// Options 是一次 mcp_tool 采集的输入。
type Options struct {
	// BaselinePath 是 <spool dir>/mcp-tools.json；为空表示 spool 目录不可用。
	BaselinePath string
	// Servers 是 Claude MCP 配置发现到的 server（user/project scope 均可）。
	Servers []ServerRef
	// Now 用于资产 ObservedAt；零值取当前 UTC 时间。
	Now time.Time
}

// Result 是一次 mcp_tool 采集的结果。
//
// Loaded 表示基线文件存在且版本受支持；Incomplete 表示基线读取/解析失败或
// 存在无效记录，调用方不得据此推断任何资产被移除。无论是否 Incomplete，
// 本 Result 都不包含 removed 判定。
type Result struct {
	Assets            []inventory.Asset
	Loaded            bool
	Incomplete        bool
	Coverage          []Coverage
	UnobservedServers []string
}

type baselineFile struct {
	Version string         `json:"version"`
	Tools   []baselineTool `json:"tools"`
}

// baselineTool 只解码端点基线实际保存的字段；描述原文从不写入基线，这里的
// 结构体也不接收它。
type baselineTool struct {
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
	Observations     int64     `json:"observations"`
	Changes          int       `json:"changes"`
}

// SourceKey 返回稳定的 mcp_tool 资产来源键：
// claude-code:mcp-tool:<server>:<tool>:<scope>。
func SourceKey(server, tool, scope string) string {
	return ProductID + ":mcp-tool:" + server + ":" + tool + ":" + scope
}

// SourceScope 返回 mcp_tool 资产的来源范围，包含工具的可见范围。
func SourceScope(scope string) string {
	return SourceScopePrefix + ":" + scope
}

// AssetID 由资产类型与 source key 稳定派生；同一工具在同一 scope 下重复扫描
// 得到相同 ID，用于快照内与跨快照去重。
func AssetID(sourceKey string) string {
	sum := sha256.Sum256([]byte(string(inventory.AssetMCPTool) + "\x00" + sourceKey))
	return hex.EncodeToString(sum[:16])
}

// SourceHash 按共享协议绑定 server/tool/scope 与描述哈希，供 Backend 跨端点
// 比较同一工具；content_hash 仍单独绑定描述内容。
func SourceHash(server, tool, scope, hash string) string {
	sum := sha256.Sum256([]byte("mcp-tool\x00" + server + "\x00" + tool + "\x00" + scope + "\x00" + hash))
	return hex.EncodeToString(sum[:])
}

// Collect 读取端点基线并生成 mcp_tool 资产。文件不存在、解析失败或没有工具
// 记录时不会伪造资产，只通过 Coverage 与 Result 标志表达采集缺口。
func Collect(opts Options) Result {
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	path := strings.TrimSpace(opts.BaselinePath)
	if path == "" {
		return Result{Coverage: []Coverage{{
			Path:   "mcp_tool.baseline",
			State:  CoverageNotObserved,
			Reason: "spool 目录不可用，未读取 MCP 工具描述基线；不判定工具不存在",
		}}}
	}
	data, err := fsread.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Result{Coverage: []Coverage{{
				Path:   "mcp_tool.baseline",
				State:  CoverageNotObserved,
				Reason: "未发现 MCP 工具描述基线（尚未收到 Mods tool.describe 事件）；工具清单未采集，不判定工具不存在",
			}}}
		}
		return Result{
			Incomplete: true,
			Coverage: []Coverage{{
				Path:   "mcp_tool.baseline",
				State:  CoverageNotObserved,
				Reason: "读取 MCP 工具描述基线失败：" + err.Error() + "；不判定工具不存在",
			}},
		}
	}
	var file baselineFile
	if err := json.Unmarshal(data, &file); err != nil {
		return Result{
			Incomplete: true,
			Coverage: []Coverage{{
				Path:   "mcp_tool.baseline",
				State:  CoverageNotObserved,
				Reason: "解析 MCP 工具描述基线失败；不判定工具不存在",
			}},
		}
	}
	if file.Version != MCPToolHashVersion {
		return Result{
			Incomplete: true,
			Coverage: []Coverage{{
				Path:   "mcp_tool.baseline",
				State:  CoverageNotObserved,
				Reason: fmt.Sprintf("MCP 工具描述基线版本 %q 不受支持（期望 %s）；不判定工具不存在", file.Version, MCPToolHashVersion),
			}},
		}
	}

	result := Result{Loaded: true}
	servers := normalizeServers(opts.Servers)
	observedServers := make(map[string]bool, len(file.Tools))
	seen := make(map[string]bool, len(file.Tools))
	invalid := 0
	for _, tool := range file.Tools {
		server := strings.TrimSpace(tool.Server)
		name := strings.TrimSpace(tool.Tool)
		scope := strings.TrimSpace(tool.Scope)
		hash := strings.TrimSpace(tool.Hash)
		if server == "" || name == "" || scope == "" || hash == "" {
			invalid++
			continue
		}
		key := SourceKey(server, name, scope)
		if seen[key] {
			// 基线写入侧已按 (server,tool,scope) 去重；重复记录只保留第一条，
			// 保证快照内 AssetID 唯一。
			continue
		}
		seen[key] = true
		hashVersion := strings.TrimSpace(tool.HashVersion)
		if hashVersion == "" {
			hashVersion = MCPToolHashVersion
		}
		asset := inventory.Asset{
			AssetID:         AssetID(key),
			AssetType:       inventory.AssetMCPTool,
			Version:         shortHash(hash),
			ContentHash:     hash,
			SourceHash:      SourceHash(server, name, scope, hash),
			SourceScope:     SourceScope(scope),
			SourcePath:      path,
			SourceKey:       key,
			PermissionState: inventory.PermissionObserved,
			Confidence:      1,
			AgentProduct:    ProductID,
			Metadata: map[string]any{
				"name":              server + "/" + name,
				"server":            server,
				"tool":              name,
				"scope":             scope,
				"hash_version":      hashVersion,
				"hash":              hash,
				"description_bytes": tool.DescriptionBytes,
				"truncated":         tool.Truncated,
				"observations":      tool.Observations,
				"changes":           tool.Changes,
				// 基线只记录被描述过的工具，不是完整 tools/list；缺少完整清单
				// 时不得判定该工具已被移除。
				"removal_judged": false,
			},
			ObservedAt: now.UTC(),
		}
		// is_deferred 未知时写 "unknown" 而不是 false，避免把“未采集”当成
		// “不是延迟加载工具”。
		if tool.IsDeferred != nil {
			asset.Metadata["is_deferred"] = *tool.IsDeferred
		} else {
			asset.Metadata["is_deferred"] = "unknown"
		}
		if !tool.FirstSeen.IsZero() {
			asset.Metadata["first_seen"] = tool.FirstSeen.UTC().Format(time.RFC3339Nano)
		}
		if !tool.LastSeen.IsZero() {
			asset.Metadata["last_seen"] = tool.LastSeen.UTC().Format(time.RFC3339Nano)
		}
		if refs := servers[server]; len(refs) > 0 {
			asset.Metadata["configured"] = true
			for _, ref := range refs {
				if ref.AssetID == "" {
					continue
				}
				asset.Relationships = append(asset.Relationships, inventory.Relationship{
					SrcAssetID: asset.AssetID,
					DstAssetID: ref.AssetID,
					Relation:   "mcp_server_exposes_tool",
				})
			}
		} else {
			asset.Metadata["configured"] = false
		}
		observedServers[server] = true
		result.Assets = append(result.Assets, asset)
	}
	sort.Slice(result.Assets, func(i, j int) bool {
		return result.Assets[i].SourceKey < result.Assets[j].SourceKey
	})

	if invalid > 0 {
		result.Incomplete = true
		result.Coverage = append(result.Coverage, Coverage{
			Path:   "mcp_tool.record",
			State:  CoverageNotObserved,
			Reason: fmt.Sprintf("MCP 工具基线有 %d 条记录缺少 server/tool/scope/hash，已跳过；不判定对应工具不存在", invalid),
		})
	}
	if len(result.Assets) == 0 && invalid == 0 {
		result.Coverage = append(result.Coverage, Coverage{
			Path:   "mcp_tool.baseline",
			State:  CoverageNotObserved,
			Reason: "MCP 工具描述基线存在但尚未观测到工具；工具清单未采集，不判定工具不存在",
		})
	}
	result.UnobservedServers = unobservedServers(servers, observedServers)
	for _, name := range result.UnobservedServers {
		result.Coverage = append(result.Coverage, Coverage{
			Path:   "mcp_tool.server." + name,
			State:  CoverageNotObserved,
			Reason: "MCP server 已在配置中声明，但未观测到工具描述（未加载或未通过 Mods 描述）；不判定工具不存在",
		})
	}
	return result
}

// ScopeResult 把采集结果转换成资产快照的覆盖条目。MCP 工具清单始终来自被动
// tool.describe 观测而非完整 tools/list，因此 Complete 固定为 false：后端不得
// 据此条目推断工具移除。
func (r Result) ScopeResult(path string) inventory.ScopeResult {
	key := SourceScopePrefix
	if path != "" {
		key = SourceScopePrefix + ":" + filepath.ToSlash(filepath.Clean(path))
	}
	outcome := inventory.ScopeOutcomeUnsupported
	if r.Incomplete {
		outcome = inventory.ScopeOutcomePartial
	}
	return inventory.ScopeResult{
		ScopeKey:   key,
		Kind:       ScopeKind,
		Path:       path,
		Complete:   false,
		Outcome:    outcome,
		AssetCount: len(r.Assets),
		Reason:     r.scopeReason(),
	}
}

func (r Result) scopeReason() string {
	var b strings.Builder
	fmt.Fprintf(&b, "已观测 %d 个 MCP 工具描述；工具清单来自被动 tool.describe，不是完整 tools/list，不判定移除", len(r.Assets))
	if r.Incomplete {
		b.WriteString("；基线读取/解析不完整，本次不推断任何工具移除")
	}
	if len(r.UnobservedServers) > 0 {
		names := append([]string(nil), r.UnobservedServers...)
		sort.Strings(names)
		if len(names) > 5 {
			names = append(names[:5], "…")
		}
		fmt.Fprintf(&b, "；%d 个已配置 MCP server 未观测到工具描述（%s）", len(r.UnobservedServers), strings.Join(names, ", "))
	}
	return b.String()
}

func normalizeServers(refs []ServerRef) map[string][]ServerRef {
	out := make(map[string][]ServerRef, len(refs))
	for _, ref := range refs {
		name := strings.TrimSpace(ref.Name)
		if name == "" {
			continue
		}
		out[name] = append(out[name], ref)
	}
	for name := range out {
		sort.Slice(out[name], func(i, j int) bool {
			return out[name][i].AssetID < out[name][j].AssetID
		})
	}
	return out
}

func unobservedServers(configured map[string][]ServerRef, observed map[string]bool) []string {
	var out []string
	for name := range configured {
		if !observed[name] {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

func shortHash(hash string) string {
	if len(hash) > 12 {
		return hash[:12]
	}
	return hash
}
