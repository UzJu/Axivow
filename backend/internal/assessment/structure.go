package assessment

import (
	"bytes"
	"context"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/UzJu/Axivow/backend/internal/assessment/reference"
	"github.com/UzJu/Axivow/backend/internal/assessment/secrets"
)

// Skill 结构图的上限；结构图只展示归档内引用与 finding，不返回完整源码。
const (
	// MaxStructureNodes 是结构图节点上限。
	MaxStructureNodes = 100
	// MaxStructureEdges 是结构图边上限。
	MaxStructureEdges = 200
	// MaxStructureLabelRunes 是节点标签的最大字符数（rune）。
	MaxStructureLabelRunes = 200
	// maxStructureFindingNodes 限制 finding 节点数量，为文件节点保留空间。
	maxStructureFindingNodes = 60
)

// ArchiveStore 是按内容哈希读取不可变 Skill 归档的可选端口；由存储适配器实现。
type ArchiveStore interface {
	SkillArchiveByHash(ctx context.Context, orgID, contentHash string) ([]byte, error)
}

// StructureNode 是 Skill 结构图节点。finding 节点带 finding_id、文件、行与严重度。
type StructureNode struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // skill/script/file/finding/sandbox
	Label     string `json:"label"`
	File      string `json:"file"`
	Line      *int   `json:"line"`
	Language  string `json:"language"`
	Severity  string `json:"severity"`
	FindingID string `json:"finding_id"`
}

// StructureEdge 表示引用边或文件→finding 边。
type StructureEdge struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Kind   string `json:"kind"` // reference/finding
}

// SkillStructure 是绑定任务内容哈希的有界结构图。
type SkillStructure struct {
	ContentHash string          `json:"content_hash"`
	Truncated   bool            `json:"truncated"`
	Nodes       []StructureNode `json:"nodes"`
	Edges       []StructureEdge `json:"edges"`
}

// BuildStructure 用归档内引用图与该 run 的 findings 构建结构图。
// 只解析归档内相对引用；越界/绝对路径由 reference 包拒绝，不会生成节点或边。
func BuildStructure(contentHash string, files map[string][]byte, findings []Finding) SkillStructure {
	out := SkillStructure{ContentHash: contentHash, Nodes: []StructureNode{}, Edges: []StructureEdge{}}
	paths := sortedArchivePaths(files)
	rootPath := skillRootPath(paths)
	builder := &structureBuilder{
		files:    files,
		rootPath: rootPath,
		rootID:   "skill:" + rootPath,
		ids:      map[string]bool{},
		edgeSeen: map[string]bool{},
	}

	rootLabel := rootPath
	if rootLabel == "" {
		rootLabel = "Skill"
	}
	if !builder.addNode(StructureNode{
		ID: builder.rootID, Kind: "skill", Label: structureLabel(rootLabel), File: rootPath,
	}) {
		out.Truncated = true
	}

	// findings 先按严重度、文件、行排序，保证有界输出中优先保留高风险证据。
	selected := make([]Finding, 0, len(findings))
	for _, f := range findings {
		if f.ID == "" || f.ContentHash != contentHash {
			continue
		}
		selected = append(selected, f)
	}
	sort.SliceStable(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if pa, pb := severityPriority(a.Severity), severityPriority(b.Severity); pa != pb {
			return pa > pb
		}
		if a.File != b.File {
			return a.File < b.File
		}
		if la, lb := lineOrZero(a.Line), lineOrZero(b.Line); la != lb {
			return la < lb
		}
		return a.ID < b.ID
	})
	if len(selected) > maxStructureFindingNodes {
		selected = selected[:maxStructureFindingNodes]
		out.Truncated = true
	}
	for _, f := range selected {
		fileID, ok := builder.fileNode(f.File)
		if !ok {
			out.Truncated = true
			break
		}
		label := findingNodeLabel(f)
		if !builder.addNode(StructureNode{
			ID: "finding:" + f.ID, Kind: "finding", Label: label, File: f.File,
			Line: f.Line, Language: builder.language(f.File), Severity: string(f.Severity),
			FindingID: f.ID,
		}) {
			out.Truncated = true
			break
		}
		builder.addEdge(fileID, "finding:"+f.ID, "finding")
	}

	// 引用图只包含归档内成功解析的引用；先补目标，再补有出边的来源文档。
	graph := reference.Build(paths, files)
	targets := map[string]bool{}
	sources := map[string]bool{}
	for _, ref := range graph.References {
		if ref.Status != reference.StatusResolved || ref.Target == "" {
			continue
		}
		targets[ref.Target] = true
		sources[ref.Source] = true
	}
	for _, name := range sortedSet(targets) {
		if _, ok := builder.fileNode(name); !ok {
			out.Truncated = true
			break
		}
	}
	for _, name := range sortedSet(sources) {
		if name == rootPath {
			continue
		}
		if _, ok := builder.fileNode(name); !ok {
			out.Truncated = true
			break
		}
	}
	for _, ref := range graph.References {
		if ref.Status != reference.StatusResolved || ref.Target == "" {
			continue
		}
		sourceID := builder.nodeID(ref.Source)
		targetID := builder.nodeID(ref.Target)
		if sourceID == "" || targetID == "" {
			out.Truncated = true
			continue
		}
		builder.addEdge(sourceID, targetID, "reference")
	}

	out.Truncated = out.Truncated || builder.truncated
	out.Nodes = builder.nodes
	out.Edges = builder.edges
	return out
}

