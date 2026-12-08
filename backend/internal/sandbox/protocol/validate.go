package protocol

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

func ValidateCreate(req CreateSandboxRequest) error {
	if req.OrganizationID == "" {
		return errors.New("organization_id 必填")
	}
	switch req.Type {
	case SandboxTask, SandboxSession, SandboxPersistent:
	default:
		return fmt.Errorf("type 必须是 task/session/persistent，实际 %q", req.Type)
	}
	if err := ValidateRuntime(req.Type, req.Runtime); err != nil {
		return err
	}
	if req.ImageRef == "" || strings.Contains(req.ImageRef, ":latest") {
		return errors.New("image_ref 必填且禁止 latest")
	}
	if !strings.HasPrefix(req.ImageDigest, "sha256:") || len(req.ImageDigest) != 71 {
		return errors.New("image_digest 必须是 sha256:<64 hex>")
	}
	if req.Resources.CPUMilli < 100 || req.Resources.CPUMilli > 32000 {
		return errors.New("cpu_milli 必须在 100 到 32000 之间")
	}
	if req.Resources.MemoryMB < 128 || req.Resources.MemoryMB > 32768 {
		return errors.New("memory_mb 必须在 128 到 32768 之间")
	}
	if req.Resources.PIDs < 16 || req.Resources.PIDs > 4096 {
		return errors.New("pids 必须在 16 到 4096 之间")
	}
	if req.Resources.TimeoutSeconds < 10 || req.Resources.TimeoutSeconds > 3600 {
		return errors.New("timeout_seconds 必须在 10 到 3600 之间")
	}
	if req.TTLSeconds < 0 || req.TTLSeconds > 86400 {
		return errors.New("ttl_seconds 必须在 0 到 86400 之间")
	}
	if req.Type == SandboxPersistent && req.TTLSeconds != 0 {
		return errors.New("persistent 不接受 ttl_seconds")
	}
	if req.Type != SandboxTask {
		if req.Owner.UserID == "" && req.Owner.AgentID == "" && req.Owner.SessionID == "" {
			return errors.New("session/persistent 必须指定 owner")
		}
	}
	if req.WorkspaceMB < 0 || req.WorkspaceMB > 102400 {
		return errors.New("workspace_mb 必须在 0 到 102400 之间")
	}
	if len(req.Labels) > 20 {
		return errors.New("labels 最多 20 个")
	}
	if len(req.NetworkPolicy) > 128 {
		return errors.New("network_policy_id 最多 128 字符")
	}
	for k, v := range req.Labels {
		if k == "" || len(k) > 64 || len(v) > 256 {
			return fmt.Errorf("label %q 的 key 必须为 1–64 字符、value 不超过 256 字符", k)
		}
	}
	return nil
}

// ValidateRuntime defaults to runc (ordinary Docker). kata is opt-in and must
// be advertised by the selected Worker.
func ValidateRuntime(t SandboxType, runtime string) error {
	if runtime == "" {
		return nil
	}
	switch runtime {
	case "runc", "kata":
		return nil
	default:
		return fmt.Errorf("runtime 必须是 runc 或 kata，实际 %q", runtime)
	}
}

func ValidateExec(req ExecRequest) error {
	if len(req.Argv) == 0 || len(req.Argv) > 64 {
		return errors.New("argv 必须包含 1 到 64 个元素")
	}
	for _, a := range req.Argv {
		if a == "" || len(a) > 4096 {
			return errors.New("argv 元素不得为空且长度不得超过 4096")
		}
	}
	if req.TimeoutSeconds < 1 || req.TimeoutSeconds > 3600 {
		return errors.New("timeout_seconds 必须在 1 到 3600 之间")
	}
	if req.Cwd != "" {
		clean := path.Clean(req.Cwd)
		if clean != "/workspace" && !strings.HasPrefix(clean, "/workspace/") {
			return errors.New("cwd 只允许位于 /workspace 下")
		}
	}
	return nil
}

func ValidateFilePath(p string) error {
	if p == "" || len(p) > 1024 || strings.ContainsRune(p, 0) {
		return errors.New("路径无效")
	}
	clean := path.Clean(p)
	if clean == "/workspace" || !strings.HasPrefix(clean, "/workspace/") {
		return errors.New("路径只允许位于 /workspace 下")
	}
	if strings.Contains(clean, "..") {
		return errors.New("路径不得包含 ..")
	}
	return nil
}

// ValidateEgressPolicy 限制出站策略为域名/IPv4 白名单，避免把 URL、
// 端口或通配符中间位置写进策略后产生无法解释的放行。
func ValidateEgressPolicy(p EgressPolicy) error {
	if strings.TrimSpace(p.Name) == "" || len(p.Name) > 100 {
		return errors.New("name 必须为 1–100 字符")
	}
	if len(p.Rules) == 0 || len(p.Rules) > 64 {
		return errors.New("rules 必须为 1–64 条")
	}
	for _, rule := range p.Rules {
		host := strings.ToLower(strings.TrimSpace(rule.Host))
		if host == "" || len(host) > 253 || strings.ContainsAny(host, "/\\@ \t\r\n:") {
			return fmt.Errorf("host %q 无效", rule.Host)
		}
		if strings.Contains(host, "*") && !strings.HasPrefix(host, "*.") {
			return fmt.Errorf("host %q 只允许前缀通配符 *.", rule.Host)
		}
		body := strings.TrimPrefix(host, "*.")
		if strings.Contains(body, "*") || strings.HasPrefix(body, ".") || strings.HasSuffix(body, ".") {
			return fmt.Errorf("host %q 无效", rule.Host)
		}
		if rule.Port < 0 || rule.Port > 65535 {
			return fmt.Errorf("host %q 的 port 必须在 0 到 65535 之间", rule.Host)
		}
		switch rule.Protocol {
		case "", "tcp", "udp", "any":
		default:
			return fmt.Errorf("host %q 的 protocol 必须是 tcp/udp/any", rule.Host)
		}
		switch rule.Action {
		case "", "allow":
		case "deny":
		default:
			return fmt.Errorf("host %q 的 action 必须是 allow 或 deny", rule.Host)
		}
	}
	return nil
}
