package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
)

type titleCompletion struct {
	orgID, jobID, sessionID string
	title                   string
	profileID, modelName    string
	promptVersion, hash     string
}

type titleFailure struct {
	jobID   string
	code    string
	retryAt time.Time
}

type fakeTitleStore struct {
	job         runtime.SessionTitleJob
	claimErr    error
	claimed     bool
	completed   *titleCompletion
	completeErr error
	failures    []titleFailure
	skips       []string
}

func (s *fakeTitleStore) ClaimSessionTitleJob(context.Context, string) (runtime.SessionTitleJob, error) {
	if s.claimErr != nil {
		return runtime.SessionTitleJob{}, s.claimErr
	}
	if s.claimed {
		return runtime.SessionTitleJob{}, runtime.ErrNoSessionTitleJob
	}
	s.claimed = true
	return s.job, nil
}

func (s *fakeTitleStore) CompleteSessionTitleJob(_ context.Context, orgID, jobID, sessionID, title, profileID, modelName, promptVersion, inputHash string) error {
	if s.completeErr != nil {
		return s.completeErr
	}
	s.completed = &titleCompletion{
		orgID: orgID, jobID: jobID, sessionID: sessionID, title: title,
		profileID: profileID, modelName: modelName,
		promptVersion: promptVersion, hash: inputHash,
	}
	return nil
}

func (s *fakeTitleStore) FailSessionTitleJob(_ context.Context, _ string, jobID, code string, retryAt time.Time) error {
	s.failures = append(s.failures, titleFailure{jobID: jobID, code: code, retryAt: retryAt})
	return nil
}

func (s *fakeTitleStore) SkipSessionTitleJob(_ context.Context, _ string, _ string, code string) error {
	s.skips = append(s.skips, code)
	return nil
}

func (s *fakeTitleStore) EnqueueIdleSessionTitleJobs(context.Context, int) (int, error) {
	return 0, nil
}

type fakeTitleModel struct {
	text   string
	err    error
	calls  int
	system string
	input  string
}

func (m *fakeTitleModel) Generate(_ context.Context, _, system, input string) (modelprovider.Result, error) {
	m.calls++
	m.system = system
	m.input = input
	return modelprovider.Result{Text: m.text}, m.err
}

func (m *fakeTitleModel) ResolveProfile(id string) (modelprovider.Profile, error) {
	return modelprovider.Profile{ID: id, Model: "title-model"}, nil
}

func newTitleTestWorker(t *testing.T, store SessionTitleStore, model Model, cfg SessionTitleWorkerConfig) *SessionTitleWorker {
	t.Helper()
	return NewSessionTitleWorker(nil, store, func() (Model, error) { return model, nil }, cfg, time.Second)
}

func titleTestJob() runtime.SessionTitleJob {
	return runtime.SessionTitleJob{
		ID: "job", OrganizationID: "org", SessionID: "session",
		InputHash: "hash", Prompt: "请修复登录流程", Attempt: 1,
	}
}

func TestSessionTitleWorkerStoresValidatedTitle(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	model := &fakeTitleModel{text: `{"title":"修复登录流程"}`}
	worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})

	processed, err := worker.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne = %v, %v", processed, err)
	}
	if model.calls != 1 {
		t.Fatalf("模型调用次数 = %d", model.calls)
	}
	if !strings.Contains(model.input, "请修复登录流程") {
		t.Fatalf("模型输入缺少 prompt: %s", model.input)
	}
	if store.completed == nil {
		t.Fatal("成功标题未落库")
	}
	if store.completed.title != "修复登录流程" || store.completed.profileID != "title-profile" ||
		store.completed.modelName != "title-model" || store.completed.promptVersion != runtime.SessionTitlePromptVersion ||
		store.completed.hash != "hash" {
		t.Fatalf("落库元数据不正确: %+v", store.completed)
	}
}

func TestSessionTitleWorkerGeneratesByDefault(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	model := &fakeTitleModel{text: `{"title":"修复登录流程"}`}
	worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})

	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 || store.completed == nil || store.completed.title != "修复登录流程" {
		t.Fatalf("默认应生成标题: calls=%d completed=%+v", model.calls, store.completed)
	}
}

func TestSessionTitleWorkerSkipsWithoutPromptOrExistingTitle(t *testing.T) {
	cases := map[string]runtime.SessionTitleJob{
		"prompt_missing": {ID: "job", OrganizationID: "org", SessionID: "session", InputHash: "hash"},
		"title_exists":   {ID: "job", OrganizationID: "org", SessionID: "session", InputHash: "hash", Prompt: "prompt", CurrentTitle: "已有标题"},
	}
	for want, job := range cases {
		t.Run(want, func(t *testing.T) {
			store := &fakeTitleStore{job: job}
			model := &fakeTitleModel{text: `{"title":"修复登录流程"}`}
			worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})
			if _, err := worker.ProcessOne(context.Background()); err != nil {
				t.Fatal(err)
			}
			if model.calls != 0 {
				t.Fatal("跳过的任务不应调用模型")
			}
			if len(store.skips) != 1 || store.skips[0] != want {
				t.Fatalf("skips = %v，期望 %s", store.skips, want)
			}
		})
	}
}

func TestSessionTitleWorkerRetriesInvalidOutput(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	model := &fakeTitleModel{text: `{"title":""}`}
	worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})

	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 || store.failures[0].code != "invalid_output" {
		t.Fatalf("failures = %+v", store.failures)
	}
	if store.failures[0].retryAt.IsZero() {
		t.Fatal("首次失败应安排重试")
	}
}

func TestSessionTitleWorkerStopsAfterMaxAttempts(t *testing.T) {
	job := titleTestJob()
	job.Attempt = defaultTitleMaxAttempts
	store := &fakeTitleStore{job: job}
	model := &fakeTitleModel{text: `{"title":""}`}
	worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})

	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 || !store.failures[0].retryAt.IsZero() {
		t.Fatalf("达到上限后应永久失败: %+v", store.failures)
	}
}

func TestSessionTitleWorkerRecordsModelErrors(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	model := &fakeTitleModel{err: errors.New("provider down")}
	worker := newTitleTestWorker(t, store, model, SessionTitleWorkerConfig{Enabled: true, ProfileID: "title-profile"})

	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.failures) != 1 || store.failures[0].code != "model_error" {
		t.Fatalf("failures = %+v", store.failures)
	}
}

func TestSessionTitleWorkerWithoutModelReleasesJob(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	worker := NewSessionTitleWorker(nil, store,
		func() (Model, error) { return nil, errors.New("models not configured") },
		SessionTitleWorkerConfig{Enabled: true}, time.Second)

	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(store.skips) != 1 || store.skips[0] != "model_unavailable" {
		t.Fatalf("skips = %v，期望 model_unavailable", store.skips)
	}
	if len(store.failures) != 0 {
		t.Fatalf("模型不可用不应计为失败重试: %+v", store.failures)
	}
}

func TestSessionTitleWorkerDisabledClaimsNothing(t *testing.T) {
	store := &fakeTitleStore{job: titleTestJob()}
	worker := newTitleTestWorker(t, store, &fakeTitleModel{}, SessionTitleWorkerConfig{Enabled: false})

	processed, err := worker.ProcessOne(context.Background())
	if err != nil || processed {
		t.Fatalf("ProcessOne = %v, %v", processed, err)
	}
	if store.claimed {
		t.Fatal("禁用时不应领取任务")
	}
}
