package matrix

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeTemp 在临时目录写入测试配置文件，返回绝对路径。
func writeTemp(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写入临时文件 %s: %v", path, err)
	}
	return path
}

func TestLoadSample(t *testing.T) {
	m, err := Load("matrix.yaml")
	if err != nil {
		t.Fatalf("加载示例矩阵: %v", err)
	}
	if m.Schema != SchemaV1 {
		t.Errorf("schema = %q，期望 %q", m.Schema, SchemaV1)
	}
	if len(m.Products) != 2 {
		t.Fatalf("products 数量 = %d，期望 2", len(m.Products))
	}
	if len(m.OSTargets) != 3 {
		t.Errorf("os_targets 数量 = %d，期望 3", len(m.OSTargets))
	}
	if len(m.Skips) != 1 {
		t.Errorf("skips 数量 = %d，期望 1", len(m.Skips))
	}

	cc, ok := m.Product("claude-code")
	if !ok {
		t.Fatal("未找到 claude-code 产品")
	}
	if cc.Source != "npm" || cc.Package != "@anthropic-ai/claude-code" {
		t.Errorf("claude-code 字段不符合预期: source=%q package=%q", cc.Source, cc.Package)
	}
	if cc.Hooks.Mode != "settings+mods" || cc.Hooks.Floor != "2.1.287" {
		t.Errorf("claude-code hooks 不符合预期: %+v", cc.Hooks)
	}
	if len(cc.Versions) != 3 {
		t.Errorf("claude-code versions 数量 = %d，期望 3", len(cc.Versions))
	}

	if _, ok := m.Product("missing"); ok {
		t.Error("Product 对不存在的产品应返回 false")
	}

	skip, ok := m.Skipped("cline", "L3")
	if !ok {
		t.Fatal("未找到 cline/L3 的跳过规则")
	}
	if !strings.Contains(skip.Reason, "GUI") {
		t.Errorf("skip reason = %q，未包含预期内容", skip.Reason)
	}
	if _, ok := m.Skipped("cline", "L2"); ok {
		t.Error("cline/L2 不应命中跳过规则")
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "顶层未知字段",
			yaml: `schema: axivow.test-matrix/v1
unknown_field: true
products: []
os_targets: []
skips: []
`,
			want: "unknown_field",
		},
		{
			name: "嵌套未知字段",
			yaml: `schema: axivow.test-matrix/v1
products:
  - id: demo
    source: npm
    package: demo
    versions: ["1.0.0"]
    hooks:
      mods_floor: "1.0.0"
os_targets: []
skips: []
`,
			want: "mods_floor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := writeTemp(t, "matrix.yaml", tt.yaml)
			_, err := Load(path)
			if err == nil {
				t.Fatal("包含未知字段的矩阵应加载失败")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("错误 %q 未包含 %q", err, tt.want)
			}
		})
	}
}

// validMatrix 返回一份通过校验的基线矩阵，供各校验用例按需修改。
func validMatrix() *Matrix {
	return &Matrix{
		Schema: SchemaV1,
		Products: []Product{{
			ID:       "demo",
			Source:   "npm",
			Package:  "demo",
			Surfaces: []string{"cli"},
			Versions: []string{"1.0.0"},
		}},
		OSTargets: []OSTarget{{
			ID:     "linux-amd64",
			OS:     "linux",
			Arch:   "amd64",
			Runner: "ubuntu-24.04",
			Layers: []string{"L2", "L3"},
		}},
		Skips: []Skip{{
			Product: "cline",
			Layer:   "L3",
			Reason:  "尚未接入",
		}},
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Matrix)
		want   string
	}{
		{
			name:   "schema 非法",
			mutate: func(m *Matrix) { m.Schema = "axivow.test-matrix/v2" },
			want:   "schema",
		},
		{
			name:   "产品 id 重复",
			mutate: func(m *Matrix) { m.Products = append(m.Products, m.Products[0]) },
			want:   "重复",
		},
		{
			name:   "产品 id 为空",
			mutate: func(m *Matrix) { m.Products[0].ID = "" },
			want:   "id 不能为空",
		},
		{
			name:   "source 非法",
			mutate: func(m *Matrix) { m.Products[0].Source = "brew" },
			want:   "source",
		},
		{
			name:   "versions 为空",
			mutate: func(m *Matrix) { m.Products[0].Versions = nil },
			want:   "versions",
		},
		{
			name:   "OS 目标 id 重复",
			mutate: func(m *Matrix) { m.OSTargets = append(m.OSTargets, m.OSTargets[0]) },
			want:   "重复",
		},
		{
			name:   "os 非法",
			mutate: func(m *Matrix) { m.OSTargets[0].OS = "freebsd" },
			want:   "os",
		},
		{
			name:   "arch 非法",
			mutate: func(m *Matrix) { m.OSTargets[0].Arch = "386" },
			want:   "arch",
		},
		{
			name:   "layers 为空",
			mutate: func(m *Matrix) { m.OSTargets[0].Layers = nil },
			want:   "layers 不能为空",
		},
		{
			name:   "layer 非法",
			mutate: func(m *Matrix) { m.OSTargets[0].Layers = []string{"L2", "L9"} },
			want:   "L9",
		},
		{
			name:   "skip layer 非法",
			mutate: func(m *Matrix) { m.Skips[0].Layer = "L9" },
			want:   "L9",
		},
		{
			name:   "skip product 为空",
			mutate: func(m *Matrix) { m.Skips[0].Product = "" },
			want:   "product 不能为空",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := validMatrix()
			tt.mutate(m)
			err := m.Validate()
			if err == nil {
				t.Fatal("非法矩阵应校验失败")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("错误 %q 未包含 %q", err, tt.want)
			}
		})
	}

	t.Run("skip 指向未接入产品合法", func(t *testing.T) {
		m := validMatrix()
		m.Skips = []Skip{{Product: "not-yet-onboarded", Layer: "L3"}}
		if err := m.Validate(); err != nil {
			t.Errorf("skip 指向未接入产品不应报错: %v", err)
		}
	})
}

