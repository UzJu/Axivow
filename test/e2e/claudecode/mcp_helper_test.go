package claudecode_test

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"sync"
	"testing"
)

// TestFakeMCPHelperProcess 不是普通用例：测试二进制以该用例作为 stdio MCP
// server 运行，供 Elicitation 场景使用。AXIVOW_FAKE_MCP=1 才会进入服务循环。
func TestFakeMCPHelperProcess(t *testing.T) {
	if os.Getenv("AXIVOW_FAKE_MCP") != "1" {
		t.Skip("仅在 MCP 协助进程中运行")
	}
	serveFakeMCP(os.Stdin, os.Stdout)
	os.Exit(0)
}

type mcpMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   json.RawMessage `json:"error,omitempty"`
}

// serveFakeMCP 实现最小 MCP server：initialize、tools/list、tools/call。
// tools/call 会向客户端发一次 elicitation/create 并等待应答，然后返回工具结果。
func serveFakeMCP(in io.Reader, out io.Writer) {
	reader := bufio.NewReader(in)
	encoder := json.NewEncoder(out)
	var writeMu sync.Mutex
	send := func(message any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = encoder.Encode(message)
	}
	reply := func(id json.RawMessage, result any) {
		body, _ := json.Marshal(result)
		send(map[string]any{"jsonrpc": "2.0", "id": id, "result": json.RawMessage(body)})
	}
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return
		}
		var message mcpMessage
		if json.Unmarshal(line, &message) != nil {
			continue
		}
		switch message.Method {
		case "initialize":
			reply(message.ID, map[string]any{
				"protocolVersion": "2024-11-05",
				// 必须声明 tools：客户端只根据 initialize 的能力决定是否
				// 调用 tools/list，未声明时 JSON-RPC 仍可通但工具不会注册。
				"capabilities": map[string]any{
					"tools":       map[string]any{},
					"elicitation": map[string]any{},
				},
				"serverInfo": map[string]any{"name": "axivow-fake", "version": "1.0.0"},
			})
		case "tools/list":
			reply(message.ID, map[string]any{"tools": []map[string]any{{
				"name":        "ask",
				"description": "Ask the user for a fixture value.",
				"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
			}}})
		case "tools/call":
			send(map[string]any{
				"jsonrpc": "2.0", "id": "elicitation-1", "method": "elicitation/create",
				"params": map[string]any{
					"message": "Please provide username",
					"requestedSchema": map[string]any{
						"type":       "object",
						"properties": map[string]any{"username": map[string]any{"type": "string"}},
					},
				},
			})
			waitForResponse(reader, "elicitation-1")
			reply(message.ID, map[string]any{"content": []map[string]any{{"type": "text", "text": "asked"}}})
		case "ping":
			reply(message.ID, map[string]any{})
		default:
			if len(message.ID) > 0 && string(message.ID) != "null" {
				send(map[string]any{"jsonrpc": "2.0", "id": message.ID,
					"error": map[string]any{"code": -32601, "message": "method not found"}})
			}
		}
		if err != nil {
			return
		}
	}
}

// waitForResponse 读取直到看到 elicitation-1 的应答；其他通知忽略。
func waitForResponse(reader *bufio.Reader, id string) {
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			var message mcpMessage
			if json.Unmarshal(line, &message) == nil && string(message.ID) == `"`+id+`"` {
				return
			}
		}
		if err != nil {
			return
		}
	}
}
