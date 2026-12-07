package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime/memory"
)

type summaryFailCall struct {
	code    string
	retryAt time.Time
}

type fakeSummaryStore struct {
	job          memory.SummaryJob
	claimErr     error
	segment      memory.Segment
	segmentOK    bool
	segmentErr   error
	segmentAfter int64
	segmentTo    int64
	segmentCalls int

	calls         int
	callCountErr  error
	existing      memory.SummarySnapshot
	existingFound bool
	existingErr   error
	saved         []memory.SummaryVersion
	saveErr       error
	completed     int
	failed        []summaryFailCall
	failErr       error
	skipped       []string
}

func (s *fakeSummaryStore) ClaimSummaryJob(context.Context, string) (memory.SummaryJob, error) {
	if s.claimErr != nil {
		return memory.SummaryJob{}, s.claimErr
	}
	return s.job, nil
}

func (s *fakeSummaryStore) SummarySegment(_ context.Context, _, _ string, afterSequence, throughSequence int64, _, _ int) (memory.Segment, bool, error) {
	s.segmentCalls++
	s.segmentAfter = afterSequence
	s.segmentTo = throughSequence
	return s.segment, s.segmentOK, s.segmentErr
}

func (s *fakeSummaryStore) SummaryVersionBySourceHash(context.Context, string, string, string, int64, string, string) (memory.SummarySnapshot, bool, error) {
	return s.existing, s.existingFound, s.existingErr
}

func (s *fakeSummaryStore) SummaryCallCount(context.Context, string, string) (int, error) {
	return s.calls, s.callCountErr
}

func (s *fakeSummaryStore) SaveSummaryVersion(_ context.Context, version memory.SummaryVersion) (memory.SummarySnapshot, error) {
	if s.saveErr != nil {
		return memory.SummarySnapshot{}, s.saveErr
	}
	s.saved = append(s.saved, version)
	return memory.SummarySnapshot{
		Available:    true,
		VersionID:    "session#v1",
		Version:      len(s.saved),
		Kind:         version.Kind,
		Summary:      version.Summary,
		ToSequence:   version.ToSequence,
		FromSequence: version.FromSequence,
		SourceHash:   version.SourceHash,
	}, nil
}

func (s *fakeSummaryStore) CompleteSummaryJob(context.Context, string, string) error {
	s.completed++
	return nil
}

func (s *fakeSummaryStore) FailSummaryJob(_ context.Context, _, _, code string, retryAt time.Time) error {
	if s.failErr != nil {
		return s.failErr
	}
	s.failed = append(s.failed, summaryFailCall{code: code, retryAt: retryAt})
	return nil
}

func (s *fakeSummaryStore) SkipSummaryJob(_ context.Context, _, _, code string) error {
	s.skipped = append(s.skipped, code)
	return nil
}

type fakeSummaryModel struct {
	result modelprovider.Result
	err    error
	calls  int
	input  string
	system string
}

func (m *fakeSummaryModel) Generate(_ context.Context, _, system, input string) (modelprovider.Result, error) {
	m.calls++
	m.system = system
	m.input = input
	return m.result, m.err
}

func summaryWorkerSegment(t *testing.T) memory.Segment {
	t.Helper()
	t0 := time.Date(2026, 11, 3, 2, 0, 0, 0, time.UTC)
	projections := []memory.Projection{
		{EventID: "e1", ObservedAt: t0, Sequence: 2, EventKind: memory.EventKindTool, ToolName: "Bash", Excerpt: "curl https://example.com"},
		{EventID: "e2", ObservedAt: t0.Add(time.Minute), Sequence: 3, EventKind: memory.EventKindPrompt, Excerpt: "please summarize"},
	}
	segment, ok, err := memory.BuildSegment(projections, memory.SegmentOptions{})
	if err != nil || !ok {
		t.Fatalf("构建测试分段失败: %v", err)
	}
	return segment
}

func newSummaryTestWorker(store *fakeSummaryStore, model *fakeSummaryModel, cfg SessionMemoryWorkerConfig) *SessionMemoryWorker {
	worker := NewSessionMemoryWorker(nil, store, func() (Model, error) { return model, nil }, cfg, time.Second)
	worker.now = func() time.Time { return time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC) }
	return worker
}

