//go:build unix

package mcpinventory

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func userEnvironment(home string) []string {
	info, err := os.Stat(home)
	if err != nil {
		return nil
	}
	if stat, ok := info.Sys().(*syscall.Stat_t); ok && stat.Uid != 0 && int(stat.Uid) == os.Geteuid() {
		return os.Environ()
	}
	return nil
}

func stdioCommand(ctx context.Context, cfg serverConfig, home, source string) (*exec.Cmd, func(), error) {
	homeInfo, homeErr := os.Stat(home)
	fileInfo, fileErr := os.Stat(source)
	if homeErr != nil || fileErr != nil {
		return nil, nil, errors.New("无法确认 MCP 配置所属用户")
	}
	owner, homeOK := homeInfo.Sys().(*syscall.Stat_t)
	file, fileOK := fileInfo.Sys().(*syscall.Stat_t)
	if !homeOK || !fileOK || owner.Uid == 0 || file.Uid != owner.Uid || fileInfo.Mode().Perm()&0o022 != 0 {
		return nil, nil, errors.New("没有可用于启动 MCP 的配置所有者身份")
	}
	if euid := os.Geteuid(); euid != 0 && euid != int(owner.Uid) {
		return nil, nil, errors.New("无法以配置所属用户启动 MCP")
	}
	cmd, err := buildCommand(ctx, cfg, home, userEnvironment(home))
	if err != nil {
		return nil, nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if os.Geteuid() == 0 {
		cmd.SysProcAttr.Credential = &syscall.Credential{Uid: owner.Uid, Gid: owner.Gid, Groups: []uint32{}}
	}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		} else {
			return err
		}
	}
	return cmd, func() {}, nil
}
