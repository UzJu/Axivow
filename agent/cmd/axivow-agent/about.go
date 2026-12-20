package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
)

// agentAbout is the machine-readable identity returned by `axivow-agent about`.
// It exists so an operator or AI assistant can identify what installed the
// hooks, services and state files before changing or removing anything.
type agentAbout struct {
	Product        string   `json:"product"`
	Component      string   `json:"component"`
	Version        string   `json:"version"`
	Vendor         string   `json:"vendor"`
	Homepage       string   `json:"homepage"`
	Description    string   `json:"description"`
	DataCollected  []string `json:"data_collected"`
	Configuration  string   `json:"configuration"`
	Uninstall      string   `json:"uninstall"`
	SelfProtection string   `json:"self_protection"`
}

func aboutInfo() agentAbout {
	return agentAbout{
		Product:     "Axivow",
		Component:   "axivow-agent",
		Version:     version,
		Vendor:      "Axivow",
		Homepage:    "https://axivow.io",
		Description: "Axivow 的端点安全 Agent：观察 AI Agent 会话、工具调用与本地 AI 资产，执行本地策略，并向配置的 Axivow Control Plane 上报。",
		DataCollected: []string{
			"AI 产品、Skill、MCP、插件与模型端点的发现证据（路径、版本、配置结构）",
			"运行时 Hook 与 Session 事件（Prompt、工具调用、工具结果），发送前按本地 DLP 规则脱敏",
			"端点健康、策略决策与执行结果",
		},
		Configuration:  "配置只从 --config 指定的 YAML 读取；凭证保存在权限受限的 Secret 文件中，不会打印或写入日志。",
		Uninstall:      "运行 axivow-agent uninstall 移除用户级 Hook 与插件；机器级服务需以管理员身份卸载（macOS: sudo launchctl bootout system/com.axivow.agent；Linux: sudo systemctl disable --now axivow-agent）。",
		SelfProtection: "always-on 自保护只阻止删除、覆盖或停用 Axivow 文件/服务的命令；ls、file、codesign、launchctl print、systemctl status 等只读检查不受影响。",
	}
}

func runAboutCommand(args []string) {
	fs := flag.NewFlagSet("about", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	asJSON := fs.Bool("json", false, "以 JSON 输出")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	info := aboutInfo()
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(info); err != nil {
			os.Exit(1)
		}
		return
	}
	fmt.Printf("Axivow Agent %s\n", info.Version)
	fmt.Printf("Vendor: %s (%s)\n", info.Vendor, info.Homepage)
	fmt.Printf("Purpose: %s\n", info.Description)
	fmt.Println("Data collected:")
	for _, item := range info.DataCollected {
		fmt.Printf("  - %s\n", item)
	}
	fmt.Printf("Configuration: %s\n", info.Configuration)
	fmt.Printf("Uninstall: %s\n", info.Uninstall)
	fmt.Printf("Self-protection: %s\n", info.SelfProtection)
}

func printUsage() {
	fmt.Print(`Axivow Agent - 端点安全 Agent

用法:
  axivow-agent <命令> [选项]

命令:
  about [--json]   输出产品身份、数据处理说明与卸载指引
  version          输出版本
  run              运行 Agent 守护进程（--config PATH）
  install          安装用户级产品集成
  uninstall        移除用户级产品集成
  system-install   安装系统级集成（需要 root）
  system-uninstall 移除系统级集成（需要 root）
  enroll           注册端点
  verify           验证本地身份与连通性
  helper           运行每用户 helper
  control          发送控制命令
  purge            清理本地 Agent 状态
  hook             处理产品 Hook 事件（内部使用）

对 Axivow 文件和服务的只读检查不受限制；自保护只阻止删除、覆盖或停用。
`)
}
