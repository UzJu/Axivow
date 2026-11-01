package assessment

import (
	"context"
	"errors"

	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
)

// ErrASTFileNotFound 表示请求的文件不在该 Skill 归档内。
var ErrASTFileNotFound = errors.New("assessment: file not found in archive")

// BuildASTView 从已读取的归档文件构建单个文件的按需 AST 子图。
// 只解析文本，不执行 Skill；不支持语言与解析失败由 astscan 返回明确错误。
func BuildASTView(ctx context.Context, files map[string][]byte, file string, focusLine, depth int) (astscan.Subgraph, error) {
	content, ok := files[file]
	if !ok {
		return astscan.Subgraph{}, ErrASTFileNotFound
	}
	return astscan.Default().ExportView(ctx, file, content, astscan.ViewOptions{
		FocusLine: focusLine,
		Depth:     depth,
	})
}
