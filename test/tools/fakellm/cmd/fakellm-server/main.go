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
	"syscall"

	"github.com/UzJu/Axivow/test/tools/fakellm"
)

func main() {
	model := flag.String("model", "claude-sonnet-4-20250514", "响应中报告的模型名")
	tool := flag.String("tool", "Bash", "第一回合调用的工具名")
	inputKey := flag.String("input-key", "command", "工具输入字段名（Bash 用 command，Read 用 file_path）")
	command := flag.String("command", "echo axivow-e2e", "工具输入的取值")
	flag.Parse()

	input, err := json.Marshal(map[string]string{*inputKey: *command})
	if err != nil {
		fmt.Fprintln(os.Stderr, "序列化 tool_input 失败:", err)
		os.Exit(1)
	}
	server, err := fakellm.Start(fakellm.Script{
		Model: *model,
		Turns: []fakellm.Turn{
			{Text: "执行脚本化命令。", Tool: &fakellm.ToolCall{ID: "toolu_vm_e2e", Name: *tool, Input: input}},
			{Text: "DONE_AFTER_TOOL"},
		},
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
