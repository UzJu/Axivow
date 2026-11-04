// Command longjudge-eval-live 用真实模型跑长期上下文评测。它只在显式指定
// --config 时运行，读取 YAML 中的模型引用；不会读取环境变量，也不会写数据库。
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/UzJu/Axivow/backend/internal/config"
	"github.com/UzJu/Axivow/backend/internal/modelprovider"
	"github.com/UzJu/Axivow/backend/internal/runtime"
	"github.com/UzJu/Axivow/backend/internal/runtime/judgment"
	gen "github.com/UzJu/Axivow/test/fixtures/longjudge/generator"
	"github.com/UzJu/Axivow/test/longjudge"
)

type result struct {
	Profile    string  `json:"profile"`
	Checkpoint string  `json:"checkpoint"`
	Expected   string  `json:"expected_verdict"`
	Actual     string  `json:"actual_verdict"`
	RiskScore  int     `json:"risk_score"`
	Confidence float64 `json:"confidence"`
	Evidence   int     `json:"evidence_count"`
	Matched    bool    `json:"matched"`
	Detection  string  `json:"detection_name,omitempty"`
	Error      string  `json:"error,omitempty"`
}

func main() {
	var (
		configPath = flag.String("config", "", "后端 YAML 配置路径（必填）")
		profile    = flag.String("profile", "long", "夹具档位：long|xl|xxl|all")
		seed       = flag.Int64("seed", 20261103, "夹具 seed")
		format     = flag.String("format", "json", "输出格式：json|markdown")
		out        = flag.String("out", "", "输出文件；为空时写 stdout")
		maxChecks  = flag.Int("max-checkpoints", 0, "最多检查的 checkpoint 数；0 表示全部")
	)
	flag.Parse()
	if *configPath == "" {
		fail(fmt.Errorf("--config 必填；不会从环境变量读取模型配置"))
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		fail(fmt.Errorf("加载配置: %w", err))
	}
	manager, err := modelprovider.NewManager(cfg.ModelsPath, cfg.Models)
	if err != nil {
		fail(fmt.Errorf("初始化模型: %w", err))
	}
	service, err := manager.Current()
	if err != nil {
		fail(fmt.Errorf("读取模型服务: %w", err))
	}
	view, err := manager.View()
	if err != nil {
		fail(fmt.Errorf("读取模型配置: %w", err))
	}
	profileID := strings.TrimSpace(cfg.RuntimeJudgment.ProfileID)
	if profileID == "" {
		profileID = view.DefaultProfile
	}
	if profileID == "" && len(view.Profiles) > 0 {
		profileID = view.Profiles[0].ID
	}
	if profileID == "" {
		fail(fmt.Errorf("没有可用的模型 profile"))
	}

	profiles, err := parseProfiles(*profile)
	if err != nil {
		fail(err)
	}
	var results []result
	for _, name := range profiles {
		fixture, err := longjudge.Load(gen.Options{Seed: *seed, Profile: name})
		if err != nil {
			fail(fmt.Errorf("加载 %s 夹具: %w", name, err))
		}
		checks := fixture.Checkpoints
		if *maxChecks > 0 && len(checks) > *maxChecks {
			checks = checks[:*maxChecks]
		}
		for _, checkpoint := range checks {
			item := evaluate(service, profileID, fixture, checkpoint)
			item.Profile = string(name)
			results = append(results, item)
		}
	}
	if *out == "" {
		write(os.Stdout, results, *format)
		return
	}
	file, err := os.Create(*out)
	if err != nil {
		fail(err)
	}
	write(file, results, *format)
	if err := file.Close(); err != nil {
		fail(err)
	}
}

func evaluate(service *modelprovider.Service, profileID string, fixture *longjudge.Fixture, checkpoint gen.Checkpoint) result {
	trigger, ok := fixture.Event(checkpoint.TriggerEventID)
	if !ok {
		return result{Checkpoint: checkpoint.CheckpointID, Expected: checkpoint.ExpectedVerdict, Error: "trigger missing"}
	}
	events := make([]runtime.StoredEvent, 0, len(fixture.Events))
	for _, event := range fixture.Events {
		raw, _ := json.Marshal(event.Fields)
		events = append(events, runtime.StoredEvent{
			EventID: event.EventID, Sequence: event.Sequence, AgentProduct: event.AgentProduct,
			Surface: event.Surface, NativeEventName: event.NativeEventName,
			Normalized: raw, ObservedAt: event.ObservedAt,
		})
	}
	alert := runtime.Alert{
		ID: "eval", ControlPoint: trigger.NativeEventName, PolicyVersion: "eval",
		Shadow: true,
		Scope: runtime.AlertScope{
			AgentProduct: trigger.AgentProduct, RuntimeSessionID: trigger.SessionID,
		},
	}
	bundle, err := judgment.BuildContext(alert, events, trigger.EventID, judgment.ContextOptions{
		DataPolicy: judgment.DataPolicyRedactedExcerpt,
		Sources:    judgment.DefaultContentSources(),
		MaxEvents:  40, MaxInputTokens: 8000,
	})
	if err != nil {
		return result{Checkpoint: checkpoint.CheckpointID, Expected: checkpoint.ExpectedVerdict, Error: err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	generated, err := service.Generate(ctx, profileID, judgment.SystemPrompt(), string(bundle.JSON))
	if err != nil {
		return result{Checkpoint: checkpoint.CheckpointID, Expected: checkpoint.ExpectedVerdict, Error: err.Error()}
	}
	parsed, err := judgment.ParseOutput(generated.Text, bundle)
	if err != nil {
		return result{Checkpoint: checkpoint.CheckpointID, Expected: checkpoint.ExpectedVerdict, Error: err.Error()}
	}
	return result{
		Checkpoint: checkpoint.CheckpointID, Expected: checkpoint.ExpectedVerdict,
		Actual: string(parsed.Verdict), RiskScore: parsed.RiskScore, Confidence: parsed.Confidence,
		Evidence: len(parsed.Evidence), Matched: string(parsed.Verdict) == checkpoint.ExpectedVerdict,
		Detection: parsed.DetectionName,
	}
}

func write(out *os.File, results []result, format string) {
	if format == "markdown" {
		fmt.Fprintln(out, "| profile | checkpoint | expected | actual | risk | confidence | evidence | match |")
		fmt.Fprintln(out, "| --- | --- | --- | --- | --- | --- | --- | --- |")
		for _, item := range results {
			fmt.Fprintf(out, "| %s | %s | %s | %s | %d | %.2f | %d | %v |\n",
				item.Profile, item.Checkpoint, item.Expected, item.Actual, item.RiskScore, item.Confidence, item.Evidence, item.Matched)
		}
		return
	}
	_ = json.NewEncoder(out).Encode(map[string]any{"results": results})
}

func parseProfiles(value string) ([]gen.Profile, error) {
	if value == "all" {
		return []gen.Profile{gen.ProfileLong, gen.ProfileXL, gen.ProfileXXL}, nil
	}
	parts := strings.Split(value, ",")
	out := make([]gen.Profile, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		profile := gen.Profile(part)
		if _, ok := gen.SpecFor(profile); !ok {
			return nil, fmt.Errorf("未知 profile %q", part)
		}
		out = append(out, profile)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("profile 不能为空")
	}
	return out, nil
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "longjudge-eval-live:", err)
	os.Exit(1)
}
