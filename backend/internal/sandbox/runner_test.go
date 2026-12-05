package sandbox

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

func TestRunnerRejectsUnpinnedImageAndInvalidArchive(t *testing.T) {
	models, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := NewRunner("docker", "image:latest", "profile", models, 0); err == nil {
		t.Fatal("unpinned image accepted")
	}
	if _, err := NewRunner("docker", "image@sha256:"+strings.Repeat("a", 64), "profile", models, MaxConcurrency+1); err == nil {
		t.Fatal("concurrency above the ceiling accepted")
	}
	runner, err := NewRunner("must-not-execute", "image@sha256:"+strings.Repeat("a", 64), "profile", models, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := runner.Evaluate(context.Background(), "task", strings.Repeat("0", 64), []byte("bad archive")); err == nil {
		t.Fatal("invalid archive accepted")
	}
}
func TestInjectArchiveUsesContainerTar(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	docker := filepath.Join(dir, "docker")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\nexit 0\n"
	if err := os.WriteFile(docker, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	models, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner(docker, "image@sha256:"+strings.Repeat("a", 64), "profile", models, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := runner.injectArchive(context.Background(), "axivow-eval-test", strings.NewReader("tar-stream")); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	// docker cp 会被只读根文件系统拒绝，注入必须使用容器内 tar。
	if got := strings.Join(strings.Fields(string(raw)), " "); got != "exec -i axivow-eval-test tar --no-same-owner -C /workspace -xf -" {
		t.Fatalf("inject args = %q", got)
	}
}

func TestActivationRequiresStructuredSkillCall(t *testing.T) {
	if skillActivated([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"I used axivow-evaluation"}]}}`), "axivow-evaluation") {
		t.Fatal("model assertion treated as activation")
	}
	if !skillActivated([]byte(`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Skill","input":{"skill":"axivow-evaluation"}}]}}`), "axivow-evaluation") {
		t.Fatal("lost skill invocation event")
	}
}

// newProtocolTestRunner 构造一个不会真正执行 Docker 的 Runner；内容层与
// 忙碌分支都必须在这些用例中返回，不触碰容器运行时。
func newProtocolTestRunner(t *testing.T, slots int) *Runner {
	t.Helper()
	models, err := modelprovider.NewManager("", modelprovider.Config{})
	if err != nil {
		t.Fatal(err)
	}
	runner, err := NewRunner("must-not-execute", "image@sha256:"+strings.Repeat("a", 64), "profile", models, slots)
	if err != nil {
		t.Fatal(err)
	}
	return runner
}

func tarGzArchive(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func archiveHash(archive []byte) string {
	sum := sha256.Sum256(archive)
	return hex.EncodeToString(sum[:])
}

func TestEvaluateReturnsUnsupportedObservationForContent(t *testing.T) {
	cases := map[string]struct {
		files  map[string]string
		reason string
	}{
		"missing SKILL.md": {
			files:  map[string]string{"README.md": "no skill metadata here"},
			reason: "missing_skill_md",
		},
		"invalid frontmatter": {
			files:  map[string]string{"SKILL.md": "plain text without frontmatter"},
			reason: "invalid_skill_frontmatter",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			archive := tarGzArchive(t, tc.files)
			hash := archiveHash(archive)
			result, err := newProtocolTestRunner(t, 1).Evaluate(context.Background(), "task", hash, archive)
			// 内容层不支持不是运行故障：必须以 unsupported 观测返回 nil，
			// 让 HTTP 层回 200，避免 Worker 把可解释的不支持当成重试。
			if err != nil {
				t.Fatalf("content-level unsupported returned error: %v", err)
			}
			if result.State != "unsupported" || result.TerminationReason != tc.reason || result.ContentHash != hash {
				t.Fatalf("result = %+v", result)
			}
			if result.Activation != "unknown" {
				t.Fatalf("activation = %q", result.Activation)
			}
		})
	}
}

func TestEvaluateReturnsBusyWhenSlotOccupied(t *testing.T) {
	runner := newProtocolTestRunner(t, 1)
	runner.slots <- struct{}{}
	defer func() { <-runner.slots }()
	archive := []byte("archive")
	_, err := runner.Evaluate(context.Background(), "task", archiveHash(archive), archive)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("err = %v, want ErrBusy", err)
	}
}

func TestEvaluateReturnsInvalidRequestForRequestLevelErrors(t *testing.T) {
	runner := newProtocolTestRunner(t, 1)
	// 哈希不匹配。
	if _, err := runner.Evaluate(context.Background(), "task", strings.Repeat("0", 64), []byte("archive")); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("hash mismatch err = %v, want ErrInvalidRequest", err)
	}
	// 归档格式非法（哈希匹配，但 gzip/tar 无法解析）。
	archive := []byte("not a gzip archive")
	if _, err := runner.Evaluate(context.Background(), "task", archiveHash(archive), archive); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("malformed archive err = %v, want ErrInvalidRequest", err)
	}
}

func TestParseHarnessVersion(t *testing.T) {
	cases := map[string]struct {
		output string
		want   string
	}{
		"first line":    {output: "2.1.0 (Claude Code)\nwarning: something\n", want: "2.1.0 (Claude Code)"},
		"leading blank": {output: "\n  2.1.0\n", want: "2.1.0"},
		"single line":   {output: "2.1.0", want: "2.1.0"},
		"empty":         {output: "", want: ""},
		"blank only":    {output: "\n \n", want: ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := parseHarnessVersion([]byte(tc.output)); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseHarnessVersionBoundsOutput(t *testing.T) {
	got := parseHarnessVersion([]byte(strings.Repeat("v", maxHarnessVersionBytes+10)))
	if got == "" || len(got) > maxHarnessVersionBytes {
		t.Fatalf("version not bounded: %d bytes", len(got))
	}
}

func TestClassifyOutcomeUsesProtocolStates(t *testing.T) {
	cases := []struct {
		name                        string
		activated                   bool
		runErr, parseErr, beforeErr error
		afterErr, ctxErr            error
		state, reason               string
	}{
		{
			name: "completed", activated: true,
			state: "completed", reason: "synthetic_scenario_completed_internal_trace_only",
		},
		{
			name: "not exercised", activated: false,
			state: "not_exercised", reason: "skill_activation_not_observed",
		},
		{
			name: "timed out", activated: true, runErr: errors.New("killed"), ctxErr: context.DeadlineExceeded,
			state: "timed_out", reason: "agent_execution_timed_out",
		},
		{
			name: "canceled", activated: true, runErr: errors.New("killed"), ctxErr: context.Canceled,
			state: "failed", reason: "agent_execution_canceled",
		},
		{
			name: "agent failed", activated: true, runErr: errors.New("exit status 1"),
			state: "failed", reason: "agent_execution_failed",
		},
		{
			name: "transcript invalid", activated: false, parseErr: errors.New("bad transcript"),
			state: "failed", reason: "transcript_invalid",
		},
		{
			name: "evidence incomplete", activated: true, beforeErr: errors.New("snapshot failed"),
			state: "failed", reason: "evidence_collection_incomplete",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			state, reason := classifyOutcome(tc.activated, tc.runErr, tc.parseErr, tc.beforeErr, tc.afterErr, tc.ctxErr)
			if state != tc.state || reason != tc.reason {
				t.Fatalf("state=%q reason=%q, want %q %q", state, reason, tc.state, tc.reason)
			}
		})
	}
}
