package deepseekharness

// Cordis 配置行读取。只解析静态 YAML 结构：`!!js` 表达式一律标记 dynamic
// 且不执行、不取值。env/header 只采集键名，绝不读取或上报值。

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// configRow 是配置里的一行插件定义。只保留与资产发现相关的非秘密字段。
type configRow struct {
	ServerName                      string
	SkillDirs                       []string
	BundledSkillDir                 string
	parent                          string
	ID, Profile, ProfileDir, Bundle string
	Disabled                        bool
	node                            *yaml.Node
	inserted                        bool
	Name                            string
	ConfigKeys                      []string
	Transport                       string
	Command                         string
	URL                             string
	Model                           string
	Provider                        string
	BaseURL                         string
	Endpoint                        string
	EnvKeys                         []string
	HeaderKeys                      []string
	Dynamic                         bool
	SourcePath                      string
}

// profileConfigRows composes static entries in declaration order. Dynamic
// config is retained as unknown evidence and never evaluated.
func profileConfigRows(opts Options, profileDir string, bundles []configRow) ([]configRow, []string) {
	var unresolved []string
	var layers []configRow
	for i, path := range []string{
		filepath.Join(profileDir, "cordis.yml"),
		filepath.Join(profileDir, "cordis.patch.yml"),
		filepath.Join(opts.HarnessHome, "cordis.patch.yml"),
	} {
		data, err := opts.ReadFile(path)
		if os.IsNotExist(err) {
			if i == 0 {
				layers = append(layers, bundles...)
			}
			continue
		}
		if err != nil {
			unresolved = append(unresolved, readFailure(err, "patch_unreadable")+": "+path)
		} else if entries, err := readConfigLayer(data, path, ""); err != nil {
			unresolved = append(unresolved, "patch_parse_failed: "+path)
		} else {
			layers = append(layers, entries...)
		}
		if i == 0 {
			layers = append(layers, bundles...)
		}
	}
	var ids []string
	byID := map[string]configRow{}
	for _, op := range layers {
		id := op.ID
		if op.inserted || (mappingValue(op.node, "name") != nil && op.Bundle == "" && byID[id].node == nil) {
			if op.parent != "" {
				parent := byID[op.parent]
				if parent.node == nil || scalarString(mappingValue(parent.node, "group")) != "true" {
					continue
				}
			}
			if id == "" {
				id = fmt.Sprintf("row-%d", len(ids)+1)
			}
			if _, exists := byID[id]; !exists {
				ids = append(ids, id)
			} else {
				continue
			}
			op.ID = id
			byID[id] = op
			continue
		}
		current, exists := byID[id]
		if !exists {
			continue
		} // upstream allows one overlay shared by several surfaces
		if scalarString(mappingValue(op.node, "remove")) == "true" {
			current.node = nil
			byID[id] = current
			continue
		}
		if current.node == nil {
			continue
		}
		if name := scalarString(mappingValue(op.node, "name")); name != "" && name != scalarString(mappingValue(current.node, "name")) {
			continue
		}
		if replacement := mappingValue(op.node, "replace"); replacement != nil && replacement.Kind == yaml.MappingNode {
			current.node = replacement
		} else {
			current.node = mergeRow(current.node, op.node)
		}
		current.SourcePath = op.SourcePath
		if op.Bundle != "" {
			current.Bundle = op.Bundle
		}
		byID[id] = current
	}
	var rows []configRow
	for _, id := range ids {
		op := byID[id]
		if op.node == nil {
			continue
		}
		if row, ok := parseConfigRow(op.node); ok {
			for parent := op.parent; parent != ""; parent = byID[parent].parent {
				ancestor := byID[parent]
				if ancestor.node == nil || scalarString(mappingValue(ancestor.node, "disabled")) == "true" {
					row.Disabled = true
					break
				}
			}
			row.ID, row.Profile, row.ProfileDir, row.Bundle, row.SourcePath = id, filepath.Base(profileDir), profileDir, op.Bundle, op.SourcePath
			rows = append(rows, row)
		}
	}
	return rows, unresolved
}

