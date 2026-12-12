package config

import (
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"time"
)

func (c Config) validate(path string) error {
	if c.HTTPAddr == "" {
		return fmt.Errorf("配置文件 %q 缺少必填项 http_addr", path)
	}
	_, port, err := net.SplitHostPort(c.HTTPAddr)
	if err != nil {
		return fmt.Errorf("配置文件 %q 的 http_addr 格式无效: %w", path, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("配置文件 %q 的 http_addr 端口必须在 1 到 65535 之间", path)
	}

	if c.Database.Host == "" || c.Database.Name == "" || c.Database.User == "" {
		return fmt.Errorf("配置文件 %q 的 database 缺少 host/name/user 必填项", path)
	}
	if c.Database.Port < 1 || c.Database.Port > 65535 {
		return fmt.Errorf("配置文件 %q 的 database.port 必须在 1 到 65535 之间", path)
	}
	if c.Database.PasswordFile == "" {
		return fmt.Errorf("配置文件 %q 的 database.password_file 为必填项", path)
	}
	if c.Database.SSLMode == "" {
		return fmt.Errorf("配置文件 %q 的 database.ssl_mode 为必填项", path)
	}

	if c.Session.IdleTimeout.D() <= 0 || c.Session.AbsoluteTimeout.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 session 时长必须为正数", path)
	}
	if c.Session.AbsoluteTimeout.D() < c.Session.IdleTimeout.D() {
		return fmt.Errorf("配置文件 %q 的 session.absolute_timeout 不能小于 idle_timeout", path)
	}

	if c.Auth.LoginMaxFailures <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth.login_max_failures 必须为正数", path)
	}
	if c.Auth.LoginFailureWindow.D() <= 0 || c.Auth.LoginLockDuration.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 auth 时长必须为正数", path)
	}
	if c.Enrollment.TokenTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 enrollment.token_ttl 必须为正数", path)
	}
	if c.Enrollment.TokenTTL.D() > 24*time.Hour {
		return fmt.Errorf("配置文件 %q 的 enrollment.token_ttl 不能超过 24h", path)
	}
	if c.Assets.SkillUploadMaxBytes <= 0 {
		return fmt.Errorf("配置文件 %q 的 assets.skill_upload_max_bytes 必须为正数", path)
	}
	if c.Agent.OfflineAfterSeconds < minAgentOfflineAfterSeconds || c.Agent.OfflineAfterSeconds > maxAgentOfflineAfterSeconds {
		return fmt.Errorf("配置文件 %q 的 agent.offline_after_seconds 必须在 %d 到 %d 之间",
			path, minAgentOfflineAfterSeconds, maxAgentOfflineAfterSeconds)
	}
	if c.Agent.SweepSeconds <= 0 || c.Agent.SweepSeconds > maxAgentSweepSeconds {
		return fmt.Errorf("配置文件 %q 的 agent.sweep_seconds 必须在 1 到 %d 之间", path, maxAgentSweepSeconds)
	}
	if c.Agent.CommandTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 agent.command_ttl 必须为正数", path)
	}
	if c.Agent.UpgradeOfferTTL.D() <= 0 {
		return fmt.Errorf("配置文件 %q 的 agent.upgrade_offer_ttl 必须为正数", path)
	}
	if err := validateHostPort(c.GRPCAddr, "grpc_addr", path); err != nil {
		return err
	}
	if c.HTTPAddr == c.GRPCAddr {
		return fmt.Errorf("配置文件 %q 的 http_addr/grpc_addr 不能重复", path)
	}
	if c.TLS.Enabled && (c.TLS.CertFile == "" || c.TLS.KeyFile == "") {
		return fmt.Errorf("配置文件 %q 启用 tls 时必须提供 cert_file/key_file", path)
	}
	if c.GRPCTLS.Enabled && (c.GRPCTLS.CertFile == "" || c.GRPCTLS.KeyFile == "") {
		return fmt.Errorf("配置文件 %q 启用 grpc_tls 时必须提供 cert_file/key_file", path)
	}
	if c.Gateway.TraceContentRetentionDays < minGatewayTraceContentRetentionDays ||
		c.Gateway.TraceContentRetentionDays > maxGatewayTraceContentRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.trace_content_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayTraceContentRetentionDays, maxGatewayTraceContentRetentionDays)
	}
	if c.Gateway.RequestLogRetentionDays < minGatewayRequestLogRetentionDays ||
		c.Gateway.RequestLogRetentionDays > maxGatewayRequestLogRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.request_log_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayRequestLogRetentionDays, maxGatewayRequestLogRetentionDays)
	}
	if c.Gateway.AuditRetentionDays < minGatewayAuditRetentionDays ||
		c.Gateway.AuditRetentionDays > maxGatewayAuditRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.audit_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayAuditRetentionDays, maxGatewayAuditRetentionDays)
	}
	if c.Gateway.TraceRetentionDays < minGatewayTraceRetentionDays ||
		c.Gateway.TraceRetentionDays > maxGatewayTraceRetentionDays {
		return fmt.Errorf("配置文件 %q 的 gateway.trace_retention_days 必须在 %d 到 %d 之间",
			path, minGatewayTraceRetentionDays, maxGatewayTraceRetentionDays)
	}
	if c.Audit.ExportDir != "" && !filepath.IsAbs(c.Audit.ExportDir) {
		return fmt.Errorf("配置文件 %q 的 audit.export_dir 必须是绝对路径", path)
	}
	if c.Audit.RetentionDays < 0 || c.Audit.RetentionDays > maxAuditRetentionDays {
		return fmt.Errorf("配置文件 %q 的 audit.retention_days 必须在 0 到 %d 之间（0 表示不清理）",
			path, maxAuditRetentionDays)
	}
	if c.RuntimeJudgment.Enabled {
		switch c.RuntimeJudgment.DataPolicy {
		case "metadata_only", "redacted_excerpt", "local_only":
		default:
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.data_policy 必须是 metadata_only、redacted_excerpt 或 local_only", path)
		}
		if c.RuntimeJudgment.MaxEvents < 1 || c.RuntimeJudgment.MaxEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.max_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.MaxInputTokens < 0 || c.RuntimeJudgment.MaxInputTokens > 1048576 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.max_input_tokens 必须在 0 到 1048576 之间（0 表示按模型上下文自动）", path)
		}
		if c.RuntimeJudgment.IntervalSeconds < 1 || c.RuntimeJudgment.IntervalSeconds > 3600 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.interval_seconds 必须在 1 到 3600 之间", path)
		}
	}
	if c.RuntimeJudgment.SessionMemory.Enabled {
		if !c.RuntimeJudgment.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.enabled 需要 runtime_judgment.enabled=true", path)
		}
		if c.RuntimeJudgment.SessionMemory.RecentWindowEvents < 1 || c.RuntimeJudgment.SessionMemory.RecentWindowEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.recent_window_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.RelevanceLimit < 1 || c.RuntimeJudgment.SessionMemory.RelevanceLimit > 100 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.relevance_limit 必须在 1 到 100 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.MaxInputTokens < 1000 || c.RuntimeJudgment.SessionMemory.MaxInputTokens > 32000 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.max_input_tokens 必须在 1000 到 32000 之间", path)
		}
	}
	if c.RuntimeJudgment.SessionMemory.Summary.Enabled {
		if !c.RuntimeJudgment.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.enabled 需要 runtime_judgment.enabled=true", path)
		}
		if !c.RuntimeJudgment.SessionMemory.Enabled {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.enabled 需要 runtime_judgment.session_memory.enabled=true", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents < 1 || c.RuntimeJudgment.SessionMemory.Summary.SegmentEvents > 200 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.segment_events 必须在 1 到 200 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes < 4096 || c.RuntimeJudgment.SessionMemory.Summary.SegmentBytes > 262144 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.segment_bytes 必须在 4096 到 262144 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession < 1 || c.RuntimeJudgment.SessionMemory.Summary.MaxCallsPerSession > 500 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.max_calls_per_session 必须在 1 到 500 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens < 1000 || c.RuntimeJudgment.SessionMemory.Summary.MaxInputTokens > 32000 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.max_input_tokens 必须在 1000 到 32000 之间", path)
		}
		if c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds < 60 || c.RuntimeJudgment.SessionMemory.Summary.IdleTimeoutSeconds > 86400 {
			return fmt.Errorf("配置文件 %q 的 runtime_judgment.session_memory.summary.idle_timeout_seconds 必须在 60 到 86400 之间", path)
		}
	}
	if err := c.validateAssessmentAuto(); err != nil {
		return fmt.Errorf("配置文件 %q: %w", path, err)
	}
	if err := c.validateAgentRollout(); err != nil {
		return fmt.Errorf("配置文件 %q: %w", path, err)
	}
	return nil
}

func validateHostPort(addr, field, path string) error {
	if addr == "" {
		return fmt.Errorf("配置文件 %q 缺少必填项 %s", path, field)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil || host == "" {
		return fmt.Errorf("配置文件 %q 的 %s 格式无效: %v", path, field, err)
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return fmt.Errorf("配置文件 %q 的 %s 端口必须在 1 到 65535 之间", path, field)
	}
	return nil
}
