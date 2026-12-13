package mcpinventory

import (
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/BurntSushi/toml"
	"github.com/UzJu/Axivow/agent/internal/adapter/jsonc"
	"github.com/UzJu/Axivow/agent/internal/discovery/fsread"
	"go.yaml.in/yaml/v3"
)

// Local-only connection data. Never copy the decoded structure to an asset.
type serverConfig struct {
	Type              string            `json:"type"`
	Transport         string            `json:"transport"`
	Args              []string          `json:"args"`
	CWD               string            `json:"cwd"`
	URL               string            `json:"url"`
	Headers           map[string]string `json:"headers"`
	Env               map[string]string `json:"env"`
	Environment       map[string]string `json:"environment"`
	HTTPHeaders       map[string]string `json:"http_headers"`
	EnvHTTPHeaders    map[string]string `json:"env_http_headers"`
	BearerTokenEnvVar string            `json:"bearer_token_env_var"`
	Enabled           *bool             `json:"enabled"`
	Disabled          bool              `json:"disabled"`
	Command           string            `json:"-"`
}

func decodeServer(raw json.RawMessage) (serverConfig, error) {
	var fields struct {
		serverConfig
		Command json.RawMessage `json:"command"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return serverConfig{}, err
	}
	cfg := fields.serverConfig
	if len(fields.Command) > 0 && json.Unmarshal(fields.Command, &cfg.Command) != nil {
		var command []string
		if err := json.Unmarshal(fields.Command, &command); err != nil {
			return serverConfig{}, err
		}
		if len(command) > 0 {
			cfg.Command, cfg.Args = command[0], append(command[1:], cfg.Args...)
		}
	}
	return cfg, nil
}

func (c serverConfig) transport() string {
	typ := c.Transport
	if typ == "" {
		typ = c.Type
	}
	switch strings.ReplaceAll(strings.ToLower(strings.TrimSpace(typ)), "_", "-") {
	case "sse":
		return "sse"
	case "streamable-http", "streamablehttp", "http", "remote":
		return "http"
	case "stdio", "local":
		return "stdio"
	case "", "unknown":
		if c.Command != "" && c.URL == "" {
			return "stdio"
		}
		if c.Command == "" && c.URL != "" {
			return "http"
		}
	}
	return ""
}

func readServers(home, path, product string) (map[string]json.RawMessage, error) {
	data, err := readOwnedConfig(home, path)
	if err != nil {
		return nil, errors.New("无法读取 MCP 配置")
	}
	var servers map[string]json.RawMessage
	switch filepath.Ext(path) {
	case ".toml", ".yaml", ".yml":
		var config struct {
			Servers map[string]any `toml:"mcp_servers" yaml:"mcp_servers"`
		}
		if filepath.Ext(path) == ".toml" {
			_, err = toml.Decode(string(data), &config)
		} else {
			err = yaml.Unmarshal(data, &config)
		}
		if err == nil {
			if nested, ok := config.Servers["mcpServers"].(map[string]any); ok {
				config.Servers = nested
			}
			data, err = json.Marshal(config.Servers)
			if err == nil {
				err = json.Unmarshal(data, &servers)
			}
		}
	case ".json", ".jsonc":
		var root map[string]json.RawMessage
		root, err = jsonc.TopLevel(data)
		if err == nil {
			raw := root["mcpServers"]
			switch product {
			case "kilocode":
				raw = root["mcp"]
			case "openclaw":
				if len(root["mcp"]) != 0 {
					var nested map[string]json.RawMessage
					nested, err = jsonc.TopLevel(root["mcp"])
					raw = nested["servers"]
				}
			}
			if err == nil && len(raw) != 0 {
				servers, err = decodeJSONCServers(raw)
			}
		}
	default:
		return nil, errors.New("该 MCP 客户端配置格式需要原生连接")
	}
	if err != nil {
		return nil, errors.New("无法解析 MCP 服务定义")
	}
	return servers, nil
}

// readLocalServers 读取 Claude Code local scope 的全部定义：
// ~/.claude.json 的 projects["<原始项目路径>"].mcpServers。调用方按文件缓存
// 一次结果，避免每个项目重复解析同一个文件；key 与发现层写入资产 metadata
// 的 project_root 完全一致（JSON 里的原始 key）。
func readLocalServers(home, path string) (map[string]map[string]json.RawMessage, error) {
	data, err := readOwnedConfig(home, path)
	if err != nil {
		return nil, errors.New("无法读取 MCP 配置")
	}
	root, err := jsonc.TopLevel(data)
	if err != nil {
		return nil, errors.New("无法解析 MCP 配置")
	}
	if len(root["projects"]) == 0 {
		return nil, nil
	}
	projects, err := jsonc.TopLevel(root["projects"])
	if err != nil {
		return nil, errors.New("无法解析 MCP 配置")
	}
	out := make(map[string]map[string]json.RawMessage, len(projects))
	for project, entry := range projects {
		fields, err := jsonc.TopLevel(entry)
		if err != nil {
			continue
		}
		raw := fields["mcpServers"]
		if len(raw) == 0 {
			continue
		}
		servers, err := decodeJSONCServers(raw)
		if err != nil {
			continue
		}
		out[project] = servers
	}
	return out, nil
}

// decodeJSONCServers 解析注释容忍的 JSON server 映射，并去掉每个定义的注释
// 片段，供后续按普通 JSON 解码。
func decodeJSONCServers(raw json.RawMessage) (map[string]json.RawMessage, error) {
	servers, err := jsonc.TopLevel(raw)
	if err != nil {
		return nil, err
	}
	for name, value := range servers {
		servers[name] = jsonc.StripComments(value)
	}
	return servers, nil
}

// openConfigFile opens a config only when its owner may be trusted.
// Replaceable in tests: hosted Windows runners create temp files whose owner
// SID cannot be pinned to the process account, so the SID check itself is
// exercised on real devices, not in CI fixtures.
var openConfigFile = openOwnedConfig

func readOwnedConfig(home, path string) ([]byte, error) {
	f, err := openConfigFile(home, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > fsread.DefaultMaxBytes {
		return nil, errors.New("MCP 配置不是有界的普通文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, fsread.DefaultMaxBytes+1))
	if err == nil && int64(len(data)) > fsread.DefaultMaxBytes {
		return nil, fsread.ErrTooLarge
	}
	return data, err
}

var envRef = regexp.MustCompile(`\$\{(?:env:)?([A-Za-z_][A-Za-z_0-9]*)(?::-[^}]*)?\}|\{env:([A-Za-z_][A-Za-z_0-9]*)\}`)

func (c serverConfig) expand(env []string) (serverConfig, error) {
	missing := false
	expand := func(input string) string {
		return envRef.ReplaceAllStringFunc(input, func(ref string) string {
			parts := envRef.FindStringSubmatch(ref)
			key := parts[1] + parts[2]
			if value := envValue(env, key); value != "" {
				return value
			}
			if _, fallback, ok := strings.Cut(strings.TrimSuffix(ref, "}"), ":-"); ok {
				return fallback
			}
			missing = true
			return ""
		})
	}
	c.URL, c.Command, c.CWD = expand(c.URL), expand(c.Command), expand(c.CWD)
	for i := range c.Args {
		c.Args[i] = expand(c.Args[i])
	}
	c.Env = mergeSettings(c.Environment, c.Env, expand)
	c.Headers = mergeSettings(c.HTTPHeaders, c.Headers, expand)
	for header, variable := range c.EnvHTTPHeaders {
		if value := envValue(env, variable); value != "" {
			c.Headers[header] = value
		} else {
			missing = true
		}
	}
	if c.BearerTokenEnvVar != "" {
		if value := envValue(env, c.BearerTokenEnvVar); value != "" {
			c.Headers["Authorization"] = "Bearer " + value
		} else {
			missing = true
		}
	}
	if missing {
		return c, errors.New("MCP 配置所需环境变量在该用户的扫描环境中不可用")
	}
	return c, nil
}

func mergeSettings(first, second map[string]string, expand func(string) string) map[string]string {
	out := make(map[string]string, len(first)+len(second))
	for key, value := range first {
		out[key] = expand(value)
	}
	for key, value := range second {
		out[key] = expand(value)
	}
	return out
}

func envValue(env []string, name string) string {
	for i := len(env) - 1; i >= 0; i-- {
		key, value, ok := strings.Cut(env[i], "=")
		if ok && (key == name || (runtime.GOOS == "windows" && strings.EqualFold(key, name))) {
			return value
		}
	}
	return ""
}