// structureBuilder 负责节点/边去重与上限控制。
type structureBuilder struct {
	files     map[string][]byte
	rootPath  string
	rootID    string
	nodes     []StructureNode
	edges     []StructureEdge
	ids       map[string]bool
	edgeSeen  map[string]bool
	truncated bool
}

func (b *structureBuilder) addNode(node StructureNode) bool {
	if b.ids[node.ID] {
		return true
	}
	if len(b.nodes) >= MaxStructureNodes {
		b.truncated = true
		return false
	}
	b.ids[node.ID] = true
	b.nodes = append(b.nodes, node)
	return true
}

func (b *structureBuilder) addEdge(source, target, kind string) bool {
	if source == "" || target == "" || source == target {
		return false
	}
	key := source + "|" + target
	if b.edgeSeen[key] {
		return false
	}
	if len(b.edges) >= MaxStructureEdges {
		b.truncated = true
		return false
	}
	b.edgeSeen[key] = true
	b.edges = append(b.edges, StructureEdge{Source: source, Target: target, Kind: kind})
	return true
}

// sandboxPseudoPathPrefix 标记沙箱证据的伪路径；它们不是归档文件，不能按
// 归档节点展示，也不能从归档内容推断语言。
const sandboxPseudoPathPrefix = "@sandbox/"

// fileNode 返回文件节点 ID；根文档复用 skill 节点，沙箱伪路径映射为独立
// sandbox 节点。
func (b *structureBuilder) fileNode(name string) (string, bool) {
	if name == b.rootPath {
		return b.rootID, true
	}
	if strings.HasPrefix(name, sandboxPseudoPathPrefix) {
		id := "sandbox:" + name
		if b.ids[id] {
			return id, true
		}
		if !b.addNode(StructureNode{ID: id, Kind: "sandbox", Label: "沙箱执行轨迹", File: name}) {
			return "", false
		}
		return id, true
	}
	id := "file:" + name
	if b.ids[id] {
		return id, true
	}
	content := b.files[name]
	if !b.addNode(StructureNode{
		ID: id, Kind: structureFileKind(name, content), Label: structureLabel(name),
		File: name, Language: structureLanguage(name, content),
	}) {
		return "", false
	}
	return id, true
}

func (b *structureBuilder) nodeID(name string) string {
	if name == b.rootPath {
		return b.rootID
	}
	id := "file:" + name
	if b.ids[id] {
		return id
	}
	return ""
}

func (b *structureBuilder) language(name string) string {
	return structureLanguage(name, b.files[name])
}

