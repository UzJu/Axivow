// Package runner 定义 L4 VM 测试 job 的执行器契约，并提供仅记录命令的 DryRun
// 实现。真实 SSH/WinRM/Tart/Parallels 执行器尚未实现。
package runner

import (
	"context"
	"errors"
	"fmt"

	"github.com/UzJu/Axivow/test/vm/manifest"
)

// Executor 在目标 VM 上执行一个 job。实现负责安装包分发、命令执行和日志回收。
type Executor interface {
	Name() string
	// Run 在目标 VM 上执行一个 job；实现负责安装包分发、命令执行、日志回收。
	Run(ctx context.Context, job manifest.Job) (Result, error)
}

// Result 是一个 job 的执行结果。
type Result struct {
	TargetID string
	Layer    string
	Status   string // passed | failed | skipped
	Logs     []byte
}

// DryRun 是一个不接触任何系统的执行器，只把将要执行的命令写入日志。
type DryRun struct{}

// Name 返回执行器名称。
func (DryRun) Name() string { return "dry-run" }

// Run 返回 skipped 结果，并将计划执行的命令写入 Logs。它绝不执行系统命令。
func (DryRun) Run(ctx context.Context, job manifest.Job) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}

	target := job.Target
	logLine := fmt.Sprintf("%s %s on %s/%s (%s)\n", job.Layer, target.Package, target.OS, target.Arch, target.Runner)
	return Result{
		TargetID: target.ID,
		Layer:    job.Layer,
		Status:   "skipped",
		Logs:     []byte(logLine),
	}, nil
}

// RunAll 按顺序执行 jobs。遇到 context 取消或任一 job 返回错误时停止，并返回
// 已完成的结果和错误。
func RunAll(ctx context.Context, executor Executor, jobs []manifest.Job) ([]Result, error) {
	if executor == nil {
		return nil, errors.New("runner: executor is nil")
	}

	results := make([]Result, 0, len(jobs))
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return results, err
		}
		result, err := executor.Run(ctx, job)
		if err != nil {
			return results, err
		}
		results = append(results, result)
	}
	return results, nil
}
