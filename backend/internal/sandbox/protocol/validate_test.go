package protocol

import (
	"strings"
	"testing"
)

func validCreate() CreateSandboxRequest {
	return CreateSandboxRequest{
		OrganizationID: "org-1",
		Type:           SandboxTask,
		ImageRef:       "registry.example/axivow/sandbox-eval",
		ImageDigest:    "sha256:" + strings.Repeat("a", 64),
		Resources:      ResourceSpec{Profile: "small", CPUMilli: 1000, MemoryMB: 512, PIDs: 128, TimeoutSeconds: 300},
		TTLSeconds:     900,
	}
}

func TestValidateCreateDefaultsToRunc(t *testing.T) {
	if err := ValidateCreate(validCreate()); err != nil {
		t.Fatalf("有效请求被拒绝: %v", err)
	}
	if got := validCreate().EffectiveRuntime(); got != "runc" {
		t.Fatalf("默认 runtime 必须是 runc，实际 %q", got)
	}
	cases := []struct {
		name   string
		mutate func(*CreateSandboxRequest)
		want   string
	}{
		{"missing org", func(r *CreateSandboxRequest) { r.OrganizationID = "" }, "organization_id"},
		{"bad type", func(r *CreateSandboxRequest) { r.Type = "pod" }, "type"},
		{"bad digest", func(r *CreateSandboxRequest) { r.ImageDigest = "sha256:short" }, "image_digest"},
		{"bad image ref", func(r *CreateSandboxRequest) { r.ImageRef = "registry/x:latest" }, "image_ref"},
		{"cpu over limit", func(r *CreateSandboxRequest) { r.Resources.CPUMilli = 32001 }, "cpu_milli"},
		{"unknown runtime", func(r *CreateSandboxRequest) { r.Runtime = "gvisor" }, "runtime"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := validCreate()
			tc.mutate(&req)
			if err := ValidateCreate(req); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误应包含 %q，实际 %v", tc.want, err)
			}
		})
	}
}

func TestValidateRuntimeSelection(t *testing.T) {
	task := validCreate()
	task.Runtime = "runc"
	if err := ValidateCreate(task); err != nil {
		t.Fatalf("task 默认 runc 应允许: %v", err)
	}
	session := validCreate()
	session.Type = SandboxSession
	session.Owner.SessionID = "ses-1"
	session.TTLSeconds = 900
	session.Runtime = "kata"
	if err := ValidateCreate(session); err != nil {
		t.Fatalf("session 应允许 kata: %v", err)
	}
}

func TestValidateExec(t *testing.T) {
	if err := ValidateExec(ExecRequest{Argv: []string{"sh", "-lc", "echo ok"}, TimeoutSeconds: 60}); err != nil {
		t.Fatalf("有效 Exec 被拒绝: %v", err)
	}
	for _, req := range []ExecRequest{
		{Argv: nil},
		{Argv: []string{""}},
		{Argv: []string{"sh"}, TimeoutSeconds: 3601},
		{Argv: []string{"sh"}, Cwd: "/etc"},
	} {
		if err := ValidateExec(req); err == nil {
			t.Fatalf("非法 Exec 未被拒绝: %+v", req)
		}
	}
}

func TestValidateEgressPolicy(t *testing.T) {
	valid := EgressPolicy{Name: "default", Rules: []EgressRule{
		{Host: "pypi.org", Port: 443, Protocol: "tcp", Action: "allow"},
		{Host: "*.example.com", Port: 0, Protocol: "any", Action: "allow"},
	}}
	if err := ValidateEgressPolicy(valid); err != nil {
		t.Fatalf("有效策略被拒绝: %v", err)
	}
	for _, bad := range []EgressPolicy{
		{Name: "", Rules: valid.Rules},
		{Name: "x", Rules: nil},
		{Name: "x", Rules: []EgressRule{{Host: "https://pypi.org", Port: 443}}},
		{Name: "x", Rules: []EgressRule{{Host: "pypi.*.org", Port: 443}}},
		{Name: "x", Rules: []EgressRule{{Host: "pypi.org", Port: 70000}}},
		{Name: "x", Rules: []EgressRule{{Host: "pypi.org", Port: 443, Protocol: "icmp"}}},
		{Name: "x", Rules: []EgressRule{{Host: "pypi.org", Port: 443, Action: "ask"}}},
	} {
		if err := ValidateEgressPolicy(bad); err == nil {
			t.Fatalf("非法策略应被拒绝: %+v", bad)
		}
	}
}
