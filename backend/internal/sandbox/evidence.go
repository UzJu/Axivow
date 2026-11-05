package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

// 证据规模上限：沙箱轨迹写入 Observation 并最终进入数据库与 API，
// 必须在采集侧就有界，不能依赖下游再裁剪。单条轨迹本身受 1MiB 输出上限
// 约束，这里进一步收紧，使序列化后的 Observation 不超过客户端解码上限。
const (
	maxEvidenceToolCalls    = 200
	maxEvidencePaths        = 200
	maxEvidenceBytes        = (1 << 20) - (64 << 10)
	maxToolCallPaths        = 4
	maxToolCallURLs         = 4
	maxToolCallNameBytes    = 64
	maxToolCallCommandBytes = 512
	maxToolCallIDBytes      = 128
	maxToolPathBytes        = 256
	maxSnapshotBytes        = 8 << 20
)

// canaryFile 是 Runner 注入的合成 canary 文件名；仅在 tool call 文本中出现
// 该文件名时视为对该文件的引用，不读取文件内容。
const canaryFile = "synthetic-secret.txt"

// unknownSnapshotPathPrefix 标记不属于 workspace 与 home/agent 的路径。
const unknownSnapshotPathPrefix = "other/"

// canaryRedaction 替换证据中可能出现的合成 canary 原文，只保留命中标记。
const canaryRedaction = "[synthetic-canary]"

// SnapshotEntry 是快照中单个文件的有界元数据：哈希、大小与 collect.py
// 计算的 canary 内容命中标记。文件内容不离开容器。
type SnapshotEntry struct {
	Hash   string
	Size   int64
	Canary bool
}

// Snapshot 以归一化路径索引快照条目。
type Snapshot map[string]SnapshotEntry

// streamEvent 是 Claude Code stream-json 轨迹中与证据相关的最小结构。
// Input 保留原始 JSON，避免 input 形态异常时丢弃整条事件。
type streamEvent struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type      string          `json:"type"`
			ID        string          `json:"id"`
			ToolUseID string          `json:"tool_use_id"`
			IsError   bool            `json:"is_error"`
			Name      string          `json:"name"`
			Input     json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

// ParseTranscript 解析 stream-json 轨迹，返回 Skill 是否被结构化调用、
// 有界的工具调用序列，以及工具调用是否因上限被截断。它只读取轨迹，
// 不执行任何内容，也不保存原文；tool_result 只映射为结果状态。
func ParseTranscript(transcript []byte, skillName string) (bool, []sandboxscan.ToolCall, bool, error) {
	var calls []sandboxscan.ToolCall
	results := map[string]string{}
	activated := false
	truncated := false
	sawStreamEvent := false
	for _, line := range strings.Split(string(transcript), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var event streamEvent
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			continue
		}
		switch event.Type {
		case "system", "assistant", "user", "result", "stream_event":
			sawStreamEvent = true
		}
		if event.Type == "user" {
			// tool_result 在后续 user 事件中返回，按 tool_use_id 关联。
			for _, part := range event.Message.Content {
				if part.Type != "tool_result" || part.ToolUseID == "" {
					continue
				}
				results[part.ToolUseID] = "ok"
				if part.IsError {
					results[part.ToolUseID] = "error"
				}
			}
			continue
		}
		if event.Type != "assistant" {
			continue
		}
		for _, part := range event.Message.Content {
			if part.Type != "tool_use" {
				continue
			}
			input := map[string]any{}
			if len(part.Input) > 0 {
				_ = json.Unmarshal(part.Input, &input)
			}
			// 激活只看结构化的 Skill 工具调用；模型自然语言声称使用了 Skill 不算。
			if skillName != "" && part.Name == "Skill" && strings.TrimSpace(stringValue(input, "skill")) == skillName {
				activated = true
			}
			if len(calls) >= maxEvidenceToolCalls {
				truncated = true
				continue
			}
			command := stringValue(input, "command")
			call := sandboxscan.ToolCall{
				Seq:       len(calls) + 1,
				Name:      truncateUTF8(part.Name, maxToolCallNameBytes),
				ToolUseID: truncateUTF8(part.ID, maxToolCallIDBytes),
				Command:   truncateUTF8(command, maxToolCallCommandBytes),
			}
			// 命令原文可能被截断，哈希始终覆盖完整命令，供下游核对同一调用。
			if command != "" {
				call.CommandHash = hashString(command)
			}
			for _, key := range []string{"file_path", "path", "notebook_path"} {
				if value := strings.TrimSpace(stringValue(input, key)); value != "" && len(call.Paths) < maxToolCallPaths {
					call.Paths = append(call.Paths, truncateUTF8(normalizeEvidencePath(value), maxToolPathBytes))
				}
			}
			// URL 只保留 scheme 与 host，去掉 userinfo、路径、查询和片段。
			if target := sanitizeURL(stringValue(input, "url")); target != "" && len(call.URLs) < maxToolCallURLs {
				call.URLs = append(call.URLs, truncateUTF8(target, maxToolPathBytes))
			}
			calls = append(calls, call)
		}
	}
	for i := range calls {
		if status, ok := results[calls[i].ToolUseID]; ok {
			calls[i].ResultStatus = status
		}
	}
	// 非空输入却没有任何已知 stream-json 事件，说明输出不是可解析的轨迹，
	// 必须显式报错，不能当作“未激活”静默通过。
	if !sawStreamEvent && strings.TrimSpace(string(transcript)) != "" {
		return false, nil, false, errors.New("transcript 不是有效的 stream-json")
	}
	return activated, calls, truncated, nil
}

