// Package mcpinventory discovers the tools exposed by configured MCP servers.
package mcpinventory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

const (
	protocolVersion = "2025-11-25"
	legacyVersion   = "2024-11-05"
	maxMessageBytes = 2 << 20
	maxPages        = 32
	maxTools        = 2048
)

var (
	errProtocol = errors.New("MCP 协议响应无效")
	errLimit    = errors.New("MCP 工具清单超出扫描上限")
)

type tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

type request struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   json.RawMessage `json:"error"`
}

type connection interface {
	send(context.Context, request) (response, error)
	setVersion(string)
	close(context.Context)
}

func listTools(ctx context.Context, conn connection, version string) ([]tool, error) {
	defer conn.close(ctx)
	var init struct {
		ProtocolVersion string                     `json:"protocolVersion"`
		Capabilities    map[string]json.RawMessage `json:"capabilities"`
	}
	if err := call(ctx, conn, 1, "initialize", map[string]any{
		"protocolVersion": version, "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "Axivow MCP Inventory", "version": "1"},
	}, &init); err != nil {
		return nil, err
	}
	switch init.ProtocolVersion {
	case legacyVersion, "2025-03-26", "2025-06-18", protocolVersion:
	default:
		return nil, errProtocol
	}
	conn.setVersion(init.ProtocolVersion)
	if _, err := conn.send(ctx, request{JSONRPC: "2.0", Method: "notifications/initialized"}); err != nil {
		return nil, err
	}
	if _, ok := init.Capabilities["tools"]; !ok {
		return []tool{}, nil
	}
	tools := make([]tool, 0)
	cursors := map[string]bool{}
	names := map[string]bool{}
	params := map[string]string{}
	for i := 0; i < maxPages; i++ {
		var page struct {
			Tools      []tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := call(ctx, conn, i+2, "tools/list", params, &page); err != nil {
			return tools, err
		}
		if page.Tools == nil {
			return tools, errProtocol
		}
		if len(tools)+len(page.Tools) > maxTools {
			return tools, errLimit
		}
		for _, item := range page.Tools {
			if !validToolName(item.Name) || names[item.Name] {
				return tools, errProtocol
			}
			names[item.Name] = true
			tools = append(tools, item)
		}
		if page.NextCursor == "" {
			return tools, nil
		}
		if len(page.NextCursor) > 4096 || cursors[page.NextCursor] {
			return tools, errProtocol
		}
		cursors[page.NextCursor] = true
		params["cursor"] = page.NextCursor
	}
	return tools, errLimit
}

func call(ctx context.Context, conn connection, id int, method string, params any, result any) error {
	res, err := conn.send(ctx, request{JSONRPC: "2.0", ID: id, Method: method, Params: params})
	if err != nil {
		return err
	}
	if res.JSONRPC != "2.0" || res.ID != id || len(res.Error) != 0 || json.Unmarshal(res.Result, result) != nil {
		return fmt.Errorf("%s: %w", method, errProtocol)
	}
	return nil
}
