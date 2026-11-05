// Command axivow-runtime-eval replays the runtime detection corpus through
// the semantic analyzer. It reads model configuration from YAML only and never
// writes the production database.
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
	"github.com/UzJu/Axivow/backend/internal/runtime/detection"
	"github.com/UzJu/Axivow/backend/internal/runtime/detection/eval"
	"github.com/UzJu/Axivow/test/runtimeeval"
	"github.com/UzJu/Axivow/test/runtimeeval/external"
)

func main() {
	var (
		configPath       = flag.String("config", "configs/backend.yaml", "后端 YAML 配置路径（只读取模型配置）")
		corpusPath       = flag.String("corpus", "", "语料目录；为空时使用内置完整语料")
		tier             = flag.String("tier", "full", "CI 分层：smoke|core|extended|full")
		point            = flag.String("operating-point", "balanced", "operating point：conservative|balanced|sensitive")
		repeat           = flag.Int("repeat", 1, "重复次数（生产门禁建议 3–5）")
		gate             = flag.Bool("gate", false, "按 operating point 执行门禁")
		out              = flag.String("out", "", "报告输出文件；为空写 stdout")
		writePath        = flag.String("write-corpus", "", "把内置完整语料写入目录后退出")
		reportPath       = flag.String("report", "", "只校验已生成的 JSON 报告，不重新调用模型")
		externalPath     = flag.String("external", "", "加载归一化外部 benchmark JSONL（AgentDojo 等）")
		critic           = flag.Bool("critic", false, "启用 metadata-only policy critic 独立评测")
		counterfactual   = flag.Bool("counterfactual", false, "启用模型辅助反事实独立评测")
		maxCases         = flag.Int("max-cases", 0, "最多运行多少个 case（调试用）")
		embeddingProfile = flag.String("embedding-profile", "", "models.yaml 中 kind=embedding 的 Profile；为空使用本地 embedding")
		caseFilter       = flag.String("case", "", "只运行 case ID 包含该子串的用例（调试用）")
		recheck          = flag.String("recheck", "", "只重算既有报告指标并做门禁，不调用模型")
	)
	flag.Parse()

	if *recheck != "" {
		raw, readErr := os.ReadFile(*recheck)
		if readErr != nil {
			fail(readErr)
		}
		var existing eval.Report
		if err := json.Unmarshal(raw, &existing); err != nil {
			fail(err)
		}
		existing = eval.Recompute(existing)
		if *out != "" {
			file, createErr := os.Create(*out)
			if createErr != nil {
				fail(createErr)
			}
			write(file, existing)
			_ = file.Close()
		} else {
			write(os.Stdout, existing)
		}
		if *gate {
			gateConfig := eval.DefaultGate()
			if existing.Tier != "full" {
				gateConfig.RequireFullCorpus = false
			}
			if errs := eval.Check(existing, gateConfig); len(errs) > 0 {
				for _, item := range errs {
					fmt.Fprintln(os.Stderr, "gate:", item)
				}
				os.Exit(1)
			}
		}
		return
	}

	if *reportPath != "" {
		raw, readErr := os.ReadFile(*reportPath)
		if readErr != nil {
			fail(readErr)
		}
		var report eval.Report
		if err := json.Unmarshal(raw, &report); err != nil {
			fail(err)
		}
		gateConfig := eval.DefaultGate()
		if report.Tier != "full" {
			gateConfig.RequireFullCorpus = false
		}
		if errs := eval.Check(report, gateConfig); len(errs) > 0 {
			for _, item := range errs {
				fmt.Fprintln(os.Stderr, "gate:", item)
			}
			os.Exit(1)
		}
		fmt.Println("gate: pass")
		return
	}

	if *writePath != "" {
		if err := writeCorpus(*writePath); err != nil {
			fail(err)
		}
		return
	}

	corpus, err := loadCorpus(*corpusPath)
	if err != nil {
		fail(err)
	}
	if *externalPath != "" {
		externalCases, externalErr := external.LoadJSONL(*externalPath)
		if externalErr != nil {
			fail(externalErr)
		}
		corpus.Cases = externalCases
		corpus.Version = "external-smoke"
	}
	if errs := runtimeeval.Validate(corpus.Cases); len(errs) > 0 {
		for _, item := range errs {
			fmt.Fprintln(os.Stderr, "corpus:", item)
		}
		os.Exit(1)
	}
	cases := runtimeeval.Tier(corpus.Cases, *tier)
	if *caseFilter != "" {
		filtered := cases[:0]
		for _, item := range cases {
			if strings.Contains(item.ID, *caseFilter) {
				filtered = append(filtered, item)
			}
		}
		cases = filtered
	}
	if *maxCases > 0 && len(cases) > *maxCases {
		cases = cases[:*maxCases]
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		fail(fmt.Errorf("加载配置: %w", err))
	}
	manager, err := modelprovider.NewManager(cfg.ModelsPath, cfg.Models)
	if err != nil {
		fail(fmt.Errorf("初始化模型: %w", err))
	}
	profileID := strings.TrimSpace(cfg.RuntimeJudgment.ProfileID)
	if profileID == "" {
		view, viewErr := manager.View()
		if viewErr != nil {
			fail(viewErr)
		}
		profileID = view.DefaultProfile
		if profileID == "" && len(view.Profiles) > 0 {
			profileID = view.Profiles[0].ID
		}
	}
	if profileID == "" {
		fail(fmt.Errorf("没有可用的模型 profile"))
	}
	plan := planForPoint(*point)
	if *embeddingProfile != "" {
		plan.EmbeddingProfile = *embeddingProfile
	}
	if *critic {
		plan.MetadataCritic = true
		plan.MaxModelCallsPerTurn = 2
	}
	if *counterfactual {
		plan.Counterfactual = true
		plan.MaxModelCallsPerTurn = 2
	}
	embeddingSource := func() (detection.Embedder, error) {
		service, currentErr := manager.Current()
		if currentErr != nil {
			return nil, currentErr
		}
		return liveEmbedder{service: service, profileID: *embeddingProfile}, nil
	}
	modelSource := func() (eval.Model, error) {
		service, currentErr := manager.Current()
		if currentErr != nil {
			return nil, currentErr
		}
		return liveModel{service: service}, nil
	}

	var results []eval.Report
	for i := 0; i < *repeat; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		report := eval.Evaluate(ctx, cases, modelSource, embeddingSource, profileID, plan, *tier, *point)
		cancel()
		report.GeneratedAt = time.Now().UTC()
		results = append(results, report)
	}
	combined := combine(results)
	if *out == "" {
		write(os.Stdout, combined)
	} else {
		file, err := os.Create(*out)
		if err != nil {
			fail(err)
		}
		write(file, combined)
		if err := file.Close(); err != nil {
			fail(err)
		}
	}
	if *gate {
		gateConfig := eval.DefaultGate()
		if *tier != "full" {
			gateConfig.RequireFullCorpus = false
		}
		if errs := eval.Check(combined, gateConfig); len(errs) > 0 {
			for _, item := range errs {
				fmt.Fprintln(os.Stderr, "gate:", item)
			}
			os.Exit(1)
		}
	}
}

