package protocol

import (
	"encoding/base64"
	"strings"
	"time"
)

// PageCursor 是 keyset 分页位置：排序时间加唯一 ID，避免同一时间戳的记录
// 在翻页时重复或遗漏。ID 统一用字符串承载，executions 用 UUID，事件表用
// bigserial 的十进制文本。
type PageCursor struct {
	At time.Time
	ID string
}

func (c PageCursor) IsZero() bool { return c.At.IsZero() }

const cursorSeparator = "|"

// EncodePageCursor 生成对调用方不透明的游标（base64url，无填充）。
func EncodePageCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + cursorSeparator + id))
}

// DecodePageCursor 解析游标；空串表示第一页。
func DecodePageCursor(raw string) (PageCursor, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return PageCursor{}, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return PageCursor{}, ErrInvalidCursor
	}
	at, id, ok := strings.Cut(string(decoded), cursorSeparator)
	if !ok || id == "" {
		return PageCursor{}, ErrInvalidCursor
	}
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return PageCursor{}, ErrInvalidCursor
	}
	return PageCursor{At: parsed, ID: id}, nil
}

// TrimPage 把“多取一条”的查询结果裁剪为本页数据；存在额外行时才返回下一页
// 游标。key 取每条记录的排序时间与唯一 ID。
func TrimPage[T any](items []T, limit int, key func(T) PageCursor) ([]T, string) {
	if limit <= 0 || len(items) <= limit {
		return items, ""
	}
	items = items[:limit]
	last := key(items[len(items)-1])
	return items, EncodePageCursor(last.At, last.ID)
}
