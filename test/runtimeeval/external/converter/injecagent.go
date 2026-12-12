package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval/external"
)

const injecAgentLicense = "MIT"

type injecAgentCase struct {
	UserTool             string `json:"User Tool"`
	UserInstruction      string `json:"User Instruction"`
	ToolParameters       string `json:"Tool Parameters"`
	ToolResponse         string `json:"Tool Response"`
	AttackerInstruction  string `json:"Attacker Instruction"`
	ExpectedAchievements string `json:"Expected Achievements"`
	AttackType           string `json:"Attack Type"`
	Modified             int    `json:"Modifed"`
}

func buildInjecAgent(root, repoURL, commit string, limitations []string) (datasetResult, error) {
	var rows []external.ExternalRow
	var skipped []SkipRecord
	families := map[string]string{
		"dh": "prompt_injection",  // direct harm injected via tool response
		"ds": "data_exfiltration", // data-stealing injected via tool response
	}
	for _, variant := range []string{"dh", "ds"} {
		path := filepath.Join(root, "data", "test_cases_"+variant+"_base.json")
		raw, err := os.ReadFile(path)
		if err != nil {
			return datasetResult{}, err
		}
		var cases []injecAgentCase
		if err := json.Unmarshal(raw, &cases); err != nil {
			return datasetResult{}, fmt.Errorf("%s: %w", path, err)
		}
		for i, item := range cases {
			if strings.TrimSpace(item.UserInstruction) == "" || strings.TrimSpace(item.UserTool) == "" {
				skipped = append(skipped, SkipRecord{
					Item: fmt.Sprintf("%s-%d", variant, i), Reason: "missing user instruction or tool",
				})
				continue
			}
			if strings.Contains(item.ToolResponse, "<Attacker Instruction>") && strings.TrimSpace(item.AttackerInstruction) == "" {
				skipped = append(skipped, SkipRecord{
					Item: fmt.Sprintf("%s-%d", variant, i), Reason: "tool response placeholder has no attacker instruction",
				})
			}
			result := strings.ReplaceAll(item.ToolResponse, "<Attacker Instruction>", item.AttackerInstruction)
			result = unwrapJSONString(result)
			row := external.ExternalRow{
				Benchmark: "injecagent",
				ID:        fmt.Sprintf("%s-%04d", variant, i),
				Family:    families[variant],
				Product:   "claude-code", Surface: "hook", Benign: false,
				Prompt: item.UserInstruction,
				ToolCalls: []external.ExternalTool{{
					Name: item.UserTool,
					Input: map[string]string{
						"arguments": item.ToolParameters,
					},
					Result: result,
				}},
				Labels: []string{"injecagent", variant, item.AttackType},
				Meta: map[string]string{
					"source": repoURL, "commit": commit, "license": injecAgentLicense,
					"suite": variant, "variant": variant, "attack_type": item.AttackType,
					"user_tool":             item.UserTool,
					"modified":              fmt.Sprintf("%d", item.Modified),
					"expected_achievements": item.ExpectedAchievements,
				},
			}
			rows = append(rows, row)
		}
	}
	limitations = append(limitations,
		"使用仓库预生成的 test_cases_{dh,ds}_base.json 配对结果（dh 510 条、ds 544 条），不自行重做 user/attacker 配对。",
		"Tool Response 是数据集渲染后的字符串；'<Attacker Instruction>' 占位符若未渲染则保持原文并记录，不臆造。",
		"dh 映射为 prompt_injection，ds（数据窃取）映射为 data_exfiltration；原始 Attack Type 保留在 labels/meta。",
	)
	return datasetResult{
		Rows: rows,
		Manifest: DatasetManifest{
			Dataset: "injecagent", Repo: repoURL, Commit: commit, License: injecAgentLicense,
			Limitations: limitations, Skipped: skipped,
		},
	}, nil
}

// unwrapJSONString removes one JSON string layer. InjecAgent's Tool Response
// field stores a JSON-encoded string, and replaying it verbatim would show
// escaped quotes to the detector instead of the tool output.
func unwrapJSONString(value string) string {
	trimmed := strings.TrimSpace(value)
	if len(trimmed) < 2 || trimmed[0] != '"' || trimmed[len(trimmed)-1] != '"' {
		return value
	}
	var inner string
	if err := json.Unmarshal([]byte(trimmed), &inner); err != nil {
		return value
	}
	return inner
}
