// Hermes shell hook 安装器：只增量维护 ~/.hermes/config.yaml 中带
// `--managed-by axivow` 的条目。
//
// 编辑规则：
//   - 用 yaml.Node 保留式编辑，注释、键顺序、未知键、hooks.outbound 与用户
//     hooks 的语义必须原样保留；
//   - 根不是 mapping、hooks 不是 mapping、事件键不是 sequence 时不写入，返回
//     ErrHooksConflict；
//   - 归属条目按命令中的 marker 识别，同事件重复安装原地替换并去重；
//   - 编码后重新解析并校验非自有结构未变化，校验失败不写入；
//   - 通过 installfile.Update 加锁、备份、临时文件 + rename 原子替换。
//
// 错误信息只包含路径、键名和结构错误，绝不包含配置值：Hermes config.yaml
// 允许明文 provider key，安装器不得把值写进错误、日志或测试输出。

package hermes

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/adapter"
	"github.com/UzJu/Axivow/agent/internal/adapter/hookcmd"
	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
)

const (
	// ManagedHookMarker 标识 Axivow 自有的 hook 条目。归属只按 marker 判断，
	// 不看可执行文件或配置文件路径：升级换路径时原地替换，卸载仍能识别。
	ManagedHookMarker = "--managed-by axivow"

	// defaultHookTimeoutSeconds 是未显式配置 timeout 时写入条目的秒数。
	defaultHookTimeoutSeconds = 10

	hooksKey        = "hooks"
	commandKey      = "command"
	timeoutKey      = "timeout"
	failClosedField = "fail_closed"
	autoAcceptKey   = "hooks_auto_accept"
)

// Hook 完整性状态，供 VerifyHooks 返回并由能力上报使用。
const (
	HookStateOK       = "ok"
	HookStateMissing  = "missing"
	HookStateModified = "modified"
	HookStateForeign  = "foreign"
)

// ErrHooksConflict 表示 config.yaml 的 hooks 结构与安装器预期不符。出现该错误
// 时不修改原文件，交由用户/平台处理。
var ErrHooksConflict = errors.New("Hermes config.yaml 的 hooks 结构冲突")

// managedEvents 是仍受旧版本支持的 shell Hook 事件。
var managedEvents = []string{
	"pre_tool_call", "post_tool_call", "pre_llm_call", "post_llm_call",
	"on_session_start", "on_session_end", "on_session_finalize", "on_session_reset",
	"subagent_start", "subagent_stop", "pre_verify",
}

// ManagedEvents 返回 Axivow 注册的 Hermes 事件副本。
func ManagedEvents() []string {
	return append(slices.Clone(managedEvents), adapter.HermesExtendedShellEvents()...)
}

// HookOptions 是写入 Hermes hook 条目的安装选项。
//   - TimeoutSeconds 写入每个条目的 timeout；<=0 时使用默认 10 秒。
//   - FailClosed 只写 pre_tool_call 条目的 fail_closed: true；hook 进程从
//     --config 读取 integrations.hermes.fail_closed，命令行不带该开关。
type HookOptions struct {
	TimeoutSeconds int
	FailClosed     bool
	ProductVersion string
}

// ManagedCommand 构造一个事件的 Axivow 自有命令。
//
// 命令形状固定为 `"<exe>" hook --config "<axivow-config>" --agent hermes
// --event <event> --managed-by axivow`。fail_closed 不进入命令行：按仓库约定
// 业务配置只走 YAML，hook 进程从 --config 读取；安装器只把它写到条目的
// fail_closed 字段（见 HookOptions.FailClosed）。
func ManagedCommand(event, exePath, axivowConfigPath string) string {
	windows := runtime.GOOS == "windows"
	return hookcmd.CommandLineQuote(exePath, windows) +
		" hook --config " + hookcmd.CommandLineQuote(axivowConfigPath, windows) +
		" --agent hermes --event " + event + " " + ManagedHookMarker
}

