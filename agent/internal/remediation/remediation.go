// Package remediation executes operator-approved Skill dispositions on the
// endpoint. Every action is path-validated, hash-checked, journaled and
// reversible where the action allows it. It never trusts a path or hash that
// it cannot re-derive locally.
package remediation

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/UzJu/Axivow/agent/internal/inventory"
)

const (
	// QuarantineSuffix marks a quarantined entry file. Discovery and Claude
	// Code look for SKILL.md, so renaming it disables the skill atomically.
	QuarantineSuffix = ".axivow-quarantined"
	// ActionDir is where command journals live under a user's home.
	ActionDir = "actions"
	// QuarantineDir is where the full skill copy is archived.
	QuarantineDir = "quarantine"
)

type Status string

const (
	StatusApplied     Status = "applied"
	StatusRestored    Status = "restored"
	StatusFailed      Status = "failed"
	StatusConflict    Status = "conflict"
	StatusNotFound    Status = "not_found"
	StatusUnsupported Status = "unsupported"
)

// Result is the agent-reported outcome. Details are non-secret evidence such
// as the quarantine path, the verified archive hash and whether the skill is
// now absent from discovery.
type Result struct {
	Status  Status
	Reason  string
	Details map[string]string
}

type Options struct {
	AssetID     string
	SourcePath  string
	ContentHash string
	CommandID   string
	Homes       []string
	Workspaces  []string
	Now         time.Time
}

type journal struct {
	CommandID      string    `json:"command_id"`
	Action         string    `json:"action"`
	SourcePath     string    `json:"source_path"`
	SkillDir       string    `json:"skill_dir"`
	QuarantinePath string    `json:"quarantine_path"`
	ContentHash    string    `json:"content_hash"`
	ArchiveHash    string    `json:"archive_hash"`
	Status         string    `json:"status"`
	CreatedAt      time.Time `json:"created_at"`
}

// SkillRoots returns every directory where a Skill observation may live.
func SkillRoots(homes, workspaces []string) []string {
	roots := make([]string, 0, len(homes)+len(workspaces))
	for _, home := range homes {
		roots = append(roots, filepath.Join(home, ".claude", "skills"))
	}
	for _, workspace := range workspaces {
		roots = append(roots, filepath.Join(workspace, ".claude", "skills"))
	}
	return roots
}

// Quarantine executes the default isolation: copy the whole skill directory to
// the quarantine store, verify the copy, then atomically rename SKILL.md.
func Quarantine(opts Options) Result {
	skillDir, home, _, result := prepare(opts)
	if result != nil {
		return *result
	}
	if existing, ok := loadJournal(home, opts.CommandID); ok && existing.SourcePath == opts.SourcePath {
		if existing.Status == "quarantined" && quarantined(opts.SourcePath) {
			return Result{Status: StatusApplied, Reason: "Skill 已处于隔离状态", Details: details(opts, existing)}
		}
	}
	archive, result := verifyArchive(skillDir, opts.ContentHash)
	if result != nil {
		return *result
	}
	quarantinePath := filepath.Join(home, ".axivow", QuarantineDir, opts.CommandID, filepath.Base(skillDir))
	if err := copyTree(skillDir, quarantinePath); err != nil {
		return failed("复制到隔离区失败：" + err.Error())
	}
	if copied, err := archiveHash(quarantinePath); err != nil || copied != archive {
		_ = os.RemoveAll(quarantinePath)
		return failed("隔离副本哈希校验失败；原 Skill 未改动")
	}
	entry := opts.SourcePath
	disabled := entry + QuarantineSuffix
	if _, err := os.Lstat(disabled); err == nil {
		return Result{Status: StatusConflict, Reason: "已存在隔离标记文件，请人工确认", Details: details(opts, journal{QuarantinePath: quarantinePath})}
	}
	if err := os.Rename(entry, disabled); err != nil {
		_ = os.RemoveAll(quarantinePath)
		return failed("重命名 SKILL.md 失败：" + err.Error())
	}
	record := journal{
		CommandID: opts.CommandID, Action: "quarantine", SourcePath: opts.SourcePath,
		SkillDir: skillDir, QuarantinePath: quarantinePath, ContentHash: opts.ContentHash,
		ArchiveHash: archive, Status: "quarantined", CreatedAt: opts.Now,
	}
	if err := writeJournal(home, record); err != nil {
		_ = os.Rename(disabled, entry)
		_ = os.RemoveAll(quarantinePath)
		return failed("写入处置日志失败：" + err.Error())
	}
	return Result{
		Status:  StatusApplied,
		Reason:  fmt.Sprintf("已隔离 %s；原文件已重命名，完整副本保存在 %s", filepath.Base(skillDir), quarantinePath),
		Details: details(opts, record),
	}
}

