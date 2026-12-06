package localproxy

import (
	"encoding/json"
	"os"
	"strings"
)

// ccLiveState 是 live-state.json 中 apps.claude 的解析结果。
// 其余应用与字段（尤其 contract）一律忽略。
type ccLiveState struct {
	mode       Mode
	attached   bool
	proxyRoute string
	stack      *ccStack
}

type ccStack struct {
	enabled bool
	members []json.RawMessage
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
		Apps struct {
			Claude struct {
				Mode       string `json:"mode"`
				Attached   *bool  `json:"attached"`
				ProxyRoute string `json:"proxy_route"`
				Stack      *struct {
					Enabled bool              `json:"enabled"`
					Members []json.RawMessage `json:"members"`
				} `json:"stack"`
			} `json:"claude"`
		} `json:"apps"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ccLiveState{}, true, err
	}
	claude := doc.Apps.Claude
	state := ccLiveState{
		mode:       Mode(claude.Mode),
		attached:   true,
		proxyRoute: strings.TrimSpace(claude.ProxyRoute),
	}
	if claude.Attached != nil {
		state.attached = *claude.Attached
	}
	if claude.Stack != nil {
		state.stack = &ccStack{enabled: claude.Stack.Enabled, members: claude.Stack.Members}
	}
	return state, true, nil
}

// ccSettings 是 settings.json 中与路由解析相关的设备设置。
type ccSettings struct {
	proxyClientHost       string
	currentProviderClaude string
}

// readCCSettings 读取 settings.json。present 表示文件存在；解析失败只使
// 主机覆盖与直连供应商不可用，调用方据此降级但仍可继续。
func readCCSettings(path string) (ccSettings, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return ccSettings{}, false, nil
		}
		return ccSettings{}, true, err
	}
	var doc struct {
		ProxyClientHost       string `json:"proxyClientHost"`
		CurrentProviderClaude string `json:"currentProviderClaude"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return ccSettings{}, true, err
	}
	return ccSettings{
		proxyClientHost:       strings.TrimSpace(doc.ProxyClientHost),
		currentProviderClaude: strings.TrimSpace(doc.CurrentProviderClaude),
	}, true, nil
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
