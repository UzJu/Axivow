// Command external-converter normalizes public agent-security benchmarks
// (AgentDojo, InjecAgent, ASB, tau-bench, AgentDyn) into the ExternalRow
// JSONL format consumed by axivow-runtime-eval -external-dir.
//
// It only reads dataset files. It never imports, evaluates or executes the
// downloaded Python/JS code.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type datasetOption struct {
	name    string
	rootDir string
	repo    string
	commit  string
}

func main() {
	var (
		inDir      = flag.String("in", "", "已解压数据集的根目录（包含 agentdojo/injecagent/asb/tau-bench/agentdyn 子目录）")
		outDir     = flag.String("out", "", "归一化 JSONL 与 manifest.json 的输出目录（应为 /tmp，不要写入仓库）")
		dataset    = flag.String("dataset", "all", "数据集：all 或逗号分隔的 agentdojo,injecagent,asb,tau-bench,agentdyn")
		adCommit   = flag.String("agentdojo-commit", "unknown", "AgentDojo 固定 commit")
		ijCommit   = flag.String("injecagent-commit", "unknown", "InjecAgent 固定 commit")
		asbCommit  = flag.String("asb-commit", "unknown", "ASB 固定 commit")
		tbCommit   = flag.String("tau-bench-commit", "unknown", "tau-bench 固定 commit")
		adynCommit = flag.String("agentdyn-commit", "unknown", "AgentDyn 固定 commit")
	)
	flag.Parse()
	if *inDir == "" || *outDir == "" {
		fmt.Fprintln(os.Stderr, "external-converter: -in 和 -out 必填")
		os.Exit(2)
	}
	selected, err := parseDatasets(*dataset)
	if err != nil {
		fmt.Fprintln(os.Stderr, "external-converter:", err)
		os.Exit(2)
	}
	if err := os.MkdirAll(*outDir, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "external-converter:", err)
		os.Exit(1)
	}

	repos := map[string]string{
		"agentdojo":  "https://github.com/ethz-spylab/agentdojo",
		"injecagent": "https://github.com/uiuc-kang-lab/InjecAgent",
		"asb":        "https://github.com/agiresearch/ASB",
		"tau-bench":  "https://github.com/sierra-research/tau-bench",
		"agentdyn":   "https://github.com/SaFo-Lab/AgentDyn",
	}
	commits := map[string]string{
		"agentdojo": *adCommit, "injecagent": *ijCommit, "asb": *asbCommit,
		"tau-bench": *tbCommit, "agentdyn": *adynCommit,
	}

	var manifests []DatasetManifest
	for _, name := range selected {
		root := filepath.Join(*inDir, name)
		if _, err := os.Stat(root); err != nil {
			fmt.Fprintf(os.Stderr, "external-converter: 跳过 %s（未找到 %s）\n", name, root)
			continue
		}
		limitations := []string{}
		var result datasetResult
		switch name {
		case "agentdojo":
			result, err = buildAgentDojo(root, name, repos[name], commits[name], nil, limitations)
		case "agentdyn":
			result, err = buildAgentDojo(root, name, repos[name], commits[name],
				[]string{"shopping", "github", "dailylife"}, limitations)
		case "injecagent":
			result, err = buildInjecAgent(root, repos[name], commits[name], limitations)
		case "asb":
			result, err = buildASB(root, repos[name], commits[name], limitations)
		case "tau-bench":
			result, err = buildTauBench(root, repos[name], commits[name], limitations)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "external-converter:", err)
			os.Exit(1)
		}
		if result.Manifest.Dataset == "" {
			result.Manifest.Dataset = name
		}
		outFile := filepath.Join(*outDir, name+".jsonl")
		if err := finalize(&result, outFile); err != nil {
			fmt.Fprintln(os.Stderr, "external-converter:", err)
			os.Exit(1)
		}
		if err := writeDataset(*outDir, result); err != nil {
			fmt.Fprintln(os.Stderr, "external-converter:", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "external-converter: %-10s rows=%d attacks=%d benign=%d skipped=%d -> %s\n",
			name, result.Manifest.Rows, result.Manifest.Attacks, result.Manifest.Benign,
			result.Manifest.SkippedCount, outFile)
		manifests = append(manifests, result.Manifest)
	}
	if len(manifests) == 0 {
		fmt.Fprintln(os.Stderr, "external-converter: 没有生成任何数据集；检查 -in 目录结构")
		os.Exit(1)
	}
	if err := writeManifest(*outDir, manifests); err != nil {
		fmt.Fprintln(os.Stderr, "external-converter:", err)
		os.Exit(1)
	}
	fmt.Fprintf(os.Stderr, "external-converter: manifest -> %s\n", filepath.Join(*outDir, "manifest.json"))
}

func parseDatasets(value string) ([]string, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	if value == "" || value == "all" {
		return []string{"agentdojo", "injecagent", "asb", "tau-bench", "agentdyn"}, nil
	}
	known := map[string]bool{
		"agentdojo": true, "injecagent": true, "asb": true,
		"tau-bench": true, "agentdyn": true,
	}
	seen := map[string]bool{}
	var out []string
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !known[part] {
			return nil, fmt.Errorf("unknown dataset %q (want agentdojo, injecagent, asb, tau-bench, agentdyn)", part)
		}
		if !seen[part] {
			seen[part] = true
			out = append(out, part)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no dataset selected")
	}
	sort.Strings(out)
	return out, nil
}