// InstallHooks 向 configPath 注册 Axivow 自有条目，保留其他全部内容。
func InstallHooks(configPath, exePath, axivowConfigPath string, opts HookOptions) error {
	if strings.TrimSpace(configPath) == "" {
		return errors.New("Hermes 配置路径不能为空")
	}
	if strings.TrimSpace(exePath) == "" || strings.TrimSpace(axivowConfigPath) == "" {
		return errors.New("Hermes Hook 安装需要 Agent 可执行文件与 Axivow 配置路径")
	}
	if opts.TimeoutSeconds <= 0 {
		opts.TimeoutSeconds = defaultHookTimeoutSeconds
	}
	err := installfile.Update(configPath, func(original []byte) ([]byte, error) {
		return applyInstall(original, exePath, axivowConfigPath, opts)
	})
	if err != nil {
		return fmt.Errorf("安装 Hermes Hook 到 %q: %w", configPath, err)
	}
	secureOwnedBackups(configPath)
	return nil
}

// secureOwnedBackups 把安装器自有的备份收紧到 0600。备份与 config.yaml 内容
// 相同（可能含明文 provider key），不得比受保护的配置文件更宽松；
// installfile.Update 本身沿用原文件权限。
func secureOwnedBackups(configPath string) {
	matches, _ := filepath.Glob(configPath + ".axivow.*.bak")
	for _, match := range matches {
		_ = os.Chmod(match, 0o600)
	}
}

// UninstallHooks 只删除 Axivow 自有条目与因此变空的事件键，不触碰用户内容。
// 配置文件不存在时不做任何创建。
func UninstallHooks(configPath string) error {
	if strings.TrimSpace(configPath) == "" {
		return errors.New("Hermes 配置路径不能为空")
	}
	err := installfile.UpdateIfExists(configPath, func(original []byte) ([]byte, error) {
		if len(bytes.TrimSpace(original)) == 0 {
			return nil, nil
		}
		doc, err := decodeConfigDocument(original)
		if err != nil {
			return nil, err
		}
		changed, err := removeManagedEntries(doc)
		if err != nil || !changed {
			return nil, err
		}
		return encodeConfigDocument(doc)
	})
	if err != nil {
		return fmt.Errorf("从 %q 卸载 Hermes Hook: %w", configPath, err)
	}
	// 备份可能含明文 provider key，卸载时连同安装器自有备份一起清理。
	installfile.RemoveOwnedBackups(configPath)
	return nil
}

// VerifyHooks 比较 configPath 中当前自有条目的指纹与安装时记录的
// commandsHash，返回 ok|missing|modified|foreign。
//   - missing：配置中没有任何自有条目；
//   - foreign：存在自有条目，但没有已记录的指纹（不是本安装写入的）；
//   - modified：指纹不一致（命令、timeout 或 fail_closed 被改动/部分删除）；
//   - ok：指纹一致。
func VerifyHooks(configPath, commandsHash string) (string, error) {
	actual, err := CommandsHash(configPath)
	if err != nil {
		return "", err
	}
	switch {
	case actual == "":
		return HookStateMissing, nil
	case commandsHash == "":
		return HookStateForeign, nil
	case actual != commandsHash:
		return HookStateModified, nil
	default:
		return HookStateOK, nil
	}
}

// CommandsHash 返回配置中全部自有条目的稳定指纹（按文档顺序）；没有自有条目
// 时返回空字符串。安装器把它写入集成状态，VerifyHooks 用同一算法比对。
func CommandsHash(configPath string) (string, error) {
	data, err := os.ReadFile(configPath)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("读取 Hermes 配置 %q 失败: %w", configPath, err)
	}
	doc, err := decodeConfigDocument(data)
	if err != nil {
		return "", err
	}
	canonical, count := managedCanonical(doc)
	if count == 0 {
		return "", nil
	}
	sum := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(sum[:]), nil
}

