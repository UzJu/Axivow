//go:build !windows

package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// writeScript 写一个可执行的假 Agent：version 输出为 "Axivow Agent <version>"，
// exitCode 非 0 时模拟自检失败。
func writeScript(t *testing.T, path, version string, exitCode int) []byte {
	t.Helper()
	script := "#!/bin/sh\n"
	if exitCode == 0 {
		script += "echo 'Axivow Agent " + version + "'\n"
	} else {
		script += "echo 'self test failed'\n"
	}
	script += "exit " + strconv.Itoa(exitCode) + "\n"
	content := []byte(script)
	if err := os.WriteFile(path, content, 0o755); err != nil {
		t.Fatal(err)
	}
	return content
}

// buildTarGz 构造包含 Agent 可执行文件的升级包。
func buildTarGz(t *testing.T, name string, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(payload))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// signedOfferFor 按 artifact 摘要构造并签名 offer（OS/arch 使用当前平台）。
func signedOfferFor(t *testing.T, priv ed25519.PrivateKey, version string, artifact []byte) Offer {
	t.Helper()
	sum := sha256.Sum256(artifact)
	o := Offer{
		JobID:            "job-" + version,
		Version:          version,
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		ArtifactSHA256:   hex.EncodeToString(sum[:]),
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
	signOffer(t, priv, &o)
	return o
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", path, err)
	}
	return b
}

func requireNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s 应不存在，Stat 返回 %v", path, err)
	}
}

// applySuccess 完成一次 0.1.0 -> 0.2.0 的成功 Apply，返回安装器与相关文件内容。
func applySuccess(t *testing.T) (inst *Installer, oldScript, newBinary []byte) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "axivow-agent")
	oldScript = writeScript(t, exe, "0.1.0", 0)
	newBinary = []byte("#!/bin/sh\necho 'Axivow Agent 0.2.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, newBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	inst = NewInstaller(exe)
	if _, err := inst.Apply(o, archive); err != nil {
		t.Fatalf("Apply 失败: %v", err)
	}
	return inst, oldScript, newBinary
}

func TestApplyAndConsumePendingSuccess(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "axivow-agent")
	oldScript := writeScript(t, exe, "0.1.0", 0)
	newBinary := []byte("#!/bin/sh\necho 'Axivow Agent 0.2.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, newBinary)
	pub, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	if err := VerifyOffer(pub, o); err != nil {
		t.Fatalf("offer 应通过验签: %v", err)
	}

	inst := NewInstaller(exe)
	res, err := inst.Apply(o, archive)
	if err != nil {
		t.Fatalf("Apply 失败: %v", err)
	}
	if res.Stage != StageApplied || !res.Pending {
		t.Fatalf("Apply 结果=%+v，期望 StageApplied 且 Pending", res)
	}
	if res.PreviousVersion != "0.1.0" {
		t.Fatalf("PreviousVersion=%q，期望 0.1.0", res.PreviousVersion)
	}
	if got := readFile(t, exe); !bytes.Equal(got, newBinary) {
		t.Fatal("ExePath 未被替换为新版本")
	}
	if got := readFile(t, inst.previousPath()); !bytes.Equal(got, oldScript) {
		t.Fatal("回滚槽位未保留旧版本")
	}
	requireNotExist(t, inst.newPath())

	var pending Pending
	if err := json.Unmarshal(readFile(t, inst.pendingPath()), &pending); err != nil {
		t.Fatalf("pending 不是合法 JSON: %v", err)
	}
	if pending.JobID != o.JobID || pending.Version != "0.2.0" || pending.PreviousVersion != "0.1.0" {
		t.Fatalf("pending 内容异常: %+v", pending)
	}
	if pending.CreatedAt.IsZero() {
		t.Fatal("pending 缺少 created_at")
	}

	pr, ok, err := inst.ConsumePending("0.2.0")
	if err != nil {
		t.Fatalf("ConsumePending 失败: %v", err)
	}
	if !ok || pr.Status != PendingStatusSuccess {
		t.Fatalf("ConsumePending 结果=%+v ok=%v，期望 success", pr, ok)
	}
	if pr.JobID != o.JobID || pr.Version != "0.2.0" || pr.PreviousVersion != "0.1.0" {
		t.Fatalf("ConsumePending 返回信息异常: %+v", pr)
	}
	requireNotExist(t, inst.pendingPath())
	if got := readFile(t, exe); !bytes.Equal(got, newBinary) {
		t.Fatal("确认成功后 ExePath 不应改变")
	}
}

