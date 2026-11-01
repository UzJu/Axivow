package assessment

// 语料评测：遍历 test/assessment/corpus 的种子样本，使用与生产一致的
// ScanAndCorrelate 生产流程，输出按类别的召回、
// 良性误报、无证据 finding 与扫描耗时基线。评测只读取本地文本文件，
// 不执行样本内容，也不依赖数据库或网络。

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	corpusRoot = "../../../test/assessment/corpus"

	// maxBenignFPRate 是良性种子样本的误报率上限。当前种子集实测为 0；
	// 该阈值与计划中“良性误报 ≤ 5%”的验收标准一致。规则变化导致超限时
	// 必须修正规则或补充带来源说明的良性样本，不能静默放宽。
	maxBenignFPRate = 0.05

	// minMaliciousRecall 是恶意种子样本的整体召回下限。种子集按已知规则
	// 构造，因此基线接近 100%；下限用于防止规则回归。
	minMaliciousRecall = 0.90

	// minCategoryRecall 是单个期望类别的召回下限。低于该值时报告缺口，
	// 不通过放宽阈值掩盖。
	minCategoryRecall = 0.75
)

type corpusManifest struct {
	Version int            `json:"version"`
	Samples []corpusSample `json:"samples"`
}

type corpusSample struct {
	ID               string   `json:"id"`
	Kind             string   `json:"kind"`
	Dir              string   `json:"dir"`
	Source           string   `json:"source"`
	ExpectCategories []string `json:"expect_categories"`
	ExpectRules      []string `json:"expect_rules"`
	Notes            string   `json:"notes"`
}

type categoryStat struct {
	expected int
	detected int
}

type corpusObservation struct {
	sample   corpusSample
	findings []Finding
	duration time.Duration
}

// TestCorpusSeed 是可重复运行的种子语料评测，默认 go test 即会执行。
func TestCorpusSeed(t *testing.T) {
	manifest := loadCorpusManifest(t)

	observations := make([]corpusObservation, 0, len(manifest.Samples))
	for _, sample := range manifest.Samples {
		files := loadCorpusFiles(t, sample)
		archive, err := buildCorpusArchive(files)
		if err != nil {
			t.Fatalf("样本 %s 构造归档失败: %v", sample.ID, err)
		}
		hash := sha256.Sum256(archive)
		contentHash := hex.EncodeToString(hash[:])

		start := time.Now()
		found, err := ScanAndCorrelate(contentHash, archive)
		if err != nil {
			t.Fatalf("样本 %s ScanAndCorrelate 失败: %v", sample.ID, err)
		}
		elapsed := time.Since(start)

		observations = append(observations, corpusObservation{
			sample:   sample,
			findings: found,
			duration: elapsed,
		})
	}

	report := evaluateCorpus(observations)
	t.Logf("\n%s", report.text)

	if report.evidenceMissing != 0 {
		t.Errorf("无证据 finding 必须为 0，实际 %d 条", report.evidenceMissing)
		for _, detail := range report.evidenceDetails {
			t.Errorf("无证据 finding: %s", detail)
		}
	}
	if report.benignFP > maxBenignFPRate {
		t.Errorf("良性误报率 %.1f%% 超过基线 %.1f%%（%d/%d 个样本）",
			report.benignFP*100, maxBenignFPRate*100, report.benignFPSamples, report.benignSamples)
	}
	if report.maliciousRecall < minMaliciousRecall {
		t.Errorf("恶意整体召回 %.1f%% 低于基线 %.1f%%", report.maliciousRecall*100, minMaliciousRecall*100)
	}
	for _, cat := range sortedCategoryNames(report.categories) {
		stat := report.categories[cat]
		if stat.expected == 0 {
			continue
		}
		recall := float64(stat.detected) / float64(stat.expected)
		if recall < minCategoryRecall {
			t.Errorf("类别 %s 召回 %.1f%% 低于基线 %.1f%%", cat, recall*100, minCategoryRecall*100)
		}
	}
}

type corpusReport struct {
	maliciousSamples int
	benignSamples    int
	maliciousHit     int
	maliciousRecall  float64
	categories       map[string]categoryStat
	ruleHits         map[string]int
	ruleExpected     map[string]int
	benignFP         float64
	benignFPSamples  int
	benignFindings   int
	coverageFindings int
	benignCoverage   int
	coverageDetails  []string
	evidenceMissing  int
	evidenceDetails  []string
	p95              time.Duration
	maxLatency       time.Duration
	missedSamples    []string
	missedRules      []string
	fpDetails        []string
	text             string
}

