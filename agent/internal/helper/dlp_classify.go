package helper

import (
	"sort"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/runtime"
)

// dataClassSource 标注 data_classes 标签的来源，便于代码审计与测试确认
// “哪些标签来自 DLP 命中，哪些只是路径/键名补充线索”。来源不上报给
// Backend；resource_json 只携带去重后的分类标签，不含任何原值。
type dataClassSource string

const (
	dataClassSourceDLP      dataClassSource = "dlp"
	dataClassSourcePathName dataClassSource = "path_name"
	dataClassSourceParamKey dataClassSource = "param_key"
)

// dataClassHint 是带来源的单个 ToolGrant data_class 标签。
type dataClassHint struct {
	Class  string
	Source dataClassSource
}

// toolDataClassResult 是一次工具输入分类的结果。Classified=false 表示策略没有
// 启用任何 DLP 规则（或规则集不可用）：调用方必须发送空 data_classes 并记录
// 覆盖缺口，不能退回到启发式猜测。Complete=false 表示文本值超出检查上限，
// 已检查部分仍然有效，但分类可能不完整。
//
// Coverage 是上报给 Backend 的 data_classes_coverage：full / truncated /
// not_collected。任何截断或未扫描都不得声称 full；Classified=false 时是
// not_collected 而不是 full。
type toolDataClassResult struct {
	Hints          []dataClassHint
	Classified     bool
	Complete       bool
	Coverage       string
	CoverageReason string
}

// toolGrantDataClasses 是 Backend toolgrant.knownDataClasses 的镜像，仅用于
// 判断自定义 DLP 分类前缀能否映射为已知标签。Backend 仍是最终校验方。
var toolGrantDataClasses = map[string]bool{
	"credential":   true,
	"secret":       true,
	"personal":     true,
	"source_code":  true,
	"financial":    true,
	"health":       true,
	"pii":          true,
	"confidential": true,
	"internal":     true,
	"public":       true,
}

// maxClassifiedTextValues bounds how many tool_input text values are inspected
// by DLP. Tool payloads are already bounded by MaxBodyBytes; this bound only
// keeps the classification map small for pathologically wide arrays.
const maxClassifiedTextValues = 512

var (
	credentialPathMarkers = []string{
		".ssh", ".aws", ".gnupg", ".netrc", ".npmrc", ".pypirc", ".env",
		"id_rsa", "id_ed25519", "credentials", "secret", "token", "keystore",
		"private_key", ".pem", ".key",
	}
	sourceCodeExtensions = []string{
		".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".java", ".rb", ".rs", ".c", ".cc",
		".cpp", ".h", ".hpp", ".cs", ".php", ".swift", ".kt", ".kts", ".scala", ".sh", ".bash", ".zsh",
	}
	credentialParamKeyMarkers = []string{
		"password", "passwd", "secret", "token", "api_key", "apikey", "credential",
		"private_key", "access_key",
	}
	personalParamKeyMarkers = []string{
		"email", "phone", "address", "ssn", "passport", "birth",
	}
)

// classifyToolDataClasses derives ToolGrant data_classes from the textual values
// of one tool input using the platform DLP detector set (the same set the event
// DLP path uses). Only classification labels are returned; matched text never
// leaves this function. Path-name and parameter-key markers are kept as
// supplementary hints and are tagged with their own source.
//
// 分类只检查文本值（命令、路径、URL、参数值），不读取/发送原值。策略未启用
// 任何 DLP 规则时 Classified=false，调用方必须返回空 classes 并记录缺口。
func classifyToolDataClasses(input map[string]any, detectors runtime.DetectorSet) toolDataClassResult {
	if len(detectors.Categories()) == 0 {
		return toolDataClassResult{
			Coverage:       "not_collected",
			CoverageReason: "策略未启用 DLP 规则，工具输入未分类",
		}
	}
	texts, complete := collectToolTextValues(input)
	coverage := "full"
	coverageReason := ""
	if !complete {
		coverage = "truncated"
		coverageReason = "文本值数量超过分类上限，部分值未扫描"
	}
	var hints []dataClassHint
	if len(texts) > 0 {
		fields := make(map[string]any, len(texts))
		for i, text := range texts {
			fields[strconv.Itoa(i)] = text
		}
		// ScrubFieldsWith 是现有 DLP 分类/脱敏入口。这里只读取 Detections 的
		// category，丢弃脱敏后的 Fields 与可能的 Original 样本，确保原值不
		// 进入授权请求。Coverage/Scan 决定本次是否真的检查了全部文本。
		result := runtime.ScrubFieldsWith(detectors, fields)
		for _, detection := range result.Detections {
			for _, class := range dataClassesForDetectorCategory(detection.Category) {
				hints = append(hints, dataClassHint{Class: class, Source: dataClassSourceDLP})
			}
		}
		switch {
		case result.Scan.NotCollected > 0:
			coverage = "not_collected"
			coverageReason = "DLP 扫描预算耗尽，部分工具输入未扫描"
		case result.Scan.Truncated > 0 || result.Scan.BytesSkipped > 0:
			if coverage == "full" {
				coverage = "truncated"
				coverageReason = "工具输入超过 DLP 单字段/总预算，尾部未扫描"
			}
		}
	}
	hints = append(hints, pathNameDataClassHints(input)...)
	hints = append(hints, paramKeyDataClassHints(input)...)
	return toolDataClassResult{
		Hints:          dedupeDataClassHints(hints),
		Classified:     true,
		Complete:       complete && coverage == "full",
		Coverage:       coverage,
		CoverageReason: coverageReason,
	}
}

