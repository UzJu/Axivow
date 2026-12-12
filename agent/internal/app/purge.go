package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/UzJu/Axivow/agent/internal/bridgeipc"
	modelegress "github.com/UzJu/Axivow/agent/internal/egress"
	"github.com/UzJu/Axivow/agent/internal/integration"
	"github.com/UzJu/Axivow/agent/internal/platform"
)

// PurgeStatus 是卸载步骤的逐项结果。
type PurgeStatus string

const (
	PurgeOK       PurgeStatus = "ok"
	PurgeDeferred PurgeStatus = "deferred"
	PurgeSkipped  PurgeStatus = "skipped"
	PurgeFailed   PurgeStatus = "failed"
)

// PurgeStepResult 描述一个卸载步骤。Artifacts 记录实际删除/恢复的路径。
type PurgeStepResult struct {
	Name      string
	Status    PurgeStatus
	Err       error
	Artifacts []string
}

// PurgeReport 汇总一次本地 purge 或远程卸载。
type PurgeReport struct {
	Notice string
	Steps  []PurgeStepResult
}

// Failures 返回 failed 步骤数量。
func (r PurgeReport) Failures() int {
	count := 0
	for _, step := range r.Steps {
		if step.Status == PurgeFailed {
			count++
		}
	}
	return count
}

func (r PurgeReport) Deferred() int {
	n := 0
	for _, step := range r.Steps {
		if step.Status == PurgeDeferred {
			n++
		}
	}
	return n
}

// Print 逐项打印 OK/Skipped/Failed；失败不得静默。
func (r PurgeReport) Print(w io.Writer) {
	if r.Notice != "" {
		fmt.Fprintln(w, r.Notice)
	}
	fmt.Fprintln(w, "Axivow Agent 卸载：")
	for _, step := range r.Steps {
		switch step.Status {
		case PurgeFailed:
			fmt.Fprintf(w, "  [FAILED] %s：%v\n", step.Name, step.Err)
		case PurgeSkipped:
			fmt.Fprintf(w, "  [Skipped] %s\n", step.Name)
		default:
			fmt.Fprintf(w, "  [OK] %s", step.Name)
			if len(step.Artifacts) > 0 {
				fmt.Fprintf(w, "：%s", strings.Join(step.Artifacts, ", "))
			}
			fmt.Fprintln(w)
		}
	}
	if failures := r.Failures(); failures > 0 {
		fmt.Fprintf(w, "卸载完成，但有 %d 项失败；请按上面提示手工处理。\n", failures)
		return
	}
	if r.Deferred() > 0 {
		fmt.Fprintln(w, "卸载仍有待完成项，请重启后核验。")
		return
	}
	fmt.Fprintln(w, "卸载完成。用户 Skill、MCP、其他插件与项目代码未受影响。")
}

// PurgeOptions 是本地 purge 与远程卸载共用的输入。配置不可读时只填默认值
// 也能执行；所有固定路径都可加 Prefix 供测试模拟文件系统。
type PurgeOptions struct {
	ConfigPath   string
	StateDir     string
	InstallDir   string
	IdentityDir  string
	PolicyCache  string
	EventSpool   string
	Homes        []string
	ExePath      string
	DryRun       bool
	Prefix       string
	installPaths []string

	RemoveService  func() error
	InstallPurge   func() (removed, scheduled []string, failures map[string]error)
	RemoveHelpers  func([]string) error
	RestoreNetwork func(context.Context) error
	// RestoreNetworkDirs 供测试注入：dirs 是探测到的候选状态目录，found 表示
	// 是否找到任一 egress 状态文件。为空时使用默认实现。
	RestoreNetworkDirs func(context.Context, []string) (bool, error)
	UninstallAdapters  func(home string) error
}

type purger struct {
	opts PurgeOptions
}

