package httptransport

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
)

// renderInstallScripts substitutes the template arguments the handlers pass so
// assertions run against the same text a client receives.
func renderInstallScripts() (sh, ps1 string) {
	const (
		base      = "https://console.example.test"
		version   = "1.2.3"
		agentBase = "https://agent.example.test"
		grpcAddr  = "agent.example.test:9090"
		publicKey = "-----BEGIN PUBLIC KEY-----\\nTEST\\n-----END PUBLIC KEY-----"
	)
	return fmt.Sprintf(installScript, base, version, agentBase, grpcAddr, publicKey),
		fmt.Sprintf(installScriptPS1, base, version, agentBase, grpcAddr, publicKey)
}

func TestInstallScriptShellSyntax(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh 不可用")
	}
	sh, _ := renderInstallScripts()
	cmd := exec.Command("sh", "-n")
	cmd.Stdin = strings.NewReader(sh)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("installScript 语法错误: %v\n%s", err, out)
	}
}

func TestInstallScriptMachineServiceUserIntegration(t *testing.T) {
	sh, _ := renderInstallScripts()
	if strings.Contains(sh, "%!") {
		t.Fatalf("installScript has a malformed fmt verb:\n%s", sh)
	}

	required := []string{
		// 真实用户解析：不能用 sudo 下的 $HOME（root）。
		"SUDO_USER",
		"resolve_user_home",
		`dscl . -read "/Users/$1" NFSHomeDirectory`,
		`getent passwd "$1"`,
		`[ "$target_user" = "root" ]`,
		// 共享状态目录与共享策略缓存（P0-2）。
		"/Library/Application Support/Axivow",
		"/var/lib/axivow",
		"policy-cache.json",
		"event_spool_glob",
		"user_homes_glob",
		"/Users/*/.axivow/events.jsonl",
		"/home/*/.axivow/events.jsonl",
		// 每个用户自己的 spool 与用户级 Hook 安装（P1-16）。
		`chown -R "$target_user"`,
		`sudo -u "$target_user"`,
		`install --config "$user_cfg"`,
		"mods-bridge.json",
		// 签名能力如实表述。
		"SHA-256",
		"生产环境需补充发布签名验证",
		"RELEASE_PUBLIC_KEY=",
		"file_signature",
		"openssl dgst -sha256 -verify",
		"发布制品签名校验失败",
		// 一键命令可携带一次性注册码，无参数时回退交互输入。
		`CODE="${1:-}"`,
		"请粘贴一次性注册码",
		`printf '%s' "$CODE"`,
	}
	for _, want := range required {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少 %q", want)
		}
	}

	banned := []string{
		"mTLS",
		"CSR",
		"agent-ca",
		`user_home="${HOME:-/root}"`,
	}
	for _, bad := range banned {
		if strings.Contains(sh, bad) {
			t.Errorf("installScript 不应包含 %q", bad)
		}
	}
	for _, bad := range []string{"mtls", "csr", "agent-ca"} {
		if strings.Contains(strings.ToLower(sh), bad) {
			t.Errorf("installScript 不应包含 %q（大小写不敏感）", bad)
		}
	}
}

func TestInstallScriptPS1MachineServiceUserIntegration(t *testing.T) {
	_, ps1 := renderInstallScripts()
	if strings.Contains(ps1, "%!") {
		t.Fatalf("installScriptPS1 has a malformed fmt verb:\n%s", ps1)
	}

	required := []string{
		// 机器级共享状态与 glob。
		`C:\ProgramData\Axivow`,
		"policy-cache.json",
		"event_spool_glob",
		"user_homes_glob",
		`C:\Users\*\.axivow\events.jsonl`,
		// 当前用户使用独立的用户级配置，不再复用机器服务配置安装 Hook。
		"$env:USERPROFILE",
		"New-AxivowUserConfig",
		"install --config $currentConfig",
		// 其他用户需各自执行 install。
		"其他用户",
		// 签名能力如实表述。
		"SHA-256",
		"生产环境需补充发布签名验证",
		"$ReleasePublicKey",
		"file_signature",
		"openssl dgst -sha256 -verify",
		// Windows 一键命令通过进程环境变量携带一次性注册码。
		"AXIVOW_ENROLLMENT_CODE",
		"Remove-Item Env:\\AXIVOW_ENROLLMENT_CODE",
	}
	for _, want := range required {
		if !strings.Contains(ps1, want) {
			t.Errorf("installScriptPS1 缺少 %q", want)
		}
	}

	banned := []string{
		"mTLS",
		"CSR",
		"agent-ca",
		"install --config $ConfigPath",
	}
	for _, bad := range banned {
		if strings.Contains(ps1, bad) {
			t.Errorf("installScriptPS1 不应包含 %q", bad)
		}
	}
	for _, bad := range []string{"mtls", "csr", "agent-ca"} {
		if strings.Contains(strings.ToLower(ps1), bad) {
			t.Errorf("installScriptPS1 不应包含 %q（大小写不敏感）", bad)
		}
	}
}