// Delete archives the skill then removes the directory. The archive is kept so
// an operator can still restore the evidence, but the endpoint no longer holds
// the skill.
func Delete(opts Options) Result {
	skillDir, home, _, result := prepare(opts)
	if result != nil {
		return *result
	}
	archive, result := verifyArchive(skillDir, opts.ContentHash)
	if result != nil {
		return *result
	}
	quarantinePath := filepath.Join(home, ".axivow", QuarantineDir, opts.CommandID, filepath.Base(skillDir))
	if err := copyTree(skillDir, quarantinePath); err != nil {
		return failed("复制到隔离区失败：" + err.Error())
	}
	if copied, err := archiveHash(quarantinePath); err != nil || copied != archive {
		_ = os.RemoveAll(quarantinePath)
		return failed("删除前归档校验失败；原 Skill 未改动")
	}
	record := journal{
		CommandID: opts.CommandID, Action: "delete", SourcePath: opts.SourcePath,
		SkillDir: skillDir, QuarantinePath: quarantinePath, ContentHash: opts.ContentHash,
		ArchiveHash: archive, Status: "deleting", CreatedAt: opts.Now,
	}
	if err := writeJournal(home, record); err != nil {
		_ = os.RemoveAll(quarantinePath)
		return failed("写入处置日志失败：" + err.Error())
	}
	if err := os.RemoveAll(skillDir); err != nil {
		record.Status = "delete_failed"
		_ = writeJournal(home, record)
		return failed("删除 Skill 目录失败：" + err.Error())
	}
	record.Status = "deleted"
	_ = writeJournal(home, record)
	return Result{
		Status:  StatusApplied,
		Reason:  fmt.Sprintf("已删除 %s；归档保留在 %s", filepath.Base(skillDir), quarantinePath),
		Details: details(opts, record),
	}
}

// Restore re-enables a quarantined skill. It only acts on a journal written by
// a prior quarantine command and re-verifies the archived copy.
func Restore(quarantineCommandID string, homes []string, now time.Time) Result {
	for _, home := range homes {
		record, ok := loadJournal(home, quarantineCommandID)
		if !ok {
			continue
		}
		if record.Action != "quarantine" || record.Status != "quarantined" {
			return Result{Status: StatusConflict, Reason: "该处置记录不是可恢复的隔离动作"}
		}
		disabled := record.SourcePath + QuarantineSuffix
		if _, err := os.Lstat(record.SourcePath); err == nil {
			return Result{Status: StatusConflict, Reason: "原路径已存在 SKILL.md，未覆盖", Details: map[string]string{"source_path": record.SourcePath}}
		}
		if _, err := os.Lstat(disabled); err != nil {
			return Result{Status: StatusConflict, Reason: "找不到隔离标记文件，可能已被人工修改", Details: map[string]string{"source_path": record.SourcePath}}
		}
		if copied, err := archiveHash(record.QuarantinePath); err != nil || copied != record.ArchiveHash {
			return Result{Status: StatusConflict, Reason: "隔离副本哈希不一致，拒绝恢复"}
		}
		if err := os.Rename(disabled, record.SourcePath); err != nil {
			return failed("恢复 SKILL.md 失败：" + err.Error())
		}
		record.Status = "restored"
		_ = writeJournal(home, record)
		return Result{
			Status:  StatusRestored,
			Reason:  "已恢复 Skill；下次扫描会重新观察到该资产",
			Details: map[string]string{"source_path": record.SourcePath, "command_id": record.CommandID, "restored_at": now.UTC().Format(time.RFC3339)},
		}
	}
	return Result{Status: StatusNotFound, Reason: "找不到对应的隔离记录"}
}

func prepare(opts Options) (skillDir, home string, roots []string, failure *Result) {
	if opts.CommandID == "" {
		r := failed("缺少命令 ID")
		return "", "", nil, &r
	}
	if opts.ContentHash == "" {
		r := failed("缺少内容哈希，拒绝执行")
		return "", "", nil, &r
	}
	roots = SkillRoots(opts.Homes, opts.Workspaces)
	skillDir, err := validateSkillPath(opts.SourcePath, roots, opts.Homes)
	if err != nil {
		r := Result{Status: StatusConflict, Reason: err.Error()}
		return "", "", roots, &r
	}
	home = owningHome(opts.SourcePath, opts.Homes)
	if home == "" {
		r := failed("无法确定 Skill 所属用户主目录")
		return "", "", roots, &r
	}
	return skillDir, home, roots, nil
}

