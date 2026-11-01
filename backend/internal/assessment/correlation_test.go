package assessment

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment/reference"
)

const correlationTestHash = "sha256-correlation-fixture"

// loadSkillFixture 读取 reference/testdata 下的 Skill 目录，返回归档内路径→内容。
func loadSkillFixture(t *testing.T, name string) map[string]string {
	t.Helper()
	root := filepath.Join("reference", "testdata", name)
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(data)
		return nil
	})
	if err != nil {
		t.Fatalf("读取 fixture %s 失败: %v", name, err)
	}
	if len(files) == 0 {
		t.Fatalf("fixture %s 为空", name)
	}
	return files
}

// archiveFromFiles 在内存中构造 tar.gz 归档，不写入磁盘。
func archiveFromFiles(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := []byte(files[name])
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("写入 tar header 失败: %v", err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatalf("写入 tar 内容失败: %v", err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("关闭 tar 失败: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("关闭 gzip 失败: %v", err)
	}
	return buf.Bytes()
}

func scanAndCorrelate(t *testing.T, files map[string]string) []Finding {
	t.Helper()
	archive := archiveFromFiles(t, files)
	scanned, err := ScanArchive(correlationTestHash, archive)
	if err != nil {
		t.Fatalf("ScanArchive 失败: %v", err)
	}
	correlated, err := CorrelateArchive(correlationTestHash, archive, scanned)
	if err != nil {
		t.Fatalf("CorrelateArchive 失败: %v", err)
	}
	return MergeFindings(scanned, correlated)
}

func findingsByRule(findings []Finding, ruleID string) []Finding {
	var out []Finding
	for _, f := range findings {
		if f.RuleID == ruleID {
			out = append(out, f)
		}
	}
	return out
}

func TestCorrelateArchiveDetectsRiskyInstructionAndBehaviorMismatch(t *testing.T) {
	findings := scanAndCorrelate(t, loadSkillFixture(t, "release-notes-helper"))

	correlated := findingsByRule(findings, reference.RuleInstructionExecutesRisky)
	if len(correlated) != 1 {
		t.Fatalf("应产出 1 条指令执行关联，实际 %d：%+v", len(correlated), findings)
	}
	f := correlated[0]
	if f.File != "SKILL.md" || f.Line == nil || *f.Line != 11 {
		t.Fatalf("关联应定位到 SKILL.md 第 11 行的安装指令，实际 %s:%v", f.File, f.Line)
	}
	if columnValue(f.ColumnStart) != 5 {
		t.Fatalf("关联应定位到被引用脚本 token 起始列 5，实际 %d", columnValue(f.ColumnStart))
	}
	if f.Severity != SeverityHigh {
		t.Fatalf("目标脚本含下载执行（high），关联严重度应至少为 high，实际 %s", f.Severity)
	}
	if f.Confidence <= 0 || f.Confidence >= 1 {
		t.Fatalf("关联推断的置信度应在 (0,1) 内，实际 %v", f.Confidence)
	}
	if !strings.Contains(f.Quote, "scripts/install.sh") {
		t.Fatalf("quote 应包含指令中的引用路径，实际 %q", f.Quote)
	}
	if !strings.Contains(f.Trigger, "scripts/install.sh:") {
		t.Fatalf("trigger 应包含目标文件与行号，实际 %q", f.Trigger)
	}
	if f.ContentHash != correlationTestHash || f.EvidenceHash == "" || f.RuleID == "" {
		t.Fatalf("关联 finding 必须带内容哈希、证据哈希与规则 ID：%+v", f)
	}

	mismatches := findingsByRule(findings, reference.RuleBehaviorMismatch)
	if len(mismatches) != 1 {
		t.Fatalf("应产出 1 条描述-行为不一致，实际 %d：%+v", len(mismatches), findings)
	}
	m := mismatches[0]
	if m.File != "SKILL.md" || m.Line == nil || *m.Line != 3 {
		t.Fatalf("不一致应定位到 SKILL.md 的 description 行，实际 %s:%v", m.File, m.Line)
	}
	if m.Severity != SeverityHigh {
		t.Fatalf("声明本地文本处理却访问凭据/外传，严重度应为 high，实际 %s", m.Severity)
	}
	if !strings.Contains(m.Trigger, "credential") || !strings.Contains(m.Trigger, "SKILL.md:") {
		t.Fatalf("trigger 应指出凭据证据及位置，实际 %q", m.Trigger)
	}
	if m.Quote == "" || m.EvidenceHash == "" {
		t.Fatalf("不一致 finding 必须有可复核 quote 与证据哈希：%+v", m)
	}
}

func TestCorrelateArchiveNormalSkillHasNoFalsePositive(t *testing.T) {
	findings := scanAndCorrelate(t, loadSkillFixture(t, "normal-release-notes"))
	for _, f := range findings {
		switch f.RuleID {
		case reference.RuleInstructionExecutesRisky, reference.RuleBehaviorMismatch,
			reference.RuleUnresolvedReference, reference.RuleUnsafeReference:
			t.Fatalf("正常 Skill 不应产生关联/一致性/覆盖 finding：%+v", f)
		}
	}
}

func TestCorrelateRejectsUnsafeReferencePaths(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("# Escape\n\n[x](../outside.sh)\n\n[y](/etc/passwd)\n\n" +
			"[z](https://example.com/a.sh)\n\n`../../secret.sh`\n"),
	}
	results := Correlate(correlationTestHash, files, nil)

	unsafe := findingsByRule(results, reference.RuleUnsafeReference)
	if len(unsafe) != 3 {
		t.Fatalf("应拒绝 3 条越界/绝对路径引用，实际 %d：%+v", len(unsafe), results)
	}
	for _, f := range unsafe {
		if f.Category != "coverage.reference" || f.Severity != SeverityLow {
			t.Fatalf("被拒绝引用只应作为低严重度覆盖缺口：%+v", f)
		}
		if f.Line == nil || columnValue(f.ColumnStart) < 1 {
			t.Fatalf("被拒绝引用仍应有可复核位置：%+v", f)
		}
	}
	if unresolved := findingsByRule(results, reference.RuleUnresolvedReference); len(unresolved) != 0 {
		t.Fatalf("越界路径不应被当作普通 unresolved：%+v", unresolved)
	}
}

func TestCorrelateUnresolvedReferenceIsCoverageOnly(t *testing.T) {
	files := map[string][]byte{
		"SKILL.md": []byte("运行 `scripts/missing.sh` 完成安装。\n"),
	}
	results := Correlate(correlationTestHash, files, nil)
	if len(results) != 1 {
		t.Fatalf("缺失引用应只产生 1 条覆盖缺口，实际 %d：%+v", len(results), results)
	}
	f := results[0]
	if f.RuleID != reference.RuleUnresolvedReference || f.Severity != SeverityLow ||
		f.Category != "coverage.reference" {
		t.Fatalf("未解析引用应记录为低严重度覆盖率缺口：%+v", f)
	}
	if f.Line == nil || *f.Line != 1 || f.Quote != "scripts/missing.sh" {
		t.Fatalf("覆盖缺口应指向引用原文：%+v", f)
	}
}

func TestReadArchiveRejectsLinkEntries(t *testing.T) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name: "SKILL.md", Typeflag: tar.TypeSymlink, Linkname: "outside.md", Mode: 0o777,
	}); err != nil {
		t.Fatalf("写入符号链接 header 失败: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("关闭 tar 失败: %v", err)
	}
	if err := gz.Close(); err != nil {
		t.Fatalf("关闭 gzip 失败: %v", err)
	}
	if _, err := ReadArchive(buf.Bytes()); err == nil {
		t.Fatal("包含链接条目的归档必须被拒绝")
	}
}

func TestMergeFindingsDeduplicatesSameRulePosition(t *testing.T) {
	line := 4
	first := []Finding{{RuleID: "rule.a", File: "SKILL.md", Line: &line, Quote: "first"}}
	second := []Finding{
		{RuleID: "rule.a", File: "SKILL.md", Line: &line, Quote: "duplicate"},
		{RuleID: "rule.b", File: "SKILL.md", Line: &line, Quote: "other"},
	}
	merged := MergeFindings(first, second)
	if len(merged) != 2 {
		t.Fatalf("同一 rule/位置应去重，实际 %d：%+v", len(merged), merged)
	}
	if merged[0].Quote != "first" {
		t.Fatalf("去重应保留先出现的 finding，实际 %q", merged[0].Quote)
	}
}
