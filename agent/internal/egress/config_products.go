package egress

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"

	"github.com/BurntSushi/toml"
)

// ProductConfigOptions lists per-user configuration files for products whose
// provider entries can be removed without guessing at their schema.
type ProductConfigOptions struct {
	OpenClawPaths []string
	CodexPaths    []string
	ClinePaths    []string
	StateFile     string
}

// WithProductConfigAdmission enables OpenClaw/Codex/Cline provider removal.
func WithProductConfigAdmission(opts ProductConfigOptions) ManagerOption {
	return func(m *Manager) { m.productConfig = opts }
}

type productConfigState struct {
	OpenClaw map[string]map[string]json.RawMessage `json:"openclaw"`
	Cline    map[string]map[string]json.RawMessage `json:"cline"`
	Codex    map[string][]byte                     `json:"codex"`
	// Owners 记录被改写文件的原属主；root daemon 写用户配置后必须交还，
	// Revert 时同样恢复。
	Owners map[string]fileOwner `json:"owners,omitempty"`
}

type fileOwner struct {
	UID int `json:"uid"`
	GID int `json:"gid"`
}

var clineBaseURLKeys = []string{"openAiBaseUrl", "anthropicBaseUrl", "openRouterBaseUrl", "baseUrl"}

// ApplyProductConfigAdmission removes blocked providers from OpenClaw, Codex
// and Cline user configuration. Every removed value is stored so revert can
// restore it exactly; files that do not exist are skipped, not created.
func ApplyProductConfigAdmission(opts ProductConfigOptions, blocked []string) (LayerResult, error) {
	result := LayerResult{Layer: "config"}
	if opts.StateFile == "" {
		result.State = StateUnsupported
		result.Reason = "缺少产品配置状态文件"
		return result, errors.New("产品配置状态文件为空")
	}
	previous := loadProductConfigState(opts.StateFile)
	state := productConfigState{
		OpenClaw: map[string]map[string]json.RawMessage{},
		Cline:    map[string]map[string]json.RawMessage{},
		Codex:    map[string][]byte{},
		Owners:   map[string]fileOwner{},
	}
	for path, owner := range previous.Owners {
		state.Owners[path] = owner
	}
	recordOwner := func(path string) {
		if owner, ok := ownerOfFile(path); ok {
			state.Owners[path] = owner
		}
	}
	changed, skipped, failures := 0, 0, []string{}

	for _, path := range opts.OpenClawPaths {
		recordOwner(path)
		removed, status, err := applyOpenClawFile(path, previous.OpenClaw[path], blocked)
		if err != nil {
			failures = append(failures, path)
			continue
		}
		if status == "" {
			skipped++
			continue
		}
		if len(removed) > 0 {
			state.OpenClaw[path] = removed
			changed++
		}
	}
	for _, path := range opts.ClinePaths {
		recordOwner(path)
		removed, status, err := applyClineFile(path, previous.Cline[path], blocked)
		if err != nil {
			failures = append(failures, path)
			continue
		}
		if status == "" {
			skipped++
			continue
		}
		if len(removed) > 0 {
			state.Cline[path] = removed
			changed++
		}
	}
	for _, path := range opts.CodexPaths {
		recordOwner(path)
		original, status, err := applyCodexFile(path, blocked)
		if err != nil {
			failures = append(failures, path)
			continue
		}
		if status == "" {
			skipped++
			continue
		}
		if original != nil {
			state.Codex[path] = original
			changed++
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		result.State = StateFailed
		result.Reason = "序列化产品配置状态失败"
		return result, err
	}
	if err := os.WriteFile(opts.StateFile, data, 0o600); err != nil {
		result.State = StateFailed
		result.Reason = "写入产品配置状态失败"
		return result, err
	}
	// root daemon 改写用户配置后把属主交还给原用户。
	for path, owner := range state.Owners {
		if err := chownFile(path, owner); err != nil {
			failures = append(failures, path)
		}
	}
	switch {
	case len(failures) > 0:
		result.State = StateFailed
		result.Reason = "部分产品配置处理失败: " + joinList(failures)
	case changed > 0:
		result.State = StateApplied
		result.Reason = fmt.Sprintf("已从 %d 个产品配置中移除被禁 provider", changed)
	default:
		result.State = StateOff
		result.Reason = "没有可移除的产品模型配置"
	}
	_ = skipped
	return result, nil
}

// RevertProductConfigAdmission restores every removed provider and file.
func RevertProductConfigAdmission(opts ProductConfigOptions) (LayerResult, error) {
	result := LayerResult{Layer: "config"}
	if opts.StateFile == "" {
		result.State = StateOff
		return result, nil
	}
	state := loadProductConfigState(opts.StateFile)
	if state.OpenClaw == nil && state.Cline == nil && state.Codex == nil {
		result.State = StateOff
		return result, nil
	}
	var errs []error
	restoreOwner := func(path string) {
		if owner, ok := state.Owners[path]; ok {
			if err := chownFile(path, owner); err != nil {
				errs = append(errs, fmt.Errorf("%s: 恢复属主失败: %w", path, err))
			}
		}
	}
	for path, providers := range state.OpenClaw {
		if err := restoreOpenClawFile(path, providers); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		restoreOwner(path)
	}
	for path, values := range state.Cline {
		if err := restoreClineFile(path, values); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		restoreOwner(path)
	}
	for path, original := range state.Codex {
		if err := writeFileAtomic(path, original, fileModeOf(path, 0o600)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		restoreOwner(path)
	}
	if len(errs) > 0 {
		// 恢复失败时保留状态文件，避免丢失下次恢复所需的原始内容。
		result.State = StateFailed
		result.Reason = "恢复产品配置失败"
		return result, errors.Join(errs...)
	}
	_ = os.Remove(opts.StateFile)
	result.State = StateReverted
	return result, nil
}

// RevertProductConfigFromState 仅凭状态文件恢复 OpenClaw/Codex/Cline 配置，
// 供 purge 在配置不可读时离线运行。状态文件中的路径键就是恢复目标。
func RevertProductConfigFromState(statePath string) (LayerResult, error) {
	if statePath == "" {
		return LayerResult{Layer: "config", State: StateOff}, nil
	}
	state := loadProductConfigState(statePath)
	if state.OpenClaw == nil && state.Cline == nil && state.Codex == nil {
		_ = os.Remove(statePath)
		return LayerResult{Layer: "config", State: StateOff}, nil
	}
	opts := ProductConfigOptions{StateFile: statePath}
	for path := range state.OpenClaw {
		opts.OpenClawPaths = append(opts.OpenClawPaths, path)
	}
	for path := range state.Cline {
		opts.ClinePaths = append(opts.ClinePaths, path)
	}
	for path := range state.Codex {
		opts.CodexPaths = append(opts.CodexPaths, path)
	}
	sort.Strings(opts.OpenClawPaths)
	sort.Strings(opts.ClinePaths)
	sort.Strings(opts.CodexPaths)
	return RevertProductConfigAdmission(opts)
}

func applyOpenClawFile(path string, previously map[string]json.RawMessage, blocked []string) (map[string]json.RawMessage, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", nil
		}
		return nil, "", err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, "", err
	}
	models := objectAt(root, "models")
	providers := objectAt(models, "providers")
	restoreJSONMap(providers, previously)
	removed := map[string]json.RawMessage{}
	for id, value := range providers {
		provider, ok := value.(map[string]any)
		if !ok {
			continue
		}
		baseURL, _ := provider["baseUrl"].(string)
		if baseURL == "" {
			baseURL, _ = provider["base_url"].(string)
		}
		if !blockedAddress(baseURL, blocked) {
			continue
		}
		raw, err := json.Marshal(provider)
		if err != nil {
			continue
		}
		removed[id] = raw
		delete(providers, id)
	}
	if len(removed) == 0 && len(previously) == 0 {
		return nil, "", nil
	}
	models["providers"] = providers
	root["models"] = models
	return removed, "changed", writeJSONFile(path, root)
}

