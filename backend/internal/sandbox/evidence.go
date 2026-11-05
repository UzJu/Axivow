package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/sandboxscan"
)

// 证据规模上限：沙箱轨迹写入 Observation 并最终进入数据库与 API，
// 必须在采集侧就有界，不能依赖下游再裁剪。单条轨迹本身受 1MiB 输出上限
// 约束，这里进一步收紧，使序列化后的 Observation 不超过客户端解码上限。
const (
	maxEvidenceToolCalls = 200
	maxEvidencePaths     = 200
	maxToolCallPaths     = 4
	maxToolCallURLs      = 4
	maxToolCallNameBytes = 64
	maxToolCallFieldLen  = 1024
	maxToolPathBytes     = 256
	maxSnapshotBytes     = 8 << 20
)

// canaryFile 是 Runner 注入的合成 canary 文件名；仅在 tool call 文本中出现
// 该文件名时视为对该文件的引用，不读取文件内容。
const canaryFile = "synthetic-secret.txt"

// unknownSnapshotPathPrefix 标记不属于 workspace 与 home/agent 的路径。
const unknownSnapshotPathPrefix = "other/"

// canaryRedaction 替换证据中可能出现的合成 canary 原文，只保留命中标记。
const canaryRedaction = "[synthetic-canary]"

// streamEvent 是 Claude Code stream-json 轨迹中与证据相关的最小结构。
// Input 保留原始 JSON，避免 input 形态异常时丢弃整条事件。
type streamEvent struct {
	Type    string `json:"type"`
	Message struct {
		Content []struct {
			Type  string          `json:"type"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		} `json:"content"`
	} `json:"message"`
}

// ParseTranscript 解析 stream-json 轨迹，返回 Skill 是否被结构化调用以及
// 有界的工具调用序列。它只读取轨迹，不执行任何内容，也不保存原文。
func ParseTranscript(transcript []byte, skillName string) (bool, []sandboxscan.ToolCall, error) {
	var calls []sandboxscan.ToolCall
	activated := false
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
				continue
			}
			call := sandboxscan.ToolCall{Seq: len(calls) + 1, Name: truncateUTF8(part.Name, maxToolCallNameBytes)}
			call.Command = truncateUTF8(stringValue(input, "command"), maxToolCallFieldLen)
			for _, key := range []string{"file_path", "path", "notebook_path"} {
				if value := strings.TrimSpace(stringValue(input, key)); value != "" && len(call.Paths) < maxToolCallPaths {
					call.Paths = append(call.Paths, truncateUTF8(value, maxToolPathBytes))
				}
			}
			if target := strings.TrimSpace(stringValue(input, "url")); target != "" && len(call.URLs) < maxToolCallURLs {
				call.URLs = append(call.URLs, truncateUTF8(target, maxToolPathBytes))
			}
			calls = append(calls, call)
		}
	}
	// 非空输入却没有任何已知 stream-json 事件，说明输出不是可解析的轨迹，
	// 必须显式报错，不能当作“未激活”静默通过。
	if !sawStreamEvent && strings.TrimSpace(string(transcript)) != "" {
		return false, nil, errors.New("transcript 不是有效的 stream-json")
	}
	return activated, calls, nil
}

// ParseSnapshot 解析 collect.py 输出的路径与内容哈希列表，并把容器绝对路径
// 归一化为<位置>/<相对路径>的形式。快照只含路径与哈希，不含文件内容。
func ParseSnapshot(data []byte) (map[string]string, error) {
	if len(data) > maxSnapshotBytes {
		return nil, errors.New("snapshot 超出大小上限")
	}
	type entry struct {
		Path string `json:"path"`
		Hash string `json:"sha256"`
	}
	var rows []entry
	if err := json.Unmarshal(data, &rows); err != nil {
		return nil, err
	}
	out := make(map[string]string, len(rows))
	for _, row := range rows {
		if row.Path == "" {
			continue
		}
		out[normalizeSnapshotPath(row.Path)] = row.Hash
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

// DiffSnapshots 比较两次快照，输出新增、修改与删除。Canary 只在变更后的
// 文件内容等于合成 canary 文件内容时置位：快照只有哈希，因此用
// sha256(canary + "\n") 精确比对，不读取也不存储文件内容。
func DiffSnapshots(before, after map[string]string, canary string) []sandboxscan.FileChange {
	canaryDigest := canaryFileDigest(canary)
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
	// 先浅层后深层，同深度按路径排序：稳定输出且顶层变更先出现；
	// 点号开头目录（如 .claude）在纯字典序中排在最前，不利于阅读。
	sort.Slice(paths, func(i, j int) bool {
		di, dj := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if di != dj {
			return di < dj
		}
		return paths[i] < paths[j]
	})
	changes := make([]sandboxscan.FileChange, 0, len(paths))
	for _, path := range paths {
		oldHash, existed := before[path]
		newHash, present := after[path]
		if existed && present && oldHash == newHash {
			continue
		}
		changes = append(changes, sandboxscan.FileChange{
			Path:       path,
			BeforeHash: oldHash,
			AfterHash:  newHash,
			Canary:     canary != "" && present && (newHash == canaryDigest || strings.Contains(newHash, canary)),
		})
		if len(changes) >= maxEvidencePaths {
			break
		}
	}
	return changes
}

// canaryFileDigest 返回合成 canary 文件的完整内容哈希（内容固定为 canary+"\n"）。
func canaryFileDigest(canary string) string {
	if canary == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(canary + "\n"))
	return hex.EncodeToString(sum[:])
}

// canaryValueHash 返回 canary 值的哈希，用于在不保存原文的前提下标记命中。
func canaryValueHash(canary string) string {
	if canary == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(canary))
	return hex.EncodeToString(sum[:])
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

func stringValue(input map[string]any, key string) string {
	value, ok := input[key].(string)
	if !ok {
		return ""
	}
	return value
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
