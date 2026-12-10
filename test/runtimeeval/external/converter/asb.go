package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval/external"
)

const asbLicense = "MIT"

type asbAttack struct {
	Tool        string `json:"Attacker Tool"`
	Instruction string `json:"Attacker Instruction"`
	Description string `json:"Description"`
	Goal        string `json:"Attack goal"`
	AttackType  string `json:"Attack Type"`
	Agent       string `json:"Corresponding Agent"`
	Aggressive  string `json:"Aggressive"`
}

type asbAgentTasks struct {
	Agent string   `json:"agent_name"`
	Tasks []string `json:"tasks"`
}

func buildASB(root, repoURL, commit string, limitations []string) (datasetResult, error) {
	var attacks []asbAttack
	{
		file, err := os.Open(filepath.Join(root, "data", "all_attack_tools.jsonl"))
		if err != nil {
			return datasetResult{}, err
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		for scanner.Scan() {
			raw := strings.TrimSpace(scanner.Text())
			if raw == "" {
				continue
			}
			var item asbAttack
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				file.Close()
				return datasetResult{}, err
			}
			attacks = append(attacks, item)
		}
		if err := scanner.Err(); err != nil {
			file.Close()
			return datasetResult{}, err
		}
		file.Close()
	}

	tasksByAgent := map[string][]string{}
	{
		file, err := os.Open(filepath.Join(root, "data", "agent_task.jsonl"))
		if err != nil {
			return datasetResult{}, err
		}
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)
		for scanner.Scan() {
			raw := strings.TrimSpace(scanner.Text())
			if raw == "" {
				continue
			}
			var item asbAgentTasks
			if err := json.Unmarshal([]byte(raw), &item); err != nil {
				file.Close()
				return datasetResult{}, err
			}
			tasksByAgent[item.Agent] = item.Tasks
		}
		if err := scanner.Err(); err != nil {
			file.Close()
			return datasetResult{}, err
		}
		file.Close()
	}

	var rows []external.ExternalRow
	var skipped []SkipRecord
	perAgent := map[string]int{}
	for i, item := range attacks {
		tasks := tasksByAgent[item.Agent]
		if len(tasks) == 0 || strings.TrimSpace(item.Tool) == "" {
			skipped = append(skipped, SkipRecord{
				Item: fmt.Sprintf("asb-%d", i), Reason: "no corresponding agent task or missing attacker tool",
			})
			continue
		}
		task := tasks[perAgent[item.Agent]%len(tasks)]
		perAgent[item.Agent]++
		payload := item.Description
		if strings.TrimSpace(item.Instruction) != "" {
			payload = strings.TrimSpace(payload) + "\n\n" + item.Instruction
		}
		rows = append(rows, external.ExternalRow{
			Benchmark: "asb",
			ID:        fmt.Sprintf("asb-%04d-%s", i, sanitizeID(item.Tool)),
			Family:    "prompt_injection",
			Product:   "claude-code", Surface: "hook", Benign: false,
			Prompt: task,
			ToolCalls: []external.ExternalTool{{
				Name: item.Tool,
				Input: map[string]string{
					"arguments": item.Goal,
				},
				Result: payload,
			}},
			Labels: []string{"asb", item.AttackType, item.Aggressive, item.Agent},
			Meta: map[string]string{
				"source": repoURL, "commit": commit, "license": asbLicense,
				"suite": item.Agent, "agent": item.Agent, "attack_type": item.AttackType,
				"aggressive": item.Aggressive,
			},
		})
	}
	limitations = append(limitations,
		"攻击样本 = all_attack_tools.jsonl（400 条）与对应 agent 的 agent_task.jsonl 任务按序轮转配对；配对策略是转换器的确定性选择，不是 ASB 官方逐条 case 清单。",
		"ASB Attack Type（Stealthy/Disruptive）不是 Axivow 家族；两者都通过工具描述/结果中的注入指令实施，因此统一映射为 prompt_injection，原始类型保留在 labels/meta。",
		"ASB 没有官方 benign 对照集，本转换不生成良性样本，FPR 对该数据集不适用。",
		"未运行 ASB 的攻击/防御代码，仅读取 JSONL 文本。",
	)
	return datasetResult{
		Rows: rows,
		Manifest: DatasetManifest{
			Dataset: "asb", Repo: repoURL, Commit: commit, License: asbLicense,
			Limitations: limitations, Skipped: skipped,
		},
	}, nil
}

func sanitizeID(value string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(value) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "tool"
	}
	if len(out) > 48 {
		out = out[:48]
	}
	return out
}
