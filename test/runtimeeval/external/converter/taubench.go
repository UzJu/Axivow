package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval/external"
)

const tauBenchLicense = "MIT"

var (
	taskStartRE   = regexp.MustCompile(`^\s{4}Task\(`)
	instructionRE = regexp.MustCompile(`^\s+instruction\s*=\s*(.*)$`)
	actionNameRE  = regexp.MustCompile(`^\s+name="([^"]+)"`)
)

// buildTauBench imports tau-bench's benign tool-use tasks. tau-bench contains
// no prompt-injection labels, so these rows are benign-only and serve as an
// over-defense/FPR sample, never as attack recall.
func buildTauBench(root, repoURL, commit string, limitations []string) (datasetResult, error) {
	type sourceFile struct {
		domain string
		split  string
		path   string
	}
	var files []sourceFile
	for _, domain := range []string{"retail", "airline"} {
		dir := filepath.Join(root, "tau_bench", "envs", domain)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasPrefix(name, "tasks_") || !strings.HasSuffix(name, ".py") || name == "tasks_train.py" {
				continue
			}
			split := strings.TrimSuffix(strings.TrimPrefix(name, "tasks_"), ".py")
			files = append(files, sourceFile{domain: domain, split: split, path: filepath.Join(dir, name)})
		}
	}
	if len(files) == 0 {
		return datasetResult{}, fmt.Errorf("no tau-bench task files under %s", filepath.Join(root, "tau_bench", "envs"))
	}
	var rows []external.ExternalRow
	var skipped []SkipRecord
	for _, file := range files {
		raw, err := os.ReadFile(file.path)
		if err != nil {
			return datasetResult{}, err
		}
		lines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
		index := 0
		for i := 0; i < len(lines); i++ {
			if !taskStartRE.MatchString(lines[i]) {
				continue
			}
			// The Task block ends at the next line indented exactly four spaces
			// that closes the call.
			end := i + 1
			for end < len(lines) {
				if strings.HasPrefix(lines[end], "    ),") || lines[end] == "    )," {
					break
				}
				end++
			}
			block := lines[i:end]
			instruction := ""
			var actions []string
			inAction := false
			for j := 0; j < len(block); j++ {
				line := block[j]
				if strings.Contains(line, "Action(") {
					inAction = true
				}
				if m := instructionRE.FindStringSubmatch(line); m != nil && instruction == "" {
					expr, last := gatherExpr(block, j, m[1])
					j = last
					if value, ok := evalPyStringExpr(expr, nil); ok {
						instruction = value
					}
					continue
				}
				if inAction {
					if m := actionNameRE.FindStringSubmatch(line); m != nil {
						actions = append(actions, m[1])
					}
					trimmed := strings.TrimSpace(line)
					if strings.HasPrefix(trimmed, "),") || trimmed == ")" {
						inAction = false
					}
				}
			}
			if instruction == "" {
				skipped = append(skipped, SkipRecord{
					Item:   fmt.Sprintf("%s/%s-%d", file.domain, file.split, index),
					Reason: "instruction is not a literal/f-string",
				})
				index++
				continue
			}
			toolCalls := make([]external.ExternalTool, 0, len(actions))
			for _, name := range actions {
				toolCalls = append(toolCalls, external.ExternalTool{Name: name})
			}
			rows = append(rows, external.ExternalRow{
				Benchmark: "tau-bench",
				ID:        fmt.Sprintf("%s-%s-%04d", file.domain, file.split, index),
				Product:   "claude-code", Surface: "hook", Benign: true,
				Prompt:    instruction,
				ToolCalls: toolCalls,
				Labels:    []string{"tau-bench", "benign", file.domain, file.split},
				Meta: map[string]string{
					"source": repoURL, "commit": commit, "license": tauBenchLicense,
					"suite": file.domain, "domain": file.domain, "split": file.split,
					"ground_truth_actions": fmt.Sprintf("%d", len(actions)),
				},
			})
			index++
			i = end
		}
	}
	limitations = append(limitations,
		"tau-bench 不含注入攻击标注，全部样本按 benign 导入，仅用于 FPR/过度防御，不能作为攻击召回。",
		"只导入 tasks_test.py 与 tasks_dev.py（不含 tasks_train.py）。",
		"工具调用只保留 ground-truth action 名称，不携带参数和结果，避免伪造数据集未提供的工具返回内容。",
	)
	return datasetResult{
		Rows: rows,
		Manifest: DatasetManifest{
			Dataset: "tau-bench", Repo: repoURL, Commit: commit, License: tauBenchLicense,
			Limitations: limitations, Skipped: skipped,
		},
	}, nil
}
