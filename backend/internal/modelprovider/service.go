package modelprovider

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go.yaml.in/yaml/v3"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	ErrNotConfigured   = errors.New("model_not_configured")
	ErrBusy            = errors.New("model_busy")
	ErrUnavailable     = errors.New("model_unavailable")
	ErrInvalidOutput   = errors.New("model_invalid_output")
	ErrOutputTruncated = errors.New("model_output_truncated")
	// ErrContextOverflow marks a request rejected because its input exceeds the
	// model's usable context, whether rejected locally before the call or by
	// the upstream provider. Callers match it with errors.Is and keep the
	// ErrUnavailable semantics for upstream status errors.
	ErrContextOverflow = errors.New("model_context_overflow")
)

// upstreamStatusError 保留模型服务的 HTTP 状态码，用于区分限流、鉴权失败和
// 上游故障。非 2xx 时读取有限正文片段，仅用于识别 IP 白名单与网页/WAF 响应；
// 错误文本与日志只包含状态码，不包含响应正文。
type upstreamStatusError struct {
	status      int
	detail      string
	contentType string
	// contextOverflow is set when the status and body identify a request that
	// exceeded the model context; it only changes error classification.
	contextOverflow bool
}

func (e *upstreamStatusError) Error() string { return fmt.Sprintf("model_http_status_%d", e.status) }

func (e *upstreamStatusError) Unwrap() error { return ErrUnavailable }

// Is keeps both sentinel contracts after wrapping: every upstream status is an
// ErrUnavailable, and an identified context overflow is also ErrContextOverflow.
func (e *upstreamStatusError) Is(target error) bool {
	return target == ErrContextOverflow && e.contextOverflow
}

// HTTPStatus 返回上游状态码，供调用方写入执行详情。
func (e *upstreamStatusError) HTTPStatus() int { return e.status }

// upstreamBodyLimit bounds how much of a non-2xx response is inspected for
// access-control error markers. The snippet never leaves this package.
const upstreamBodyLimit = 2 << 10

// contextOverflowMarkers are phrases providers use when a request exceeds the
// model's usable input/context capacity. They are only trusted for
// request-shaped status codes so a generic bad request or a server failure is
// never reclassified as a context overflow.
var contextOverflowMarkers = []string{
	"context length",
	"context_length",
	"context window",
	"context_window",
	"maximum context",
	"max context",
	"prompt is too long",
	"input is too long",
	"reduce the length",
	"too many tokens",
	"token limit",
	"too long",
}

// contextOverflowStatus limits body-based overflow classification to statuses
// providers use for an oversized request body.
func contextOverflowStatus(status int) bool {
	return status == http.StatusBadRequest || status == http.StatusRequestEntityTooLarge || status == http.StatusUnprocessableEntity
}

func newUpstreamStatusError(status int, body io.Reader, contentType string) *upstreamStatusError {
	raw, _ := io.ReadAll(io.LimitReader(body, upstreamBodyLimit))
	detail := strings.ToLower(string(raw))
	err := &upstreamStatusError{status: status, detail: detail, contentType: strings.ToLower(contentType)}
	if contextOverflowStatus(status) {
		for _, marker := range contextOverflowMarkers {
			if strings.Contains(detail, marker) {
				err.contextOverflow = true
				break
			}
		}
	}
	return err
}

// inputTooLargeError reports the local pre-call bound. It is a context
// overflow class so callers treat local and upstream overflow identically,
// while the message keeps the historical code for logs and diagnostics.
type inputTooLargeError struct{}

func (inputTooLargeError) Error() string { return "model_input_too_large" }

func (inputTooLargeError) Is(target error) bool { return target == ErrContextOverflow }

var errModelInputTooLarge = inputTooLargeError{}

type profileClient struct {
	profile  Profile
	provider Provider
	client   *http.Client
	slots    chan struct{}
	// judgmentSlots caps asynchronous continuous-judgment calls below the
	// total so case reviews always have free total slots. Nil means no
	// reservation (the profile allows a single concurrent call).
	judgmentSlots chan struct{}
}

// WorkloadClass selects admission control. Synchronous callers keep the
// fail-fast behavior; asynchronous callers wait for capacity instead of
// turning a busy profile into a permanent failure.
type WorkloadClass int

const (
	WorkloadJudgment WorkloadClass = iota
	WorkloadReview
)

