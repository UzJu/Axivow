package main

// 本地控制命令入口：把一条受认证的 kill_session 请求交给当前用户的 helper，
// 由 bundle 插件在自己的进程内对匹配 Session+run 的 live Agent 调用 cancel。
// 它不经过 Backend gRPC 控制面，也不终止共享 Host；后台 job 与外部 subagent
// 不在停止保证范围内。

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/helper"
)

type controlRequest struct {
	CommandID string `json:"command_id"`
	Action    string `json:"action"`
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id"`
	Reason    string `json:"reason,omitempty"`
	TTLMS     int64  `json:"ttl_ms,omitempty"`
}

func runControlCommand(args []string) {
	fs := flag.NewFlagSet("control", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "configs/agent.yaml", "YAML 配置文件路径")
	agent := fs.String("agent", "deepseek-harness", "目标产品 ID")
	action := fs.String("action", "kill_session", "控制动作（当前只支持 kill_session）")
	sessionID := fs.String("session", "", "原生 Session ID")
	runID := fs.String("run", "", "live Agent 的 run ID")
	reason := fs.String("reason", "", "取消原因")
	commandID := fs.String("command-id", "", "幂等命令 ID（默认生成）")
	timeoutSeconds := fs.Int("timeout", 10, "请求超时（秒）")
	if err := fs.Parse(args); err != nil {
		os.Exit(2)
	}
	if strings.TrimSpace(*sessionID) == "" || strings.TrimSpace(*runID) == "" {
		fmt.Fprintln(os.Stderr, "Axivow Control：--session 与 --run 必填")
		os.Exit(2)
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Control：", err)
		os.Exit(2)
	}
	statePath := helper.StatePath(cfg.EventSpoolPath())
	state, err := helper.LoadState(statePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Axivow Control：helper 未运行或状态不可读（%s）：%v\n", statePath, err)
		os.Exit(1)
	}
	if *commandID == "" {
		*commandID = fmt.Sprintf("ctl-%d", time.Now().UnixNano())
	}
	payload := controlRequest{
		CommandID: *commandID, Action: *action,
		SessionID: *sessionID, RunID: *runID, Reason: *reason,
		TTLMS: 60_000,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Control：", err)
		os.Exit(1)
	}
	url := strings.TrimRight(state.URL, "/") + "/v1/control/" + *agent
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Control：", err)
		os.Exit(1)
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-axivow-capability", state.Capability)
	req.Header.Set("x-axivow-agent-product", *agent)
	client := &http.Client{Timeout: time.Duration(*timeoutSeconds) * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "Axivow Control：", err)
		os.Exit(1)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusAccepted {
		fmt.Fprintf(os.Stderr, "Axivow Control：helper 拒绝命令（HTTP %d）：%s\n", resp.StatusCode, strings.TrimSpace(string(data)))
		os.Exit(1)
	}
	fmt.Println(strings.TrimSpace(string(data)))
}
