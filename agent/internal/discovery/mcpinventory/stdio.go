package mcpinventory

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/discovery/execpaths"
)

type stdioConnection struct {
	command *exec.Cmd
	input   io.WriteCloser
	output  io.ReadCloser
	scan    *bufio.Scanner
}

func listStdio(ctx context.Context, cfg serverConfig, home, source string) ([]tool, error) {
	cmd, release, err := stdioCommand(ctx, cfg, home, source)
	if err != nil {
		return nil, err
	}
	defer release()
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, errors.New("无法连接 MCP 进程输入")
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		input.Close()
		return nil, errors.New("无法连接 MCP 进程输出")
	}
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		input.Close()
		output.Close()
		return nil, errors.New("无法启动配置中的 MCP 进程")
	}
	scan := bufio.NewScanner(output)
	scan.Buffer(make([]byte, 4096), maxMessageBytes)
	return listTools(ctx, &stdioConnection{command: cmd, input: input, output: output, scan: scan}, protocolVersion)
}

func (c *stdioConnection) send(_ context.Context, msg request) (response, error) {
	if err := json.NewEncoder(c.input).Encode(msg); err != nil {
		return response{}, errProtocol
	}
	if msg.ID == 0 {
		return response{}, nil
	}
	for i := 0; i < 256 && c.scan.Scan(); i++ {
		var reply response
		if json.Unmarshal(c.scan.Bytes(), &reply) == nil && reply.ID == msg.ID {
			return reply, nil
		}
	}
	return response{}, errProtocol
}

func (c *stdioConnection) setVersion(string) {}

func (c *stdioConnection) close(context.Context) {
	_ = c.input.Close()
	_ = c.output.Close()
	_ = c.command.Cancel()
	_ = c.command.Wait()
}

func buildCommand(ctx context.Context, cfg serverConfig, home string, env []string) (*exec.Cmd, error) {
	env = append(env, "HOME="+home)
	if runtime.GOOS == "windows" {
		env = append(env, "USERPROFILE="+home)
	}
	dirs := execpaths.BinDirs(home, runtime.GOOS)
	if value := envValue(env, "PATH"); value != "" {
		dirs = append(dirs, filepath.SplitList(value)...)
	}
	for _, pattern := range []string{".nvm/versions/node/*/bin", ".fnm/node-versions/*/installation/bin"} {
		more, _ := filepath.Glob(filepath.Join(home, filepath.FromSlash(pattern)))
		dirs = append(dirs, more...)
	}
	env = append(env, "PATH="+strings.Join(dirs, string(os.PathListSeparator)))
	resolved, err := cfg.expand(env)
	if err != nil {
		return nil, err
	}
	path := resolveCommand(resolved.Command, dirs)
	if path == "" {
		return nil, errors.New("找不到已配置的 MCP 可执行文件")
	}
	cmd := exec.CommandContext(ctx, path, resolved.Args...)
	cmd.Dir = home
	if resolved.CWD != "" && filepath.IsAbs(resolved.CWD) {
		cmd.Dir = resolved.CWD
	}
	for key, value := range resolved.Env {
		env = append(env, key+"="+value)
	}
	cmd.Env = env
	return cmd, nil
}

func resolveCommand(command string, dirs []string) string {
	if filepath.IsAbs(command) {
		if execpaths.IsExecutable(command, runtime.GOOS) {
			return command
		}
		return ""
	}
	if filepath.Base(command) != command || strings.ContainsAny(command, `/\`) {
		return ""
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			continue
		}
		for _, path := range execpaths.Candidates(dir, command, runtime.GOOS) {
			if execpaths.IsExecutable(path, runtime.GOOS) {
				return path
			}
		}
	}
	return ""
}
