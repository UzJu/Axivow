// Package userconfig provisions the minimal per-user Agent configuration used by
// product Hooks in `~/.axivow/agent.yaml`.
//
// A Hook only needs the Control Plane addresses and its own spool/policy cache
// paths; it never needs the machine device token or install key. Existing user
// configs are preserved: only the backend endpoint, gRPC address and the
// session record retention limits follow the machine config, with a
// timestamped backup when they change.
package userconfig

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/UzJu/Axivow/agent/internal/adapter/installfile"
	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

// FileName is the per-user Agent config file name inside <home>/.axivow.
const FileName = "agent.yaml"

// 机器配置未显式配置会话记录参数时下发的默认值，与 daemon 维护任务一致。
const (
	defaultSessionRecordTTLHours   = 24
	defaultSessionRecordMaxPerUser = 1024
)

// Path returns the per-user config path for one home.
func Path(home string) string {
	return filepath.Join(home, ".axivow", FileName)
}

type stateConfig struct {
	IdentityDir     string `yaml:"identity_dir"`
	PolicyCacheFile string `yaml:"policy_cache_file"`
	EventSpoolFile  string `yaml:"event_spool_file"`
	// 会话记录保留参数由机器配置下发；per-user helper 以用户身份据此清理
	// ~/.axivow/sessions。
	SessionRecordTTLHours   int `yaml:"session_record_ttl_hours"`
	SessionRecordMaxPerUser int `yaml:"session_record_max_per_user"`
}

type fileConfig struct {
	Backend config.BackendConfig `yaml:"backend"`
	State   stateConfig          `yaml:"state"`
}

// Ensure creates or updates <home>/.axivow/agent.yaml. It returns the path and
// whether the file was created. The caller is responsible for the management
// marker; Ensure only writes the config itself.
func Ensure(machine config.Config, home string) (string, bool, error) {
	if home == "" {
		return "", false, errors.New("用户 home 为空")
	}
	policy := strings.TrimSpace(machine.PolicyCachePath())
	if policy == "" {
		return "", false, errors.New("机器配置缺少 state.policy_cache_file，无法生成用户配置")
	}
	stateDir := filepath.Join(home, ".axivow")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return "", false, err
	}
	if err := platform.ChownToHomeOwner(stateDir, home); err != nil {
		return "", false, fmt.Errorf("设置 %s 属主: %w", stateDir, err)
	}

	path := filepath.Join(stateDir, FileName)
	_, statErr := os.Stat(path)
	created := errors.Is(statErr, os.ErrNotExist)

	err := installfile.Update(path, func(original []byte) ([]byte, error) {
		if original == nil || len(bytes.TrimSpace(original)) == 0 {
			return render(machine, home, policy)
		}
		updated := updateBackend(original, machine.Backend)
		updated = updateStateSessionRecords(updated, machine)
		if bytes.Equal(updated, original) {
			return nil, nil
		}
		return updated, nil
	})
	if err != nil {
		return "", false, err
	}
	if err := platform.ChownToHomeOwner(path, home); err != nil {
		return "", false, fmt.Errorf("设置 %s 属主: %w", path, err)
	}
	return path, created, nil
}

