package egress

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// ConfigAdmissionOptions configures managed-config rewriting.
type ConfigAdmissionOptions struct {
	Enabled   bool
	Path      string
	StateFile string
}

// WithConfigAdmission enables managed-config rewriting.
func WithConfigAdmission(opts ConfigAdmissionOptions) ManagerOption {
	return func(m *Manager) { m.configOpts = opts }
}

type configAdmissionState struct {
	Added       []string `json:"added"`
	CreatedFile bool     `json:"created_file"`
	// Path 记录被改写的托管配置路径，供 purge 不加载配置时离线恢复。
	Path string `json:"path,omitempty"`
}

// ApplyConfigAdmission merges WebFetch deny rules for the exact blocked hosts
// into Claude Code's managed settings. Unknown keys are preserved, and only
// entries recorded in the state file are ever removed again.
func ApplyConfigAdmission(path, statePath string, blocked []string) (LayerResult, error) {
	result := LayerResult{Layer: "config"}
	if path == "" {
		result.State = StateUnsupported
		result.Reason = "未配置托管配置路径"
		return result, errors.New("托管配置路径为空")
	}
	if statePath == "" {
		result.State = StateUnsupported
		result.Reason = "未配置状态文件，无法安全回滚"
		return result, errors.New("托管配置状态文件为空")
	}
	original, err := os.ReadFile(path)
	createdFile := false
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			result.State = StateFailed
			result.Reason = "读取托管配置失败"
			return result, err
		}
		createdFile = true
		original = []byte("{}")
	}
	var root map[string]any
	if err := json.Unmarshal(original, &root); err != nil {
		result.State = StateFailed
		result.Reason = "托管配置不是有效 JSON，拒绝覆盖"
		return result, err
	}
	if root == nil {
		root = map[string]any{}
	}
	var previous configAdmissionState
	if data, err := os.ReadFile(statePath); err == nil {
		_ = json.Unmarshal(data, &previous)
	}
	permissions := objectAt(root, "permissions")
	deny := stringSlice(permissions["deny"])
	deny = removeStrings(deny, previous.Added)

	added := make([]string, 0, len(blocked))
	wildcards := 0
	for _, host := range blocked {
		host = NormalizeHost(host)
		if host == "" {
			continue
		}
		if IsWildcard(host) {
			wildcards++
			continue
		}
		entry := "WebFetch(domain:" + host + ")"
		added = append(added, entry)
	}
	sort.Strings(added)
	deny = append(deny, added...)
	sort.Strings(deny)
	permissions["deny"] = toAnySlice(deny)
	root["permissions"] = permissions

	updated, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		result.State = StateFailed
		return result, err
	}
	updated = append(updated, '\n')
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		result.State = StateFailed
		result.Reason = "创建托管配置目录失败"
		return result, err
	}
	if err := writeFileAtomic(path, updated, 0o644); err != nil {
		result.State = StateFailed
		result.Reason = "写入托管配置失败"
		return result, err
	}
	state := configAdmissionState{Added: added, CreatedFile: createdFile || previous.CreatedFile, Path: path}
	data, err := json.Marshal(state)
	if err != nil {
		result.State = StateFailed
		result.Reason = "序列化托管配置状态失败"
		return result, err
	}
	if err := os.WriteFile(statePath, data, 0o600); err != nil {
		result.State = StateFailed
		result.Reason = "写入托管配置状态失败"
		return result, err
	}
	if wildcards > 0 {
		result.State = StatePartial
		result.Reason = fmt.Sprintf("%d 个通配主机无法用 WebFetch domain 规则表达", wildcards)
		return result, nil
	}
	result.State = StateApplied
	return result, nil
}

// RevertConfigAdmission removes only the entries this agent added.
func RevertConfigAdmission(path, statePath string) (LayerResult, error) {
	result := LayerResult{Layer: "config"}
	if path == "" || statePath == "" {
		result.State = StateOff
		return result, nil
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			result.State = StateOff
			return result, nil
		}
		result.State = StateFailed
		return result, err
	}
	var state configAdmissionState
	if err := json.Unmarshal(data, &state); err != nil {
		result.State = StateFailed
		result.Reason = "状态文件损坏"
		return result, err
	}
	original, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_ = os.Remove(statePath)
			result.State = StateOff
			return result, nil
		}
		result.State = StateFailed
		return result, err
	}
	var root map[string]any
	if err := json.Unmarshal(original, &root); err != nil {
		result.State = StateFailed
		result.Reason = "托管配置不是有效 JSON"
		return result, err
	}
	permissions, ok := root["permissions"].(map[string]any)
	if !ok {
		_ = os.Remove(statePath)
		result.State = StateReverted
		return result, nil
	}
	deny := removeStrings(stringSlice(permissions["deny"]), state.Added)
	if len(deny) == 0 {
		delete(permissions, "deny")
	} else {
		permissions["deny"] = toAnySlice(deny)
	}
	if len(permissions) == 0 {
		delete(root, "permissions")
	}
	updated, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		result.State = StateFailed
		return result, err
	}
	updated = append(updated, '\n')
	if len(root) == 0 && state.CreatedFile {
		_ = os.Remove(path)
	} else if err := writeFileAtomic(path, updated, 0o644); err != nil {
		result.State = StateFailed
		return result, err
	}
	_ = os.Remove(statePath)
	result.State = StateReverted
	return result, nil
}

// RevertConfigFromState 在 purge 配置不可读时，仅凭状态文件恢复托管配置。
// 旧状态文件没有记录路径时返回 off，不猜测用户配置文件位置。
func RevertConfigFromState(statePath string) (LayerResult, error) {
	if statePath == "" {
		return LayerResult{Layer: "config", State: StateOff}, nil
	}
	data, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LayerResult{Layer: "config", State: StateOff}, nil
		}
		return LayerResult{Layer: "config", State: StateFailed, Reason: "读取状态文件失败"}, err
	}
	var state configAdmissionState
	if err := json.Unmarshal(data, &state); err != nil {
		return LayerResult{Layer: "config", State: StateFailed, Reason: "状态文件损坏"}, err
	}
	if state.Path == "" {
		_ = os.Remove(statePath)
		return LayerResult{Layer: "config", State: StateOff, Reason: "旧状态文件未记录托管配置路径"}, nil
	}
	return RevertConfigAdmission(state.Path, statePath)
}

func objectAt(root map[string]any, key string) map[string]any {
	if value, ok := root[key].(map[string]any); ok {
		return value
	}
	return map[string]any{}
}

func stringSlice(value any) []string {
	items, ok := value.([]any)
	if !ok {
		if direct, ok := value.([]string); ok {
			return append([]string(nil), direct...)
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func removeStrings(values, remove []string) []string {
	drop := map[string]bool{}
	for _, item := range remove {
		drop[item] = true
	}
	out := values[:0]
	for _, value := range values {
		if !drop[value] {
			out = append(out, value)
		}
	}
	return out
}

func toAnySlice(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}