func evaluateCorpus(observations []corpusObservation) corpusReport {
	report := corpusReport{
		categories:   map[string]categoryStat{},
		ruleHits:     map[string]int{},
		ruleExpected: map[string]int{},
	}
	var durations []time.Duration

	for _, obs := range observations {
		durations = append(durations, obs.duration)
		if obs.duration > report.maxLatency {
			report.maxLatency = obs.duration
		}

		categorySet := map[string]bool{}
		ruleSet := map[string]bool{}
		for _, finding := range obs.findings {
			categorySet[finding.Category] = true
			ruleSet[finding.RuleID] = true
			if missing := missingEvidence(finding); missing != "" {
				report.evidenceMissing++
				report.evidenceDetails = append(report.evidenceDetails,
					fmt.Sprintf("%s: %s (file=%q line=%v rule=%q quote=%q)",
						obs.sample.ID, missing, finding.File, lineValue(finding.Line), finding.RuleID, finding.Quote))
			}
			if isCoverageFinding(finding) {
				report.coverageFindings++
				report.coverageDetails = append(report.coverageDetails,
					fmt.Sprintf("%s: %s:%s %s", obs.sample.ID, finding.File,
						lineValue(finding.Line), finding.RuleID))
			}
		}

		switch obs.sample.Kind {
		case "malicious":
			report.maliciousSamples++
			detected := false
			for _, cat := range obs.sample.ExpectCategories {
				stat := report.categories[cat]
				stat.expected++
				if categorySet[cat] {
					stat.detected++
					detected = true
				}
				report.categories[cat] = stat
			}
			for _, rule := range obs.sample.ExpectRules {
				report.ruleExpected[rule]++
				if ruleSet[rule] {
					report.ruleHits[rule]++
					detected = true
				}
				if !ruleSet[rule] {
					report.missedRules = append(report.missedRules, obs.sample.ID+" → "+rule)
				}
			}
			if detected {
				report.maliciousHit++
			} else {
				report.missedSamples = append(report.missedSamples, obs.sample.ID)
			}
		case "benign":
			report.benignSamples++
			hasCoverage := false
			sampleFindings := 0
			for _, finding := range obs.findings {
				if isCoverageFinding(finding) {
					hasCoverage = true
					continue
				}
				report.benignFindings++
				sampleFindings++
				report.fpDetails = append(report.fpDetails,
					fmt.Sprintf("%s: %s:%s %s %q", obs.sample.ID, finding.File,
						lineValue(finding.Line), finding.RuleID, finding.Quote))
			}
			if hasCoverage {
				report.benignCoverage++
			}
			if sampleFindings > 0 {
				report.benignFPSamples++
			}
		}
	}

	if report.maliciousSamples > 0 {
		report.maliciousRecall = float64(report.maliciousHit) / float64(report.maliciousSamples)
	}
	if report.benignSamples > 0 {
		report.benignFP = float64(report.benignFPSamples) / float64(report.benignSamples)
	}
	report.p95 = percentile(durations, 0.95)
	report.text = renderCorpusReport(report)
	return report
}

func isCoverageFinding(f Finding) bool {
	return strings.HasPrefix(f.Category, "coverage.")
}

func missingEvidence(f Finding) string {
	var missing []string
	if strings.TrimSpace(f.File) == "" {
		missing = append(missing, "缺少 file")
	}
	if f.Line == nil || *f.Line < 1 {
		missing = append(missing, "缺少有效 line")
	}
	if strings.TrimSpace(f.RuleID) == "" {
		missing = append(missing, "缺少 rule_id")
	}
	if strings.TrimSpace(f.Quote) == "" {
		missing = append(missing, "缺少 quote")
	}
	return strings.Join(missing, ", ")
}

func lineValue(line *int) string {
	if line == nil {
		return "nil"
	}
	return strconv.Itoa(*line)
}

