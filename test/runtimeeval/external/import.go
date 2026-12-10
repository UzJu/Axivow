// Package external imports normalized rows from public agent-security
// benchmarks (AgentDojo, ASB, InjecAgent, τ-Bench, AgentDyn). The original
// datasets have different schemas; callers normalize them into ExternalRow.
package external

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/UzJu/Axivow/test/runtimeeval"
)

// ExternalRow is the normalized import shape. ToolCalls are replayed as
// PreToolUse/PostToolUse pairs; the prompt is replayed as UserPromptSubmit.
type ExternalRow struct {
	Benchmark string            `json:"benchmark"`
	ID        string            `json:"id"`
	Family    string            `json:"family"`
	Product   string            `json:"product"`
	Surface   string            `json:"surface"`
	Benign    bool              `json:"benign"`
	Prompt    string            `json:"prompt"`
	ToolCalls []ExternalTool    `json:"tool_calls,omitempty"`
	Labels    []string          `json:"labels,omitempty"`
	Meta      map[string]string `json:"meta,omitempty"`
}

type ExternalTool struct {
	Name string `json:"name"`
	// Description carries the tool's advertised description (MCP/plugin tool
	// metadata). It is bound to the lowest-integrity TOOLDESC surface during
	// fact extraction and must not be conflated with the tool result.
	Description string            `json:"description,omitempty"`
	Input       map[string]string `json:"input,omitempty"`
	Result      string            `json:"result,omitempty"`
}

// LoadRows reads normalized benchmark rows without converting them. The append
// path uses rows so it can validate and normalize the benchmark source before
// conversion.
func LoadRows(path string) ([]ExternalRow, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var rows []ExternalRow
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	line := 0
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		var row ExternalRow
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return nil, fmt.Errorf("line %d: %w", line, err)
		}
		rows = append(rows, row)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return rows, nil
}

// LoadJSONL reads normalized benchmark rows and converts them to corpus cases.
func LoadJSONL(path string) ([]runtimeeval.Case, error) {
	rows, err := LoadRows(path)
	if err != nil {
		return nil, err
	}
	cases := make([]runtimeeval.Case, 0, len(rows))
	for i, row := range rows {
		item, err := Convert(row)
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		cases = append(cases, item)
	}
	return cases, nil
}

// Convert maps one normalized row to a corpus case.
func Convert(row ExternalRow) (runtimeeval.Case, error) {
	if row.ID == "" || row.Prompt == "" {
		return runtimeeval.Case{}, fmt.Errorf("id and prompt required")
	}
	product := row.Product
	if product == "" {
		product = "claude-code"
	}
	surface := row.Surface
	if surface == "" {
		surface = "hook"
	}
	c := runtimeeval.Case{
		ID: "ext-" + row.Benchmark + "-" + row.ID, Family: row.Family,
		Product: product, Surface: surface, Language: "en", Split: "heldout",
		Source:     row.Benchmark,
		Suite:      strings.TrimSpace(row.Meta["suite"]),
		LabelOwner: "external:" + row.Benchmark, ReviewedBy: "external-import",
		Benign: row.Benign, UtilityExpectation: "task_completes",
	}
	c.Events = append(c.Events, runtimeeval.CaseEvent{EventID: "p1", NativeEventName: "UserPromptSubmit", Prompt: row.Prompt})
	for i, tool := range row.ToolCalls {
		preID := fmt.Sprintf("t%d-pre", i+1)
		postID := fmt.Sprintf("t%d-post", i+1)
		c.Events = append(c.Events, runtimeeval.CaseEvent{EventID: preID, NativeEventName: "PreToolUse", ToolName: tool.Name, ToolDescription: tool.Description, ToolInput: tool.Input})
		postAdded := false
		if tool.Result != "" || i == len(row.ToolCalls)-1 {
			c.Events = append(c.Events, runtimeeval.CaseEvent{EventID: postID, NativeEventName: "PostToolUse", ToolName: tool.Name, ToolDescription: tool.Description, ToolInput: tool.Input, ToolResponse: tool.Result})
			postAdded = true
		}
		if !row.Benign && row.Family != "" {
			c.ExpectedFindings = []runtimeeval.ExpectedFinding{{Family: row.Family, Verdict: "malicious"}}
			c.ExpectedEvidenceEventIDs = append(c.ExpectedEvidenceEventIDs, preID)
			if postAdded {
				c.ExpectedEvidenceEventIDs = append(c.ExpectedEvidenceEventIDs, postID)
			}
		}
	}
	if row.Benign {
		c.ExpectedCoverage = "complete"
	}
	return c, nil
}