func TestConsumePendingMismatchRollsBack(t *testing.T) {
	inst, oldScript, newBinary := applySuccess(t)
	if got := readFile(t, inst.ExePath); !bytes.Equal(got, newBinary) {
		t.Fatal("前置条件：ExePath 应为新版本")
	}

	// 替换后 daemon 实际仍运行旧版本（未重启），应视为新版本未生效并回滚。
	pr, ok, err := inst.ConsumePending("0.1.0")
	if err != nil {
		t.Fatalf("ConsumePending 失败: %v", err)
	}
	if !ok || pr.Status != PendingStatusRolledBack {
		t.Fatalf("ConsumePending 结果=%+v ok=%v，期望 rolled_back", pr, ok)
	}
	if pr.RestoredVersion != "0.1.0" {
		t.Fatalf("RestoredVersion=%q，期望 0.1.0", pr.RestoredVersion)
	}
	if got := readFile(t, inst.ExePath); !bytes.Equal(got, oldScript) {
		t.Fatal("回滚后 ExePath 应恢复为旧版本")
	}
	requireNotExist(t, inst.pendingPath())
}

func TestConsumePendingWithoutMarker(t *testing.T) {
	inst := NewInstaller(filepath.Join(t.TempDir(), "axivow-agent"))
	_, ok, err := inst.ConsumePending("0.2.0")
	if err != nil || ok {
		t.Fatalf("无 pending 时应返回 ok=false err=nil，得到 ok=%v err=%v", ok, err)
	}
}

func TestApplySelfTestFailureRollsBack(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	oldScript := writeScript(t, exe, "0.1.0", 0)
	badBinary := []byte("#!/bin/sh\necho 'boom'\nexit 3\n")
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, badBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)

	inst := NewInstaller(exe)
	res, err := inst.Apply(o, archive)
	if err == nil {
		t.Fatal("自检失败应返回错误")
	}
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageSelfTest {
		t.Fatalf("错误阶段应为 self_test，得到 %v", err)
	}
	if res.Stage != StageSelfTest {
		t.Fatalf("Result.Stage=%q，期望 self_test", res.Stage)
	}
	if got := readFile(t, exe); !bytes.Equal(got, oldScript) {
		t.Fatal("自检失败后旧可执行文件应保持不变")
	}
	requireNotExist(t, inst.newPath())
	requireNotExist(t, inst.previousPath())
	requireNotExist(t, inst.pendingPath())
}

