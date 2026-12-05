package app

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/UzJu/Axivow/agent/internal/enrollment"
	"github.com/UzJu/Axivow/agent/internal/transport"
	"github.com/UzJu/Axivow/agent/internal/update"
	agentv1 "github.com/UzJu/Axivow/api/gen/agent/v1"
)

// handleUpgradeOffer verifies the platform-signed offer, downloads the
// artifact, applies it through a staging slot with a rollback copy, and does
// NOT claim success. Success is confirmed after restart by ConsumePending,
// because only the newly started binary proves the upgrade works.
//
// It runs single-flight on the transport upgrade worker; ctx bounds the
// download and is never later than the offer deadline.
func (a *App) handleUpgradeOffer(ctx context.Context, offer *agentv1.UpgradeOffer) *agentv1.UpgradeResult {
	res := &agentv1.UpgradeResult{
		JobId:       offer.JobId,
		FromVersion: a.version,
		ToVersion:   offer.Version,
		// 所有验签/策略失败都发生在 verifying 阶段；只有通过后才进入 downloading。
		Stage:   agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING,
		Outcome: agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED,
	}
	pub, err := a.platformPublicKey()
	if err != nil {
		// 公钥文件不可读是端点配置错误，不属于 offer 校验结论，保留描述性原因。
		res.Reason = "读取平台公钥失败：" + err.Error()
		return res
	}
	o := update.Offer{
		JobID:            offer.JobId,
		Version:          offer.Version,
		OS:               offer.Os,
		Arch:             offer.Architecture,
		ArtifactSHA256:   offer.ArtifactSha256,
		DeadlineUnixNano: offer.DeadlineUnixNano,
		Signature:        offer.Signature,
		MinSourceVersion: offer.GetMinSourceVersion(),
		RolloutID:        offer.GetRolloutId(),
		Rollback:         offer.GetRollback(),
		// v3 载荷绑定本机 enrollment 身份；旧控制面签发 v2 时仍会回退验签。
		InstallationID: a.currentInstallationID(),
		EndpointID:     a.upgradeEndpointID(),
	}
	if err := update.VerifyOffer(pub, o); err != nil {
		res.Reason = reasonForUpgradeError(err)
		a.logger.Warn("升级 offer 校验失败", "job_id", offer.JobId, "error", err)
		return res
	}
	// 服务端预检的第二道防线：最低来源版本不满足或非回滚降级时直接失败，
	// 不发起下载。
	if err := checkOfferPolicy(offer, a.version); err != nil {
		res.Reason = reasonForUpgradeError(err)
		a.logger.Warn("升级 offer 策略校验失败，未下载", "job_id", offer.JobId, "error", err)
		return res
	}
	res.Stage = agentv1.UpgradeStage_UPGRADE_STAGE_DOWNLOADING
	url := strings.TrimRight(a.config.Backend.Endpoint, "/") + "/api/v1/agent-releases/" +
		url.PathEscape(offer.Version) + "/" + offer.Os + "/" + offer.Architecture
	client := enrollment.NewHTTPClient()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		res.Reason = "构造升级下载请求失败：" + err.Error()
		return res
	}
	// 中间代理（如控制台开发代理）会对未声明编码的响应做 gzip 压缩并改为
	// chunked，Go 自动解压后 ContentLength 变成 -1，下载前的大小校验必然失败。
	req.Header.Set("Accept-Encoding", "identity")
	resp, err := client.Do(req)
	if err != nil {
		res.Reason = "下载升级包失败：" + err.Error()
		return res
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		res.Reason = fmt.Sprintf("下载升级包失败：HTTP %d", resp.StatusCode)
		return res
	}
	// 流式下载：边写临时 artifact 边校验 SHA-256，不把工件读入内存。
	// Content-Length 必须可信且受限；分块传输（-1）无法在写盘前锚定大小，拒绝。
	size := resp.ContentLength
	if size <= 0 || size > update.MaxArtifactBytes {
		res.Reason = fmt.Sprintf("升级包大小 %d 未知或超过上限 %d", size, update.MaxArtifactBytes)
		return res
	}
	exe, err := os.Executable()
	if err != nil {
		res.Reason = "无法定位当前可执行文件：" + err.Error()
		return res
	}
	applied, err := update.NewInstaller(exe).ApplyStream(o, resp.Body, size)
	if err != nil {
		res.Stage = stageForUpdate(applied.Stage)
		res.Reason = reasonForUpgradeError(err)
		a.logger.Warn("升级应用失败", "job_id", offer.JobId, "stage", applied.Stage, "error", err)
		return res
	}
	res.Stage = agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING
	res.Outcome = agentv1.UpgradeOutcome_UPGRADE_OUTCOME_UNSPECIFIED
	res.Reason = "已替换可执行文件并写入待验证标记；重启后确认版本，确认前不报告成功"
	// The per-user helper keeps the old DLP code in memory; restart it so Hook
	// decisions immediately use the new rules.
	if runtime.GOOS != "windows" {
		a.restartUserHelpers()
	}
	// Let the service manager restart the daemon so the new binary can prove
	// itself. The result frame above is sent before this fires.
	if scheduled, err := reRegisterService(); scheduled {
		if err != nil {
			a.logger.Warn("升级后无法重新注册服务，等待自动重启", "error", err)
			if a.stop != nil {
				time.AfterFunc(time.Second, a.stop)
			}
		}
	} else if a.stop != nil {
		time.AfterFunc(time.Second, a.stop)
	}
	return res
}

