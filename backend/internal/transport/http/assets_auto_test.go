package httptransport

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/UzJu/Axivow/backend/internal/assessment"
	"github.com/UzJu/Axivow/backend/internal/inventory"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
)

// uploadTokenStore resolves the Agent bearer token to a fixed installation.
type uploadTokenStore struct {
	inventory.Store
	inst inventory.AgentInstallation
}

func (s *uploadTokenStore) GetAgentInstallationByToken(_ context.Context, _ string) (inventory.AgentInstallation, error) {
	return s.inst, nil
}

// uploadAssetStore records content storage and returns a fixed hash lookup.
type uploadAssetStore struct {
	inventory.AssetStore
	exists   bool
	versions []string
	stored   bool
}

func (s *uploadAssetStore) SkillContentExists(_ context.Context, _, _ string) (bool, error) {
	return s.exists, nil
}

func (s *uploadAssetStore) FindAssetVersionByHash(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, nil
}

func (s *uploadAssetStore) StoreSkillContent(_ context.Context, _ string, _ inventory.SkillContent) error {
	s.stored = true
	return nil
}

func (s *uploadAssetStore) ListAssetVersionIDsByHash(_ context.Context, _, _ string) ([]string, error) {
	return s.versions, nil
}

type autoEnqueueCall struct {
	orgID      string
	versionIDs []string
	origin     string
	policy     assessment.AutoPolicy
	usePolicy  bool
}

// autoSettingsStore supplies the organization auto-assessment switch. It
// embeds assessment.Store so only the settings capability is exercised.
type autoSettingsStore struct {
	assessment.Store
	settings assessment.SkillAssessmentSettings
	err      error
}

func (s *autoSettingsStore) GetSkillAssessmentSettings(_ context.Context, _ string) (assessment.SkillAssessmentSettings, error) {
	return s.settings, s.err
}

func (s *autoSettingsStore) SaveSkillAssessmentSettings(_ context.Context, _ string, item assessment.SkillAssessmentSettings, _ string) (assessment.SkillAssessmentSettings, error) {
	return item, nil
}

// recordingAutoEnqueuer implements both the base and policy-aware contracts so
// tests can assert the policy derived from the current model configuration.
type recordingAutoEnqueuer struct {
	calls []autoEnqueueCall
	err   error
}

func (e *recordingAutoEnqueuer) Enqueue(_ context.Context, orgID string, versionIDs []string, origin string) error {
	e.calls = append(e.calls, autoEnqueueCall{orgID: orgID, versionIDs: append([]string(nil), versionIDs...), origin: origin})
	return e.err
}

func (e *recordingAutoEnqueuer) EnqueueWithPolicy(_ context.Context, orgID string, versionIDs []string, origin string, policy assessment.AutoPolicy) error {
	e.calls = append(e.calls, autoEnqueueCall{
		orgID: orgID, versionIDs: append([]string(nil), versionIDs...),
		origin: origin, policy: policy, usePolicy: true,
	})
	return e.err
}