func restoreOpenClawFile(path string, providers map[string]json.RawMessage) error {
	if len(providers) == 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	models := objectAt(root, "models")
	current := objectAt(models, "providers")
	restoreJSONMap(current, providers)
	models["providers"] = current
	root["models"] = models
	return writeJSONFile(path, root)
}

func applyClineFile(path string, previously map[string]json.RawMessage, blocked []string) (map[string]json.RawMessage, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", nil
		}
		return nil, "", err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, "", err
	}
	restoreJSONMap(root, previously)
	removed := map[string]json.RawMessage{}
	for _, key := range clineBaseURLKeys {
		value, ok := root[key].(string)
		if !ok || !blockedAddress(value, blocked) {
			continue
		}
		raw, err := json.Marshal(value)
		if err != nil {
			continue
		}
		removed[key] = raw
		delete(root, key)
	}
	if len(removed) == 0 && len(previously) == 0 {
		return nil, "", nil
	}
	return removed, "changed", writeJSONFile(path, root)
}

func restoreClineFile(path string, values map[string]json.RawMessage) error {
	if len(values) == 0 {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var root map[string]any
	if err := json.Unmarshal(data, &root); err != nil {
		return err
	}
	restoreJSONMap(root, values)
	return writeJSONFile(path, root)
}

func applyCodexFile(path string, blocked []string) ([]byte, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", nil
		}
		return nil, "", err
	}
	var root map[string]any
	if err := toml.Unmarshal(data, &root); err != nil {
		return nil, "", err
	}
	providers, ok := root["model_providers"].(map[string]any)
	if !ok {
		return nil, "", nil
	}
	removed := 0
	for id, value := range providers {
		provider, ok := value.(map[string]any)
		if !ok {
			continue
		}
		baseURL, _ := provider["base_url"].(string)
		if blockedAddress(baseURL, blocked) {
			delete(providers, id)
			removed++
		}
	}
	if removed == 0 {
		return nil, "", nil
	}
	root["model_providers"] = providers
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(root); err != nil {
		return nil, "", err
	}
	if err := writeFileAtomic(path, buf.Bytes(), fileModeOf(path, 0o600)); err != nil {
		return nil, "", err
	}
	return data, "changed", nil
}

