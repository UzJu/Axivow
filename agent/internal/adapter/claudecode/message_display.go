package claudecode

import (
	"unicode/utf8"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// maxTextDeltaBytes 限制 MessageDisplay 单条增量正文进入规范化字段的大小。
// 流式 delta 由后端按 message_id/index 拼接投影，单条超限时截断并在
// field_coverage 标记 truncated，避免事件记录和上传批次被正文撑大。
const maxTextDeltaBytes = 16 << 10

// addMessageDisplayFields 写入 MessageDisplay 的正文增量与消息标识。text_delta
// 有界截断，截断状态由 recordHookEvents 写入 field_coverage；其余字段只在
// 客户端实际提供时出现，避免给其他事件增加空字段噪声。
func addMessageDisplayFields(fields map[string]any, e HookEvent) {
	if e.Delta != "" {
		text, truncated := truncateTextDelta(e.Delta)
		fields["text_delta"] = text
		if truncated {
			// The proto coverage enum has no TRUNCATED state, so the normalized
			// field carries the signal across the gRPC boundary.
			fields["text_delta_truncated"] = true
		}
	}
	addStringField(fields, "message_id", e.MessageID)
	if e.MessageIndex != nil {
		fields["message_index"] = *e.MessageIndex
	}
	if e.Final != nil {
		fields["final"] = *e.Final
	}
}

// truncateTextDelta 把 delta 截到 maxTextDeltaBytes，且不切断 UTF-8 字符；
// 返回截断后的文本与是否发生截断。
func truncateTextDelta(delta string) (string, bool) {
	if len(delta) <= maxTextDeltaBytes {
		return delta, false
	}
	cut := maxTextDeltaBytes
	for cut > 0 && !utf8.RuneStart(delta[cut]) {
		cut--
	}
	return delta[:cut], true
}

// markTextDeltaTruncated 把 text_delta 的覆盖状态从 observed 改为 truncated。
// DLP 只会按字段是否出现标记 observed，不知道 normalize 已按上限截断；这里
// 显式覆盖，避免下游把截断正文当作完整内容。没有 observed 记录时补一条，
// 截断绝不静默发生。
func markTextDeltaTruncated(coverage []runtime.FieldCoverage) []runtime.FieldCoverage {
	const reason = "delta 超过 16 KiB 上限，规范化正文已截断"
	for i := range coverage {
		if coverage[i].Path != "text_delta" {
			continue
		}
		coverage[i].State = runtime.CoverageTruncated
		coverage[i].Reason = reason
		return coverage
	}
	return append(coverage, runtime.FieldCoverage{
		Path:   "text_delta",
		State:  runtime.CoverageTruncated,
		Reason: reason,
	})
}