func uploadTestModels(t *testing.T) *modelprovider.Service {
	t.Helper()
	models, err := modelprovider.New(modelprovider.Config{
		Revision:       "r1",
		DefaultProfile: "general",
		Providers: []modelprovider.Provider{{
			ID: "enterprise", Protocol: "anthropic", BaseURL: "https://example.com/v1",
			SecretFile: "key", Secret: "synthetic-key",
		}},
		Profiles: []modelprovider.Profile{{
			ID: "general", Name: "Shared model", Provider: "enterprise", Model: "remote-model",
			TimeoutSeconds: 30, MaxOutputTokens: 2048, MaxConcurrency: 2,
		}, {
			ID: "strict", Name: "Strict review", Provider: "enterprise", Model: "strict-model",
			TimeoutSeconds: 30, MaxOutputTokens: 1024, MaxConcurrency: 1,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return models
}

// skillArchive returns a minimal valid Skill archive (tar.gz).
func skillArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte("# skill\n")
	if err := tw.WriteHeader(&tar.Header{Name: "SKILL.md", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func uploadRequest(t *testing.T, archive []byte) *http.Request {
	t.Helper()
	sum := sha256.Sum256(archive)
	req := httptest.NewRequest(http.MethodPut, "/api/v1/agent/skill-contents/"+hex.EncodeToString(sum[:]), bytes.NewReader(archive))
	req.Header.Set("Idempotency-Key", "upload-test")
	req.Header.Set("Authorization", "Bearer agent-token")
	return req
}

func uploadTestRouter(assets *uploadAssetStore, enqueuer assessment.AutoEnqueuer, models *modelprovider.Service, settings assessment.SkillAssessmentSettings) http.Handler {
	return NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Inventory:           &uploadTokenStore{inst: inventory.AgentInstallation{OrganizationID: "org-1"}},
		Assets:              assets,
		Models:              models,
		Assessments:         &autoSettingsStore{settings: settings},
		AutoEnqueuer:        enqueuer,
		SkillUploadMaxBytes: 50 << 20,
	})
}

var autoAssessmentEnabled = assessment.SkillAssessmentSettings{AutoEnabled: true}

func TestUploadSkillContentEnqueuesExistingVersions(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1", "v2"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouter(assets, enqueuer, uploadTestModels(t), autoAssessmentEnabled)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated || !assets.stored {
		t.Fatalf("upload status=%d stored=%v body=%s", rec.Code, assets.stored, rec.Body.String())
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(enqueuer.calls))
	}
	call := enqueuer.calls[0]
	if call.orgID != "org-1" || call.origin != "auto" || len(call.versionIDs) != 2 || call.versionIDs[0] != "v1" {
		t.Fatalf("enqueue call = %+v", call)
	}
	if !call.usePolicy {
		t.Fatal("upload trigger must pass the policy derived from the current model view")
	}
	if call.policy.ModelDigest == "" || call.policy.ModelProfile != "general" {
		t.Fatalf("policy model binding = %+v", call.policy)
	}
	if call.policy.ModelRevision != "r1" {
		t.Fatalf("policy model revision = %q, want r1", call.policy.ModelRevision)
	}
	if call.policy.SemanticVersion != assessment.SemanticDetectorVersion || call.policy.PromptVersion != assessment.SemanticPromptVersion {
		t.Fatalf("policy versions = %+v", call.policy)
	}
	if len(call.policy.Detectors) != 1 || call.policy.Detectors[0] != "ai" {
		t.Fatalf("policy detectors = %v", call.policy.Detectors)
	}
}

func TestUploadSkillContentExistingContentStillEnqueues(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{exists: true, versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouter(assets, enqueuer, uploadTestModels(t), autoAssessmentEnabled)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("existing content status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if assets.stored {
		t.Fatal("existing content must not be stored again")
	}
	if len(enqueuer.calls) != 1 || len(enqueuer.calls[0].versionIDs) != 1 {
		t.Fatalf("existing content must still enqueue: %+v", enqueuer.calls)
	}
}

func TestUploadSkillContentSkipsAutoWhenDisabled(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouter(assets, enqueuer, uploadTestModels(t), assessment.SkillAssessmentSettings{AutoEnabled: false})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated || !assets.stored {
		t.Fatalf("upload status=%d stored=%v", rec.Code, assets.stored)
	}
	if len(enqueuer.calls) != 0 {
		t.Fatalf("auto_enabled=false must not enqueue: %+v", enqueuer.calls)
	}
}

func TestUploadSkillContentSkipsAutoWhenSettingsUnavailable(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := NewRouter(Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Inventory:           &uploadTokenStore{inst: inventory.AgentInstallation{OrganizationID: "org-1"}},
		Assets:              assets,
		Models:              uploadTestModels(t),
		AutoEnqueuer:        enqueuer,
		SkillUploadMaxBytes: 50 << 20,
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(enqueuer.calls) != 0 {
		t.Fatalf("unreadable settings must not enqueue: %+v", enqueuer.calls)
	}
}

func TestUploadSkillContentSkipsAutoWhenModelUnavailable(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouter(assets, enqueuer, nil, autoAssessmentEnabled)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload must succeed without a model: %d %s", rec.Code, rec.Body.String())
	}
	if len(enqueuer.calls) != 0 {
		t.Fatalf("ai without a model must not enqueue: %+v", enqueuer.calls)
	}
}

func TestUploadSkillContentIgnoresEnqueueFailure(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{err: errors.New("queue down")}
	handler := uploadTestRouter(assets, enqueuer, uploadTestModels(t), autoAssessmentEnabled)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated {
		t.Fatalf("enqueue failure must never fail the upload: %d %s", rec.Code, rec.Body.String())
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue attempts = %d, want 1", len(enqueuer.calls))
	}
}

// uploadTestRouterWithOptions builds the router with deployment auto-assessment
// settings injected, mirroring app.RunAPI.
func uploadTestRouterWithOptions(assets *uploadAssetStore, enqueuer assessment.AutoEnqueuer, models *modelprovider.Service, settings assessment.SkillAssessmentSettings, mutate func(*Options)) http.Handler {
	opts := Options{
		Logger:              slog.New(slog.NewTextHandler(io.Discard, nil)),
		Inventory:           &uploadTokenStore{inst: inventory.AgentInstallation{OrganizationID: "org-1"}},
		Assets:              assets,
		Models:              models,
		Assessments:         &autoSettingsStore{settings: settings},
		AutoEnqueuer:        enqueuer,
		SkillUploadMaxBytes: 50 << 20,
	}
	if mutate != nil {
		mutate(&opts)
	}
	return NewRouter(opts)
}

func TestUploadSkillContentStaticOnlyEnqueuesWithoutModel(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouterWithOptions(assets, enqueuer, nil, autoAssessmentEnabled, func(o *Options) {
		o.AutoDetectors = []string{"static"}
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(enqueuer.calls) != 1 || !enqueuer.calls[0].usePolicy {
		t.Fatalf("static-only auto assessment must enqueue without a model: %+v", enqueuer.calls)
	}
	call := enqueuer.calls[0]
	if len(call.policy.Detectors) != 1 || call.policy.Detectors[0] != "static" {
		t.Fatalf("policy detectors = %v, want [static]", call.policy.Detectors)
	}
	if call.policy.ModelDigest != "" || call.policy.ModelProfile != "" {
		t.Fatalf("static-only policy must not bind a model: %+v", call.policy)
	}
	if !call.policy.ModelAvailable() {
		t.Fatal("static-only policy must be runnable without a model")
	}
}

func TestUploadSkillContentUsesConfiguredAutoModelProfile(t *testing.T) {
	archive := skillArchive(t)
	assets := &uploadAssetStore{versions: []string{"v1"}}
	enqueuer := &recordingAutoEnqueuer{}
	handler := uploadTestRouterWithOptions(assets, enqueuer, uploadTestModels(t), autoAssessmentEnabled, func(o *Options) {
		o.AutoDetectors = []string{"ai"}
		o.AutoModelProfile = "strict"
	})

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, uploadRequest(t, archive))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload status=%d body=%s", rec.Code, rec.Body.String())
	}
	if len(enqueuer.calls) != 1 {
		t.Fatalf("enqueue calls = %d, want 1", len(enqueuer.calls))
	}
	call := enqueuer.calls[0]
	if call.policy.ModelProfile != "strict" {
		t.Fatalf("policy model profile = %q, want strict", call.policy.ModelProfile)
	}
	if call.policy.ModelDigest == "" {
		t.Fatal("AI policy must bind the configuration hash")
	}
}

func TestUploadSkillBodyLimitAndLegacyHeader(t *testing.T) {
	archive := skillArchive(t)
	for _, tc := range []struct {
		name  string
		limit int64
		want  int
	}{
		{"exact", int64(len(archive)), http.StatusCreated},
		{"one byte too large", int64(len(archive)) - 1, http.StatusRequestEntityTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assets := &uploadAssetStore{}
			handler := NewRouter(Options{
				Inventory: &uploadTokenStore{inst: inventory.AgentInstallation{OrganizationID: "org-1"}},
				Assets:    assets, SkillUploadMaxBytes: tc.limit,
			})
			req := uploadRequest(t, archive)
			req.Header.Set("X-Axivow-Manifest", "ignored legacy value")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != tc.want || assets.stored != (tc.want == http.StatusCreated) {
				t.Fatalf("status=%d stored=%v body=%s", rec.Code, assets.stored, rec.Body)
			}
		})
	}
}