// platformPublicKey loads the Ed25519 key delivered at enrollment. The same
// key signs policy snapshots and upgrade offers.
func (a *App) platformPublicKey() (ed25519.PublicKey, error) {
	pemBytes, err := os.ReadFile(filepath.Join(a.config.IdentityDirPath(), "policy_public_key.pem"))
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(pemBytes)
	if block == nil {
		return nil, errors.New("平台公钥 PEM 无效")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("平台公钥必须是 ed25519")
	}
	return pub, nil
}

// stageForUpdate maps an update stage onto the wire enum. There is no
// rollback stage in the proto, so rollback failures report as applying.
func stageForUpdate(s update.Stage) agentv1.UpgradeStage {
	switch s {
	case update.StageVerifyOffer, update.StageVerifyDigest, update.StageVerifyVersion:
		return agentv1.UpgradeStage_UPGRADE_STAGE_VERIFYING
	default:
		return agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING
	}
}

// pendingUpgradeResult 把 ConsumePending/FailPending 的结果映射为上报帧。
// 第二个返回值为 false 时不发送。
func pendingUpgradeResult(pr update.PendingResult) (*agentv1.UpgradeResult, bool) {
	res := &agentv1.UpgradeResult{
		JobId:       pr.JobID,
		FromVersion: pr.PreviousVersion,
		ToVersion:   pr.Version,
		Stage:       agentv1.UpgradeStage_UPGRADE_STAGE_APPLYING,
	}
	switch pr.Status {
	case update.PendingStatusSuccess:
		res.Outcome = agentv1.UpgradeOutcome_UPGRADE_OUTCOME_SUCCEEDED
		res.Reason = "重启后运行版本与升级目标一致"
	case update.PendingStatusRolledBack:
		if pr.FailureCode != "" {
			// 就绪超时或运行版本不符：新版本未生效，按失败上报（而不是
			// 声称成功或把原因混进自由文本）。Detail 只进日志。
			res.Outcome = agentv1.UpgradeOutcome_UPGRADE_OUTCOME_FAILED
			res.Reason = pr.FailureCode
		} else {
			res.Outcome = agentv1.UpgradeOutcome_UPGRADE_OUTCOME_ROLLED_BACK
			res.Reason = "重启后运行版本与目标不一致，已回滚到 " + pr.RestoredVersion
		}
	default:
		return nil, false
	}
	return res, true
}