func TestSummaryWorkerSavesValidatedVersionOnlyForInputEvidence(t *testing.T) {
	segment := summaryWorkerSegment(t)
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", TargetSequence: 3, Attempt: 1},
		segment:   segment,
		segmentOK: true,
	}
	model := &fakeSummaryModel{result: modelprovider.Result{
		Text: `{"summary":"执行了一次网络访问","claims":[
			{"claim_id":"c1","text":"curl 访问外部主机","event_ids":["e1"]},
			{"claim_id":"c2","text":"伪造证据","event_ids":["e9"]}
		],"risk_signals":["外部网络"],"coverage":{"notes":"ok"}}`,
		InputTokens: 100, OutputTokens: 50,
	}}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	processed, err := worker.ProcessOne(context.Background())
	if err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if store.segmentTo != 3 || store.segmentAfter != 0 {
		t.Fatalf("分段水位参数 after=%d to=%d", store.segmentAfter, store.segmentTo)
	}
	if len(store.saved) != 1 {
		t.Fatalf("saved = %d", len(store.saved))
	}
	version := store.saved[0]
	if len(version.Claims) != 1 || version.Claims[0].ClaimID != "c1" {
		t.Fatalf("claims = %+v", version.Claims)
	}
	for _, id := range version.Claims[0].EvidenceEventIDs {
		if id != "e1" && id != "e2" {
			t.Fatalf("保存了输入外证据 %q", id)
		}
	}
	if version.ToSequence != segment.ToSequence || version.SourceHash != segment.SourceHash {
		t.Fatalf("版本分段不匹配: %+v", version)
	}
	if version.PromptVersion != memory.SummaryPromptVersion || version.ModelProfile != "" {
		t.Fatalf("版本元数据错误: %+v", version)
	}
	if strings.Contains(model.input, "e9") {
		t.Fatal("模型输入不应包含伪造事件")
	}
	if store.completed != 1 {
		t.Fatalf("complete = %d", store.completed)
	}
	if len(store.failed) != 0 {
		t.Fatalf("不应失败: %+v", store.failed)
	}
}

func TestSummaryWorkerRejectsInvalidModelOutput(t *testing.T) {
	cases := map[string]string{
		"unknown field": `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["e1"]}],"extra":1}`,
		"all invalid":   `{"summary":"x","claims":[{"claim_id":"c1","text":"t","event_ids":["outside"]}]}`,
	}
	for name, output := range cases {
		t.Run(name, func(t *testing.T) {
			store := &fakeSummaryStore{
				job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
				segment:   summaryWorkerSegment(t),
				segmentOK: true,
			}
			model := &fakeSummaryModel{result: modelprovider.Result{Text: output}}
			worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
			if processed, err := worker.ProcessOne(context.Background()); err != nil || !processed {
				t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
			}
			if len(store.saved) != 0 {
				t.Fatalf("非法输出不得保存版本: %+v", store.saved)
			}
			if len(store.failed) != 1 || store.failed[0].code != "invalid_model_output" {
				t.Fatalf("fail = %+v", store.failed)
			}
		})
	}
}

func TestSummaryWorkerClassifiesOutputTruncation(t *testing.T) {
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
		segment:   summaryWorkerSegment(t),
		segmentOK: true,
	}
	model := &fakeSummaryModel{err: modelprovider.ErrOutputTruncated}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	if processed, err := worker.ProcessOne(context.Background()); err != nil || !processed {
		t.Fatalf("ProcessOne processed=%v err=%v", processed, err)
	}
	if len(store.failed) != 1 || store.failed[0].code != "model_output_truncated" {
		t.Fatalf("truncation must not be reported as invalid JSON: %+v", store.failed)
	}
}

func TestSummaryWorkerSkipsWhenSourceHashAlreadySaved(t *testing.T) {
	store := &fakeSummaryStore{
		job:           memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
		segment:       summaryWorkerSegment(t),
		segmentOK:     true,
		existing:      memory.SummarySnapshot{Available: true, Version: 1},
		existingFound: true,
	}
	model := &fakeSummaryModel{}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if model.calls != 0 {
		t.Fatalf("相同 source_hash 不应重复调用模型，calls=%d", model.calls)
	}
	if store.completed != 1 {
		t.Fatalf("complete = %d", store.completed)
	}
}