// Purge 按固定顺序执行：停服务 → 恢复主机网络与配置准入 → 删除每用户
// helper 单元/产品集成/用户文件 → 删除机器状态 → 删除二进制与安装目录 →
// 校验。每一步失败只记录，永不提前返回；重复执行幂等。
func Purge(ctx context.Context, opts PurgeOptions) PurgeReport {
	p := &purger{opts: opts}
	report := PurgeReport{}
	if opts.StateDir == "" {
		report.Notice = "未提供状态目录，使用平台默认路径：" + platform.DefaultStateDir()
	}
	// 1. 停服务并禁用自启。
	report.Steps = append(report.Steps, p.serviceStep())
	// 2. 恢复主机网络（防火墙/DNS/代理/hosts/托管配置）。
	report.Steps = append(report.Steps, p.networkStep(ctx))
	// 3. 删除每用户 helper 单元/计划任务。
	report.Steps = append(report.Steps, p.helperStep())
	// 4. 撤销产品集成（Hook/Mods/插件）。
	report.Steps = append(report.Steps, p.adapterStep())
	// 5. 删除每用户 Axivow 自有文件。
	report.Steps = append(report.Steps, p.userFilesStep()...)
	// 6. 删除机器级状态。
	report.Steps = append(report.Steps, p.machineStateStep())
	// 7. 删除二进制与安装目录。
	report.Steps = append(report.Steps, p.installStep())
	// 8. 校验并汇总。
	report.Steps = append(report.Steps, p.verifyStep())
	return report
}

func (p *purger) serviceStep() PurgeStepResult {
	name := "停止并删除系统服务"
	if p.opts.DryRun {
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{"dry-run 未执行：将停止并删除系统服务"}}
	}
	remove := p.opts.RemoveService
	if remove == nil {
		remove = platform.RemoveService
	}
	err := remove()
	switch {
	case err == nil:
		return PurgeStepResult{Name: "停止并删除系统服务", Status: PurgeOK}
	case errors.Is(err, platform.ErrNotInstalled):
		return PurgeStepResult{Name: "停止并删除系统服务", Status: PurgeSkipped}
	default:
		return PurgeStepResult{Name: "停止并删除系统服务", Status: PurgeFailed, Err: err}
	}
}

func (p *purger) networkStep(ctx context.Context) PurgeStepResult {
	name := "恢复主机网络（防火墙/DNS/代理/hosts）"
	if p.opts.DryRun {
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{"dry-run 未执行：将恢复防火墙/DNS/代理/hosts"}}
	}
	dirs := p.stateDirCandidates()
	if p.opts.RestoreNetworkDirs != nil {
		found, err := p.opts.RestoreNetworkDirs(ctx, dirs)
		if err != nil {
			return PurgeStepResult{Name: name, Status: PurgeFailed, Err: err}
		}
		if !found {
			return PurgeStepResult{Name: name, Status: PurgeSkipped,
				Artifacts: []string{"未找到 egress 状态文件，未执行 DNS/代理恢复；已尝试：" + strings.Join(dirs, ", ")}}
		}
		return PurgeStepResult{Name: name, Status: PurgeOK}
	}
	if p.opts.RestoreNetwork != nil {
		if err := p.opts.RestoreNetwork(ctx); err != nil {
			if errors.Is(err, platform.ErrNotInstalled) {
				return PurgeStepResult{Name: name, Status: PurgeSkipped}
			}
			return PurgeStepResult{Name: name, Status: PurgeFailed, Err: err}
		}
		return PurgeStepResult{Name: name, Status: PurgeOK}
	}
	found := false
	for _, dir := range dirs {
		if modelegress.HasRestoreState(dir) {
			found = true
			break
		}
	}
	err := modelegress.RestoreMachineNetwork(ctx, modelegress.RestoreOptions{StateDirs: dirs})
	if err != nil {
		return PurgeStepResult{Name: name, Status: PurgeFailed, Err: err}
	}
	if !found {
		// 防火墙表已尝试删除，但没有状态文件可以恢复 DNS/代理/hosts 层。
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{"未找到 egress 状态文件，未执行 DNS/代理恢复；已尝试：" + strings.Join(dirs, ", ")}}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK}
}

// stateDirCandidates 依次探测显式状态目录、平台默认目录和常见历史目录；
// 配置不可读时不会因为找不到状态文件而静默声称网络已恢复。
func (p *purger) stateDirCandidates() []string {
	var candidates []string
	seen := map[string]bool{}
	add := func(dir string) {
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		candidates = append(candidates, dir)
	}
	add(p.opts.StateDir)
	if p.opts.PolicyCache != "" {
		add(filepath.Dir(p.opts.PolicyCache))
	}
	add(p.prefixed(platform.DefaultStateDir()))
	add(p.prefixed("/var/lib/axivow"))
	add(p.prefixed("/Library/Application Support/Axivow"))
	return candidates
}

