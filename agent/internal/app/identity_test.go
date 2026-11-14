package app

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func writeIdentityFiles(t *testing.T, dir, token, installationID string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"agent_token":     token,
		"installation.id": installationID,
		"organization.id": "org-1",
		"endpoint_id":     "ep-1",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestIdentityHolderLoadsAndReloads(t *testing.T) {
	dir := t.TempDir()
	writeIdentityFiles(t, dir, "tok-old", "inst-1")
	holder, err := loadIdentityHolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	if holder.Token() != "tok-old" || holder.InstallationID() != "inst-1" {
		t.Fatalf("初始身份 = %q/%q", holder.Token(), holder.InstallationID())
	}
	changed, err := holder.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("身份未变化却报告 changed")
	}
	writeIdentityFiles(t, dir, "tok-new", "inst-1")
	changed, err = holder.Reload()
	if err != nil {
		t.Fatal(err)
	}
	if !changed || holder.Token() != "tok-new" {
		t.Fatalf("热更新失败：changed=%v token=%q", changed, holder.Token())
	}
}

func TestUnauthenticatedReloadsIdentityReportsDegradedAndLogsOnce(t *testing.T) {
	dir := t.TempDir()
	writeIdentityFiles(t, dir, "tok-old", "inst-1")
	holder, err := loadIdentityHolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	var statuses []string
	var logs bytes.Buffer
	reloads := 0
	s := &reconnectSupervisor{
		Client: runnerFunc(func(context.Context) error {
			return status.Error(codes.Unauthenticated, "令牌无效")
		}),
		Reload: func() (bool, error) {
			reloads++
			if reloads == 1 {
				writeIdentityFiles(t, dir, "tok-new", "inst-1") // 用户重新 enroll
			}
			return holder.Reload()
		},
		SetStatus: func(st string) { statuses = append(statuses, st) },
		Sleep:     func(context.Context, time.Duration) bool { return reloads < 4 },
		AuthRetry: time.Millisecond,
		Logger:    slog.New(slog.NewTextHandler(&logs, nil)),
	}
	_ = s.Loop(context.Background())

	if holder.Token() != "tok-new" {
		t.Fatalf("令牌未热更新：%q", holder.Token())
	}
	sawDegraded := false
	for _, st := range statuses {
		if st == "degraded" {
			sawDegraded = true
		}
	}
	if !sawDegraded {
		t.Fatal("未上报 degraded 状态")
	}
	if n := strings.Count(logs.String(), "Agent 令牌无效"); n != 1 {
		t.Fatalf("Unauthenticated 状态日志 %d 条，期望 1（状态迁移限流）：%s", n, logs.String())
	}
}

func TestPermissionDeniedAlsoDegrades(t *testing.T) {
	var statuses []string
	reloads := 0
	s := &reconnectSupervisor{
		Client: runnerFunc(func(context.Context) error {
			return status.Error(codes.PermissionDenied, "权限不足")
		}),
		Reload:    func() (bool, error) { reloads++; return false, nil },
		SetStatus: func(st string) { statuses = append(statuses, st) },
		Sleep:     func(context.Context, time.Duration) bool { return reloads < 2 },
		Logger:    slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
	}
	_ = s.Loop(context.Background())
	if len(statuses) == 0 || statuses[0] != "degraded" {
		t.Fatalf("statuses = %v，期望 degraded", statuses)
	}
}

// TestIdentityHotUpdateConcurrentWithReaders 覆盖 re-enroll 热更新与
// judge/authorize、Skill 上传、审计等身份读取点的并发：-race 下不允许出现
// 对 installationID/organizationID/agentToken/endpointID 的裸读写竞争。
func TestIdentityHotUpdateConcurrentWithReaders(t *testing.T) {
	dir := t.TempDir()
	writeIdentityFiles(t, dir, "tok-old", "inst-1")
	holder, err := loadIdentityHolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &App{logger: slog.Default()}
	a.applyIdentity(holder.Snapshot())

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { // 模拟用户重新 enroll：令牌在磁盘上反复变化并被热加载
		defer wg.Done()
		tokens := []string{"tok-a", "tok-b"}
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_ = os.WriteFile(filepath.Join(dir, "agent_token"), []byte(tokens[i%2]), 0o600)
			_, _ = holder.ReloadAndApply(a)
		}
	}()
	for i := 0; i < 4; i++ { // 读取点与身份热更新并发
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				ident := a.identitySnapshot()
				_ = ident.OrganizationID
				_ = a.currentInstallationID()
				_ = a.currentAgentToken()
				_ = a.currentEndpointID()
				_ = holder.Token() // 会话风险 poller 的令牌源
			}
		}()
	}
	time.Sleep(100 * time.Millisecond)
	close(stop)
	wg.Wait()
}
