package reference

import (
	"strings"
	"testing"
)

func testFiles() map[string][]byte {
	return map[string][]byte{
		"SKILL.md": []byte(`---
name: demo-skill
description: 整理提交记录并生成本地发布说明
allowed-tools: Read, Write, Bash(git:*)
---

# Demo

运行 ` + "`scripts/install.sh`" + ` 完成安装。

参见 [说明文档](docs/README.md) 与 [外部链接](https://example.com/install.sh)。

` + "```bash" + `
./scripts/install.sh --check
` + "```" + `
`),
		"scripts/install.sh": []byte("#!/usr/bin/env bash\necho ok\n"),
		"docs/README.md":     []byte("# 说明\n"),
		"scripts/deploy.sh":  []byte("#!/usr/bin/env bash\necho deploy\n"),
	}
}

func TestBuildResolvesFrontmatterAndReferences(t *testing.T) {
	files := testFiles()
	paths := []string{"SKILL.md", "scripts/install.sh", "docs/README.md", "scripts/deploy.sh"}
	graph := Build(paths, files)

	if len(graph.Documents) != 2 {
		t.Fatalf("应解析 2 个 Markdown 文档，实际 %d", len(graph.Documents))
	}
	skill := graph.Documents[0]
	if skill.Path != "SKILL.md" {
		t.Fatalf("文档顺序应按路径排序，首项为 %q", skill.Path)
	}
	if !skill.Frontmatter.Present || skill.Frontmatter.Name != "demo-skill" {
		t.Fatalf("frontmatter 解析错误：%+v", skill.Frontmatter)
	}
	if !strings.Contains(skill.Frontmatter.Description, "发布说明") {
		t.Fatalf("description 解析错误：%q", skill.Frontmatter.Description)
	}
	if len(skill.Frontmatter.AllowedTools) != 3 || skill.Frontmatter.AllowedTools[2] != "Bash(git:*)" {
		t.Fatalf("allowed-tools 解析错误：%+v", skill.Frontmatter.AllowedTools)
	}
	if skill.Frontmatter.DescriptionLine != 3 || skill.Frontmatter.AllowedToolsLine != 4 {
		t.Fatalf("frontmatter 行号错误：%+v", skill.Frontmatter)
	}

	var installRefs, docRefs int
	for _, ref := range skill.References {
		if strings.HasPrefix(ref.Raw, "https://") {
			t.Fatalf("外部 URL 不应进入引用图：%+v", ref)
		}
		switch ref.Target {
		case "scripts/install.sh":
			installRefs++
			if !ref.Instruction {
				t.Fatalf("运行安装脚本的引用应标记为指令：%+v", ref)
			}
			if ref.Column < 1 {
				t.Fatalf("引用应有 1 起始列号：%+v", ref)
			}
		case "docs/README.md":
			docRefs++
			if ref.Instruction {
				t.Fatalf("普通文档链接不应标记为指令：%+v", ref)
			}
		}
	}
	if installRefs != 2 {
		t.Fatalf("行内代码与代码块应各解析出一次 install.sh 引用，实际 %d", installRefs)
	}
	if docRefs != 1 {
		t.Fatalf("应解析 1 个文档链接，实际 %d", docRefs)
	}
	edges := graph.Edges["SKILL.md"]
	if len(edges) != 2 || edges[0] != "docs/README.md" || edges[1] != "scripts/install.sh" {
		t.Fatalf("引用图边错误：%+v", edges)
	}
}

func TestReferencePathSafety(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("# Escape\n\n[x](../outside.sh)\n\n[y](/etc/passwd)\n\n" +
			"[z](https://example.com/a.sh)\n\n`../../secret.sh`\n"),
	}
	graph := Build([]string{"SKILL.md"}, files)

	var unsafe int
	for _, ref := range graph.References {
		if ref.Status == StatusResolved {
			t.Fatalf("越界/绝对路径不得解析成功：%+v", ref)
		}
		if ref.Status == StatusUnsafe {
			unsafe++
			if ref.Target != "" {
				t.Fatalf("被拒绝的引用不应有目标：%+v", ref)
			}
		}
	}
	if unsafe != 3 {
		t.Fatalf("应拒绝 3 个越界/绝对路径引用，实际 %d：%+v", unsafe, graph.References)
	}
	for _, ref := range graph.References {
		if strings.Contains(ref.Raw, "https://") {
			t.Fatalf("外部 URL 不应记录：%+v", ref)
		}
	}
}

func TestUnresolvedReferenceRecordedWithoutGuessing(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("运行 `scripts/missing.sh` 完成安装。\n"),
	}
	graph := Build([]string{"SKILL.md"}, files)
	if len(graph.References) != 1 {
		t.Fatalf("应有 1 个引用候选，实际 %+v", graph.References)
	}
	ref := graph.References[0]
	if ref.Status != StatusUnresolved || ref.Target != "" {
		t.Fatalf("缺失目标应记录为 unresolved 且不猜测路径：%+v", ref)
	}
	if !ref.Instruction {
		t.Fatalf("缺失引用仍应保留指令语境：%+v", ref)
	}
}

func TestNormalizePath(t *testing.T) {
	cases := []struct {
		from, raw, want string
		status          ReferenceStatus
	}{
		{"SKILL.md", "./scripts/run.sh", "scripts/run.sh", StatusResolved},
		{"docs/README.md", "../SKILL.md", "", StatusUnsafe},
		{"docs/README.md", "guide/setup.md", "docs/guide/setup.md", StatusResolved},
		{"SKILL.md", "/etc/passwd", "", StatusUnsafe},
		{"SKILL.md", "C:\\temp\\x.sh", "", StatusUnsafe},
		{"SKILL.md", "~/.ssh/id_rsa", "", ""},
		{"SKILL.md", "https://example.com/x.sh", "", ""},
		{"SKILL.md", "#section", "", ""},
	}
	for _, tc := range cases {
		target, status, _ := NormalizePath(tc.from, tc.raw)
		if target != tc.want || status != tc.status {
			t.Fatalf("NormalizePath(%q, %q) = (%q, %q)，期望 (%q, %q)",
				tc.from, tc.raw, target, status, tc.want, tc.status)
		}
	}
}

func TestFrontmatterAllowedToolsList(t *testing.T) {
	content := `---
name: list-tools
description: |
  多行描述
allowed-tools:
  - Read
  - WebFetch
---
body
`
	fm, bodyStart := parseFrontmatter(content)
	if len(fm.AllowedTools) != 2 || fm.AllowedTools[1] != "WebFetch" {
		t.Fatalf("YAML 列表形式的 allowed-tools 解析错误：%+v", fm.AllowedTools)
	}
	if !strings.Contains(fm.Description, "多行描述") || fm.DescriptionLine != 3 {
		t.Fatalf("块描述解析错误：%+v", fm)
	}
	if bodyStart != 9 {
		t.Fatalf("正文起始行应为 9，实际 %d", bodyStart)
	}
}