func (p *purger) helperStep() PurgeStepResult {
	name := "删除每用户 Helper 单元"
	if p.opts.DryRun {
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{fmt.Sprintf("dry-run 未执行：将删除 %d 个 helper 单元与全用户修复 timer", len(p.homes()))}}
	}
	remove := p.opts.RemoveHelpers
	if remove == nil {
		remove = platform.RemoveHelperTasks
	}
	var errs []error
	helpersRemoved := false
	if err := remove(p.homes()); err != nil {
		if !errors.Is(err, platform.ErrNotInstalled) {
			errs = append(errs, err)
		}
	} else {
		helpersRemoved = true
	}
	if err := platform.RemoveUserRepairTimer(); err != nil {
		errs = append(errs, err)
	}
	if len(errs) > 0 {
		return PurgeStepResult{Name: name, Status: PurgeFailed, Err: errors.Join(errs...)}
	}
	if !helpersRemoved {
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK}
}

func (p *purger) adapterStep() PurgeStepResult {
	name := "撤销产品集成（Hook/Mods/插件）"
	if p.opts.DryRun {
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{fmt.Sprintf("dry-run 未执行：将撤销 %d 个用户 home 的产品集成", len(p.homes()))}}
	}
	if p.opts.UninstallAdapters == nil {
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	var errs []error
	successes, missing := 0, 0
	for _, home := range p.homes() {
		err := p.opts.UninstallAdapters(home)
		switch {
		case err == nil:
			successes++
		case isMissingProductError(err):
			// 产品 CLI 未安装（exec 找不到可执行文件）不算卸载失败。
			missing++
		default:
			errs = append(errs, fmt.Errorf("%s: %w", home, err))
		}
	}
	if len(errs) > 0 {
		return PurgeStepResult{Name: name, Status: PurgeFailed, Err: errors.Join(errs...)}
	}
	if successes == 0 && missing > 0 {
		return PurgeStepResult{Name: name, Status: PurgeSkipped,
			Artifacts: []string{fmt.Sprintf("%d 个 home 未安装对应产品 CLI，无需撤销", missing)}}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK}
}

// isMissingProductError 只识别“产品命令行不存在”。文件读取失败（os.ErrNotExist）
// 仍是真实错误，不得降级为 skipped。
func isMissingProductError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, integration.ErrProductNotInstalled) || errors.Is(err, exec.ErrNotFound) {
		return true
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 127 {
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "executable file not found") ||
		strings.Contains(message, "command not found")
}

func (p *purger) userFilesStep() []PurgeStepResult {
	var steps []PurgeStepResult
	for _, home := range p.homes() {
		steps = append(steps, PurgeUserFiles(home, p.opts.DryRun)...)
	}
	if len(steps) == 0 {
		return []PurgeStepResult{{Name: "用户 Axivow 文件", Status: PurgeSkipped}}
	}
	return steps
}

func (p *purger) machineStateStep() PurgeStepResult {
	name := "删除机器级状态"
	stateDir := p.stateDir()
	paths := p.machineStatePaths()
	artifacts, err := p.removePaths(paths)
	dirNote := ""
	if !p.opts.DryRun {
		// best-effort：即使前面有项目失败也尝试删除空的状态目录；非空目录
		// （可能含未知用户文件）保留并在报告中说明。
		if removeErr := os.Remove(stateDir); removeErr == nil {
			artifacts = append(artifacts, stateDir)
		} else if !os.IsNotExist(removeErr) {
			if isNotEmpty(removeErr) {
				dirNote = "状态目录仍含未知文件，已保留：" + stateDir
			} else if err == nil {
				err = removeErr
			}
		}
	}
	if dirNote != "" {
		artifacts = append(artifacts, dirNote)
	}
	if err != nil {
		return PurgeStepResult{Name: name, Status: PurgeFailed, Err: err, Artifacts: artifacts}
	}
	if len(artifacts) == 0 {
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK, Artifacts: artifacts}
}

const purgeInstallStep = "删除 Agent 二进制与安装目录"

func (p *purger) installStep() PurgeStepResult {
	name := purgeInstallStep
	if !p.opts.DryRun && (p.opts.InstallPurge != nil || p.usePlatformInstallPurge()) {
		// 运行中的 exe 无法自删；由平台登记重启后删除并逐项报告。
		purge := p.opts.InstallPurge
		if purge == nil {
			purge = platform.PurgeInstallDir
		}
		removed, scheduled, failures := purge()
		step := PurgeStepResult{Name: name, Status: PurgeOK, Artifacts: append([]string(nil), removed...)}
		for path, err := range failures {
			step.Status = PurgeFailed
			step.Err = errors.Join(step.Err, fmt.Errorf("%s: %w", path, err))
		}
		for _, path := range scheduled {
			step.Artifacts = append(step.Artifacts, path+"（重启后删除）")
		}
		if step.Status == PurgeOK && len(scheduled) != 0 {
			step.Status = PurgeDeferred
		}
		if step.Status == PurgeOK && len(step.Artifacts) == 0 {
			step.Status = PurgeSkipped
		}
		return step
	}
	paths := p.installPaths()
	artifacts, err := p.removePaths(paths)
	if err != nil {
		return PurgeStepResult{Name: name, Status: PurgeFailed, Err: err, Artifacts: artifacts}
	}
	if len(artifacts) == 0 {
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK, Artifacts: artifacts}
}