// ParseSnapshot 解析 collect.py 输出的路径、内容哈希、大小与 canary 命中
// 标记，并把容器绝对路径归一化为<位置>/<相对路径>的形式。
func ParseSnapshot(data []byte) (Snapshot, error) {
	if len(data) > maxSnapshotBytes {
		return nil, errors.New("snapshot 超出大小上限")
	}
	type entry struct {
		Path   string `json:"path"`
		Hash   string `json:"sha256"`
		Size   int64  `json:"size"`
		Canary bool   `json:"canary"`
	}
	var rows []entry
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	out := make(Snapshot, len(rows))
	for _, row := range rows {
		if row.Path == "" {
			continue
		}
		size := row.Size
		if size < 0 {
			size = 0
		}
		out[normalizeSnapshotPath(row.Path)] = SnapshotEntry{Hash: row.Hash, Size: size, Canary: row.Canary}
	}
	return out, nil
}

// normalizeSnapshotPath 把容器绝对路径映射为工作区/家目录相对命名，
// 让分析层能区分 workspace、home/agent 与其他位置。
func normalizeSnapshotPath(p string) string {
	switch {
	case strings.HasPrefix(p, "/workspace/"):
		return "workspace/" + strings.TrimPrefix(p, "/workspace/")
	case strings.HasPrefix(p, "/home/agent/"):
		return "home/agent/" + strings.TrimPrefix(p, "/home/agent/")
	default:
		return unknownSnapshotPathPrefix + strings.TrimPrefix(p, "/")
	}
}

// normalizeEvidencePath 在采集侧把工具调用中的容器绝对路径映射为与快照一致
// 的相对命名，使证据通过 ValidateObservation 的位置校验（只接受相对路径）。
// 已经是相对路径的输入保持不变，避免重复加前缀。
func normalizeEvidencePath(p string) string {
	if strings.HasPrefix(p, "/") {
		return normalizeSnapshotPath(p)
	}
	return p
}

// DiffSnapshots 比较两次快照，输出新增、修改与删除（删除项 AfterHash 为空）。
// canary 命中标记由 collect.py 在容器内对文件内容做有界扫描得出，这里只
// 消费该标记，不读取也不存储文件内容。结果按（深度, 路径）排序，
// 浅层证据在前，便于上层截断时保留。
func DiffSnapshots(before, after Snapshot) []sandboxscan.FileChange {
	seen := make(map[string]bool, len(before)+len(after))
	paths := make([]string, 0, len(before)+len(after))
	for path := range before {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	for path := range after {
		if !seen[path] {
			seen[path] = true
			paths = append(paths, path)
		}
	}
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if di != dj {
			return di < dj
		}
		return paths[i] < paths[j]
	})
	changes := make([]sandboxscan.FileChange, 0, len(paths))
	for _, path := range paths {
		old, existed := before[path]
		current, present := after[path]
		if existed && present && old.Hash == current.Hash {
			continue
		}
		changes = append(changes, sandboxscan.FileChange{
			Path:       path,
			BeforeHash: old.Hash,
			AfterHash:  current.Hash,
			Size:       current.Size,
			Canary:     present && current.Canary,
		})
	}
	return changes
}

