// Package manifest 定义 L4 VM 测试矩阵清单的格式、严格加载、校验与计划展开。
//
// 清单文件使用 YAML，由仓库已有的 go.yaml.in/yaml/v3 严格解析：未知字段在
// 加载阶段报错，多文档与类型错误同样拒绝。语义校验（枚举、唯一性等）由
// Validate 负责。
package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

// SchemaV1 是当前支持的清单 schema 标识。
const SchemaV1 = "axivow.vm-matrix/v1"

// Manifest 是 L4 VM 测试矩阵的顶层清单。
type Manifest struct {
	Schema  string   `yaml:"schema"`
	Targets []Target `yaml:"targets"`
}

// Target 描述一个待测 VM 目标及其启用的测试层。
type Target struct {
	ID      string            `yaml:"id"`
	OS      string            `yaml:"os"` // darwin | windows | linux
	Version string            `yaml:"version"`
	Arch    string            `yaml:"arch"`   // arm64 | amd64
	Runner  string            `yaml:"runner"` // tart | parallels | ssh | winrm | local
	Image   string            `yaml:"image"`
	Package string            `yaml:"package"` // pkg/msi/deb/rpm 路径模板
	Layers  []string          `yaml:"layers"`  // install | upgrade | uninstall | service | permissions
	Env     map[string]string `yaml:"env"`
}

// Job 是一个目标与测试层的组合，由 Plan 展开得到。
type Job struct {
	Target Target
	Layer  string
}

var (
	validOS = map[string]struct{}{
		"darwin":  {},
		"windows": {},
		"linux":   {},
	}
	validArch = map[string]struct{}{
		"arm64": {},
		"amd64": {},
	}
	validRunner = map[string]struct{}{
		"tart":      {},
		"parallels": {},
		"ssh":       {},
		"winrm":     {},
		"local":     {},
	}
	validLayers = map[string]struct{}{
		"install":     {},
		"upgrade":     {},
		"uninstall":   {},
		"service":     {},
		"permissions": {},
	}
)

// Load 读取并严格解析清单文件。未知字段、重复键和类型错误会在加载阶段返回
// 错误；语义校验（枚举、唯一性等）需要调用 Validate。
func Load(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("manifest: read %s: %w", path, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	var m Manifest
	if err := decoder.Decode(&m); err != nil {
		return nil, fmt.Errorf("manifest %s: %w", path, normalizeDecodeError(err))
	}
	var extra any
	switch err := decoder.Decode(&extra); {
	case err == io.EOF:
		return &m, nil
	case err == nil:
		return nil, fmt.Errorf("manifest %s: 不支持同一文件中的多个 YAML 文档", path)
	default:
		return nil, fmt.Errorf("manifest %s: %w", path, normalizeDecodeError(err))
	}
}

// normalizeDecodeError 把 yaml.v3 的 "field X not found in type" 统一成稳定的
// "unknown field" 文案，避免测试和调用方依赖上游错误格式。
func normalizeDecodeError(err error) error {
	const marker = "field "
	msg := err.Error()
	index := strings.Index(msg, marker)
	if index < 0 {
		return err
	}
	rest := msg[index+len(marker):]
	if end := strings.Index(rest, " not found in type "); end > 0 {
		return fmt.Errorf("unknown field %q", rest[:end])
	}
	return err
}

// Validate 校验清单的 schema、目标唯一性和字段枚举。
func (m *Manifest) Validate() error {
	if m == nil {
		return errors.New("manifest: nil manifest")
	}
	if m.Schema != SchemaV1 {
		return fmt.Errorf("manifest: unsupported schema %q, want %q", m.Schema, SchemaV1)
	}

	seen := make(map[string]struct{}, len(m.Targets))
	for i, target := range m.Targets {
		prefix := fmt.Sprintf("targets[%d]", i)
		if target.ID == "" {
			return fmt.Errorf("manifest: %s: id is required", prefix)
		}
		if _, exists := seen[target.ID]; exists {
			return fmt.Errorf("manifest: %s: duplicate target id %q", prefix, target.ID)
		}
		seen[target.ID] = struct{}{}

		if _, ok := validOS[target.OS]; !ok {
			return fmt.Errorf("manifest: %s (%s): invalid os %q", prefix, target.ID, target.OS)
		}
		if _, ok := validArch[target.Arch]; !ok {
			return fmt.Errorf("manifest: %s (%s): invalid arch %q", prefix, target.ID, target.Arch)
		}
		if _, ok := validRunner[target.Runner]; !ok {
			return fmt.Errorf("manifest: %s (%s): invalid runner %q", prefix, target.ID, target.Runner)
		}
		if len(target.Layers) == 0 {
			return fmt.Errorf("manifest: %s (%s): layers must not be empty", prefix, target.ID)
		}
		for _, layer := range target.Layers {
			if _, ok := validLayers[layer]; !ok {
				return fmt.Errorf("manifest: %s (%s): invalid layer %q", prefix, target.ID, layer)
			}
		}
		if target.Package == "" {
			return fmt.Errorf("manifest: %s (%s): package is required", prefix, target.ID)
		}
	}
	return nil
}

// Plan 将清单展开为待执行 job。
//
// layers 为空时按每个目标声明的层顺序展开全部层；否则按传入层的顺序过滤，
// 只保留目标实际声明的层。传入非法层名会返回错误。Plan 会先执行 Validate。
func (m *Manifest) Plan(layers []string) ([]Job, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}

	if len(layers) == 0 {
		jobs := make([]Job, 0)
		for _, target := range m.Targets {
			for _, layer := range target.Layers {
				jobs = append(jobs, Job{Target: target, Layer: layer})
			}
		}
		return jobs, nil
	}

	for _, layer := range layers {
		if _, ok := validLayers[layer]; !ok {
			return nil, fmt.Errorf("manifest: invalid requested layer %q", layer)
		}
	}

	jobs := make([]Job, 0, len(m.Targets)*len(layers))
	for _, target := range m.Targets {
		for _, layer := range layers {
			if targetHasLayer(target, layer) {
				jobs = append(jobs, Job{Target: target, Layer: layer})
			}
		}
	}
	return jobs, nil
}

func targetHasLayer(target Target, layer string) bool {
	for _, candidate := range target.Layers {
		if candidate == layer {
			return true
		}
	}
	return false
}
