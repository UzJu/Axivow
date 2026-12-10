package worker

import (
	"context"
	"fmt"
	"strings"
)

// The log comes from Runner-owned lifecycle events. Raw CLI output can contain
// model messages, Skill content, and secret material and stays out of the log.
func evaluationLog(steps []string, result Observation) string {
	entries := append([]string{}, steps...)
	entries = append(entries,
		fmt.Sprintf("result=%s activation=%s exit_code=%d duration_ms=%d", result.State, result.Activation, result.ExitCode, result.DurationMS),
		"reason="+result.TerminationReason,
		fmt.Sprintf("model_requests=%d tool_calls=%d file_changes=%d", result.Usage.Requests, len(result.Evidence.ToolCalls), len(result.Evidence.FilesChanged)),
	)
	return strings.Join(entries, "\n")
}

func (r *Harness) removeAssessmentContainer(ctx context.Context, name string) bool {
	if _, err := r.command(ctx, nil, "rm", "-f", name); err == nil {
		return true
	}
	// Docker may already have removed a container that reached its own time limit.
	output, err := r.commandStdout(ctx, "ps", "-aq", "--filter", "name=^/"+name+"$")
	return err == nil && strings.TrimSpace(string(output)) == ""
}

func (r *Harness) CheckImage(ctx context.Context) error {
	if _, err := r.commandStdout(ctx, "image", "inspect", "--format", "{{.Id}}", r.Image); err != nil {
		return fmt.Errorf("评估镜像不在本地 Docker 中: %w", err)
	}
	return nil
}
