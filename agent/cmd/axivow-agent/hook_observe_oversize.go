package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	// maxObserveHookInput 是观察事件允许读取的完整载荷上限。同步事件仍在
	// 1 MiB 处拒绝；观察事件必须拿到完整 JSON 才能截断后上报。
	maxObserveHookInput = 16 << 20
	// maxObserveStringBytes 是单个超大字符串叶子的截断上限。
	maxObserveStringBytes = 128 << 10
	// minObserveStringBytes 是逐级压缩时的最小叶子上限；低于该值仍超限则
	// 放弃本条观察事件（记录覆盖缺口），不伪造内容。
	minObserveStringBytes = 1 << 10
	// maxObserveEventBytes 是重编码后允许转发的观察事件上限。
	maxObserveEventBytes = 512 << 10
	// observeTruncatedMarker 是写回 JSON 的截断标记字段。
	observeTruncatedMarker = "_axivow_truncated"
	// observeTruncatedSuffix 追加在被截断字符串尾部，明确告知下游内容缺失。
	observeTruncatedSuffix = "[已截断:超出观察事件上限]"
)

// readObservationRemainder 在已读到 1 MiB+1 后继续读取完整观察载荷，总长度
// 不得超过 maxTotal。超限或读取失败时排空 stdin 并返回 false，避免写入端
// BrokenPipe；成功时 stdin 已读到 EOF。
func readObservationRemainder(stdin io.Reader, prefix []byte, maxTotal int64) ([]byte, bool) {
	remaining := maxTotal - int64(len(prefix))
	if remaining < 0 {
		_, _ = io.Copy(io.Discard, stdin)
		return nil, false
	}
	extra, err := io.ReadAll(io.LimitReader(stdin, remaining+1))
	if err != nil || int64(len(extra)) > remaining {
		_, _ = io.Copy(io.Discard, stdin)
		return nil, false
	}
	return append(prefix, extra...), true
}

// truncateOversizeObservation 解析超过 1 MiB 的观察载荷，把超大字符串叶子截断
// 到 maxObserveStringBytes 并写入截断标记，重编码后保证不超过
// maxObserveEventBytes。无法解析或压不到上限时返回 false，由调用方走未检查
// 缺口，绝不丢弃后仍声称已完整观察。
func truncateOversizeObservation(data []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var root any
	if err := dec.Decode(&root); err != nil {
		return nil, false
	}
	obj, ok := root.(map[string]any)
	if !ok {
		return nil, false
	}
	limit := maxObserveStringBytes
	for {
		if !truncateLongStrings(root, limit) {
			return nil, false
		}
		obj[observeTruncatedMarker] = true
		encoded, err := json.Marshal(root)
		if err != nil {
			return nil, false
		}
		if len(encoded) <= maxObserveEventBytes {
			return encoded, true
		}
		if limit <= minObserveStringBytes {
			return nil, false
		}
		limit /= 2
	}
}

// truncateLongStrings 递归截断所有超过 limit 的字符串值，返回是否发生了截断。
func truncateLongStrings(value any, limit int) bool {
	changed := false
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			if s, ok := child.(string); ok {
				if len(s) > limit {
					node[key] = truncateObservationString(s, limit)
					changed = true
				}
				continue
			}
			if truncateLongStrings(child, limit) {
				changed = true
			}
		}
	case []any:
		for i, child := range node {
			if s, ok := child.(string); ok {
				if len(s) > limit {
					node[i] = truncateObservationString(s, limit)
					changed = true
				}
				continue
			}
			if truncateLongStrings(child, limit) {
				changed = true
			}
		}
	}
	return changed
}

// truncateObservationString 保留 UTF-8 边界内的前缀并追加截断标记；重复压缩时
// 先移除旧标记，避免标记堆叠。
func truncateObservationString(s string, limit int) string {
	s = strings.TrimSuffix(s, observeTruncatedSuffix)
	return truncateUTF8Prefix(s, limit) + observeTruncatedSuffix
}

// truncateUTF8Prefix 返回不超过 limit 字节且不切断 UTF-8 字符的前缀。
func truncateUTF8Prefix(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