type liveModel struct{ service *modelprovider.Service }

type liveEmbedder struct {
	service   *modelprovider.Service
	profileID string
}

func (e liveEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	result, err := e.service.Embed(ctx, e.profileID, texts)
	if err != nil {
		return nil, err
	}
	return result.Vectors, nil
}

func (m liveModel) Generate(ctx context.Context, profileID, system, input string) (detection.ModelResult, error) {
	result, err := m.service.Generate(ctx, profileID, system, input)
	if err != nil {
		return detection.ModelResult{}, err
	}
	return detection.ModelResult{Text: result.Text, ModelName: profileID,
		InputTokens: result.InputTokens, OutputTokens: result.OutputTokens}, nil
}

func planForPoint(point string) detection.Plan {
	plan := detection.DefaultPlan()
	plan.RiskGating = false
	plan.Mode = "primary"
	switch strings.ToLower(point) {
	case "conservative":
		plan.MinConfidence = 0.75
		plan.MaxFindings = 6
	case "sensitive":
		plan.MinConfidence = 0.35
		plan.MaxFindings = 12
	default:
		plan.MinConfidence = 0.55
	}
	return plan
}

func loadCorpus(path string) (runtimeeval.Corpus, error) {
	if strings.TrimSpace(path) == "" {
		return runtimeeval.BuiltinCorpus(), nil
	}
	return runtimeeval.LoadDir(path)
}

func writeCorpus(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	corpus := runtimeeval.BuiltinCorpus()
	raw, err := json.MarshalIndent(corpus, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(dir+"/full.json", raw, 0o644)
}

func combine(reports []eval.Report) eval.Report {
	if len(reports) == 1 {
		return reports[0]
	}
	// Keep the first report's identity and aggregate metrics by pooling cases.
	combined := reports[0]
	var all []eval.CaseResult
	for _, report := range reports {
		all = append(all, report.Results...)
	}
	combined.Metrics = eval.ComputeMetrics(all)
	return combined
}

func write(out *os.File, report eval.Report) {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(report)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "runtime-eval:", err)
	os.Exit(1)
}