// findingNodeLabel 只使用服务端生成的类别/规则与严重度，不回显证据原文。
func findingNodeLabel(f Finding) string {
	label := strings.TrimSpace(f.Category)
	if label == "" {
		label = strings.TrimSpace(f.RuleID)
	}
	if label == "" {
		label = "finding"
	}
	if f.Severity != "" {
		label = "[" + string(f.Severity) + "] " + label
	}
	return structureLabel(label)
}

// skillRootPath 依次选择 SKILL.md、任意 skill.md、首个 Markdown 文档。
func skillRootPath(paths []string) string {
	for _, name := range paths {
		if name == "SKILL.md" {
			return name
		}
	}
	for _, name := range paths {
		if strings.EqualFold(path.Base(name), "skill.md") {
			return name
		}
	}
	for _, name := range paths {
		if strings.HasSuffix(strings.ToLower(name), ".md") {
			return name
		}
	}
	for _, name := range paths {
		if isMarkdownName(name) {
			return name
		}
	}
	return ""
}

func isMarkdownName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}

func sortedArchivePaths(files map[string][]byte) []string {
	paths := make([]string, 0, len(files))
	for name := range files {
		paths = append(paths, name)
	}
	sort.Strings(paths)
	return paths
}

func sortedSet(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// structureScriptLanguages 同时用于节点类型与语言字段。
var structureScriptLanguages = map[string]string{
	"py": "python", "js": "javascript", "mjs": "javascript", "cjs": "javascript",
	"ts": "typescript", "tsx": "tsx", "sh": "shell", "bash": "shell", "zsh": "shell",
	"ps1": "powershell", "bat": "batch", "cmd": "batch", "rb": "ruby", "pl": "perl",
	"php": "php", "go": "go", "rs": "rust", "java": "java", "kt": "kotlin", "lua": "lua",
}

func structureFileKind(name string, content []byte) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if _, ok := structureScriptLanguages[ext]; ok {
		return "script"
	}
	if ext == "" && bytes.HasPrefix(content, []byte("#!")) {
		return "script"
	}
	return "file"
}

func structureLanguage(name string, content []byte) string {
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
	if lang, ok := structureScriptLanguages[ext]; ok {
		return lang
	}
	if ext == "" && bytes.HasPrefix(content, []byte("#!")) {
		return "shell"
	}
	return ""
}

func severityPriority(severity Severity) int {
	switch severity {
	case SeverityCritical:
		return 5
	case SeverityHigh:
		return 4
	case SeverityMedium:
		return 3
	case SeverityLow:
		return 2
	case SeverityInfo:
		return 1
	}
	return 0
}

var (
	structureURLPattern   = regexp.MustCompile(`(?i)\b(?:https?|ftp)://[^\s"'<>]+`)
	structureSpacePattern = regexp.MustCompile(`\s+`)
	structureSecrets      = sync.OnceValue(func() *secrets.Scanner { return secrets.New() })
)

// structureLabel 收敛空白、掩码密钥与 URL 并按 rune 截断，避免证据泄漏到图中。
func structureLabel(text string) string {
	text = structureSpacePattern.ReplaceAllString(strings.TrimSpace(text), " ")
	if text == "" {
		return ""
	}
	text = redactStructureSecrets(text)
	text = structureURLPattern.ReplaceAllStringFunc(text, maskStructureURL)
	if utf8.RuneCountInString(text) > MaxStructureLabelRunes {
		runes := []rune(text)
		text = string(runes[:MaxStructureLabelRunes-1]) + "…"
	}
	return text
}

func redactStructureSecrets(text string) string {
	findings := structureSecrets().ScanLine("", 1, text)
	for i := len(findings) - 1; i >= 0; i-- {
		f := findings[i]
		start, end := f.ColumnStart-1, f.ColumnEnd-1
		if start < 0 || end > len(text) || start >= end {
			continue
		}
		text = text[:start] + f.Quote + text[end:]
	}
	return text
}

func maskStructureURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" {
		return "<redacted-url>"
	}
	scheme := parsed.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + parsed.Host + "/<redacted>"
}
