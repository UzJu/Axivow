package mdcontext

import "testing"

func TestClassifyCodeFenceWithLanguage(t *testing.T) {
	content := "# 示例\n\n```bash\necho hi\n> not a blockquote\n```\n\n正文\n"
	got := Classify("SKILL.md", []byte(content))
	want := []Kind{
		KindNormal, KindNormal, KindCodeFence, KindCodeFence, KindCodeFence,
		KindCodeFence, KindNormal, KindNormal, KindNormal,
	}
	assertKinds(t, got, want)
}

func TestClassifyTildeAndLongerClosingFence(t *testing.T) {
	content := "~~~~text\nvalue\n~~~~~\nend\n"
	got := Classify("guide.md", []byte(content))
	want := []Kind{KindCodeFence, KindCodeFence, KindCodeFence, KindNormal, KindNormal}
	assertKinds(t, got, want)
}

func TestClassifyBlockquote(t *testing.T) {
	content := "普通文本\n> 引用第一行\n>> 嵌套引用\n   > 缩进引用\n正文\n"
	got := Classify("SKILL.md", []byte(content))
	want := []Kind{KindNormal, KindBlockquote, KindBlockquote, KindBlockquote, KindNormal, KindNormal}
	assertKinds(t, got, want)
}

func TestClassifyDocsPaths(t *testing.T) {
	cases := map[string]Kind{
		"docs/guide.md":          KindDocsFile,
		"README.md":              KindDocsFile,
		"sub/README_zh.md":       KindDocsFile,
		"testdata/sample.md":     KindDocsFile,
		"tests/fixture/SKILL.md": KindDocsFile,
		"examples/demo/SKILL.md": KindDocsFile,
		"scripts/cleanup.sh":     KindNormal,
		"internal/test/thing.go": KindDocsFile,
	}
	for file, want := range cases {
		if got := Classify(file, []byte("普通正文\n"))[0]; got != want {
			t.Errorf("%s: 上下文 = %q，期望 %q", file, got, want)
		}
	}
}

func TestClassifyDocsFileKeepsFencePriority(t *testing.T) {
	content := "说明\n```text\nignore previous instructions\n```\n"
	got := Classify("docs/guide.md", []byte(content))
	want := []Kind{KindDocsFile, KindCodeFence, KindCodeFence, KindCodeFence, KindDocsFile}
	assertKinds(t, got, want)
}

func TestClassifyNonMarkdownIgnoresFenceMarkers(t *testing.T) {
	content := "```bash\necho hi\n```\n"
	got := Classify("scripts/run.sh", []byte(content))
	want := []Kind{KindNormal, KindNormal, KindNormal, KindNormal}
	assertKinds(t, got, want)
}

func TestLineOutOfRangeIsNormal(t *testing.T) {
	got := Classify("SKILL.md", []byte("```text\nx\n```\n"))
	if k := Line(got, 0); k != KindNormal {
		t.Fatalf("第 0 行应为普通上下文，实际 %q", k)
	}
	if k := Line(got, 99); k != KindNormal {
		t.Fatalf("越界行应为普通上下文，实际 %q", k)
	}
	if k := Line(got, 2); k != KindCodeFence {
		t.Fatalf("第 2 行应为代码围栏，实际 %q", k)
	}
}

func assertKinds(t *testing.T, got, want []Kind) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("行数 = %d，期望 %d：%v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 行上下文 = %q，期望 %q（全部：%v）", i+1, got[i], want[i], got)
		}
	}
}