// QueuedGenerator admits asynchronous calls by waiting for profile capacity.
type QueuedGenerator interface {
	GenerateQueued(ctx context.Context, profileID, system, input string, maxOutputTokens int, class WorkloadClass) (Result, error)
}

type workloadContextKey struct{}

// WithWorkload marks a context as asynchronous background work. Shared
// Generate/GenerateLimited calls then wait for capacity under the class's
// admission limits instead of failing fast with ErrBusy. Synchronous callers
// do not set it, so their fail-fast contract is unchanged.
func WithWorkload(ctx context.Context, class WorkloadClass) context.Context {
	return context.WithValue(ctx, workloadContextKey{}, class)
}

func workloadFromContext(ctx context.Context) (WorkloadClass, bool) {
	class, ok := ctx.Value(workloadContextKey{}).(WorkloadClass)
	return class, ok
}

type Service struct {
	ledger    BudgetLedger
	testMu    sync.Mutex
	lastTest  map[string]time.Time
	config    Config
	profiles  map[string]*profileClient
	metaMu    sync.Mutex
	metaCache map[string]modelMeta
}

type ProviderView struct {
	Name                 string   `json:"name"`
	SecretFile           string   `json:"secret_file"`
	AllowedPrivateCIDRs  []string `json:"allowed_private_cidrs,omitempty"`
	ID                   string   `json:"id"`
	Protocol             string   `json:"protocol"`
	BaseURL              string   `json:"base_url"`
	CredentialConfigured bool     `json:"credential_configured"`
	// CredentialUpdatedAt is the Secret file modification time. It is metadata
	// only; the credential value itself is never readable through the API.
	CredentialUpdatedAt *time.Time `json:"credential_updated_at,omitempty"`
}
type ConfigurationView struct {
	ConfigurationHash   string         `json:"configuration_hash"`
	Revision            string         `json:"revision"`
	Providers           []ProviderView `json:"providers"`
	Profiles            []Profile      `json:"profiles"`
	DefaultProfile      string         `json:"default_profile,omitempty"`
	ConfigurationSource string         `json:"configuration_source"`
}
type Result struct {
	Text         string `json:"-"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	LatencyMS    int64  `json:"latency_ms"`
}

func New(c Config) (*Service, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	s := &Service{config: c, profiles: map[string]*profileClient{}, lastTest: map[string]time.Time{}, metaCache: map[string]modelMeta{}}
	for _, profile := range c.Profiles {
		for _, provider := range c.Providers {
			if provider.ID == profile.Provider {
				if provider.Secret == "" {
					return nil, errors.New("模型凭据未加载")
				}
				s.profiles[profile.ID] = newProfileClient(profile, provider)
			}
		}
	}
	return s, nil
}

// acquire admits one call. Synchronous callers (class < 0) keep the existing
// fail-fast contract; asynchronous callers wait for a slot until ctx ends.
// Judgments also hold a judgment token so they cannot consume the capacity
// reserved for reviews.
func (p *profileClient) acquire(ctx context.Context, class WorkloadClass) (func(), error) {
	if class < 0 {
		select {
		case p.slots <- struct{}{}:
			return func() { <-p.slots }, nil
		default:
			return nil, ErrBusy
		}
	}
	if class == WorkloadJudgment && p.judgmentSlots != nil {
		select {
		case p.judgmentSlots <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case p.slots <- struct{}{}:
			return func() {
				<-p.slots
				<-p.judgmentSlots
			}, nil
		case <-ctx.Done():
			<-p.judgmentSlots
			return nil, ctx.Err()
		}
	}
	select {
	case p.slots <- struct{}{}:
		return func() { <-p.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// newProfileClient partitions profile capacity: judgments may occupy at most
// total-reviewReserve, so a review backlog is never starved by continuous
// judgments. Reviews and synchronous calls can use the whole profile.
func newProfileClient(profile Profile, provider Provider) *profileClient {
	total := profile.MaxConcurrency
	reviewReserve := 0
	if total >= 2 {
		reviewReserve = total / 4
		if reviewReserve < 1 {
			reviewReserve = 1
		}
	}
	var judgmentSlots chan struct{}
	if judgment := total - reviewReserve; judgment > 0 && judgment < total {
		judgmentSlots = make(chan struct{}, judgment)
	}
	return &profileClient{
		profile: profile, provider: provider, client: safeClient(provider),
		slots: make(chan struct{}, total), judgmentSlots: judgmentSlots,
	}
}

func (s *Service) View() ConfigurationView {
	v := ConfigurationView{Providers: []ProviderView{}, Profiles: []Profile{}, ConfigurationSource: "yaml"}
	if s == nil {
		return v
	}
	canonical, _ := yaml.Marshal(s.config)
	sum := sha256.Sum256(canonical)
	v.ConfigurationHash = hex.EncodeToString(sum[:])
	v.Revision = s.config.Revision
	v.Profiles = append(v.Profiles, s.config.Profiles...)
	v.DefaultProfile = s.config.DefaultProfile
	for _, p := range s.config.Providers {
		v.Providers = append(v.Providers, ProviderView{ID: p.ID, Name: p.Name, SecretFile: p.SecretFile, AllowedPrivateCIDRs: p.AllowedPrivateCIDRs, Protocol: p.Protocol, BaseURL: p.BaseURL, CredentialConfigured: p.Secret != ""})
	}
	return v
}

// Generate is the shared model invocation entry point for all server features. Callers enforce organization/data
// authorization before supplying any content. No automatic retries/fallbacks.
func (s *Service) Generate(ctx context.Context, profileID, system, input string) (Result, error) {
	return s.generate(ctx, profileID, system, input, 0)
}

// GenerateLimited applies a per-call completion cap without changing the
// shared profile. maxOutputTokens <= 0 keeps the profile value. It fails fast
// with ErrBusy unless ctx was marked with WithWorkload.
func (s *Service) GenerateLimited(ctx context.Context, profileID, system, input string, maxOutputTokens int) (Result, error) {
	return s.generate(ctx, profileID, system, input, maxOutputTokens)
}

// GenerateQueued is the asynchronous entry point: it waits for profile
// capacity (bounded by ctx) instead of returning ErrBusy, and judgment calls
// are capped below the total so case reviews keep reserved capacity.
func (s *Service) GenerateQueued(ctx context.Context, profileID, system, input string, maxOutputTokens int, class WorkloadClass) (Result, error) {
	return s.generateQueued(ctx, profileID, system, input, maxOutputTokens, class)
}

func (s *Service) generate(ctx context.Context, profileID, system, input string, maxOutputTokens int) (Result, error) {
	class := WorkloadClass(-1)
	if marked, ok := workloadFromContext(ctx); ok {
		class = marked
	}
	return s.generateWith(ctx, profileID, system, input, maxOutputTokens, class)
}

func (s *Service) generateQueued(ctx context.Context, profileID, system, input string, maxOutputTokens int, class WorkloadClass) (Result, error) {
	return s.generateWith(ctx, profileID, system, input, maxOutputTokens, class)
}

func (s *Service) generateWith(ctx context.Context, profileID, system, input string, maxOutputTokens int, class WorkloadClass) (Result, error) {
	if s == nil {
		return Result{}, ErrNotConfigured
	}
	if profileID == "" {
		profileID = s.config.DefaultProfile
	}
	p := s.profiles[profileID]
	if p == nil || p.profile.Kind == "embedding" {
		return Result{}, ErrNotConfigured
	}
	profile := p.profile
	if meta := s.cachedModelMeta(profileID); meta.window > 0 || meta.inputLimit > 0 {
		if profile.ContextWindow == 0 {
			profile.ContextWindow = meta.window
		}
		if profile.MaxInputTokens == 0 {
			profile.MaxInputTokens = meta.inputLimit
		}
	}
	release, err := p.acquire(ctx, class)
	if err != nil {
		return Result{}, err
	}
	defer release()
	ctx, cancel := context.WithTimeout(ctx, p.profile.Timeout())
	defer cancel()
	outputLimit := p.profile.MaxOutputTokens
	if maxOutputTokens > 0 && maxOutputTokens < outputLimit {
		outputLimit = maxOutputTokens
	}
	if len(system)+len(input) > modelInputByteLimit(profile, outputLimit) {
		return Result{}, errModelInputTooLarge
	}
	body := map[string]any{"model": p.profile.Model, "stream": false}
	route := "/chat/completions"
	if p.provider.Protocol == "anthropic" {
		route = "/messages"
		body["max_tokens"] = outputLimit
		body["system"] = system
		body["messages"] = []map[string]string{{"role": "user", "content": input}}
	} else {
		field := p.provider.MaxTokensField
		if field == "" {
			field = "max_tokens"
		}
		body[field] = outputLimit
		body["messages"] = []map[string]string{{"role": "system", "content": system}, {"role": "user", "content": input}}
	}
	settle, err := s.reserve(ctx, p, len(system)+len(input), outputLimit)
	if err != nil {
		return Result{}, err
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return Result{}, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(p.provider.BaseURL, "/")+route, bytes.NewReader(encoded))
	if err != nil {
		return Result{}, ErrUnavailable
	}
	req.Header.Set("Content-Type", "application/json")
	if p.provider.Protocol == "anthropic" {
		req.Header.Set("x-api-key", p.provider.Secret)
		req.Header.Set("anthropic-version", "2023-06-01")
	} else {
		req.Header.Set("Authorization", "Bearer "+p.provider.Secret)
	}
	started := time.Now()
	resp, err := p.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return Result{}, ctx.Err()
		}
		return Result{}, ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, newUpstreamStatusError(resp.StatusCode, resp.Body, resp.Header.Get("Content-Type"))
	} // Never return provider bodies or credential-bearing errors.
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		// A deadline or client cancellation during the body read is a timeout,
		// not invalid model output; masking it hides the real failure class.
		if ctxErr := ctx.Err(); ctxErr != nil {
			return Result{}, ctxErr
		}
		return Result{}, ErrUnavailable
	}
	if len(raw) > 1<<20 {
		return Result{}, ErrInvalidOutput
	}
	var wire struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			}
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		StopReason string `json:"stop_reason"`
		Usage      struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			Input      int `json:"input_tokens"`
			Output     int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal(raw, &wire) != nil {
		return Result{}, ErrInvalidOutput
	}
	result := Result{LatencyMS: time.Since(started).Milliseconds()}
	if p.provider.Protocol == "anthropic" {
		switch wire.StopReason {
		case "end_turn":
		case "max_tokens":
			return Result{}, ErrOutputTruncated
		default:
			return Result{}, ErrInvalidOutput
		}
		for _, c := range wire.Content {
			if c.Type == "text" {
				result.Text += c.Text
			}
		}
		result.InputTokens = wire.Usage.Input
		result.OutputTokens = wire.Usage.Output
	} else {
		if len(wire.Choices) != 1 {
			return Result{}, ErrInvalidOutput
		}
		switch wire.Choices[0].FinishReason {
		case "stop":
		case "length":
			return Result{}, ErrOutputTruncated
		default:
			return Result{}, ErrInvalidOutput
		}
		result.Text = wire.Choices[0].Message.Content
		result.InputTokens = wire.Usage.Prompt
		result.OutputTokens = wire.Usage.Completion
	}
	if strings.TrimSpace(result.Text) == "" {
		return Result{}, ErrInvalidOutput
	}
	settle(result.InputTokens, result.OutputTokens)
	return result, nil
}

// Test sends a fixed synthetic prompt, never Skill or user content.
func (s *Service) Test(ctx context.Context, id string) (Result, error) {
	if s == nil || s.profiles[id] == nil {
		return Result{}, ErrNotConfigured
	}
	s.testMu.Lock()
	last := s.lastTest[id]
	if time.Since(last) < 10*time.Second {
		s.testMu.Unlock()
		return Result{}, ErrBusy
	}
	s.lastTest[id] = time.Now()
	s.testMu.Unlock()

	result, err := s.Generate(ctx, id, "Return only the exact text AXIVOW_OK.", "Connection test.")
	if err == nil && strings.TrimSpace(result.Text) != "AXIVOW_OK" {
		return Result{}, ErrInvalidOutput
	}
	return result, err
}

// Analyze remains a compatibility adapter; new consumers use Generate.
func (s *Service) Analyze(ctx context.Context, profileID, system, input string) (Result, error) {
	return s.Generate(ctx, profileID, system, input)
}

// ResolveProfile lets any business feature resolve an explicit or global default
// model without knowing providers, credentials, or protocol details.
func (s *Service) ResolveProfile(id string) (Profile, error) {
	if s == nil {
		return Profile{}, ErrNotConfigured
	}
	if id == "" {
		id = s.config.DefaultProfile
	}
	p := s.profiles[id]
	if p == nil {
		return Profile{}, ErrNotConfigured
	}
	profile := p.profile
	if meta := s.cachedModelMeta(id); meta.window > 0 || meta.inputLimit > 0 {
		if profile.ContextWindow == 0 {
			profile.ContextWindow = meta.window
		}
		if profile.MaxInputTokens == 0 {
			profile.MaxInputTokens = meta.inputLimit
		}
	}
	s.startContextDiscovery(id, p)
	return profile, nil
}