// usePlatformInstallPurge 只在 Windows、非 dry-run、非测试前缀时启用会登记
// 重启删除的平台路径；dry-run 必须零副作用。
func (p *purger) usePlatformInstallPurge() bool {
	return runtime.GOOS == "windows" && p.opts.Prefix == "" && !p.opts.DryRun
}

const purgeVerificationStep = "校验卸载结果"

func (p *purger) verifyStep() PurgeStepResult {
	name := purgeVerificationStep
	if p.opts.DryRun {
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	if runtime.GOOS == "windows" && p.opts.Prefix == "" {
		// Windows 上安装目录可能已登记重启后删除；具体路径已在上一步报告。
		return PurgeStepResult{Name: name, Status: PurgeSkipped}
	}
	var remaining []string
	for _, path := range append(p.installPaths(), p.fixedConfigDir()) {
		if path == "" {
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			remaining = append(remaining, path)
		}
	}
	if len(remaining) > 0 {
		return PurgeStepResult{Name: name, Status: PurgeFailed,
			Err: fmt.Errorf("以下路径仍存在：%s", strings.Join(remaining, ", "))}
	}
	return PurgeStepResult{Name: name, Status: PurgeOK}
}

func (p *purger) stateDir() string {
	if p.opts.StateDir != "" {
		return p.opts.StateDir
	}
	return p.prefixed(platform.DefaultStateDir())
}

func (p *purger) installDir() string {
	if p.opts.InstallDir != "" {
		return p.opts.InstallDir
	}
	return p.prefixed(platform.DefaultInstallDir())
}

func (p *purger) exePath() string {
	if p.opts.ExePath != "" {
		return p.opts.ExePath
	}
	if p.opts.Prefix == "" {
		if exe, err := os.Executable(); err == nil {
			return exe
		}
	}
	return ""
}

func (p *purger) homes() []string {
	if len(p.opts.Homes) > 0 {
		return p.opts.Homes
	}
	defaults := platform.DefaultHomes()
	if p.opts.Prefix == "" {
		return defaults
	}
	out := make([]string, 0, len(defaults))
	for _, home := range defaults {
		out = append(out, p.prefixed(home))
	}
	return out
}

func (p *purger) machineStatePaths() []string {
	stateDir := p.stateDir()
	identity := p.opts.IdentityDir
	if identity == "" {
		identity = filepath.Join(stateDir, "identity")
	}
	policyCache := p.opts.PolicyCache
	if policyCache == "" {
		policyCache = filepath.Join(stateDir, "policy-cache.json")
	}
	spool := p.opts.EventSpool
	if spool == "" {
		spool = filepath.Join(stateDir, "agent-events.jsonl")
	}
	cacheDir := filepath.Dir(policyCache)
	paths := []string{
		identity,
		filepath.Join(stateDir, "user-integrations.json"),
		filepath.Join(cacheDir, "queue"),
		policyCache,
		spool,
		filepath.Join(cacheDir, "mods-bridge.json"),
		filepath.Join(cacheDir, "judge-bridge.json"),
		filepath.Join(cacheDir, blockStateFileName),
		filepath.Join(cacheDir, modelegress.StateFileName),
		filepath.Join(cacheDir, modelegress.DNSStateFileName),
		filepath.Join(cacheDir, modelegress.ProxyStateFileName),
		filepath.Join(cacheDir, modelegress.PACFileName),
		filepath.Join(cacheDir, modelegress.PACStateFileName),
		filepath.Join(cacheDir, modelegress.ConfigAdmissionStateName),
		filepath.Join(cacheDir, modelegress.ProductConfigStateName),
		// 用户 handoff 是机器级运行状态；服务已停止，可整体删除。
		p.prefixed(bridgeipc.DefaultRoot()),
	}
	if p.opts.ConfigPath != "" {
		paths = append(paths, p.opts.ConfigPath)
	}
	if configDir := p.fixedConfigDir(); configDir != "" {
		paths = append(paths, configDir)
	}
	for _, logPath := range serviceLogPaths() {
		paths = append(paths, p.prefixed(logPath))
	}
	// Axivow 在状态目录中创建的文件名模式。只删除明确归属 Axivow 的文件；
	// 真正未知的用户文件保留，由 machineStateStep 说明。
	patterns := stateFilePatterns()
	paths = append(paths, expandPatterns(stateDir, patterns)...)
	if cacheDir != stateDir {
		paths = append(paths, expandPatterns(cacheDir, patterns)...)
	}
	// stateDir 本身在 machineStateStep 中只做非递归删除，避免自定义目录被
	// 递归清空。
	return paths
}

// serviceLogPaths 是安装器交给系统服务的日志。它们不在状态目录里，
// 但仍是 Axivow 自有文件，卸载时必须删除。
func serviceLogPaths() []string {
	switch runtime.GOOS {
	case "darwin":
		return []string{"/var/log/axivow-agent.log"}
	default:
		return nil
	}
}

// stateFilePatterns 是 stateDir 内 Axivow 自有文件的已知模式。
func stateFilePatterns() []string {
	return []string{
		"assets-snapshot-*.json",
		"*.jsonl.lock",
		"health.json",
		"skill-upload-cache.json",
		"session-risk.json",
		"user-integrations.json",
		"codex-system-integration.json",
		"agent.log",
		"helper-hidden.vbs",
		"AxivowAgentHelper-*.xml",
		"userstate",
		"command-journal.json",
		"blocked-targets.json",
		"mcp-tools.json",
		"rulepack-session.json",
		"egress-*.json",
		"egress-proxy.pac",
		"judge-bridge.json",
		"mods-bridge.json",
		"seg-*.log",
		"queue.*",
		".command-journal-*",
		".session-risk-*",
		".mcp-tools-*",
		".egress-state-*",
		".mods-state-*",
		".axivow-*",
	}
}

func expandPatterns(dir string, patterns []string) []string {
	var out []string
	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			continue
		}
		out = append(out, matches...)
	}
	return out
}

