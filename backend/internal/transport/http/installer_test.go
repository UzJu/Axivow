package httptransport

import (
	"bytes"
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
	// 只校验常驻 axivow-agent.service；独立的 per-user repair 单元必须能写 /home，
	// 不能套用常驻服务的 ProtectHome=read-only 限制。
	start := strings.Index(sh, "Description=Axivow Endpoint Agent")
	if start < 0 {
		t.Fatal("缺少 axivow-agent.service 单元")
	}
	end := strings.Index(sh[start:], "\nUNIT\n")
	if end < 0 {
		t.Fatal("axivow-agent.service 单元未闭合")
	}
	unit := sh[start : start+end]
	required := []string{
		"StartLimitIntervalSec=300",
		"StartLimitBurst=10",
		"MemoryMax=1G",
		"ProtectHome=read-only",
		"PrivateTmp=true",
		"RuntimeDirectory=axivow",
		"RuntimeDirectoryMode=0755",
		// 可选/可能不存在的路径必须带 "-" 前缀，否则 systemd 以 226/NAMESPACE
		// 拒绝启动（Ubuntu 24.04 stock 无 /etc/systemd/resolved.conf.d，首次安装
		// 也通常没有 /etc/codex）。
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts -/etc/resolv.conf -/etc/systemd/resolved.conf.d -/etc/codex $INSTALL_DIR",
		"-/etc/resolv.conf",
		"-/etc/systemd/resolved.conf.d",
		"-/etc/codex",
	}
	for _, want := range required {
		if !strings.Contains(unit, want) {
			t.Errorf("systemd 单元缺少 %q", want)
		}
	}
	// 无前缀的可选路径会在路径不存在时触发 226，必须全部带 "-"。
	for _, bad := range []string{
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts /etc/resolv.conf",
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts /etc/resolv.conf /etc/systemd/resolved.conf.d",
		"ReadWritePaths=/var/lib/axivow /etc/axivow /etc/hosts -/etc/resolv.conf -/etc/systemd/resolved.conf.d /etc/codex",
	} {
		if strings.Contains(unit, bad) {
			t.Errorf("systemd 单元不应包含无 \"-\" 前缀的可选路径 %q", bad)
		}
	}
	if strings.Contains(unit, "ReadWritePaths=/home") || strings.Contains(unit, "ReadWritePaths=/ /") {
		t.Error("常驻 agent.service 的 ReadWritePaths 不得包含 /home 或根目录")
	}
	if strings.Contains(unit, "ProtectHome=false") {
		t.Error("常驻 agent.service 必须保持 ProtectHome=read-only")
	}
}

