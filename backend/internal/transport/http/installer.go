package httptransport

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
)

// maxPublicHostLen bounds r.Host before it is interpolated into a script that
// runs as root on the endpoint.
const maxPublicHostLen = 255

// errInvalidPublicHost is returned when the request host or forwarded scheme
// could be used to inject text into the generated installer script.
var errInvalidPublicHost = errors.New("invalid installer host or scheme")

// publicBase builds the externally reachable base URL from the request so the
// installer targets the same deployment the operator is using. The scheme and
// host are validated against a strict allow-list because both are embedded in
// scripts that the endpoint executes as root.
func publicBase(r *http.Request) (string, error) {
	scheme := "https"
	if r.TLS == nil {
		if proto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); proto != "" {
			scheme = strings.ToLower(proto)
		} else {
			scheme = "http"
		}
	}
	if scheme != "http" && scheme != "https" {
		return "", errInvalidPublicHost
	}
	if !validPublicHost(r.Host) {
		return "", errInvalidPublicHost
	}
	return scheme + "://" + r.Host, nil
}

// validPublicHost accepts only DNS names, IPv4 literals and bracketed IPv6
// literals with an optional numeric port. Quotes, whitespace, slashes, shell
// metacharacters and anything outside [A-Za-z0-9._\-\[\]:] are rejected.
func validPublicHost(host string) bool {
	if host == "" || len(host) > maxPublicHostLen {
		return false
	}
	for i := 0; i < len(host); i++ {
		c := host[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case c == '.', c == '-', c == '_', c == '[', c == ']', c == ':':
		default:
			return false
		}
	}
	return true
}

// escapeShSingleQuoted makes a value safe inside a POSIX shell single-quoted
// string: a literal quote becomes '\” (close quote, escaped quote, reopen).
func escapeShSingleQuoted(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}

// escapePS1SingleQuoted makes a value safe inside a PowerShell single-quoted
// string, where a literal quote is doubled.
func escapePS1SingleQuoted(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// handleInstallScript serves a one-command installer for macOS/Linux:
//
//	curl -fsSL https://<host>/api/v1/install/agent.sh | sudo sh
//
// The script follows the "machine-level service + user-level integration"
// boundary: the machine service holds the device identity, writes the shared
// policy cache and aggregates per-user event spools; the Claude Code hook is
// installed for the real user who invoked sudo (resolved via SUDO_USER, never
// the root $HOME) with a user-level config that only reads the shared cache
// and appends to that user's spool. The problem is never installed for root.
//
// The script always verifies the artifact SHA-256. When the deployment has a
// pinned release public key it additionally verifies the detached signature;
// without a key it stays on the default SHA-256-only path and the script says
// so explicitly. The enrollment code is read once from the terminal and never
// via URL, argv or env. The per-Agent Bearer token issued during enrollment
// is stored by the Agent itself in its identity directory (0600) and never
// echoed back to the console or the script output.
func (s *server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	base, agentBase, grpcAddr, err := s.installerEndpoints(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_host", "无效的 Host 或 X-Forwarded-Proto 请求头")
		return
	}
	publicKey, err := s.releasePublicKeyPEM()
	if err != nil {
		s.logger.Error("读取发布签名公钥失败，拒绝下发安装脚本", "error", err)
		writeError(w, r, http.StatusInternalServerError, "release_key_unreadable", "发布签名公钥不可读，拒绝下发安装脚本")
		return
	}
	_, _ = fmt.Fprintf(w, installScript,
		escapeShSingleQuoted(base),
		escapeShSingleQuoted(agentBase),
		escapeShSingleQuoted(grpcAddr),
		escapeShSingleQuoted(publicKey),
		escapeShSingleQuoted(s.installerGRPCTLSmode(agentBase, grpcAddr)))
}

func (s *server) handleInstallScriptPS1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	base, agentBase, grpcAddr, err := s.installerEndpoints(r)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid_host", "无效的 Host 或 X-Forwarded-Proto 请求头")
		return
	}
	publicKey, err := s.releasePublicKeyPEM()
	if err != nil {
		s.logger.Error("读取发布签名公钥失败，拒绝下发安装脚本", "error", err)
		writeError(w, r, http.StatusInternalServerError, "release_key_unreadable", "发布签名公钥不可读，拒绝下发安装脚本")
		return
	}
	// Windows PowerShell 5.1 对无 BOM 的 .ps1 按系统 ANSI 代码页解码，保存为文件
	// 再执行时中文提示会乱码并导致解析失败。默认响应必须保持无 BOM：irm | iex 会把
	// BOM 原样交给 Invoke-Expression，5.1 会把它并入首个命令名而报错。
	// 显式 ?download=1 供"保存到本地后执行"，此时前置 UTF-8 BOM。
	if r.URL.Query().Get("download") == "1" {
		_, _ = w.Write([]byte("\uFEFF"))
	}
	// PowerShell 单引号字符串不能跨行，PEM 以 base64 单行注入，脚本内解码。
	_, _ = fmt.Fprintf(w, installScriptPS1,
		escapePS1SingleQuoted(base),
		escapePS1SingleQuoted(agentBase),
		escapePS1SingleQuoted(grpcAddr),
		escapePS1SingleQuoted(base64.StdEncoding.EncodeToString([]byte(publicKey))),
		escapePS1SingleQuoted(s.installerGRPCTLSmode(agentBase, grpcAddr)))
}

