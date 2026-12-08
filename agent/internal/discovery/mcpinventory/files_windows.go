package mcpinventory

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func openOwnedConfig(home, path string) (*os.File, error) {
	token, closeToken, err := accountForHome(home)
	if err != nil {
		return nil, err
	}
	if closeToken {
		defer token.Close()
	}
	account, err := token.GetTokenUser()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	descriptor, err := windows.GetSecurityInfo(windows.Handle(f.Fd()), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err == nil {
		owner, _, err := descriptor.Owner()
		if err == nil && owner.Equals(account.User.Sid) {
			return f, nil
		}
	}
	_ = f.Close()
	return nil, errors.New("MCP 配置不属于当前 Windows 用户会话")
}
