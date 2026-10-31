// Hermes shell hook 的 consent 只读探测。
//
// Hermes 对每个 (event, command) 组合要求首次确认，并把结果持久化到
// ~/.hermes/shell-hooks-allowlist.json；非 TTY 运行还需要 --accept-hooks、
// HERMES_ACCEPT_HOOKS=1 或 config.yaml 顶层 hooks_auto_accept: true。Axivow
// 只读这两处状态，绝不创建或修改：写 allowlist 等于绕过用户确认。
//
// 本文件只有读取路径；任何“修复 consent”的行为都必须由用户在 Hermes 中完成。

package hermes

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ConsentStatus 是 Axivow 自有 Hermes 条目的 consent 状态。
type ConsentStatus string

const (
	// ConsentTrusted 表示全部自有 (event, command) 组合都已在允许列表中。
	ConsentTrusted ConsentStatus = "trusted"
	// ConsentAutoAccept 表示 config.yaml 开启了 hooks_auto_accept。
	ConsentAutoAccept ConsentStatus = "auto_accept"
	// ConsentPartial 表示只有部分自有组合被确认。
	ConsentPartial ConsentStatus = "partial"
	// ConsentUntrusted 表示没有任何自有组合被确认（含尚未安装 hook）。
	ConsentUntrusted ConsentStatus = "untrusted"
	// ConsentUnknown 表示配置或许可文件不可读/损坏，无法判断。
	ConsentUnknown ConsentStatus = "unknown"
)

// AllowlistPath 返回 Hermes 的 shell hook 允许列表路径。
func AllowlistPath(home string) string {
	return filepath.Join(HermesHome(home), "shell-hooks-allowlist.json")
}

type consentAllowlist struct {
	Approvals []consentApproval `json:"approvals"`
}

type consentApproval struct {
	Event   string `json:"event"`
	Command string `json:"command"`
}

// ReadConsent 报告 home 下 Axivow 自有 Hermes 条目的 consent 状态。
//
// 判定顺序：config.yaml 可读且 hooks_auto_accept 为 true → auto_accept；
// 否则按 config.yaml 中实际安装的自有 (event, command) 逐一比对允许列表，
// 全部命中 → trusted，部分命中 → partial，全未命中 → untrusted；配置或许可
// 文件不可读/损坏 → unknown。函数只读，不会创建任何文件。
func ReadConsent(home string) ConsentStatus {
	doc, err := readConfigDocument(ConfigPath(home))
	if err != nil {
		return ConsentUnknown
	}
	autoAccept, known := topLevelBool(doc, autoAcceptKey)
	if !known {
		return ConsentUnknown
	}
	if autoAccept {
		return ConsentAutoAccept
	}
	required := managedConsentPairs(doc)
	if len(required) == 0 {
		return ConsentUntrusted
	}
	approvals, ok := readAllowlist(AllowlistPath(home))
	if !ok {
		return ConsentUnknown
	}
	approved := make(map[[2]string]bool, len(approvals))
	for _, approval := range approvals {
		approved[[2]string{approval.Event, approval.Command}] = true
	}
	matched := 0
	for _, pair := range required {
		if approved[pair] {
			matched++
		}
	}
	switch {
	case matched == 0:
		return ConsentUntrusted
	case matched == len(required):
		return ConsentTrusted
	default:
		return ConsentPartial
	}
}

// readConfigDocument 读取并解析 config.yaml。文件不存在视为空配置（尚未安装
// hook），不视为错误；读取失败或语法错误返回错误。
func readConfigDocument(path string) (*yaml.Node, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeConfigDocument(data)
}

// topLevelBool 读取顶层布尔键。键不存在时返回 (false, true)；值不是可识别的
// 布尔标量时按“未开启”处理，但不报告 unknown（只有读取/解析失败才 unknown）。
func topLevelBool(doc *yaml.Node, key string) (bool, bool) {
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return false, false
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return false, false
	}
	value := mappingValue(root, key)
	if value == nil {
		return false, true
	}
	if value.Kind != yaml.ScalarNode {
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(value.Value)) {
	case "true", "yes", "on":
		return true, true
	case "false", "no", "off":
		return false, true
	default:
		return false, true
	}
}

// managedConsentPairs 返回 config.yaml 中每个自有条目的 (event, command)，
// 即 Hermes 要求逐项确认的键。
func managedConsentPairs(doc *yaml.Node) [][2]string {
	root := mappingValue(doc.Content[0], hooksKey)
	if root == nil || root.Kind != yaml.MappingNode {
		return nil
	}
	var pairs [][2]string
	for i := 0; i+1 < len(root.Content); i += 2 {
		event := root.Content[i].Value
		seq := root.Content[i+1]
		if seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			command := mappingValue(item, commandKey)
			if command == nil || command.Kind != yaml.ScalarNode {
				continue
			}
			if strings.Contains(command.Value, ManagedHookMarker) {
				pairs = append(pairs, [2]string{event, command.Value})
			}
		}
	}
	return pairs
}

// readAllowlist 读取允许列表；文件不存在表示还没有任何确认（正常首次状态），
// 读取失败或 JSON 损坏返回 ok=false。
func readAllowlist(path string) ([]consentApproval, bool) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		return nil, false
	}
	var file consentAllowlist
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, false
	}
	return file.Approvals, true
}