func TestLoadRejectsInvalidMatrix(t *testing.T) {
	path := writeTemp(t, "matrix.yaml", `schema: axivow.test-matrix/v1
products:
  - id: dup
    source: npm
    package: dup
    versions: ["1.0.0"]
  - id: dup
    source: npm
    package: dup
    versions: ["2.0.0"]
os_targets:
  - {id: linux-amd64, os: linux, arch: amd64, layers: [L2]}
skips: []
`)
	_, err := Load(path)
	if err == nil {
		t.Fatal("重复产品 id 应加载失败")
	}
	if !strings.Contains(err.Error(), "重复") {
		t.Errorf("错误 %q 未包含重复 id 提示", err)
	}
}

const planYAML = `schema: axivow.test-matrix/v1
products:
  - id: alpha
    source: npm
    package: alpha
    surfaces: [cli]
    versions: ["1.0.0", "1.1.0"]
  - id: beta
    source: github-release
    package: beta
    versions: ["2.0.0"]
os_targets:
  - {id: linux-amd64, os: linux, arch: amd64, runner: r1, layers: [L2, L3]}
  - {id: macos-arm64, os: darwin, arch: arm64, runner: r2, layers: [L2, L3, L4]}
  - {id: windows-amd64, os: windows, arch: amd64, runner: r3, layers: [L2]}
skips:
  - {product: beta, layer: L3, reason: "beta 暂不支持 L3", until: "2026-12-31"}
  - {product: cline, layer: L3, reason: "尚未接入"}
`

func loadPlanMatrix(t *testing.T) *Matrix {
	t.Helper()
	m, err := Load(writeTemp(t, "matrix.yaml", planYAML))
	if err != nil {
		t.Fatalf("加载计划用例矩阵: %v", err)
	}
	return m
}

func TestPlanExpansionAndSkip(t *testing.T) {
	m := loadPlanMatrix(t)

	jobs, err := m.Plan([]string{"L2", "L3"})
	if err != nil {
		t.Fatalf("展开计划: %v", err)
	}

	// alpha：2 个版本 ×（linux 2 层 + mac 2 层 + windows 1 层）= 10；
	// beta：1 个版本 × 同样 5 个组合，但跳过 beta/L3 的 2 个 = 3。
	if len(jobs) != 13 {
		t.Fatalf("job 数量 = %d，期望 13", len(jobs))
	}

	counts := map[string]int{}
	for _, job := range jobs {
		counts[job.Product.ID]++
		if job.Layer == "L4" {
			t.Errorf("未请求 L4，却出现 job: %+v", job)
		}
		if _, skipped := m.Skipped(job.Product.ID, job.Layer); skipped {
			t.Errorf("job 命中跳过规则却仍被展开: %+v", job)
		}
	}
	if counts["alpha"] != 10 {
		t.Errorf("alpha job 数量 = %d，期望 10", counts["alpha"])
	}
	if counts["beta"] != 3 {
		t.Errorf("beta job 数量 = %d，期望 3", counts["beta"])
	}

	var foundBetaLinuxL2 bool
	for _, job := range jobs {
		if job.Product.ID == "beta" && job.Version == "2.0.0" && job.OS.ID == "linux-amd64" && job.Layer == "L2" {
			foundBetaLinuxL2 = true
		}
	}
	if !foundBetaLinuxL2 {
		t.Error("未找到 beta 2.0.0 在 linux-amd64 的 L2 job")
	}
}

