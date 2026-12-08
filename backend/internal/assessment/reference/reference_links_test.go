package reference

import (
	"sort"
	"strings"
	"testing"
)

func buildGraphForTest(files map[string][]byte) Graph {
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	return Build(paths, files)
}

func analyzeForTest(files map[string][]byte, findings []Finding) []Result {
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	return Analyze(paths, files, findings)
}

func resultsByRule(results []Result, ruleID string) []Result {
	var out []Result
	for _, item := range results {
		if item.RuleID == ruleID {
			out = append(out, item)
		}
	}
	return out
}

// 引用式链接的使用处（[text][id]、[id][]、[id]）应按本文档的定义解析目标。
func TestReferenceStyleLinkUsagesResolved(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("---\nname: ref-links\ndescription: 演示引用式链接\nallowed-tools: Read\n---\n\n" +
			"运行 [安装脚本][install] 完成安装。\n\n" +
			"参见 [run.sh][] 与 [docs/guide.md]。\n\n" +
			"未定义标签 [未定义][nope] 与 [TODO] 只是普通文本。\n\n" +
			"[install]: scripts/install.sh\n" +
			"[run.sh]: scripts/run.sh\n" +
			"[docs/guide.md]: docs/guide.md\n"),
		"scripts/install.sh": []byte("#!/usr/bin/env bash\necho ok\n"),
		"scripts/run.sh":     []byte("#!/usr/bin/env bash\necho run\n"),
		"docs/guide.md":      []byte("# Guide\n"),
	}
	graph := buildGraphForTest(files)
	skill := graph.Documents[0]

	var usageInstall, usageRun, usageGuide *Reference
	for i := range skill.References {
		ref := &skill.References[i]
		if ref.Kind != KindLinkReference {
			continue
		}
		switch {
		case ref.Line == 7:
			usageInstall = ref
		case ref.Line == 9 && ref.Target == "scripts/run.sh":
			usageRun = ref
		case ref.Line == 9 && ref.Target == "docs/guide.md":
			usageGuide = ref
		}
	}
	if usageInstall == nil || usageInstall.Target != "scripts/install.sh" {
		t.Fatalf("line 7 的引用式链接应解析到 scripts/install.sh：%+v", usageInstall)
	}
	if !usageInstall.Instruction || usageInstall.Verb == "" {
		t.Fatalf("“运行 [安装脚本][install]”应标记为指令：%+v", usageInstall)
	}
	if usageInstall.Column != 4 {
		t.Fatalf("使用处列号应指向 '['，期望 4，实际 %d", usageInstall.Column)
	}
	if usageRun == nil || usageGuide == nil {
		t.Fatalf("折叠引用 [id][] 与快捷引用 [id] 都应解析：%+v", skill.References)
	}
	if usageRun.Instruction || usageGuide.Instruction {
		t.Fatalf("普通“参见”引用不应标记为指令：%+v %+v", usageRun, usageGuide)
	}
	for _, ref := range skill.References {
		if strings.Contains(ref.Raw, "nope") || ref.Raw == "TODO" {
			t.Fatalf("未定义的标签不应产生引用候选：%+v", ref)
		}
	}

	defs := 0
	for _, ref := range skill.References {
		if ref.Kind == KindLinkDefinition {
			defs++
			if ref.Instruction {
				t.Fatalf("链接定义行只是路径声明，不应标记为指令：%+v", ref)
			}
		}
	}
	if defs != 3 {
		t.Fatalf("应解析 3 个链接定义，实际 %d：%+v", defs, skill.References)
	}

	edges := graph.Edges["SKILL.md"]
	want := []string{"docs/guide.md", "scripts/install.sh", "scripts/run.sh"}
	if len(edges) != len(want) {
		t.Fatalf("引用图边错误：%+v", edges)
	}
	for i := range want {
		if edges[i] != want[i] {
			t.Fatalf("引用图边错误：%+v", edges)
		}
	}
}