func TestInstallScriptRestartsService(t *testing.T) {
	sh, _ := renderInstallScripts()
	if !strings.Contains(sh, "systemctl restart axivow-agent.service") {
		t.Error("安装脚本必须使用 systemctl restart 让升级真正生效")
	}
	if strings.Contains(sh, "systemctl enable --now axivow-agent.service") {
		t.Error("安装脚本不应再使用 systemctl enable --now 启动主服务")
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

// TestInstallScriptLinuxUserRepairTimer 校验 Linux 独立的 per-user 修复 timer：
// 必须遍历 /home、按 if-due 限制频率，并且启用失败不能使安装失败。
func TestInstallScriptLinuxUserRepairTimer(t *testing.T) {
	sh, _ := renderInstallScripts()
	required := []string{
		"/etc/systemd/system/axivow-agent-users.service",
		"/etc/systemd/system/axivow-agent-users.timer",
		"Description=Axivow per-user integration repair",
		"Type=oneshot",
		"ExecStart=\"$INSTALL_DIR/axivow-agent\" install --all-users --if-due --config /etc/axivow/agent.yaml",
		"ProtectSystem=strict",
		"ProtectHome=false",
		"ReadWritePaths=/home /var/lib/axivow $INSTALL_DIR",
		"NoNewPrivileges=false",
		"OnBootSec=60",
		"OnUnitActiveSec=60",
		"AccuracySec=1s",
		"WantedBy=timers.target",
		"systemctl enable --now axivow-agent-users.timer",
	}
	for _, want := range required {
		if !strings.Contains(sh, want) {
			t.Errorf("Linux per-user 修复 timer 缺少 %q", want)
		}
	}
	// timer 的失败只告警，不能影响安装结果。
	if !strings.Contains(sh, "systemctl enable --now axivow-agent-users.timer ||") {
		t.Error("启用 axivow-agent-users.timer 失败应仅告警")
	}
	// 机器配置必须开启 all-users，否则周期任务不会覆盖新用户。
	if !strings.Contains(sh, "integrations:\n  install_all_users: true") {
		t.Error("新建机器配置必须包含 integrations.install_all_users: true")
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
		"production deployments should add release signature verification",
		"RELEASE_PUBLIC_KEY=",
		"file_signature",
		"openssl dgst -sha256 -verify",
		"Release artifact signature verification failed",
		// 注册码不经命令行参数传入，脚本只在终端隐藏回显读取。
		"Paste a one-time enrollment code",
		"identity_registered",
		"verify --config /etc/axivow/agent.yaml",
		".bak.",
		`printf '%s' "$CODE"`,
		// 旧单元进入 StartLimit failed 后 restart 会被拒绝，必须先 reset-failed。
		"systemctl reset-failed axivow-agent.service || true",
		// 系统托管 Codex hooks：systemd 必须允许写 /etc/codex（可能不存在），
		// 并在服务注册后执行 system-install。
		"-/etc/codex",
		"system-install --config /etc/axivow/agent.yaml",
		// 安装器对所有检测到的用户执行一次 all-users 集成，机器配置开启周期补齐。
		"install --all-users --config /etc/axivow/agent.yaml",
		"install --all-users --if-due --config /etc/axivow/agent.yaml",
		"integrations:\n  install_all_users: true",
		"All-users integration pass completed",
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
		// 注册码不得经命令行参数或环境变量传入。
		`CODE="${1`,
		"sh -s --",
		"AXIVOW_ENROLLMENT_CODE",
		// 已改为安装器与周期任务自动补齐，不能再提示用户自行运行 install。
		"Other users can enable their integrations after login",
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
		// 其他已存在用户由 Agent 的 all-users 通道生成配置并安装，机器配置开启周期补齐。
		"Other users",
		"install --all-users --config $ConfigPath",
		"All-users integration pass returned",
		"integrations:\n  install_all_users: true",
		// 签名能力如实表述。
		"SHA-256",
		"production deployments should add release signature verification",
		"$ReleasePublicKey",
		"file_signature",
		"openssl dgst -sha256 -verify",
		// 注册码只经 Read-Host 隐藏回显读取，不进入环境变量或命令行参数。
		"Read-Host 'Paste a one-time enrollment code",
		"verify --config $ConfigPath",
		".bak.",
		// 停服务/停 Helper 及后续步骤都在 try 中，finally 恢复原运行状态。
		"} finally {",
		"Failed to restore the AxivowAgent service",
		// 服务已存在时用 sc.exe config 更新，不因 New-Service 失败中断。
		"Get-Service -Name 'AxivowAgent'",
		"Start-Process -FilePath 'sc.exe'",
		"binPath= ",
		"start= auto",
		// 服务启动失败不中断安装，回退到开机计划任务并告警。
		"Service failed to start",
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
		"AXIVOW_ENROLLMENT_CODE",
		"$env:AXIVOW",
		// 已改为安装器与周期任务自动补齐，不能再提示其他用户自行运行 install。
		"Other users can enable their integrations after login",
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
		"Note: the gRPC control stream is not encrypted",
		"device tokens travel in plaintext",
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
		"Note: the gRPC control stream is not encrypted",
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
		// 控制台 HTTP 只影响注册传输；gRPC TLS 仍按后端实际配置启用，
		// 否则会生成一份永远连不上 TLS 监听端的 Agent 配置。
		{"plaintext HTTP with gRPC TLS", true, "http://console.example.test", "agent.example.test:9443", "tls"},
		{"plaintext HTTP without gRPC TLS", false, "http://console.example.test", "agent.example.test:9443", "insecure"},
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
		_, _, grpcAddr, err := s.installerEndpoints(r)
		if err != nil {
			t.Fatalf("installerEndpoints(Host=%q) 返回错误: %v", c.host, err)
		}
		if grpcAddr != c.want {
			t.Errorf("installerEndpoints(Host=%q) grpc_addr = %q，期望 %q", c.host, grpcAddr, c.want)
		}
	}
}

// TestInstallerRejectsInvalidHostOrProto ensures Host / X-Forwarded-Proto are
// never interpolated into a script before strict validation: a crafted value
// must return 400 and never produce a runnable script body.
func TestInstallerRejectsInvalidHostOrProto(t *testing.T) {
	cases := []struct{ name, host, proto string }{
		{"shell substitution in host", "evil$(id).example.test", ""},
		{"single quote in host", "evil';id;'.example.test", ""},
		{"newline in host", "evil.example.test\nid", ""},
		{"space in host", "evil example.test", ""},
		{"path separator in host", "evil.example.test/path", ""},
		{"empty host", "", ""},
		{"oversized host", strings.Repeat("a", maxPublicHostLen+1), ""},
		{"invalid scheme", "console.example.test", "javascript"},
		{"scheme injection", "console.example.test", "https';id;'"},
	}
	handlers := map[string]func(*server, http.ResponseWriter, *http.Request){
		"sh":  (*server).handleInstallScript,
		"ps1": (*server).handleInstallScriptPS1,
	}
	for _, c := range cases {
		for name, handle := range handlers {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				s := &server{}
				r := httptest.NewRequest(http.MethodGet, "/api/v1/install/agent."+name, nil)
				r.Host = c.host
				if c.proto != "" {
					r.Header.Set("X-Forwarded-Proto", c.proto)
				}
				rec := httptest.NewRecorder()
				handle(s, rec, r)
				if rec.Code != http.StatusBadRequest {
					t.Fatalf("非法 Host/proto 应返回 400，实际 %d: %s", rec.Code, rec.Body.String())
				}
				if body := rec.Body.String(); strings.Contains(body, "#!/bin/sh") ||
					strings.Contains(body, "$ErrorActionPreference") ||
					strings.Contains(body, "sudo") {
					t.Fatalf("非法 Host/proto 仍生成了脚本内容: %s", body)
				}
			})
		}
	}
}

