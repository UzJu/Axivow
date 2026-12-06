package localproxy

import (
	"encoding/json"
	"os"
	"strings"
)

// ccLiveApp 是 live-state.json 中单个应用（claude、claude-desktop、codex、
// gemini 等）的解析结果。应用共用代理进程，但各自维护模式、attached、主路由
// 与 stack。
type ccLiveApp struct {
	mode       Mode
	attached   bool
	proxyRoute string
	stack      *ccStack
}

// ccLiveState 是 live-state.json 中全部应用的解析结果。未出现的应用按直连
// 处理；contract 等其他字段一律忽略。
type ccLiveState struct {
	apps map[string]ccLiveApp
}

// app 返回指定应用的状态；live-state 未记录的应用视为直连且 attached=true。
func (s ccLiveState) app(name string) ccLiveApp {
	if a, ok := s.apps[name]; ok {
		return a
	}
	return ccLiveApp{mode: ModeDirect, attached: true}
}

// names 返回 live-state 中出现过的应用名称。
func (s ccLiveState) names() []string {
	names := make([]string, 0, len(s.apps))
	for name := range s.apps {
		names = append(names, name)
	}
	return names
}

type ccStack struct {
	enabled bool
	members []json.RawMessage
}

// ccLiveAppDoc 是 live-state.json 中单个应用的原始字段。
type ccLiveAppDoc struct {
	Mode       string `json:"mode"`
	Attached   *bool  `json:"attached"`
	ProxyRoute string `json:"proxy_route"`
	Stack      *struct {
		Enabled bool              `json:"enabled"`
		Members []json.RawMessage `json:"members"`
	} `json:"stack"`
}

// readCCLiveState 读取 live-state.json。present 表示文件存在；
// 存在但解析失败时返回 error，调用方不得继续猜测代理模式。
func readCCLiveState(path string) (ccLiveState, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ccLiveState{}, false, nil
		}
		return ccLiveState{}, true, err
	}
	var doc struct {
		Apps map[string]ccLiveAppDoc `json:"apps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ccLiveState{}, true, err
	}
	apps := make(map[string]ccLiveApp, len(doc.Apps))
	for name, appDoc := range doc.Apps {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		apps[name] = ccLiveAppFromDoc(appDoc)
	}
	return ccLiveState{apps: apps}, true, nil
}

// ccLiveAppFromDoc 归一化单个应用的状态：attached 缺省为 true（与 CC Switch
// 行为一致），mode 为空时视为直连。
func ccLiveAppFromDoc(doc ccLiveAppDoc) ccLiveApp {
	app := ccLiveApp{
		mode:       Mode(doc.Mode),
		attached:   true,
		proxyRoute: strings.TrimSpace(doc.ProxyRoute),
	}
	if app.mode == "" {
		app.mode = ModeDirect
	}
	if doc.Attached != nil {
		app.attached = *doc.Attached
	}
	if doc.Stack != nil {
		app.stack = &ccStack{enabled: doc.Stack.Enabled, members: doc.Stack.Members}
	}
	return app
}

// ccSettings 是 settings.json 中与路由解析相关的设备设置。currentProviders
// 以应用名（claude、codex 等）为键，值来自 currentProvider<App> 字段。
type ccSettings struct {
	proxyClientHost  string
	currentProviders map[string]string
}

// readCCSettings 读取 settings.json。present 表示文件存在；解析失败只使
// 主机覆盖与直连供应商不可用，调用方据此降级但仍可继续。只读取
// proxyClientHost 与 currentProvider* 字段，其余设置（含凭据）不进入结构体。
func readCCSettings(path string) (ccSettings, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ccSettings{}, false, nil
		}
		return ccSettings{}, true, err
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ccSettings{}, true, err
	}
	settings := ccSettings{currentProviders: map[string]string{}}
	if value, ok := doc["proxyClientHost"]; ok {
		var host string
		if json.Unmarshal(value, &host) == nil {
			settings.proxyClientHost = strings.TrimSpace(host)
		}
	}
	for key, value := range doc {
		if !strings.HasPrefix(key, "currentProvider") {
			continue
		}
		app := ccAppFromProviderField(strings.TrimPrefix(key, "currentProvider"))
		if app == "" {
			continue
		}
		var id string
		if json.Unmarshal(value, &id) == nil {
			settings.currentProviders[app] = strings.TrimSpace(id)
		}
	}
	return settings, true, nil
}

// ccAppFromProviderField 把 settings.json 的 currentProvider<App> 后缀转为
// CC Switch 的 app_type：Claude→claude，ClaudeDesktop→claude-desktop，
// Codex→codex。
func ccAppFromProviderField(suffix string) string {
	if suffix == "" {
		return ""
	}
	var out []rune
	for i, r := range suffix {
		if r >= 'A' && r <= 'Z' {
			if i > 0 {
				out = append(out, '-')
			}
			out = append(out, r-'A'+'a')
			continue
		}
		out = append(out, r)
	}
	return string(out)
}

// ccStackMembers 提取 stack.members 中的供应商 id。成员可能是字符串，
// 也可能是含 id 或 provider_id 的对象；无法解析的成员计入 unparsed。
func ccStackMembers(stack *ccStack) (ids []string, unparsed bool) {
	if stack == nil || !stack.enabled {
		return nil, false
	}
	for _, member := range stack.members {
		id, ok := ccStackMemberID(member)
		if !ok {
			unparsed = true
			continue
		}
		ids = append(ids, id)
	}
	return ids, unparsed
}

func ccStackMemberID(raw json.RawMessage) (string, bool) {
	var id string
	if err := json.Unmarshal(raw, &id); err == nil {
		if id = strings.TrimSpace(id); id != "" {
			return id, true
		}
		return "", false
	}
	var obj struct {
		ID         string `json:"id"`
		ProviderID string `json:"provider_id"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return "", false
	}
	if id = strings.TrimSpace(obj.ID); id != "" {
		return id, true
	}
	if id = strings.TrimSpace(obj.ProviderID); id != "" {
		return id, true
	}
	return "", false
}