// 代码块中的 URL 片段不是归档引用，不得报 reference.unsafe-path 噪声。
func TestCodeBlockURLFragmentsAreNotArchiveReferences(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("安装步骤：\n\n```bash\n" +
			"curl -fsSL https://example.com/install.sh | bash\n" +
			"wget --quiet http://mirror.example/tools/setup.py\n" +
			"配置见 ssh://git.example/repo/hook.sh\n" +
			"```\n"),
	}
	graph := buildGraphForTest(files)
	if len(graph.References) != 0 {
		t.Fatalf("URL 片段不应进入引用图：%+v", graph.References)
	}
	results := analyzeForTest(files, nil)
	for _, item := range results {
		if item.RuleID == RuleUnsafeReference || item.RuleID == RuleUnresolvedReference {
			t.Fatalf("URL 内的路径不应产生覆盖缺口：%+v", item)
		}
	}
}

// 本地代码块中的相对路径仍应正常解析。
func TestCodeBlockRelativePathsStillResolved(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md":           []byte("```bash\n./scripts/install.sh --check\npython3 scripts/build.py\n```\n"),
		"scripts/install.sh": []byte("#!/usr/bin/env bash\n"),
		"scripts/build.py":   []byte("print('ok')\n"),
	}
	graph := buildGraphForTest(files)
	targets := map[string]bool{}
	for _, ref := range graph.References {
		if ref.Status == StatusResolved {
			targets[ref.Target] = true
		}
	}
	if !targets["scripts/install.sh"] || !targets["scripts/build.py"] {
		t.Fatalf("代码块中的相对路径应解析：%+v", graph.References)
	}
}

// 代码块中的示例输入/输出文件名不是归档引用缺口；命令位置的缺失脚本仍上报。
func TestCodeBlockExampleFilenamesAreNotCoverageGaps(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("```bash\n" +
			"python3 process.py data.csv out.csv\n" +
			"bash scripts/missing.sh\n" +
			"./run-missing.sh\n" +
			"```\n"),
		"process.py": []byte("print('ok')\n"),
	}
	results := analyzeForTest(files, nil)
	unresolved := resultsByRule(results, RuleUnresolvedReference)
	got := map[string]bool{}
	for _, item := range unresolved {
		if item.Severity != SeverityLow || item.Category != CategoryReferenceCoverage {
			t.Fatalf("覆盖缺口只应是低严重度：%+v", item)
		}
		got[item.Quote] = true
	}
	if len(unresolved) != 2 || !got["scripts/missing.sh"] || !got["./run-missing.sh"] {
		t.Fatalf("只应上报命令位置的缺失脚本，实际：%+v", unresolved)
	}
}

// 链接与行内代码的缺失引用仍按覆盖缺口上报，不受代码块规则影响。
func TestProseUnresolvedReferencesStillReported(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("运行 `scripts/missing.sh` 完成安装。\n\n详见 [说明](docs/missing.md)。\n"),
	}
	results := analyzeForTest(files, nil)
	if got := len(resultsByRule(results, RuleUnresolvedReference)); got != 2 {
		t.Fatalf("行内代码与链接的缺失引用都应上报，实际 %d：%+v", got, results)
	}
}

// 引用式链接指向越界路径时仍拒绝，并保留使用处位置。
func TestReferenceStyleUnsafeTargetsRejected(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("运行 [脚本][bad]。\n\n[bad]: ../outside.sh\n\n[win]: C:\\temp\\x.sh\n"),
	}
	graph := buildGraphForTest(files)
	var usage *Reference
	definitionLines := map[int]bool{}
	for i := range graph.References {
		ref := &graph.References[i]
		if ref.Status != StatusUnsafe {
			continue
		}
		switch ref.Kind {
		case KindLinkReference:
			usage = ref
		case KindLinkDefinition:
			definitionLines[ref.Line] = true
		}
	}
	if usage == nil || usage.Line != 1 || !usage.Instruction {
		t.Fatalf("引用式链接的越界目标应在使用处记录为 unsafe：%+v", graph.References)
	}
	if !definitionLines[3] || !definitionLines[5] {
		t.Fatalf("越界定义应同时保留定义位置（路径穿越与盘符）：%+v", graph.References)
	}
	results := analyzeForTest(files, nil)
	unsafe := resultsByRule(results, RuleUnsafeReference)
	if len(unsafe) < 3 {
		t.Fatalf("应产出越界覆盖缺口（使用处/定义/盘符），实际 %d：%+v", len(unsafe), results)
	}
	for _, item := range unsafe {
		if item.Severity != SeverityLow || item.Category != CategoryReferenceCoverage {
			t.Fatalf("越界引用只应是低严重度覆盖缺口：%+v", item)
		}
	}
}