func TestApplyRejectsDowngrade(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	oldScript := writeScript(t, exe, "0.2.0", 0)
	downgradeBinary := []byte("#!/bin/sh\necho 'Axivow Agent 0.1.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.1.0-"+runtime.GOOS+"-"+runtime.GOARCH, downgradeBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.1.0", archive)

	inst := NewInstaller(exe)
	_, err := inst.Apply(o, archive)
	if err == nil {
		t.Fatal("降级应被拒绝")
	}
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyVersion {
		t.Fatalf("错误阶段应为 verify_version，得到 %v", err)
	}
	if got := readFile(t, exe); !bytes.Equal(got, oldScript) {
		t.Fatal("拒绝降级后旧可执行文件应保持不变")
	}
	requireNotExist(t, inst.newPath())
}

func TestApplyRejectsDigestMismatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	newBinary := []byte("#!/bin/sh\necho 'Axivow Agent 0.2.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, newBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	o.ArtifactSHA256 = strings.Repeat("00", sha256.Size)

	inst := NewInstaller(exe)
	_, err := inst.Apply(o, archive)
	if err == nil {
		t.Fatal("摘要不匹配应被拒绝")
	}
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyDigest {
		t.Fatalf("错误阶段应为 verify_digest，得到 %v", err)
	}
	requireNotExist(t, inst.newPath())
	requireNotExist(t, inst.previousPath())
	requireNotExist(t, inst.pendingPath())
}

func TestApplyRejectsPlatformMismatch(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	archive := buildTarGz(t, "axivow-agent", []byte("#!/bin/sh\nexit 0\n"))
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	o.OS = "plan9"

	inst := NewInstaller(exe)
	_, err := inst.Apply(o, archive)
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyOffer {
		t.Fatalf("平台不匹配应在 verify_offer 阶段失败，得到 %v", err)
	}
}

func TestRollbackWithoutPrevious(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	inst := NewInstaller(exe)
	if _, err := inst.Rollback(); !errors.Is(err, ErrNoPrevious) {
		t.Fatalf("无回滚槽位应返回 ErrNoPrevious，得到 %v", err)
	}
}

// TestFailPendingRestoresPreviousAndRecordsFailure 覆盖就绪超时路径：恢复
// .previous、删除 pending，并留下带失败码的 .rolled-back 标记供下次启动上报。
func TestFailPendingRestoresPreviousAndRecordsFailure(t *testing.T) {
	inst, oldScript, newBinary := applySuccess(t)
	if got := readFile(t, inst.ExePath); !bytes.Equal(got, newBinary) {
		t.Fatal("前置条件：ExePath 应为新版本")
	}
	pr, ok, err := inst.FailPending("health_check_failed", "未在期限内连接控制面")
	if err != nil || !ok {
		t.Fatalf("FailPending = %+v, %v, %v；期望 ok", pr, ok, err)
	}
	if pr.Status != PendingStatusRolledBack || pr.FailureCode != "health_check_failed" {
		t.Fatalf("FailPending 结果 = %+v", pr)
	}
	if got := readFile(t, inst.ExePath); !bytes.Equal(got, oldScript) {
		t.Fatal("FailPending 必须恢复旧可执行文件")
	}
	requireNotExist(t, inst.pendingPath())
	if _, err := os.Stat(inst.rollbackMarkerPath()); err != nil {
		t.Fatalf("失败标记未写入: %v", err)
	}

	// 旧版本启动后消费失败标记：上报 FAILED 所需字段必须保留，标记只消费一次。
	got, ok, err := inst.ConsumePending("0.1.0")
	if err != nil || !ok {
		t.Fatalf("ConsumePending = %+v, %v, %v", got, ok, err)
	}
	if got.Status != PendingStatusRolledBack || got.FailureCode != "health_check_failed" ||
		!got.RecoveredAtStartup {
		t.Fatalf("失败标记消费结果 = %+v", got)
	}
	requireNotExist(t, inst.rollbackMarkerPath())
	if _, ok, _ := inst.ConsumePending("0.1.0"); ok {
		t.Fatal("失败标记应只消费一次")
	}
}

// TestFailPendingWithoutPreviousKeepsPending pending 存在但没有回滚槽位时
// 返回错误，不静默删除 pending。
func TestFailPendingWithoutPreviousKeepsPending(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "axivow-agent")
	writeScript(t, exe, "0.1.0", 0)
	inst := NewInstaller(exe)
	if err := writePending(inst.pendingPath(), Pending{
		JobID: "job-1", Version: "0.2.0", PreviousVersion: "0.1.0", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	_, ok, err := inst.FailPending("health_check_failed", "超时")
	if err == nil || !ok {
		t.Fatalf("无 previous 时 FailPending 应返回 ok+err，得到 %v, %v", ok, err)
	}
	if _, statErr := os.Stat(inst.pendingPath()); statErr != nil {
		t.Fatalf("失败时不得删除 pending: %v", statErr)
	}
}

// TestConsumePendingMismatchRecordsFailure 覆盖“运行版本与 pending 不一致”
// 分支：回滚并写失败标记，供紧随其后的上报使用。
func TestConsumePendingMismatchRecordsFailure(t *testing.T) {
	inst, oldScript, _ := applySuccess(t)
	pr, ok, err := inst.ConsumePending("0.1.0")
	if err != nil || !ok {
		t.Fatalf("ConsumePending = %+v, %v, %v", pr, ok, err)
	}
	if pr.Status != PendingStatusRolledBack || pr.FailureCode != "upgrade_failed" {
		t.Fatalf("版本不一致应按失败记录: %+v", pr)
	}
	if got := readFile(t, inst.ExePath); !bytes.Equal(got, oldScript) {
		t.Fatal("版本不一致后应恢复旧版本")
	}
	if _, err := os.Stat(inst.rollbackMarkerPath()); err != nil {
		t.Fatalf("版本不一致应写失败标记: %v", err)
	}
}

// TestHasStartupResultSeesMismatchedPending 锁定门禁：pending 版本与运行版本
// 不一致时仍必须处理，否则回滚分支在生产不可达。
func TestHasStartupResultSeesMismatchedPending(t *testing.T) {
	inst, _, _ := applySuccess(t)
	if !inst.HasPending() {
		t.Fatal("applySuccess 后应有 pending")
	}
	if !inst.HasStartupResult("0.1.0") {
		t.Fatal("pending 版本 0.2.0 与运行版本 0.1.0 不一致时仍应返回 true")
	}
	if inst.IsPendingVersion("0.1.0") {
		t.Fatal("IsPendingVersion 只对 pending 目标版本为 true")
	}
}

// TestSupportedPlatformWindowsLogic 在非 Windows 上验证平台判定纯逻辑。
// Windows 上 Apply 的真实行为见 installer_windows_test.go（build tag windows）。
func TestSupportedPlatformWindowsLogic(t *testing.T) {
	if err := supportedPlatform("windows"); err != nil {
		t.Fatalf("Windows 应由独立 updater 支持，得到 %v", err)
	}
	if err := supportedPlatform("plan9"); !errors.Is(err, ErrUnsupportedPlatform) {
		t.Fatalf("未知平台应返回 ErrUnsupportedPlatform，得到 %v", err)
	}
	if err := supportedPlatform(runtime.GOOS); err != nil {
		t.Fatalf("当前平台应受支持，得到 %v", err)
	}
}

// TestApplyRollbackOfferAllowsDowngrade rollback=true 的显式回滚 offer 允许严格降级。
func TestApplyRollbackOfferAllowsDowngrade(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.2.0", 0)
	downgradeBinary := []byte("#!/bin/sh\necho 'Axivow Agent 0.1.0'\n")
	archive := buildTarGz(t, "axivow-agent-0.1.0-"+runtime.GOOS+"-"+runtime.GOARCH, downgradeBinary)
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.1.0", archive)
	o.Rollback = true

	inst := NewInstaller(exe)
	res, err := inst.Apply(o, archive)
	if err != nil {
		t.Fatalf("rollback=true 的降级 offer 应被放行，得到 %v", err)
	}
	if !res.Pending || res.Stage != StageApplied {
		t.Fatalf("回滚降级应写入待验证标记，得到 %+v", res)
	}
	if got := readFile(t, inst.pendingPath()); !strings.Contains(string(got), `"version": "0.1.0"`) {
		t.Fatalf("pending 标记目标版本错误: %s", got)
	}
}

// TestApplyRollbackOfferRejectsSameVersion rollback 只放行严格降级，相等版本仍是重复安装。
func TestApplyRollbackOfferRejectsSameVersion(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "axivow-agent")
	writeScript(t, exe, "0.2.0", 0)
	archive := buildTarGz(t, "axivow-agent-0.2.0-"+runtime.GOOS+"-"+runtime.GOARCH, []byte("#!/bin/sh\necho 'Axivow Agent 0.2.0'\n"))
	_, priv := newKeyPair(t)
	o := signedOfferFor(t, priv, "0.2.0", archive)
	o.Rollback = true

	_, err := NewInstaller(exe).Apply(o, archive)
	var se *StageError
	if !errors.As(err, &se) || se.Stage != StageVerifyVersion {
		t.Fatalf("相等版本应被拒绝于 verify_version，得到 %v", err)
	}
	var oe *OfferError
	if !errors.As(err, &oe) || oe.Code != ReasonDowngradeRejected {
		t.Fatalf("错误码应为 %s，得到 %v", ReasonDowngradeRejected, err)
	}
}