// TestInstallScriptPS1BOM 保证默认响应无 BOM（irm | iex 在 PowerShell 5.1 下会把
// BOM 并入首个命令名而报错），而 ?download=1 保存版带 UTF-8 BOM，使 -File 执行
// 按 UTF-8 解码，避免系统 ANSI 代码页把中文提示解码成乱码导致解析失败。
func TestInstallScriptPS1BOM(t *testing.T) {
	s := &server{installerGRPCPort: 9443}
	get := func(url string) []byte {
		r := httptest.NewRequest(http.MethodGet, url, nil)
		r.Host = "console.example.test"
		rec := httptest.NewRecorder()
		s.handleInstallScriptPS1(rec, r)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s 应返回 200，实际 %d: %s", url, rec.Code, rec.Body.String())
		}
		return rec.Body.Bytes()
	}
	plain := get("/api/v1/install/agent.ps1")
	if bytes.HasPrefix(plain, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatal("默认响应不能带 BOM：irm | iex 会报错")
	}
	if !bytes.HasPrefix(plain, []byte("# Axivow Agent")) {
		t.Fatalf("默认响应应以脚本正文开头，实际前缀 %q", plain[:min(32, len(plain))])
	}
	download := get("/api/v1/install/agent.ps1?download=1")
	if !bytes.HasPrefix(download, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("download=1 响应必须以 UTF-8 BOM 开头，实际前缀 %x", download[:min(3, len(download))])
	}
	if !bytes.Contains(download, []byte("$ErrorActionPreference")) {
		t.Fatal("download=1 响应缺少脚本正文")
	}
}

// TestInstallerEscapesInjectedValues guards the defense-in-depth escaping used
// when a value is placed inside single-quoted sh / PowerShell strings.
func TestInstallerEscapesInjectedValues(t *testing.T) {
	if got, want := escapeShSingleQuoted(`a'b`), `a'\''b`; got != want {
		t.Fatalf("sh 单引号转义 = %q，期望 %q", got, want)
	}
	if got, want := escapePS1SingleQuoted(`a'b`), `a''b`; got != want {
		t.Fatalf("PowerShell 单引号转义 = %q，期望 %q", got, want)
	}
}

// TestInstallScriptVerifiesExistingIdentity covers the reinstall contract:
// a stored identity is verified first and only replaced after a rejected token.
func TestInstallScriptVerifiesExistingIdentity(t *testing.T) {
	sh, ps1 := renderInstallScripts()
	shRequired := []string{
		"identity_registered",
		"verify --config /etc/axivow/agent.yaml",
		"Token is valid; skipping enrollment (upgrade only)",
		".bak.",
		"prompt_enrollment_code",
		`stty "$stty_saved"`,
		"No enrollment code provided",
		"Re-enrollment failed; the previous identity directory was restored",
	}
	for _, want := range shRequired {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少 %q", want)
		}
	}
	// stty 恢复必须覆盖失败的 read（|| CODE=''）和 EXIT/INT trap。
	for _, want := range []string{"read -r CODE < /dev/tty || CODE=''", "trap 'stty \"$stty_saved\""} {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少 stty 恢复保护 %q", want)
		}
	}
	// 自动化安装必须使用受控注册码文件；不能从 `curl | sh` 的 stdin 读取，
	// 那会把脚本自身剩余内容当成注册码消费掉。
	for _, want := range []string{
		"( : < /dev/tty ) 2>/dev/null",
		"--enrollment-code-file",
		"0400 or 0600",
		"remove_enrollment_code_file",
	} {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少非交互输入保护 %q", want)
		}
	}
	ps1Required := []string{
		"verify --config $ConfigPath",
		"Token is valid; skipping enrollment (upgrade only)",
		".bak.",
		"Read-Host 'Paste a one-time enrollment code",
		// 自动化安装读取受控注册码文件；stdin 重定向仍保留为兼容路径。
		"Read-EnrollmentCode",
		"-EnrollmentCodeFile",
		"NonInteractive",
		"Remove-EnrollmentCodeFile",
		"[Console]::IsInputRedirected",
		"Re-enrollment failed; the previous identity directory was restored",
	}
	for _, want := range ps1Required {
		if !strings.Contains(ps1, want) {
			t.Errorf("installScriptPS1 缺少 %q", want)
		}
	}
}

