package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/app"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

var version = "dev"

const (
	// maxHookInput 与 adapter 的 1 MiB 上限一致。main 先自行限读，便于在超限时
	// drain stdin（避免 Hermes 写入端 BrokenPipe）并按 fail_closed 选择退出码。
	maxHookInput = 1 << 20

	productHermes     = "hermes"
	productClaudeCode = "claude-code"
	managedByAxivow   = "axivow"

	// 覆盖缺口原因：核心未把输入交给 adapter 时写入 spool 的固定文案，
	// 绝不携带载荷内容。超限输入走 hook_input.go 的 D1=C 决策。
	hookGapReasonReadFailed = "读取输入失败"
)

func main() {
	// Windows 控制台按本地代码页解码；在构造任何日志/CLI 输出前完成适配，
	// 退出时恢复原代码页（重定向输出保持 UTF-8）。
	restoreConsole := platform.AttachConsoleEncoding()
	defer restoreConsole()
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "hook":
			if code := runHookCommand(os.Args[2:]); code != 0 {
				os.Exit(code)
			}
			return
		case "install", "uninstall":
			runManageCommand(os.Args[1], os.Args[2:])
			return
		case "system-install", "system-uninstall":
			runSystemCommand(os.Args[1], os.Args[2:])
			return
		case "enroll":
			runEnrollCommand(os.Args[2:])
			return
		case "verify":
			runVerifyCommand(os.Args[2:])
			return
		case "run":
			runDaemon(os.Args[2:])
			return
		case "helper":
			runHelperCommand(os.Args[2:])
			return
		case "control":
			runControlCommand(os.Args[2:])
			return
		case "purge":
			runPurgeCommand(os.Args[2:])
			return
		case "about", "info":
			runAboutCommand(os.Args[2:])
			return
		case "help", "--help", "-h":
			printUsage()
			return
		case "version", "--version", "-v":
			fmt.Printf("Axivow Agent %s\n", version)
			return
		case "__systemd-uninstall":
			if len(os.Args) == 2 {
				if err := app.RunSystemdUninstall(os.Stdin, os.Stdout); err == nil {
					return
				} else {
					fmt.Fprintln(os.Stderr, err)
				}
			}
			fmt.Fprintln(os.Stderr, reportLocalUninstallDenial(platform.HasMachineUninstallPrivilege(), "purge", "invalid_authorization"))
			os.Exit(1)
		case "__apply-update":
			runApplyUpdate(os.Args[2:])
			return
		}
	}
	// 兼容 `axivow-agent --config ...`；有子命令时只解析子命令后的参数。
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "-") {
		runDaemon(os.Args[1:])
		return
	}
	runDaemon(nil)
}