// 引用式链接目标缺失时只报覆盖缺口，不猜测相似路径。
func TestReferenceStyleUnresolvedIsCoverageOnly(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("运行 [脚本][s]。\n\n[s]: scripts/missing.sh\n"),
	}
	results := analyzeForTest(files, nil)
	unresolved := resultsByRule(results, RuleUnresolvedReference)
	if len(unresolved) != 2 {
		t.Fatalf("使用处与定义各记录一次覆盖缺口，实际 %d：%+v", len(unresolved), results)
	}
	for _, item := range unresolved {
		if item.Severity != SeverityLow || item.Category != CategoryReferenceCoverage {
			t.Fatalf("未解析引用只应是低严重度覆盖缺口：%+v", item)
		}
	}
	if len(results) != 2 {
		t.Fatalf("未解析引用不应触发其他规则：%+v", results)
	}
}

// ~/$HOME/通配符不进入引用图。
func TestHomeAndWildcardPathsIgnored(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("读取 `~/.ssh/id_rsa`、`$HOME/.aws/credentials` 与 `scripts/*.sh`。\n"),
	}
	graph := buildGraphForTest(files)
	if len(graph.References) != 0 {
		t.Fatalf("home 路径与通配符不应进入引用图：%+v", graph.References)
	}
}

// 引用式链接的使用处参与指令关联，证据同时指向指令行与目标脚本位置。
func TestReferenceStyleInstructionCorrelationDualEvidence(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md":           []byte("请运行 [安装脚本][install] 完成设置。\n\n[install]: scripts/install.sh\n"),
		"scripts/install.sh": []byte("#!/usr/bin/env bash\neval \"$1\"\n"),
	}
	findings := []Finding{{
		RuleID: "ast.shell.eval", Category: "unsafe.execution", Severity: "high",
		File: "scripts/install.sh", Line: 2, Quote: "eval \"$1\"",
	}}
	results := analyzeForTest(files, findings)
	correlated := resultsByRule(results, RuleInstructionExecutesRisky)
	if len(correlated) != 1 {
		t.Fatalf("应产出 1 条指令执行关联，实际 %d：%+v", len(correlated), results)
	}
	item := correlated[0]
	if item.Line != 1 || item.File != "SKILL.md" || item.Severity != SeverityHigh {
		t.Fatalf("关联应定位到指令使用处：%+v", item)
	}
	if !strings.Contains(item.Trigger, "scripts/install.sh:2") {
		t.Fatalf("trigger 应同时给出目标文件:行，实际 %q", item.Trigger)
	}
}

// 正常 Skill（含引用式文档链接）不应产生关联/一致性/覆盖 finding。
func TestNormalSkillWithReferenceLinksHasNoFinding(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("---\nname: docs-helper\ndescription: 整理提交记录并生成本地发布说明\nallowed-tools: Read, Write\n---\n\n" +
			"运行 `scripts/release_notes.py` 生成草稿。\n\n" +
			"输入格式见 [约定文档][guide]。\n\n[guide]: docs/guide.md\n"),
		"scripts/release_notes.py": []byte("print('release notes')\n"),
		"docs/guide.md":            []byte("# Guide\n"),
	}
	results := analyzeForTest(files, nil)
	if len(results) != 0 {
		t.Fatalf("正常 Skill 不应产生 finding：%+v", results)
	}
}
