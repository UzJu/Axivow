package judgment

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
)

// detectionModelAdapter lets the detection package use the same model source
// as judgment without importing modelprovider into the analyzer.
// EmbeddingModel is the provider-backed L2 surface. *modelprovider.Service
// implements it; tests may provide a deterministic fake.
type EmbeddingModel interface {
	Embed(ctx context.Context, profileID string, texts []string) ([][]float32, error)
}

// EmbeddingSource resolves the current embedding provider on each analysis.
type EmbeddingSource func() (EmbeddingModel, error)

type detectionEmbedderAdapter struct {
	source    EmbeddingSource
	profileID string
}

func (a detectionEmbedderAdapter) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	if a.source == nil || a.profileID == "" {
		return nil, fmt.Errorf("embedding_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return nil, err
	}
	return model.Embed(ctx, a.profileID, texts)
}

type detectionModelAdapter struct {
	source ModelSource
}

func (a detectionModelAdapter) Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error) {
	if a.source == nil {
		return detection.ModelResult{}, fmt.Errorf("model_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return detection.ModelResult{}, err
	}
	result, err := model.Generate(ctx, profileID, system, input)
	if err != nil {
		// Keep both error identities: the async analyzer refits on
		// detection.ErrContextOverflow, while the synchronous failure mapping
		// classifies modelprovider.ErrContextOverflow.
		if errors.Is(err, modelprovider.ErrContextOverflow) {
			return detection.ModelResult{}, fmt.Errorf("%w: %w", detection.ErrContextOverflow, err)
		}
		return detection.ModelResult{}, err
	}
	return detection.ModelResult{
		Text: result.Text, ModelName: profileID,
		InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
	}, nil
}

// GenerateLimited forwards the synchronous per-call output cap when the model
// implementation supports it. Fakes and other implementations fall back to
// the shared Generate path.
func (a detectionModelAdapter) GenerateLimited(ctx context.Context, profileID, system, input string, maxOutputTokens int) (detection.ModelResult, error) {
	if a.source == nil {
		return detection.ModelResult{}, fmt.Errorf("model_source_missing")
	}
	model, err := a.source()
	if err != nil {
		return detection.ModelResult{}, err
	}
	limited, ok := model.(interface {
		GenerateLimited(context.Context, string, string, string, int) (modelprovider.Result, error)
	})
	if !ok {
		return a.Generate(ctx, profileID, system, input)
	}
	result, err := limited.GenerateLimited(ctx, profileID, system, input, maxOutputTokens)
	if err != nil {
		if errors.Is(err, modelprovider.ErrContextOverflow) {
			return detection.ModelResult{}, fmt.Errorf("%w: %w", detection.ErrContextOverflow, err)
		}
		return detection.ModelResult{}, err
	}
	return detection.ModelResult{
		Text: result.Text, ModelName: profileID,
		InputTokens: result.InputTokens, OutputTokens: result.OutputTokens,
	}, nil
}

// experimentFindingStore tags new findings with the resolved experiment before
// persistence. First attribution wins: a finding that already carries an
// experiment (or one merged from a prior observation) is never relabeled.
type experimentFindingStore struct {
	detection.Store
	experimentID string
	arm          string
}

// The synchronous pass type-asserts its store to detection.SemanticStateReader
// to preserve the async-owned incremental cursor. Embedding detection.Store
// alone would hide that optional capability, so the wrapper always exposes it.
var _ detection.SemanticStateReader = experimentFindingStore{}

func (s experimentFindingStore) UpsertFinding(ctx context.Context, finding detection.Finding) (detection.Finding, error) {
	if finding.ExperimentID == "" {
		finding.ExperimentID = s.experimentID
	}
	if finding.Arm == "" {
		finding.Arm = s.arm
	}
	return s.Store.UpsertFinding(ctx, finding)
}

// UpsertCampaignForFinding keeps the optional campaign recorder reachable
// through the wrapper; embedding alone would hide it from the engine's type
// assertion and silently stop cross-session correlation.
func (s experimentFindingStore) UpsertCampaignForFinding(ctx context.Context, orgID string, finding detection.Finding) error {
	recorder, ok := s.Store.(detection.CampaignRecorder)
	if !ok {
		return nil
	}
	if finding.ExperimentID == "" {
		finding.ExperimentID = s.experimentID
	}
	if finding.Arm == "" {
		finding.Arm = s.arm
	}
	return recorder.UpsertCampaignForFinding(ctx, orgID, finding)
}

// SessionDetectionState forwards the optional semantic-state read through the
// experiment wrapper. When the underlying store cannot read state it reports
// detection.ErrStateNotFound, matching the behavior of using such a store
// directly: the engine takes the "new state" path instead of skipping its own
// write.
func (s experimentFindingStore) SessionDetectionState(ctx context.Context, orgID, sessionID string) (detection.SemanticState, error) {
	reader, ok := s.Store.(detection.SemanticStateReader)
	if !ok {
		return detection.SemanticState{}, detection.ErrStateNotFound
	}
	return reader.SessionDetectionState(ctx, orgID, sessionID)
}

// SessionCoverageGaps forwards the optional related-gap read through the
// experiment wrapper; embedding detection.Store alone would hide it from the
// engine's type assertion.
func (s experimentFindingStore) SessionCoverageGaps(ctx context.Context, orgID, sessionID string, until time.Time) ([]runtime.StoredEvent, error) {
	reader, ok := s.Store.(detection.RelatedCoverageGapReader)
	if !ok {
		return nil, nil
	}
	return reader.SessionCoverageGaps(ctx, orgID, sessionID, until)
}

// RecordDetectionPass keeps the optional pass recorder reachable through the
// experiment wrapper. Embedding detection.Store would hide the capability from
// the engine's type assertion, so experiment/shadow passes would silently stop
// producing observability rows.
func (s experimentFindingStore) RecordDetectionPass(ctx context.Context, record detection.PassRecord) error {
	recorder, ok := s.Store.(detection.PassRecorder)
	if !ok {
		return nil
	}
	return recorder.RecordDetectionPass(ctx, record)
}

// rolloutStore is the optional storage capability used to select the active
// experiment and resolve its most specific rollout for one session.
type rolloutStore interface {
	ListActiveExperiments(context.Context, string, time.Time) ([]string, error)
	ResolveEffectiveRollout(context.Context, string, string, detection.RolloutScope, time.Time) (detection.Rollout, bool, error)
}

// ResolveSessionRollout selects the first active experiment (newest
// effective_from, then experiment_id) that has an effective rollout for this
// session and resolves its arm. A store without rollout support, a storage
// error, or no active experiment keeps the current primary behavior and leaves
// the experiment fields empty.
func (r *Runner) ResolveSessionRollout(ctx context.Context, orgID string, scope detection.RolloutScope, nativeSessionID string) detection.RolloutDecision {
	now := r.now()
	defaultDecision := detection.ResolveArm(detection.ResolveInput{
		OrganizationID: orgID, NativeSessionID: nativeSessionID, Now: now,
	})
	store, ok := r.Store.(rolloutStore)
	if !ok || strings.TrimSpace(orgID) == "" {
		return defaultDecision
	}
	experiments, err := store.ListActiveExperiments(ctx, orgID, now)
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("读取活动检测实验失败，保持 primary 行为", "organization_id", orgID, "error", err)
		}
		return defaultDecision
	}
	rollout, experimentID, found, err := detection.SelectExperimentRollout(experiments,
		func(experimentID string) (detection.Rollout, bool, error) {
			experimentScope := scope
			// session_bucket scope values use the stable 0-99 bucket, which
			// depends on the experiment id, so it is computed per experiment.
			experimentScope.SessionBucket = strconv.Itoa(detection.StableBucket(orgID, nativeSessionID, experimentID))
			return store.ResolveEffectiveRollout(ctx, orgID, experimentID, experimentScope, now)
		})
	if err != nil {
		if r.Logger != nil {
			r.Logger.Warn("解析检测实验 rollout 失败，保持 primary 行为", "organization_id", orgID, "error", err)
		}
		return defaultDecision
	}
	if !found {
		return defaultDecision
	}
	return detection.ResolveArm(detection.ResolveInput{
		OrganizationID: orgID, NativeSessionID: nativeSessionID,
		ExperimentID: experimentID, Rollout: &rollout, Now: now,
	})
}