// releasePublicKeyPEM returns the pinned artifact-signing public key. An
// unreadable configured key is an error: silently falling back to SHA-256-only
// would turn a misconfigured deployment into an unsigned install path.
func (s *server) releasePublicKeyPEM() (string, error) {
	if s.agentReleasesPublicKeyPath == "" {
		return "", nil
	}
	data, err := os.ReadFile(s.agentReleasesPublicKeyPath)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// installerEndpoints derives the public base, the Agent HTTP base and the
// gRPC address from the request host and configured gRPC port. The Agent HTTP
// API is served same-origin with the management API, so the Agent base is the
// public base itself (Options.InstallerAgentPort is no longer needed).
func (s *server) installerEndpoints(r *http.Request) (base, agentBase, grpcAddr string, err error) {
	base, err = publicBase(r)
	if err != nil {
		return "", "", "", err
	}
	host := r.Host
	if h, _, splitErr := net.SplitHostPort(host); splitErr == nil {
		host = h
	} else {
		// 无端口（含裸 IPv6 字面量）时 r.Host 不带端口；去掉 IPv6 方括号，
		// 交给 net.JoinHostPort 重新规范化为 [v6]:port。
		host = strings.Trim(host, "[]")
	}
	agentBase = base
	grpcAddr = net.JoinHostPort(host, strconv.Itoa(s.installerGRPCPort))
	return base, agentBase, grpcAddr, nil
}

// installerGRPCTLSmode reports which gRPC TLS block the install script must
// write: "loopback" (omit), "tls" (backend serves TLS), or "insecure"
// (explicit allow_insecure opt-in with an Error-level warning). It follows the
// backend's actual grpc_tls.enabled so a plaintext gRPC listener never gets a
// TLS-only Agent config that could never connect. The console HTTP scheme is
// independent: a plaintext console only affects enrollment transport and must
// not downgrade a TLS-protected gRPC control stream.
func (s *server) installerGRPCTLSmode(_ string, grpcAddr string) string {
	host, _, err := net.SplitHostPort(grpcAddr)
	if err != nil {
		return "tls" // 地址异常时保守要求 TLS；Agent 侧会自行校验地址。
	}
	if installerLoopbackHost(host) {
		return "loopback"
	}
	if !s.installerGRPCTLS {
		return "insecure"
	}
	return "tls"
}

func installerLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// compareSemver compares dotted numeric versions. Leading "v"/"V" prefixes and
// surrounding whitespace are ignored so release indexes with mixed prefixes
// sort consistently with the installer and rollout version checks.
func compareSemver(a, b string) int {
	normalize := func(v string) string {
		v = strings.TrimSpace(v)
		return strings.TrimPrefix(strings.TrimPrefix(v, "v"), "V")
	}
	as := strings.Split(normalize(a), ".")
	bs := strings.Split(normalize(b), ".")
	for i := 0; i < len(as) || i < len(bs); i++ {
		var x, y int
		if i < len(as) {
			fmt.Sscanf(as[i], "%d", &x)
		}
		if i < len(bs) {
			fmt.Sscanf(bs[i], "%d", &y)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