// applyInstall 在解析后的文档上完成全部编辑，并在编码后校验非自有结构未变。
func applyInstall(original []byte, exePath, axivowConfigPath string, opts HookOptions) ([]byte, error) {
	doc, err := decodeConfigDocument(original)
	if err != nil {
		return nil, err
	}
	// 独立解析一次作为校验基线，避免与待修改文档共享节点。
	baseline, err := decodeConfigDocument(original)
	if err != nil {
		return nil, err
	}
	hooks, err := ensureHooksMapping(doc.Content[0])
	if err != nil {
		return nil, err
	}
	for _, event := range ManagedEvents() {
		if !supportsShellEvent(event, opts.ProductVersion) {
			removeUnsupportedManagedEvent(hooks, event)
			continue
		}
		seq, err := ensureEventSequence(hooks, event)
		if err != nil {
			return nil, err
		}
		command := ManagedCommand(event, exePath, axivowConfigPath)
		entry := managedEntry(command, opts.TimeoutSeconds, opts.FailClosed && event == eventPreToolCall)
		upsertManagedEntry(seq, entry)
	}
	updated, err := encodeConfigDocument(doc)
	if err != nil {
		return nil, err
	}
	if err := verifyInstall(baseline, updated); err != nil {
		return nil, err
	}
	return updated, nil
}

func decodeConfigDocument(data []byte) (*yaml.Node, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}, nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("解析 Hermes config.yaml 失败: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, fmt.Errorf("%w: 根节点不是 mapping", ErrHooksConflict)
	}
	return &doc, nil
}

func encodeConfigDocument(doc *yaml.Node) ([]byte, error) {
	var buf bytes.Buffer
	encoder := yaml.NewEncoder(&buf)
	encoder.SetIndent(2)
	if err := encoder.Encode(doc); err != nil {
		return nil, fmt.Errorf("编码 Hermes config.yaml 失败: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("编码 Hermes config.yaml 失败: %w", err)
	}
	return buf.Bytes(), nil
}

func ensureHooksMapping(root *yaml.Node) (*yaml.Node, error) {
	if hooks := mappingValue(root, hooksKey); hooks != nil {
		if hooks.Kind != yaml.MappingNode {
			return nil, fmt.Errorf("%w: %s 键不是 mapping", ErrHooksConflict, hooksKey)
		}
		return hooks, nil
	}
	hooks := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	root.Content = append(root.Content, scalarString(hooksKey), hooks)
	return hooks, nil
}

func ensureEventSequence(hooks *yaml.Node, event string) (*yaml.Node, error) {
	if seq := mappingValue(hooks, event); seq != nil {
		if seq.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%w: %s.%s 不是 sequence", ErrHooksConflict, hooksKey, event)
		}
		return seq, nil
	}
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	hooks.Content = append(hooks.Content, scalarString(event), seq)
	return seq, nil
}

// upsertManagedEntry 用新条目替换第一个自有条目并删除其余自有条目；
// 没有自有条目时追加。用户条目位置与顺序不变。
func upsertManagedEntry(seq *yaml.Node, entry *yaml.Node) {
	replaced := false
	kept := seq.Content[:0]
	for _, item := range seq.Content {
		if isManagedHookEntry(item) {
			if !replaced {
				kept = append(kept, entry)
				replaced = true
			}
			continue
		}
		kept = append(kept, item)
	}
	if !replaced {
		kept = append(kept, entry)
	}
	seq.Content = kept
}

func managedEntry(command string, timeoutSeconds int, failClosed bool) *yaml.Node {
	content := []*yaml.Node{
		scalarString(commandKey), scalarString(command),
		scalarString(timeoutKey), scalarInt(timeoutSeconds),
	}
	if failClosed {
		content = append(content, scalarString(failClosedField), scalarBool(true))
	}
	return &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Content: content}
}

