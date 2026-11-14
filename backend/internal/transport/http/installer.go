package httptransport

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"github.com/UzJu/Axivow/backend/internal/inventory"
)

// installerVersion is used when no release is available to pin.
const installerVersionFallback = "latest"

// publicBase builds the externally reachable base URL from the request so the
// installer targets the same deployment the operator is using.
func publicBase(r *http.Request) string {
	scheme := "https"
	if r.TLS == nil {
		if proto := r.Header.Get("X-Forwarded-Proto"); proto != "" {
			scheme = proto
		} else {
			scheme = "http"
		}
	}
	return scheme + "://" + r.Host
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
// The script downloads the release artifact and verifies its SHA-256 only;
// release signing is not implemented yet, so production deployments must add
// signature verification. The enrollment code is read once from the terminal
// and never via URL/env. The per-Agent Bearer token issued during enrollment
// is stored by the Agent itself in its identity directory (0600) and never
// echoed back to the console or the script output.
func (s *server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	base, agentBase, grpcAddr := s.installerEndpoints(r)
	_, _ = fmt.Fprintf(w, installScript, base, s.latestReleaseVersion(r), agentBase, grpcAddr, s.releasePublicKeyPEM(), s.installerGRPCTLSmode(agentBase, grpcAddr))
}

func (s *server) handleInstallScriptPS1(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	base, agentBase, grpcAddr := s.installerEndpoints(r)
	_, _ = fmt.Fprintf(w, installScriptPS1, base, s.latestReleaseVersion(r), agentBase, grpcAddr, s.releasePublicKeyPEM(), s.installerGRPCTLSmode(agentBase, grpcAddr))
}

// releasePublicKeyPEM returns the pinned artifact-signing public key, or an
// empty string when the deployment only relies on SHA-256.
func (s *server) releasePublicKeyPEM() string {
	if s.agentReleasesPublicKeyPath == "" {
		return ""
	}
	data, err := os.ReadFile(s.agentReleasesPublicKeyPath)
	if err != nil {
		s.logger.Warn("读取发布签名公钥失败，安装脚本将只校验 SHA-256", "error", err)
		return ""
	}
	return strings.TrimSpace(string(data))
}

// installerEndpoints derives the public base, the Agent HTTP base and the
// gRPC address from the request host and configured gRPC port. The Agent HTTP
// API is served same-origin with the management API, so the Agent base is the
// public base itself (Options.InstallerAgentPort is no longer needed).
func (s *server) installerEndpoints(r *http.Request) (base, agentBase, grpcAddr string) {
	base = publicBase(r)
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	} else {
		// 无端口（含裸 IPv6 字面量）时 r.Host 不带端口；去掉 IPv6 方括号，
		// 交给 net.JoinHostPort 重新规范化为 [v6]:port。
		host = strings.Trim(host, "[]")
	}
	agentBase = base
	grpcAddr = net.JoinHostPort(host, strconv.Itoa(s.installerGRPCPort))
	return base, agentBase, grpcAddr
}

// installerGRPCTLSmode reports which gRPC TLS block the install script must
// write: "loopback" (omit), "tls" (backend serves TLS), or "insecure"
// (explicit allow_insecure opt-in with an Error-level warning). It follows the
// backend's actual grpc_tls.enabled so a plaintext gRPC listener never gets a
// TLS-only Agent config that could never connect.
func (s *server) installerGRPCTLSmode(agentBase, grpcAddr string) string {
	host, _, err := net.SplitHostPort(grpcAddr)
	if err != nil {
		return "tls" // 地址异常时保守要求 TLS；Agent 侧会自行校验地址。
	}
	if installerLoopbackHost(host) {
		return "loopback"
	}
	if !s.installerGRPCTLS || strings.HasPrefix(agentBase, "http://") {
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

// latestReleaseVersion returns the highest published version, or a fallback.
func (s *server) latestReleaseVersion(r *http.Request) string {
	releases, err := inventory.LoadReleaseIndex(s.agentReleasesDir)
	if err != nil || len(releases) == 0 {
		return installerVersionFallback
	}
	best := releases[0]
	for _, rel := range releases[1:] {
		if compareSemver(rel.Version, best.Version) > 0 {
			best = rel
		}
	}
	return best.Version
}

func compareSemver(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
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