// reportPendingUpgrade confirms or rolls back a previous upgrade after the
// daemon restarts on the new binary.
func (a *App) reportPendingUpgrade(client *transport.Client) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	pr, ok, err := update.NewInstaller(exe).ConsumePending(a.version)
	if err != nil {
		a.logger.Warn("处理待验证升级失败", "error", err)
		return
	}
	if !ok {
		return
	}
	res, ok := pendingUpgradeResult(pr)
	if !ok {
		return
	}
	if pr.FailureCode != "" {
		a.logger.Warn("待验证升级失败，已恢复旧版本",
			"job_id", pr.JobID, "target_version", pr.Version,
			"restored_version", pr.RestoredVersion, "error_code", pr.FailureCode,
			"detail", pr.FailureDetail)
	}
	client.SendUpgradeResult(res)
	if pr.Status != update.PendingStatusRolledBack {
		return
	}
	if pr.RecoveredAtStartup {
		if runtime.GOOS != "windows" {
			a.restartUserHelpers()
		}
		return
	}

	// A rollback put a different binary back on disk; it must run instead of the
	// rejected one. launchd also has to register it again because the job is
	// bound to the code signature it validated.
	scheduled, err := reRegisterService()
	if scheduled && err == nil {
		return
	}
	if err != nil {
		a.logger.Warn("回滚后无法重新注册服务，等待自动重启", "error", err)
	}
	if a.stop != nil {
		time.AfterFunc(time.Second, a.stop)
	}
}

// handleUpgradeReadinessTimeout 在候选版本未于期限内连接控制面时恢复旧版本：
// 先把 .previous 复制回 ExePath 并写入失败标记，再停止进程，让服务管理器
// 拉起旧版本；旧版本启动后通过 .rolled-back 标记上报失败（能连上时）。
func (a *App) handleUpgradeReadinessTimeout(installer *update.Installer, runningVersion string) {
	if !installer.IsPendingVersion(runningVersion) {
		return
	}
	pr, ok, err := installer.FailPending("health_check_failed",
		"升级版本未在期限内连接控制面，已恢复旧版本")
	if err != nil {
		a.logger.Error("升级就绪超时后恢复旧版本失败", "error", err)
	} else if ok {
		a.logger.Error("升级版本未在期限内连接控制面，已恢复旧版本",
			"job_id", pr.JobID, "target_version", pr.Version,
			"restored_version", pr.RestoredVersion)
	}
	// 服务管理器会重新拉起 ExePath；此时它已经是恢复后的旧版本。
	a.stop()
}

// A candidate that stays alive without reaching the backend must also yield
// to the service manager so startup recovery can restore the previous binary.
func (a *App) startUpgradeDeadline() func() {
	exe, err := os.Executable()
	if err != nil || a.stop == nil {
		return func() {}
	}
	installer := update.NewInstaller(exe)
	if !installer.IsPendingVersion(a.version) {
		return func() {}
	}
	timer := time.AfterFunc(update.ReadinessTimeout, func() {
		a.handleUpgradeReadinessTimeout(installer, a.version)
	})
	return func() { timer.Stop() }
}

// startupUpgradeReporter 只以磁盘标记判断是否需要处理待验证升级，不能再以
// “运行版本等于 pending 版本”作为门禁：运行版本与 pending 不一致正是需要
// 回滚的分支，必须让它在生产可达。
func (a *App) startupUpgradeReporter(client *transport.Client) func() {
	exe, err := os.Executable()
	if err != nil || !update.NewInstaller(exe).HasStartupResult(a.version) {
		return nil
	}
	return sync.OnceFunc(func() { a.reportPendingUpgrade(client) })
}

// upgradeEndpointID 返回 enrollment 绑定的 endpoint ID。内存快照缺失时读取
// identity 目录下可选的 endpoint.id 文件；两者都没有时返回空，v3 载荷无法
// 重算（能力上报也不会声明 v3），避免向控制面声明无法自证的协议版本。
func (a *App) upgradeEndpointID() string {
	if id := a.currentEndpointID(); id != "" {
		return id
	}
	data, err := os.ReadFile(filepath.Join(a.config.IdentityDirPath(), "endpoint.id"))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}