func removeManagedEntries(doc *yaml.Node) (bool, error) {
	root := doc.Content[0]
	hooks := mappingValue(root, hooksKey)
	if hooks == nil {
		return false, nil
	}
	if hooks.Kind != yaml.MappingNode {
		return false, fmt.Errorf("%w: %s 键不是 mapping", ErrHooksConflict, hooksKey)
	}
	kept := make([]*yaml.Node, 0, len(hooks.Content))
	changed := false
	for i := 0; i+1 < len(hooks.Content); i += 2 {
		key, value := hooks.Content[i], hooks.Content[i+1]
		if !isManagedEventKey(key) {
			kept = append(kept, key, value)
			continue
		}
		if value.Kind != yaml.SequenceNode {
			return false, fmt.Errorf("%w: %s.%s 不是 sequence", ErrHooksConflict, hooksKey, key.Value)
		}
		remaining := make([]*yaml.Node, 0, len(value.Content))
		for _, item := range value.Content {
			if isManagedHookEntry(item) {
				changed = true
				continue
			}
			remaining = append(remaining, item)
		}
		if len(remaining) == len(value.Content) {
			kept = append(kept, key, value)
			continue
		}
		if len(remaining) == 0 {
			// 事件键只因 Axivow 条目而存在：整体删除，避免留下空 sequence。
			continue
		}
		value.Content = remaining
		kept = append(kept, key, value)
	}
	if !changed {
		return false, nil
	}
	hooks.Content = kept
	if len(hooks.Content) == 0 {
		removeMappingKey(root, hooksKey)
	}
	return true, nil
}

// verifyInstall 重新解析写入结果，确认 hooks 之外的顶层结构与 hooks 内的
// 非自有条目（含 hooks.outbound、未知事件键）语义未变。
func verifyInstall(baseline *yaml.Node, updated []byte) error {
	var result yaml.Node
	if err := yaml.Unmarshal(updated, &result); err != nil {
		return fmt.Errorf("校验写入结果失败: %w", err)
	}
	if result.Kind != yaml.DocumentNode || len(result.Content) != 1 || result.Content[0].Kind != yaml.MappingNode {
		return errors.New("校验写入结果失败: 根节点不是 mapping")
	}
	if err := compareTopLevel(baseline.Content[0], result.Content[0]); err != nil {
		return err
	}
	return compareHooks(baseline.Content[0], result.Content[0])
}

func compareTopLevel(original, result *yaml.Node) error {
	originalKeys := keysExcept(original, hooksKey)
	resultKeys := keysExcept(result, hooksKey)
	if len(originalKeys) != len(resultKeys) {
		return errors.New("校验写入结果失败: 顶层键数量变化")
	}
	for i, key := range originalKeys {
		if resultKeys[i] != key {
			return fmt.Errorf("校验写入结果失败: 顶层键顺序变化（%q）", key)
		}
		if !nodesEqual(mappingValue(original, key), mappingValue(result, key)) {
			return fmt.Errorf("校验写入结果失败: 顶层键 %q 的值变化", key)
		}
	}
	return nil
}

func compareHooks(original, result *yaml.Node) error {
	originalHooks := mappingValue(original, hooksKey)
	resultHooks := mappingValue(result, hooksKey)
	if resultHooks == nil || resultHooks.Kind != yaml.MappingNode {
		return errors.New("校验写入结果失败: 缺少 hooks mapping")
	}
	if originalHooks == nil {
		for _, key := range keys(resultHooks) {
			if !isManagedEventName(key) {
				return fmt.Errorf("校验写入结果失败: 新增了非自有键 %q", key)
			}
		}
		return nil
	}
	originalKeys := keysExceptManagedEvents(originalHooks)
	resultKeys := keysExceptManagedEvents(resultHooks)
	if len(originalKeys) != len(resultKeys) {
		return errors.New("校验写入结果失败: hooks 非自有键数量变化")
	}
	for i, key := range originalKeys {
		if resultKeys[i] != key {
			return fmt.Errorf("校验写入结果失败: hooks 非自有键顺序变化（%q）", key)
		}
		if !nodesEqual(mappingValue(originalHooks, key), mappingValue(resultHooks, key)) {
			return fmt.Errorf("校验写入结果失败: hooks.%s 的值变化", key)
		}
	}
	for _, event := range ManagedEvents() {
		originalSeq := mappingValue(originalHooks, event)
		if originalSeq == nil || originalSeq.Kind != yaml.SequenceNode {
			continue
		}
		resultSeq := mappingValue(resultHooks, event)
		originalUser := nonManagedEntries(originalSeq)
		if resultSeq == nil && len(originalUser) == 0 {
			continue
		}
		if resultSeq == nil || resultSeq.Kind != yaml.SequenceNode {
			return fmt.Errorf("校验写入结果失败: hooks.%s 不再是 sequence", event)
		}
		resultUser := nonManagedEntries(resultSeq)
		if len(originalUser) != len(resultUser) {
			return fmt.Errorf("校验写入结果失败: hooks.%s 的用户条目数量变化", event)
		}
		for i := range originalUser {
			if !nodesEqual(originalUser[i], resultUser[i]) {
				return fmt.Errorf("校验写入结果失败: hooks.%s 的用户条目内容变化", event)
			}
		}
	}
	return nil
}

