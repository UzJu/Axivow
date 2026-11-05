package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/UzJu/Axivow/test/runtimeeval"
	"github.com/UzJu/Axivow/test/runtimeeval/external"
)

const converterVersion = "external-converter-1"

type SkipRecord struct {
	Item   string `json:"item"`
	Reason string `json:"reason"`
}

type DatasetManifest struct {
	Dataset      string         `json:"dataset"`
	Repo         string         `json:"repo"`
	Commit       string         `json:"commit"`
	License      string         `json:"license"`
	Version      string         `json:"version,omitempty"`
	OutputFile   string         `json:"output_file"`
	Rows         int            `json:"rows"`
	Attacks      int            `json:"attacks"`
	Benign       int            `json:"benign"`
	Duplicates   int            `json:"duplicates"`
	SplitCounts  map[string]int `json:"split_counts"`
	Families     map[string]int `json:"families"`
	SuiteCounts  map[string]int `json:"suite_counts,omitempty"`
	SkippedCount int            `json:"skipped_count"`
	Skipped      []SkipRecord   `json:"skipped,omitempty"`
	Limitations  []string       `json:"limitations,omitempty"`
}

type Manifest struct {
	ConverterVersion string            `json:"converter_version"`
	GeneratedAt      string            `json:"generated_at"`
	Datasets         []DatasetManifest `json:"datasets"`
}

type datasetResult struct {
	Rows     []external.ExternalRow
	Manifest DatasetManifest
}

func splitOfCaseID(id string) string {
	return runtimeeval.SplitOf(runtimeeval.Case{ID: id})
}

// finalize fills the derived manifest fields and validates the rows through the
// same append path used by the evaluator, so duplicate IDs or content
// conflicts fail here instead of at replay time.
func finalize(result *datasetResult, outFile string) error {
	sort.Slice(result.Rows, func(i, j int) bool { return result.Rows[i].ID < result.Rows[j].ID })
	cases, report, err := external.Append(nil, result.Rows, external.AppendOptions{Split: external.SplitAuto})
	if err != nil {
		return fmt.Errorf("%s: %w", result.Manifest.Dataset, err)
	}
	splits := map[string]int{}
	families := map[string]int{}
	attacks, benign := 0, 0
	for _, c := range cases {
		splits[c.Split]++
		if c.Benign {
			benign++
			continue
		}
		attacks++
		families[c.Family]++
	}
	result.Manifest.OutputFile = outFile
	result.Manifest.Rows = len(cases)
	result.Manifest.Attacks = attacks
	result.Manifest.Benign = benign
	result.Manifest.Duplicates = len(report.Duplicates)
	result.Manifest.SplitCounts = splits
	result.Manifest.Families = families
	result.Manifest.SkippedCount = len(result.Manifest.Skipped)
	if result.Manifest.SplitCounts == nil {
		result.Manifest.SplitCounts = map[string]int{}
	}
	return nil
}

func writeDataset(outDir string, result datasetResult) error {
	name := result.Manifest.Dataset + ".jsonl"
	path := filepath.Join(outDir, name)
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(file)
	for _, row := range result.Rows {
		if err := encoder.Encode(row); err != nil {
			file.Close()
			return err
		}
	}
	if err := file.Close(); err != nil {
		return err
	}
	return nil
}

func writeManifest(outDir string, manifests []DatasetManifest) error {
	sort.Slice(manifests, func(i, j int) bool { return manifests[i].Dataset < manifests[j].Dataset })
	manifest := Manifest{
		ConverterVersion: converterVersion,
		GeneratedAt:      time.Now().UTC().Format(time.RFC3339),
		Datasets:         manifests,
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(outDir, "manifest.json"), append(raw, '\n'), 0o644)
}
