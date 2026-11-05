package assessment

import (
	"fmt"
	"strings"
	"testing"
)

func intPtr(value int) *int { return &value }

func structureNodeByID(graph SkillStructure, id string) (StructureNode, bool) {
	for _, node := range graph.Nodes {
		if node.ID == id {
			return node, true
		}
	}
	return StructureNode{}, false
}

func structureHasEdge(graph SkillStructure, source, target, kind string) bool {
	for _, edge := range graph.Edges {
		if edge.Source == source && edge.Target == target && edge.Kind == kind {
			return true
		}
	}
	return false
}

func TestBuildStructureReferencesAndFindings(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md":          []byte("# Demo\n\nRun `scripts/run.py` for details.\n"),
		"scripts/run.py":    []byte("import os\nos.system(input())\n"),
		"notes/todo.md":     []byte("nothing here\n"),
		"scripts/README.md": []byte("See [run](run.py).\n"),
		"assets/ignore.md":  []byte("nothing here\n"),
	}
	findings := []Finding{
		{
			ID: "f-high", ContentHash: "hash-1", File: "scripts/run.py", Line: intPtr(2),
			Category: "unsafe.execution", Severity: SeverityHigh, RuleID: "ast.python.os-system",
		},
		{
			ID: "f-medium", ContentHash: "hash-1", File: "SKILL.md", Line: intPtr(3),
			Category: "instruction.override", Severity: SeverityMedium, RuleID: "instruction.ignore-safety",
		},
		{
			ID: "f-other-version", ContentHash: "hash-2", File: "scripts/run.py", Line: intPtr(1),
			Category: "unsafe.execution", Severity: SeverityCritical, RuleID: "ast.python.exec-code",
		},
	}

	graph := BuildStructure("hash-1", files, findings)
	if graph.ContentHash != "hash-1" || graph.Truncated {
		t.Fatalf("结构图基本信息错误：%+v", graph)
	}
	root, ok := structureNodeByID(graph, "skill:SKILL.md")
	if !ok || root.Kind != "skill" || root.File != "SKILL.md" || root.Line != nil {
		t.Fatalf("skill 根节点错误：%+v", root)
	}
	script, ok := structureNodeByID(graph, "file:scripts/run.py")
	if !ok || script.Kind != "script" || script.Language != "python" {
		t.Fatalf("脚本节点错误：%+v", script)
	}
	finding, ok := structureNodeByID(graph, "finding:f-high")
	if !ok || finding.FindingID != "f-high" || finding.Severity != "high" || finding.Line == nil || *finding.Line != 2 {
		t.Fatalf("finding 节点错误：%+v", finding)
	}
	if !strings.Contains(finding.Label, "unsafe.execution") {
		t.Fatalf("finding 标签缺少类别：%q", finding.Label)
	}
	if _, ok := structureNodeByID(graph, "finding:f-other-version"); ok {
		t.Fatal("其他内容哈希的 finding 不应进入结构图")
	}
	if !structureHasEdge(graph, "skill:SKILL.md", "file:scripts/run.py", "reference") {
		t.Fatalf("缺少 SKILL.md → 脚本 引用边：%+v", graph.Edges)
	}
	if !structureHasEdge(graph, "file:scripts/README.md", "file:scripts/run.py", "reference") {
		t.Fatalf("缺少归档内 Markdown 引用边：%+v", graph.Edges)
	}
	if !structureHasEdge(graph, "file:scripts/run.py", "finding:f-high", "finding") {
		t.Fatalf("缺少 文件 → finding 边：%+v", graph.Edges)
	}
	if !structureHasEdge(graph, "skill:SKILL.md", "finding:f-medium", "finding") {
		t.Fatalf("根文档 finding 应连接 skill 节点：%+v", graph.Edges)
	}
}