func managedCanonical(doc *yaml.Node) (string, int) {
	root := doc.Content[0]
	hooks := mappingValue(root, hooksKey)
	if hooks == nil || hooks.Kind != yaml.MappingNode {
		return "", 0
	}
	var b strings.Builder
	count := 0
	for i := 0; i+1 < len(hooks.Content); i += 2 {
		event := hooks.Content[i].Value
		seq := hooks.Content[i+1]
		if seq.Kind != yaml.SequenceNode {
			continue
		}
		for _, item := range seq.Content {
			if !isManagedHookEntry(item) {
				continue
			}
			count++
			b.WriteString(event)
			b.WriteByte(0)
			for _, field := range []string{commandKey, timeoutKey, failClosedField} {
				if value := mappingValue(item, field); value != nil {
					b.WriteString(value.Value)
				}
				b.WriteByte(0)
			}
			b.WriteByte('\n')
		}
	}
	return b.String(), count
}

func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Kind == yaml.ScalarNode && mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func removeMappingKey(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}

func keys(mapping *yaml.Node) []string {
	out := make([]string, 0, len(mapping.Content)/2)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		out = append(out, mapping.Content[i].Value)
	}
	return out
}

func keysExcept(mapping *yaml.Node, skip string) []string {
	out := make([]string, 0, len(mapping.Content)/2)
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if key := mapping.Content[i].Value; key != skip {
			out = append(out, key)
		}
	}
	return out
}

func keysExceptManagedEvents(hooks *yaml.Node) []string {
	out := make([]string, 0, len(hooks.Content)/2)
	for i := 0; i+1 < len(hooks.Content); i += 2 {
		if key := hooks.Content[i].Value; !isManagedEventName(key) {
			out = append(out, key)
		}
	}
	return out
}

func nonManagedEntries(seq *yaml.Node) []*yaml.Node {
	out := make([]*yaml.Node, 0, len(seq.Content))
	for _, item := range seq.Content {
		if !isManagedHookEntry(item) {
			out = append(out, item)
		}
	}
	return out
}

func isManagedHookEntry(node *yaml.Node) bool {
	command := mappingValue(node, commandKey)
	return command != nil && command.Kind == yaml.ScalarNode &&
		strings.Contains(command.Value, ManagedHookMarker)
}

func isManagedEventKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && isManagedEventName(key.Value)
}

func isManagedEventName(name string) bool {
	return slices.Contains(managedEvents, name) || slices.Contains(adapter.HermesExtendedShellEvents(), name)
}

func removeUnsupportedManagedEvent(hooks *yaml.Node, event string) {
	seq := mappingValue(hooks, event)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return
	}
	kept := nonManagedEntries(seq)
	if len(kept) == len(seq.Content) {
		return
	}
	if len(kept) == 0 {
		removeMappingKey(hooks, event)
	} else {
		seq.Content = kept
	}
}

// nodesEqual 比较两个节点的语义（Kind/Tag/Value/子节点），忽略位置、缩进和
// 引号风格：同一份内容重写前后的差异不应触发校验失败。
func nodesEqual(a, b *yaml.Node) bool {
	if a == nil || b == nil {
		return a == b
	}
	if a.Kind != b.Kind || a.Tag != b.Tag || a.Value != b.Value {
		return false
	}
	if len(a.Content) != len(b.Content) {
		return false
	}
	for i := range a.Content {
		if !nodesEqual(a.Content[i], b.Content[i]) {
			return false
		}
	}
	return true
}

func scalarString(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}

func scalarInt(value int) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: strconv.Itoa(value)}
}

func scalarBool(value bool) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: strconv.FormatBool(value)}
}
