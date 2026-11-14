// Package main 是 test/agent/soak 的入口转发器。
//
// Go 的 internal 规则不允许 test/ 下的包导入 github.com/UzJu/Axivow/agent/internal/*，
// 而 soak 必须驱动真实的 spool.FileSpool、transport.Client 与 testkit/eventgen。
// 因此实际实现位于 agent/test/soak（agent/ 子树内），本入口只在保持计划中的
// 命令路径（go run ./test/agent/soak ...）和退出码不变的前提下转发参数。
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

const (
	implDir        = "./agent/test/soak"
	configFlagName = "-config"
)

// defaultConfigPath 相对仓库根目录；测试会临时改写为包内路径。
var defaultConfigPath = "test/agent/soak/soak-short.yaml"

func main() {
	args := buildArgs(os.Args[1:])
	cmd := exec.Command("go", append([]string{"run", implDir}, args...)...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = os.Environ()
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintln(os.Stderr, "soak 入口转发失败:", err)
		os.Exit(1)
	}
}

// buildArgs 在调用方未显式指定 -config 时补上短跑配置，避免入口默认值漂移。
func buildArgs(args []string) []string {
	for _, arg := range args {
		if arg == configFlagName || len(arg) > len(configFlagName) && arg[:len(configFlagName)+1] == configFlagName+"=" {
			return args
		}
	}
	if _, err := os.Stat(defaultConfigPath); err != nil {
		return args
	}
	return append([]string{configFlagName, defaultConfigPath}, args...)
}
