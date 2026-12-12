package postgres

import (
	"errors"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
)

func ingestTitlePrompt(t *testing.T, f sessionMetaFixture, native string) string {
	t.Helper()
	base := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	event := sessionMetaEvent(f.endpoint.ID, "inst-title", "title-"+native, 1, native,
		"UserPromptSubmit", base, map[string]string{"prompt": "请修复登录流程"})
	if _, err := f.store.IngestEvents(f.ctx, f.orgID, []runtime.Event{event}); err != nil {
		t.Fatalf("IngestEvents: %v", err)
	}
	return sessionMetaSessionID(t, f.store, f.orgID, native)
}

func TestSessionTitleJobsApplyGeneratedTitle(t *testing.T) {
	f := newSessionMetaFixture(t)
	sessionID := ingestTitlePrompt(t, f, "sess-title-apply")

	queued, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10)
	if err != nil {
		t.Fatalf("EnqueueIdleSessionTitleJobs: %v", err)
	}
	if queued != 1 {
		t.Fatalf("queued = %d，期望 1", queued)
	}
	if queued, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10); err != nil || queued != 0 {
		t.Fatalf("重复扫描 queued=%d err=%v，期望 0", queued, err)
	}

	job, err := f.store.ClaimSessionTitleJob(f.ctx, "worker-1")
	if err != nil {
		t.Fatalf("ClaimSessionTitleJob: %v", err)
	}
	if job.SessionID != sessionID || job.Prompt != "请修复登录流程" || job.InputHash == "" {
		t.Fatalf("job = %+v", job)
	}
	if err := f.store.CompleteSessionTitleJob(f.ctx, f.orgID, job.ID, job.SessionID,
		"修复登录流程", "title-profile", "title-model", runtime.SessionTitlePromptVersion, job.InputHash); err != nil {
		t.Fatalf("CompleteSessionTitleJob: %v", err)
	}

	titles, err := f.store.SessionTitles(f.ctx, f.orgID, []string{sessionID})
	if err != nil {
		t.Fatalf("SessionTitles: %v", err)
	}
	if titles[sessionID].Text != "修复登录流程" {
		t.Fatalf("title = %+v，期望 AI 标题", titles[sessionID])
	}
	if prompt, _, _ := storedSessionMeta(t, f.store, sessionID); prompt != "请修复登录流程" {
		t.Fatalf("first_prompt 被改写: %q", prompt)
	}
	if queued, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10); err != nil || queued != 0 {
		t.Fatalf("生成标题后 queued=%d err=%v，期望 0", queued, err)
	}
}

func TestSessionTitleJobsIgnoreJudgmentDataPolicy(t *testing.T) {
	f := newSessionMetaFixture(t)
	ingestTitlePrompt(t, f, "sess-title-policy")

	settings := judgment.DefaultSettings()
	settings.DataPolicy = "metadata_only"
	if _, err := f.store.SaveJudgmentSettings(f.ctx, f.orgID, settings); err != nil {
		t.Fatalf("SaveJudgmentSettings: %v", err)
	}
	queued, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10)
	if err != nil {
		t.Fatalf("EnqueueIdleSessionTitleJobs: %v", err)
	}
	if queued != 1 {
		t.Fatalf("标题生成不应依赖 runtime_judgment.data_policy，queued = %d", queued)
	}
}

func TestSessionTitleJobsModelSkipReleasesJob(t *testing.T) {
	f := newSessionMetaFixture(t)
	ingestTitlePrompt(t, f, "sess-title-skip")

	if _, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10); err != nil {
		t.Fatalf("EnqueueIdleSessionTitleJobs: %v", err)
	}
	job, err := f.store.ClaimSessionTitleJob(f.ctx, "worker-1")
	if err != nil {
		t.Fatalf("ClaimSessionTitleJob: %v", err)
	}
	if err := f.store.SkipSessionTitleJob(f.ctx, f.orgID, job.ID, "model_unavailable"); err != nil {
		t.Fatalf("SkipSessionTitleJob: %v", err)
	}
	if _, err := f.store.ClaimSessionTitleJob(f.ctx, "worker-1"); !errors.Is(err, runtime.ErrNoSessionTitleJob) {
		t.Fatalf("模型不可用跳过应删除任务，claim err = %v", err)
	}
	// The sweep may enqueue it again once a model becomes available; the
	// deletion above is what makes that recovery possible.
	queued, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10)
	if err != nil {
		t.Fatalf("EnqueueIdleSessionTitleJobs: %v", err)
	}
	if queued != 1 {
		t.Fatalf("queued = %d，期望重新入队", queued)
	}
}

func TestSessionTitleJobsFailAndRetry(t *testing.T) {
	f := newSessionMetaFixture(t)
	ingestTitlePrompt(t, f, "sess-title-retry")

	if _, err := f.store.EnqueueIdleSessionTitleJobs(f.ctx, 10); err != nil {
		t.Fatalf("EnqueueIdleSessionTitleJobs: %v", err)
	}
	job, err := f.store.ClaimSessionTitleJob(f.ctx, "worker-1")
	if err != nil {
		t.Fatalf("ClaimSessionTitleJob: %v", err)
	}
	retryAt := time.Now().UTC().Add(time.Minute)
	if err := f.store.FailSessionTitleJob(f.ctx, f.orgID, job.ID, "model_error", retryAt); err != nil {
		t.Fatalf("FailSessionTitleJob: %v", err)
	}
	var status string
	var available time.Time
	if err := f.store.pool.QueryRow(f.ctx, `
SELECT status, available_at FROM runtime_session_title_jobs WHERE id = $1`, job.ID).Scan(&status, &available); err != nil {
		t.Fatalf("读取任务: %v", err)
	}
	if status != "pending" || available.Before(retryAt.Add(-time.Second)) {
		t.Fatalf("status=%s available=%v", status, available)
	}
}
