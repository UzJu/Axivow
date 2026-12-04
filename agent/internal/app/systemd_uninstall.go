package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/config"
	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/platform"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
	"google.golang.org/protobuf/proto"
)

const (
	systemdAgentUnit      = "axivow-agent.service"
	systemdUninstallUnit  = "axivow-agent-uninstall.service"
	systemdMachineConfig  = "/etc/axivow/agent.yaml"
	systemdUninstallLimit = 64 << 10
)

func inSystemdUnit(unit string) bool {
	if runtime.GOOS != "linux" {
		return false
	}
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.SplitN(line, ":", 3)
		if len(fields) == 3 && filepath.Base(fields[2]) == unit {
			return true
		}
	}
	return false
}

type systemdCleanupStep struct {
	Name   string
	Status PurgeStatus
	Error  string
}

type systemdCleanupResult struct {
	Steps     []systemdCleanupStep
	StopAgent bool
}

func runSystemdCleanup(cmd *agentv1.ControlCommand) (PurgeReport, bool) {
	failed := func(err error) (PurgeReport, bool) {
		return PurgeReport{Steps: []PurgeStepResult{{Name: "systemd 卸载进程", Status: PurgeFailed, Err: err}}}, false
	}
	if cmd == nil {
		return failed(errors.New("缺少签名的远程卸载命令"))
	}
	input, err := proto.Marshal(cmd)
	if err != nil {
		return failed(err)
	}
	if len(input) > systemdUninstallLimit {
		return failed(errors.New("远程卸载命令超过大小限制"))
	}
	exe, err := os.Executable()
	if err != nil {
		return failed(err)
	}
	if !filepath.IsAbs(exe) || filepath.Base(exe) != "axivow-agent" || strings.ContainsAny(exe, "$%") {
		return failed(errors.New("不是官方 Linux Agent 安装路径"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	// A fixed, transient system service runs outside the Agent's mount namespace.
	// The system manager owns its lifetime. No shell or command-supplied path is used.
	worker := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--system", "--quiet", "--wait", "--pipe", "--collect",
		"--unit="+systemdUninstallUnit, "--property=Type=exec", "--property=RuntimeMaxSec=150s", "--", exe, "__systemd-uninstall")
	worker.Stdin = bytes.NewReader(input)
	output, err := worker.Output()
	if err != nil {
		if exit := new(exec.ExitError); errors.As(err, &exit) && len(exit.Stderr) != 0 {
			return failed(fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exit.Stderr))))
		}
		return failed(err)
	}
	var result systemdCleanupResult
	if err := json.Unmarshal(output, &result); err != nil || len(result.Steps) == 0 {
		return failed(errors.New("systemd 卸载进程未返回有效结果"))
	}
	report := PurgeReport{}
	for _, s := range result.Steps {
		step := PurgeStepResult{Name: s.Name, Status: s.Status}
		if s.Error != "" {
			step.Err = errors.New(s.Error)
		}
		report.Steps = append(report.Steps, step)
	}
	return report, result.StopAgent
}

// RunSystemdUninstall accepts only a currently approved command previously
// acknowledged by this installation. Local callers cannot use it as a purge flag.
func RunSystemdUninstall(input io.Reader, output io.Writer) error {
	if os.Geteuid() != 0 || !inSystemdUnit(systemdUninstallUnit) {
		return errors.New("远程卸载进程必须由系统 systemd 管理器启动")
	}
	raw, err := io.ReadAll(io.LimitReader(input, systemdUninstallLimit+1))
	if err != nil || len(raw) > systemdUninstallLimit {
		return errors.New("无法读取远程卸载命令")
	}
	var cmd agentv1.ControlCommand
	if err := proto.Unmarshal(raw, &cmd); err != nil {
		return errors.New("无效的远程卸载命令")
	}
	cfg, err := config.Load(systemdMachineConfig)
	if err != nil {
		return err
	}
	id, err := enrollment.LoadIdentity(cfg.IdentityDirPath())
	if err != nil {
		return err
	}
	a := New(slog.New(slog.NewTextHandler(os.Stderr, nil)), "", cfg, systemdMachineConfig)
	a.applyIdentity(id)
	if err := a.consumeSystemdUninstall(&cmd); err != nil {
		return err
	}
	result := systemdCleanupResult{}
	_, err = platform.UnregisterRunningService()
	if err != nil && !errors.Is(err, platform.ErrNotInstalled) {
		result.Steps = append(result.Steps, systemdCleanupStep{Name: "注销系统服务", Status: PurgeFailed, Error: err.Error()})
	} else {
		opts := a.remotePurgeOptions()
		// A custom install directory may contain unrelated files. Only the
		// official Agent and wrapper in that directory belong to this operation.
		opts.installPaths = []string{opts.ExePath, filepath.Join(filepath.Dir(opts.ExePath), "axivow-launch")}
		report := Purge(context.Background(), opts)
		result.Steps = append(result.Steps, systemdCleanupStep{Name: "注销系统服务", Status: PurgeOK})
		for _, step := range report.Steps {
			item := systemdCleanupStep{Name: step.Name, Status: step.Status}
			if step.Err != nil {
				item.Error = step.Err.Error()
			}
			result.Steps = append(result.Steps, item)
		}
		result.StopAgent = true
	}
	return json.NewEncoder(output).Encode(result)
}

func (a *App) consumeSystemdUninstall(cmd *agentv1.ControlCommand) error {
	// The signed organization and installation bind the target. Older enrollment
	// records lack endpoint.id and cannot provide an additional endpoint check.
	if !commandHasV3Fields(cmd) || cmd.GetAction() != agentv1.ControlAction_CONTROL_ACTION_UNINSTALL ||
		cmd.GetTargetType() != agentv1.ControlTargetType_CONTROL_TARGET_TYPE_ENDPOINT ||
		cmd.GetTargetId() == "" || cmd.GetCommandId() == "" || cmd.GetApprovalId() == "" ||
		a.currentInstallationID() == "" || cmd.GetInstallationId() != a.currentInstallationID() ||
		(a.currentEndpointID() != "" && a.currentEndpointID() != cmd.GetTargetId()) {
		return errors.New("远程卸载缺少审批或与本机安装不匹配")
	}
	if err := a.verifyCommandSignature(cmd); err != nil {
		return err
	}
	journal, err := a.commandJournal()
	if err != nil {
		return err
	}
	previous, found, err := journal.lookup(cmd.GetCommandId(), cmd.GetNonce())
	if err != nil {
		return err
	}
	if !found || previous.GetStatus() != agentv1.ActionStatus_ACTION_STATUS_ACKNOWLEDGED {
		return errors.New("本机未确认接收该远程卸载命令")
	}
	// O_EXCL consumes this acknowledged authorization before any side effect.
	// It survives worker failure and restart, and disappears with the installation.
	key := sha256.Sum256([]byte(cmd.GetCommandId() + "\x00" + cmd.GetNonce()))
	filename := filepath.Join(a.config.IdentityDirPath(), fmt.Sprintf("uninstall-%x.used", key))
	f, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return fmt.Errorf("无法一次性消费远程卸载授权: %w", err)
	}
	if err := errors.Join(f.Sync(), f.Close()); err != nil {
		return err
	}
	if runtime.GOOS != "linux" {
		return nil
	}
	dir, err := os.Open(filepath.Dir(filename))
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}