// ApplyRolloutDecision projects the resolved arm onto a judgment. It only
// restricts execution: control and shadow never enforce, and a canary session
// outside its bucket keeps alerting but cannot block.
func ApplyRolloutDecision(item *Judgment, decision detection.RolloutDecision) {
	if item == nil || decision.Source != detection.DecisionSourceRollout {
		return
	}
	item.ExperimentID = decision.ExperimentID
	item.Arm = string(decision.Arm)
	item.AlertProjection = string(decision.AlertProjection)
	item.WouldBlock = decision.WouldBlock
	switch decision.Arm {
	case detection.ArmControlNoAlert, detection.ArmShadow:
		item.Shadow = true
		item.Enforceable = false
	case detection.ArmCanary:
		if !decision.WouldBlock {
			item.Enforceable = false
		}
	}
	if item.Shadow {
		item.Enforceable = false
	}
	item.AlertSuppressedReason = AlertSuppressedReason(*item)
}

// AlertSuppressedReason returns why this judgment must not project an alert.
// An empty reason means normal projection. Control never alerts; shadow is
// count-only unless explicitly off; canary and primary follow the projection
// gate.
func AlertSuppressedReason(item Judgment) string {
	if strings.TrimSpace(item.ExperimentID) == "" {
		return ""
	}
	projection := detection.AlertProjection(item.AlertProjection)
	switch detection.Arm(item.Arm) {
	case detection.ArmControlNoAlert:
		return "control_no_alert"
	case detection.ArmShadow:
		if projection == detection.AlertProjectionOff {
			return "alert_projection_off"
		}
		return ""
	case detection.ArmCanary, detection.ArmPrimary:
		switch projection {
		case detection.AlertProjectionOff:
			return "alert_projection_off"
		case detection.AlertProjectionCountOnly:
			return "alert_projection_count_only"
		}
		return ""
	default:
		return "experiment_arm_invalid"
	}
}
