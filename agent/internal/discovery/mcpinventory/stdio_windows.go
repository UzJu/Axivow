package mcpinventory

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// accountForHome resolves the Windows user session that owns home. Replaceable
// in tests: the ownership check compares the opened file's owner SID with this
// token, and a temp home cannot be mapped to the real interactive profile.
var accountForHome = resolveAccountForHome

func resolveAccountForHome(home string) (windows.Token, bool, error) {
	current := windows.GetCurrentProcessToken()
	if activeProfile(current, home) {
		return current, false, nil
	}
	var token windows.Token
	if windows.WTSQueryUserToken(windows.WTSGetActiveConsoleSessionId(), &token) == nil {
		if activeProfile(token, home) {
			return token, true, nil
		}
		_ = token.Close()
	}
	return 0, false, errors.New("找不到与 MCP 配置匹配的 Windows 用户会话")
}

func activeProfile(token windows.Token, home string) bool {
	who, err := token.GetTokenUser()
	if err != nil || who.User.Sid.IsWellKnown(windows.WinLocalSystemSid) || who.User.Sid.IsWellKnown(windows.WinLocalServiceSid) || who.User.Sid.IsWellKnown(windows.WinNetworkServiceSid) {
		return false
	}
	profile, err := token.GetUserProfileDirectory()
	return err == nil && strings.EqualFold(filepath.Clean(profile), filepath.Clean(home))
}

func userEnvironment(home string) []string {
	token, closeToken, err := accountForHome(home)
	if err != nil {
		return nil
	}
	if closeToken {
		defer token.Close()
	}
	env, _ := token.Environ(false)
	return env
}

func stdioCommand(ctx context.Context, cfg serverConfig, home, _ string) (*exec.Cmd, func(), error) {
	token, closeToken, err := accountForHome(home)
	if err != nil {
		return nil, nil, err
	}
	release := func() {
		if closeToken {
			_ = token.Close()
		}
	}
	env, _ := token.Environ(false)
	cmd, err := buildCommand(ctx, cfg, home, env)
	if err != nil {
		release()
		return nil, nil, err
	}
	// npm installs npx.cmd beside Node. Launch the known CLI with an argv
	// vector so config values never need command-interpreter escaping.
	switch strings.ToLower(filepath.Ext(cmd.Path)) {
	case ".cmd", ".bat":
		dir := filepath.Dir(cmd.Path)
		node := filepath.Join(dir, "node.exe")
		npx := filepath.Join(dir, "node_modules", "npm", "bin", "npx-cli.js")
		_, nodeErr := os.Stat(node)
		_, npxErr := os.Stat(npx)
		if !strings.EqualFold(filepath.Base(cmd.Path), "npx.cmd") || nodeErr != nil || npxErr != nil {
			release()
			return nil, nil, errors.New("无法直接运行已配置的 Windows MCP 脚本")
		}
		cmd.Path, cmd.Args = node, append([]string{node, npx}, cmd.Args[1:]...)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if closeToken {
		cmd.SysProcAttr.Token = syscall.Token(token)
	}
	return cmd, release, nil
}