// validateSkillPath resolves the path, rejects symlinks inside the skill and
// confirms the directory is a real skill under an allowed root. Symlinks above
// the root (for example /var on macOS) are tolerated because they are part of
// the platform path, never part of the skill content.
func validateSkillPath(sourcePath string, roots, homes []string) (string, error) {
	if sourcePath == "" || !filepath.IsAbs(sourcePath) {
		return "", errors.New("Skill 路径必须是绝对路径")
	}
	clean := filepath.Clean(sourcePath)
	if strings.ToLower(filepath.Base(clean)) != "skill.md" {
		return "", errors.New("目标路径不是 SKILL.md")
	}
	resolved, err := filepath.EvalSymlinks(clean)
	if err != nil {
		return "", errors.New("无法解析 Skill 路径：" + err.Error())
	}
	for _, root := range roots {
		root = filepath.Clean(root)
		resolvedRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(resolvedRoot, resolved)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		originalSource := filepath.Join(root, rel)
		info, err := os.Lstat(originalSource)
		if err != nil || !info.Mode().IsRegular() {
			return "", errors.New("SKILL.md 不是普通文件或包含符号链接")
		}
		if err := rejectSymlinks(filepath.Dir(originalSource)); err != nil {
			return "", err
		}
		dir := filepath.Dir(resolved)
		for _, home := range homes {
			if dir == filepath.Clean(home) || dir == filepath.VolumeName(dir)+string(filepath.Separator) {
				return "", errors.New("拒绝在用户主目录或根目录执行处置")
			}
		}
		return dir, nil
	}
	return "", errors.New("Skill 目录不在允许的 skills 根目录内")
}

func rejectSymlinks(root string) error {
	return filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("Skill 目录包含符号链接 %s，拒绝处置", filepath.Base(path))
		}
		return nil
	})
}

func owningHome(path string, homes []string) string {
	clean := filepath.Clean(path)
	for _, home := range homes {
		home = filepath.Clean(home)
		if clean == home || strings.HasPrefix(clean, home+string(filepath.Separator)) {
			return home
		}
	}
	return ""
}

func verifyArchive(skillDir, expected string) (string, *Result) {
	archive, err := inventory.ArchiveSkill(skillDir)
	if err != nil {
		r := failed("重新归档 Skill 失败：" + err.Error())
		return "", &r
	}
	if archive.SHA256 != expected {
		r := Result{Status: StatusConflict, Reason: "Skill 内容与审批版本不一致，已拒绝执行", Details: map[string]string{"observed_hash": archive.SHA256, "expected_hash": expected}}
		return "", &r
	}
	return archive.SHA256, nil
}

func archiveHash(dir string) (string, error) {
	archive, err := inventory.ArchiveSkill(dir)
	if err != nil {
		return "", err
	}
	return archive.SHA256, nil
}

func quarantined(sourcePath string) bool {
	_, err := os.Lstat(sourcePath + QuarantineSuffix)
	return err == nil
}

func copyTree(src, dst string) error {
	if _, err := os.Lstat(dst); err == nil {
		return errors.New("隔离目录已存在，拒绝覆盖")
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("Skill 目录包含符号链接，拒绝复制")
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		_ = in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

func journalPath(home, commandID string) string {
	return filepath.Join(home, ".axivow", ActionDir, commandID+".json")
}

func writeJournal(home string, record journal) error {
	path := journalPath(home, record.CommandID)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

func loadJournal(home, commandID string) (journal, bool) {
	data, err := os.ReadFile(journalPath(home, commandID))
	if err != nil {
		return journal{}, false
	}
	var record journal
	if json.Unmarshal(data, &record) != nil {
		return journal{}, false
	}
	return record, true
}

func details(opts Options, record journal) map[string]string {
	return map[string]string{
		"command_id":      opts.CommandID,
		"asset_id":        opts.AssetID,
		"source_path":     opts.SourcePath,
		"quarantine_path": record.QuarantinePath,
		"content_hash":    opts.ContentHash,
		"archive_hash":    record.ArchiveHash,
		"state":           record.Status,
	}
}

func failed(reason string) Result {
	return Result{Status: StatusFailed, Reason: reason}
}