func TestPlanRespectsOSTargetLayers(t *testing.T) {
	m := loadPlanMatrix(t)

	jobs, err := m.Plan([]string{"L4"})
	if err != nil {
		t.Fatalf("展开 L4 计划: %v", err)
	}
	// 只有 macos-arm64 声明 L4：alpha 2 个版本 + beta 1 个版本。
	if len(jobs) != 3 {
		t.Fatalf("L4 job 数量 = %d，期望 3", len(jobs))
	}
	for _, job := range jobs {
		if job.OS.ID != "macos-arm64" {
			t.Errorf("L4 job 应仅落在 macos-arm64，实际为 %s", job.OS.ID)
		}
	}

	jobs, err = m.Plan([]string{"L3"})
	if err != nil {
		t.Fatalf("展开 L3 计划: %v", err)
	}
	for _, job := range jobs {
		if job.OS.ID == "windows-amd64" {
			t.Errorf("windows-amd64 未声明 L3，却出现 job: %+v", job)
		}
	}
}

func TestPlanLayerInput(t *testing.T) {
	m := loadPlanMatrix(t)

	once, err := m.Plan([]string{"L2"})
	if err != nil {
		t.Fatalf("展开 L2 计划: %v", err)
	}
	twice, err := m.Plan([]string{"L2", "L2"})
	if err != nil {
		t.Fatalf("展开重复层计划: %v", err)
	}
	if len(once) != len(twice) {
		t.Errorf("重复层导致 job 数量变化: %d vs %d", len(once), len(twice))
	}

	empty, err := m.Plan(nil)
	if err != nil {
		t.Fatalf("展开空层计划: %v", err)
	}
	if len(empty) != 0 {
		t.Errorf("空层计划应返回 0 个 job，实际 %d", len(empty))
	}

	if _, err := m.Plan([]string{"L9"}); err == nil {
		t.Fatal("非法层应返回错误")
	}
}

func TestLoadLockAndLookup(t *testing.T) {
	lock, err := LoadLock("lock.json")
	if err != nil {
		t.Fatalf("加载示例 lock: %v", err)
	}
	if lock.Schema != "axivow.test-lock/v1" {
		t.Errorf("lock schema = %q", lock.Schema)
	}
	if len(lock.Entries) != 3 {
		t.Fatalf("lock entries 数量 = %d，期望 3", len(lock.Entries))
	}

	entry, ok := lock.Lookup("claude-code", "2.1.287")
	if !ok {
		t.Fatal("未找到 claude-code 2.1.287 的 lock 记录")
	}
	if !strings.HasSuffix(entry.URL, "claude-code-2.1.287.tgz") {
		t.Errorf("lock URL 不符合预期: %q", entry.URL)
	}
	if len(entry.SHA256) != 64 {
		t.Errorf("sha256 长度 = %d，期望 64", len(entry.SHA256))
	}
	if entry.FetchedAt == "" {
		t.Error("fetched_at 不应为空")
	}

	if _, ok := lock.Lookup("claude-code", "9.9.9"); ok {
		t.Error("Lookup 对不存在的版本应返回 false")
	}
	if _, ok := lock.Lookup("missing", "2.1.287"); ok {
		t.Error("Lookup 对不存在的产品应返回 false")
	}
}

func TestLoadLockTempFile(t *testing.T) {
	path := writeTemp(t, "lock.json", `{
  "schema": "axivow.test-lock/v1",
  "entries": [
    {"product": "demo", "version": "1.0.0", "url": "https://example.com/demo-1.0.0.tgz", "sha256": "0000000000000000000000000000000000000000000000000000000000000000", "fetched_at": "2026-10-31T00:00:00Z"},
    {"product": "demo", "version": "1.1.0", "url": "https://example.com/demo-1.1.0.tgz", "sha256": "1111111111111111111111111111111111111111111111111111111111111111", "fetched_at": "2026-10-31T00:00:00Z"}
  ]
}`)
	lock, err := LoadLock(path)
	if err != nil {
		t.Fatalf("加载临时 lock: %v", err)
	}
	entry, ok := lock.Lookup("demo", "1.1.0")
	if !ok {
		t.Fatal("未找到 demo 1.1.0 的 lock 记录")
	}
	if entry.URL != "https://example.com/demo-1.1.0.tgz" {
		t.Errorf("lock URL = %q", entry.URL)
	}

	if _, err := LoadLock(writeTemp(t, "broken.json", `{`)); err == nil {
		t.Error("非法 JSON 应返回错误")
	}
}