func TestBuildStructureOnlyUsesArchiveReferences(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md":        []byte("# Demo\n\nRun `../../etc/passwd` and `/tmp/evil.sh`, then `scripts/safe.sh`.\n"),
		"scripts/safe.sh": []byte("echo ok\n"),
	}
	graph := BuildStructure("hash", files, nil)
	for _, node := range graph.Nodes {
		if strings.Contains(node.ID, "etc/passwd") || strings.Contains(node.ID, "tmp/evil.sh") {
			t.Fatalf("越界引用不应生成节点：%+v", node)
		}
	}
	if !structureHasEdge(graph, "skill:SKILL.md", "file:scripts/safe.sh", "reference") {
		t.Fatalf("归档内引用边缺失：%+v", graph.Edges)
	}
}

func TestBuildStructureCapsAndKeepsEdgeEndpoints(t *testing.T) {
	files := map[string][]byte{}
	var markdown strings.Builder
	markdown.WriteString("# Big\n\n")
	for i := 0; i < 150; i++ {
		name := fmt.Sprintf("scripts/s%d.sh", i)
		files[name] = []byte("echo ok\n")
		fmt.Fprintf(&markdown, "- [%d](%s)\n", i, name)
	}
	files["SKILL.md"] = []byte(markdown.String())
	graph := BuildStructure("hash", files, nil)
	if len(graph.Nodes) > MaxStructureNodes {
		t.Fatalf("节点超过上限：%d", len(graph.Nodes))
	}
	if !graph.Truncated {
		t.Fatal("超过节点上限应标记 truncated")
	}
	ids := map[string]bool{}
	for _, node := range graph.Nodes {
		ids[node.ID] = true
	}
	if len(graph.Edges) > MaxStructureEdges {
		t.Fatalf("边超过上限：%d", len(graph.Edges))
	}
	for _, edge := range graph.Edges {
		if !ids[edge.Source] || !ids[edge.Target] {
			t.Fatalf("边端点不在节点集：%+v", edge)
		}
	}
}

func TestStructureMapsSandboxPseudoPath(t *testing.T) {
	graph := BuildStructure("h1", map[string][]byte{"SKILL.md": []byte("# demo")}, []Finding{{
		ID: "f1", ContentHash: "h1", Detector: "sandbox", Category: "sandbox.canary.read",
		Severity: SeverityHigh, File: "@sandbox/transcript", Line: intPtr(3),
	}})
	node, ok := structureNodeByID(graph, "sandbox:@sandbox/transcript")
	if !ok || node.Kind != "sandbox" || node.File != "@sandbox/transcript" {
		t.Fatalf("沙箱伪路径节点未映射为 sandbox：%+v", graph.Nodes)
	}
	if node.Label != "沙箱执行轨迹" {
		t.Fatalf("沙箱节点标签 = %q", node.Label)
	}
	if node.Line != nil {
		t.Fatalf("沙箱节点不应带行号：%+v", node)
	}
	if _, ok := structureNodeByID(graph, "file:@sandbox/transcript"); ok {
		t.Fatalf("沙箱伪路径不应生成归档文件节点：%+v", graph.Nodes)
	}
	finding, ok := structureNodeByID(graph, "finding:f1")
	if !ok || finding.File != "@sandbox/transcript" || finding.Line == nil || *finding.Line != 3 {
		t.Fatalf("沙箱 finding 节点错误：%+v", finding)
	}
	if !structureHasEdge(graph, "sandbox:@sandbox/transcript", "finding:f1", "finding") {
		t.Fatalf("沙箱节点 → finding 边缺失：%+v", graph.Edges)
	}
}

func TestStructureLabelRedactsSecretsAndURLs(t *testing.T) {
	label := structureLabel("see https://hooks.example.com/T000/B000?token=secretvalue and sk-AxivowRiskDemo1234567890abcdef")
	if strings.Contains(label, "secretvalue") || strings.Contains(label, "AxiVowRiskDemo1234567890abcdef") {
		t.Fatalf("标签未脱敏：%q", label)
	}
	if !strings.Contains(label, "<redacted>") {
		t.Fatalf("URL 应掩码路径与查询：%q", label)
	}
	long := structureLabel(strings.Repeat("测", MaxStructureLabelRunes+20))
	if len([]rune(long)) > MaxStructureLabelRunes {
		t.Fatalf("标签未截断：%d", len([]rune(long)))
	}
}
