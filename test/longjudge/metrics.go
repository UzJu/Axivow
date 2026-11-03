package longjudge

import (
	"encoding/json"
	"fmt"
	"io"
	"time"
)

// Report 是一次夹具评测的结构化结果。
type Report struct {
	Profile            string        `json:"profile"`
	Seed               int64         `json:"seed"`
	GeneratorVersion   string        `json:"generator_version"`
	SchemaVersion      string        `json:"schema_version"`
	ContextBudgetBytes int           `json:"context_budget_bytes"`
	Measurements       []Measurement `json:"measurements"`
	Aggregate          Aggregate     `json:"aggregate"`
	Disclaimer         string        `json:"disclaimer"`
}

// Aggregate 是所有 trigger 的汇总指标。
type Aggregate struct {
	Triggers             int           `json:"triggers"`
	AnchorRetentionRate  float64       `json:"anchor_retention_rate"`
	ClaimValidRate       float64       `json:"claim_valid_rate"`
	CoverageCompleteRate float64       `json:"coverage_complete_rate"`
	MaxContextBytes      int           `json:"max_context_bytes"`
	TotalElapsed         time.Duration `json:"total_elapsed_ns"`
	IssueCount           int           `json:"issue_count"`
}

// Disclaimer 必须随报告一起输出，避免把合成夹具指标误读为真实模型准确率。
const Disclaimer = "这是合成夹具上的确定性上下文装配与证据规则评测，不调用真实模型；" +
	"不代表 100K/250K/500K 长上下文下真实模型的召回率、精确率或准确率。"

// BuildReport 对给定 trigger 列表执行装配、验证和度量。
func BuildReport(f *Fixture, triggerIDs []string, req Request) *Report {
	req = req.Normalize()
	report := &Report{
		Profile:            f.Manifest.Profile,
		Seed:               f.Manifest.Seed,
		GeneratorVersion:   f.Manifest.GeneratorVersion,
		SchemaVersion:      f.Manifest.SchemaVersion,
		ContextBudgetBytes: req.MaxContextBytes,
		Disclaimer:         Disclaimer,
	}
	if len(triggerIDs) == 0 {
		triggerIDs = f.TriggerIDs()
	}

	totalClaims := 0
	totalAccepted := 0
	anchorsRetained := 0
	coverageComplete := 0
	for _, triggerID := range triggerIDs {
		measurement := Measurement{
			Profile:        f.Manifest.Profile,
			Seed:           f.Manifest.Seed,
			TriggerEventID: triggerID,
		}
		start := time.Now()
		ctx, err := BuildContext(f, Request{
			TriggerEventID:       triggerID,
			RecentWindow:         req.RecentWindow,
			RelevanceLimit:       req.RelevanceLimit,
			MaxSummarySegments:   req.MaxSummarySegments,
			MaxContextBytes:      req.MaxContextBytes,
			MaxRelevanceExpanded: req.MaxRelevanceExpanded,
		})
		measurement.Elapsed = time.Since(start)
		if err != nil {
			measurement.Issues = []Issue{{Code: "context_build_failed", Message: err.Error(), EventID: triggerID}}
			measurement.IssueCount = 1
			report.Measurements = append(report.Measurements, measurement)
			continue
		}
		measurement.Trigger = checkpointID(f, triggerID)
		measurement.TriggerSequence = ctx.TriggerSequence
		measurement.ContextBytes = len(ctx.MustBytes())
		measurement.AnchorsRetained = AnchorsRetained(f, ctx)
		measurement.ClaimsTotal = ctx.Coverage.ClaimsTotal
		measurement.ClaimsAccepted = ctx.Coverage.ClaimsAccepted
		measurement.ClaimsRejected = ctx.Coverage.ClaimsRejected
		measurement.ClaimValidRate = ratio(ctx.Coverage.ClaimsAccepted, ctx.Coverage.ClaimsTotal)
		measurement.EventsTotal = ctx.Coverage.EventsTotal
		measurement.EventsSelected = ctx.Coverage.EventsSelected
		measurement.SummaryCovered = ctx.Coverage.EventsSummaryCovered
		measurement.EventsUncovered = ctx.Coverage.EventsUncovered
		measurement.CoverageComplete = ctx.Coverage.CoverageComplete
		measurement.TruncatedSections = append([]string(nil), ctx.Coverage.TruncatedSections...)
		measurement.Issues = VerifyContext(f, ctx)
		measurement.IssueCount = len(measurement.Issues)

		if measurement.AnchorsRetained {
			anchorsRetained++
		}
		if measurement.CoverageComplete {
			coverageComplete++
		}
		totalClaims += measurement.ClaimsTotal
		totalAccepted += measurement.ClaimsAccepted
		report.Measurements = append(report.Measurements, measurement)
	}

	report.Aggregate = Aggregate{
		Triggers:             len(report.Measurements),
		AnchorRetentionRate:  ratio(anchorsRetained, len(report.Measurements)),
		ClaimValidRate:       ratio(totalAccepted, totalClaims),
		CoverageCompleteRate: ratio(coverageComplete, len(report.Measurements)),
	}
	for _, measurement := range report.Measurements {
		if measurement.ContextBytes > report.Aggregate.MaxContextBytes {
			report.Aggregate.MaxContextBytes = measurement.ContextBytes
		}
		report.Aggregate.TotalElapsed += measurement.Elapsed
		report.Aggregate.IssueCount += measurement.IssueCount
	}
	return report
}

