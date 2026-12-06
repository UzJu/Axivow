// Package userconfig provisions the minimal per-user Agent configuration used by
// product Hooks in `~/.axivow/agent.yaml`.
//
// A Hook only needs the Control Plane addresses and its own spool/policy cache
// paths; it never needs the machine device token or install key. Existing user
// configs are preserved: only the backend endpoint and gRPC address follow the
// machine config, with a timestamped backup when they change.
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

// Path returns the per-user config path for one home.
func Path(home string) string {
	return filepath.Join(home, ".axivow", FileName)
}

type stateConfig struct {
	IdentityDir     string `yaml:"identity_dir"`
	PolicyCacheFile string `yaml:"policy_cache_file"`
	EventSpoolFile  string `yaml:"event_spool_file"`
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
	cfg := fileConfig{
		Backend: machine.Backend,
		State: stateConfig{
			IdentityDir:     filepath.Join(home, ".axivow", "identity"),
			PolicyCacheFile: policy,
			EventSpoolFile:  filepath.Join(home, ".axivow", "events.jsonl"),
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
