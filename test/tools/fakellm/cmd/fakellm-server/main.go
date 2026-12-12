// fakellm-server 把 test/tools/fakellm 作为独立进程运行，供 VM 内的真实
// 客户端（如 Claude Code）在无真实模型凭据时完成 Hook 端到端验证。
// 它只在回环地址上监听，启动后输出一行 "URL=http://127.0.0.1:<port>"。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/UzJu/Axivow/test/tools/fakellm"
)

func main() {
	model := flag.String("model", "claude-sonnet-4-20250514", "响应中报告的模型名")
	tool := flag.String("tool", "Bash", "第一回合调用的工具名")
	inputKey := flag.String("input-key", "command", "工具输入字段名（Bash 用 command，Read 用 file_path）")
	command := flag.String("command", "echo axivow-e2e", "工具输入的取值")
	scriptPath := flag.String("script", "", "JSON 脚本文件；指定后忽略 tool/input-key/command。格式：{\"turns\":[{\"text\":\"...\",\"tool\":{\"id\":\"...\",\"name\":\"...\",\"input\":{...}}}]}")
	flag.Parse()

	turns, err := loadTurns(*scriptPath, *tool, *inputKey, *command)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	selectTurn, err := loadSelectTurn(*scriptPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	server, err := fakellm.Start(fakellm.Script{
		Model:      *model,
		Turns:      turns,
		SelectTurn: selectTurn,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "启动假模型失败:", err)
		os.Exit(1)
	}
	fmt.Printf("URL=%s\n", server.URL())
	os.Stdout.Sync()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	server.Close()
}

// scriptTurn 是脚本中的一个回合，可附带请求内容匹配条件。
// Match/NotMatch 非空时按请求体子串选择；Fallback 标记未命中时的兜底回合。
type scriptTurn struct {
	Text string `json:"text"`
	Tool *struct {
		ID    string          `json:"id"`
		Name  string          `json:"name"`
		Input json.RawMessage `json:"input"`
	} `json:"tool"`
	StopReason string `json:"stop_reason"`
	Match      string `json:"match"`
	NotMatch   string `json:"not_match"`
	Fallback   bool   `json:"fallback"`
}

// scriptFile 是 -script 的 JSON 结构；字段与 fakellm.Turn 对齐，
// 工具输入保持原始 JSON，避免把 Agent 等工具的嵌套参数二次编码。
type scriptFile struct {
	Turns []scriptTurn `json:"turns"`
}

func (t scriptTurn) turn() (fakellm.Turn, error) {
	out := fakellm.Turn{Text: t.Text, StopReason: t.StopReason}
	if t.Tool != nil {
		if t.Tool.Name == "" {
			return fakellm.Turn{}, fmt.Errorf("脚本回合 tool.name 为空")
		}
		out.Tool = &fakellm.ToolCall{ID: t.Tool.ID, Name: t.Tool.Name, Input: t.Tool.Input}
	}
	return out, nil
}

// loadScript 解析 -script；未指定路径返回 nil。
func loadScript(scriptPath string) (*scriptFile, error) {
	if scriptPath == "" {
		return nil, nil
	}
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		return nil, fmt.Errorf("读取脚本 %s 失败: %w", scriptPath, err)
	}
	var parsed scriptFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("解析脚本 %s 失败: %w", scriptPath, err)
	}
	if len(parsed.Turns) == 0 {
		return nil, fmt.Errorf("脚本 %s 没有 turns", scriptPath)
	}
	return &parsed, nil
}

// loadTurns 优先读取脚本文件；未指定脚本时沿用旧的 Bash 工具回合。
func loadTurns(scriptPath, tool, inputKey, command string) ([]fakellm.Turn, error) {
	parsed, err := loadScript(scriptPath)
	if err != nil {
		return nil, err
	}
	if parsed == nil {
		input, err := json.Marshal(map[string]string{inputKey: command})
		if err != nil {
			return nil, fmt.Errorf("序列化 tool_input 失败: %w", err)
		}
		return []fakellm.Turn{
			{Text: "执行脚本化命令。", Tool: &fakellm.ToolCall{ID: "toolu_vm_e2e", Name: tool, Input: input}},
			{Text: "DONE_AFTER_TOOL"},
		}, nil
	}
	turns := make([]fakellm.Turn, 0, len(parsed.Turns))
	for i, spec := range parsed.Turns {
		turn, err := spec.turn()
		if err != nil {
			return nil, fmt.Errorf("脚本第 %d 回合: %w", i+1, err)
		}
		turns = append(turns, turn)
	}
	return turns, nil
}

// loadSelectTurn 在脚本含 Match/NotMatch/Fallback 时返回内容匹配选择器；
// 未命中的辅助请求使用兜底回合，避免消耗脚本序号导致真实回合错位。
func loadSelectTurn(scriptPath string) (func([]byte, int) (fakellm.Turn, bool), error) {
	parsed, err := loadScript(scriptPath)
	if err != nil {
		return nil, err
	}
	if parsed == nil {
		return nil, nil
	}
	matched := false
	for _, spec := range parsed.Turns {
		if spec.Match != "" || spec.NotMatch != "" || spec.Fallback {
			matched = true
			break
		}
	}
	if !matched {
		return nil, nil
	}
	type rule struct {
		match, notMatch string
		turn            fakellm.Turn
	}
	rules := make([]rule, 0, len(parsed.Turns))
	var fallback *fakellm.Turn
	for i, spec := range parsed.Turns {
		turn, err := spec.turn()
		if err != nil {
			return nil, fmt.Errorf("脚本第 %d 回合: %w", i+1, err)
		}
		if spec.Fallback {
			copied := turn
			fallback = &copied
			continue
		}
		if spec.Match == "" && spec.NotMatch == "" {
			copied := turn
			fallback = &copied
			continue
		}
		rules = append(rules, rule{match: spec.Match, notMatch: spec.NotMatch, turn: turn})
	}
	return func(request []byte, _ int) (fakellm.Turn, bool) {
		text := string(request)
		for _, r := range rules {
			if r.match != "" && !strings.Contains(text, r.match) {
				continue
			}
			if r.notMatch != "" && strings.Contains(text, r.notMatch) {
				continue
			}
			return r.turn, true
		}
		if fallback != nil {
			return *fallback, true
		}
		return fakellm.Turn{Text: "OK"}, true
	}, nil
}