// TestInstallScriptPS1TryFinallyRestoresService asserts that stopping the
// Helper/service and every later step live inside try/finally and that the
// finally block restores the prior running state.
func TestInstallScriptPS1TryFinallyRestoresService(t *testing.T) {
	_, ps1 := renderInstallScripts()
	tryIdx := strings.Index(ps1, "\ntry {")
	stopHelperIdx := strings.Index(ps1, "Stop-ScheduledTask -TaskName 'AxivowAgentHelper'")
	stopServiceIdx := strings.Index(ps1, "Stop-Service -Name 'AxivowAgent' -Force")
	finallyIdx := strings.Index(ps1, "} finally {")
	if tryIdx < 0 || stopHelperIdx < 0 || stopServiceIdx < 0 || finallyIdx < 0 {
		t.Fatalf("try/finally 结构缺失: try=%d stopHelper=%d stopService=%d finally=%d",
			tryIdx, stopHelperIdx, stopServiceIdx, finallyIdx)
	}
	// Start-Service 在 try 内也会出现（正常启动），恢复动作必须出现在 finally 之后。
	restoreServiceIdx := strings.Index(ps1[finallyIdx:], "Start-Service -Name 'AxivowAgent' -ErrorAction Stop")
	if restoreServiceIdx < 0 {
		t.Error("finally 中缺少恢复 Start-Service")
	}
	if !(tryIdx < stopHelperIdx && stopHelperIdx < finallyIdx) {
		t.Error("Stop-ScheduledTask(AxivowAgentHelper) 必须位于 try 内（try 之前停止无法恢复）")
	}
	if !(tryIdx < stopServiceIdx && stopServiceIdx < finallyIdx) {
		t.Error("Stop-Service 必须位于 try 内")
	}
	// enroll 与 sc.exe config 失败同样要经过 finally 恢复。
	for _, step := range []string{"enroll --config $ConfigPath", "Start-Process -FilePath 'sc.exe'"} {
		idx := strings.Index(ps1, step)
		if idx < 0 || idx > finallyIdx {
			t.Errorf("%q 必须位于 try 内，以便失败时经过 finally", step)
		}
	}
}

// TestInstallScriptServiceFailureIsFatal guards the observable-failure
// contract: a service that never registered/active must not end as success.
func TestInstallScriptServiceFailureIsFatal(t *testing.T) {
	sh, ps1 := renderInstallScripts()
	for _, want := range []string{"service_ok=0", "Installation incomplete", "exit 1"} {
		if !strings.Contains(sh, want) {
			t.Errorf("installScript 缺少失败出口 %q", want)
		}
	}
	for _, want := range []string{"Installation incomplete: the AxivowAgent service is not running", "throw"} {
		if !strings.Contains(ps1, want) {
			t.Errorf("installScriptPS1 缺少失败出口 %q", want)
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
		// purge 是权威卸载入口，按所有用户 home 枚举；不再只清理当前用户。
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
		// 只覆盖当前用户的 uninstall 段已移除，统一交给 purge 枚举所有 home。
		"uninstall --config $UserConfig",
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

func TestInstallScriptsSupportReEnroll(t *testing.T) {
	sh, ps1 := renderInstallScripts()
	if !strings.Contains(sh, "--re-enroll") {
		t.Fatal("agent.sh 缺少 --re-enroll")
	}
	if !strings.Contains(sh, `[ "$RE_ENROLL" = 1 ]`) {
		t.Fatal("agent.sh 未在已注册分支使用 RE_ENROLL")
	}
	if !strings.Contains(ps1, "ReEnroll") {
		t.Fatal("agent.ps1 缺少 -ReEnroll")
	}
}