func TestSummaryWorkerSkipsCallBudget(t *testing.T) {
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 41},
		segment:   summaryWorkerSegment(t),
		segmentOK: true,
		calls:     41,
	}
	model := &fakeSummaryModel{}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true, MaxCallsPerSession: 40})
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if model.calls != 0 {
		t.Fatalf("预算超限不应调用模型，calls=%d", model.calls)
	}
	if len(store.skipped) != 1 || store.skipped[0] != "skipped_budget" {
		t.Fatalf("skipped = %+v", store.skipped)
	}
	if store.segmentCalls != 0 {
		t.Fatalf("预算超限不应读取分段: %d", store.segmentCalls)
	}
}

func TestSummaryWorkerBudgetErrorSkipsWithoutAdvancing(t *testing.T) {
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
		segment:   summaryWorkerSegment(t),
		segmentOK: true,
	}
	model := &fakeSummaryModel{err: modelprovider.ErrBudgetExceeded}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if len(store.saved) != 0 {
		t.Fatalf("预算跳过不得保存部分摘要: %+v", store.saved)
	}
	if len(store.skipped) != 1 || store.skipped[0] != "skipped_budget" {
		t.Fatalf("skipped = %+v", store.skipped)
	}
}

func TestSummaryWorkerFailureBackoffAndDegrade(t *testing.T) {
	now := time.Date(2026, 11, 3, 3, 0, 0, 0, time.UTC)
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
		segment:   summaryWorkerSegment(t),
		segmentOK: true,
	}
	model := &fakeSummaryModel{err: modelprovider.ErrUnavailable}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	worker.now = func() time.Time { return now }
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if len(store.failed) != 1 || store.failed[0].code != "model_unavailable" {
		t.Fatalf("fail = %+v", store.failed)
	}
	if !store.failed[0].retryAt.After(now) {
		t.Fatalf("可重试失败应带退避时间: %+v", store.failed[0])
	}

	terminal := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job2", OrganizationID: "org", SessionID: "session", Attempt: maxSummaryAttempts},
		segment:   summaryWorkerSegment(t),
		segmentOK: true,
	}
	worker = newSummaryTestWorker(terminal, model, SessionMemoryWorkerConfig{Enabled: true})
	worker.now = func() time.Time { return now }
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if len(terminal.failed) != 1 || !terminal.failed[0].retryAt.IsZero() {
		t.Fatalf("达到上限应进入 degraded: %+v", terminal.failed)
	}
}

func TestSummaryWorkerNoSegmentCompletesWithoutModelCall(t *testing.T) {
	store := &fakeSummaryStore{
		job:       memory.SummaryJob{ID: "job", OrganizationID: "org", SessionID: "session", Attempt: 1},
		segmentOK: false,
	}
	model := &fakeSummaryModel{}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: true})
	if _, err := worker.ProcessOne(context.Background()); err != nil {
		t.Fatalf("ProcessOne: %v", err)
	}
	if model.calls != 0 || store.completed != 1 || len(store.saved) != 0 {
		t.Fatalf("无新事件应直接完成任务: model=%d complete=%d saved=%d", model.calls, store.completed, len(store.saved))
	}
}

func TestSummaryWorkerDisabledDoesNotClaim(t *testing.T) {
	store := &fakeSummaryStore{claimErr: errors.New("must not claim")}
	model := &fakeSummaryModel{}
	worker := newSummaryTestWorker(store, model, SessionMemoryWorkerConfig{Enabled: false})
	processed, err := worker.ProcessOne(context.Background())
	if err != nil || processed {
		t.Fatalf("禁用时不应处理任务: processed=%v err=%v", processed, err)
	}
}

type profileAwareSummaryModel struct {
	fakeSummaryModel
	view modelprovider.ConfigurationView
}

func (m *profileAwareSummaryModel) View() modelprovider.ConfigurationView { return m.view }

func TestSummaryWorkerResolvesOnlyProfileWhenUnset(t *testing.T) {
	model := &profileAwareSummaryModel{view: modelprovider.ConfigurationView{
		Profiles: []modelprovider.Profile{{ID: "only-profile", Model: "deepseek-v4-flash"}},
	}}
	worker := newSummaryTestWorker(&fakeSummaryStore{}, &model.fakeSummaryModel, SessionMemoryWorkerConfig{Enabled: true})
	worker.models = func() (Model, error) { return model, nil }
	_, profileID, err := worker.resolveModel("")
	if err != nil {
		t.Fatalf("resolveModel: %v", err)
	}
	if profileID != "only-profile" {
		t.Fatalf("profileID = %q，期望 only-profile", profileID)
	}
}