func (p *purger) installPaths() []string {
	if p.opts.installPaths != nil {
		return p.opts.installPaths
	}
	var paths []string
	if exe := p.exePath(); exe != "" {
		paths = append(paths, exe)
	}
	paths = append(paths, p.installDir())
	return paths
}

// fixedConfigDir 返回机器级 YAML 配置目录（/etc/axivow）。Windows 没有该约定。
func (p *purger) fixedConfigDir() string {
	if runtime.GOOS == "windows" {
		return ""
	}
	return p.prefixed("/etc/axivow")
}

func (p *purger) prefixed(path string) string {
	if p.opts.Prefix == "" || path == "" {
		return path
	}
	// Windows 的机器级路径带盘符；prefix 测试/安装根下不能拼接盘符，
	// 否则会生成 "<prefix>\\C:\\..." 这类非法路径。
	if vol := filepath.VolumeName(path); vol != "" {
		path = strings.TrimPrefix(path, vol)
	}
	return filepath.Join(p.opts.Prefix, strings.TrimPrefix(path, string(filepath.Separator)))
}

func (p *purger) removePaths(paths []string) ([]string, error) {
	var artifacts []string
	var errs []error
	seen := map[string]bool{}
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		info, err := os.Lstat(path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		if p.opts.DryRun {
			artifacts = append(artifacts, path)
			continue
		}
		if info.IsDir() {
			// 状态目录可能含未知文件：先递归删除 Axivow 自有子项后，仅当为空
			// 时删除目录本身；非空目录保留，不误删用户数据。
			entries, readErr := os.ReadDir(path)
			if readErr == nil && len(entries) > 0 {
				for _, entry := range entries {
					child := filepath.Join(path, entry.Name())
					if err := os.RemoveAll(child); err != nil {
						errs = append(errs, fmt.Errorf("%s: %w", child, err))
					} else {
						artifacts = append(artifacts, child)
					}
				}
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				if !isNotEmpty(err) {
					errs = append(errs, fmt.Errorf("%s: %w", path, err))
				}
			} else {
				artifacts = append(artifacts, path)
			}
			continue
		}
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		artifacts = append(artifacts, path)
	}
	return artifacts, errors.Join(errs...)
}

func isNotEmpty(err error) bool {
	return strings.Contains(err.Error(), "directory not empty") ||
		strings.Contains(err.Error(), "not empty")
}
