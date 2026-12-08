package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	agentruntime "github.com/UzJu/Axivow/agent/internal/runtime"
)

// userStateMarker 标记 <home>/.axivow 归 Axivow 管理。只有存在该标记时，
// purge 才删除用户目录中的 agent.yaml；未知文件永远保留。
const userStateMarker = ".axivow-managed.json"

type userStateMarkerFile struct {
	Version  int      `json:"version"`
	Products []string `json:"products"`
}

// userRuntimePaths lists the Axivow-owned per-user runtime files written by the
// Hook/Helper under <home>/.axivow. Files a user may keep there (agent.yaml,
// other tools' state) are deliberately absent: uninstall only removes what
// Axivow itself created.
func userRuntimePaths(home string) []string {
	base := filepath.Join(home, ".axivow")
	return []string{
		filepath.Join(base, "events.jsonl"),
		filepath.Join(base, agentruntime.UninstallDenialFile),
		filepath.Join(base, agentruntime.UninstallDenialFile+".1"),
		filepath.Join(base, agentruntime.UninstallDenialFile+".lock"),
		filepath.Join(base, "events.jsonl.lock"),
		filepath.Join(base, "helper.log"),
		filepath.Join(base, "helper.lock"),
		filepath.Join(base, "sessions"),
		filepath.Join(base, "identity"),
		filepath.Join(base, "helper.json"),
		filepath.Join(base, "mods-bridge.json"),
		filepath.Join(base, "judge-bridge.json"),
		filepath.Join(base, "judgment-risk.json"),
		filepath.Join(base, "blocked-targets.json"),
		filepath.Join(base, "quarantine"),
		filepath.Join(base, "actions"),
	}
}

// RemoveUserRuntimeFiles removes the Axivow-owned runtime files under
// <home>/.axivow: the per-user event spool, native-session PID records and
// identity material. It never deletes the .axivow directory itself or unknown
// files inside it, and missing paths are not an error.
func RemoveUserRuntimeFiles(home string) error {
	if home == "" {
		return nil
	}
	var errs []error
	for _, path := range userRuntimePaths(home) {
		if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// WriteUserStateMarker 在用户状态目录记录 Axivow 管理标记，供 purge 判断
// agent.yaml 是否由 Axivow 安装器创建。
func WriteUserStateMarker(stateDir string, products []string) error {
	if stateDir == "" {
		return errors.New("用户状态目录为空")
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(userStateMarkerFile{Version: 1, Products: products}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(filepath.Join(stateDir, userStateMarker), data, 0o600)
}

func hasUserStateMarker(stateDir string) bool {
	_, err := os.Stat(filepath.Join(stateDir, userStateMarker))
	return err == nil
}

// PurgeUserFiles 按白名单删除单个用户 home 中 Axivow 自有文件。未知文件与
// .axivow 目录本身保留；不存在视为 skipped，写失败如实报 failed。
func PurgeUserFiles(home string, dryRun bool) []PurgeStepResult {
	if home == "" {
		return []PurgeStepResult{{Name: "用户文件", Status: PurgeSkipped}}
	}
	base := filepath.Join(home, ".axivow")
	paths := userRuntimePaths(home)
	// 安装器拥有 agent.yaml；只有管理标记存在时才视为 Axivow 自有文件。
	hadMarker := hasUserStateMarker(base)
	if hadMarker {
		paths = append(paths, filepath.Join(base, "agent.yaml"))
	}
	if backups, err := filepath.Glob(filepath.Join(base, "agent.yaml.bak.*")); err == nil {
		paths = append(paths, backups...)
	}
	// userconfig 与安装器创建的其他备份/轮转/状态文件；只删除 Axivow 自己
	// 写出的命名模式，未知文件仍然保留。
	for _, pattern := range []string{
		"events.jsonl.*",
		"agent.yaml.axivow.*.bak",
		"agent.yaml.bak-*",
		"*-integration.json",
		"mods-install.json",
		"openclaw-*",
		".openclaw-*",
	} {
		if matches, err := filepath.Glob(filepath.Join(base, pattern)); err == nil {
			paths = append(paths, matches...)
		}
	}
	paths = append(paths, filepath.Join(base, userStateMarker))

	result := PurgeStepResult{Name: "用户 Axivow 文件（" + home + "）"}
	var errs []error
	for _, path := range paths {
		if _, err := os.Lstat(path); err != nil {
			if os.IsNotExist(err) {
				continue
			}
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
			continue
		}
		result.Artifacts = append(result.Artifacts, path)
		if dryRun {
			continue
		}
		if err := os.RemoveAll(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	// 白名单清空后不留空目录；仍有未知文件时保留（用户可能自己放了内容）。
	if !dryRun && hadMarker {
		if entries, err := os.ReadDir(base); err == nil && len(entries) == 0 {
			_ = os.Remove(base)
		}
	}
	switch {
	case len(errs) > 0:
		result.Status = PurgeFailed
		result.Err = errors.Join(errs...)
	case len(result.Artifacts) == 0:
		result.Status = PurgeSkipped
	default:
		result.Status = PurgeOK
	}
	return []PurgeStepResult{result}
}
