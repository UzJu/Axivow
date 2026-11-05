// Package matrix 实现 Axivow 声明式测试矩阵的配置加载、校验与计划展开。
//
// 矩阵描述"哪些产品版本要在哪些 OS 目标上执行哪些测试层"，是后续矩阵 runner
// 的输入来源。配置格式通过 schema 字段显式版本化；加载时拒绝未知字段，避免
// 拼写错误被静默忽略。
package matrix

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SchemaV1 是当前支持的测试矩阵 schema 版本。
const SchemaV1 = "axivow.test-matrix/v1"

// 允许的枚举值。切片同时用于校验与错误提示，保持稳定顺序。
var (
	allowedSources = []string{"npm", "github-release", "vscode-vsix", "install-script"}
	allowedOS      = []string{"linux", "darwin", "windows"}
	allowedArch    = []string{"amd64", "arm64"}
	// 测试层从 L0 到 L4 由轻到重，顺序固定。
	allowedLayers = []string{"L0", "L1", "L2", "L3", "L4"}
)

// Matrix 是测试矩阵根配置。
type Matrix struct {
	Schema    string     `yaml:"schema"`
	Products  []Product  `yaml:"products"`
	OSTargets []OSTarget `yaml:"os_targets"`
	Skips     []Skip     `yaml:"skips"`
}

// Product 描述一个被测 AI 产品及其版本通道。
type Product struct {
	ID       string   `yaml:"id"`
	Source   string   `yaml:"source"`
	Package  string   `yaml:"package"`
	Surfaces []string `yaml:"surfaces"`
	Versions []string `yaml:"versions"`
	Hooks    Hooks    `yaml:"hooks"`
	E2E      E2E      `yaml:"e2e"`
}

// Hooks 描述产品 Hook 接入方式与版本能力下限。
type Hooks struct {
	Mode         string `yaml:"mode"`
	Floor        string `yaml:"floor"`
	HeadlessFlag string `yaml:"headless_flag"`
}

// E2E 描述产品端到端测试使用的 runner 与协议类型。
type E2E struct {
	Runner   string `yaml:"runner"`
	Protocol string `yaml:"protocol"`
}

// OSTarget 描述一个可调度的操作系统目标及其支持的测试层。
type OSTarget struct {
	ID     string   `yaml:"id"`
	OS     string   `yaml:"os"`
	Arch   string   `yaml:"arch"`
	Runner string   `yaml:"runner"`
	Layers []string `yaml:"layers"`
}

// Skip 描述需要跳过的产品/测试层组合。
//
// Product 允许指向尚未出现在 Products 中的产品（例如规划中的 cline），
// Until 仅作为说明字段记录，不参与计划过滤。
type Skip struct {
	Product string `yaml:"product"`
	Layer   string `yaml:"layer"`
	Reason  string `yaml:"reason"`
	Until   string `yaml:"until"`
}

// Job 是计划展开后的一个具体执行单元：产品版本 × OS 目标 × 测试层。
type Job struct {
	Product Product
	Version string
	OS      OSTarget
	Layer   string
}

// Load 从 path 读取并解析测试矩阵。
//
// 解码启用 yaml.KnownFields(true)，未知字段会直接报错；解析成功后立即调用
// Validate，因此返回的 Matrix 可以直接交给 Plan 使用。
func Load(path string) (*Matrix, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开测试矩阵 %s: %w", path, err)
	}
	defer f.Close()

	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)

	var m Matrix
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("测试矩阵 %s 为空", path)
		}
		return nil, fmt.Errorf("解析测试矩阵 %s: %w", path, err)
	}

	// 一个矩阵文件只允许一个 YAML 文档，避免后续内容被静默忽略。
	var extra yaml.Node
	switch err := dec.Decode(&extra); {
	case err == nil:
		return nil, fmt.Errorf("测试矩阵 %s 包含多个 YAML 文档", path)
	case !errors.Is(err, io.EOF):
		return nil, fmt.Errorf("解析测试矩阵 %s: %w", path, err)
	}

	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("校验测试矩阵 %s: %w", path, err)
	}
	return &m, nil
}

