package httptransport

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// testReleasePublicKey is a real multi-line PEM: the PS1 template must survive
// actual newlines, not a literal "\n" escape that would hide the bug.
const testReleasePublicKey = "-----BEGIN PUBLIC KEY-----\nTESTKEY\n-----END PUBLIC KEY-----\n"

// renderInstallScripts substitutes the template arguments the handlers pass so
// assertions run against the same text a client receives.
func renderInstallScripts() (sh, ps1 string) {
	return renderInstallScriptsWith("https://agent.example.test", "agent.example.test:9090", "tls")
}

func renderInstallScriptsWith(agentBase, grpcAddr, grpcTLSMode string) (sh, ps1 string) {
	const base = "https://console.example.test"
	ps1Key := base64.StdEncoding.EncodeToString([]byte(testReleasePublicKey))
	return fmt.Sprintf(installScript, base, agentBase, grpcAddr, testReleasePublicKey, grpcTLSMode),
		fmt.Sprintf(installScriptPS1, base, agentBase, grpcAddr, ps1Key, grpcTLSMode)
}

func TestSystemdUnitHardening(t *testing.T) {
	sh, _ := renderInstallScripts()
	required := []string{
		"StartLimitIntervalSec=300",
		"StartLimitBurst=10",
		"MemoryMax=1G",
		"ProtectHome=read-only",
		"PrivateTmp=true",
		"RuntimeDirectory=axivow",
		"RuntimeDirectoryMode=0755",
		// 可选/可能不存在的路径必须带 "-" 前缀，否则 systemd 以 226/NAMESPACE
		// 拒绝启动（Ubuntu 24.04 stock 无 /etc/systemd/resolved.conf.d）。
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts -/etc/resolv.conf -/etc/systemd/resolved.conf.d $INSTALL_DIR",
		"-/etc/resolv.conf",
		"-/etc/systemd/resolved.conf.d",
	}
	for _, want := range required {
		if !strings.Contains(sh, want) {
			t.Errorf("systemd 单元缺少 %q", want)
		}
	}
	// 无前缀的可选路径会在路径不存在时触发 226，必须全部带 "-"。
	for _, bad := range []string{
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts /etc/resolv.conf",
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts /etc/resolv.conf /etc/systemd/resolved.conf.d",
	} {
		if strings.Contains(sh, bad) {
			t.Errorf("systemd 单元不应包含无 \"-\" 前缀的可选路径 %q", bad)
		}
	}
	if strings.Contains(sh, "ReadWritePaths=/home") || strings.Contains(sh, "ReadWritePaths=/ /") {
		t.Error("ReadWritePaths 不得包含 /home 或根目录")
	}
}

func TestInstallScriptRestartsService(t *testing.T) {
	sh, _ := renderInstallScripts()
	if !strings.Contains(sh, "systemctl restart axivow-agent.service") {
		t.Error("安装脚本必须使用 systemctl restart 让升级真正生效")
	}
	if strings.Contains(sh, "systemctl enable --now") {
		t.Error("安装脚本不应再使用 systemctl enable --now")
	}
	if !strings.Contains(sh, "systemctl is-active --quiet axivow-agent.service") {
		t.Error("安装脚本应校验服务 active 状态")
	}
}

func TestInstallScriptMacOSKickstart(t *testing.T) {
	sh, _ := renderInstallScripts()
	if !strings.Contains(sh, "launchctl kickstart -k system/com.axivow.agent") {
		t.Error("macOS 安装段应追加 launchctl kickstart -k")
	}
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
		`env HOME="$user_home" USER="$target_user" LOGNAME="$target_user"`,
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
		// 旧单元进入 StartLimit failed 后 restart 会被拒绝，必须先 reset-failed。
		"systemctl reset-failed axivow-agent.service || true",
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
		// 服务已存在时用 sc.exe config 更新，不因 New-Service 失败中断。
		"Get-Service -Name 'AxivowAgent'",
		"Start-Process -FilePath 'sc.exe'",
		"binPath= ",
		"start= auto",
		// 服务启动失败不中断安装，回退到开机计划任务并告警。
		"服务未能启动",
		"Register-ScheduledTask -TaskName 'AxivowAgentBoot'",
		"-User 'SYSTEM'",
		"-RunLevel Highest",
		"Unregister-ScheduledTask -TaskName 'AxivowAgentBoot'",
		// 结尾提示卸载入口。
		"uninstall-agent.ps1",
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

func TestInstallScriptEmbedsGRPCTLS(t *testing.T) {
	sh, ps1 := renderInstallScripts()
	// 三个分支都写在模板里，实际 mode 由 Backend 按 backend.grpc_tls.enabled
	// 计算后注入；这里断言分支、告警与配置插值点都存在。
	for _, want := range []string{
		"GRPC_TLS_MODE='tls'",
		"grpc_tls:",
		"enabled: true",
		"enabled: false",
		"allow_insecure: true",
		`# ca_file: "/etc/axivow/grpc-ca.pem"`,
		"错误：本次安装的 gRPC 控制流不加密",
		"设备令牌会明文传输",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少 %q", want)
		}
	}
	if n := strings.Count(sh, "$grpc_tls_block"); n < 2 {
		t.Errorf("installScript 应在机器级与用户级配置中插值 grpc_tls_block，实际 %d 处", n)
	}
	for _, want := range []string{
		"$GrpcTlsMode = 'tls'",
		"grpc_tls:",
		"enabled: true",
		"enabled: false",
		"allow_insecure: true",
		`# ca_file: "C:\ProgramData\Axivow\grpc-ca.pem"`,
		"错误：本次安装的 gRPC 控制流不加密",
	} {
		if !strings.Contains(ps1, want) {
			t.Errorf("installScriptPS1 缺少 %q", want)
		}
	}
	if n := strings.Count(ps1, "$GrpcTlsBlock"); n < 2 {
		t.Errorf("installScriptPS1 应在机器级与用户级配置中插值 GrpcTlsBlock，实际 %d 处", n)
	}
}