func render(machine config.Config, home, policy string) ([]byte, error) {
	ttlHours, maxPerUser := sessionRecordLimits(machine)
	cfg := fileConfig{
		Backend: machine.Backend,
		State: stateConfig{
			IdentityDir:             filepath.Join(home, ".axivow", "identity"),
			PolicyCacheFile:         policy,
			EventSpoolFile:          filepath.Join(home, ".axivow", "events.jsonl"),
			SessionRecordTTLHours:   ttlHours,
			SessionRecordMaxPerUser: maxPerUser,
		},
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// sessionRecordLimits 返回下发给用户配置的会话记录保留参数；机器配置为 0
// 时使用与 daemon 维护任务一致的默认值。
func sessionRecordLimits(machine config.Config) (ttlHours, maxPerUser int) {
	ttlHours = machine.State.SessionRecordTTLHours
	if ttlHours <= 0 {
		ttlHours = defaultSessionRecordTTLHours
	}
	maxPerUser = machine.State.SessionRecordMaxPerUser
	if maxPerUser <= 0 {
		maxPerUser = defaultSessionRecordMaxPerUser
	}
	return ttlHours, maxPerUser
}

var (
	endpointLine = regexp.MustCompile(`(?m)^([ \t]*)endpoint:[ \t]*([^\r\n]*)$`)
	grpcLine     = regexp.MustCompile(`(?m)^([ \t]*)grpc_addr:[ \t]*([^\r\n]*)$`)
)

// updateBackend rewrites only the two address lines so user integrations,
// comments and unknown formatting survive.
func updateBackend(data []byte, backend config.BackendConfig) []byte {
	if endpoint := strings.TrimSpace(backend.Endpoint); endpoint != "" {
		data = replaceLine(data, endpointLine, "endpoint", endpoint)
	}
	if grpc := strings.TrimSpace(backend.GRPCAddr); grpc != "" {
		data = replaceLine(data, grpcLine, "grpc_addr", grpc)
	}
	return data
}

func replaceLine(data []byte, re *regexp.Regexp, key, value string) []byte {
	quoted := strconv.Quote(value)
	return re.ReplaceAllFunc(data, func(match []byte) []byte {
		sub := re.FindSubmatch(match)
		indent := []byte{}
		current := ""
		if len(sub) > 2 {
			indent = sub[1]
			current = lineValue(string(sub[2]))
		}
		// 值语义相同就不改写，避免每次修复把带引号/无引号写法翻来覆去。
		if current == value {
			return match
		}
		out := append([]byte{}, indent...)
		out = append(out, key...)
		out = append(out, ':', ' ')
		out = append(out, quoted...)
		return out
	})
}

// lineValue 提取 YAML 标量的语义值，忽略引号和行尾注释。
func lineValue(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if s[0] == '"' {
		if end := strings.IndexByte(s[1:], '"'); end >= 0 {
			if v, err := strconv.Unquote(s[:end+2]); err == nil {
				return v
			}
			return s[1 : end+1]
		}
	}
	if s[0] == '\'' {
		if end := strings.IndexByte(s[1:], '\''); end >= 0 {
			return s[1 : end+1]
		}
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	return s
}

const (
	sessionTTLKey = "session_record_ttl_hours"
	sessionMaxKey = "session_record_max_per_user"
)

var (
	sessionTTLLine = regexp.MustCompile(`^([ \t]+)session_record_ttl_hours:[ \t]*(.*?)\r?$`)
	sessionMaxLine = regexp.MustCompile(`^([ \t]+)session_record_max_per_user:[ \t]*(.*?)\r?$`)
	topStateLine   = regexp.MustCompile(`^(?:"state"|'state'|state):[ \t]*(.*?)\r?$`)
)

// updateStateSessionRecords 确保 state: 段包含机器配置下发的会话记录保留
// 参数，同时保留用户注释、未知键和其他 state 行。结构异常（重复 state:
// 段、重复键、state 为行内映射、同名键嵌在其他子映射里）时原样返回，
// 绝不破坏用户文件。
func updateStateSessionRecords(data []byte, machine config.Config) []byte {
	if len(bytes.TrimSpace(data)) == 0 {
		return data
	}
	ttlHours, maxPerUser := sessionRecordLimits(machine)
	nl := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		nl = "\r\n"
	}
	lines := strings.Split(string(data), "\n")

	stateIdx := -1
	for i, line := range lines {
		switch topLevelStateKind(line) {
		case stateLineOtherValue:
			return data
		case stateLineBlock:
			if stateIdx >= 0 {
				return data
			}
			stateIdx = i
		}
	}
	if stateIdx < 0 {
		return appendStateSection(data, nl, ttlHours, maxPerUser)
	}

	end := len(lines)
	for i := stateIdx + 1; i < len(lines); i++ {
		if isTopLevelLine(lines[i]) {
			end = i
			break
		}
	}
	indent := sectionIndent(lines, stateIdx, end)

	ttlIdx, maxIdx := -1, -1
	for i := stateIdx + 1; i < end; i++ {
		if m := sessionTTLLine.FindStringSubmatch(lines[i]); m != nil {
			// 缩进不同于 state 映射基线说明该键嵌在其他子映射里，放弃改写。
			if m[1] != indent || ttlIdx >= 0 {
				return data
			}
			ttlIdx = i
		}
		if m := sessionMaxLine.FindStringSubmatch(lines[i]); m != nil {
			if m[1] != indent || maxIdx >= 0 {
				return data
			}
			maxIdx = i
		}
	}

	if ttlIdx >= 0 {
		lines[ttlIdx] = rewriteIntLine(lines[ttlIdx], sessionTTLLine, sessionTTLKey, ttlHours)
	}
	if maxIdx >= 0 {
		lines[maxIdx] = rewriteIntLine(lines[maxIdx], sessionMaxLine, sessionMaxKey, maxPerUser)
	}

	carriage := ""
	if nl == "\r\n" {
		carriage = "\r"
	}
	var inserted []string
	if ttlIdx < 0 {
		inserted = append(inserted, indent+sessionTTLKey+": "+strconv.Itoa(ttlHours)+carriage)
	}
	if maxIdx < 0 {
		inserted = append(inserted, indent+sessionMaxKey+": "+strconv.Itoa(maxPerUser)+carriage)
	}
	if len(inserted) == 0 {
		return []byte(strings.Join(lines, "\n"))
	}
	// 缺省键插在 state: 行之后第一行，位于其他 state 键之前。
	joined := make([]string, 0, len(lines)+len(inserted))
	joined = append(joined, lines[:stateIdx+1]...)
	joined = append(joined, inserted...)
	joined = append(joined, lines[stateIdx+1:]...)
	return []byte(strings.Join(joined, "\n"))
}

// rewriteIntLine 语义值相同则保留原行（含引号和注释），否则只替换值。
func rewriteIntLine(line string, re *regexp.Regexp, key string, value int) string {
	sub := re.FindStringSubmatch(line)
	if sub == nil {
		return line
	}
	text := strconv.Itoa(value)
	if lineValue(sub[2]) == text {
		return line
	}
	out := sub[1] + key + ": " + text
	if strings.HasSuffix(line, "\r") {
		out += "\r"
	}
	return out
}

// sectionIndent 返回 state: 段缩进映射的基线缩进（缩进最浅的非注释行），
// 没有缩进行时按 YAML 惯例用两个空格。
func sectionIndent(lines []string, start, end int) string {
	indent := ""
	for i := start + 1; i < end; i++ {
		line := strings.TrimSuffix(lines[i], "\r")
		if line == "" {
			continue
		}
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == line || strings.HasPrefix(trimmed, "#") {
			continue
		}
		lead := line[:len(line)-len(trimmed)]
		if indent == "" || len(lead) < len(indent) {
			indent = lead
		}
	}
	if indent == "" {
		return "  "
	}
	return indent
}

// appendStateSection 在文件末尾追加只含会话记录参数的 state: 段。
func appendStateSection(data []byte, nl string, ttlHours, maxPerUser int) []byte {
	var buf bytes.Buffer
	buf.Write(data)
	if !bytes.HasSuffix(data, []byte("\n")) {
		buf.WriteString(nl)
	}
	buf.WriteString("state:" + nl)
	buf.WriteString("  " + sessionTTLKey + ": " + strconv.Itoa(ttlHours) + nl)
	buf.WriteString("  " + sessionMaxKey + ": " + strconv.Itoa(maxPerUser) + nl)
	return buf.Bytes()
}

const (
	stateLineNone = iota
	stateLineBlock
	stateLineOtherValue
)

// topLevelStateKind 判断列 0 的顶层 state 键是块映射还是行内值。
func topLevelStateKind(line string) int {
	if line == "" {
		return stateLineNone
	}
	switch line[0] {
	case ' ', '\t', '#', '\r':
		return stateLineNone
	}
	m := topStateLine.FindStringSubmatch(line)
	if m == nil {
		return stateLineNone
	}
	rest := strings.TrimSpace(m[1])
	if rest == "" || strings.HasPrefix(rest, "#") {
		return stateLineBlock
	}
	return stateLineOtherValue
}

// isTopLevelLine 判断一行是否回到列 0 的顶层键（state: 段到此结束）。
func isTopLevelLine(line string) bool {
	s := strings.TrimSuffix(line, "\r")
	if s == "" {
		return false
	}
	switch s[0] {
	case ' ', '\t', '#':
		return false
	}
	return true
}
