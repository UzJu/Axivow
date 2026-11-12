package config

import (
	"strings"
	"testing"
	"time"
)

func baseGatewayTestConfig() Config {
	var c Config
	c.HTTPAddr = "127.0.0.1:8000"
	c.GRPCAddr = "127.0.0.1:9443"
	c.Database = Database{Host: "localhost", Port: 5432, Name: "axivow", User: "axivow", PasswordFile: "secret", SSLMode: "disable"}
	c.Session = Session{IdleTimeout: Duration(time.Hour), AbsoluteTimeout: Duration(2 * time.Hour)}
	c.Auth = Auth{LoginMaxFailures: 5, LoginFailureWindow: Duration(10 * time.Minute), LoginLockDuration: Duration(15 * time.Minute)}
	c.Enrollment = Enrollment{TokenTTL: Duration(time.Hour)}
	c.Assets = Assets{SkillUploadMaxBytes: 1024}
	c.applyDefaults()
	return c
}

func TestGatewayTraceContentRetentionDefault(t *testing.T) {
	c := baseGatewayTestConfig()
	if c.Gateway.TraceContentRetentionDays != 7 {
		t.Fatalf("默认保留期 = %d，期望 7", c.Gateway.TraceContentRetentionDays)
	}
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestGatewayTraceContentRetentionRange(t *testing.T) {
	for _, days := range []int{-1, 366} {
		c := baseGatewayTestConfig()
		c.Gateway.TraceContentRetentionDays = days
		err := c.validate("backend.yaml")
		if err == nil || !strings.Contains(err.Error(), "gateway.trace_content_retention_days") {
			t.Fatalf("保留期 %d 应被拒绝: %v", days, err)
		}
	}
	c := baseGatewayTestConfig()
	c.Gateway.TraceContentRetentionDays = 365
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("365 天应通过: %v", err)
	}
}

func TestGatewayRetentionDefaults(t *testing.T) {
	c := baseGatewayTestConfig()
	if c.Gateway.RequestLogRetentionDays != 7 {
		t.Fatalf("请求记录默认保留期 = %d，期望 7", c.Gateway.RequestLogRetentionDays)
	}
	if c.Gateway.AuditRetentionDays != 90 {
		t.Fatalf("审计默认保留期 = %d，期望 90", c.Gateway.AuditRetentionDays)
	}
	if c.Gateway.TraceRetentionDays != 90 {
		t.Fatalf("trace 默认保留期 = %d，期望 90", c.Gateway.TraceRetentionDays)
	}
	if err := c.validate("backend.yaml"); err != nil {
		t.Fatalf("默认配置应通过校验: %v", err)
	}
}

func TestGatewayRetentionRanges(t *testing.T) {
	cases := []struct {
		name  string
		set   func(*Config, int)
		bad   []int
		good  int
		field string
	}{
		{"request_log", func(c *Config, v int) { c.Gateway.RequestLogRetentionDays = v }, []int{-1, 366}, 365, "gateway.request_log_retention_days"},
		{"audit", func(c *Config, v int) { c.Gateway.AuditRetentionDays = v }, []int{-1, 3651}, 3650, "gateway.audit_retention_days"},
		{"trace", func(c *Config, v int) { c.Gateway.TraceRetentionDays = v }, []int{-1, 3651}, 3650, "gateway.trace_retention_days"},
	}
	for _, tc := range cases {
		for _, days := range tc.bad {
			c := baseGatewayTestConfig()
			tc.set(&c, days)
			err := c.validate("backend.yaml")
			if err == nil || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("%s 保留期 %d 应被拒绝: %v", tc.name, days, err)
			}
		}
		c := baseGatewayTestConfig()
		tc.set(&c, tc.good)
		if err := c.validate("backend.yaml"); err != nil {
			t.Fatalf("%s 保留期 %d 应通过: %v", tc.name, tc.good, err)
		}
	}
}