func readConfigLayer(data []byte, path, bundle string) ([]configRow, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if len(root.Content) == 0 {
		return nil, nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("expected patch sequence")
	}
	var rows []configRow
	var add func(*yaml.Node, bool, string)
	add = func(node *yaml.Node, inserted bool, parent string) {
		id := scalarString(mappingValue(node, "id"))
		if id == "" && scalarString(mappingValue(node, "group")) == "true" {
			id = fmt.Sprintf("@group:%s:%d", path, len(rows)+1)
		}
		rows = append(rows, configRow{ID: id, SourcePath: path, Bundle: bundle, node: node, inserted: inserted, parent: parent})
		if children := mappingValue(node, "config"); scalarString(mappingValue(node, "group")) == "true" && children != nil && children.Kind == yaml.SequenceNode {
			for _, child := range children.Content {
				add(child, true, id)
			}
		}
	}
	for _, node := range doc.Content {
		if node.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("expected patch mapping")
		}
		if insert := mappingValue(node, "insert"); insert != nil {
			if insert.Kind != yaml.SequenceNode {
				return nil, fmt.Errorf("expected insert sequence")
			}
			for _, item := range insert.Content {
				add(item, true, scalarString(mappingValue(node, "id")))
			}
		} else {
			add(node, false, "")
		}
	}
	return rows, nil
}

// mergeRow applies top-level overrides without evaluating YAML tags.
func mergeRow(base, patch *yaml.Node) *yaml.Node {
	out := *base
	out.Content = append([]*yaml.Node(nil), base.Content...)
	for i := 0; i+1 < len(patch.Content); i += 2 {
		key, value := patch.Content[i], patch.Content[i+1]
		found := false
		for j := 0; j+1 < len(out.Content); j += 2 {
			if out.Content[j].Value != key.Value {
				continue
			}

			out.Content[j+1] = value
			found = true
			break
		}
		if !found {
			out.Content = append(out.Content, key, value)
		}
	}
	return &out
}

func parseConfigRow(node *yaml.Node) (configRow, bool) {
	if node.Kind != yaml.MappingNode {
		return configRow{}, false
	}
	row := configRow{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i].Value, node.Content[i+1]
		switch key {
		case "name":
			row.Name = strings.TrimSpace(value.Value)
		case "disabled":
			row.Disabled = value.Value == "true"
		case "config":
			if value.Kind != yaml.MappingNode {
				row.Dynamic = nodeHasJSTag(value)
				continue
			}
			for j := 0; j+1 < len(value.Content); j += 2 {
				configKey, configValue := value.Content[j].Value, value.Content[j+1]
				row.ConfigKeys = append(row.ConfigKeys, configKey)
				if nodeHasJSTag(configValue) {
					row.Dynamic = true
					continue
				}
				switch strings.ToLower(configKey) {
				case "servername":
					row.ServerName = scalarString(configValue)
				case "customskilldirs":
					if configValue.Kind == yaml.SequenceNode {
						for _, value := range configValue.Content {
							if !nodeHasJSTag(value) {
								row.SkillDirs = append(row.SkillDirs, scalarString(value))
							}
						}
					}
				case "bundledskilldir":
					row.BundledSkillDir = scalarString(configValue)
				case "transport":
					row.Transport = scalarString(configValue)
				case "command":
					row.Command = scalarString(configValue)
				case "url":
					row.URL = scalarString(configValue)
				case "model":
					row.Model = scalarString(configValue)
				case "provider":
					row.Provider = scalarString(configValue)
				case "base_url", "baseurl":
					row.BaseURL = scalarString(configValue)
				case "endpoint":
					row.Endpoint = scalarString(configValue)
				case "env":
					row.EnvKeys = mappingKeys(configValue)
				case "headers":
					row.HeaderKeys = mappingKeys(configValue)
				}
			}
		}
	}
	if row.Name == "" {
		return configRow{}, false
	}
	sort.Strings(row.EnvKeys)
	sort.Strings(row.HeaderKeys)
	return row, true
}

func mappingValue(node *yaml.Node, key string) *yaml.Node {
	if node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

// scalarString 只接受标量字符串；映射/序列不作为配置值。
func scalarString(node *yaml.Node) string {
	if node == nil || node.Kind != yaml.ScalarNode {
		return ""
	}
	return strings.TrimSpace(node.Value)
}

// mappingKeys 只返回键名，值原地丢弃。
func mappingKeys(node *yaml.Node) []string {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	keys := make([]string, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		if key := strings.TrimSpace(node.Content[i].Value); key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}
