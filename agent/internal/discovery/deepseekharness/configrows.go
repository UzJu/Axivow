package deepseekharness

// Cordis 配置行读取。只解析静态 YAML 结构：`!!js` 表达式一律标记 dynamic
// 且不执行、不取值。env/header 只采集键名，绝不读取或上报值。

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// configRow 是配置里的一行插件定义。只保留与资产发现相关的非秘密字段。
type configRow struct {
	Name       string
	ConfigKeys []string
	Transport  string
	Command    string
	URL        string
	Model      string
	Provider   string
	BaseURL    string
	Endpoint   string
	EnvKeys    []string
	HeaderKeys []string
	Dynamic    bool
	SourcePath string
}

// profileConfigRows 汇总 profile 自身与每个选中 bundle 的 patch 行。
// complete=false 表示至少一个配置来源存在但无法解析。
func profileConfigRows(opts Options, profileDir string, profile profileManifest) ([]configRow, bool, []string) {
	complete := true
	var unresolved []string
	var rows []configRow
	paths := []string{
		filepath.Join(profileDir, "cordis.yml"),
		filepath.Join(profileDir, "cordis.patch.yml"),
	}
	for _, name := range profile.DSH.Profile.Bundles {
		name = strings.TrimSpace(name)
		if !safePackageName(name) {
			continue
		}
		bundleDir := filepath.Join(profileDir, "node_modules", filepath.FromSlash(name))
		data, err := opts.ReadFile(filepath.Join(bundleDir, "package.json"))
		if err != nil {
			continue
		}
		var manifest bundleManifest
		if err := json.Unmarshal(data, &manifest); err != nil {
			complete = false
			unresolved = append(unresolved, "bundle manifest 无法解析："+name)
			continue
		}
		patch := firstPatch(manifest.DSH.Bundle.Patch)
		if patch == "" || !safeRelativePath(patch) {
			continue
		}
		paths = append(paths, filepath.Join(bundleDir, filepath.FromSlash(patch)))
	}
	for _, path := range paths {
		data, err := opts.ReadFile(path)
		if err != nil {
			if !os.IsNotExist(err) {
				complete = false
				unresolved = append(unresolved, "配置不可读："+path)
			}
			continue
		}
		parsed, err := parseConfigRows(data)
		if err != nil {
			complete = false
			unresolved = append(unresolved, "配置无法解析："+path)
			continue
		}
		for i := range parsed {
			parsed[i].SourcePath = path
		}
		rows = append(rows, parsed...)
	}
	return rows, complete, unresolved
}

// parseConfigRows 读取顶层行与 `insert` 行。值为 `!!js` 的整行标记 dynamic。
func parseConfigRows(data []byte) ([]configRow, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if len(root.Content) == 0 {
		return nil, nil
	}
	doc := root.Content[0]
	if doc.Kind != yaml.SequenceNode {
		return nil, nil
	}
	var rows []configRow
	for _, item := range doc.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		if insert := mappingValue(item, "insert"); insert != nil && insert.Kind == yaml.SequenceNode {
			for _, entry := range insert.Content {
				if row, ok := parseConfigRow(entry); ok {
					rows = append(rows, row)
				}
			}
			continue
		}
		if row, ok := parseConfigRow(item); ok {
			rows = append(rows, row)
		}
	}
	return rows, nil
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