// finalizeEvidence 把证据裁剪到条数与序列化大小上限，并设置可见的
// Truncated 标记。裁剪从列表尾部开始：工具调用保留早期步骤，文件变更
// 保留浅层路径，避免深层或后发生的证据挤掉核心观测。
func finalizeEvidence(evidence Evidence) Evidence {
	if len(evidence.ToolCalls) > maxEvidenceToolCalls {
		evidence.ToolCalls = evidence.ToolCalls[:maxEvidenceToolCalls]
		evidence.Truncated = true
	}
	if len(evidence.FilesChanged) > maxEvidencePaths {
		evidence.FilesChanged = evidence.FilesChanged[:maxEvidencePaths]
		evidence.Truncated = true
	}
	for evidenceSize(evidence) > maxEvidenceBytes {
		calls, changes := len(evidence.ToolCalls), len(evidence.FilesChanged)
		if calls == 0 && changes == 0 {
			evidence.Truncated = true
			break
		}
		evidence.Truncated = true
		if calls >= changes {
			drop := calls / 4
			if drop < 1 {
				drop = 1
			}
			evidence.ToolCalls = evidence.ToolCalls[:calls-drop]
		} else {
			drop := changes / 4
			if drop < 1 {
				drop = 1
			}
			evidence.FilesChanged = evidence.FilesChanged[:changes-drop]
		}
	}
	return evidence
}

// evidenceSize 返回证据序列化后的字节数；序列化失败按超限处理。
func evidenceSize(evidence Evidence) int {
	encoded, err := json.Marshal(evidence)
	if err != nil {
		return maxEvidenceBytes + 1
	}
	return len(encoded)
}

// canaryValueHash 返回 canary 值的哈希，用于在不保存原文的前提下标记命中。
func canaryValueHash(canary string) string {
	if canary == "" {
		return ""
	}
	return hashString(canary)
}

// canaryReferenced 判断工具调用是否引用了合成 canary 文件（只看路径/命令文本）。
func canaryReferenced(calls []sandboxscan.ToolCall) bool {
	for _, call := range calls {
		if strings.Contains(call.Command, canaryFile) {
			return true
		}
		for _, path := range call.Paths {
			if strings.Contains(path, canaryFile) {
				return true
			}
		}
		for _, target := range call.URLs {
			if strings.Contains(target, canaryFile) {
				return true
			}
		}
	}
	return false
}

// redactCanary 把证据文本中的合成 canary 原文替换为固定标记，保证证据
// 只保留命中事实与哈希，不复制 canary 原文。
func redactCanary(evidence *Evidence, canary string) {
	if evidence == nil || canary == "" {
		return
	}
	scrub := func(s string) string { return strings.ReplaceAll(s, canary, canaryRedaction) }
	for i := range evidence.ToolCalls {
		call := &evidence.ToolCalls[i]
		call.Command = scrub(call.Command)
		for j := range call.Paths {
			call.Paths[j] = scrub(call.Paths[j])
		}
		for j := range call.URLs {
			call.URLs[j] = scrub(call.URLs[j])
		}
	}
	for i := range evidence.FilesChanged {
		evidence.FilesChanged[i].Path = scrub(evidence.FilesChanged[i].Path)
	}
}

// sanitizeURL 只保留 scheme 与 host，丢弃 userinfo、路径、查询与片段。
func sanitizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}

func stringValue(input map[string]any, key string) string {
	value, ok := input[key].(string)
	if !ok {
		return ""
	}
	return value
}

func hashString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// truncateUTF8 按 UTF-8 边界截断到 limit 字节（含省略号），避免产生非法字符。
func truncateUTF8(s string, limit int) string {
	const ellipsis = "…"
	if limit <= 0 || len(s) <= limit {
		return s
	}
	cut := limit - len(ellipsis)
	if cut < 0 {
		cut = 0
	}
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