// TestInstallScriptGRPCTLSModes 覆盖两种后端配置：启用 TLS 时安装脚本请求
// TLS，未启用时显式 allow_insecure，避免生成永远连不上的 Agent 配置。
func TestInstallScriptGRPCTLSModes(t *testing.T) {
	for _, mode := range []string{"tls", "insecure", "loopback"} {
		sh, ps1 := renderInstallScriptsWith("https://agent.example.test", "agent.example.test:9090", mode)
		if !strings.Contains(sh, "GRPC_TLS_MODE='"+mode+"'") {
			t.Errorf("installScript 未注入 GRPC_TLS_MODE=%q", mode)
		}
		if !strings.Contains(ps1, "$GrpcTlsMode = '"+mode+"'") {
			t.Errorf("installScriptPS1 未注入 GrpcTlsMode=%q", mode)
		}
	}
}

// TestInstallScriptPS1PublicKeyStaysSingleLine guards against interpolating a
// multi-line PEM into a PowerShell single-quoted string, which PowerShell
// rejects before executing the script.
func TestInstallScriptPS1PublicKeyStaysSingleLine(t *testing.T) {
	_, ps1 := renderInstallScripts()
	const marker = "$ReleasePublicKeyB64 = '"
	start := strings.Index(ps1, marker)
	if start < 0 {
		t.Fatal("installScriptPS1 缺少 base64 公钥变量")
	}
	rest := ps1[start+len(marker):]
	end := strings.Index(rest, "'")
	if end < 0 {
		t.Fatal("base64 公钥字符串未闭合")
	}
	if strings.Contains(rest[:end], "\n") {
		t.Fatal("base64 公钥必须单行")
	}
	decoded, err := base64.StdEncoding.DecodeString(rest[:end])
	if err != nil || string(decoded) != testReleasePublicKey {
		t.Fatalf("base64 公钥解码结果不一致: %q (%v)", decoded, err)
	}
}

// TestInstallScriptResolvesLatestPerPlatform: the sh installer must let the
// server pick the newest artifact for its own os/arch, otherwise a platform
// released later than the global highest version cannot be installed.
func TestInstallScriptResolvesLatestPerPlatform(t *testing.T) {
	sh, _ := renderInstallScripts()
	if strings.Contains(sh, "version=$VERSION") {
		t.Fatal("installScript 不得用全局最高版本过滤平台制品")
	}
	if !strings.Contains(sh, `agent-releases?os=$os&arch=$arch"`) {
		t.Fatal("installScript 应按 os/arch 解析最新制品")
	}
}

func TestReleasePublicKeyUnreadableFailsClosed(t *testing.T) {
	// 目录不可当作 PEM 读取；配置了路径但读取失败必须报错，不能静默降级。
	s := &server{agentReleasesPublicKeyPath: t.TempDir()}
	if _, err := s.releasePublicKeyPEM(); err == nil {
		t.Fatal("公钥不可读时应返回错误")
	}
}

func TestReleasePublicKeyEmptyWhenUnconfigured(t *testing.T) {
	s := &server{}
	key, err := s.releasePublicKeyPEM()
	if err != nil || key != "" {
		t.Fatalf("未配置公钥应返回空串: %q (%v)", key, err)
	}
}

func TestInstallerGRPCTLSmode(t *testing.T) {
	cases := []struct {
		name       string
		backendTLS bool
		agentBase  string
		grpcAddr   string
		want       string
	}{
		{"backend TLS", true, "https://console.example.test", "agent.example.test:9443", "tls"},
		{"backend plaintext", false, "https://console.example.test", "agent.example.test:9443", "insecure"},
		{"plaintext HTTP", true, "http://console.example.test", "agent.example.test:9443", "insecure"},
		{"loopback IPv4", false, "https://console.example.test", "127.0.0.1:9443", "loopback"},
		{"loopback IPv6", true, "https://console.example.test", "[::1]:9443", "loopback"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &server{installerGRPCTLS: c.backendTLS}
			if got := s.installerGRPCTLSmode(c.agentBase, c.grpcAddr); got != c.want {
				t.Fatalf("installerGRPCTLSmode(%q) = %q，期望 %q", c.grpcAddr, got, c.want)
			}
		})
	}
}