func loadProductConfigState(path string) productConfigState {
	state := productConfigState{}
	data, err := os.ReadFile(path)
	if err != nil {
		return state
	}
	_ = json.Unmarshal(data, &state)
	return state
}

func restoreJSONMap(target map[string]any, saved map[string]json.RawMessage) {
	for key, raw := range saved {
		if _, exists := target[key]; exists {
			continue
		}
		var value any
		if err := json.Unmarshal(raw, &value); err == nil {
			target[key] = value
		}
	}
}

func writeJSONFile(path string, root map[string]any) error {
	data, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(path, data, fileModeOf(path, 0o600))
}

func fileModeOf(path string, fallback os.FileMode) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return fallback
	}
	return info.Mode().Perm()
}

func blockedAddress(raw string, blocked []string) bool {
	host := modelAddressHost(raw)
	if host == "" {
		return false
	}
	for _, pattern := range blocked {
		if hostMatches(pattern, host) {
			return true
		}
	}
	return false
}

func modelAddressHost(raw string) string {
	raw = trimSpace(raw)
	if raw == "" || raw == "auto" || raw == "default" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	return NormalizeHost(parsed.Hostname())
}

func trimSpace(value string) string {
	start, end := 0, len(value)
	for start < end && (value[start] == ' ' || value[start] == '\t' || value[start] == '\n' || value[start] == '\r') {
		start++
	}
	for end > start && (value[end-1] == ' ' || value[end-1] == '\t' || value[end-1] == '\n' || value[end-1] == '\r') {
		end--
	}
	return value[start:end]
}

func joinList(items []string) string {
	sort.Strings(items)
	out := ""
	for i, item := range items {
		if i > 0 {
			out += ", "
		}
		out += filepath.Base(item)
	}
	return out
}