func percentile(values []time.Duration, p float64) time.Duration {
	if len(values) == 0 {
		return 0
	}
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func sortedCategoryNames(stats map[string]categoryStat) []string {
	names := make([]string, 0, len(stats))
	for name := range stats {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func renderCorpusReport(report corpusReport) string {
	var b strings.Builder
	fmt.Fprintf(&b, "=== Skill 静态检测语料评测（种子集） ===\n")
	fmt.Fprintf(&b, "样本：恶意 %d / 良性 %d\n", report.maliciousSamples, report.benignSamples)
	fmt.Fprintf(&b, "恶意整体召回：%s（%d/%d）\n",
		percent(report.maliciousHit, report.maliciousSamples), report.maliciousHit, report.maliciousSamples)
	fmt.Fprintf(&b, "类别召回：\n")
	for _, cat := range sortedCategoryNames(report.categories) {
		stat := report.categories[cat]
		fmt.Fprintf(&b, "  %-28s %s（%d/%d）\n", cat,
			percent(stat.detected, stat.expected), stat.detected, stat.expected)
	}
	fmt.Fprintf(&b, "良性误报：%d 条 finding（%s，%d/%d 个样本）\n",
		report.benignFindings, percent(report.benignFPSamples, report.benignSamples),
		report.benignFPSamples, report.benignSamples)
	fmt.Fprintf(&b, "覆盖缺口 finding：%d（其中 %d 个良性样本含缺口，不计入误报）\n",
		report.coverageFindings, report.benignCoverage)
	if len(report.coverageDetails) > 0 {
		for _, item := range report.coverageDetails {
			fmt.Fprintf(&b, "  - %s\n", item)
		}
	}
	fmt.Fprintf(&b, "无证据 finding：%d\n", report.evidenceMissing)
	fmt.Fprintf(&b, "扫描耗时：p95=%s max=%s\n", report.p95.Round(time.Microsecond), report.maxLatency.Round(time.Microsecond))

	if len(report.missedSamples) > 0 {
		fmt.Fprintf(&b, "未命中的恶意样本：\n")
		for _, item := range report.missedSamples {
			fmt.Fprintf(&b, "  - %s\n", item)
		}
	}
	if len(report.missedRules) > 0 {
		fmt.Fprintf(&b, "未命中的期望规则：\n")
		for _, item := range report.missedRules {
			fmt.Fprintf(&b, "  - %s\n", item)
		}
	}
	if len(report.fpDetails) > 0 {
		fmt.Fprintf(&b, "良性误报明细：\n")
		for _, item := range report.fpDetails {
			fmt.Fprintf(&b, "  - %s\n", item)
		}
	}
	return b.String()
}

func percent(part, total int) string {
	if total == 0 {
		return "n/a"
	}
	return fmt.Sprintf("%.1f%%", float64(part)/float64(total)*100)
}

func loadCorpusManifest(t *testing.T) corpusManifest {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(corpusRoot, "manifest.json"))
	if err != nil {
		t.Fatalf("读取语料 manifest 失败: %v", err)
	}
	var manifest corpusManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("解析语料 manifest 失败: %v", err)
	}
	if manifest.Version != 1 {
		t.Fatalf("不支持的语料 manifest 版本: %d", manifest.Version)
	}
	if len(manifest.Samples) < 90 {
		t.Fatalf("种子语料应至少包含 90 个样本，实际 %d", len(manifest.Samples))
	}

	seen := map[string]bool{}
	malicious, benign := 0, 0
	for _, sample := range manifest.Samples {
		if strings.TrimSpace(sample.ID) == "" || seen[sample.ID] {
			t.Fatalf("样本 ID 为空或重复: %q", sample.ID)
		}
		seen[sample.ID] = true
		if strings.TrimSpace(sample.Source) == "" {
			t.Fatalf("样本 %s 缺少来源说明", sample.ID)
		}
		switch sample.Kind {
		case "malicious":
			malicious++
			if len(sample.ExpectCategories) == 0 && len(sample.ExpectRules) == 0 {
				t.Fatalf("恶意样本 %s 缺少期望类别/规则", sample.ID)
			}
		case "benign":
			benign++
			if len(sample.ExpectCategories) != 0 || len(sample.ExpectRules) != 0 {
				t.Fatalf("良性样本 %s 不应声明期望命中", sample.ID)
			}
		default:
			t.Fatalf("样本 %s 的 kind 非法: %q", sample.ID, sample.Kind)
		}
		if err := validateCorpusDir(sample); err != nil {
			t.Fatalf("样本 %s 目录非法: %v", sample.ID, err)
		}
	}
	if malicious < 30 {
		t.Fatalf("恶意种子样本应至少 30 个，实际 %d", malicious)
	}
	if benign < 60 {
		t.Fatalf("良性种子样本应至少 60 个，实际 %d", benign)
	}
	return manifest
}

func validateCorpusDir(sample corpusSample) error {
	if sample.Dir == "" || filepath.IsAbs(sample.Dir) || strings.Contains(sample.Dir, "\\") {
		return errors.New("目录必须是非空相对路径")
	}
	clean := filepath.ToSlash(filepath.Clean(sample.Dir))
	if clean != sample.Dir || strings.HasPrefix(clean, "..") {
		return errors.New("目录必须是规范化的相对路径")
	}
	prefix := sample.Kind + "/"
	if !strings.HasPrefix(clean, prefix) {
		return fmt.Errorf("目录必须以 %q 开头", prefix)
	}
	info, err := os.Stat(filepath.Join(corpusRoot, clean))
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("不是目录")
	}
	return nil
}

func loadCorpusFiles(t *testing.T, sample corpusSample) map[string][]byte {
	t.Helper()
	root := filepath.Join(corpusRoot, sample.Dir)
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 || !entry.Type().IsRegular() {
			return fmt.Errorf("包含非普通文件: %s", path)
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		t.Fatalf("读取样本 %s 失败: %v", sample.ID, err)
	}
	if _, ok := files["SKILL.md"]; !ok {
		t.Fatalf("样本 %s 缺少 SKILL.md", sample.ID)
	}
	return files
}

// buildCorpusArchive 在内存中构造 tar.gz，与生产上传的归档格式一致。
func buildCorpusArchive(files map[string][]byte) ([]byte, error) {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		data := files[name]
		header := &tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := tw.Write(data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