// Validate 校验 schema 版本、必填字段、枚举值和重复 id。
//
// 所有问题聚合返回，便于一次修正全部配置错误。skips.product 不做存在性校验，
// 允许提前登记尚未接入的产品。
func (m *Matrix) Validate() error {
	var problems []error

	if m.Schema != SchemaV1 {
		problems = append(problems, fmt.Errorf("schema 必须为 %q，实际为 %q", SchemaV1, m.Schema))
	}

	seenProducts := make(map[string]struct{}, len(m.Products))
	for i, p := range m.Products {
		label := fmt.Sprintf("products[%d]", i)
		if p.ID != "" {
			label = fmt.Sprintf("products[%d] (%s)", i, p.ID)
		}

		if p.ID == "" {
			problems = append(problems, fmt.Errorf("%s: id 不能为空", label))
		} else if _, ok := seenProducts[p.ID]; ok {
			problems = append(problems, fmt.Errorf("%s: 产品 id %q 重复", label, p.ID))
		} else {
			seenProducts[p.ID] = struct{}{}
		}

		if p.Source == "" {
			problems = append(problems, fmt.Errorf("%s: source 不能为空", label))
		} else if !contains(allowedSources, p.Source) {
			problems = append(problems, fmt.Errorf("%s: 非法的 source %q（允许 %s）", label, p.Source, strings.Join(allowedSources, ", ")))
		}

		if len(p.Versions) == 0 {
			problems = append(problems, fmt.Errorf("%s: versions 不能为空", label))
		}
	}

	seenTargets := make(map[string]struct{}, len(m.OSTargets))
	for i, target := range m.OSTargets {
		label := fmt.Sprintf("os_targets[%d]", i)
		if target.ID != "" {
			label = fmt.Sprintf("os_targets[%d] (%s)", i, target.ID)
		}

		if target.ID == "" {
			problems = append(problems, fmt.Errorf("%s: id 不能为空", label))
		} else if _, ok := seenTargets[target.ID]; ok {
			problems = append(problems, fmt.Errorf("%s: OS 目标 id %q 重复", label, target.ID))
		} else {
			seenTargets[target.ID] = struct{}{}
		}

		if target.OS == "" {
			problems = append(problems, fmt.Errorf("%s: os 不能为空", label))
		} else if !contains(allowedOS, target.OS) {
			problems = append(problems, fmt.Errorf("%s: 非法的 os %q（允许 %s）", label, target.OS, strings.Join(allowedOS, ", ")))
		}

		if target.Arch == "" {
			problems = append(problems, fmt.Errorf("%s: arch 不能为空", label))
		} else if !contains(allowedArch, target.Arch) {
			problems = append(problems, fmt.Errorf("%s: 非法的 arch %q（允许 %s）", label, target.Arch, strings.Join(allowedArch, ", ")))
		}

		if len(target.Layers) == 0 {
			problems = append(problems, fmt.Errorf("%s: layers 不能为空", label))
		} else {
			for _, layer := range target.Layers {
				if !contains(allowedLayers, layer) {
					problems = append(problems, fmt.Errorf("%s: 非法的测试层 %q（允许 %s）", label, layer, strings.Join(allowedLayers, ", ")))
				}
			}
		}
	}

	for i, skip := range m.Skips {
		label := fmt.Sprintf("skips[%d]", i)
		if skip.Product == "" {
			problems = append(problems, fmt.Errorf("%s: product 不能为空", label))
		}
		if skip.Layer == "" {
			problems = append(problems, fmt.Errorf("%s: layer 不能为空", label))
		} else if !contains(allowedLayers, skip.Layer) {
			problems = append(problems, fmt.Errorf("%s: 非法的测试层 %q（允许 %s）", label, skip.Layer, strings.Join(allowedLayers, ", ")))
		}
	}

	return errors.Join(problems...)
}

// Product 按 id 查找产品声明。
func (m *Matrix) Product(id string) (Product, bool) {
	for _, p := range m.Products {
		if p.ID == id {
			return p, true
		}
	}
	return Product{}, false
}

// Skipped 返回第一条命中产品与测试层的跳过规则。
func (m *Matrix) Skipped(product, layer string) (Skip, bool) {
	for _, skip := range m.Skips {
		if skip.Product == product && skip.Layer == layer {
			return skip, true
		}
	}
	return Skip{}, false
}

// Plan 把矩阵展开为具体 job：产品 × 版本 × OS 目标 × 测试层。
//
// layers 是本次要执行的测试层；OS 目标只展开其 layers 中声明的层（例如只有
// macOS/Windows VM 声明 L4），因此两个集合取交集。重复请求的层只展开一次。
// 命中 skips 的产品/层组合会被排除。返回顺序稳定：产品、版本、OS 目标、层
// 均按配置中的顺序。
func (m *Matrix) Plan(layers []string) ([]Job, error) {
	wanted := make([]string, 0, len(layers))
	seen := make(map[string]struct{}, len(layers))
	for _, layer := range layers {
		if !contains(allowedLayers, layer) {
			return nil, fmt.Errorf("非法的测试层 %q（允许 %s）", layer, strings.Join(allowedLayers, ", "))
		}
		if _, ok := seen[layer]; ok {
			continue
		}
		seen[layer] = struct{}{}
		wanted = append(wanted, layer)
	}

	jobs := make([]Job, 0)
	for _, p := range m.Products {
		for _, version := range p.Versions {
			for _, target := range m.OSTargets {
				for _, layer := range wanted {
					if !contains(target.Layers, layer) {
						continue
					}
					if _, skipped := m.Skipped(p.ID, layer); skipped {
						continue
					}
					jobs = append(jobs, Job{
						Product: p,
						Version: version,
						OS:      target,
						Layer:   layer,
					})
				}
			}
		}
	}
	return jobs, nil
}

// contains 判断 value 是否在 list 中。
func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