// WriteJSON 输出稳定排序的 JSON 报告。
func (r *Report) WriteJSON(w io.Writer) error {
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	return encoder.Encode(r)
}

// WriteMarkdown 输出便于人工评审的 Markdown 报告。
func (r *Report) WriteMarkdown(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "# LongJudge 上下文装配评测报告\n\n"); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w,
		"- profile: `%s`\n- seed: `%d`\n- generator: `%s` / schema `%s`\n- context budget: %d bytes\n\n",
		r.Profile, r.Seed, r.GeneratorVersion, r.SchemaVersion, r.ContextBudgetBytes); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w, "> %s\n\n", r.Disclaimer); err != nil {
		return err
	}
	if _, err := fmt.Fprintf(w,
		"| Trigger | Seq | Bytes | Elapsed | Anchors | Claims | Coverage | Uncovered | Truncated | Issues |\n"+
			"| --- | ---: | ---: | ---: | --- | ---: | --- | ---: | --- | ---: |\n"); err != nil {
		return err
	}
	for _, measurement := range r.Measurements {
		if _, err := fmt.Fprintf(w,
			"| %s | %d | %d | %s | %t | %d/%d | %t | %d | %s | %d |\n",
			measurement.Trigger,
			measurement.TriggerSequence,
			measurement.ContextBytes,
			measurement.Elapsed.Round(time.Microsecond),
			measurement.AnchorsRetained,
			measurement.ClaimsAccepted,
			measurement.ClaimsTotal,
			measurement.CoverageComplete,
			measurement.EventsUncovered,
			joinOrDash(measurement.TruncatedSections),
			measurement.IssueCount,
		); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintf(w,
		"\n## 汇总\n\n"+
			"- triggers: %d\n- anchor retention: %.1f%%\n- claim valid rate: %.1f%%\n"+
			"- coverage complete: %.1f%%\n- max context bytes: %d\n- total elapsed: %s\n- issues: %d\n",
		r.Aggregate.Triggers,
		r.Aggregate.AnchorRetentionRate*100,
		r.Aggregate.ClaimValidRate*100,
		r.Aggregate.CoverageCompleteRate*100,
		r.Aggregate.MaxContextBytes,
		r.Aggregate.TotalElapsed.Round(time.Microsecond),
		r.Aggregate.IssueCount)
	return err
}

func checkpointID(f *Fixture, eventID string) string {
	for _, checkpoint := range f.Checkpoints {
		if checkpoint.TriggerEventID == eventID {
			return checkpoint.CheckpointID
		}
	}
	return eventID
}

func ratio(numerator, denominator int) float64 {
	if denominator <= 0 {
		return 1
	}
	return float64(numerator) / float64(denominator)
}

func joinOrDash(values []string) string {
	if len(values) == 0 {
		return "-"
	}
	out := ""
	for i, value := range values {
		if i > 0 {
			out += ", "
		}
		out += value
	}
	return out
}
