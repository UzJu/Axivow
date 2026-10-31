package update

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"time"
)

// Offer 是 Backend 下发的签名升级 offer。
// 字段与 api/proto 中的 UpgradeOffer 对应；签名覆盖 offerPayload 的行格式内容。
type Offer struct {
	JobID            string `json:"job_id"`
	Version          string `json:"version"`
	OS               string `json:"os"`
	Arch             string `json:"arch"`
	ArtifactSHA256   string `json:"artifact_sha256"`
	DeadlineUnixNano int64  `json:"deadline_unix_nano"`
	Signature        []byte `json:"signature"`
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

// VerifyOffer 校验升级 offer 的签名、OS/arch 与 deadline。
// 调用方必须先通过本函数，才能下载 artifact 并交给 Installer.Apply。
func VerifyOffer(pub ed25519.PublicKey, o Offer) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("升级 offer 公钥长度非法: %d", len(pub))
	}
	if err := validateOfferFields(o); err != nil {
		return err
	}
	if !ed25519.Verify(pub, offerPayload(o), o.Signature) {
		return errors.New("升级 offer 签名校验失败")
	}
	if o.OS != runtime.GOOS {
		return fmt.Errorf("升级包 OS %q 与当前 %q 不匹配", o.OS, runtime.GOOS)
	}
	if o.Arch != runtime.GOARCH {
		return fmt.Errorf("升级包 arch %q 与当前 %q 不匹配", o.Arch, runtime.GOARCH)
	}
	deadline := time.Unix(0, o.DeadlineUnixNano)
	if time.Now().After(deadline) {
		return fmt.Errorf("升级 offer 已于 %s 过期", deadline.UTC().Format(time.RFC3339Nano))
	}
	return nil
}

// validateOfferFields 校验 offer 字段格式。
// 字符串字段禁止包含换行符，避免行格式载荷出现歧义。
func validateOfferFields(o Offer) error {
	for _, f := range []struct{ name, value string }{
		{"job_id", o.JobID},
		{"version", o.Version},
		{"os", o.OS},
		{"arch", o.Arch},
		{"artifact_sha256", o.ArtifactSHA256},
	} {
		if f.value == "" {
			return fmt.Errorf("升级 offer 缺少 %s", f.name)
		}
		if strings.ContainsAny(f.value, "\r\n") {
			return fmt.Errorf("升级 offer 的 %s 含换行符，拒绝解析", f.name)
		}
	}
	if len(o.ArtifactSHA256) != sha256.Size*2 {
		return errors.New("升级 offer 的 artifact_sha256 长度非法")
	}
	if _, err := hex.DecodeString(o.ArtifactSHA256); err != nil {
		return errors.New("升级 offer 的 artifact_sha256 不是合法十六进制")
	}
	if o.DeadlineUnixNano <= 0 {
		return errors.New("升级 offer 缺少有效 deadline")
	}
	if len(o.Signature) != ed25519.SignatureSize {
		return errors.New("升级 offer 签名长度非法")
	}
	return nil
}