// dataClassesForDetectorCategory maps a DLP detector category to ToolGrant
// data_class labels. Credential-ish categories produce both credential and
// secret because Backend treats either label as sensitive; PII produces both
// personal and pii so either grant scope matches. Unknown prefixes are not
// guessed.
func dataClassesForDetectorCategory(category string) []string {
	category = strings.ToLower(strings.TrimSpace(category))
	prefix, _, _ := strings.Cut(category, ".")
	switch prefix {
	case "cloud", "credential", "secret":
		return []string{"credential", "secret"}
	case "pii":
		return []string{"personal", "pii"}
	case "finance":
		return []string{"financial"}
	default:
		if toolGrantDataClasses[prefix] {
			return []string{prefix}
		}
		return nil
	}
}

// collectToolTextValues returns the string leaves of a tool input, bounded by
// maxClassifiedTextValues. Keys are traversed in sorted order for deterministic
// classification. complete=false means at least one text value was skipped.
func collectToolTextValues(input map[string]any) (out []string, complete bool) {
	if len(input) == 0 {
		return nil, true
	}
	complete = true
	walkValues(input, func(value string) bool {
		if len(out) >= maxClassifiedTextValues {
			complete = false
			return false
		}
		if value != "" {
			out = append(out, value)
		}
		return true
	})
	return out, complete
}

func walkValues(value any, visit func(string) bool) bool {
	switch typed := value.(type) {
	case string:
		return visit(typed)
	case map[string]any:
		keys := make([]string, 0, len(typed))
		for key := range typed {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if !walkValues(typed[key], visit) {
				return false
			}
		}
	case []any:
		for _, item := range typed {
			if !walkValues(item, visit) {
				return false
			}
		}
	case []string:
		for _, item := range typed {
			if !visit(item) {
				return false
			}
		}
	}
	return true
}

// pathNameDataClassHints derives supplementary labels from path names. This is
// a hint source, not DLP: the value itself is never inspected or sent.
func pathNameDataClassHints(input map[string]any) []dataClassHint {
	paths := extractPathValues(input)
	if len(paths) == 0 {
		return nil
	}
	lowerPaths := make([]string, 0, len(paths))
	for _, path := range paths {
		lowerPaths = append(lowerPaths, strings.ToLower(path))
	}
	var hints []dataClassHint
	if containsAnyMarker(lowerPaths, credentialPathMarkers) {
		hints = append(hints, dataClassHint{Class: "credential", Source: dataClassSourcePathName})
	}
	if containsSourceCodePath(lowerPaths) {
		hints = append(hints, dataClassHint{Class: "source_code", Source: dataClassSourcePathName})
	}
	return hints
}

// paramKeyDataClassHints derives supplementary labels from top-level parameter
// key names. The values are never inspected here.
func paramKeyDataClassHints(input map[string]any) []dataClassHint {
	if len(input) == 0 {
		return nil
	}
	var hints []dataClassHint
	for key := range input {
		lower := strings.ToLower(key)
		if containsAnyMarker([]string{lower}, credentialParamKeyMarkers) {
			hints = append(hints, dataClassHint{Class: "credential", Source: dataClassSourceParamKey})
		}
		if containsAnyMarker([]string{lower}, personalParamKeyMarkers) {
			hints = append(hints, dataClassHint{Class: "personal", Source: dataClassSourceParamKey})
		}
	}
	return hints
}

func containsAnyMarker(values, markers []string) bool {
	for _, value := range values {
		for _, marker := range markers {
			if strings.Contains(value, marker) {
				return true
			}
		}
	}
	return false
}

func containsSourceCodePath(paths []string) bool {
	for _, path := range paths {
		for _, extension := range sourceCodeExtensions {
			if strings.HasSuffix(path, extension) {
				return true
			}
		}
	}
	return false
}

// dedupeDataClassHints keeps the first occurrence of each class. Hints are
// appended DLP-first, so a DLP-confirmed class is never downgraded to a
// heuristic source.
func dedupeDataClassHints(hints []dataClassHint) []dataClassHint {
	seen := make(map[string]bool, len(hints))
	out := make([]dataClassHint, 0, len(hints))
	for _, hint := range hints {
		class := strings.ToLower(strings.TrimSpace(hint.Class))
		if class == "" || seen[class] {
			continue
		}
		seen[class] = true
		out = append(out, dataClassHint{Class: class, Source: hint.Source})
	}
	return out
}

// dataClassLabels returns the deduped, sorted labels for the wire request.
func dataClassLabels(hints []dataClassHint) []string {
	deduped := dedupeDataClassHints(hints)
	out := make([]string, 0, len(deduped))
	for _, hint := range deduped {
		out = append(out, hint.Class)
	}
	sort.Strings(out)
	return out
}
