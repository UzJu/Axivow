package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
)

// Apply 应用已验签的 upgrade offer：
//  1. 校验 artifact SHA-256 与 Platform+版本单调性；
//  2. 解包出二进制并写入 ExePath+".new"（0755）；
//  3. 执行新二进制 `version` 自检（5 秒超时）；
//  4. 把当前 ExePath 备份到回滚槽位；
//  5. 原子 rename 替换 ExePath；
//  6. 写入待验证标记（pending）。
//
// 任何失败都会清理暂存文件并恢复旧可执行文件，同时通过 StageError 返回明确阶段。
func (i *Installer) Apply(o Offer, artifact []byte) (Result, error) {
	res := Result{Stage: StageVerifyOffer, JobID: o.JobID, Version: o.Version}
	fail := func(stage Stage, err error) (Result, error) {
		res.Stage = stage
		return res, &StageError{Stage: stage, Err: err}
	}
	if err := supportedPlatform(runtime.GOOS); err != nil {
		return fail(StageUnsupported, err)
	}
	if i.ExePath == "" {
		return fail(StageVerifyOffer, errors.New("未指定 ExePath"))
	}
	if o.Version == "" {
		return fail(StageVerifyOffer, errors.New("升级 offer 缺少版本号"))
	}
	if o.OS != runtime.GOOS || o.Arch != runtime.GOARCH {
		return fail(StageVerifyOffer, fmt.Errorf("升级包平台 %s/%s 与本机 %s/%s 不匹配",
			o.OS, o.Arch, runtime.GOOS, runtime.GOARCH))
	}

	res.Stage = StageVerifyDigest
	if len(artifact) == 0 {
		return fail(StageVerifyDigest, errors.New("升级包为空"))
	}
	if int64(len(artifact)) > MaxArtifactBytes {
		return fail(StageVerifyDigest, fmt.Errorf("升级包大小 %d 超过上限 %d", len(artifact), MaxArtifactBytes))
	}
	sum := sha256.Sum256(artifact)
	if got := hex.EncodeToString(sum[:]); !strings.EqualFold(got, o.ArtifactSHA256) {
		return fail(StageVerifyDigest, errors.New("升级包 SHA-256 与 offer 不一致"))
	}

	res.Stage = StageExtract
	binary, err := ExtractAgentBinary(artifact, runtime.GOOS)
	if err != nil {
		return fail(StageExtract, err)
	}

	res.Stage = StageVerifyVersion
	current, currentKnown := queryVersion(i.ExePath)
	if currentKnown && CompareVersion(o.Version, current) <= 0 {
		return fail(StageVerifyVersion,
			fmt.Errorf("目标版本 %s 不高于当前 %s，拒绝降级或重复安装", o.Version, current))
	}
	res.PreviousVersion = current

	newPath := i.newPath()
	res.Stage = StageWrite
	if err := os.WriteFile(newPath, binary, 0o755); err != nil {
		return fail(StageWrite, err)
	}
	if err := os.Chmod(newPath, 0o755); err != nil {
		_ = os.Remove(newPath)
		return fail(StageWrite, err)
	}

	res.Stage = StageSelfTest
	if err := selfTest(newPath); err != nil {
		_ = os.Remove(newPath)
		return fail(StageSelfTest, err)
	}

	res.Stage = StageBackup
	if err := i.applyNewBinary(newPath, o, current); err != nil {
		_ = os.Remove(newPath)
		var stageErr *StageError
		if errors.As(err, &stageErr) {
			return fail(stageErr.Stage, stageErr.Err)
		}
		return fail(StageReplace, err)
	}

	res.Stage = StageApplied
	res.Pending = true
	return res, nil
}

// Rollback 把回滚槽位恢复为 ExePath 并删除待验证标记，返回恢复的版本号。
func (i *Installer) Rollback() (string, error) {
	if i.ExePath == "" {
		return "", &StageError{Stage: StageRollback, Err: errors.New("未指定 ExePath")}
	}
	version := ""
	if p, err := readPending(i.pendingPath()); err == nil {
		version = p.PreviousVersion
	}
	if err := i.restorePrevious(); err != nil {
		return "", &StageError{Stage: StageRollback, Err: err}
	}
	if version == "" {
		if v, ok := queryVersion(i.ExePath); ok {
			version = v
		}
	}
	return version, nil
}

// backupCurrent 把当前可执行文件复制到回滚槽位，覆盖旧的回滚槽位。
func (i *Installer) backupCurrent() error {
	prev := i.previousPath()
	if err := os.Remove(prev); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("清理旧的 previous 槽位失败: %w", err)
	}
	if err := copyFileAtomic(i.ExePath, prev, 0o755); err != nil {
		return fmt.Errorf("备份当前可执行文件失败: %w", err)
	}
	return nil
}

// restorePrevious 把回滚槽位复制回 ExePath（同目录临时文件 + rename 保证原子），
// 并删除待验证标记。没有回滚槽位时返回 ErrNoPrevious。
func (i *Installer) restorePrevious() error {
	prev := i.previousPath()
	if _, err := os.Stat(prev); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ErrNoPrevious
		}
		return err
	}
	if err := copyFileAtomic(prev, i.ExePath, 0o755); err != nil {
		return fmt.Errorf("恢复旧可执行文件失败: %w", err)
	}
	if err := os.Remove(i.pendingPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("删除 pending 标记失败: %w", err)
	}
	return nil
}

// copyFileAtomic 先写同目录临时文件再 rename，避免中断留下半截文件。
func copyFileAtomic(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Chmod(tmp, perm); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