// TestInstallerEndpointsHostPort 验证 IPv4/IPv6/默认端口都能生成合法 gRPC 地址。
func TestInstallerEndpointsHostPort(t *testing.T) {
	s := &server{installerGRPCPort: 9443}
	cases := []struct{ host, want string }{
		{"[fd00::1]:8080", "[fd00::1]:9443"},
		{"[fd00::1]", "[fd00::1]:9443"},
		{"10.0.0.5:8080", "10.0.0.5:9443"},
		{"console.example.test", "console.example.test:9443"},
	}
	for _, c := range cases {
		r := httptest.NewRequest(http.MethodGet, "/api/v1/install/agent.sh", nil)
		r.Host = c.host
		_, _, grpcAddr := s.installerEndpoints(r)
		if grpcAddr != c.want {
			t.Errorf("installerEndpoints(Host=%q) grpc_addr = %q，期望 %q", c.host, grpcAddr, c.want)
		}
	}
}

func TestUninstallScriptPS1(t *testing.T) {
	// 卸载脚本原样输出（不走 fmt），%USERPROFILE% 等字面量必须保持完好。
	if strings.Contains(uninstallScriptPS1, "%!") {
		t.Fatalf("uninstallScriptPS1 含被 fmt 破坏的转义：\n%s", uninstallScriptPS1)
	}

	required := []string{
		// 管理员检查。
		"Security.Principal.WindowsBuiltInRole",
		// 服务与计划任务。
		"Stop-Service -Name 'AxivowAgent'",
		"sc.exe delete AxivowAgent",
		"AxivowAgentHelper",
		"AxivowAgentBoot",
		"Unregister-ScheduledTask",
		// 当前用户与机器级清理。
		"uninstall --config $UserConfig",
		"purge --config $MachineConfig",
		`C:\Program Files\Axivow`,
		`C:\ProgramData\Axivow`,
		// 逐项汇总失败，不中断。
		"Add-AxivowFailure",
		"$script:Failures",
		// 其他用户与延迟删除说明。
		"其他用户",
		"%USERPROFILE%",
		"MOVEFILE_DELAY_UNTIL_REBOOT",
		// exe/配置缺失时仍要恢复网络：purge 仅在 exe 存在时调用，配置缺失
		// 交给 purge 的默认路径；exe 缺失时按白名单清理并尝试恢复防火墙。
		"$ExeAvailable = Test-Path -LiteralPath $ExePath",
		"Agent 二进制缺失",
		"AxivowEgress-*",
		"Axivow Egress",
		"Remove-NetFirewallRule",
		"ipconfig /flushdns",
		"Add-AxivowFailure '恢复主机 DNS/代理/hosts'",
		// 用户文件按 purge 白名单清理，绝不递归删除整个 .axivow。
		"function Remove-AxivowUserFiles",
		"events.jsonl",
		"judge-bridge.json",
		".axivow-managed.json",
	}
	for _, want := range required {
		if !strings.Contains(uninstallScriptPS1, want) {
			t.Errorf("uninstallScriptPS1 缺少 %q", want)
		}
	}

	for _, bad := range []string{
		"机器级配置或 Agent 二进制不存在，跳过 purge",
		"$dir in @($InstallDir, $StateDir, (Join-Path $env:USERPROFILE '.axivow'))",
	} {
		if strings.Contains(uninstallScriptPS1, bad) {
			t.Errorf("uninstallScriptPS1 不应包含 %q", bad)
		}
	}

	// 脚本经 irm | iex 执行，exit 会直接关掉用户的 PowerShell 会话。
	if strings.Contains(uninstallScriptPS1, "exit 1") || strings.Contains(uninstallScriptPS1, "exit 0") {
		t.Errorf("uninstallScriptPS1 不应调用 exit")
	}
}

// Runs only the generated launcher against synthetic binaries in a temp dir.
func TestUnixLauncherRestoresUnreadyCandidate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix executable scripts")
	}
	sh, _ := renderInstallScripts()
	_, tail, ok := strings.Cut(sh, "<<'STARTUP'\n")
	if !ok {
		t.Fatal("startup launcher missing")
	}
	launcher, _, ok := strings.Cut(tail, "\nSTARTUP\n")
	if !ok {
		t.Fatal("startup launcher terminator missing")
	}
	target := filepath.Join(t.TempDir(), "agent")
	for path, data := range map[string]string{
		target: "#!/bin/sh\nexit 1\n", target + ".previous": "#!/bin/sh\nprintf restored\n",
		target + ".pending": "candidate marker\n",
	} {
		if err := os.WriteFile(path, []byte(data), 0755); err != nil {
			t.Fatal(err)
		}
	}
	run := func() ([]byte, error) { return exec.Command("sh", "-c", launcher, "launcher", target).CombinedOutput() }
	if _, err := run(); err == nil {
		t.Fatal("candidate was expected to fail")
	}
	if out, err := run(); err != nil || !strings.Contains(string(out), "restored") {
		t.Fatalf("second launch did not restore previous binary: %s (%v)", out, err)
	}
	if _, err := os.Stat(target + ".rolled-back"); err != nil {
		t.Fatal(err)
	}
}
