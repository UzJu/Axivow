package assessment

import (
	"context"
	"errors"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment/astscan"
)

func TestBuildASTViewWrapsArchiveFiles(t *testing.T) {
	files := map[string][]byte{
		"run.py":   []byte("import os\nos.system(input())\n"),
		"run.rb":   []byte("puts 1\n"),
		"empty.py": []byte("  \n"),
	}
	view, err := BuildASTView(context.Background(), files, "run.py", 2, 4)
	if err != nil {
		t.Fatal(err)
	}
	if view.Language != "python" || len(view.Nodes) == 0 || view.FocusNodeID == "" {
		t.Fatalf("AST 子图错误：%+v", view)
	}
	if _, err := BuildASTView(context.Background(), files, "missing.py", 0, 3); !errors.Is(err, ErrASTFileNotFound) {
		t.Fatalf("缺失文件应返回 ErrASTFileNotFound，实际 %v", err)
	}
	if _, err := BuildASTView(context.Background(), files, "run.rb", 0, 3); !errors.Is(err, astscan.ErrViewUnsupported) {
		t.Fatalf("不支持语言应返回 ErrViewUnsupported，实际 %v", err)
	}
	empty, err := BuildASTView(context.Background(), files, "empty.py", 0, 3)
	if err != nil || len(empty.Nodes) != 0 {
		t.Fatalf("空文件应返回空图：%+v %v", empty, err)
	}
}
