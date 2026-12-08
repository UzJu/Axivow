package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// UpgradeResult.reason 使用的稳定错误码，与 Backend 共享契约一致；
// Agent 只把 Code 写入 reason，明细只进日志。
const (
	ReasonBelowMinSourceVersion  = "below_min_source_version"
	ReasonDowngradeRejected      = "downgrade_rejected"
	ReasonSignatureInvalid       = "signature_invalid"
	ReasonOfferExpired           = "offer_expired"
	ReasonArtifactDigestMismatch = "artifact_digest_mismatch"
)

// OfferError 携带稳定错误码。VerifyOffer 与 offer 策略校验用它表达
// 「可映射到 UpgradeResult.reason 的失败」；其余错误保留描述性原因。
type OfferError struct {
	Code   string
	Detail string
}

// Error 实现 error；Detail 只用于日志，不写入 UpgradeResult.reason。
func (e *OfferError) Error() string { return e.Code + ": " + e.Detail }

// Offer 是 Backend 下发的签名升级 offer。
// 字段与 api/proto 中的 UpgradeOffer 对应；签名覆盖 offerPayload（v1）或
// offerPayloadV2（v2）的行格式内容。
type Offer struct {
	JobID            string `json:"job_id"`
	Version          string `json:"version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	ArtifactSHA256   string `json:"artifact_sha256"`
	DeadlineUnixNano int64  `json:"deadline_unix_nano"`
	Signature        []byte `json:"signature"`
	// MinSourceVersion 是允许直接升级到 Version 的最低来源版本；空表示不限制。
	MinSourceVersion string `json:"min_source_version,omitempty"`
	// RolloutID 是产生本次 offer 的发布计划；仅参与 v2 载荷签名。
	RolloutID string `json:"rollout_id,omitempty"`
	// Rollback=true 表示显式回滚计划下发的 offer，允许严格降级。
	Rollback bool `json:"rollback,omitempty"`
	// InstallationID / EndpointID 不是线上字段，而是本机 enrollment 身份；
	// 仅用于重算 v3 载荷。为空时只能校验 v1/v2。
	InstallationID string `json:"-"`
	EndpointID     string `json:"-"`
}

// offerPayload 返回升级 offer 的规范化签名载荷，必须与 Backend 签发端逐字节一致：
//
//	axivow-upgrade
//	<version>
//	<os>
//	<arch>
//	<sha256>
//	<deadlineUnixNano>
//	<jobID>
//
// 最后一行 jobID 之后没有换行符。
func offerPayload(o Offer) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%d\n%s",
		offerPayloadHeader, o.Version, o.OS, o.Arch, o.ArtifactSHA256, o.DeadlineUnixNano, o.JobID))
}

// offerPayloadV2 返回 v2 签名载荷，必须与 Backend 签发端逐字节一致：
//
//	axivow-upgrade-v2
//	<version>
//	<os>
//	<arch>
//	<sha256>
//	<deadlineUnixNano>
//	<jobID>
//	<minSourceVersion>
//	<rolloutID>
//	<rollback>            // strconv.FormatBool: "true" | "false"
//
// 空字段保留空行；最后一行之后没有换行符。字段按原样拼接，调用方不得
// 先做 Trim/归一化，否则签名无法复现。
func offerPayloadV2(o Offer) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t",
		offerPayloadHeaderV2, o.Version, o.OS, o.Arch, o.ArtifactSHA256,
		o.DeadlineUnixNano, o.JobID, o.MinSourceVersion, o.RolloutID, o.Rollback))
}

// offerPayloadV3 返回 v3 签名载荷，在 v2 字段之后追加本机 enrollment 绑定：
//
//	axivow-upgrade-v3
//	<v2 的全部行>
//	<installationID>
//	<endpointID>
//
// 控制面只在端点声明 agent:upgrade_offer_v3 时签发 v3；旧控制面仍签发
// v1/v2，因此校验顺序是 v3（本机同时有 installation/endpoint ID 时）→
// v2 → v1。把已签发的 v3 offer 重放到其他端点会因 ID 不匹配而验签失败。
func offerPayloadV3(o Offer) []byte {
	return []byte(fmt.Sprintf("%s\n%s\n%s\n%s\n%s\n%d\n%s\n%s\n%s\n%t\n%s\n%s",
		offerPayloadHeaderV3, o.Version, o.OS, o.Arch, o.ArtifactSHA256,
		o.DeadlineUnixNano, o.JobID, o.MinSourceVersion, o.RolloutID, o.Rollback,
		o.InstallationID, o.EndpointID))
}

// hasV2Fields 报告 offer 是否携带任一非默认 v2 字段。为真时只接受 v2 载荷
// 签名，v2 字段不能借 v1 签名被单独替换。
func hasV2Fields(o Offer) bool {
	return o.MinSourceVersion != "" || o.RolloutID != "" || o.Rollback
}

// VerifyOffer 校验升级 offer 的签名、OS/arch 与 deadline。
// 调用方必须先通过本函数，才能做 min_source_version/降级策略校验并下载 artifact。
func VerifyOffer(pub ed25519.PublicKey, o Offer) error {
	if len(pub) != ed25519.PublicKeySize {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级 offer 公钥长度非法: %d", len(pub))}
	}
	if err := validateOfferFields(o); err != nil {
		return err
	}
	// 载荷版本选择：
	//   - 本机有 installation/endpoint ID 时先验 v3（控制面按能力签发）；
	//   - v3 不匹配时回退 v2/v1，兼容尚未升级、仍签发 v2 的旧控制面；
	//   - 携带任一 v2 字段的 offer 不能用 v1 载荷验签。
	verified := false
	if o.InstallationID != "" && o.EndpointID != "" {
		verified = ed25519.Verify(pub, offerPayloadV3(o), o.Signature)
	}
	if !verified && hasV2Fields(o) {
		verified = ed25519.Verify(pub, offerPayloadV2(o), o.Signature)
	}
	if !verified && !hasV2Fields(o) {
		verified = ed25519.Verify(pub, offerPayloadV2(o), o.Signature) ||
			ed25519.Verify(pub, offerPayload(o), o.Signature)
	}
	if !verified {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 签名校验失败（v1/v2/v3 载荷均不匹配）"}
	}
	if o.OS != runtime.GOOS {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级包 OS %q 与当前 %q 不匹配", o.OS, runtime.GOOS)}
	}
	if o.Arch != runtime.GOARCH {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级包 arch %q 与当前 %q 不匹配", o.Arch, runtime.GOARCH)}
	}
	deadline := time.Unix(0, o.DeadlineUnixNano)
	if time.Now().After(deadline) {
		return &OfferError{Code: ReasonOfferExpired, Detail: fmt.Sprintf("升级 offer 已于 %s 过期", deadline.UTC().Format(time.RFC3339Nano))}
	}
	return nil
}

// validateOfferFields 校验 offer 字段格式。
// 字符串字段禁止包含换行符，避免行格式载荷出现歧义；必填字段缺失、摘要/签名
// 格式错误与换行注入都使 offer 对端点无效，统一映射 signature_invalid。
func validateOfferFields(o Offer) error {
	for _, f := range []struct{ name, value string }{
		{"job_id", o.JobID},
		{"version", o.Version},
		{"os", o.OS},
		{"arch", o.Arch},
		{"artifact_sha256", o.ArtifactSHA256},
	} {
		if f.value == "" {
			return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级 offer 缺少 %s", f.name)}
		}
		if strings.ContainsAny(f.value, "\r\n") {
			return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级 offer 的 %s 含换行符，拒绝解析", f.name)}
		}
	}
	if len(o.ArtifactSHA256) != sha256.Size*2 {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 的 artifact_sha256 长度非法"}
	}
	if _, err := hex.DecodeString(o.ArtifactSHA256); err != nil {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 的 artifact_sha256 不是合法十六进制"}
	}
	if o.DeadlineUnixNano <= 0 {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 缺少有效 deadline"}
	}
	if len(o.Signature) != ed25519.SignatureSize {
		return &OfferError{Code: ReasonSignatureInvalid, Detail: "升级 offer 签名长度非法"}
	}
	// v2/v3 字段允许为空（v1 兼容路径），但非空值同样不得含换行符。
	for _, f := range []struct{ name, value string }{
		{"min_source_version", o.MinSourceVersion},
		{"rollout_id", o.RolloutID},
		{"installation_id", o.InstallationID},
		{"endpoint_id", o.EndpointID},
	} {
		if f.value != "" && strings.ContainsAny(f.value, "\r\n") {
			return &OfferError{Code: ReasonSignatureInvalid, Detail: fmt.Sprintf("升级 offer 的 %s 含换行符，拒绝解析", f.name)}
		}
	}
	return nil
}
